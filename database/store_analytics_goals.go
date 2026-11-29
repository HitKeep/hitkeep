package database

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	json "hitkeep/jsonapi"
)

func (s *Store) GetGoalTimeseries(ctx context.Context, params api.AnalyticsParams, goalIDs []uuid.UUID) ([]api.GoalSeriesPoint, error) {
	goals, err := s.GetGoals(ctx, params.SiteID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch goals: %w", err)
	}
	if len(goals) == 0 {
		return []api.GoalSeriesPoint{}, nil
	}

	if len(goalIDs) > 0 {
		allowed := make(map[uuid.UUID]bool, len(goalIDs))
		for _, id := range goalIDs {
			allowed[id] = true
		}
		filtered := goals[:0]
		for _, goal := range goals {
			if allowed[goal.ID] {
				filtered = append(filtered, goal)
			}
		}
		goals = filtered
		if len(goals) == 0 {
			return []api.GoalSeriesPoint{}, nil
		}
	}

	var pathValues []string
	var eventValues []string
	for _, goal := range goals {
		if goal.Type == "path" {
			pathValues = append(pathValues, goal.Value)
		}
		if goal.Type == "event" {
			eventValues = append(eventValues, goal.Value)
		}
	}

	truncUnit := truncUnitForRange(params.Start, params.End)
	rollupKind := rollupKindFromTruncUnit(truncUnit)
	window := buildRollupWindow(params.Start, params.End, truncUnit)

	counts := make(map[time.Time]int)
	if window.UseRollup {
		if err := s.ensureGoalRollups(ctx, rollupKind, params.SiteID, window.FullStart, window.FullEnd); err != nil {
			return nil, err
		}
		rollupCounts, err := s.queryGoalRollupCounts(ctx, rollupKind, params.SiteID, window.FullStart, window.FullEnd, goalIDs)
		if err != nil {
			return nil, err
		}
		for bucket, count := range rollupCounts {
			counts[bucket] += count
		}
	}

	if window.Leading != nil {
		edgeParams := params
		edgeParams.Start = params.Start
		edgeParams.End = *window.Leading
		if len(pathValues) > 0 {
			pathCounts, err := s.querySeriesCounts(ctx, "hits", "path", pathValues, edgeParams, truncUnit)
			if err != nil {
				return nil, err
			}
			for bucket, count := range pathCounts {
				counts[bucket] += count
			}
		}
		if len(eventValues) > 0 {
			eventCounts, err := s.querySeriesCounts(ctx, "events", "name", eventValues, edgeParams, truncUnit)
			if err != nil {
				return nil, err
			}
			for bucket, count := range eventCounts {
				counts[bucket] += count
			}
		}
	}

	if window.Trailing != nil {
		edgeStart := *window.Trailing
		edgeParams := params
		edgeParams.Start = edgeStart
		edgeParams.End = params.End
		if len(pathValues) > 0 {
			pathCounts, err := s.querySeriesCounts(ctx, "hits", "path", pathValues, edgeParams, truncUnit)
			if err != nil {
				return nil, err
			}
			for bucket, count := range pathCounts {
				counts[bucket] += count
			}
		}
		if len(eventValues) > 0 {
			eventCounts, err := s.querySeriesCounts(ctx, "events", "name", eventValues, edgeParams, truncUnit)
			if err != nil {
				return nil, err
			}
			for bucket, count := range eventCounts {
				counts[bucket] += count
			}
		}
	}

	if canIncludeImportedSiteAggregates(params, truncUnit) && len(eventValues) > 0 {
		importedCounts, err := s.queryImportedEventGoalSeries(ctx, params, truncUnit, eventValues)
		if err != nil {
			return nil, err
		}
		for bucket, count := range importedCounts {
			counts[bucket] += count
		}
	}

	buckets := buildSeriesBuckets(params.Start, params.End, truncUnit)
	series := make([]api.GoalSeriesPoint, 0, len(buckets))
	for _, bucket := range buckets {
		series = append(series, api.GoalSeriesPoint{
			Time:        bucket,
			Conversions: counts[bucket],
		})
	}
	return series, nil
}

