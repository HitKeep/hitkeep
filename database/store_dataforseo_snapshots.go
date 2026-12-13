package database

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"regexp"
	"time"

	"github.com/google/uuid"
)

const (
	dataForSEOMaxSnapshots = 100
	dataForSEOMaxAge       = 90 * 24 * time.Hour
)

var (
	ErrInvalidDataForSEOCitationQuery = errors.New("invalid DataForSEO citation query")
	dataForSEOLanguageCode            = regexp.MustCompile(`^[a-z]{2}(-[A-Z]{2})?$`)
)

// SaveDataForSEOCitation accepts aggregate counts only after the caller has
// validated the provider's response against the confirmed target.
func (s *Store) SaveDataForSEOCitation(ctx context.Context, reservation DataForSEOCitationReservation, mentions, volume *int64) error {
	const maxSafeInteger = 1<<53 - 1
	if reservation.generation == uuid.Nil || (mentions == nil) != (volume == nil) ||
		(mentions != nil && (*mentions < 0 || *mentions > maxSafeInteger || *volume < 0 ||
			*volume > maxSafeInteger || (*mentions == 0 && *volume != 0))) {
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
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO dataforseo_citation_snapshots
				(site_id, tenant_id, revision, request_id, domain, captured_at,
				 platform, location_code, language_code, mentions, ai_search_volume)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, scope.SiteID, scope.TeamID, scope.Connection.Revision, reservation.requestID, scope.Domain,
			now, scope.Platform, scope.LocationCode, scope.LanguageCode, nullableInt64Ptr(mentions), nullableInt64Ptr(volume)); err != nil {
			return err
		}
		// Expired rows are always hidden on read. Physically prune on writes
		// without scheduling any provider lookups or writing on a read path.
		_, err := tx.ExecContext(ctx, `
			DELETE FROM dataforseo_citation_snapshots
			WHERE site_id = ? AND (captured_at < ? OR request_id IN (
				SELECT request_id FROM dataforseo_citation_snapshots
				WHERE site_id = ? ORDER BY captured_at DESC, request_id DESC OFFSET ?
			))
		`, scope.SiteID, now.Add(-dataForSEOMaxAge), scope.SiteID, dataForSEOMaxSnapshots)
		return err
	})
}

type DataForSEOCitationQuery struct {
	SiteID       uuid.UUID
	From, To     time.Time
	Platform     string
	LocationCode int
	LanguageCode string
	Limit        int
}

type DataForSEOCitationSnapshot struct {
	CapturedAt     string `json:"captured_at"`
	Platform       string `json:"platform"`
	LocationCode   int    `json:"location_code"`
	LanguageCode   string `json:"language_code"`
	NoData         bool   `json:"no_data"`
	Mentions       *int64 `json:"mentions"`
	AISearchVolume *int64 `json:"ai_search_volume"`
}

type DataForSEOCitationReport struct {
	Snapshots []DataForSEOCitationSnapshot `json:"snapshots"`
	Truncated bool                         `json:"truncated"`
}

// GetDataForSEOCitations reads only local, site-scoped aggregates for the
// current connection. The caller must authorize site.view. Each row is one
// point-in-time observation, so repeated checks must not be added together.
func (s *Store) GetDataForSEOCitations(ctx context.Context, q DataForSEOCitationQuery) (DataForSEOCitationReport, error) {
	if q.SiteID == uuid.Nil || q.From.IsZero() || q.To.IsZero() || !q.From.Before(q.To) || q.To.Sub(q.From) > dataForSEOMaxAge ||
		(q.Platform != "" && q.Platform != "google" && q.Platform != "chat_gpt") ||
		q.LocationCode < 0 || q.LocationCode > math.MaxInt32 || q.Limit < 0 || q.Limit > dataForSEOMaxSnapshots ||
		(q.LanguageCode != "" && !dataForSEOLanguageCode.MatchString(q.LanguageCode)) {
		return DataForSEOCitationReport{}, ErrInvalidDataForSEOCitationQuery
	}
	if q.Limit == 0 {
		q.Limit = 30
	}
	from := q.From.UTC()
	if cutoff := time.Now().UTC().Add(-dataForSEOMaxAge); from.Before(cutoff) {
		from = cutoff
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT d.captured_at, d.platform, d.location_code, d.language_code, d.mentions, d.ai_search_volume
		FROM dataforseo_citation_snapshots d
		JOIN sites s ON s.id = d.site_id AND s.domain = d.domain
		JOIN tenants t ON t.id = d.tenant_id
		LEFT JOIN site_tenants st ON st.site_id = s.id
		JOIN dataforseo_connections c ON c.tenant_id = t.id AND c.revision = d.revision
		WHERE d.site_id = ? AND d.captured_at >= ? AND d.captured_at < ?
		  AND (st.tenant_id = t.id OR (st.tenant_id IS NULL AND t.is_default))
		  AND NOT EXISTS (SELECT 1 FROM tenant_archives a WHERE a.tenant_id = t.id)
		  AND c.credentials_encrypted <> ''
		  AND (? = '' OR d.platform = ?)
		  AND (? = 0 OR d.location_code = ?)
		  AND (? = '' OR d.language_code = ?)
		ORDER BY d.captured_at DESC, d.request_id DESC LIMIT ?
	`, q.SiteID, from, q.To.UTC(), q.Platform, q.Platform, q.LocationCode, q.LocationCode, q.LanguageCode, q.LanguageCode, q.Limit+1)
	if err != nil {
		return DataForSEOCitationReport{}, err
	}
	defer rows.Close()

	result := DataForSEOCitationReport{Snapshots: []DataForSEOCitationSnapshot{}}
	for rows.Next() {
		if len(result.Snapshots) == q.Limit {
			result.Truncated = true
			break
		}
		var row DataForSEOCitationSnapshot
		var captured time.Time
		if err := rows.Scan(&captured, &row.Platform, &row.LocationCode, &row.LanguageCode, &row.Mentions, &row.AISearchVolume); err != nil {
			return DataForSEOCitationReport{}, err
		}
		row.CapturedAt = captured.UTC().Format(time.RFC3339Nano)
		row.NoData = row.Mentions == nil
		result.Snapshots = append(result.Snapshots, row)
	}
	if err := rows.Err(); err != nil {
		return DataForSEOCitationReport{}, err
	}
	return result, nil
}
