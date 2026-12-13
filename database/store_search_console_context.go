package database

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/searchconsole"
)

var ErrInvalidSearchConsoleContext = errors.New("invalid Search Console context range")

type SearchConsoleContextParams struct {
	From, To        time.Time
	MappingRevision uuid.UUID
}

func (p SearchConsoleContextParams) Valid() bool {
	dates := SearchConsolePerformanceParams{From: p.From, To: p.To}
	return p.MappingRevision != uuid.Nil && dates.Valid(SearchConsoleScopeOverall)
}

// GetSearchConsoleContext reads only the owning tenant's native activity.
// The caller checks site access and the current revision around this read.
func (s *Store) GetSearchConsoleContext(ctx context.Context, site api.Site, p SearchConsoleContextParams, now time.Time) (api.SearchConsoleContext, error) {
	_, latest, err := searchconsole.FinalWebDates(now, SearchConsoleScopeOverall)
	if err != nil {
		return api.SearchConsoleContext{}, err
	}
	if site.ID == uuid.Nil || !p.Valid() || p.To.After(latest) {
		return api.SearchConsoleContext{}, ErrInvalidSearchConsoleContext
	}
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		return api.SearchConsoleContext{}, err
	}
	days := int(p.To.Sub(p.From)/(24*time.Hour)) + 1
	report := api.SearchConsoleContext{
		MappingRevision: p.MappingRevision,
		From:            api.NewDateOnly(p.From),
		To:              api.NewDateOnly(p.To),
		Series:          make([]api.SearchConsoleContextPoint, days),
	}
	// Keep every requested label, but skip partially retained dates even
	// when their rows haven't been pruned yet. Advance in Pacific days.
	for i := range report.Series {
		report.Series[i].Date = api.NewDateOnly(p.From.AddDate(0, 0, i))
	}
	start := time.Date(p.From.Year(), p.From.Month(), p.From.Day(), 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, days)
	cutoff := RetentionCutoff(now, site.DataRetentionDays)
	for start.Before(end) && (start.Before(site.CreatedAt) || start.Before(cutoff)) {
		start = start.AddDate(0, 0, 1)
	}
	if site.CreatedAt.IsZero() || !start.Before(end) {
		return report, nil
	}

	// Keep the time predicates on the stored columns for zone-map pruning.
	// A fetch-only day has a request count but no evidence of sessions.

	//nolint:gosec // Only fixed AI classification CTEs are interpolated.
	query := `
		WITH scoped AS MATERIALIZED (
			SELECT (timestamp AT TIME ZONE 'America/Los_Angeles')::DATE AS activity_date,
				session_id, user_agent, referrer
			FROM hits
			WHERE site_id = $1 AND timestamp >= $2 AND timestamp < $3
		),
		` + aiClassificationCTEs(false) + `,
		daily_hits AS (
			SELECT activity_date, count(DISTINCT h.session_id) AS sessions,
				count(DISTINCT h.session_id) FILTER (WHERE r.ai_source IS NOT NULL) AS referrals,
				count(*) FILTER (WHERE a.ai_bot IS NOT NULL) AS tracked
			FROM scoped h
			LEFT JOIN ai_agents a ON a.user_agent IS NOT DISTINCT FROM h.user_agent
			LEFT JOIN ai_refs r ON r.referrer IS NOT DISTINCT FROM h.referrer
			GROUP BY activity_date
		),
		daily_fetches AS (
			SELECT (timestamp AT TIME ZONE 'America/Los_Angeles')::DATE AS activity_date,
				count(*) AS fetched
			FROM ai_fetches
			WHERE site_id = $1 AND timestamp >= $2 AND timestamp < $3
			GROUP BY activity_date
		)
		SELECT activity_date, sessions, referrals, coalesce(tracked, 0) + coalesce(fetched, 0)
		FROM daily_hits FULL JOIN daily_fetches USING (activity_date)`
	rows, err := s.db.QueryContext(ctx, query, site.ID, start.UTC(), end.UTC())
	if err != nil {
		return api.SearchConsoleContext{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var date time.Time
		var point api.SearchConsoleContextPoint
		if err := rows.Scan(&date, &point.Sessions, &point.AIReferrals, &point.AIRequests); err != nil {
			return api.SearchConsoleContext{}, err
		}
		if date.Before(p.From) || date.After(p.To) {
			return api.SearchConsoleContext{}, errors.New("unexpected Search Console context date")
		}
		point.Date = api.NewDateOnly(date)
		report.Series[int(date.Sub(p.From)/(24*time.Hour))] = point
	}
	if err := rows.Err(); err != nil {
		return api.SearchConsoleContext{}, err
	}
	return report, nil
}
