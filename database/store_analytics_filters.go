package database

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func (s *Store) buildSessionFilter(ctx context.Context, params api.AnalyticsParams, alias string) (string, []any, error) {
	return s.buildSessionCohortFilter(ctx, params.SiteID, params.Start, params.End, params.GoalIDs, params.FunnelIDs, alias)
}

func (s *Store) buildHitSessionFilter(ctx context.Context, params api.HitQueryParams, alias string) (string, []any, error) {
	return s.buildSessionCohortFilter(ctx, params.SiteID, params.Start, params.End, params.GoalIDs, params.FunnelIDs, alias)
}

func (s *Store) buildSessionCohortFilter(ctx context.Context, siteID uuid.UUID, start, end time.Time, goalIDs, funnelIDs []uuid.UUID, alias string) (string, []any, error) {
	if len(goalIDs) == 0 && len(funnelIDs) == 0 {
		return "", nil, nil
	}

	prefix := ""
	if alias != "" {
		prefix = alias + "."
	}

	var clauses []string
	var args []any

	if len(goalIDs) > 0 {
		goals, err := s.GetGoals(ctx, siteID)
		if err != nil {
			return "", nil, fmt.Errorf("failed to load goals: %w", err)
		}
		allowed := make(map[uuid.UUID]struct{}, len(goalIDs))
		for _, id := range goalIDs {
			allowed[id] = struct{}{}
		}

		var pathValues []string
		var eventValues []string
		for _, goal := range goals {
			if _, ok := allowed[goal.ID]; !ok {
				continue
			}
			switch goal.Type {
			case "path":
				pathValues = append(pathValues, goal.Value)
			case "event":
				eventValues = append(eventValues, goal.Value)
			}
		}

		if len(pathValues) == 0 && len(eventValues) == 0 {
			return " AND 1=0", nil, nil
		}

		subquery, subArgs := buildSessionUnionSubquery(siteID, start, end, pathValues, eventValues)
		clauses = append(clauses, fmt.Sprintf("%ssession_id IN (%s)", prefix, subquery))
		args = append(args, subArgs...)
	}

	if len(funnelIDs) > 0 {
		funnels, err := s.GetFunnels(ctx, siteID)
		if err != nil {
			return "", nil, fmt.Errorf("failed to load funnels: %w", err)
		}
		allowed := make(map[uuid.UUID]struct{}, len(funnelIDs))
		for _, id := range funnelIDs {
			allowed[id] = struct{}{}
		}

		var entryPathValues []string
		var entryEventValues []string
		for _, funnel := range funnels {
			if _, ok := allowed[funnel.ID]; !ok {
				continue
			}
			if len(funnel.Steps) == 0 {
				continue
			}
			first := funnel.Steps[0]
			switch first.Type {
			case "path":
				entryPathValues = append(entryPathValues, first.Value)
			case "event":
				entryEventValues = append(entryEventValues, first.Value)
			}
		}

		if len(entryPathValues) == 0 && len(entryEventValues) == 0 {
			return " AND 1=0", nil, nil
		}

		subquery, subArgs := buildSessionUnionSubquery(siteID, start, end, entryPathValues, entryEventValues)
		clauses = append(clauses, fmt.Sprintf("%ssession_id IN (%s)", prefix, subquery))
		args = append(args, subArgs...)
	}

	if len(clauses) == 0 {
		return "", nil, nil
	}

	return " AND " + strings.Join(clauses, " AND "), args, nil
}

