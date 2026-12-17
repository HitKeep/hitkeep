package database

import (
	"context"
	"database/sql"
	"math"
	"time"

	"github.com/google/uuid"

	"hitkeep/dataforseo"
	json "hitkeep/jsonapi"
)

const (
	dataForSEOMaxPromptCaptures = 10
	dataForSEOMaxKeywords       = 1000
)

type DataForSEOCitedPromptRow struct {
	CapturedAt     string `json:"captured_at"`
	Platform       string `json:"platform"`
	LocationCode   int    `json:"location_code"`
	LanguageCode   string `json:"language_code"`
	Question       string `json:"question"`
	AISearchVolume int64  `json:"ai_search_volume"`
	CitedURL       string `json:"cited_url"`
	SourceTitle    string `json:"source_title"`
}

type DataForSEOCitedPromptsReport struct {
	Prompts []DataForSEOCitedPromptRow `json:"prompts"`
}

// SaveDataForSEOCitedPrompts persists validated cited prompts for the active
// site generation and prunes captures older than 90 days or past the 10-capture cap.
func (s *Store) SaveDataForSEOCitedPrompts(ctx context.Context, reservation DataForSEOCitationReservation, prompts []dataforseo.CitedPrompt) error {
	if reservation.generation == uuid.Nil {
		return ErrDataForSEOStale
	}
	scope := reservation.scope
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	s.dataForSEOCitationMu.Lock()
	defer s.dataForSEOCitationMu.Unlock()
	if err := s.requireTeamMembershipWritable(ctx, scope.TeamID, scope.ActorID); err != nil {
		return err
	}

	return s.Transact(ctx, func(tx *sql.Tx) error {
		if _, err := scope.check(ctx, tx); err != nil {
			return err
		}
		var current bool
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS (SELECT 1 FROM dataforseo_citation_scopes
				WHERE site_id = ? AND tenant_id = ? AND generation = ?)
		`, scope.SiteID, scope.TeamID, reservation.generation).Scan(&current); err != nil {
			return err
		}
		if !current {
			return ErrDataForSEOStale
		}
		now := time.Now().UTC()
		// Replace earlier prompts for the same site + market + platform so site viewers
		// see the freshest capture per market/platform without stale duplicates.
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM dataforseo_cited_prompts
			WHERE site_id = ? AND platform = ? AND location_code = ? AND language_code = ?
		`, scope.SiteID, scope.Platform, scope.LocationCode, scope.LanguageCode); err != nil {
			return err
		}
		for i, p := range prompts {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO dataforseo_cited_prompts
					(site_id, tenant_id, revision, request_id, domain, captured_at,
					 platform, location_code, language_code, rank, question, ai_search_volume, cited_url, source_title)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			`, scope.SiteID, scope.TeamID, scope.Connection.Revision, reservation.requestID, scope.Domain,
				now, scope.Platform, scope.LocationCode, scope.LanguageCode, i+1,
				p.Question, p.AISearchVolume, p.CitedURL, p.SourceTitle); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `
			DELETE FROM dataforseo_cited_prompts
			WHERE site_id = ? AND (captured_at < ? OR request_id IN (
				SELECT request_id FROM (
					SELECT request_id, MAX(captured_at) AS latest_at
					FROM dataforseo_cited_prompts
					WHERE site_id = ?
					GROUP BY request_id
					ORDER BY latest_at DESC, request_id DESC
					OFFSET ?
				)
			))
		`, scope.SiteID, now.Add(-dataForSEOMaxAge), scope.SiteID, dataForSEOMaxPromptCaptures)
		return err
	})
}

type DataForSEOPromptsQuery struct {
	SiteID       uuid.UUID
	From         time.Time
	To           time.Time
	Platform     string
	LocationCode int
	LanguageCode string
	Limit        int
}

// GetDataForSEOCitedPrompts reads local saved cited prompts for the site's
// current domain and active connection revision. No provider requests are made.
func (s *Store) GetDataForSEOCitedPrompts(ctx context.Context, q DataForSEOPromptsQuery) (DataForSEOCitedPromptsReport, error) {
	if q.SiteID == uuid.Nil ||
		(q.Platform != "" && q.Platform != "google" && q.Platform != "chat_gpt") ||
		q.LocationCode < 0 || q.LocationCode > math.MaxInt32 ||
		(q.LanguageCode != "" && !dataForSEOLanguageCode.MatchString(q.LanguageCode)) ||
		q.Limit < 0 || q.Limit > 100 {
		return DataForSEOCitedPromptsReport{}, ErrInvalidDataForSEOCitationQuery
	}
	limit := q.Limit
	if limit == 0 {
		limit = 50
	}
	cutoff := time.Now().UTC().Add(-dataForSEOMaxAge)
	from := cutoff
	if !q.From.IsZero() && q.From.UTC().After(cutoff) {
		from = q.From.UTC()
	}
	hasTo := !q.To.IsZero()
	to := q.To.UTC()
	if hasTo && !to.After(from) {
		return DataForSEOCitedPromptsReport{Prompts: []DataForSEOCitedPromptRow{}}, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT d.captured_at, d.platform, d.location_code, d.language_code,
		       d.question, d.ai_search_volume, d.cited_url, d.source_title
		FROM dataforseo_cited_prompts d
		JOIN sites s ON s.id = d.site_id AND s.domain = d.domain
		JOIN tenants t ON t.id = d.tenant_id
		LEFT JOIN site_tenants st ON st.site_id = s.id
		JOIN dataforseo_connections c ON c.tenant_id = t.id AND c.revision = d.revision
		WHERE d.site_id = ? AND d.captured_at >= ?
		  AND (NOT ? OR d.captured_at < ?)
		  AND (st.tenant_id = t.id OR (st.tenant_id IS NULL AND t.is_default))
		  AND NOT EXISTS (SELECT 1 FROM tenant_archives a WHERE a.tenant_id = t.id)
		  AND c.credentials_encrypted <> ''
		  AND (? = '' OR d.platform = ?)
		  AND (? = 0 OR d.location_code = ?)
		  AND (? = '' OR d.language_code = ?)
		ORDER BY d.captured_at DESC, d.ai_search_volume DESC, d.rank ASC
		LIMIT ?
	`, q.SiteID, from, hasTo, to, q.Platform, q.Platform, q.LocationCode, q.LocationCode, q.LanguageCode, q.LanguageCode, limit)
	if err != nil {
		return DataForSEOCitedPromptsReport{}, err
	}
	defer rows.Close()

	report := DataForSEOCitedPromptsReport{Prompts: []DataForSEOCitedPromptRow{}}
	for rows.Next() {
		var row DataForSEOCitedPromptRow
		var captured time.Time
		if err := rows.Scan(&captured, &row.Platform, &row.LocationCode, &row.LanguageCode,
			&row.Question, &row.AISearchVolume, &row.CitedURL, &row.SourceTitle); err != nil {
			return DataForSEOCitedPromptsReport{}, err
		}
		row.CapturedAt = captured.UTC().Format(time.RFC3339Nano)
		report.Prompts = append(report.Prompts, row)
	}
	if err := rows.Err(); err != nil {
		return DataForSEOCitedPromptsReport{}, err
	}
	return report, nil
}

type DataForSEOKeywordVolumeRow struct {
	Keyword        string                             `json:"keyword"`
	LocationCode   int                                `json:"location_code"`
	LanguageCode   string                             `json:"language_code"`
	AISearchVolume int64                              `json:"ai_search_volume"`
	Monthly        []dataforseo.MonthlyAISearchVolume `json:"monthly"`
	CapturedAt     string                             `json:"captured_at"`
}

type DataForSEOKeywordVolumeReport struct {
	Items []DataForSEOKeywordVolumeRow `json:"items"`
}

// SaveDataForSEOKeywordVolumes upserts validated AI keyword search volume rows
// for the active site generation and prunes expired or excess keywords.
func (s *Store) SaveDataForSEOKeywordVolumes(ctx context.Context, reservation DataForSEOCitationReservation, locationCode int, languageCode string, items []dataforseo.KeywordVolumeItem) error {
	if reservation.generation == uuid.Nil || locationCode <= 0 || locationCode > math.MaxInt32 || !dataForSEOLanguageCode.MatchString(languageCode) {
		return ErrDataForSEOStale
	}
	scope := reservation.scope
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	s.dataForSEOCitationMu.Lock()
	defer s.dataForSEOCitationMu.Unlock()
	if err := s.requireTeamMembershipWritable(ctx, scope.TeamID, scope.ActorID); err != nil {
		return err
	}

	return s.Transact(ctx, func(tx *sql.Tx) error {
		if _, err := scope.check(ctx, tx); err != nil {
			return err
		}
		var current bool
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS (SELECT 1 FROM dataforseo_citation_scopes
				WHERE site_id = ? AND tenant_id = ? AND generation = ?)
		`, scope.SiteID, scope.TeamID, reservation.generation).Scan(&current); err != nil {
			return err
		}
		if !current {
			return ErrDataForSEOStale
		}
		now := time.Now().UTC()
		for _, item := range items {
			monthly := item.Monthly
			if monthly == nil {
				monthly = []dataforseo.MonthlyAISearchVolume{}
			}
			encoded, err := json.Marshal(monthly)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO dataforseo_keyword_volumes
					(site_id, tenant_id, revision, domain, location_code, language_code,
					 keyword, ai_search_volume, monthly_trend, captured_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (site_id, location_code, language_code, keyword) DO UPDATE SET
					tenant_id = excluded.tenant_id,
					revision = excluded.revision,
					domain = excluded.domain,
					ai_search_volume = excluded.ai_search_volume,
					monthly_trend = excluded.monthly_trend,
					captured_at = excluded.captured_at
			`, scope.SiteID, scope.TeamID, scope.Connection.Revision, scope.Domain,
				locationCode, languageCode, item.Keyword, item.AISearchVolume, string(encoded), now); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `
			DELETE FROM dataforseo_keyword_volumes
			WHERE site_id = ? AND (captured_at < ? OR (location_code, language_code, keyword) IN (
				SELECT location_code, language_code, keyword FROM dataforseo_keyword_volumes
				WHERE site_id = ?
				ORDER BY captured_at DESC, ai_search_volume DESC, keyword ASC
				OFFSET ?
			))
		`, scope.SiteID, now.Add(-dataForSEOMaxAge), scope.SiteID, dataForSEOMaxKeywords)
		return err
	})
}

