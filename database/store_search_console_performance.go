package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

const SearchConsolePerformanceMaxOffset = 100000

var firstPerformanceAIDay = time.Date(2026, 5, 18, 0, 0, 0, 0, time.UTC)

type SearchConsolePerformanceParams struct {
	From, To                     time.Time
	Query, Page, Country, Device string
	Table, Sort, Direction       string
	Limit, Offset                int
}

// Only these fixed column expressions and result ordinals enter the SQL.
var performanceDimensions = map[string]string{
	"queries": "f.query", "pages": "f.page", "countries": "f.country",
	"devices": "f.device", "appearance": "f.appearance",
}

var performanceSortColumns = map[string]string{
	"value": "1", "clicks": "2", "impressions": "3", "ctr": "4", "average_position": "5",
}

func (p SearchConsolePerformanceParams) Valid(scope string) bool {
	if p.From.Year() < 1 || !validSearchConsoleV2Date(p.From) || !validSearchConsoleV2Date(p.To) ||
		p.To.Before(p.From) || p.To.After(p.From.AddDate(0, 0, 89)) {
		return false
	}
	if p.Country != "" && !validPerformanceCountry(p.Country) {
		return false
	}
	switch strings.ToUpper(p.Device) {
	case "", "DESKTOP", "MOBILE", "TABLET":
	default:
		return false
	}
	if p.Table != "" && performanceDimensions[p.Table] == "" {
		return false
	}
	if p.Table == "appearance" && p.dataset(scope, "") != "property" {
		return false
	}
	if scope == SearchConsoleScopeGenerativeAI {
		if p.Sort == "average_position" {
			return false
		}
		// Include the requested table when checking dimensions. A page
		// combined with either audience dimension would require detail.
		switch p.dataset(scope, p.Table) {
		case "property", "pages", "audience":
		default:
			return false
		}
	} else if scope != SearchConsoleScopeOverall {
		return false
	}
	if p.Table == "" {
		return p.Sort == "" && p.Direction == "" && p.Limit == 0 && p.Offset == 0
	}
	return performanceSortColumns[p.Sort] != "" && (p.Direction == "asc" || p.Direction == "desc") &&
		(p.Limit == 25 || p.Limit == 50 || p.Limit == 100) && p.Offset >= 0 && p.Offset <= SearchConsolePerformanceMaxOffset
}

func validPerformanceCountry(code string) bool {
	if len(code) != 2 && len(code) != 3 {
		return false
	}
	for _, ch := range code {
		if (ch < 'A' || ch > 'Z') && (ch < 'a' || ch > 'z') {
			return false
		}
	}
	return true
}

// Choose by required dimensions, never by which cells happen to have rows.
// The overview and table can require different datasets for the same filters.
func (p SearchConsolePerformanceParams) dataset(scope, table string) string {
	query := p.Query != "" || table == "queries"
	page := p.Page != "" || table == "pages"
	country := p.Country != "" || table == "countries"
	device := p.Device != "" || table == "devices"
	switch {
	case table == "appearance":
		return "appearance"
	case query && page, (query || page) && (country || device):
		return "detail"
	case query:
		return "queries"
	case page:
		return "pages"
	case country && device, scope == SearchConsoleScopeGenerativeAI && (country || device):
		return "audience"
	case country:
		return "countries"
	case device:
		return "devices"
	default:
		return "property"
	}
}

