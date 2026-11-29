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

// aiBotCategoryDimPrefix namespaces the per-category AI agent top lists inside
// the shared dim column of the GetSiteStats top-list query.
const aiBotCategoryDimPrefix = "ai_bot_cat::"

// GetSiteAnalyticsBounds returns the observed timestamp span for a site's hits.
// Zero values mean the site has no stored hits yet.
func (s *Store) GetSiteAnalyticsBounds(ctx context.Context, siteID uuid.UUID) (time.Time, time.Time, error) {
	var from, to sql.NullTime
	if err := s.db.QueryRowContext(ctx, `
		SELECT MIN(timestamp), MAX(timestamp)
		FROM hits
		WHERE site_id = ?
	`, siteID).Scan(&from, &to); err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("query site analytics bounds: %w", err)
	}
	if !from.Valid || !to.Valid {
		return time.Time{}, time.Time{}, nil
	}
	return from.Time.UTC(), to.Time.UTC(), nil
}

// GetSiteStats returns aggregated KPIs and time-series data using the AnalyticsParams struct.
func (s *Store) GetSiteStats(ctx context.Context, params api.AnalyticsParams) (*api.SiteStats, error) {
	if params.UTMOverview {
		return s.GetSiteStatsSections(ctx, params, SiteStatsSections{Chart: true})
	}
	return s.GetSiteStatsSections(ctx, params, AllSiteStatsSections)
}

// SiteStatsSections selects the optional parts of the site overview. KPIs and
// the comparison, when requested, are always computed.
type SiteStatsSections struct {
	Chart bool
	// Entry/exit rankings and measured visible time can be selected independently.
	TopLists    bool
	EntryExit   bool
	VisibleTime bool
	// Goals covers goal conversions and funnel definitions.
	Goals bool
}

// AllSiteStatsSections is the full overview the dashboard shows.
var AllSiteStatsSections = SiteStatsSections{Chart: true, TopLists: true, EntryExit: true, VisibleTime: true, Goals: true}

// GetSiteStatsSections computes only the selected sections, so a caller that
// needs part of the overview skips the scans behind the rest.
func (s *Store) GetSiteStatsSections(ctx context.Context, params api.AnalyticsParams, sections SiteStatsSections) (*api.SiteStats, error) {
	// Authorization is handled by the handler middleware (SitePerm/RequirePermission).
	// Tenant analytics stores do not contain the control-plane sites table.

	if !params.CompareStart.IsZero() && !params.CompareEnd.IsZero() {
		params.ChartSpan = max(params.End.Sub(params.Start), params.CompareEnd.Sub(params.CompareStart))
	}
	stats, err := s.querySiteStatsWindow(ctx, params, sections, false)
	if err != nil {
		return nil, err
	}
	// A half-specified comparison would report an empty baseline as a drop.
	if !params.CompareStart.IsZero() && !params.CompareEnd.IsZero() {
		stats.Comparison, err = s.GetComparisonStats(ctx, params)
		if err != nil {
			return nil, fmt.Errorf("failed to calc comparison stats: %w", err)
		}
	}
	return stats, nil
}

