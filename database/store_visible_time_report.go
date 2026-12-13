package database

import (
	"context"
	"fmt"
	"uuid"

	"hitkeep/api"
)

// GetVisibleTimePages ranks the busiest tracked paths, retaining views without a sample.
func (s *Store) GetVisibleTimePages(ctx context.Context, params api.AnalyticsParams) ([]api.VisibleTimePage, error) {
	pages, _, err := s.VisibleTimeCoverage(ctx, params)
	return pages, err
}

// VisibleTimeCoverage returns the busiest paths and the sample median across all paths in one scan.
func (s *Store) VisibleTimeCoverage(ctx context.Context, params api.AnalyticsParams) ([]api.VisibleTimePage, *float64, error) {
	filterSQL, filterArgs := buildHitFilters(params.Filters, "h")
	sessionSQL, sessionArgs, err := s.buildSessionFilter(ctx, params, "h")
	if err != nil {
		return nil, nil, err
	}
	return s.queryVisibleTimePages(ctx, params, filterSQL+sessionSQL, append(filterArgs, sessionArgs...), false)
}

func (s *Store) queryVisibleTimePages(ctx context.Context, params api.AnalyticsParams, filterSQL string, filterArgs []any, measuredOnly bool) ([]api.VisibleTimePage, *float64, error) {
	nilUUID := uuid.Nil().String()
	order := "tracked_views DESC"
	having := ""
	requireVis := ""
	if measuredOnly {
		order = "median_visible_ms DESC NULLS LAST"
		having = "HAVING COUNT(v.visible_ms) > 0"
		requireVis = " AND EXISTS (SELECT 1 FROM vis)"
	}
	//nolint:gosec // Filter, cohort, and ordering clauses come from fixed builders with bound values.
	query := fmt.Sprintf(`
		WITH vis AS MATERIALIZED (
			SELECT page_id, visible_ms
			FROM page_visible_time
			WHERE site_id = ?
		),
		pageviews AS (
			SELECT DISTINCT h.path, h.page_id,
				CASE WHEN h.page_id IS NULL OR h.page_id = ?::UUID THEN h.id END AS legacy_hit_id
			FROM hits h
			WHERE h.site_id = ? AND h.timestamp >= ? AND h.timestamp <= ?%s%s
		)
		SELECT GROUPING(p.path) = 1 AS overall, COALESCE(p.path, ''), AVG(v.visible_ms),
			MEDIAN(v.visible_ms) AS median_visible_ms, COUNT(v.visible_ms), COUNT(*) AS tracked_views
		FROM pageviews p
		LEFT JOIN vis v
			ON v.page_id = p.page_id AND p.legacy_hit_id IS NULL
		GROUP BY GROUPING SETS ((p.path), ())
		%s
		ORDER BY overall DESC, %s, p.path
		LIMIT 11
	`, requireVis, filterSQL, having, order)
	args := make([]any, 0, 5+len(filterArgs))
	args = append(args, params.SiteID, nilUUID, params.SiteID, params.Start, params.End)
	args = append(args, filterArgs...)
	cacheKey := ""
	if filterSQL == "" {
		if measuredOnly {
			cacheKey = "visible_time_measured"
		} else {
			cacheKey = "visible_time_all"
		}
	}
	rows, err := s.queryAnalyticsRows(ctx, cacheKey, query, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("query visible time by page: %w", err)
	}
	defer rows.Close()

	pages := []api.VisibleTimePage{}
	var median *float64
	for rows.Next() {
		var page api.VisibleTimePage
		var overall bool
		if err := rows.Scan(&overall, &page.Path, &page.AvgVisibleMS, &page.MedianVisibleMS, &page.MeasuredViews, &page.TrackedViews); err != nil {
			return nil, nil, fmt.Errorf("scan visible time by page: %w", err)
		}
		if overall {
			median = page.MedianVisibleMS
		} else {
			pages = append(pages, page)
		}
	}
	return pages, median, rows.Err()
}
