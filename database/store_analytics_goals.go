package database

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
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

	// DuckDB groups in UTC. Use the same clock for rollup edges and bucket keys.
	params.Start, params.End = params.Start.UTC(), params.End.UTC()
	truncUnit := truncUnitForRange(params.Start, params.End)
	rollupKind := rollupKindFromTruncUnit(truncUnit)
	window := buildRollupWindow(params.Start, params.End, truncUnit)
	if len(params.Filters) != 0 {
		window = rollupWindow{Leading: &params.End}
	}

	counts := make(map[time.Time]int)
	if window.UseRollup {
		if err := s.ensureGoalRollups(ctx, rollupKind, params.SiteID, window.FullStart, window.FullEnd); err != nil {
			return nil, err
		}
		// Archived summaries can outlive a goal. Use the same current site
		// definitions as the raw edges, even when the request selects all.
		currentIDs := make([]uuid.UUID, len(goals))
		for i := range goals {
			currentIDs[i] = goals[i].ID
		}
		rollupCounts, err := s.queryGoalRollupCounts(ctx, rollupKind, params.SiteID, window.FullStart, window.FullEnd, currentIDs)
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

var ErrInvalidFunnelBreakdown = errors.New("invalid funnel breakdown dimension")

const (
	DefaultFunnelBreakdownLimit = 10
	MaxFunnelBreakdownLimit     = 25
)

type FunnelStatsOptions struct {
	Breakdown      string
	BreakdownLimit int
}

type funnelDimension struct{ columns, expression, fallback string }

// Project only the first-touch attributes needed by the requested dimension.
var funnelDimensions = map[string]funnelDimension{
	"channel":      {expression: "s.channel", fallback: "unassigned"},
	"entry_source": {"utm_source, referrer", "COALESCE(NULLIF(TRIM(first_hit.utm_source), ''), r.referrer_name)", "(Direct)"},
	"landing":      {"path", "NULLIF(TRIM(first_hit.path), '')", "(Unknown)"},
	"device":       {"device_type, user_agent, viewport_width", "COALESCE(first_hit.device_type, hk_device(first_hit.user_agent, first_hit.viewport_width))", "(Unknown)"},
	"country":      {"country_code", "hk_country(first_hit.country_code)", "(Unknown)"},
	"browser":      {"browser, user_agent", "COALESCE(first_hit.browser, hk_browser(first_hit.user_agent))", "(Unknown)"},
	"utm_source":   {"utm_source", "NULLIF(TRIM(first_hit.utm_source), '')", "(Unspecified)"},
	"utm_campaign": {"utm_campaign", "NULLIF(TRIM(first_hit.utm_campaign), '')", "(Unspecified)"},
	"ai_source":    {"referrer", "r.referrer_name", "(None)"},
}

func FunnelBreakdownDimensions() []string {
	return slices.Sorted(maps.Keys(funnelDimensions))
}

func IsFunnelBreakdownDimension(dim string) bool {
	_, ok := funnelDimensions[dim]
	return ok
}

func (s *Store) GetFunnelStats(ctx context.Context, funnelID uuid.UUID, params api.AnalyticsParams, opts ...FunnelStatsOptions) (*api.FunnelStats, error) {
	var opt FunnelStatsOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	if opt.Breakdown != "" && !IsFunnelBreakdownDimension(opt.Breakdown) {
		return nil, ErrInvalidFunnelBreakdown
	}
	var funnel api.Funnel
	var stepsJSON []byte
	err := s.db.QueryRowContext(ctx, "SELECT id, name, CAST(steps AS VARCHAR) FROM funnels WHERE id = ? AND site_id = ?", funnelID, params.SiteID).Scan(&funnel.ID, &funnel.Name, &stepsJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrFunnelNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load funnel: %w", err)
	}
	if err := json.Unmarshal(stepsJSON, &funnel.Steps); err != nil {
		return nil, err
	}

	stats := &api.FunnelStats{FunnelID: funnel.ID, Name: funnel.Name}
	if opt.Breakdown != "" {
		stats.Breakdown = &api.FunnelBreakdown{
			Dimension: opt.Breakdown,
			Limit:     min(cmp.Or(max(opt.BreakdownLimit, 0), DefaultFunnelBreakdownLimit), MaxFunnelBreakdownLimit),
			Segments:  []api.FunnelBreakdownSegment{},
		}
	}

	total, err := s.queryFunnelMetrics(ctx, params, funnel.Steps, stats.Breakdown)
	if err != nil {
		return nil, err
	}
	stats.Steps, stats.TotalEntries, stats.TotalCompletions = total.Steps, total.TotalEntries, total.TotalCompletions
	stats.OverallConversionRate, stats.OverallMedianSeconds = total.OverallConversionRate, total.OverallMedianSeconds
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
func (s *Store) buildOrderedFunnelCTEs(ctx context.Context, params api.AnalyticsParams, steps []api.FunnelStep, timing bool) (string, []any, error) {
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
		hitFields := ""
		if timing {
			hitFields = ", page_id, id, rowid AS hit_row"
		}
		ctes = append(ctes, fmt.Sprintf(
			"funnel_hits AS MATERIALIZED (SELECT session_id, path, timestamp%s FROM hits WHERE site_id = ? AND timestamp BETWEEN ? AND ? AND path IN (%s))",
			hitFields, buildPlaceholders(len(hitValues)),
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

	// A channel-only funnel filter also applies to event entries without a hit.
	hitFilters, channelFilter, channelArgs := splitChannelFilters(params.Filters, "coalesce(c.channel, 'unassigned')")
	dims, dimArgs := buildHitFilters(hitFilters, "h")
	cohort, cohortArgs, err := s.buildSessionFilter(ctx, params, "t")
	if err != nil {
		return "", nil, err
	}
	if dims != "" {
		cohort += ` AND t.session_id IN (
			SELECT h.session_id FROM hits h WHERE h.site_id = ? AND h.timestamp BETWEEN ? AND ?` + dims + ")"
		cohortArgs = append(cohortArgs, params.SiteID, params.Start, params.End)
		cohortArgs = append(cohortArgs, dimArgs...)
	}

	for i, step := range steps {
		table, col, shared := "events", "name", sharedEvents
		if step.Type == "path" {
			table, col, shared = "hits", "path", sharedHits
		}
		where := "t." + col + " = ?"
		if shared {
			table = "funnel_" + table
		} else {
			where = "t.site_id = ? AND t.timestamp BETWEEN ? AND ? AND " + where
			args = append(args, params.SiteID, params.Start, params.End)
		}
		args = append(args, step.Value)
		join, fields := "", ""
		if i == 0 {
			where += cohort
			args = append(args, cohortArgs...)
			if timing {
				fields = ", MIN(t.timestamp) AS entry_ts, NULL::DOUBLE AS elapsed_s"
			}
		} else {
			join = fmt.Sprintf(" JOIN step_%d p ON p.session_id = t.session_id AND t.timestamp >= p.ts", i-1)
			if timing {
				fields = ", ANY_VALUE(p.entry_ts) AS entry_ts, epoch(MIN(t.timestamp) - ANY_VALUE(p.ts)) AS elapsed_s"
			}
		}
		if timing && step.Type == "path" {
			// Analytics IDs have no unique constraint. Use rowid to identify the
			// exact matched row when retries share all three ordering keys.
			rowID := "t.rowid"
			if shared {
				rowID = "t.hit_row"
			}
			fields += fmt.Sprintf(", arg_min({'page_id': t.page_id, 'hit_row': %[1]s}, (t.timestamp, t.page_id, t.id, %[1]s)) AS step_hit", rowID)
		}
		stepName := fmt.Sprintf("step_%d", i)
		if i == 0 && channelFilter != "" {
			stepName = "candidate_entries"
		}
		ctes = append(ctes, fmt.Sprintf(`%s AS MATERIALIZED (
			SELECT t.session_id, MIN(t.timestamp) AS ts%s FROM %s t%s WHERE %s GROUP BY t.session_id
		)`, stepName, fields, table, join, where))
		if stepName == "candidate_entries" {
			channels := sessionChannelsSQL("SEMI JOIN candidate_entries USING (session_id) WHERE ch.site_id = ?")
			ctes = append(ctes, "step_0 AS MATERIALIZED (SELECT e.* FROM candidate_entries e LEFT JOIN ("+channels+") c USING (session_id) WHERE true"+channelFilter+")")
			args = append(args, params.SiteID)
			args = append(args, channelArgs...)
		}
	}
	return "WITH " + strings.Join(ctes, ", "), args, nil
}

func funnelSegmentCTEs(params api.AnalyticsParams, b *api.FunnelBreakdown) (string, []any) {
	dim := funnelDimensions[b.Dimension]
	query := `, session_segments AS MATERIALIZED (
		SELECT session_id, arg_min(attribution, (timestamp, page_id, id, hit_row)) AS first_hit
		FROM session_hits GROUP BY session_id
	)`
	var args []any
	if b.Dimension == "channel" {
		query = ", session_segments AS (" + sessionChannelsSQL("SEMI JOIN step_0 USING (session_id) WHERE ch.site_id = ?") + ")"
		args = append(args, params.SiteID)
	}
	refJoin := ""
	if b.Dimension == "entry_source" || b.Dimension == "ai_source" {
		classify, filter := "hk_ai_source(referrer)", ""
		if b.Dimension == "entry_source" {
			classify, filter = "hk_external_referrer(referrer, ?)", " WHERE NULLIF(TRIM(first_hit.utm_source), '') IS NULL"
			args = append(args, params.SiteID)
		}
		query += `, refs AS MATERIALIZED (
			SELECT referrer, ` + classify + ` AS referrer_name
			FROM (SELECT DISTINCT first_hit.referrer AS referrer FROM session_segments` + filter + `)
		)`
		refJoin = " LEFT JOIN refs r ON r.referrer IS NOT DISTINCT FROM first_hit.referrer"
	}
	query += `, attributed AS MATERIALIZED (
		SELECT e.session_id, COALESCE(CASE WHEN s.session_id IS NOT NULL THEN ` + dim.expression + ` END, ?) AS seg
		FROM step_0 e LEFT JOIN session_segments s USING (session_id)` + refJoin + `
	), top_segments AS (
		SELECT seg FROM attributed GROUP BY seg ORDER BY COUNT(*) DESC, seg LIMIT ?
	), segments AS (
		SELECT a.session_id, t.seg IS NULL AS is_other, COALESCE(t.seg, '') AS seg
		FROM attributed a LEFT JOIN top_segments t USING (seg)
	)`
	return query, append(args, dim.fallback, b.Limit)
}

func (s *Store) queryFunnelMetrics(ctx context.Context, params api.AnalyticsParams, steps []api.FunnelStep, breakdown *api.FunnelBreakdown) (api.FunnelBreakdownSegment, error) {
	total := api.FunnelBreakdownSegment{Steps: make([]api.FunnelStepStats, len(steps))}
	if len(steps) == 0 {
		return total, nil
	}
	query, args, err := s.buildOrderedFunnelCTEs(ctx, params, steps, true)
	if err != nil {
		return total, err
	}
	matches := make([]string, 0, len(steps))
	hasPath := false
	for i, step := range steps {
		matchedHit := "NULL::STRUCT(page_id UUID, hit_row BIGINT)"
		if step.Type == "path" {
			hasPath = true
			matchedHit = "step_hit"
		}
		matches = append(matches, fmt.Sprintf("SELECT %d AS idx, session_id, ts, entry_ts, elapsed_s, %s AS step_hit FROM step_%d", i, matchedHit, i))
	}
	query += ", matches AS (" + strings.Join(matches, " UNION ALL ") + ")"
	dwell, dwellJoin := "NULL::DOUBLE", ""
	boundedAttribution := breakdown != nil && breakdown.Dimension != "channel"
	if hasPath || boundedAttribution {
		fields, materialize := "", ""
		if boundedAttribution {
			fields = ", struct_pack(" + funnelDimensions[breakdown.Dimension].columns + ") AS attribution"
			if hasPath {
				materialize = "MATERIALIZED"
			}
		}
		query += `, session_hits AS ` + materialize + ` (
			SELECT site_id, session_id, timestamp, page_id, id, rowid AS hit_row` + fields + `
			FROM hits SEMI JOIN step_0 USING (session_id) WHERE site_id = ? AND timestamp BETWEEN ? AND ?
		)`
		// Preserve pre-window first touch while pruning older row groups.
		args = append(args, params.SiteID, params.Start.Add(-48*time.Hour), params.End)
	}
	if hasPath {
		query += `, ordered_hits AS (
			SELECT site_id, hit_row, page_id, timestamp,
				LEAD(timestamp) OVER (PARTITION BY session_id ORDER BY timestamp, page_id, id, hit_row) AS next_ts
			FROM session_hits
		)`
		dwell = triangulatedPageDurationSQL("v.visible_ms", "h.timestamp", "h.next_ts")
		dwellJoin = " LEFT JOIN ordered_hits h ON h.hit_row = m.step_hit.hit_row AND h.page_id IS NOT DISTINCT FROM m.step_hit.page_id" + pageVisibleTimeJoin
	}
	segmentCols, segmentJoin, grouping := "true AS overall, false AS is_other, '' AS seg", "", "GROUP BY idx"
	if breakdown != nil {
		ctes, segArgs := funnelSegmentCTEs(params, breakdown)
		query += ctes
		args = append(args, segArgs...)
		segmentCols = "GROUPING(seg) = 1 AS overall, COALESCE(is_other, false) AS other_bucket, COALESCE(seg, '') AS segment_value"
		segmentJoin = " JOIN segments ON segments.session_id = m.session_id"
		grouping = "GROUP BY GROUPING SETS ((idx), (idx, is_other, seg))"
	}
	query += ` SELECT idx, ` + segmentCols + `, COUNT(*) AS visitors,
		median(elapsed_s), median(` + dwell + `), median(epoch(ts - entry_ts)) FILTER (WHERE idx = ? AND idx > 0)
		FROM matches m` + dwellJoin + segmentJoin + " " + grouping + " ORDER BY idx, 2 DESC, 3, visitors DESC, 4"
	rows, err := s.db.QueryContext(ctx, query, append(args, len(steps)-1)...)
	if err != nil {
		return total, fmt.Errorf("query funnel metrics: %w", err)
	}
	defer rows.Close()

	// Rows for step zero establish segment order, including the final Other bucket.
	type segmentKey struct {
		value string
		other bool
	}
	indices := make(map[segmentKey]int)
	for rows.Next() {
		var idx int
		var overall, other bool
		var value string
		var metrics api.FunnelStepStats
		var median *float64
		if err := rows.Scan(&idx, &overall, &other, &value, &metrics.Visitors, &metrics.MedianSecondsFromPrevious, &metrics.MedianDwellSeconds, &median); err != nil {
			return total, err
		}
		segment := &total
		if !overall {
			key := segmentKey{value, other}
			if idx == 0 {
				indices[key] = len(breakdown.Segments)
				breakdown.Segments = append(breakdown.Segments, api.FunnelBreakdownSegment{
					Value: value, IsOther: other, Steps: make([]api.FunnelStepStats, len(steps)),
				})
			}
			pos, ok := indices[key]
			if !ok {
				continue
			}
			segment = &breakdown.Segments[pos]
		}
		segment.Steps[idx] = metrics
		if idx == len(steps)-1 {
			segment.OverallMedianSeconds = median
		}
	}
	if err := rows.Err(); err != nil {
		return total, err
	}
	finishFunnelMetrics(&total, steps)
	if breakdown != nil {
		for i := range breakdown.Segments {
			finishFunnelMetrics(&breakdown.Segments[i], steps)
		}
	}
	return total, nil
}

func finishFunnelMetrics(segment *api.FunnelBreakdownSegment, steps []api.FunnelStep) {
	for i, step := range steps {
		metrics := &segment.Steps[i]
		metrics.StepIndex, metrics.Name = i, step.Type+": "+step.Value
		if i == 0 {
			metrics.ConversionRate = 100
			continue
		}
		prev := segment.Steps[i-1].Visitors
		metrics.Dropoff = prev - metrics.Visitors
		if prev > 0 {
			metrics.ConversionRate = float64(metrics.Visitors) / float64(prev) * 100
		}
	}
	segment.TotalEntries = segment.Steps[0].Visitors
	segment.TotalCompletions = segment.Steps[len(steps)-1].Visitors
	if segment.TotalEntries > 0 {
		segment.OverallConversionRate = float64(segment.TotalCompletions) / float64(segment.TotalEntries) * 100
	}
}

func (s *Store) accumulateOrderedFunnelSeries(ctx context.Context, params api.AnalyticsParams, steps []api.FunnelStep, truncUnit string, entryCounts, completionCounts map[time.Time]int) error {
	cte, args, err := s.buildOrderedFunnelCTEs(ctx, params, steps, false)
	if err != nil {
		return err
	}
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