func (s *Store) querySiteStatsWindow(ctx context.Context, params api.AnalyticsParams, sections SiteStatsSections, comparison bool) (*api.SiteStats, error) {
	stats := &api.SiteStats{
		ChartData:       []api.ChartDataPoint{},
		TopPages:        []api.MetricStat{},
		TopLandingPages: []api.MetricStat{},
		TopExitPages:    []api.MetricStat{},
		TopReferrers:    []api.MetricStat{},
		TopDevices:      []api.MetricStat{},
		TopCountries:    []api.MetricStat{},
		TopBrowsers:     []api.MetricStat{},
		TopAIBots:       []api.MetricStat{},
		TopAISources:    []api.MetricStat{},
		TopLanguages:    []api.MetricStat{},
		TopUTMCampaigns: []api.MetricStat{},
		TopUTMContents:  []api.MetricStat{},
		TopUTMMediums:   []api.MetricStat{},
		TopUTMSources:   []api.MetricStat{},
		TopUTMTerms:     []api.MetricStat{},
		Goals:           []api.GoalStats{},
		Funnels:         []api.Funnel{},
	}

	filterSQL, filterArgs := buildReportHitFilters(params.Filters, "h", params.UTMOverview)
	sessionSQL, sessionArgs, err := s.buildSessionFilter(ctx, params, "h")
	if err != nil {
		return nil, err
	}
	filterSQL += sessionSQL
	filterArgs = append(filterArgs, sessionArgs...)
	if !comparison {
		liveThreshold := time.Now().Add(-5 * time.Minute)
		liveQuery := "SELECT COUNT(DISTINCT h.session_id) FROM hits h WHERE h.site_id = ? AND h.timestamp >= ?" + filterSQL
		liveCacheKey := ""
		if filterSQL == "" {
			liveCacheKey = "live_visitors"
		}
		if err := s.queryAnalyticsRow(ctx, liveCacheKey, liveQuery, append([]any{params.SiteID, liveThreshold}, filterArgs...), &stats.LiveVisitors); err != nil {
			return nil, fmt.Errorf("failed to calc live visitors: %w", err)
		}
	}

	truncUnit := truncUnitForRange(params.Start, params.End)
	chartUnit := chartTruncUnit(params)
	rollupKind := rollupKindFromTruncUnit(chartUnit)
	gridStart := truncToUnit(params.Start, chartUnit)
	gridEnd := truncToUnit(params.End, chartUnit)
	useRollups := len(params.Filters) == 0 && canUseRollupsForTruncUnit(chartUnit)
	if sessionSQL != "" {
		useRollups = false
	}

	totals, err := s.queryRawSessionKpis(ctx, params, filterSQL, filterArgs)
	if err != nil {
		return nil, fmt.Errorf("failed to calc KPIs: %w", err)
	}
	stats.TotalPageviews = totals.TotalPageviews
	stats.UniqueSessions = totals.UniqueSessions
	stats.PaidSignalSessions = totals.PaidSignalSessions
	stats.PaidSignalMeasuredSessions = totals.PaidSignalMeasuredSessions
	if totals.UniqueSessions > 0 {
		stats.BounceRate = (float64(totals.BouncedSessions) / float64(totals.UniqueSessions)) * 100
		stats.AvgSessionDuration = totals.DurationSumSeconds / float64(totals.UniqueSessions)
		stats.PagesPerSession = float64(totals.TotalPageviews) / float64(totals.UniqueSessions)
	}

	// querySiteDimensionLists already aggregates every UTM column at zero extra
	// scan cost; only run the standalone UTM count scan when top lists are skipped.
	topListsCollectUTMs := !comparison && !params.UTMOverview && sections.TopLists
	if !topListsCollectUTMs {
		if err := s.queryUTMKpis(ctx, params, filterSQL, filterArgs, stats); err != nil {
			return nil, fmt.Errorf("failed to calc UTM KPIs: %w", err)
		}
	}
	if comparison && !params.UTMOverview {
		if err := s.queryAIKpis(ctx, params, filterSQL, filterArgs, stats); err != nil {
			return nil, fmt.Errorf("failed to calc AI KPIs: %w", err)
		}
	}

	if sections.Chart && useRollups {
		stats.ChartData, err = s.queryHybridChartData(ctx, params, chartUnit, rollupKind)
		if err != nil {
			return nil, fmt.Errorf("failed to query hybrid chart data: %w", err)
		}
	} else if sections.Chart {
		rows, err := s.queryChartData(ctx, params, gridStart, gridEnd, chartUnit, filterSQL, filterArgs, useRollups, rollupKind)
		if err != nil {
			return nil, fmt.Errorf("failed to query chart data: %w", err)
		}
		defer rows.Close()

		for rows.Next() {
			var p api.ChartDataPoint
			if err := rows.Scan(&p.Time, &p.Pageviews, &p.Visitors); err != nil {
				return nil, err
			}
			stats.ChartData = append(stats.ChartData, p)
		}
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("failed to read chart data rows: %w", err)
		}
	}

	if !comparison {
		if params.UTMOverview {
			if err := s.queryUTMRankings(ctx, params, truncUnit, filterSQL, filterArgs, stats); err != nil {
				return nil, err
			}
		} else if err := s.querySiteTopLists(ctx, params, sections, filterSQL, filterArgs, stats); err != nil {
			return nil, err
		}
	}

	if err := s.augmentImportedSiteStats(ctx, params, truncUnit, sections, stats, !comparison); err != nil {
		return nil, err
	}

	if sections.Goals {
		if err := s.querySiteGoals(ctx, params, truncUnit, filterSQL, filterArgs, stats); err != nil {
			return nil, err
		}
		if !comparison {
			stats.Funnels, err = s.GetFunnels(ctx, params.SiteID)
			if err != nil {
				return nil, fmt.Errorf("failed to fetch funnels: %w", err)
			}
		}
	}

	return stats, nil
}

