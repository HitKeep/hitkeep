package database

import (
	"context"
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
		SELECT DISTINCT s.id, s.domain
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
		if err := rows.Scan(&site.SiteID, &site.Domain); err != nil {
			return nil, err
		}
		sites = append(sites, site)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return sites, nil
}

func (s *Store) CanAccessSiteForReports(ctx context.Context, userID, siteID uuid.UUID) (bool, error) {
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
