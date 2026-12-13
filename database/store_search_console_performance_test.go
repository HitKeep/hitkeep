package database

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

type performanceDay map[string][]SearchConsoleV2Fact

func publishPerformance(t *testing.T, store *Store, key SearchConsoleV2Key, start time.Time, days ...performanceDay) {
	t.Helper()
	run := beginSearchConsoleV2(t, store, key, start, start.AddDate(0, 0, len(days)-1))
	for i, day := range days {
		for _, dataset := range SearchConsoleV2Datasets(key.Scope) {
			stageSearchConsoleV2(t, store, run, start.AddDate(0, 0, i), dataset, day[dataset]...)
		}
	}
	requireNoDatabaseGoogleSearchConsoleError(t, store.PublishSearchConsoleV2Import(t.Context(), run))
}

func readPerformance(t *testing.T, store *Store, key SearchConsoleV2Key, p SearchConsolePerformanceParams) api.SearchConsolePerformance {
	t.Helper()
	report, err := store.GetSearchConsolePerformance(t.Context(), key, p)
	requireNoDatabaseGoogleSearchConsoleError(t, err)
	return report
}

func TestSearchConsolePerformancePropertyAndComparison(t *testing.T) {
	t.Parallel()
	store := newSearchConsoleTenantTestStore(t)
	day := searchConsoleV2TestDay
	key := searchConsoleV2TestKey(uuid.New())
	key.Scope = SearchConsoleScopeOverall
	publishPerformance(t, store, key, day.AddDate(0, 0, -3),
		performanceDay{"property": {{Clicks: 2, Impressions: 20}}}, nil, nil,
		performanceDay{"property": {{Clicks: 1, Impressions: 10, Position: new(2.0)}}},
		performanceDay{"property": {{Clicks: 6, Impressions: 30, Position: new(4.0)}}},
		performanceDay{
			"property": {{Clicks: 3, Impressions: 60}},
			"pages":    {{Page: "https://example.test/", Clicks: 99, Impressions: 110}},
		},
	)
	p := SearchConsolePerformanceParams{From: day, To: day.AddDate(0, 0, 2)}
	report := readPerformance(t, store, key, p)
	m := report.Overview
	if m == nil || m.Clicks != 10 || m.Impressions != 100 || m.CTR == nil || *m.CTR != 0.1 ||
		m.AveragePosition == nil || *m.AveragePosition != 3.5 {
		t.Fatalf("expected dedicated property counts and weighted known positions, got %+v", m)
	}
	if c := report.Coverage; c.Partial || c.CoveredDays != 3 || c.Dataset != "property" || c.LastImportedAt == nil || c.LastPublishedAt == nil {
		t.Fatalf("unexpected coverage %+v", c)
	}
	if len(report.Series) != 3 || report.Series[2].Metrics.AveragePosition != nil ||
		report.Series[1].Metrics.Clicks != 6 || report.Table != nil {
		t.Fatalf("unexpected series or table %+v", report)
	}
	if prev := report.Previous; prev == nil || prev.Overview.Clicks != 2 || prev.From != api.NewDateOnly(day.AddDate(0, 0, -3)) ||
		prev.To != api.NewDateOnly(day.AddDate(0, 0, -1)) {
		t.Fatalf("expected preceding three civil dates, got %+v", prev)
	}
	earlier := SearchConsolePerformanceParams{From: day.AddDate(0, 0, -1), To: day.AddDate(0, 0, 1)}
	if got := readPerformance(t, store, key, earlier); got.Coverage.Partial || got.Overview.Clicks != 7 || got.Previous != nil {
		t.Fatalf("full current period incorrectly compared with sparse history %+v", got)
	}

	// A staged empty day cannot erase active data. After publication the
	// retired facts must disappear, even before the next staging cleanup.
	refresh := beginSearchConsoleV2(t, store, key, day, day)
	for _, dataset := range SearchConsoleV2Datasets(key.Scope) {
		stageSearchConsoleV2(t, store, refresh, day, dataset)
	}
	if got := readPerformance(t, store, key, p); got.Overview.Clicks != 10 || got.Coverage.EmptyDays != 0 {
		t.Fatalf("staged data leaked %+v", got)
	}
	requireNoDatabaseGoogleSearchConsoleError(t, store.PublishSearchConsoleV2Import(t.Context(), refresh))
	report = readPerformance(t, store, key, p)
	if report.Overview.Clicks != 9 || report.Coverage.EmptyDays != 1 || report.Series[0].Status != "empty" || report.Series[0].Metrics.CTR != nil {
		t.Fatalf("refresh retained stale data %+v", report)
	}

	p.To = p.To.AddDate(0, 0, 1)
	requireNoDatabaseGoogleSearchConsoleError(t, store.ReplaceSearchConsoleFacts(t.Context(), SearchConsoleFactScope{
		SiteID: key.SiteID, PropertyURI: key.PropertyURI, StartDate: p.To, EndDate: p.To, TotalsComplete: true,
	}, []SearchConsoleFactInput{{Date: p.To, Clicks: 50, Impressions: 60}}))
	report = readPerformance(t, store, key, p)
	if report.Previous != nil || !report.Coverage.Partial || report.Coverage.MissingDays != 1 ||
		report.Series[3].Status != "missing" || report.Series[3].Metrics != nil || report.Overview.Clicks != 9 {
		t.Fatalf("missing day was compared or filled %+v", report)
	}
}