// querySiteTopLists fills the selected top lists: one grouping-sets scan for
// the dimension lists, and a session walk for landing and exit pages.
func (s *Store) querySiteTopLists(ctx context.Context, params api.AnalyticsParams, sections SiteStatsSections, filterSQL string, filterArgs []any, stats *api.SiteStats) error {
	if sections.TopLists {
		if err := s.querySiteDimensionLists(ctx, params, filterSQL, filterArgs, stats); err != nil {
			return err
		}
	}
	if sections.VisibleTime {
		pages, median, err := s.queryVisibleTimePages(ctx, params, filterSQL, filterArgs, true)
		if err != nil {
			return err
		}
		stats.TopVisibleTimePages, stats.MedianVisibleMS = pages, median
	}
	if sections.EntryExit {
		return s.querySiteEntryExitPages(ctx, params, filterSQL, filterArgs, stats)
	}
	return nil
}

func (s *Store) querySiteDimensionLists(ctx context.Context, params api.AnalyticsParams, filterSQL string, filterArgs []any, stats *api.SiteStats) error {
	// Group raw hit columns first in one streaming GROUPING SETS pass (zero
	// full-hit CTE materialization and zero per-hit macro calls or joins).
	// Macro classification, string normalization, and UTM hit totals all run
	// over the compact distinct value buckets.
	//nolint:gosec // filterSQL and utmHasValueSQL come from fixed allowlists
	topQuery := fmt.Sprintf(`
		WITH raw_agg AS MATERIALIZED (
			SELECT
				CASE
					WHEN GROUPING(path) = 0 THEN 'path'
					WHEN GROUPING(referrer) = 0 THEN 'referrer'
					WHEN GROUPING(viewport_width) = 0 THEN 'device'
					WHEN GROUPING(country_code) = 0 THEN 'country'
					WHEN GROUPING(city) = 0 THEN 'city'
					WHEN GROUPING(provider) = 0 THEN 'provider'
					WHEN GROUPING(asn) = 0 THEN 'asn'
					WHEN GROUPING(user_agent) = 0 THEN 'user_agent'
					WHEN GROUPING(language) = 0 THEN 'language'
					WHEN GROUPING(utm_campaign) = 0 THEN 'utm_campaign'
					WHEN GROUPING(utm_content) = 0 THEN 'utm_content'
					WHEN GROUPING(utm_medium) = 0 THEN 'utm_medium'
					WHEN GROUPING(utm_source) = 0 THEN 'utm_source'
					ELSE 'utm_term'
				END AS dim,
				path,
				referrer,
				viewport_width,
				country_code,
				city,
				provider,
				asn,
				asn_org,
				user_agent,
				language,
				utm_campaign,
				utm_content,
				utm_medium,
				utm_source,
				utm_term,
				COUNT(*) AS cnt
			FROM hits h
			WHERE h.site_id = ? AND h.timestamp >= ? AND h.timestamp <= ?%s
			GROUP BY GROUPING SETS (
				(path),
				(referrer),
				(viewport_width),
				(country_code),
				(city),
				(provider),
				(asn, asn_org),
				(user_agent),
				(language),
				(utm_campaign),
				(utm_content),
				(utm_medium),
				(utm_source),
				(utm_term)
			)
		),
		agent_classified AS MATERIALIZED (
			SELECT
				browser,
				ai_bot,
				hk_ai_bot_category_from_name(ai_bot) AS ai_bot_category,
				cnt
			FROM (
				SELECT
					CASE WHEN user_agent IS NULL OR TRIM(user_agent) = '' THEN '(Unknown)' ELSE hk_browser_lc(lua) END AS browser,
					CASE WHEN user_agent IS NULL OR TRIM(user_agent) = '' THEN NULL ELSE hk_ai_bot_lc(lua) END AS ai_bot,
					cnt
				FROM (
					SELECT user_agent, lower(user_agent) AS lua, cnt
					FROM raw_agg
					WHERE dim = 'user_agent'
				)
			)
		),
		ref_classified AS MATERIALIZED (
			SELECT
				referrer,
				hk_external_referrer(referrer, ?::UUID) AS referrer_name,
				hk_ai_source(referrer) AS ai_source,
				cnt
			FROM raw_agg
			WHERE dim = 'referrer'
		),
		ai_source_sessions AS MATERIALIZED (
			SELECT r.ai_source, h.session_id
			FROM hits h
			INNER JOIN (
				SELECT referrer, ai_source
				FROM ref_classified
				WHERE ai_source IS NOT NULL
			) r ON r.referrer = h.referrer
			WHERE h.site_id = ? AND h.timestamp >= ? AND h.timestamp <= ?%s
		),
		dim_counts AS (
			SELECT dim, name, SUM(cnt)::BIGINT AS val
			FROM (
				SELECT
					dim,
					CASE dim
						WHEN 'path' THEN path
						WHEN 'device' THEN hk_device(viewport_width)
						WHEN 'country' THEN hk_country(country_code)
						WHEN 'city' THEN COALESCE(NULLIF(TRIM(city), ''), '(Unknown)')
						WHEN 'provider' THEN COALESCE(NULLIF(TRIM(provider), ''), '(Unknown)')
						WHEN 'asn' THEN hk_asn(asn, asn_org)
						WHEN 'language' THEN CASE
							WHEN NULLIF(TRIM(language), '') IS NULL THEN '(Unspecified)'
							ELSE lower(split_part(TRIM(language), '-', 1))
						END
						WHEN 'utm_campaign' THEN COALESCE(NULLIF(TRIM(utm_campaign), ''), '(Unspecified)')
						WHEN 'utm_content' THEN COALESCE(NULLIF(TRIM(utm_content), ''), '(Unspecified)')
						WHEN 'utm_medium' THEN COALESCE(NULLIF(TRIM(utm_medium), ''), '(Unspecified)')
						WHEN 'utm_source' THEN COALESCE(NULLIF(TRIM(utm_source), ''), '(Unspecified)')
						WHEN 'utm_term' THEN COALESCE(NULLIF(TRIM(utm_term), ''), '(Unspecified)')
					END AS name,
					cnt
				FROM raw_agg
				WHERE dim NOT IN ('user_agent', 'referrer')
				UNION ALL
				SELECT 'referrer' AS dim, referrer_name AS name, cnt
				FROM ref_classified
				WHERE referrer_name IS NOT NULL
				UNION ALL
				SELECT 'browser' AS dim, browser AS name, cnt
				FROM agent_classified
				UNION ALL
				SELECT 'ai_bot' AS dim, ai_bot AS name, cnt
				FROM agent_classified
				WHERE ai_bot IS NOT NULL
				UNION ALL
				SELECT 'ai_bot_category' AS dim, ai_bot_category AS name, cnt
				FROM agent_classified
				WHERE ai_bot_category IS NOT NULL
				UNION ALL
				SELECT '%s' || ai_bot_category AS dim, ai_bot AS name, cnt
				FROM agent_classified
				WHERE ai_bot IS NOT NULL AND ai_bot_category IS NOT NULL
			)
			WHERE name IS NOT NULL
			GROUP BY dim, name
			UNION ALL
			SELECT 'ai_source' AS dim, ai_source AS name, COUNT(DISTINCT session_id)::BIGINT AS val
			FROM ai_source_sessions
			GROUP BY ai_source
		),
		top_dims AS (
			SELECT
				dim, name, val,
				NULL::BIGINT AS ai_bot_hits,
				NULL::BIGINT AS ai_source_visits,
				NULL::BIGINT AS utm_campaign_hits,
				NULL::BIGINT AS utm_content_hits,
				NULL::BIGINT AS utm_medium_hits,
				NULL::BIGINT AS utm_source_hits,
				NULL::BIGINT AS utm_term_hits
			FROM dim_counts
			QUALIFY ROW_NUMBER() OVER (PARTITION BY dim ORDER BY val DESC) <= 10
		),
		utm_totals AS (
			SELECT
				COALESCE(SUM(cnt) FILTER (WHERE dim = 'utm_campaign' AND %s), 0)::BIGINT AS utm_campaign_hits,
				COALESCE(SUM(cnt) FILTER (WHERE dim = 'utm_content' AND %s), 0)::BIGINT AS utm_content_hits,
				COALESCE(SUM(cnt) FILTER (WHERE dim = 'utm_medium' AND %s), 0)::BIGINT AS utm_medium_hits,
				COALESCE(SUM(cnt) FILTER (WHERE dim = 'utm_source' AND %s), 0)::BIGINT AS utm_source_hits,
				COALESCE(SUM(cnt) FILTER (WHERE dim = 'utm_term' AND %s), 0)::BIGINT AS utm_term_hits
			FROM raw_agg
			WHERE dim IN ('utm_campaign', 'utm_content', 'utm_medium', 'utm_source', 'utm_term')
		),
		summary AS (
			SELECT
				'__summary__' AS dim,
				NULL::VARCHAR AS name,
				NULL::BIGINT AS val,
				(SELECT COALESCE(SUM(cnt), 0)::BIGINT FROM agent_classified WHERE ai_bot IS NOT NULL) AS ai_bot_hits,
				(SELECT COUNT(DISTINCT session_id)::BIGINT FROM ai_source_sessions) AS ai_source_visits,
				utm_totals.utm_campaign_hits,
				utm_totals.utm_content_hits,
				utm_totals.utm_medium_hits,
				utm_totals.utm_source_hits,
				utm_totals.utm_term_hits
			FROM utm_totals
		)
		SELECT dim, name, val, ai_bot_hits, ai_source_visits,
			utm_campaign_hits, utm_content_hits, utm_medium_hits, utm_source_hits, utm_term_hits
		FROM (
			SELECT * FROM summary
			UNION ALL
			SELECT * FROM top_dims
		)
		ORDER BY CASE WHEN dim = '__summary__' THEN 0 ELSE 1 END, dim, val DESC;
	`,
		filterSQL,
		filterSQL,
		aiBotCategoryDimPrefix,
		utmHasValueSQL("utm_campaign"),
		utmHasValueSQL("utm_content"),
		utmHasValueSQL("utm_medium"),
		utmHasValueSQL("utm_source"),
		utmHasValueSQL("utm_term"),
	)

	cacheKey := ""
	if filterSQL == "" {
		cacheKey = "site_dimension_lists"
	}
	args := make([]any, 0, 7+len(filterArgs)*2)
	args = append(args, params.SiteID, params.Start, params.End)
	args = append(args, filterArgs...)
	args = append(args, params.SiteID, params.SiteID, params.Start, params.End)
	args = append(args, filterArgs...)

	topRows, err := s.queryAnalyticsRows(ctx, cacheKey, topQuery, args...)
	if err != nil {
		return err
	}
	defer topRows.Close()

	for topRows.Next() {
		var dim string
		var name sql.NullString
		var value sql.NullInt64
		var aiBotHits sql.NullInt64
		var aiSourceVisits sql.NullInt64
		var utmCampaignHits sql.NullInt64
		var utmContentHits sql.NullInt64
		var utmMediumHits sql.NullInt64
		var utmSourceHits sql.NullInt64
		var utmTermHits sql.NullInt64
		if err := topRows.Scan(
			&dim, &name, &value, &aiBotHits, &aiSourceVisits,
			&utmCampaignHits, &utmContentHits, &utmMediumHits, &utmSourceHits, &utmTermHits,
		); err != nil {
			return err
		}
		if dim == "__summary__" {
			stats.AIBotHits = int(aiBotHits.Int64)
			stats.AISourceVisits = int(aiSourceVisits.Int64)
			stats.UTMCampaignHits = int(utmCampaignHits.Int64)
			stats.UTMContentHits = int(utmContentHits.Int64)
			stats.UTMMediumHits = int(utmMediumHits.Int64)
			stats.UTMSourceHits = int(utmSourceHits.Int64)
			stats.UTMTermHits = int(utmTermHits.Int64)
			continue
		}
		if !name.Valid || !value.Valid {
			continue
		}
		m := api.MetricStat{
			Name:  name.String,
			Value: int(value.Int64),
		}
		if category, ok := strings.CutPrefix(dim, aiBotCategoryDimPrefix); ok {
			if stats.TopAIBotsByCategory == nil {
				stats.TopAIBotsByCategory = make(map[string][]api.MetricStat)
			}
			stats.TopAIBotsByCategory[category] = append(stats.TopAIBotsByCategory[category], m)
			continue
		}
		switch dim {
		case "path":
			stats.TopPages = append(stats.TopPages, m)
		case "referrer":
			stats.TopReferrers = append(stats.TopReferrers, m)
		case "device":
			stats.TopDevices = append(stats.TopDevices, m)
		case "country":
			stats.TopCountries = append(stats.TopCountries, m)
		case "city":
			stats.TopCities = append(stats.TopCities, m)
		case "provider":
			stats.TopProviders = append(stats.TopProviders, m)
		case "asn":
			stats.TopASNs = append(stats.TopASNs, m)
		case "browser":
			stats.TopBrowsers = append(stats.TopBrowsers, m)
		case "ai_bot":
			stats.TopAIBots = append(stats.TopAIBots, m)
		case "ai_bot_category":
			stats.TopAIBotCategories = append(stats.TopAIBotCategories, m)
		case "ai_source":
			stats.TopAISources = append(stats.TopAISources, m)
		case "language":
			stats.TopLanguages = append(stats.TopLanguages, m)
		case "utm_campaign":
			stats.TopUTMCampaigns = append(stats.TopUTMCampaigns, m)
		case "utm_content":
			stats.TopUTMContents = append(stats.TopUTMContents, m)
		case "utm_medium":
			stats.TopUTMMediums = append(stats.TopUTMMediums, m)
		case "utm_source":
			stats.TopUTMSources = append(stats.TopUTMSources, m)
		case "utm_term":
			stats.TopUTMTerms = append(stats.TopUTMTerms, m)
		}
	}
	if err := topRows.Err(); err != nil {
		return fmt.Errorf("failed to read top metric rows: %w", err)
	}

	return nil
}

