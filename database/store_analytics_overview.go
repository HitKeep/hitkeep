package database

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

// GetSiteOverviewStats returns the lightweight analytics slice used by the multi-site overview.
func (s *Store) GetSiteOverviewStats(ctx context.Context, params api.AnalyticsParams) (*api.SiteOverviewStats, error) {
	stats := &api.SiteOverviewStats{
		SiteID:    params.SiteID,
		Status:    api.SiteOverviewStatsReady,
		ChartData: []api.ChartDataPoint{},
	}

	filterSQL, filterArgs := buildHitFilters(params.Filters, "h")
	sessionSQL, sessionArgs, err := s.buildSessionFilter(ctx, params, "h")
	if err != nil {
		return nil, err
	}
	filterSQL += sessionSQL
	filterArgs = append(filterArgs, sessionArgs...)

	truncUnit := truncUnitForRange(params.Start, params.End)
	rollupKind := rollupKindFromTruncUnit(truncUnit)
	gridStart := truncToUnit(params.Start.UTC(), truncUnit)
	gridEnd := truncToUnit(params.End.UTC(), truncUnit)
	useRollups := len(params.Filters) == 0 && canUseRollupsForTruncUnit(truncUnit)
	if sessionSQL != "" {
		useRollups = false
	}

	if err := s.queryOverviewKpis(ctx, params, filterSQL, filterArgs, stats); err != nil {
		return nil, fmt.Errorf("failed to calc overview KPIs: %w", err)
	}

	if useRollups {
		stats.ChartData, err = s.queryHybridChartData(ctx, params, truncUnit, rollupKind)
		if err != nil {
			return nil, fmt.Errorf("failed to query overview chart data: %w", err)
		}
	} else {
		rows, err := s.queryChartData(ctx, params, gridStart, gridEnd, truncUnit, filterSQL, filterArgs, useRollups, rollupKind)
		if err != nil {
			return nil, fmt.Errorf("failed to query overview chart data: %w", err)
		}
		defer rows.Close()

		for rows.Next() {
			var point api.ChartDataPoint
			if err := rows.Scan(&point.Time, &point.Pageviews, &point.Visitors); err != nil {
				return nil, err
			}
			stats.ChartData = append(stats.ChartData, point)
		}
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("failed to read overview chart data: %w", err)
		}
	}

	if err := s.augmentImportedSiteOverviewStats(ctx, params, truncUnit, stats); err != nil {
		return nil, err
	}

	return stats, nil
}

// queryOverviewKpis only needs the count of pageviews in each session.
// Duration, visible time and paid-click attribution belong to the full report.
func (s *Store) queryOverviewKpis(ctx context.Context, params api.AnalyticsParams, filterSQL string, filterArgs []any, stats *api.SiteOverviewStats) error {
	// #nosec G202 -- filters and session cohorts use fixed predicates and bound arguments.
	query := `
		SELECT coalesce(sum(views), 0), count(*), count(*) FILTER (WHERE views = 1)
		FROM (
			SELECT h.session_id, count(*) AS views
			FROM hits h WHERE h.site_id = ? AND h.timestamp >= ? AND h.timestamp <= ?` + filterSQL + `
			GROUP BY h.session_id
		) sessions`
	key := ""
	if filterSQL == "" {
		key = "overview_session_kpis"
	}
	args := append([]any{params.SiteID, params.Start, params.End}, filterArgs...)
	var bounces int
	if err := s.queryAnalyticsRow(ctx, key, query, args, &stats.TotalPageviews, &stats.UniqueSessions, &bounces); err != nil {
		return err
	}
	if stats.UniqueSessions > 0 {
		stats.BounceRate = float64(bounces) / float64(stats.UniqueSessions) * 100
	}
	return nil
}

// Limit the number of simultaneously grouped sites within a tenant.
const OverviewBatchSize = 16

