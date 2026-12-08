package database

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strings"

	"hitkeep/api"
)

// breakdownDimensions maps each breakdown dimension to its hit expression,
// using the same classifications as the site overview's top lists.
var breakdownDimensions = map[string]string{
	"page":         "h.path",
	"referrer":     "hk_external_referrer(h.referrer, h.site_id)",
	"browser":      "COALESCE(h.browser, hk_browser(h.user_agent))",
	"device":       "COALESCE(h.device_type, hk_device(h.user_agent, h.viewport_width))",
	"country":      "hk_country(h.country_code)",
	"city":         "COALESCE(NULLIF(TRIM(h.city), ''), '(Unknown)')",
	"provider":     "COALESCE(NULLIF(TRIM(h.provider), ''), '(Unknown)')",
	"asn":          "hk_asn(h.asn, h.asn_org)",
	"language":     "hk_language(h.language)",
	"ai_source":    "hk_ai_source(h.referrer)",
	"utm_source":   "COALESCE(NULLIF(TRIM(h.utm_source), ''), '(Unspecified)')",
	"utm_medium":   "COALESCE(NULLIF(TRIM(h.utm_medium), ''), '(Unspecified)')",
	"utm_campaign": "COALESCE(NULLIF(TRIM(h.utm_campaign), ''), '(Unspecified)')",
	"utm_content":  "COALESCE(NULLIF(TRIM(h.utm_content), ''), '(Unspecified)')",
	"utm_term":     "COALESCE(NULLIF(TRIM(h.utm_term), ''), '(Unspecified)')",
}

// agentDimensions classify user agents. They are grouped by raw agent first
// and classified per distinct agent: the pattern walk is too slow per hit.
var agentDimensions = map[string]string{
	"ai_bot": "hk_ai_bot",
}

// These additional filter values are available to site reports only.
var siteFilterDimensions = map[string]string{
	"hostname":      "COALESCE(NULLIF(TRIM(h.hostname), ''), '(Unknown Host)')",
	"referrer_host": referrerHostExpr("h."),
	"qr_code_id":    "CAST(h.qr_code_id AS VARCHAR)",
}

func IsSiteReportDimension(dimension string) bool {
	return IsReportDimension(dimension) || siteFilterDimensions[dimension] != "" || dimension == "entry_source"
}

// BreakdownDimensions lists the dimensions GetDimensionBreakdown accepts.
func BreakdownDimensions() []string {
	names := slices.AppendSeq(slices.Collect(maps.Keys(breakdownDimensions)), maps.Keys(agentDimensions))
	names = append(names, "channel")
	slices.Sort(names)
	return names
}

// GetDimensionBreakdown counts pageviews and visitors per value of one
// dimension, largest first. It reads tracked hits only; imported history is
// not broken down.
func (s *Store) GetDimensionBreakdown(ctx context.Context, params api.AnalyticsParams, dimension string, limit int) ([]api.DimensionStat, error) {
	page, err := s.GetDimensionBreakdownPage(ctx, params, dimension, "", "", "", limit, 0)
	return page.Items, err
}

// IsReportDimension includes the dashboard-only session and category breakdowns.
func IsReportDimension(dimension string) bool {
	return breakdownDimensions[dimension] != "" || agentDimensions[dimension] != "" || dimension == "landing" || dimension == "exit" || dimension == "ai_bot_category" || dimension == "channel"
}

func breakdownOrderBy(dimension, sortField, sortOrder string) string {
	dir := "DESC"
	if strings.EqualFold(sortOrder, "asc") {
		dir = "ASC"
	}
	switch sortField {
	case "name":
		return "name " + dir + ", pageviews DESC"
	case "visitors":
		return "visitors " + dir + ", name ASC"
	case "share":
		if dimension == "landing" || dimension == "exit" || dimension == "channel" {
			return "visitors " + dir + ", name ASC"
		}
		return "pageviews " + dir + ", name ASC"
	default:
		return "pageviews " + dir + ", name ASC"
	}
}