func (s *Store) queryChartData(
	ctx context.Context,
	params api.AnalyticsParams,
	gridStart time.Time,
	gridEnd time.Time,
	truncUnit string,
	filterSQL string,
	filterArgs []any,
	useRollups bool,
	rollupKind rollupKind,
) (*sql.Rows, error) {
	if useRollups {
		return s.queryRollupChart(ctx, params.SiteID, gridStart, gridEnd, truncUnit, rollupKind)
	}

	bucketExpr := bucketSQL("timestamp", truncUnit)
	interval := bucketIntervalSQL(truncUnit)

	//nolint:gosec // interval/bucketExpr/filterSQL are derived from fixed allowlists
	chartQuery := fmt.Sprintf(`
	WITH time_range AS (
		SELECT unnest(generate_series(?::TIMESTAMP, ?::TIMESTAMP, %s)) as bucket
	),
	daily_hits AS (
		SELECT 
			%s::TIMESTAMP as bucket,
			COUNT(*) as pageviews,
			COUNT(DISTINCT session_id) as visitors
		FROM hits h
		WHERE h.site_id = ? AND h.timestamp >= ? AND h.timestamp <= ?%s
		GROUP BY bucket
	)
	SELECT 
		tr.bucket,
		COALESCE(dh.pageviews, 0),
		COALESCE(dh.visitors, 0)
	FROM time_range tr
	LEFT JOIN daily_hits dh ON tr.bucket = dh.bucket
	ORDER BY tr.bucket ASC;
	`, interval, bucketExpr, filterSQL)

	return s.db.QueryContext(ctx, chartQuery, append([]any{gridStart, gridEnd, params.SiteID, params.Start, params.End}, filterArgs...)...)
}

func (s *Store) queryKpis(
	ctx context.Context,
	params api.AnalyticsParams,
	filterSQL string,
	filterArgs []any,
	totalPageviews *int,
	uniqueSessions *int,
	bounceRate *float64,
	avgDuration *float64,
	pagesPerSession *float64,
) error {
	totals, err := s.queryRawSessionKpis(ctx, params, filterSQL, filterArgs)
	if err != nil {
		return err
	}

	*totalPageviews = totals.TotalPageviews
	*uniqueSessions = totals.UniqueSessions
	if totals.UniqueSessions == 0 {
		*bounceRate = 0
		*avgDuration = 0
		*pagesPerSession = 0
		return nil
	}

	*bounceRate = (float64(totals.BouncedSessions) / float64(totals.UniqueSessions)) * 100
	*avgDuration = totals.DurationSumSeconds / float64(totals.UniqueSessions)
	*pagesPerSession = float64(totals.TotalPageviews) / float64(totals.UniqueSessions)
	return nil
}

type sessionKpiTotals struct {
	TotalPageviews             int
	UniqueSessions             int
	BouncedSessions            int
	DurationSumSeconds         float64
	PaidSignalSessions         int
	PaidSignalMeasuredSessions int
}

func (s *Store) queryRawSessionKpis(
	ctx context.Context,
	params api.AnalyticsParams,
	filterSQL string,
	filterArgs []any,
) (sessionKpiTotals, error) {
	// Keep page_visible_time unmaterialized so DuckDB eliminates the join when
	// the site has no samples, and fold paid_click session flags into the
	// existing per-session aggregation instead of running two extra
	// COUNT(DISTINCT session_id) scans.
	//nolint:gosec // filterSQL is derived from a fixed allowlist
	kpiQuery := fmt.Sprintf(`
	WITH pages AS (
		SELECT h.site_id, h.session_id, h.page_id, COUNT(*) AS pvs,
			MIN(h.timestamp) AS first_hit, MAX(h.timestamp) AS last_hit,
			BOOL_OR(h.paid_click IS TRUE) AS has_paid,
			BOOL_OR(h.paid_click IS NOT NULL) AS has_paid_measured
		FROM hits h
		WHERE h.site_id = ? AND h.timestamp >= ? AND h.timestamp <= ?%s
		GROUP BY h.site_id, h.session_id, h.page_id
	), ordered_pages AS (
		SELECT *, COALESCE(LEAD(first_hit) OVER (PARTITION BY session_id ORDER BY first_hit, page_id),
			last_hit) AS next_hit
		FROM pages
	), session_metrics AS (
		SELECT h.session_id, SUM(h.pvs) AS pvs,
			SUM(COALESCE(%s, 0)) AS duration,
			BOOL_OR(h.has_paid) AS has_paid,
			BOOL_OR(h.has_paid_measured) AS has_paid_measured
		FROM ordered_pages h %s
		GROUP BY h.session_id
	)
	SELECT COALESCE(SUM(pvs), 0), COUNT(session_id), COUNT(*) FILTER (WHERE pvs = 1),
		COALESCE(SUM(duration), 0),
		COUNT(*) FILTER (WHERE has_paid),
		COUNT(*) FILTER (WHERE has_paid_measured)
	FROM session_metrics
	`, filterSQL, triangulatedPageDurationSQL("v.visible_ms", "h.first_hit", "h.next_hit"), pageVisibleTimeJoin)

	cacheKey := ""
	if filterSQL == "" {
		cacheKey = "raw_session_kpis"
	}
	var totals sessionKpiTotals
	args := append([]any{params.SiteID, params.Start, params.End}, filterArgs...)
	err := s.queryAnalyticsRow(ctx, cacheKey, kpiQuery, args,
		&totals.TotalPageviews,
		&totals.UniqueSessions,
		&totals.BouncedSessions,
		&totals.DurationSumSeconds,
		&totals.PaidSignalSessions,
		&totals.PaidSignalMeasuredSessions,
	)
	return totals, err
}

