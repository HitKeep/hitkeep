package analyticstools

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
)

const (
	ToolSearchConsolePerformance = "hitkeep_get_search_console_performance"
	ToolSearchConsoleContext     = "hitkeep_get_search_console_context"
	ToolSearchConsoleLandings    = "hitkeep_get_search_console_landings"
)

var (
	SearchConsolePerformance = Define(ToolSearchConsolePerformance, "Search Console performance",
		"Read saved final Google Search data for up to 90 Pacific dates. Compare overall Web and generativeAi separately, never add them. Check overview and table coverage independently. Null metrics are unknown. Use mapping_revision for context or landings.",
		searchConsolePerformance)
	SearchConsoleContext = Define(ToolSearchConsoleContext, "Search Console traffic overlay",
		"Align site-wide HitKeep sessions, AI referral sessions and AI requests (tracked agent hits plus log requests) to a saved Search Console report. Reuse its Pacific dates and revision, ending at least three days ago. Native counts ignore search filters and do not show attribution. Nulls are unknown.",
		searchConsoleContext)
	SearchConsoleLandings = Define(ToolSearchConsoleLandings, "Search Console landing outcomes",
		"Read all-source HitKeep entry sessions, one-page sessions and optional goal sessions for a page from a complete overall Web report. Reuse its Pacific dates and revision. These outcomes cannot identify Google or AI conversions.",
		searchConsoleLandings)
)

type searchConsolePerformanceInput struct {
	reportDates
	Scope     string `json:"scope,omitempty" jsonschema:"overall (default) or generativeAi for Google AI Overviews and AI Mode combined. AI has no queries, appearance or position. Keep AI pages separate from country and device."`
	Query     string `json:"query,omitempty" jsonschema:"Exact overall Web search query, including spaces."`
	Page      string `json:"page,omitempty" jsonschema:"Exact saved page URL."`
	Country   string `json:"country,omitempty" jsonschema:"Two- or three-letter country code."`
	Device    string `json:"device,omitempty" jsonschema:"DESKTOP, MOBILE or TABLET."`
	Table     string `json:"table,omitempty" jsonschema:"Optional 25-row breakdown by pages, countries, devices, queries or appearance (unfiltered overall only)."`
	Sort      string `json:"sort,omitempty" jsonschema:"Table only. clicks (default), impressions, ctr, average_position or value."`
	Direction string `json:"direction,omitempty" jsonschema:"Table only. desc (default) or asc."`
	Offset    int    `json:"offset,omitempty" jsonschema:"Table only. Start at 0, advance by 25 when has_more is true. Maximum 100000."`
}

type searchConsoleContextInput struct {
	reportDates
	MappingRevision string `json:"mapping_revision" jsonschema:"Current mapping UUID returned by hitkeep_get_search_console_performance."`
}

type searchConsoleLandingsInput struct {
	searchConsoleContextInput
	Page   string `json:"page" jsonschema:"Exact overall Web page URL on this site, without query, fragment or encoded path."`
	GoalID string `json:"goal_id,omitempty" jsonschema:"Optional goal UUID for this site."`
}

func validSearchPage(page string) bool {
	if len(page) > 4096 || !utf8.ValidString(page) || strings.ContainsFunc(page, unicode.IsSpace) || strings.ContainsFunc(page, unicode.IsControl) {
		return false
	}
	u, err := url.Parse(page)
	return err == nil && u.User == nil && u.Hostname() != "" && (u.Scheme == "http" || u.Scheme == "https")
}

func (in searchConsolePerformanceInput) params(call Call) (database.SearchConsolePerformanceParams, string, error) {
	var p database.SearchConsolePerformanceParams
	from, to, err := in.dates(call)
	if err != nil {
		return p, "", err
	}
	scope := cmp.Or(in.Scope, database.SearchConsoleScopeOverall)
	p = database.SearchConsolePerformanceParams{
		From: from, To: to, Query: in.Query, Page: in.Page, Country: in.Country, Device: in.Device,
		Table: in.Table, Sort: in.Sort, Direction: in.Direction, Offset: in.Offset,
	}
	if p.Table != "" {
		p.Sort, p.Direction, p.Limit = cmp.Or(p.Sort, "clicks"), cmp.Or(p.Direction, "desc"), 25
	}
	if len(p.Query) > 2048 || !utf8.ValidString(p.Query) || strings.ContainsFunc(p.Query, unicode.IsControl) ||
		(p.Page != "" && !validSearchPage(p.Page)) || !p.Valid(scope) {
		return p, "", InvalidInput("invalid Search Console scope, filters or table options")
	}
	return p, scope, nil
}

func (in searchConsoleContextInput) params(call Call) (database.SearchConsoleContextParams, error) {
	var p database.SearchConsoleContextParams
	from, to, err := in.dates(call)
	if err != nil {
		return p, err
	}
	p.From, p.To = from, to
	p.MappingRevision, err = uuid.Parse(in.MappingRevision)
	if err != nil || len(in.MappingRevision) != 36 || !p.Valid() {
		return p, InvalidInput("use the mapping_revision from Search Console performance")
	}
	return p, nil
}