// GetSitesOverviewStats reads unfiltered sites already authorized and resolved
// to this tenant. Group the range and its chart buckets separately: a session
// spanning buckets contributes one visit to the range and one to each bucket.
func (s *Store) GetSitesOverviewStats(ctx context.Context, ids []uuid.UUID, start, end time.Time) (map[uuid.UUID]*api.SiteOverviewStats, error) {
	if len(ids) > OverviewBatchSize {
		return nil, fmt.Errorf("overview batch exceeds %d sites", OverviewBatchSize)
	}
	stats := make(map[uuid.UUID]*api.SiteOverviewStats, len(ids))
	if len(ids) == 0 {
		return stats, nil
	}
	unit := truncUnitForRange(start, end)
	buckets := buildSeriesBuckets(start, end, unit)
	grid := make([]api.ChartDataPoint, len(buckets))
	index := make(map[time.Time]int, len(buckets))
	for i, bucket := range buckets {
		grid[i].Time = bucket
		index[bucket.UTC()] = i
	}
	for _, id := range ids {
		stats[id] = &api.SiteOverviewStats{SiteID: id, Status: api.SiteOverviewStatsReady, ChartData: slices.Clone(grid)}
	}
	bounces := make(map[uuid.UUID]int, len(ids))
	sites := duckDBUUIDs(ids)
	// #nosec G201 -- bucketSQL uses the fixed analytics interval allowlist.
	query := fmt.Sprintf(`
		WITH scoped AS (
			SELECT site_id, session_id, %s AS bucket
			FROM hits
			WHERE site_id IN (SELECT unnest(?::UUID[])) AND timestamp >= ? AND timestamp <= ?
		), sessions AS (
			SELECT site_id, session_id, bucket, count(*) AS views FROM scoped
			GROUP BY GROUPING SETS ((site_id, session_id, bucket), (site_id, session_id))
		)
		SELECT site_id, bucket, sum(views) AS pageviews, count(*) AS visitors, count(*) FILTER (WHERE views = 1) AS bounced
		FROM sessions GROUP BY site_id, bucket`, bucketSQL("timestamp", unit))
	args := []any{sites, start, end}
	if window := buildRollupWindow(start, end, unit); window.UseRollup {
		// Use raw counts for dirty buckets while facts remain. An empty
		// refresh preserves the stored snapshot on a single-site read.
		// #nosec G201 -- the query above and rollup kind are fixed SQL fragments.
		query = fmt.Sprintf(`
			WITH native AS (%s), snapshots AS (
				SELECT r.site_id, r.bucket::TIMESTAMPTZ AS bucket, r.pageviews, r.visitors, d.site_id IS NULL AS clean
				FROM hit_rollups_%s r
				LEFT JOIN rollup_dirty_buckets d ON d.site_id = r.site_id AND d.bucket = r.bucket
					AND d.rollup_type = 'hit' AND d.bucket_unit = ?
				WHERE r.site_id IN (SELECT unnest(?::UUID[])) AND r.bucket BETWEEN ? AND ?
			)
			SELECT site_id, bucket,
			       IF(s.clean OR n.site_id IS NULL, s.pageviews, n.pageviews),
			       IF(s.clean OR n.site_id IS NULL, s.visitors, n.visitors),
			       coalesce(n.bounced, 0)
			FROM native n FULL JOIN snapshots s USING (site_id, bucket)`, query, rollupKindFromTruncUnit(unit))
		args = append(args, unit, sites, window.FullStart, window.FullEnd)
	}
	err := s.QueryList(ctx, query, func(rows *sql.Rows) error {
		var id uuid.UUID
		var bucket sql.NullTime
		var views, visits, bounced int
		if err := rows.Scan(&id, &bucket, &views, &visits, &bounced); err != nil {
			return err
		}
		site := stats[id]
		if !bucket.Valid {
			site.TotalPageviews = views
			site.UniqueSessions = visits
			bounces[id] = bounced
		} else if i, found := index[bucket.Time.UTC()]; found {
			site.ChartData[i].Pageviews = views
			site.ChartData[i].Visitors = visits
		}
		return nil
	}, args...)
	if err != nil {
		return nil, fmt.Errorf("query native overview: %w", err)
	}

	first, last := fullImportedDates(start, end)
	if canIncludeImportedTruncUnit(unit) && !last.Before(first) {
		// #nosec G201 -- only the day and month buckets support imported data.
		query := fmt.Sprintf(`
			SELECT site_id, %s AS bucket, sum(pageviews), sum(visits), sum(visitors), sum(bounces)
			FROM imported_traffic_daily
			WHERE site_id IN (SELECT unnest(?::UUID[])) AND date BETWEEN ?::DATE AND ?::DATE
			GROUP BY site_id, bucket`, bucketSQL("date", unit))
		err := s.QueryList(ctx, query, func(rows *sql.Rows) error {
			var id uuid.UUID
			var bucket time.Time
			var views, visits, visitors, bounced int
			if err := rows.Scan(&id, &bucket, &views, &visits, &visitors, &bounced); err != nil {
				return err
			}
			site := stats[id]
			site.TotalPageviews += views
			site.UniqueSessions += visits
			bounces[id] += bounced
			if i, found := index[bucket.UTC()]; found {
				site.ChartData[i].Pageviews += views
				site.ChartData[i].Visitors += visitors
			}
			return nil
		}, sites, first, last)
		if err != nil {
			return nil, fmt.Errorf("query imported overview: %w", err)
		}
	}
	for id, site := range stats {
		if site.UniqueSessions > 0 {
			site.BounceRate = float64(bounces[id]) / float64(site.UniqueSessions) * 100
		}
	}
	return stats, nil
}