func (s *Store) queryUTMKpis(
	ctx context.Context,
	params api.AnalyticsParams,
	filterSQL string,
	filterArgs []any,
	stats *api.SiteStats,
) error {
	//nolint:gosec // filterSQL and utmHasValueSQL come from fixed allowlists
	utmQuery := fmt.Sprintf(`
		SELECT
			COUNT(*) FILTER (WHERE %s),
			COUNT(*) FILTER (WHERE %s),
			COUNT(*) FILTER (WHERE %s),
			COUNT(*) FILTER (WHERE %s),
			COUNT(*) FILTER (WHERE %s)
		FROM hits h
		WHERE h.site_id = ? AND h.timestamp >= ? AND h.timestamp <= ?%s
	`,
		utmHasValueSQL("h.utm_campaign"),
		utmHasValueSQL("h.utm_content"),
		utmHasValueSQL("h.utm_medium"),
		utmHasValueSQL("h.utm_source"),
		utmHasValueSQL("h.utm_term"),
		filterSQL,
	)
	cacheKey := ""
	if filterSQL == "" {
		cacheKey = "utm_kpis"
	}
	args := append([]any{params.SiteID, params.Start, params.End}, filterArgs...)
	return s.queryAnalyticsRow(ctx, cacheKey, utmQuery, args,
		&stats.UTMCampaignHits,
		&stats.UTMContentHits,
		&stats.UTMMediumHits,
		&stats.UTMSourceHits,
		&stats.UTMTermHits,
	)
}

// queryAIKpis computes AI bot hits and AI referral visits for comparison
// windows where querySiteDimensionLists does not run.
func (s *Store) queryAIKpis(
	ctx context.Context,
	params api.AnalyticsParams,
	filterSQL string,
	filterArgs []any,
	stats *api.SiteStats,
) error {
	// Group raw agents and referrers first so classification runs once per
	// distinct value and the distinct-session join touches only AI referrals.
	//nolint:gosec // filterSQL is derived from a fixed allowlist
	aiQuery := fmt.Sprintf(`
		WITH raw_agg AS MATERIALIZED (
			SELECT
				CASE WHEN GROUPING(user_agent) = 0 THEN 'ua' ELSE 'ref' END AS kind,
				user_agent,
				referrer,
				COUNT(*) AS cnt
			FROM hits h
			WHERE h.site_id = ? AND h.timestamp >= ? AND h.timestamp <= ?%s
			GROUP BY GROUPING SETS ((user_agent), (referrer))
		),
		ai_refs AS MATERIALIZED (
			SELECT referrer
			FROM (
				SELECT referrer, hk_ai_source(referrer) AS ai_source
				FROM raw_agg
				WHERE kind = 'ref' AND referrer IS NOT NULL AND referrer <> ''
			)
			WHERE ai_source IS NOT NULL
		)
		SELECT
			(
				SELECT COALESCE(SUM(cnt), 0)::BIGINT
				FROM raw_agg
				WHERE kind = 'ua' AND hk_ai_bot(user_agent) IS NOT NULL
			) AS ai_bot_hits,
			(
				SELECT COUNT(DISTINCT h.session_id)::BIGINT
				FROM hits h
				SEMI JOIN ai_refs r ON r.referrer = h.referrer
				WHERE h.site_id = ? AND h.timestamp >= ? AND h.timestamp <= ?%s
			) AS ai_source_visits
	`, filterSQL, filterSQL)

	cacheKey := ""
	if filterSQL == "" {
		cacheKey = "ai_kpis"
	}
	args := make([]any, 0, 6+len(filterArgs)*2)
	args = append(args, params.SiteID, params.Start, params.End)
	args = append(args, filterArgs...)
	args = append(args, params.SiteID, params.Start, params.End)
	args = append(args, filterArgs...)
	return s.queryAnalyticsRow(ctx, cacheKey, aiQuery, args, &stats.AIBotHits, &stats.AISourceVisits)
}

