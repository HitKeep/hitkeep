package database

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

type reportAccessibleSite struct {
	SiteID uuid.UUID
	Domain string
}

func (s *Store) listReportAccessibleSites(ctx context.Context, userID uuid.UUID) ([]reportAccessibleSite, error) {
	defaultTenantID, err := s.GetDefaultTenantID(ctx)
	if err != nil {
		return nil, err
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT s.id, s.domain, tm.tenant_id
		FROM sites s
		LEFT JOIN site_tenants st ON st.site_id = s.id
		JOIN tenant_members tm ON tm.tenant_id = COALESCE(st.tenant_id, ?) AND tm.user_id = ?
		LEFT JOIN tenant_archives ta ON ta.tenant_id = tm.tenant_id
		LEFT JOIN site_members sm ON sm.site_id = s.id AND sm.user_id = ?
		WHERE ta.tenant_id IS NULL
		  AND (s.user_id = ? OR sm.user_id IS NOT NULL)
		ORDER BY s.domain ASC
	`, defaultTenantID, userID, userID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	sites := make([]reportAccessibleSite, 0)
	for rows.Next() {
		var site reportAccessibleSite
		var teamID uuid.UUID
		if err := rows.Scan(&site.SiteID, &site.Domain, &teamID); err != nil {
			return nil, err
		}
		if !TeamSSOBlocked(ctx, teamID) {
			sites = append(sites, site)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return sites, nil
}

func (s *Store) CanAccessSiteForReports(ctx context.Context, userID, siteID uuid.UUID) (bool, error) {
	if HasSSORestrictions(ctx) {
		if _, _, err := s.GetLiveSite(ctx, siteID); err != nil {
			return false, err
		}
	}
	defaultTenantID, err := s.GetDefaultTenantID(ctx)
	if err != nil {
		return false, err
	}

	var count int
	err = s.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM sites s
		LEFT JOIN site_tenants st ON st.site_id = s.id
		JOIN tenant_members tm ON tm.tenant_id = COALESCE(st.tenant_id, ?) AND tm.user_id = ?
		LEFT JOIN tenant_archives ta ON ta.tenant_id = tm.tenant_id
		LEFT JOIN site_members sm ON sm.site_id = s.id AND sm.user_id = ?
		WHERE s.id = ?
		  AND ta.tenant_id IS NULL
		  AND (s.user_id = ? OR sm.user_id IS NOT NULL)
	`, defaultTenantID, userID, userID, siteID, userID).Scan(&count)
	if err != nil {
		return false, err
	}

	return count > 0, nil
}

type ReportStatsSections struct {
	Rankings bool
	Goals    bool
}

// GetReportStats reads one authorized site and period. The report builder
// requests rankings only for the current single-site summary.
func (s *Store) GetReportStats(ctx context.Context, params api.AnalyticsParams, sections ReportStatsSections) (*api.SiteStats, error) {
	filterSQL, filterArgs := buildReportHitFilters(params.Filters, "h", params.UTMOverview)
	sessionSQL, sessionArgs, err := s.buildSessionFilter(ctx, params, "h")
	if err != nil {
		return nil, err
	}
	filterSQL += sessionSQL
	filterArgs = append(filterArgs, sessionArgs...)

	stats := &api.SiteStats{}
	if err := s.queryKpis(ctx, params, filterSQL, filterArgs, &stats.TotalPageviews, &stats.UniqueSessions,
		&stats.BounceRate, &stats.AvgSessionDuration, &stats.PagesPerSession); err != nil {
		return nil, fmt.Errorf("query report KPIs: %w", err)
	}
	unit := truncUnitForRange(params.Start, params.End)
	first, last := fullImportedDates(params.Start, params.End)
	includeImports := canIncludeImportedSiteAggregates(params, unit) && !last.Before(first)
	if includeImports {
		var pageviews, visits, bounces, duration sql.NullInt64
		if err := s.db.QueryRowContext(ctx, `
			SELECT SUM(pageviews), SUM(visits), SUM(bounces), SUM(visit_duration)
			FROM imported_traffic_daily
			WHERE site_id = ? AND date BETWEEN CAST(? AS DATE) AND CAST(? AS DATE)
		`, params.SiteID, first, last).Scan(&pageviews, &visits, &bounces, &duration); err != nil {
			return nil, fmt.Errorf("query imported report traffic: %w", err)
		}
		addImportedTraffic(stats, pageviews, visits, bounces, duration)
	}
	if sections.Rankings {
		if err := s.queryReportRankings(ctx, params, filterSQL, filterArgs, includeImports, first, last, stats); err != nil {
			return nil, fmt.Errorf("query report rankings: %w", err)
		}
	}
	if sections.Goals {
		if err := s.querySiteGoals(ctx, params, unit, filterSQL, filterArgs, stats); err != nil {
			return nil, err
		}
	}
	return stats, nil
}