func TestSearchConsolePerformanceNarrowestDataset(t *testing.T) {
	t.Parallel()
	store := newSearchConsoleTenantTestStore(t)
	day := searchConsoleV2TestDay
	key := searchConsoleV2TestKey(uuid.New())
	key.Scope = SearchConsoleScopeOverall
	const page = "https://example.test/docs"
	const query = "exact ' π"
	publishPerformance(t, store, key, day, performanceDay{
		"property":  {{Clicks: 20, Impressions: 100}},
		"pages":     {{Page: page, Clicks: 12, Impressions: 60}},
		"queries":   {{Query: query, Clicks: 8, Impressions: 40}, {Query: "other", Clicks: 1, Impressions: 4}},
		"countries": {{Country: "usa", Clicks: 15, Impressions: 70}},
		"devices":   {{Device: "mobile", Clicks: 10, Impressions: 35}},
		"audience":  {{Country: "us", Device: "mobile", Clicks: 7, Impressions: 30}},
		"appearance": {
			{Appearance: "VIDEO", Clicks: 19, Impressions: 100},
			{Appearance: "OTHER", Clicks: 17, Impressions: 90},
		},
		"detail": {
			{Query: query, Country: "us", Device: "mobile", Page: page, Clicks: 2, Impressions: 10},
			{Query: "other", Country: "us", Device: "mobile", Page: page, Clicks: 1, Impressions: 4},
		},
	})
	for _, tc := range []struct {
		table, query, page, country, device string
		overview, rows                      string
		clicks, first                       int64
	}{
		{"pages", "", "", "", "", "property", "pages", 20, 12},
		{"appearance", "", "", "", "", "property", "appearance", 20, 19},
		{"queries", "", "", "", "", "property", "queries", 20, 8},
		{"countries", "", "", "", "", "property", "countries", 20, 15},
		{"devices", "", "", "", "", "property", "devices", 20, 10},
		{"devices", "", "", "US", "", "countries", "audience", 15, 7},
		{"countries", "", "", "", "mobile", "devices", "audience", 10, 7},
		{"pages", "", "", "usa", "MOBILE", "audience", "detail", 7, 3},
		{"countries", "", page, "", "", "pages", "detail", 12, 3},
		{"queries", "", page, "us", "", "detail", "detail", 3, 2},
		{"pages", query, "", "", "", "queries", "detail", 8, 2},
		{"queries", query, page, "us", "mobile", "detail", "detail", 2, 2},
	} {
		p := SearchConsolePerformanceParams{
			From: day, To: day, Table: tc.table, Query: tc.query, Page: tc.page, Country: tc.country, Device: tc.device,
			Sort: "clicks", Direction: "desc", Limit: 25,
		}
		r := readPerformance(t, store, key, p)
		if r.Coverage.Dataset != tc.overview || r.Overview == nil || r.Overview.Clicks != tc.clicks ||
			r.Table.Coverage.Dataset != tc.rows || len(r.Table.Rows) == 0 || r.Table.Rows[0].Clicks != tc.first ||
			r.Coverage.Partial != (tc.overview == "queries" || tc.overview == "detail") ||
			r.Table.Coverage.Partial != (tc.rows == "queries" || tc.rows == "detail") {
			t.Fatalf("wrong projection for %+v: %+v, %+v", tc, r.Overview, r.Table)
		}
	}
}

