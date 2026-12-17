package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	duckdb "github.com/duckdb/duckdb-go/v2"
	"github.com/google/uuid"

	"hitkeep/api"
)

type SearchConsoleFactInput struct {
	SiteID          uuid.UUID
	PropertyURI     string
	Date            time.Time
	Query           string
	Page            string
	Country         string
	Device          string
	Clicks          int
	Impressions     int
	CTR             float64
	Position        float64
	AggregationType string
	DataState       string
	ImportedAt      time.Time
}

type SearchConsoleFactScope struct {
	SiteID      uuid.UUID
	PropertyURI string
	StartDate   time.Time
	EndDate     time.Time
	DataState   string
	// TotalsComplete means all query-free totals were fetched for the range,
	// including dates for which Google returned no rows.
	TotalsComplete bool
	// MappingRevision binds a completed Web day to the grant checked at
	// replacement time. Unbound checkpoints cannot authorize recovery.
	MappingRevision uuid.UUID
}

var searchConsoleFactColumns = []string{
	"site_id", "property_uri", "date", "query", "page", "country", "device",
	"clicks", "impressions", "ctr", "position", "aggregation_type", "data_state", "imported_at",
}

// ReplaceSearchConsoleFacts atomically replaces one bounded Search Console
// date range. It deliberately avoids INSERT ... ON CONFLICT: the facts table
// is append-heavy analytics data and carries no ART indexes after migration.
func (s *Store) ReplaceSearchConsoleFacts(ctx context.Context, scope SearchConsoleFactScope, inputs []SearchConsoleFactInput) error {
	normalizedScope, err := normalizeSearchConsoleFactScope(scope)
	if err != nil {
		return err
	}
	normalizedInputs, err := normalizeSearchConsoleFactInputs(normalizedScope, inputs)
	if err != nil {
		return err
	}

	return s.WithDuckDBSession(ctx, DuckDBSessionOptions{}, func(conn *sql.Conn) (retErr error) {
		if _, err := conn.ExecContext(ctx, "BEGIN TRANSACTION"); err != nil {
			return fmt.Errorf("begin Search Console fact replacement: %w", err)
		}
		defer func() {
			if p := recover(); p != nil {
				_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
				panic(p)
			}
			if retErr != nil {
				if _, rollbackErr := conn.ExecContext(context.Background(), "ROLLBACK"); rollbackErr != nil {
					retErr = errors.Join(retErr, fmt.Errorf("rollback Search Console fact replacement: %w", rollbackErr))
				}
			}
		}()

		if _, err := conn.ExecContext(ctx, `
			DELETE FROM search_console_facts
			WHERE site_id = ? AND property_uri = ? AND data_state = ? AND date BETWEEN ? AND ?
		`, normalizedScope.SiteID, normalizedScope.PropertyURI, normalizedScope.DataState, normalizedScope.StartDate, normalizedScope.EndDate); err != nil {
			return fmt.Errorf("delete replaced Search Console facts: %w", err)
		}

		if len(normalizedInputs) > 0 {
			if err := withAppenderOnConn(conn, "search_console_facts", searchConsoleFactColumns, func(appender rowAppender) error {
				for _, input := range normalizedInputs {
					if err := appender.AppendRow(searchConsoleFactValues(input)...); err != nil {
						return fmt.Errorf("append Search Console fact: %w", err)
					}
				}
				return nil
			}); err != nil {
				return err
			}
		}

		if _, err := conn.ExecContext(ctx, `
			DELETE FROM search_console_totals_days
			WHERE site_id = ? AND property_uri = ? AND data_state = ? AND date BETWEEN ? AND ?
		`, normalizedScope.SiteID, normalizedScope.PropertyURI, normalizedScope.DataState, normalizedScope.StartDate, normalizedScope.EndDate); err != nil {
			return fmt.Errorf("delete replaced Search Console totals checkpoints: %w", err)
		}
		if normalizedScope.TotalsComplete {
			if err := appendSearchConsoleTotalsDays(conn, normalizedScope, normalizedInputs); err != nil {
				return fmt.Errorf("record Search Console totals checkpoints: %w", err)
			}
		}
		if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
			return fmt.Errorf("commit Search Console fact replacement: %w", err)
		}
		return nil
	})
}

