//go:build billing

package database

import (
	"context"
	"fmt"
	"time"

	"hitkeep/api"
)

// CloudSetupCohorts reads only the regional control store. The first server
// verification anchors each workspace, even if a retry used a different key.
// Site and hit writes are best effort, so count them independently.
func (s *Store) CloudSetupCohorts(ctx context.Context, now time.Time) ([]api.CloudSetupCohort, error) {
	const minimum = 5
	rows, err := s.db.QueryContext(ctx, `
		WITH milestones AS (
			SELECT tenant_id,
				min(occurred_at) FILTER (WHERE event_name = ?) AS verified,
				min(occurred_at) FILTER (WHERE event_name = ?) AS first_site,
				min(occurred_at) FILTER (WHERE event_name = ?) AS first_hit
			FROM cloud_conversion_events
			GROUP BY tenant_id
		), bounds AS (
			SELECT date_trunc('week', ?::TIMESTAMP) - INTERVAL 7 DAY AS mature_before
		)
		SELECT date_trunc('week', verified) AS week_start, count(*),
			count(*) FILTER (WHERE first_site >= verified AND first_site < verified + INTERVAL 7 DAY),
			count(*) FILTER (WHERE first_hit >= verified AND first_hit < verified + INTERVAL 7 DAY)
		FROM milestones CROSS JOIN bounds
		WHERE verified >= mature_before - INTERVAL 12 WEEK AND verified < mature_before
		GROUP BY week_start
		HAVING count(*) >= ?
		ORDER BY week_start DESC
	`, CloudConversionSignupVerified, CloudConversionFirstSiteCreated, CloudConversionFirstHitReceived, now.UTC(), minimum)
	if err != nil {
		return nil, fmt.Errorf("query cloud setup cohorts: %w", err)
	}
	defer rows.Close()

	// Hide small nonzero counts and counts revealing a small remainder by
	// subtraction. Keep a measured zero distinct from a suppressed value.
	small := func(n int) bool { return n != 0 && -minimum < n && n < minimum }
	cohorts := make([]api.CloudSetupCohort, 0)
	for rows.Next() {
		var c api.CloudSetupCohort
		var sites, hits int
		if err := rows.Scan(&c.WeekStart, &c.VerifiedWorkspaces, &sites, &hits); err != nil {
			return nil, fmt.Errorf("scan cloud setup cohort: %w", err)
		}
		if !small(hits) && !small(c.VerifiedWorkspaces-hits) {
			c.FirstHit7d = &hits
		}
		if !small(sites) && !small(c.VerifiedWorkspaces-sites) && (c.FirstHit7d == nil || !small(sites-hits)) {
			c.FirstSite7d = &sites
		}
		cohorts = append(cohorts, c)
	}
	return cohorts, rows.Err()
}