func (s *Store) queryReportRankings(ctx context.Context, params api.AnalyticsParams, filterSQL string, filterArgs []any, includeImports bool, first, last time.Time, stats *api.SiteStats) error {
	// Classify each distinct tracked referrer once. Rank after merging all
	// eligible counts so a page outside either source's top five can still win.
	// Separate LIMITs let DuckDB use two top-N heaps instead of a window sort.
	//nolint:gosec // filterSQL comes from the analytics filter allowlist.
	query := fmt.Sprintf(`
		WITH tracked AS (
			SELECT GROUPING(h.path) = 0 AS is_page, h.path, h.referrer, COUNT(*) AS views
			FROM hits h
			WHERE h.site_id = ? AND h.timestamp >= ? AND h.timestamp <= ?%s
			GROUP BY GROUPING SETS ((h.path), (h.referrer))
		), named AS (
			SELECT CASE WHEN is_page THEN 'page' ELSE 'source' END AS dimension,
				CASE WHEN is_page THEN path ELSE hk_external_referrer(referrer, ?::UUID) END AS name, views
			FROM tracked
			UNION ALL
			SELECT dimension, name, pageviews FROM imported_dimension_daily
			WHERE ? AND site_id = ? AND date BETWEEN CAST(? AS DATE) AND CAST(? AS DATE)
				AND dimension IN ('page', 'source')
				AND (dimension <> 'source' OR hk_external_referrer(name, site_id) IS NOT NULL)
		), totals AS MATERIALIZED (
			SELECT dimension, name, SUM(views) AS total FROM named
			WHERE name IS NOT NULL GROUP BY dimension, name
		)
		(SELECT * FROM totals WHERE dimension = 'page' ORDER BY total DESC, name LIMIT 5)
		UNION ALL
		(SELECT * FROM totals WHERE dimension = 'source' ORDER BY total DESC, name LIMIT 5)
		ORDER BY dimension, total DESC, name
	`, filterSQL)
	args := append([]any{params.SiteID, params.Start, params.End}, filterArgs...)
	args = append(args, params.SiteID, includeImports, params.SiteID, first, last)
	cacheKey := ""
	if filterSQL == "" {
		cacheKey = "report_rankings"
	}
	rows, err := s.queryAnalyticsRows(ctx, cacheKey, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var dimension string
		var metric api.MetricStat
		if err := rows.Scan(&dimension, &metric.Name, &metric.Value); err != nil {
			return err
		}
		if dimension == "page" {
			stats.TopPages = append(stats.TopPages, metric)
		} else {
			stats.TopReferrers = append(stats.TopReferrers, metric)
		}
	}
	return rows.Err()
}

// GetDailyPageviewsForPeriod returns observed daily buckets only. Daily rollups
// and imported aggregates both use UTC. A local date that spans parts of two
// buckets cannot be reconstructed from them, so omit that chart.
func (s *Store) GetDailyPageviewsForPeriod(ctx context.Context, siteID uuid.UUID, start, end time.Time) ([]api.ChartDataPoint, error) {
	if !end.After(start) || !start.Equal(dateOnly(start.UTC())) || !end.Equal(dateOnly(end.UTC())) {
		return nil, nil
	}
	start, end = start.UTC(), end.UTC()
	if err := s.refreshDirtyRollupsInRange(ctx, siteID, dirtyRollupHit, rollupDaily, start, end.Add(-time.Nanosecond)); err != nil {
		return nil, fmt.Errorf("refresh daily hit rollups: %w", err)
	}

	// Match the KPI population for complete unfiltered days. Do not generate
	// dates for missing rows, since missing coverage is different from zero.
	rows, err := s.db.QueryContext(ctx, `
		SELECT bucket, SUM(pageviews)
		FROM (
			SELECT bucket, pageviews FROM hit_rollups_daily
			WHERE site_id = ? AND bucket >= ? AND bucket < ?
			UNION ALL
			SELECT date AS bucket, pageviews FROM imported_traffic_daily
			WHERE site_id = ? AND date >= ? AND date < ?
		) AS daily
		GROUP BY bucket ORDER BY bucket
	`, siteID, start, end, siteID, start, end)
	if err != nil {
		return nil, fmt.Errorf("query daily pageviews: %w", err)
	}
	defer rows.Close()

	var result []api.ChartDataPoint
	for rows.Next() {
		var day api.ChartDataPoint
		if err := rows.Scan(&day.Time, &day.Pageviews); err != nil {
			return nil, fmt.Errorf("scan daily pageviews: %w", err)
		}
		result = append(result, day)
	}
	return result, rows.Err()
}
