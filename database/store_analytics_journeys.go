package database

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"hitkeep/api"
)

// GetEntryJourneys applies dimensions to the first hit after finding its successor.
// Earlier hits disqualify sessions already in progress at the start of the report.
func (s *Store) GetEntryJourneys(ctx context.Context, p api.AnalyticsParams, goalID *uuid.UUID, limit int) (*api.EntryJourneysResponse, error) {
	if limit <= 0 {
		limit = 20
	}
	hitFilters, channelFilter, channelArgs := splitChannelFilters(p.Filters, "c.channel")
	dimensions, dimArgs := buildHitFilters(hitFilters, "h")
	channelJoin := ""
	if channelFilter != "" {
		channelJoin = " JOIN (" + classifyChannelEntriesSQL("SELECT site_id, session_id, struct_pack("+channelFields+") AS entry FROM first_hits") + ") c USING (site_id, session_id)"
		dimensions += channelFilter
		dimArgs = append(dimArgs, channelArgs...)
	}
	cohort, cohortArgs, err := s.buildSessionFilter(ctx, p, "h")
	if err != nil {
		return nil, err
	}
	selectCols := "h.site_id, h.session_id, h.page_id, h.timestamp, h.path, h.referrer, h.utm_source"
	if dimensions != "" {
		selectCols = "h.*"
	}
	nextExpr := "LEAD(h.path) OVER session_order"
	if goalID != nil {
		nextExpr = "NULL::VARCHAR"
	}
	//nolint:gosec // SQL fragments are allowlisted constants and query values remain parameterized.
	query := `
		WITH first_hits AS (
			SELECT ` + selectCols + `, ` + nextExpr + ` AS next_path, LEAD(h.timestamp) OVER session_order AS next_ts
			FROM hits h
			ANTI JOIN (
				SELECT session_id FROM hits
				WHERE site_id = ? AND timestamp < ?
			) prior ON prior.session_id = h.session_id
			WHERE h.site_id = ? AND h.timestamp BETWEEN ? AND ?
			WINDOW session_order AS (PARTITION BY h.session_id ORDER BY h.timestamp, h.page_id, h.id, h.rowid)
			QUALIFY ROW_NUMBER() OVER session_order = 1
		), filtered_hits AS MATERIALIZED (
			SELECT h.site_id, h.session_id, h.timestamp AS entry_ts, h.path AS landing_path, h.next_path, h.utm_source, h.referrer,
			       ` + triangulatedPageDurationSQL("v.visible_ms", "h.timestamp", "h.next_ts") + ` AS duration_s
			FROM first_hits h ` + channelJoin + pageVisibleTimeJoin + `
			WHERE 1=1` + dimensions + cohort + `
		), entry_refs AS MATERIALIZED (
			SELECT referrer, hk_external_referrer(referrer, site_id) AS referrer_name
			FROM (SELECT DISTINCT referrer, site_id FROM filtered_hits WHERE NULLIF(TRIM(utm_source), '') IS NULL)
		), entries AS (
			SELECT h.session_id, h.entry_ts, h.landing_path, h.next_path, h.duration_s,
			       COALESCE(NULLIF(TRIM(h.utm_source), ''), r.referrer_name, '(Direct)') AS entry_source
			FROM filtered_hits h
			LEFT JOIN entry_refs r ON r.referrer IS NOT DISTINCT FROM h.referrer
		)`
	args := append([]any{p.SiteID, p.Start, p.SiteID, p.Start, p.End}, dimArgs...)
	args = append(args, cohortArgs...)
	if goalID == nil {
		query += `
			SELECT entry_source, landing_path, next_path, COUNT(*) AS sessions, 0,
			       100.0 * COUNT(*) / SUM(COUNT(*)) OVER (PARTITION BY entry_source, landing_path), median(duration_s)
			FROM entries
			GROUP BY entry_source, landing_path, next_path`
	} else {
		query += `, target AS (
				SELECT type, value FROM goals WHERE site_id = ? AND id = ?
			), matches AS (
				SELECT h.session_id, MAX(h.timestamp) AS last_match
				FROM hits h, target
				WHERE h.site_id = ? AND h.timestamp BETWEEN ? AND ? AND target.type = 'path' AND h.path = target.value
				GROUP BY h.session_id
				UNION ALL
				SELECT e.session_id, MAX(e.timestamp)
				FROM events e, target
				WHERE e.site_id = ? AND e.timestamp BETWEEN ? AND ? AND target.type = 'event' AND e.name = target.value
				GROUP BY e.session_id
			)
			SELECT entry_source, landing_path, NULL::VARCHAR AS next_path, COUNT(*) AS sessions,
			       COUNT(m.session_id), 100.0 * COUNT(m.session_id) / COUNT(*), median(duration_s)
			FROM entries e LEFT JOIN matches m ON m.session_id = e.session_id AND m.last_match >= e.entry_ts
			GROUP BY ALL`
		args = append(args, p.SiteID, *goalID, p.SiteID, p.Start, p.End, p.SiteID, p.Start, p.End)
	}
	query += ` ORDER BY sessions DESC, entry_source, landing_path, next_path NULLS LAST LIMIT ?`
	rows, err := s.db.QueryContext(ctx, query, append(args, min(limit, 100))...)
	if err != nil {
		return nil, fmt.Errorf("query entry journeys: %w", err)
	}
	defer rows.Close()
	result := &api.EntryJourneysResponse{Rows: []api.EntryJourney{}}
	for rows.Next() {
		var row api.EntryJourney
		if err := rows.Scan(&row.EntrySource, &row.LandingPath, &row.NextPath, &row.Sessions, &row.Completions, &row.Rate, &row.MedianDurationSeconds); err != nil {
			return nil, err
		}
		result.Rows = append(result.Rows, row)
	}
	return result, rows.Err()
}