// Match the dashboard's ownership and freshness checks on both sides of
// the tenant scan. Never return driver errors containing filters or URLs.
type searchConsoleSource struct {
	mapping *database.GoogleSearchConsoleSiteMapping
	site    *api.Site
}

func resolveSearchConsole(ctx context.Context, call Call, revision uuid.UUID) (searchConsoleSource, error) {
	var source searchConsoleSource
	if call.Control == nil || call.Analytics == nil || call.TeamID == uuid.Nil || call.Recheck == nil {
		return source, errors.New("Search Console unavailable")
	}
	mapping, err := call.Control.GetGoogleSearchConsoleSiteMappingForTeam(ctx, call.ID, call.TeamID)
	if err != nil {
		return source, errors.New("Search Console mapping unavailable")
	}
	if mapping == nil || (revision != uuid.Nil && mapping.Revision != revision) {
		return source, InvalidInput("Search Console mapping missing or changed")
	}
	source.mapping = mapping
	if revision != uuid.Nil {
		site, err := call.Control.GetSiteByID(ctx, call.ID)
		if err != nil || site == nil {
			return source, errors.New("Search Console site unavailable")
		}
		source.site = site
	}
	return source, nil
}

func (source searchConsoleSource) recheck(ctx context.Context, call Call) error {
	if err := call.Recheck(ctx); err != nil {
		return InvalidInput("site access changed")
	}
	m := source.mapping
	current, err := call.Control.GetGoogleSearchConsoleSiteMappingForTeam(ctx, m.SiteID, m.TeamID)
	if err != nil || current == nil || current.Revision != m.Revision || current.PropertyURI != m.PropertyURI {
		return InvalidInput("Search Console mapping changed")
	}
	if site := source.site; site != nil {
		fresh, err := call.Control.GetSiteByID(ctx, m.SiteID)
		if err != nil || fresh == nil || fresh.ID != site.ID || fresh.Domain != site.Domain ||
			fresh.DataRetentionDays != site.DataRetentionDays || !fresh.CreatedAt.Equal(site.CreatedAt) {
			return InvalidInput("site or retention policy changed")
		}
	}
	return nil
}

// UUIDs and date labels must be strings in the MCP output schema. Reuse
// the API's nullable metric and coverage contracts unchanged.
type SearchConsolePerformanceOutput struct {
	SiteID          string                               `json:"site_id"`
	MappingRevision string                               `json:"mapping_revision"`
	DataSource      string                               `json:"data_source"`
	Scope           string                               `json:"scope"`
	From            string                               `json:"from"`
	To              string                               `json:"to"`
	Coverage        api.SearchConsolePerformanceCoverage `json:"coverage"`
	Overview        *api.SearchConsolePerformanceMetrics `json:"overview"`
	Series          []searchPerformancePoint             `json:"series"`
	Previous        *searchPerformancePeriod             `json:"previous"`
	Table           *api.SearchConsolePerformanceTable   `json:"table"`
}

type searchPerformancePoint struct {
	Date    string                               `json:"date"`
	Status  string                               `json:"status"`
	Metrics *api.SearchConsolePerformanceMetrics `json:"metrics"`
}

type searchPerformancePeriod struct {
	From     string                              `json:"from"`
	To       string                              `json:"to"`
	Overview api.SearchConsolePerformanceMetrics `json:"overview"`
}

func searchConsolePerformance(ctx context.Context, call Call, in searchConsolePerformanceInput) (SearchConsolePerformanceOutput, error) {
	var out SearchConsolePerformanceOutput
	params, scope, err := in.params(call)
	if err != nil {
		return out, err
	}
	source, err := resolveSearchConsole(ctx, call, uuid.Nil)
	if err != nil {
		return out, err
	}
	key := database.SearchConsoleV2Key{
		SiteID: call.ID, PropertyURI: source.mapping.PropertyURI, Revision: source.mapping.Revision, Scope: scope,
	}
	report, err := call.Analytics.GetSearchConsolePerformance(ctx, key, params)
	if err != nil {
		return out, errors.New("Search Console performance unavailable")
	}
	if err := source.recheck(ctx, call); err != nil {
		return out, err
	}
	out = SearchConsolePerformanceOutput{
		SiteID: call.ID.String(), MappingRevision: report.MappingRevision.String(), DataSource: report.DataSource, Scope: report.Scope,
		From: formatDate(time.Time(report.From)), To: formatDate(time.Time(report.To)),
		Coverage: report.Coverage, Overview: report.Overview, Table: report.Table,
		Series: make([]searchPerformancePoint, len(report.Series)),
	}
	for i, point := range report.Series {
		out.Series[i] = searchPerformancePoint{Date: formatDate(time.Time(point.Date)), Status: point.Status, Metrics: point.Metrics}
	}
	if prev := report.Previous; prev != nil {
		out.Previous = &searchPerformancePeriod{
			From: formatDate(time.Time(prev.From)), To: formatDate(time.Time(prev.To)), Overview: prev.Overview,
		}
	}
	return out, nil
}