func (s *Store) GetFunnelTimeseries(ctx context.Context, params api.AnalyticsParams, funnelIDs []uuid.UUID) ([]api.FunnelSeriesPoint, error) {
	funnels, err := s.GetFunnels(ctx, params.SiteID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch funnels: %w", err)
	}
	if len(funnels) == 0 {
		return []api.FunnelSeriesPoint{}, nil
	}

	if len(funnelIDs) > 0 {
		allowed := make(map[uuid.UUID]bool, len(funnelIDs))
		for _, id := range funnelIDs {
			allowed[id] = true
		}
		filtered := funnels[:0]
		for _, funnel := range funnels {
			if allowed[funnel.ID] {
				filtered = append(filtered, funnel)
			}
		}
		funnels = filtered
		if len(funnels) == 0 {
			return []api.FunnelSeriesPoint{}, nil
		}
	}

	// Bucket aggregates cannot establish progression across bucket boundaries.
	truncUnit := truncUnitForRange(params.Start, params.End)
	entryCounts := make(map[time.Time]int)
	completionCounts := make(map[time.Time]int)
	for _, funnel := range funnels {
		if len(funnel.Steps) == 0 {
			continue
		}
		if err := s.accumulateOrderedFunnelSeries(ctx, params, funnel.Steps, truncUnit, entryCounts, completionCounts); err != nil {
			return nil, err
		}
	}

	buckets := buildSeriesBuckets(params.Start.UTC(), params.End.UTC(), truncUnit)
	series := make([]api.FunnelSeriesPoint, 0, len(buckets))
	for _, bucket := range buckets {
		series = append(series, api.FunnelSeriesPoint{
			Time:        bucket,
			Entries:     entryCounts[bucket],
			Completions: completionCounts[bucket],
		})
	}
	return series, nil
}

func (s *Store) GetFunnelStats(ctx context.Context, funnelID uuid.UUID, params api.AnalyticsParams) (*api.FunnelStats, error) {
	var funnel api.Funnel
	var stepsJSON []byte
	err := s.db.QueryRowContext(ctx, "SELECT id, name, CAST(steps AS VARCHAR) FROM funnels WHERE id = ? AND site_id = ?", funnelID, params.SiteID).Scan(&funnel.ID, &funnel.Name, &stepsJSON)
	if err != nil {
		return nil, fmt.Errorf("funnel not found: %w", err)
	}
	if err := json.Unmarshal(stepsJSON, &funnel.Steps); err != nil {
		return nil, err
	}

	stats := &api.FunnelStats{
		FunnelID: funnel.ID,
		Name:     funnel.Name,
		Steps:    make([]api.FunnelStepStats, len(funnel.Steps)),
	}

	counts, err := s.queryOrderedFunnelStepCounts(ctx, params, funnel.Steps)
	if err != nil {
		return nil, err
	}
	for i, step := range funnel.Steps {
		count := counts[i]
		dropoff := 0
		conversionRate := 0.0

		if i > 0 {
			prevCount := stats.Steps[i-1].Visitors
			dropoff = prevCount - count
			if prevCount > 0 {
				conversionRate = (float64(count) / float64(prevCount)) * 100
			}
		} else {
			conversionRate = 100.0
		}

		stats.Steps[i] = api.FunnelStepStats{
			StepIndex:      i,
			Name:           fmt.Sprintf("%s: %s", step.Type, step.Value),
			Visitors:       count,
			Dropoff:        dropoff,
			ConversionRate: conversionRate,
		}
	}
	if len(stats.Steps) > 0 {
		stats.TotalEntries = stats.Steps[0].Visitors
		stats.TotalCompletions = stats.Steps[len(stats.Steps)-1].Visitors
	}
	if stats.TotalEntries > 0 {
		stats.OverallConversionRate = (float64(stats.TotalCompletions) / float64(stats.TotalEntries)) * 100
	}

	return stats, nil
}

// GetComparisonStats uses the same period aggregates as the current report.
func (s *Store) GetComparisonStats(ctx context.Context, params api.AnalyticsParams) (*api.ComparisonStats, error) {
	params.Start, params.End = params.CompareStart, params.CompareEnd
	window, err := s.querySiteStatsWindow(ctx, params, SiteStatsSections{Chart: true, Goals: !params.UTMOverview}, true)
	if err != nil {
		return nil, err
	}

	stats := &api.ComparisonStats{
		TotalPageviews:     window.TotalPageviews,
		UniqueSessions:     window.UniqueSessions,
		BounceRate:         window.BounceRate,
		AvgSessionDuration: window.AvgSessionDuration,
		PagesPerSession:    window.PagesPerSession,
		ChartData:          window.ChartData,
		AIBotHits:          window.AIBotHits,
		AISourceVisits:     window.AISourceVisits,
		UTMCampaignHits:    window.UTMCampaignHits,
		UTMContentHits:     window.UTMContentHits,
		UTMMediumHits:      window.UTMMediumHits,
		UTMSourceHits:      window.UTMSourceHits,
		UTMTermHits:        window.UTMTermHits,

		PaidSignalSessions:         window.PaidSignalSessions,
		PaidSignalMeasuredSessions: window.PaidSignalMeasuredSessions,
	}
	for _, goal := range window.Goals {
		stats.Goals = append(stats.Goals, goal)
		stats.TotalConversions += goal.Conversions
	}
	return stats, nil
}