type DataForSEOKeywordVolumeQuery struct {
	SiteID       uuid.UUID
	From         time.Time
	To           time.Time
	LocationCode int
	LanguageCode string
	Limit        int
}

// GetDataForSEOKeywordVolumes reads saved local AI keyword search volumes for
// the site's current domain and active connection revision.
func (s *Store) GetDataForSEOKeywordVolumes(ctx context.Context, q DataForSEOKeywordVolumeQuery) (DataForSEOKeywordVolumeReport, error) {
	if q.SiteID == uuid.Nil || q.LocationCode < 0 || q.LocationCode > math.MaxInt32 ||
		(q.LanguageCode != "" && !dataForSEOLanguageCode.MatchString(q.LanguageCode)) ||
		q.Limit < 0 || q.Limit > 500 {
		return DataForSEOKeywordVolumeReport{}, ErrInvalidDataForSEOCitationQuery
	}
	limit := q.Limit
	if limit == 0 {
		limit = 250
	}
	cutoff := time.Now().UTC().Add(-dataForSEOMaxAge)
	from := cutoff
	if !q.From.IsZero() && q.From.UTC().After(cutoff) {
		from = q.From.UTC()
	}
	hasTo := !q.To.IsZero()
	to := q.To.UTC()
	if hasTo && !to.After(from) {
		return DataForSEOKeywordVolumeReport{Items: []DataForSEOKeywordVolumeRow{}}, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT d.keyword, d.location_code, d.language_code, d.ai_search_volume, d.monthly_trend, d.captured_at
		FROM dataforseo_keyword_volumes d
		JOIN sites s ON s.id = d.site_id AND s.domain = d.domain
		JOIN tenants t ON t.id = d.tenant_id
		LEFT JOIN site_tenants st ON st.site_id = s.id
		JOIN dataforseo_connections c ON c.tenant_id = t.id AND c.revision = d.revision
		WHERE d.site_id = ? AND d.captured_at >= ?
		  AND (NOT ? OR d.captured_at < ?)
		  AND (st.tenant_id = t.id OR (st.tenant_id IS NULL AND t.is_default))
		  AND NOT EXISTS (SELECT 1 FROM tenant_archives a WHERE a.tenant_id = t.id)
		  AND c.credentials_encrypted <> ''
		  AND (? = 0 OR d.location_code = ?)
		  AND (? = '' OR d.language_code = ?)
		ORDER BY d.captured_at DESC, d.ai_search_volume DESC, d.keyword ASC
		LIMIT ?
	`, q.SiteID, from, hasTo, to, q.LocationCode, q.LocationCode, q.LanguageCode, q.LanguageCode, limit)
	if err != nil {
		return DataForSEOKeywordVolumeReport{}, err
	}
	defer rows.Close()

	report := DataForSEOKeywordVolumeReport{Items: []DataForSEOKeywordVolumeRow{}}
	for rows.Next() {
		var row DataForSEOKeywordVolumeRow
		var trendJSON string
		var captured time.Time
		if err := rows.Scan(&row.Keyword, &row.LocationCode, &row.LanguageCode, &row.AISearchVolume, &trendJSON, &captured); err != nil {
			return DataForSEOKeywordVolumeReport{}, err
		}
		row.CapturedAt = captured.UTC().Format(time.RFC3339Nano)
		var monthly []dataforseo.MonthlyAISearchVolume
		if err := json.Unmarshal([]byte(trendJSON), &monthly); err != nil || monthly == nil {
			monthly = []dataforseo.MonthlyAISearchVolume{}
		}
		row.Monthly = monthly
		report.Items = append(report.Items, row)
	}
	if err := rows.Err(); err != nil {
		return DataForSEOKeywordVolumeReport{}, err
	}
	return report, nil
}