// GetSearchConsolePerformance reads only active final Web cells. The caller
// resolves the owning tenant and supplies the current mapping revision.
func (s *Store) GetSearchConsolePerformance(ctx context.Context, key SearchConsoleV2Key, p SearchConsolePerformanceParams) (api.SearchConsolePerformance, error) {
	if !key.valid() || !p.Valid(key.Scope) {
		return api.SearchConsolePerformance{}, errors.New("invalid Search Console performance request")
	}
	p.Country = normalizeSearchConsoleCountry(p.Country)
	p.Device = strings.ToUpper(p.Device)
	report := api.SearchConsolePerformance{
		DataSource: "google_search_console", Scope: key.Scope, MappingRevision: key.Revision,
		From: api.NewDateOnly(p.From), To: api.NewDateOnly(p.To),
	}
	days := int(p.To.Sub(p.From)/(24*time.Hour)) + 1
	previousStart := p.From.AddDate(0, 0, -days)
	err := s.Transact(ctx, func(tx *sql.Tx) error {
		// At most two 90-day periods of checkpoints. Never scan facts for
		// comparisons that cannot be made or for entirely empty panels.
		cells, err := searchConsoleV2Coverage(ctx, tx, key, previousStart, p.To, uuid.Nil)
		if err != nil {
			return err
		}
		settled, err := settledSearchConsoleDays(ctx, tx, key, previousStart, p.To, cells)
		if err != nil {
			return err
		}
		dataset := p.dataset(key.Scope, "")
		current := performancePeriod(cells, settled, key.Scope, dataset, p.From, days)
		previous := performancePeriod(cells, settled, key.Scope, dataset, previousStart, days)
		compare := !current.coverage.Partial && !previous.coverage.Partial
		start := p.From
		if compare {
			start = previousStart
		}
		if current.hasRows() || (compare && previous.hasRows()) {
			if err := p.readPerformanceSeries(ctx, tx, key, start, &current, &previous); err != nil {
				return err
			}
		}
		current.checkMatches()
		previous.checkMatches()
		report.Coverage, report.Overview, report.Series = current.coverage, current.overview, current.series
		if !current.coverage.Partial && !previous.coverage.Partial && previous.overview != nil {
			report.Previous = &api.SearchConsolePerformancePeriod{
				From: api.NewDateOnly(previousStart), To: api.NewDateOnly(p.From.AddDate(0, 0, -1)),
				Overview: *previous.overview,
			}
		}
		if p.Table == "" {
			return nil
		}
		// A table sourced from the same cells has the same unmatched
		// filter days. Copy the coverage before applying pagination limits.
		table := current
		if source := p.dataset(key.Scope, p.Table); source != dataset {
			table = performancePeriod(cells, settled, key.Scope, source, p.From, days)
		}
		report.Table = &api.SearchConsolePerformanceTable{
			Name: p.Table, Limit: p.Limit, Offset: p.Offset,
			Coverage: table.coverage, Rows: []api.SearchConsolePerformanceRow{},
		}
		if table.hasRows() {
			return p.readPerformanceRows(ctx, tx, key, report.Table)
		}
		return nil
	})
	if err != nil {
		return api.SearchConsolePerformance{}, err
	}
	return report, nil
}

type searchConsolePeriod struct {
	coverage api.SearchConsolePerformanceCoverage
	series   []api.SearchConsolePerformancePoint
	overview *api.SearchConsolePerformanceMetrics
}

func (period searchConsolePeriod) hasRows() bool {
	return period.coverage.CoveredDays > period.coverage.EmptyDays
}

// A FINAL response with no rows can also mean the date isn't ready. A
// checkpoint still counts as empty, but without evidence it has no metrics.
func performancePeriod(cells []SearchConsoleV2Coverage, settled map[time.Time]bool, scope, dataset string, start time.Time, days int) searchConsolePeriod {
	period := searchConsolePeriod{series: make([]api.SearchConsolePerformancePoint, days)}
	c := &period.coverage
	c.Dataset = dataset
	for i := range period.series {
		date := start.AddDate(0, 0, i)
		point := &period.series[i]
		point.Date, point.Status = api.NewDateOnly(date), "missing"
		if scope == SearchConsoleScopeGenerativeAI && date.Before(firstPerformanceAIDay) {
			point.Status = "unsupported"
			c.UnsupportedDays++
		}
	}
	for _, cell := range cells {
		if cell.Dataset != dataset || cell.Date.Before(start) {
			continue
		}
		i := int(cell.Date.Sub(start) / (24 * time.Hour))
		if i >= days || period.series[i].Status == "unsupported" {
			continue
		}
		c.CoveredDays++
		c.Truncated = c.Truncated || cell.Truncated
		if c.LastImportedAt == nil || cell.ImportedAt.After(*c.LastImportedAt) {
			c.LastImportedAt = new(cell.ImportedAt.UTC())
		}
		if c.LastPublishedAt == nil || cell.PublishedAt.After(*c.LastPublishedAt) {
			c.LastPublishedAt = new(cell.PublishedAt.UTC())
		}
		point := &period.series[i]
		point.Status = "no_match"
		if cell.RowCount == 0 {
			point.Status = "empty"
			c.EmptyDays++
			if settled[cell.Date.UTC()] {
				point.Metrics = &api.SearchConsolePerformanceMetrics{}
			} else {
				c.Partial = true
			}
		}
	}
	c.MissingDays = days - c.CoveredDays - c.UnsupportedDays
	if c.CoveredDays == days && !c.Partial && !period.hasRows() {
		period.overview = &api.SearchConsolePerformanceMetrics{}
	}
	c.Partial = c.Partial || c.CoveredDays != days || c.Truncated || dataset == "queries" || dataset == "detail"
	return period
}

func (period *searchConsolePeriod) checkMatches() {
	for _, point := range period.series {
		if point.Status == "no_match" {
			period.coverage.Partial = true
			return
		}
	}
}