// Count normalized facts before the transaction commits. A later COPY must
// preserve this count even if it finds no facts for a completed day.
func appendSearchConsoleTotalsDays(conn *sql.Conn, scope SearchConsoleFactScope, facts []SearchConsoleFactInput) error {
	counts := make(map[time.Time]int64)
	for _, fact := range facts {
		counts[fact.Date]++
	}
	var revision driver.Value
	if scope.MappingRevision != uuid.Nil {
		revision = duckdb.UUID(scope.MappingRevision)
	}
	replaced := time.Now().UTC()
	columns := []string{"site_id", "property_uri", "data_state", "date", "mapping_revision", "replaced_at", "web_fact_count"}
	return withAppenderOnConn(conn, "search_console_totals_days", columns, func(appender rowAppender) error {
		for day := scope.StartDate; !day.After(scope.EndDate); day = day.AddDate(0, 0, 1) {
			if err := appender.AppendRow(duckdb.UUID(scope.SiteID), scope.PropertyURI, scope.DataState, day, revision, replaced, counts[day]); err != nil {
				return err
			}
		}
		return nil
	})
}

func normalizeSearchConsoleFactScope(scope SearchConsoleFactScope) (SearchConsoleFactScope, error) {
	if scope.SiteID == uuid.Nil {
		return SearchConsoleFactScope{}, fmt.Errorf("site id is required")
	}
	scope.PropertyURI = strings.TrimSpace(scope.PropertyURI)
	if scope.PropertyURI == "" {
		return SearchConsoleFactScope{}, fmt.Errorf("property uri is required")
	}
	if scope.StartDate.IsZero() || scope.EndDate.IsZero() {
		return SearchConsoleFactScope{}, fmt.Errorf("start and end dates are required")
	}
	scope.StartDate = searchConsoleReportDate(scope.StartDate)
	scope.EndDate = searchConsoleReportDate(scope.EndDate)
	if scope.EndDate.Before(scope.StartDate) {
		return SearchConsoleFactScope{}, fmt.Errorf("end date must not precede start date")
	}
	scope.DataState = strings.ToLower(strings.TrimSpace(scope.DataState))
	if scope.DataState == "" {
		scope.DataState = "final"
	}
	return scope, nil
}

type searchConsoleFactKey struct {
	Date            time.Time
	Query           string
	Page            string
	Country         string
	Device          string
	AggregationType string
}

func normalizeSearchConsoleFactInputs(scope SearchConsoleFactScope, inputs []SearchConsoleFactInput) ([]SearchConsoleFactInput, error) {
	normalized := make([]SearchConsoleFactInput, 0, len(inputs))
	positions := make(map[searchConsoleFactKey]int, len(inputs))
	for _, input := range inputs {
		if input.SiteID == uuid.Nil {
			input.SiteID = scope.SiteID
		}
		input.PropertyURI = strings.TrimSpace(input.PropertyURI)
		if input.PropertyURI == "" {
			input.PropertyURI = scope.PropertyURI
		}
		if input.Date.IsZero() {
			return nil, fmt.Errorf("date is required")
		}
		input.Date = searchConsoleReportDate(input.Date)
		input.Query = strings.TrimSpace(input.Query)
		input.Page = strings.TrimSpace(input.Page)
		input.Country = normalizeSearchConsoleCountry(input.Country)
		input.Device = strings.ToUpper(strings.TrimSpace(input.Device))
		input.AggregationType = strings.TrimSpace(input.AggregationType)
		input.DataState = strings.ToLower(strings.TrimSpace(input.DataState))
		if input.DataState == "" {
			input.DataState = "final"
		}
		if input.ImportedAt.IsZero() {
			input.ImportedAt = time.Now().UTC()
		} else {
			input.ImportedAt = input.ImportedAt.UTC()
		}

		if input.SiteID != scope.SiteID || input.PropertyURI != scope.PropertyURI || input.DataState != scope.DataState || input.Date.Before(scope.StartDate) || input.Date.After(scope.EndDate) {
			return nil, fmt.Errorf("search console fact is outside replacement scope")
		}
		key := searchConsoleFactKey{
			Date: input.Date, Query: input.Query, Page: input.Page, Country: input.Country,
			Device: input.Device, AggregationType: input.AggregationType,
		}
		if position, ok := positions[key]; ok {
			normalized[position] = input
			continue
		}
		positions[key] = len(normalized)
		normalized = append(normalized, input)
	}
	return normalized, nil
}