const sessionEndpointsCTE = `WITH session_endpoints AS (
			SELECT
				h.session_id,
				arg_min(h.path, (h.timestamp, h.path, COALESCE(h.page_id, '00000000-0000-0000-0000-000000000000'::UUID))) AS landing_path,
				arg_max(h.path, (h.timestamp, h.path, COALESCE(h.page_id, '00000000-0000-0000-0000-000000000000'::UUID))) AS exit_path
			FROM hits h
			SEMI JOIN (
				SELECT h.session_id
				FROM hits h
				WHERE h.site_id = ? AND h.timestamp >= ? AND h.timestamp <= ?%s
			) ms ON ms.session_id = h.session_id
			WHERE h.site_id = ?
			GROUP BY h.session_id
		)`

func (s *Store) querySiteEntryExitPages(ctx context.Context, params api.AnalyticsParams, filterSQL string, filterArgs []any, stats *api.SiteStats) error {
	// Materialize session_endpoints once and use separate LIMIT 10 branches so
	// DuckDB uses Top-N heaps instead of a full window sort.
	//nolint:gosec // filterSQL is derived from a fixed allowlist
	landingExitQuery := fmt.Sprintf(sessionEndpointsCTE+`
		SELECT kind, name, val
		FROM (
			SELECT 'landing' AS kind, landing_path AS name, COUNT(*) AS val
			FROM session_endpoints
			GROUP BY landing_path
			ORDER BY val DESC, name ASC
			LIMIT 10
		)
		UNION ALL
		SELECT kind, name, val
		FROM (
			SELECT 'exit' AS kind, exit_path AS name, COUNT(*) AS val
			FROM session_endpoints
			GROUP BY exit_path
			ORDER BY val DESC, name ASC
			LIMIT 10
		)
	`, filterSQL)

	cacheKey := ""
	if filterSQL == "" {
		cacheKey = "site_entry_exit"
	}
	landingExitArgs := append([]any{params.SiteID, params.Start, params.End}, filterArgs...)
	landingExitArgs = append(landingExitArgs, params.SiteID)
	landingExitRows, err := s.queryAnalyticsRows(ctx, cacheKey, landingExitQuery, landingExitArgs...)
	if err != nil {
		return err
	}
	defer landingExitRows.Close()

	for landingExitRows.Next() {
		var kind string
		var m api.MetricStat
		if err := landingExitRows.Scan(&kind, &m.Name, &m.Value); err != nil {
			return err
		}
		switch kind {
		case "landing":
			stats.TopLandingPages = append(stats.TopLandingPages, m)
		case "exit":
			stats.TopExitPages = append(stats.TopExitPages, m)
		}
	}
	if err := landingExitRows.Err(); err != nil {
		return fmt.Errorf("failed to read landing and exit rows: %w", err)
	}

	return nil
}

