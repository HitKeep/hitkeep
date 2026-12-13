package database

import (
	"context"
	"database/sql"
	"time"

	"hitkeep/api"
)

// Keep the publication predicate identical for totals, series and rows.
// The dimension values are always bound, including sensitive query text.
// Cast the bounds, so DuckDB can push the DATE range through the join
// to the bulk facts even when the driver binds timestamp parameters.
func (p SearchConsolePerformanceParams) performanceFacts(key SearchConsoleV2Key, dataset string, start time.Time) (string, []any) {
	if key.Scope == SearchConsoleScopeGenerativeAI && start.Before(firstPerformanceAIDay) {
		start = firstPerformanceAIDay
	}
	from := `
		FROM search_console_v2_cells c
		JOIN search_console_v2_facts f USING (site_id, scope, generation, date, dataset)
		WHERE c.site_id = ? AND c.scope = ? AND c.property_uri = ? AND c.mapping_revision = ?
			AND c.published_at IS NOT NULL AND c.retired_at IS NULL
			AND c.dataset = ? AND c.date BETWEEN ?::DATE AND ?::DATE`
	args := []any{key.SiteID, key.Scope, key.PropertyURI, key.Revision, dataset, start, p.To}
	if p.Query != "" {
		from += " AND f.query = ?"
		args = append(args, p.Query)
	}
	if p.Page != "" {
		from += " AND f.page = ?"
		args = append(args, p.Page)
	}
	if p.Country != "" {
		from += " AND f.country = ?"
		args = append(args, p.Country)
	}
	if p.Device != "" {
		from += " AND f.device = ?"
		args = append(args, p.Device)
	}
	return from, args
}

const performanceMetricsSQL = `
	SUM(clicks)::BIGINT,
	SUM(impressions)::BIGINT,
	SUM(clicks)::DOUBLE / NULLIF(SUM(impressions), 0),
	SUM(position * impressions) / NULLIF(SUM(impressions) FILTER (WHERE position IS NOT NULL), 0)`

func (p SearchConsolePerformanceParams) readPerformanceSeries(ctx context.Context, tx *sql.Tx, key SearchConsoleV2Key, start time.Time, current, previous *searchConsolePeriod) error {
	from, args := p.performanceFacts(key, current.coverage.Dataset, start)
	// Two grouping sets compute the day and whole period independently in
	// one scan, so neither CTR nor position is an average of daily averages.
	//nolint:gosec // The predicate uses fixed SQL and bound values.
	rows, err := tx.QueryContext(ctx, `
		SELECT is_previous, report_day, `+performanceMetricsSQL+`
		FROM (
			SELECT c.date < ?::DATE AS is_previous, c.date AS report_day,
				f.clicks, f.impressions, f.position`+from+`
		) AS facts
		GROUP BY GROUPING SETS ((is_previous, report_day), (is_previous))`,
		append([]any{p.From}, args...)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var isPrevious bool
		var day sql.NullTime
		var metrics api.SearchConsolePerformanceMetrics
		if err := rows.Scan(&isPrevious, &day, &metrics.Clicks, &metrics.Impressions, &metrics.CTR, &metrics.AveragePosition); err != nil {
			return err
		}
		period, first := current, p.From
		if isPrevious {
			period, first = previous, start
		}
		if !day.Valid {
			period.overview = &metrics
			continue
		}
		index := int(day.Time.Sub(first) / (24 * time.Hour))
		point := &period.series[index]
		point.Status, point.Metrics = "available", &metrics
	}
	return rows.Err()
}

func (p SearchConsolePerformanceParams) readPerformanceRows(ctx context.Context, tx *sql.Tx, key SearchConsoleV2Key, table *api.SearchConsolePerformanceTable) error {
	from, args := p.performanceFacts(key, table.Coverage.Dataset, p.From)
	order := performanceSortColumns[p.Sort]
	if p.Direction == "desc" {
		order += " DESC"
	} else {
		order += " ASC"
	}
	if p.Sort != "value" {
		order += " NULLS LAST, 1 ASC"
	}

	//nolint:gosec // Dimension and sort expressions come from fixed allowlists.
	rows, err := tx.QueryContext(ctx, `
		SELECT `+performanceDimensions[p.Table]+", "+performanceMetricsSQL+from+`
		GROUP BY 1 ORDER BY `+order+`
		LIMIT ? OFFSET ?`, append(args, p.Limit+1, p.Offset)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if len(table.Rows) == p.Limit {
			table.HasMore = p.Offset+p.Limit <= SearchConsolePerformanceMaxOffset
			if !table.HasMore {
				table.Coverage.Partial = true
			}
			break
		}
		var row api.SearchConsolePerformanceRow
		if err := rows.Scan(&row.Value, &row.Clicks, &row.Impressions, &row.CTR, &row.AveragePosition); err != nil {
			return err
		}
		table.Rows = append(table.Rows, row)
	}
	return rows.Err()
}