func (s *Store) GetDimensionBreakdownPage(ctx context.Context, params api.AnalyticsParams, dimension, search, sortField, sortOrder string, limit, offset int) (api.DimensionBreakdownPage, error) {
	result := api.DimensionBreakdownPage{Items: []api.DimensionStat{}}
	if !IsSiteReportDimension(dimension) || limit < 1 || offset < 0 {
		return result, fmt.Errorf("invalid breakdown parameters")
	}
	filtersForHits := params.Filters
	var channelFilter string
	var channelArgs []any
	if dimension == "channel" {
		filtersForHits, channelFilter, channelArgs = splitChannelFilters(filtersForHits, "channel")
	}
	filterSQL, filterArgs := buildReportHitFilters(filtersForHits, "h", params.UTMOverview)
	sessionSQL, sessionArgs, err := s.buildSessionFilter(ctx, params, "h")
	if err != nil {
		return result, err
	}
	filters := filterSQL + sessionSQL
	args := append([]any{params.SiteID, params.Start, params.End}, filterArgs...)
	args = append(args, sessionArgs...)
	classify := agentDimensions[dimension]
	if dimension == "ai_bot_category" {
		classify = "hk_ai_bot_category"
	}
	var grouped string
	switch {
	case dimension == "channel":
		grouped = `WITH activity AS MATERIALIZED (
			SELECT h.session_id, count(*) AS views FROM hits h
			WHERE h.site_id = ? AND h.timestamp BETWEEN ? AND ?` + filters + ` GROUP BY h.session_id
		), channels AS (` + sessionChannelsSQL("SEMI JOIN activity USING (session_id) WHERE ch.site_id = ?") + `)
		SELECT channel AS name, sum(views) AS pageviews, count(*) AS visitors
		FROM activity JOIN channels USING (session_id) WHERE true` + channelFilter + ` GROUP BY channel`
		args = append(args, params.SiteID)
		args = append(args, channelArgs...)
	case dimension == "landing" || dimension == "exit" || dimension == "entry_source":
		agg := "arg_min"
		if dimension == "exit" {
			agg = "arg_max"
		}
		value := agg + "(h.path, (h.timestamp, h.path, COALESCE(h.page_id, '00000000-0000-0000-0000-000000000000'::UUID)))"
		if dimension == "entry_source" {
			value = "arg_min(" + entrySourceSQL + ", (h.timestamp, h.page_id, h.id))"
		}
		//nolint:gosec // value and filters are allowlisted.
		grouped = fmt.Sprintf(`WITH endpoints AS (
			SELECT %s AS name
			FROM hits h
			SEMI JOIN (
				SELECT h.session_id
				FROM hits h
				WHERE h.site_id = ? AND h.timestamp >= ? AND h.timestamp <= ?%s
			) ms ON ms.session_id = h.session_id
			WHERE h.site_id = ?
			GROUP BY h.session_id
		) SELECT name, COUNT(*) AS pageviews, COUNT(*) AS visitors FROM endpoints GROUP BY name`, value, filters)
		args = append(args, params.SiteID)
	case classify != "" || dimension == "referrer" || dimension == "ai_source":
		column, expr := "referrer", breakdownDimensions[dimension]
		if classify != "" {
			column, expr = "user_agent", classify+"(h.user_agent)"
		}
		// Classify distinct inputs once, then count sessions across all inputs with the same label.
		//nolint:gosec // column, expr and filters are allowlisted.
		grouped = fmt.Sprintf(`WITH classified AS MATERIALIZED (
		    SELECT h.%[1]s AS raw_value, %[2]s AS name
		    FROM (
		        SELECT DISTINCT h.%[1]s, h.site_id FROM hits h
		        WHERE h.site_id = ? AND h.timestamp >= ? AND h.timestamp <= ?%[3]s
		    ) h
		)
		SELECT c.name, COUNT(*) AS pageviews, COUNT(DISTINCT h.session_id) AS visitors
		FROM hits h JOIN classified c ON c.raw_value IS NOT DISTINCT FROM h.%[1]s
		WHERE h.site_id = ? AND h.timestamp >= ? AND h.timestamp <= ?%[3]s AND c.name IS NOT NULL
		GROUP BY c.name`, column, expr, filters)
		args = append(args, params.SiteID, params.Start, params.End)
		args = append(args, filterArgs...)
		args = append(args, sessionArgs...)
	default:
		expr := cmp.Or(breakdownDimensions[dimension], siteFilterDimensions[dimension])
		if params.UTMOverview && strings.HasPrefix(dimension, "utm_") {
			expr = utmValueSQL("h." + dimension)
		}
		//nolint:gosec // expression and filters are allowlisted.
		grouped = fmt.Sprintf(`SELECT %s AS name, COUNT(*) AS pageviews, COUNT(DISTINCT h.session_id) AS visitors
            FROM hits h WHERE h.site_id = ? AND h.timestamp >= ? AND h.timestamp <= ?%s GROUP BY name`, expr, filters)
	}
	pattern := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(search) + "%"
	orderBy := breakdownOrderBy(dimension, sortField, sortOrder)
	// The count row survives offsets past the last matching row.
	//nolint:gosec // grouped and orderBy contain only allowlisted SQL, all values are parameters.
	query := `WITH grouped AS (` + grouped + `),
        matched AS MATERIALIZED (SELECT * FROM grouped WHERE name ILIKE ? ESCAPE '!'),
        page AS (SELECT * FROM matched ORDER BY ` + orderBy + ` LIMIT ? OFFSET ?)
        SELECT total, name, coalesce(pageviews, 0), coalesce(visitors, 0)
        FROM (SELECT count(*) AS total FROM matched) counts LEFT JOIN page ON true
        ORDER BY ` + orderBy
	rows, err := s.db.QueryContext(ctx, query, append(args, pattern, limit, offset)...)
	if err != nil {
		return result, fmt.Errorf("query %s breakdown: %w", dimension, err)
	}
	defer rows.Close()
	for rows.Next() {
		var name sql.NullString
		var stat api.DimensionStat
		if err := rows.Scan(&result.Total, &name, &stat.Pageviews, &stat.Visitors); err != nil {
			return result, err
		}
		if name.Valid {
			stat.Name = name.String
			result.Items = append(result.Items, stat)
		}
	}
	return result, rows.Err()
}