type SearchConsoleContextOutput struct {
	SiteID          string               `json:"site_id"`
	MappingRevision string               `json:"mapping_revision"`
	From            string               `json:"from"`
	To              string               `json:"to"`
	Series          []searchContextPoint `json:"series"`
}

type searchContextPoint struct {
	Date        string `json:"date"`
	Sessions    *int64 `json:"sessions"`
	AIReferrals *int64 `json:"ai_referrals"`
	AIRequests  *int64 `json:"ai_requests"`
}

func searchConsoleContext(ctx context.Context, call Call, in searchConsoleContextInput) (SearchConsoleContextOutput, error) {
	var out SearchConsoleContextOutput
	params, err := in.params(call)
	if err != nil {
		return out, err
	}
	source, err := resolveSearchConsole(ctx, call, params.MappingRevision)
	if err != nil {
		return out, err
	}
	report, readErr := call.Analytics.GetSearchConsoleContext(ctx, *source.site, params, time.Now())
	if err := source.recheck(ctx, call); err != nil {
		return out, err
	}
	if errors.Is(readErr, database.ErrInvalidSearchConsoleContext) {
		return out, InvalidInput("use final Pacific dates ending at least three days ago")
	}
	if readErr != nil {
		return out, errors.New("Search Console traffic overlay unavailable")
	}
	out = SearchConsoleContextOutput{
		SiteID: call.ID.String(), MappingRevision: report.MappingRevision.String(),
		From: formatDate(time.Time(report.From)), To: formatDate(time.Time(report.To)),
		Series: make([]searchContextPoint, len(report.Series)),
	}
	for i, point := range report.Series {
		out.Series[i] = searchContextPoint{
			Date: formatDate(time.Time(point.Date)), Sessions: point.Sessions, AIReferrals: point.AIReferrals, AIRequests: point.AIRequests,
		}
	}
	return out, nil
}

type SearchConsoleLandingsOutput struct {
	SiteID          string               `json:"site_id"`
	MappingRevision string               `json:"mapping_revision"`
	DataSource      string               `json:"data_source"`
	GoalID          *string              `json:"goal_id"`
	Current         searchLandingPeriod  `json:"current"`
	Previous        *searchLandingPeriod `json:"previous"`
}

type searchLandingPeriod struct {
	From            string   `json:"from"`
	To              string   `json:"to"`
	Sessions        int64    `json:"sessions"`
	OnePageSessions int64    `json:"one_page_sessions"`
	OnePageRate     *float64 `json:"one_page_rate"`
	GoalSessions    *int64   `json:"goal_sessions"`
}

func toLandingPeriod(period api.SearchConsoleLandingPeriod) searchLandingPeriod {
	return searchLandingPeriod{
		From: formatDate(time.Time(period.From)), To: formatDate(time.Time(period.To)),
		Sessions: period.Sessions, OnePageSessions: period.OnePageSessions,
		OnePageRate: period.OnePageRate, GoalSessions: period.GoalSessions,
	}
}

func searchConsoleLandings(ctx context.Context, call Call, in searchConsoleLandingsInput) (SearchConsoleLandingsOutput, error) {
	var out SearchConsoleLandingsOutput
	native, err := in.params(call)
	if err != nil {
		return out, err
	}
	p := database.SearchConsoleLandingParams{From: native.From, To: native.To, MappingRevision: native.MappingRevision, Page: in.Page}
	if in.GoalID != "" {
		p.GoalID, err = uuid.Parse(in.GoalID)
		if err != nil || len(in.GoalID) != 36 || p.GoalID == uuid.Nil {
			return out, InvalidInput("invalid goal_id")
		}
	}
	if !p.Valid() || !validSearchPage(p.Page) {
		return out, InvalidInput("use an exact saved page URL")
	}
	source, err := resolveSearchConsole(ctx, call, p.MappingRevision)
	if err != nil {
		return out, err
	}
	report, readErr := call.Analytics.GetSearchConsoleLandings(ctx, *source.site, *source.mapping, p)
	if err := source.recheck(ctx, call); err != nil {
		return out, err
	}
	switch {
	case errors.Is(readErr, database.ErrGoalNotFound):
		return out, InvalidInput("goal unavailable")
	case errors.Is(readErr, database.ErrSearchConsoleLandingUnavailable):
		return out, InvalidInput("landing page or coverage unavailable")
	case readErr != nil:
		return out, errors.New("Search Console landing outcomes unavailable")
	}
	out = SearchConsoleLandingsOutput{
		SiteID: call.ID.String(), MappingRevision: report.MappingRevision.String(), DataSource: report.DataSource,
		Current: toLandingPeriod(report.Current),
	}
	if report.GoalID != nil {
		out.GoalID = new(report.GoalID.String())
	}
	if report.Previous != nil {
		out.Previous = new(toLandingPeriod(*report.Previous))
	}
	return out, nil
}