func (s *Store) queryGoalConversions(
	ctx context.Context,
	params api.AnalyticsParams,
	table string,
	column string,
	counts map[string]int,
	filterSQL string,
	filterArgs []any,
) error {
	if len(counts) == 0 {
		return nil
	}

	// Goal conversions belong to the report's session cohort. Applying a page
	// filter directly to the goal row would incorrectly require the goal page to
	// be the filtered page, so the filtered hits are selected as a cohort first.
	//nolint:gosec // table/column are fixed at call sites and placeholders are generated by count
	query := fmt.Sprintf(`
		FROM %s g
		WHERE g.site_id = ?
			AND g.timestamp >= ?
			AND g.timestamp <= ?
			AND g.%s IN (%s)
	`, table, column, buildPlaceholders(len(counts)))
	args := make([]any, 0, 3+len(counts))
	args = append(args, params.SiteID, params.Start, params.End)
	for value := range maps.Keys(counts) {
		args = append(args, value)
	}
	if filterSQL != "" {
		//nolint:gosec // filterSQL comes from allowlisted analytics filters
		query += fmt.Sprintf(`
			AND g.session_id IN (
				SELECT h.session_id
				FROM hits h
				WHERE h.site_id = ? AND h.timestamp >= ? AND h.timestamp <= ?%s
			)
		`, filterSQL)
		args = append(args, params.SiteID, params.Start, params.End)
		args = append(args, filterArgs...)
	}
	return s.addGoalConversionCounts(ctx, "g."+column, "COUNT(DISTINCT g.session_id)", query, args, counts)
}

func (s *Store) addGoalConversionCounts(ctx context.Context, column, aggregate, from string, args []any, counts map[string]int) error {
	// A single configured value needs only the scalar aggregate.
	if len(counts) == 1 {
		for value := range maps.Keys(counts) {
			var conversions int
			if err := s.db.QueryRowContext(ctx, "SELECT "+aggregate+" "+from, args...).Scan(&conversions); err != nil {
				return err
			}
			counts[value] += conversions
		}
		return nil
	}
	//nolint:gosec // column and aggregate are fixed at call sites and from contains only bound values
	query := fmt.Sprintf("SELECT %s, %s %s GROUP BY %s", column, aggregate, from, column)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var value string
		var conversions int
		if err := rows.Scan(&value, &conversions); err != nil {
			return err
		}
		counts[value] += conversions
	}
	return rows.Err()
}