func searchConsoleFactValues(input SearchConsoleFactInput) []driver.Value {
	return []driver.Value{
		duckdb.UUID(input.SiteID), input.PropertyURI, input.Date, input.Query, input.Page, input.Country, input.Device,
		int64(input.Clicks), int64(input.Impressions), input.CTR, input.Position, input.AggregationType, input.DataState, input.ImportedAt,
	}
}

func (s *Store) GetSearchConsoleOverview(ctx context.Context, params api.SearchConsoleReportParams) (api.SearchConsoleOverview, error) {
	from, args := searchConsoleReportSource(params, "")
	var overview api.SearchConsoleOverview
	if err := s.db.QueryRowContext(ctx, `
		SELECT
			COALESCE(SUM(clicks), 0) AS clicks,
			COALESCE(SUM(impressions), 0) AS impressions,
			CASE WHEN COALESCE(SUM(impressions), 0) > 0
				THEN COALESCE(SUM(clicks), 0)::DOUBLE / SUM(impressions)
				ELSE 0
			END AS ctr,
			CASE WHEN COALESCE(SUM(impressions), 0) > 0
				THEN COALESCE(SUM(position * impressions) / NULLIF(SUM(impressions) FILTER (WHERE position IS NOT NULL), 0), 0)
				ELSE 0
			END AS average_position
		`+from,
		args...,
	).Scan(&overview.Clicks, &overview.Impressions, &overview.CTR, &overview.AveragePosition); err != nil {
		return api.SearchConsoleOverview{}, fmt.Errorf("get Search Console overview: %w", err)
	}
	overview.DataSource = "google_search_console"
	return overview, nil
}

func (s *Store) GetSearchConsoleSeries(ctx context.Context, params api.SearchConsoleReportParams) (api.SearchConsoleSeriesResponse, error) {
	from, args := searchConsoleReportSource(params, "")
	// #nosec G202 -- from is built from fixed clauses and parameterized values only.
	rows, err := s.db.QueryContext(ctx, `
		SELECT
			date,
			COALESCE(SUM(clicks), 0) AS clicks,
			COALESCE(SUM(impressions), 0) AS impressions,
			CASE WHEN COALESCE(SUM(impressions), 0) > 0
				THEN COALESCE(SUM(clicks), 0)::DOUBLE / SUM(impressions)
				ELSE 0
			END AS ctr,
			CASE WHEN COALESCE(SUM(impressions), 0) > 0
				THEN COALESCE(SUM(position * impressions) / NULLIF(SUM(impressions) FILTER (WHERE position IS NOT NULL), 0), 0)
				ELSE 0
			END AS average_position
		`+from+`
		GROUP BY date
		ORDER BY date ASC
	`, args...)
	if err != nil {
		return api.SearchConsoleSeriesResponse{}, fmt.Errorf("query Search Console series: %w", err)
	}
	defer rows.Close()

	response := api.SearchConsoleSeriesResponse{DataSource: "google_search_console", Series: []api.SearchConsoleMetricPoint{}}
	for rows.Next() {
		var date time.Time
		var point api.SearchConsoleMetricPoint
		if err := rows.Scan(&date, &point.Clicks, &point.Impressions, &point.CTR, &point.AveragePosition); err != nil {
			return api.SearchConsoleSeriesResponse{}, fmt.Errorf("scan Search Console series: %w", err)
		}
		point.Date = api.NewDateOnly(date)
		response.Series = append(response.Series, point)
	}
	if err := rows.Err(); err != nil {
		return api.SearchConsoleSeriesResponse{}, fmt.Errorf("read Search Console series: %w", err)
	}
	return response, nil
}