func (s *Store) querySiteGoals(ctx context.Context, params api.AnalyticsParams, truncUnit string, filterSQL string, filterArgs []any, stats *api.SiteStats) error {
	goals, err := s.GetGoals(ctx, params.SiteID)
	if err != nil {
		return fmt.Errorf("failed to fetch goals: %w", err)
	}

	pathCounts, eventCounts := map[string]int{}, map[string]int{}
	countsByType := map[string]map[string]int{"path": pathCounts, "event": eventCounts}
	for _, goal := range goals {
		if counts := countsByType[goal.Type]; counts != nil {
			counts[goal.Value] = 0
		}
	}
	if err := s.queryGoalConversions(ctx, params, "hits", "path", pathCounts, filterSQL, filterArgs); err != nil {
		return fmt.Errorf("failed to calc path goal conversions: %w", err)
	}
	if err := s.queryGoalConversions(ctx, params, "events", "name", eventCounts, filterSQL, filterArgs); err != nil {
		return fmt.Errorf("failed to calc event goal conversions: %w", err)
	}
	if canIncludeImportedSiteAggregates(params, truncUnit) {
		if err := s.queryImportedEventGoalConversions(ctx, params, eventCounts); err != nil {
			return err
		}
	}

	for _, goal := range goals {
		conversions := countsByType[goal.Type][goal.Value]
		rate := 0.0
		if stats.UniqueSessions > 0 {
			rate = (float64(conversions) / float64(stats.UniqueSessions)) * 100
		}

		stats.Goals = append(stats.Goals, api.GoalStats{
			GoalID:         goal.ID,
			Name:           goal.Name,
			Conversions:    conversions,
			ConversionRate: rate,
		})
	}

	return nil
}
