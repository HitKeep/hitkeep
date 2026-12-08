package database

import (
	"context"
	"database/sql"
	"fmt"

	"hitkeep/api"
)

func (s *Store) GetBrokenLinks(ctx context.Context, p api.AnalyticsParams, f api.BrokenLinkFilters, limit, offset int) (api.BrokenLinksReport, error) {
	report := api.BrokenLinksReport{Items: []api.BrokenLink{}}
	if !f.Valid() || limit < 1 || limit > 50 || offset < 0 {
		return report, fmt.Errorf("invalid broken link report parameters")
	}
	// Build cohorts separately: a goal reached in the comparison period may
	// select a different session than the same goal in the current period.
	window := func(params api.AnalyticsParams, current bool) (string, []any, error) {
		filter, args := buildReportHitFilters(params.Filters, "h", false)
		switch f.StatusClass {
		case "4xx":
			filter += " AND h.status_code < 500"
		case "5xx":
			filter += " AND h.status_code >= 500"
		}
		if f.StatusCode != nil {
			filter += " AND h.status_code = ?"
			args = append(args, *f.StatusCode)
		}
		cohort, cohortArgs, err := s.buildSessionFilter(ctx, params, "h")
		return `SELECT h.path, h.status_code, h.referrer, h.session_id, h.timestamp, ? AS current_period FROM hits h
			WHERE h.status_code >= 400 AND h.site_id = ? AND h.timestamp BETWEEN ? AND ?` + filter + cohort,
			append(append([]any{current, params.SiteID, params.Start, params.End}, args...), cohortArgs...), err
	}
	windows, args, err := window(p, true)
	if err != nil {
		return report, err
	}
	compare := !p.CompareStart.IsZero()
	if compare {
		p.Start, p.End = p.CompareStart, p.CompareEnd
		previous, prevArgs, err := window(p, false)
		if err != nil {
			return report, err
		}
		windows += " UNION ALL " + previous
		args = append(args, prevArgs...)
	}
	// Imported hits can predate queue normalization. Only display bounded
	// origin-relative paths and recognized HTTP(S) sources.
	//nolint:gosec // windows contains only fixed SQL fragments with bound values.
	query := `WITH observations AS (` + windows + `), cleaned AS (
		SELECT *, regexp_extract(path, '^([^?#]*)', 1) AS target,
		  regexp_extract(referrer, '(?i)^https?://(?:[^/?#@]*@)?([a-z0-9._-]+|\[[0-9a-f:]+\])(:[0-9]+)?(/[^?#]*)?(?:[?#].*)?$', ['host','port','pathname']) AS ref
		FROM observations
	), classified AS (
		SELECT *, CASE WHEN coalesce(ref.host,'') = '' OR length(referrer) > 2048 OR regexp_matches(ref.pathname, '[[:cntrl:]\\]') THEN 'unknown'
		    WHEN regexp_replace(lower(ref.host), '^www\.', '') = (SELECT regexp_replace(lower(domain), '^www\.', '') FROM sites WHERE id = ?) THEN 'internal'
		    ELSE 'external' END AS source_kind
		FROM cleaned
		WHERE length(target) BETWEEN 1 AND 2048 AND starts_with(target, '/') AND NOT starts_with(target,'//')
		  AND NOT regexp_matches(target,'(?i)[[:cntrl:]\\]|^/(?:%2f)|%5c|%0[0-9a-f]|%1[0-9a-f]|%7f')
		  AND (? = '' OR target = ?)
	), matching AS MATERIALIZED (
		SELECT *, CASE WHEN source_kind = 'unknown' THEN ''
			WHEN ref.pathname IN ('', '/') THEN lower(ref.host) || ref.port
			WHEN source_kind = 'internal' THEN ref.pathname
			ELSE lower(ref.host) || ref.port || ref.pathname END AS source_page
		FROM classified WHERE (? = '' OR source_kind = ?)
	), targets AS (
		SELECT target, status_code, count(*) FILTER (WHERE current_period) AS hits,
			count(DISTINCT session_id) FILTER (WHERE current_period) AS visitors,
			count(*) FILTER (WHERE NOT current_period) AS previous_hits,
			(coalesce(min(timestamp) FILTER (WHERE current_period), min(timestamp)) AT TIME ZONE 'UTC')::DATE::VARCHAR AS first_seen,
			(coalesce(max(timestamp) FILTER (WHERE current_period), max(timestamp)) AT TIME ZONE 'UTC')::DATE::VARCHAR AS last_seen
		FROM matching GROUP BY target, status_code
	), page AS (SELECT * FROM targets ORDER BY hits DESC, target, status_code LIMIT ? OFFSET ?),
	sources AS (
		SELECT m.target, m.status_code, source_kind, source_page, count(*) AS source_hits, sum(count(*)) OVER (PARTITION BY m.target,m.status_code,source_kind)::BIGINT AS class_hits
		FROM matching m JOIN page USING (target,status_code) WHERE m.current_period
		GROUP BY m.target,m.status_code,source_kind,source_page
		QUALIFY row_number() OVER (PARTITION BY m.target,m.status_code,source_kind ORDER BY source_hits DESC,source_page) <= ?
	)
	SELECT total, p.target, coalesce(p.status_code,0), coalesce(hits,0), coalesce(visitors,0), coalesce(previous_hits,0), coalesce(first_seen,''), coalesce(last_seen,''),
	       s.source_kind, coalesce(s.source_page,''), coalesce(s.source_hits,0), coalesce(s.class_hits,0)
	FROM (SELECT count(*) AS total FROM targets) totals LEFT JOIN page p ON TRUE LEFT JOIN sources s USING (target,status_code)
	ORDER BY hits DESC, p.target, p.status_code, s.source_kind, s.source_hits DESC, s.source_page`
	sourceLimit := 1
	if f.Path != "" {
		sourceLimit = 5
	}
	rows, err := s.db.QueryContext(ctx, query, append(args, p.SiteID, f.Path, f.Path, f.SourceKind, f.SourceKind, limit, offset, sourceLimit)...)
	if err != nil {
		return report, fmt.Errorf("query broken links: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var target, sourceKind sql.NullString
		var row api.BrokenLink
		var previous int64
		var source api.BrokenLinkSource
		if err := rows.Scan(&report.Total, &target, &row.StatusCode, &row.Hits, &row.Visitors, &previous, &row.FirstSeen, &row.LastSeen,
			&sourceKind, &source.Page, &source.Hits, &source.ClassHits); err != nil {
			return report, err
		}
		if !target.Valid {
			continue
		}
		if len(report.Items) == 0 || report.Items[len(report.Items)-1].Path != target.String || report.Items[len(report.Items)-1].StatusCode != row.StatusCode {
			row.Path = target.String
			row.Sources = []api.BrokenLinkSource{}
			if compare {
				row.PreviousHits, row.Delta = &previous, new(row.Hits-previous)
				if previous != 0 {
					row.Percent = new(float64(*row.Delta) * 100 / float64(previous))
				}
			}
			report.Items = append(report.Items, row)
		}
		if sourceKind.Valid {
			source.Kind = sourceKind.String
			item := &report.Items[len(report.Items)-1]
			item.Sources = append(item.Sources, source)
		}
	}
	return report, rows.Err()
}