// ListSearchConsoleAudienceTotalsDays returns days whose totals were imported,
// including empty responses. Facts imported before checkpoints existed remain
// evidence of completion.
func (s *Store) ListSearchConsoleAudienceTotalsDays(ctx context.Context, siteID uuid.UUID, propertyURI string, start, end time.Time) ([]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT date FROM (
			SELECT site_id, property_uri, data_state, date FROM search_console_totals_days
			UNION ALL
			SELECT site_id, property_uri, data_state, date FROM search_console_facts
			WHERE `+searchConsoleAudienceTotals+`
		) completed
		WHERE site_id = ? AND property_uri = ? AND data_state = 'final' AND date BETWEEN ? AND ?
	`, siteID, strings.TrimSpace(propertyURI), searchConsoleReportDate(start), searchConsoleReportDate(end))
	if err != nil {
		return nil, fmt.Errorf("query Search Console audience totals days: %w", err)
	}
	defer rows.Close()

	var days []time.Time
	for rows.Next() {
		var day time.Time
		if err := rows.Scan(&day); err != nil {
			return nil, fmt.Errorf("scan Search Console audience totals day: %w", err)
		}
		days = append(days, searchConsoleReportDate(day))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read Search Console audience totals days: %w", err)
	}
	return days, nil
}

func (s *Store) GetSearchConsoleDimension(ctx context.Context, params api.SearchConsoleReportParams, dimension string) (api.SearchConsoleDimensionResponse, error) {
	column, ok := searchConsoleDimensionColumn(dimension)
	if !ok {
		return api.SearchConsoleDimensionResponse{}, fmt.Errorf("unsupported Search Console dimension %q", dimension)
	}
	if params.Limit <= 0 {
		params.Limit = 10
	}
	if params.Limit > 100 {
		params.Limit = 100
	}
	from, args := searchConsoleReportSource(params, dimension)
	args = append(args, params.Limit)
	// #nosec G202 -- column is selected through searchConsoleDimensionColumn; report values stay parameterized.
	rows, err := s.db.QueryContext(ctx, `
		SELECT
			`+column+` AS value,
			COALESCE(SUM(clicks), 0) AS clicks,
			COALESCE(SUM(impressions), 0) AS impressions,
			CASE WHEN COALESCE(SUM(impressions), 0) > 0
				THEN COALESCE(SUM(clicks), 0)::DOUBLE / SUM(impressions)
				ELSE 0
			END AS ctr,
			CASE WHEN COALESCE(SUM(impressions), 0) > 0
				THEN COALESCE(SUM(position * impressions) / NULLIF(SUM(impressions) FILTER (WHERE position IS NOT NULL), 0), 0)
				ELSE 0
			END AS average_position
		`+from+`
		GROUP BY `+column+`
		ORDER BY clicks DESC, impressions DESC, value ASC
		LIMIT ?
	`, args...)
	if err != nil {
		return api.SearchConsoleDimensionResponse{}, fmt.Errorf("query Search Console %s rows: %w", dimension, err)
	}
	defer rows.Close()

	response := api.SearchConsoleDimensionResponse{DataSource: "google_search_console", Dimension: dimension, Rows: []api.SearchConsoleDimensionRow{}}
	for rows.Next() {
		var row api.SearchConsoleDimensionRow
		if err := rows.Scan(&row.Value, &row.Clicks, &row.Impressions, &row.CTR, &row.AveragePosition); err != nil {
			return api.SearchConsoleDimensionResponse{}, fmt.Errorf("scan Search Console %s rows: %w", dimension, err)
		}
		response.Rows = append(response.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return api.SearchConsoleDimensionResponse{}, fmt.Errorf("read Search Console %s rows: %w", dimension, err)
	}
	return response, nil
}

func searchConsoleDimensionColumn(dimension string) (string, bool) {
	switch dimension {
	case "query":
		return "query", true
	case "page":
		return "page", true
	case "country":
		return "country", true
	case "device":
		return "device", true
	default:
		return "", false
	}
}

// Read older days through their legacy shapes until scheduled publication
// removes them. Pin v2 to the active grant, never an old grant for the same
// property. Both sides share one snapshot, including during a cutover.
func searchConsoleReportSource(params api.SearchConsoleReportParams, dimension string) (string, []any) {
	where, args := searchConsoleSliceWhere(params, dimension)
	if params.MappingRevision == uuid.Nil {
		return "FROM search_console_facts " + where, args
	}
	key := SearchConsoleV2Key{
		SiteID: params.SiteID, PropertyURI: strings.TrimSpace(params.PropertyURI),
		Revision: params.MappingRevision, Scope: SearchConsoleScopeOverall,
	}
	p := SearchConsolePerformanceParams{
		To: searchConsoleReportDate(params.End), Page: strings.TrimSpace(params.Page),
		Country: normalizeSearchConsoleCountry(params.Country), Device: strings.ToUpper(strings.TrimSpace(params.Device)),
	}
	shape := p
	if shape.Page == "" {
		shape.Page = strings.TrimSpace(params.Path)
	}
	table := map[string]string{"query": "queries", "page": "pages", "country": "countries", "device": "devices"}[dimension]
	from, current := p.performanceFacts(key, shape.dataset(key.Scope, table), searchConsoleReportDate(params.Start))
	if path := strings.TrimSpace(params.Path); p.Page == "" && path != "" {
		from += " AND " + searchConsolePagePathExpr() + " = ?"
		current = append(current, normalizeSearchConsolePagePath(path))
	}
	return `FROM (
		SELECT date, query, page, country, device, clicks, impressions, position
		FROM search_console_facts ` + where + `
		UNION ALL
		SELECT c.date, f.query, f.page, f.country, f.device, f.clicks, f.impressions, f.position
		` + from + ` AND NOT EXISTS (
			SELECT 1 FROM search_console_facts legacy
			WHERE legacy.site_id = c.site_id AND legacy.property_uri = c.property_uri
				AND legacy.date = c.date AND legacy.data_state = 'final'
		)
	) AS report`, append(args, current...)
}

// Each imported day holds three shapes of rows. Google omits anonymized
// searches from any request grouped by query, and from page requests also
// grouped by country or device, so only the two query-free shapes carry full
// totals: page totals and audience totals. Query rows serve the query report,
// combinations neither totals shape covers, and days imported before totals.
const (
	searchConsolePageTotals     = "(query = '' AND country = '' AND device = '')"
	searchConsoleAudienceTotals = "(query = '' AND page = '')"
	searchConsoleQueryRows      = "query <> ''"
)

// searchConsoleSliceWhere selects the one shape of rows that answers a report
// grouped by dimension ("" for overview and series) under params' filters.
func searchConsoleSliceWhere(params api.SearchConsoleReportParams, dimension string) (string, []any) {
	where, args := searchConsoleReportWhere(params)
	byPage := dimension == "page" || strings.TrimSpace(params.Page) != "" || strings.TrimSpace(params.Path) != ""
	byAudience := dimension == "country" || dimension == "device" || strings.TrimSpace(params.Country) != "" || strings.TrimSpace(params.Device) != ""
	totals := searchConsoleAudienceTotals
	switch {
	case dimension == "query" || byPage && byAudience:
		return where + " AND " + searchConsoleQueryRows, args
	case byPage:
		totals = searchConsolePageTotals
	}
	// Days imported before totals existed fall back to their query rows until
	// a manual sync re-imports them. Unqualified columns in the subquery refer
	// to its own rows.
	return where + ` AND (` + totals + ` OR (` + searchConsoleQueryRows + ` AND NOT EXISTS (
		SELECT 1 FROM search_console_facts totals
		WHERE totals.site_id = search_console_facts.site_id
			AND totals.property_uri = search_console_facts.property_uri
			AND totals.data_state = search_console_facts.data_state
			AND totals.date = search_console_facts.date
			AND ` + totals + `
	)))`, args
}

func searchConsoleReportWhere(params api.SearchConsoleReportParams) (string, []any) {
	clauses := []string{
		"site_id = ?",
		"property_uri = ?",
		"data_state = 'final'",
		"date BETWEEN ? AND ?",
	}
	args := []any{
		params.SiteID,
		strings.TrimSpace(params.PropertyURI),
		searchConsoleReportDate(params.Start),
		searchConsoleReportDate(params.End),
	}
	if page := strings.TrimSpace(params.Page); page != "" {
		clauses = append(clauses, "page = ?")
		args = append(args, page)
	} else if path := strings.TrimSpace(params.Path); path != "" {
		clauses = append(clauses, searchConsolePagePathExpr()+" = ?")
		args = append(args, normalizeSearchConsolePagePath(path))
	}
	if country := strings.TrimSpace(params.Country); country != "" {
		clauses = append(clauses, "country = ?")
		args = append(args, normalizeSearchConsoleCountry(country))
	}
	if device := strings.TrimSpace(params.Device); device != "" {
		clauses = append(clauses, "device = ?")
		args = append(args, strings.ToUpper(device))
	}
	return "WHERE " + strings.Join(clauses, " AND "), args
}

func searchConsoleReportDate(value time.Time) time.Time {
	year, month, day := value.UTC().Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func searchConsolePagePathExpr() string {
	return `CASE
		WHEN page LIKE 'http://%' OR page LIKE 'https://%'
			THEN COALESCE(NULLIF(regexp_extract(page, '^https?://[^/?#]+([^?#]*)', 1), ''), '/')
		ELSE COALESCE(NULLIF(regexp_extract(page, '^([^?#]*)', 1), ''), '/')
	END`
}

func normalizeSearchConsolePagePath(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "/"
	}
	if parsed, err := url.Parse(trimmed); err == nil && parsed.IsAbs() {
		if parsed.Path == "" {
			return "/"
		}
		return parsed.Path
	}
	withoutQuery, _, _ := strings.Cut(trimmed, "?")
	withoutFragment, _, _ := strings.Cut(withoutQuery, "#")
	withoutFragment = strings.TrimSpace(withoutFragment)
	if withoutFragment == "" {
		return "/"
	}
	if !strings.HasPrefix(withoutFragment, "/") {
		return "/" + withoutFragment
	}
	return withoutFragment
}

func normalizeSearchConsoleCountry(value string) string {
	code := strings.ToUpper(strings.TrimSpace(value))
	if len(code) == 2 {
		if alpha3, ok := searchConsoleAlpha2ToAlpha3[code]; ok {
			return alpha3
		}
	}
	return code
}

var searchConsoleAlpha2ToAlpha3 = map[string]string{
	"AD": "AND", "AE": "ARE", "AF": "AFG", "AG": "ATG", "AI": "AIA", "AL": "ALB", "AM": "ARM", "AO": "AGO", "AQ": "ATA", "AR": "ARG",
	"AS": "ASM", "AT": "AUT", "AU": "AUS", "AW": "ABW", "AX": "ALA", "AZ": "AZE", "BA": "BIH", "BB": "BRB", "BD": "BGD", "BE": "BEL",
	"BF": "BFA", "BG": "BGR", "BH": "BHR", "BI": "BDI", "BJ": "BEN", "BL": "BLM", "BM": "BMU", "BN": "BRN", "BO": "BOL", "BQ": "BES",
	"BR": "BRA", "BS": "BHS", "BT": "BTN", "BV": "BVT", "BW": "BWA", "BY": "BLR", "BZ": "BLZ", "CA": "CAN", "CC": "CCK", "CD": "COD",
	"CF": "CAF", "CG": "COG", "CH": "CHE", "CI": "CIV", "CK": "COK", "CL": "CHL", "CM": "CMR", "CN": "CHN", "CO": "COL", "CR": "CRI",
	"CU": "CUB", "CV": "CPV", "CW": "CUW", "CX": "CXR", "CY": "CYP", "CZ": "CZE", "DE": "DEU", "DJ": "DJI", "DK": "DNK", "DM": "DMA",
	"DO": "DOM", "DZ": "DZA", "EC": "ECU", "EE": "EST", "EG": "EGY", "EH": "ESH", "ER": "ERI", "ES": "ESP", "ET": "ETH", "FI": "FIN",
	"FJ": "FJI", "FK": "FLK", "FM": "FSM", "FO": "FRO", "FR": "FRA", "GA": "GAB", "GB": "GBR", "GD": "GRD", "GE": "GEO", "GF": "GUF",
	"GG": "GGY", "GH": "GHA", "GI": "GIB", "GL": "GRL", "GM": "GMB", "GN": "GIN", "GP": "GLP", "GQ": "GNQ", "GR": "GRC", "GS": "SGS",
	"GT": "GTM", "GU": "GUM", "GW": "GNB", "GY": "GUY", "HK": "HKG", "HM": "HMD", "HN": "HND", "HR": "HRV", "HT": "HTI", "HU": "HUN",
	"ID": "IDN", "IE": "IRL", "IL": "ISR", "IM": "IMN", "IN": "IND", "IO": "IOT", "IQ": "IRQ", "IR": "IRN", "IS": "ISL", "IT": "ITA",
	"JE": "JEY", "JM": "JAM", "JO": "JOR", "JP": "JPN", "KE": "KEN", "KG": "KGZ", "KH": "KHM", "KI": "KIR", "KM": "COM", "KN": "KNA",
	"KP": "PRK", "KR": "KOR", "KW": "KWT", "KY": "CYM", "KZ": "KAZ", "LA": "LAO", "LB": "LBN", "LC": "LCA", "LI": "LIE", "LK": "LKA",
	"LR": "LBR", "LS": "LSO", "LT": "LTU", "LU": "LUX", "LV": "LVA", "LY": "LBY", "MA": "MAR", "MC": "MCO", "MD": "MDA", "ME": "MNE",
	"MF": "MAF", "MG": "MDG", "MH": "MHL", "MK": "MKD", "ML": "MLI", "MM": "MMR", "MN": "MNG", "MO": "MAC", "MP": "MNP", "MQ": "MTQ",
	"MR": "MRT", "MS": "MSR", "MT": "MLT", "MU": "MUS", "MV": "MDV", "MW": "MWI", "MX": "MEX", "MY": "MYS", "MZ": "MOZ", "NA": "NAM",
	"NC": "NCL", "NE": "NER", "NF": "NFK", "NG": "NGA", "NI": "NIC", "NL": "NLD", "NO": "NOR", "NP": "NPL", "NR": "NRU", "NU": "NIU",
	"NZ": "NZL", "OM": "OMN", "PA": "PAN", "PE": "PER", "PF": "PYF", "PG": "PNG", "PH": "PHL", "PK": "PAK", "PL": "POL", "PM": "SPM",
	"PN": "PCN", "PR": "PRI", "PS": "PSE", "PT": "PRT", "PW": "PLW", "PY": "PRY", "QA": "QAT", "RE": "REU", "RO": "ROU", "RS": "SRB",
	"RU": "RUS", "RW": "RWA", "SA": "SAU", "SB": "SLB", "SC": "SYC", "SD": "SDN", "SE": "SWE", "SG": "SGP", "SH": "SHN", "SI": "SVN",
	"SJ": "SJM", "SK": "SVK", "SL": "SLE", "SM": "SMR", "SN": "SEN", "SO": "SOM", "SR": "SUR", "SS": "SSD", "ST": "STP", "SV": "SLV",
	"SX": "SXM", "SY": "SYR", "SZ": "SWZ", "TC": "TCA", "TD": "TCD", "TF": "ATF", "TG": "TGO", "TH": "THA", "TJ": "TJK", "TK": "TKL",
	"TL": "TLS", "TM": "TKM", "TN": "TUN", "TO": "TON", "TR": "TUR", "TT": "TTO", "TV": "TUV", "TW": "TWN", "TZ": "TZA", "UA": "UKR",
	"UG": "UGA", "UM": "UMI", "US": "USA", "UY": "URY", "UZ": "UZB", "VA": "VAT", "VC": "VCT", "VE": "VEN", "VG": "VGB", "VI": "VIR",
	"VN": "VNM", "VU": "VUT", "WF": "WLF", "WS": "WSM", "YE": "YEM", "YT": "MYT", "ZA": "ZAF", "ZM": "ZMB", "ZW": "ZWE",
}