func TestSearchConsolePerformanceStableTable(t *testing.T) {
	t.Parallel()
	store := newSearchConsoleTenantTestStore(t)
	day := searchConsoleV2TestDay
	key := searchConsoleV2TestKey(uuid.New())
	key.Scope = SearchConsoleScopeOverall
	facts := make([]SearchConsoleV2Fact, 26)
	for i := range facts {
		facts[i] = SearchConsoleV2Fact{Query: fmt.Sprintf("q%02d", 25-i), Clicks: 1, Impressions: 5}
	}
	facts[0].Position = new(8.0)
	publishPerformance(t, store, key, day, performanceDay{"queries": facts})
	p := SearchConsolePerformanceParams{From: day, To: day, Table: "queries", Sort: "clicks", Direction: "desc", Limit: 25}
	first := readPerformance(t, store, key, p).Table
	if !first.HasMore || len(first.Rows) != 25 || first.Rows[0].Value != "q00" || first.Rows[24].Value != "q24" {
		t.Fatalf("unstable first page %+v", first)
	}
	p.Offset = 25
	last := readPerformance(t, store, key, p).Table
	if last.HasMore || len(last.Rows) != 1 || last.Rows[0].Value != "q25" {
		t.Fatalf("unexpected next page %+v", last)
	}
	p.Offset, p.Sort, p.Direction = 0, "average_position", "asc"
	rows := readPerformance(t, store, key, p).Table.Rows
	if rows[0].Value != "q25" || rows[1].Value != "q00" || rows[1].AveragePosition != nil {
		t.Fatalf("positions must sort nulls last %+v", rows)
	}
}

func TestSearchConsolePerformanceAIAndGaps(t *testing.T) {
	t.Parallel()
	store := newSearchConsoleTenantTestStore(t)
	day := time.Date(2026, 5, 18, 0, 0, 0, 0, time.UTC)
	key := searchConsoleV2TestKey(uuid.New())
	overall := key
	overall.Scope = SearchConsoleScopeOverall
	publishPerformance(t, store, overall, day, performanceDay{"property": {{Clicks: 40, Impressions: 100}}})
	const page = "https://example.test/"
	publishPerformance(t, store, key, day, nil, performanceDay{
		"property": {{Clicks: 2, Impressions: 5}},
		"pages":    {{Page: page, Clicks: 1, Impressions: 4}},
	})
	p := SearchConsolePerformanceParams{
		From: day.AddDate(0, 0, -1), To: day.AddDate(0, 0, 2),
		Table: "pages", Sort: "ctr", Direction: "desc", Limit: 50,
	}
	report := readPerformance(t, store, key, p)
	if c := report.Coverage; c.UnsupportedDays != 1 || c.EmptyDays != 1 || c.MissingDays != 1 || c.CoveredDays != 2 || !c.Partial {
		t.Fatalf("wrong AI coverage %+v", c)
	}
	for i, status := range []string{"unsupported", "empty", "available", "missing"} {
		point := report.Series[i]
		if point.Status != status || (point.Metrics == nil) != (status == "unsupported" || status == "missing") {
			t.Fatalf("unexpected day %+v", point)
		}
	}
	if report.Previous != nil || report.Overview.Clicks != 2 || report.Overview.AveragePosition != nil ||
		len(report.Table.Rows) != 1 || report.Table.Rows[0].AveragePosition != nil || report.Table.Rows[0].Clicks != 1 {
		t.Fatalf("scope leaked %+v", report)
	}
	p.From, p.To, p.Page = day.AddDate(0, 0, 1), day.AddDate(0, 0, 1), page
	report = readPerformance(t, store, key, p)
	if report.Overview.Clicks != 1 || report.Previous == nil || report.Previous.Overview.Clicks != 0 {
		t.Fatalf("expected a covered empty preceding day %+v", report)
	}
	_, err := store.DB().ExecContext(t.Context(), "UPDATE search_console_v2_cells SET truncated = true WHERE scope = ? AND dataset = 'pages' AND date = ?", key.Scope, p.From)
	requireNoDatabaseGoogleSearchConsoleError(t, err)
	report = readPerformance(t, store, key, p)
	if !report.Coverage.Truncated || !report.Coverage.Partial || report.Previous != nil || !report.Table.Coverage.Truncated {
		t.Fatalf("truncation was hidden %+v", report)
	}
	p.Page = "https://example.test/absent"
	report = readPerformance(t, store, key, p)
	if report.Overview != nil || report.Series[0].Status != "no_match" || report.Series[0].Metrics != nil || report.Table.Rows == nil || len(report.Table.Rows) != 0 {
		t.Fatalf("unreported page became a zero %+v", report)
	}
	for _, wrong := range []SearchConsoleV2Key{
		{SiteID: key.SiteID, PropertyURI: key.PropertyURI, Scope: key.Scope, Revision: uuid.New()},
		{SiteID: key.SiteID, PropertyURI: "sc-domain:elsewhere.test", Scope: key.Scope, Revision: key.Revision},
		{SiteID: uuid.New(), PropertyURI: key.PropertyURI, Scope: key.Scope, Revision: key.Revision},
	} {
		p.Page = ""
		r := readPerformance(t, store, wrong, p)
		if r.Overview != nil || r.Coverage.CoveredDays != 0 || r.Coverage.LastPublishedAt != nil || len(r.Table.Rows) != 0 {
			t.Fatalf("wrong key exposed history %+v", r)
		}
	}
}
