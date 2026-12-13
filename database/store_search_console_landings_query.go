package database

import (
	"context"
	"database/sql"

	"github.com/google/uuid"

	"hitkeep/api"
)

// Hits have no completeness checkpoint. Require evidence before the
// period (including after a reset), activity on every Pacific date, and
// an actual path observation. A missing hostname cannot prove a match.
func (w *landingWindow) checkHits(ctx context.Context, tx *sql.Tx, site api.Site, landing string) error {
	var current, previous bool
	err := tx.QueryRowContext(ctx, `
		WITH evidence AS (
			SELECT timestamp >= $3 AS recent,
				count(DISTINCT (timestamp AT TIME ZONE 'America/Los_Angeles')::DATE) = $5
				AND bool_and(hostname IS NOT DISTINCT FROM $6 AND session_id <> $7 AND path <> '')
				AND bool_or(regexp_extract(path, '^[^?#]*') = $8) AS covered
			FROM hits
			WHERE site_id = $1 AND timestamp >= $2 AND timestamp < $4
			GROUP BY recent
		)
		SELECT EXISTS (SELECT 1 FROM evidence WHERE recent AND covered)
				AND EXISTS (SELECT 1 FROM hits WHERE site_id = $1 AND timestamp < $3 AND hostname = $6),
			EXISTS (SELECT 1 FROM evidence WHERE NOT recent AND covered)
				AND EXISTS (SELECT 1 FROM hits WHERE site_id = $1 AND timestamp < $2 AND hostname = $6)`,
		site.ID, w.first, w.start, w.end, w.days, site.Domain, uuid.Nil, landing).Scan(&current, &previous)
	if err != nil {
		return err
	}
	return w.requireCoverage(current, previous)
}

// Match GetEntryJourneys' first-hit tie order and exclude sessions in
// progress at each period boundary. Session IDs can also be supplied by
// server ingest, so a fixed inactivity lookback would misclassify entries.
// Limit ordered aggregation to sessions that touched the path, retaining
// all their hits. Only the first hit determines whether a session qualifies.
func (w landingWindow) readOutcomes(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, landing string, goal api.Goal, report *api.SearchConsoleLandings) error {
	rows, err := tx.QueryContext(ctx, `
		WITH candidates AS (
			SELECT DISTINCT session_id FROM hits
			WHERE site_id = $1 AND timestamp >= $2 AND timestamp < $4
				AND regexp_extract(path, '^[^?#]*') = $5
		), sessions AS (
			SELECT session_id, timestamp >= $3 AS recent, min(timestamp) AS entry_ts,
				first(regexp_extract(path, '^[^?#]*') = $5 ORDER BY timestamp, page_id, id, rowid) AS selected_entry,
				count(*) AS views, max(timestamp) FILTER ($6 = 'path' AND path = $7) AS last_path
			FROM hits SEMI JOIN candidates USING (session_id)
			WHERE site_id = $1 AND timestamp >= $2 AND timestamp < $4
			GROUP BY session_id, recent
		), entries AS (
			SELECT s.* FROM sessions s
			ANTI JOIN hits prior ON prior.site_id = $1 AND prior.session_id = s.session_id
				AND prior.timestamp < $3 AND prior.timestamp < CASE WHEN s.recent THEN $3 ELSE $2 END
			WHERE s.selected_entry
		)
		SELECT recent, count(*), count(*) FILTER (views = 1),
			count(*) FILTER (last_path > entry_ts OR EXISTS (
				SELECT 1 FROM events e
				WHERE $6 = 'event' AND e.site_id = $1 AND e.name = $7
					AND e.timestamp >= $2 AND e.timestamp < $4
					AND e.session_id = s.session_id AND (e.timestamp >= $3) = s.recent
					AND e.timestamp > s.entry_ts
			))
		FROM entries s
		GROUP BY recent`, siteID, w.first, w.start, w.end, landing, goal.Type, goal.Value)
	if err != nil {
		return err
	}
	defer rows.Close()

	// A path may have been visited only as a subsequent page.
	if report.GoalID != nil {
		report.Current.GoalSessions = new(int64)
		if report.Previous != nil {
			report.Previous.GoalSessions = new(int64)
		}
	}
	for rows.Next() {
		var recent bool
		var sessions, onePage, reached int64
		if err := rows.Scan(&recent, &sessions, &onePage, &reached); err != nil {
			return err
		}
		period := &report.Current
		if !recent {
			period = report.Previous
		}
		period.Sessions, period.OnePageSessions = sessions, onePage
		period.OnePageRate = new(float64(onePage) / float64(sessions))
		if period.GoalSessions != nil {
			*period.GoalSessions = reached
		}
	}
	return rows.Err()
}