func buildPlaceholders(count int) string {
	if count <= 0 {
		return ""
	}
	return strings.TrimRight(strings.Repeat("?,", count), ",")
}

func buildSessionUnionSubquery(siteID uuid.UUID, start time.Time, end time.Time, pathValues []string, eventValues []string) (string, []any) {
	var parts []string
	var args []any

	if len(pathValues) > 0 {
		parts = append(parts, buildSessionValueSubquery("hits", "path", len(pathValues)))
		args = append(args, siteID, start, end)
		for _, value := range pathValues {
			args = append(args, value)
		}
	}

	if len(eventValues) > 0 {
		parts = append(parts, buildSessionValueSubquery("events", "name", len(eventValues)))
		args = append(args, siteID, start, end)
		for _, value := range eventValues {
			args = append(args, value)
		}
	}

	return strings.Join(parts, " UNION "), args
}

func buildSessionValueSubquery(table string, field string, valueCount int) string {
	placeholders := buildPlaceholders(valueCount)
	//nolint:gosec // table/field are fixed allowlists in call sites
	return fmt.Sprintf(
		"SELECT DISTINCT session_id FROM %s WHERE site_id = ? AND timestamp >= ? AND timestamp <= ? AND %s IN (%s)",
		table,
		field,
		placeholders,
	)
}

func (s *Store) querySeriesCounts(ctx context.Context, table string, valueField string, values []string, params api.AnalyticsParams, truncUnit string) (map[time.Time]int, error) {
	result := make(map[time.Time]int)
	if len(values) == 0 {
		return result, nil
	}

	// One target per selected goal, including definitions that share a value.
	// Keep the goal ordinal in the distinct key to match per-goal rollups.
	args := []any{values, params.SiteID, params.Start, params.End}

	cohort := ""
	if filterSQL, filterArgs := buildHitFilters(params.Filters, "h"); filterSQL != "" {
		cohort = " AND session_id IN (SELECT h.session_id FROM hits h WHERE h.site_id = ? AND h.timestamp >= ? AND h.timestamp <= ?" + filterSQL + ")"
		args = append(args, params.SiteID, params.Start, params.End)
		args = append(args, filterArgs...)
	}
	bucketExpr := bucketSQL("timestamp", truncUnit)

	//nolint:gosec // table/valueField/bucketExpr are from fixed allowlists
	query := fmt.Sprintf(`
		SELECT %s AS bucket, COUNT(DISTINCT (session_id, selected.goal_no)) AS conversions
		FROM %s
		JOIN UNNEST(?::VARCHAR[]) WITH ORDINALITY AS selected(target, goal_no) ON %s = selected.target
		WHERE site_id = ? AND timestamp >= ? AND timestamp <= ?%s
		GROUP BY bucket
		ORDER BY bucket
	`, bucketExpr, table, valueField, cohort)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var bucket time.Time
		var count int
		if err := rows.Scan(&bucket, &count); err != nil {
			return nil, err
		}
		result[truncToUnit(bucket, truncUnit)] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read conversion count rows: %w", err)
	}

	return result, nil
}