// buildOrderedFunnelCTEs chains one CTE per funnel step so each step retains the
// earliest matching timestamp at or after the previous step inside DuckDB.
// When multiple steps read the same table, a single materialized scan filters
// the table once for all step values.
func buildOrderedFunnelCTEs(params api.AnalyticsParams, steps []api.FunnelStep) (string, []any) {
	var hitSteps, eventSteps int
	var hitValues, eventValues []string
	seenHits := make(map[string]struct{}, len(steps))
	seenEvents := make(map[string]struct{}, len(steps))
	for _, step := range steps {
		if step.Type == "path" {
			hitSteps++
			if _, ok := seenHits[step.Value]; !ok {
				seenHits[step.Value] = struct{}{}
				hitValues = append(hitValues, step.Value)
			}
		} else {
			eventSteps++
			if _, ok := seenEvents[step.Value]; !ok {
				seenEvents[step.Value] = struct{}{}
				eventValues = append(eventValues, step.Value)
			}
		}
	}

	ctes := make([]string, 0, len(steps)+2)
	args := make([]any, 0, len(steps)*4)

	sharedHits := hitSteps >= 2
	if sharedHits {
		ctes = append(ctes, fmt.Sprintf(
			"funnel_hits AS MATERIALIZED (SELECT session_id, path, timestamp FROM hits WHERE site_id = ? AND timestamp BETWEEN ? AND ? AND path IN (%s))",
			buildPlaceholders(len(hitValues)),
		))
		args = append(args, params.SiteID, params.Start, params.End)
		for _, v := range hitValues {
			args = append(args, v)
		}
	}

	sharedEvents := eventSteps >= 2
	if sharedEvents {
		ctes = append(ctes, fmt.Sprintf(
			"funnel_events AS MATERIALIZED (SELECT session_id, name, timestamp FROM events WHERE site_id = ? AND timestamp BETWEEN ? AND ? AND name IN (%s))",
			buildPlaceholders(len(eventValues)),
		))
		args = append(args, params.SiteID, params.Start, params.End)
		for _, v := range eventValues {
			args = append(args, v)
		}
	}

	for i, step := range steps {
		table, col, shared := "events", "name", sharedEvents
		if step.Type == "path" {
			table, col, shared = "hits", "path", sharedHits
		}
		if shared {
			src := "funnel_" + table
			if i == 0 {
				ctes = append(ctes, fmt.Sprintf(
					"step_0 AS MATERIALIZED (SELECT session_id, MIN(timestamp) AS ts FROM %s WHERE %s = ? GROUP BY session_id)",
					src, col,
				))
			} else {
				ctes = append(ctes, fmt.Sprintf(
					"step_%d AS MATERIALIZED (SELECT t.session_id, MIN(t.timestamp) AS ts FROM %s t INNER JOIN step_%d p ON p.session_id = t.session_id AND t.timestamp >= p.ts WHERE t.%s = ? GROUP BY t.session_id)",
					i, src, i-1, col,
				))
			}
			args = append(args, step.Value)
			continue
		}
		if i == 0 {
			ctes = append(ctes, fmt.Sprintf(
				"step_0 AS MATERIALIZED (SELECT session_id, MIN(timestamp) AS ts FROM %s WHERE site_id = ? AND timestamp BETWEEN ? AND ? AND %s = ? GROUP BY session_id)",
				table, col,
			))
		} else {
			ctes = append(ctes, fmt.Sprintf(
				"step_%d AS MATERIALIZED (SELECT t.session_id, MIN(t.timestamp) AS ts FROM %s t INNER JOIN step_%d p ON p.session_id = t.session_id AND t.timestamp >= p.ts WHERE t.site_id = ? AND t.timestamp BETWEEN ? AND ? AND t.%s = ? GROUP BY t.session_id)",
				i, table, i-1, col,
			))
		}
		args = append(args, params.SiteID, params.Start, params.End, step.Value)
	}
	return "WITH " + strings.Join(ctes, ", "), args
}

func (s *Store) queryOrderedFunnelStepCounts(ctx context.Context, params api.AnalyticsParams, steps []api.FunnelStep) ([]int, error) {
	counts := make([]int, len(steps))
	if len(steps) == 0 {
		return counts, nil
	}
	cte, args := buildOrderedFunnelCTEs(params, steps)
	var b strings.Builder
	b.WriteString(cte)
	b.WriteString(" ")
	for i := range steps {
		if i > 0 {
			b.WriteString(" UNION ALL ")
		}
		fmt.Fprintf(&b, "SELECT %d AS idx, COUNT(*)::BIGINT AS cnt FROM step_%d", i, i)
	}
	b.WriteString(" ORDER BY idx")

	rows, err := s.db.QueryContext(ctx, b.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var idx, cnt int
		if err := rows.Scan(&idx, &cnt); err != nil {
			return nil, err
		}
		if idx >= 0 && idx < len(counts) {
			counts[idx] = cnt
		}
	}
	return counts, rows.Err()
}

func (s *Store) accumulateOrderedFunnelSeries(ctx context.Context, params api.AnalyticsParams, steps []api.FunnelStep, truncUnit string, entryCounts, completionCounts map[time.Time]int) error {
	cte, args := buildOrderedFunnelCTEs(params, steps)
	bucketExpr := bucketSQL("ts", truncUnit)
	lastIdx := len(steps) - 1
	//nolint:gosec // cte and bucketExpr contain only fixed allowlisted SQL tokens.
	query := fmt.Sprintf(`%s
		SELECT bucket, SUM(entries)::BIGINT, SUM(completions)::BIGINT
		FROM (
			SELECT %s AS bucket, COUNT(*)::BIGINT AS entries, 0::BIGINT AS completions FROM step_0 GROUP BY 1
			UNION ALL
			SELECT %s AS bucket, 0::BIGINT AS entries, COUNT(*)::BIGINT AS completions FROM step_%d GROUP BY 1
		)
		GROUP BY bucket`, cte, bucketExpr, bucketExpr, lastIdx)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var bucket time.Time
		var entries, completions int
		if err := rows.Scan(&bucket, &entries, &completions); err != nil {
			return err
		}
		key := truncToUnit(bucket.UTC(), truncUnit)
		entryCounts[key] += entries
		completionCounts[key] += completions
	}
	return rows.Err()
}
