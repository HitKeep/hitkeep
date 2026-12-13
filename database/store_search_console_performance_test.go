package database

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

type performanceDay map[string][]SearchConsoleV2Fact

func publishPerformance(t *testing.T, store *Store, key SearchConsoleV2Key, start time.Time, days ...performanceDay) {
	t.Helper()
	run := beginSearchConsoleV2(t, store, key, start, start.AddDate(0, 0, len(days)-1))
	// Match the worker's fetch order, including the availability evidence
	// a later final day supplies for a sparse earlier day.
	for i, day := range slices.Backward(days) {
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

	// An empty response cannot erase active data. An explicit measured
	// zero can replace it after the invalidated cells are fetched again.
	refresh := beginSearchConsoleV2(t, store, key, day, day)
	for _, dataset := range SearchConsoleV2Datasets(key.Scope) {
		stageSearchConsoleV2(t, store, refresh, day, dataset)
	}
	if got := readPerformance(t, store, key, p); got.Overview.Clicks != 10 || got.Coverage.EmptyDays != 0 {
		t.Fatalf("staged data leaked %+v", got)
	}
	if err := store.PublishSearchConsoleV2Import(t.Context(), refresh); !errors.Is(err, ErrSearchConsoleV2Inconsistent) {
		t.Fatalf("accepted an empty replacement: %v", err)
	}
	if got := readPerformance(t, store, key, p); got.Overview.Clicks != 10 || got.Coverage.EmptyDays != 0 {
		t.Fatalf("empty response retired active data %+v", got)
	}
	for _, dataset := range SearchConsoleV2Datasets(key.Scope) {
		if dataset == "property" {
			stageSearchConsoleV2(t, store, refresh, day, dataset, SearchConsoleV2Fact{})
		} else {
			stageSearchConsoleV2(t, store, refresh, day, dataset)
		}
	}
	requireNoDatabaseGoogleSearchConsoleError(t, store.PublishSearchConsoleV2Import(t.Context(), refresh))
	report = readPerformance(t, store, key, p)
	if report.Overview.Clicks != 9 || report.Coverage.EmptyDays != 0 || report.Series[0].Status != "available" || report.Series[0].Metrics.CTR != nil {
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
	publishPerformance(t, store, key, day, performanceDay{"property": {{Clicks: 26, Impressions: 130}}, "queries": facts})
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

func TestSearchConsolePerformanceFilteredTableSharesUnmatchedDays(t *testing.T) {
	t.Parallel()
	store := newSearchConsoleTenantTestStore(t)
	day := searchConsoleV2TestDay
	for _, scope := range []string{SearchConsoleScopeOverall, SearchConsoleScopeGenerativeAI} {
		key := searchConsoleV2TestKey(uuid.New())
		key.Scope = scope
		const page = "https://example.test/a"
		publishPerformance(t, store, key, day, performanceDay{
			"property": {{Clicks: 1, Impressions: 5}},
			"pages":    {{Page: page, Clicks: 1, Impressions: 5}},
		}, performanceDay{
			"property": {{Clicks: 2, Impressions: 5}},
			"pages":    {{Page: "https://example.test/b", Clicks: 2, Impressions: 5}},
		})
		report := readPerformance(t, store, key, SearchConsolePerformanceParams{
			From: day, To: day.AddDate(0, 0, 1), Page: page, Table: "pages", Sort: "clicks", Direction: "desc", Limit: 25,
		})
		if report.Series[1].Status != "no_match" || !report.Coverage.Partial || !report.Table.Coverage.Partial ||
			report.Table.Coverage.CoveredDays != 2 || report.Table.Coverage.Truncated || len(report.Table.Rows) != 1 ||
			report.Table.Rows[0].Clicks != 1 || report.Previous != nil {
			t.Fatalf("%s lost the unmatched day: %+v, %+v", scope, report, report.Table)
		}
	}
}

func TestSearchConsolePerformanceUnconfirmedEmptyIsNotAZero(t *testing.T) {
	t.Parallel()
	store := newSearchConsoleTenantTestStore(t)
	key := searchConsoleV2TestKey(uuid.New())
	day := searchConsoleV2TestDay
	tomorrow := day.AddDate(0, 0, 1)
	const page = "https://example.test/a"
	measured := performanceDay{
		"property": {{Clicks: 4, Impressions: 8}},
		"pages":    {{Page: page, Clicks: 4, Impressions: 8}},
	}
	publishPerformance(t, store, key, day.AddDate(0, 0, -1), measured, nil)
	// Neither a later day in another scope nor a later refresh can prove
	// availability at the time of the empty reply.
	overall := key
	overall.Scope = SearchConsoleScopeOverall
	publishPerformance(t, store, overall, day, nil, measured)
	publishPerformance(t, store, key, tomorrow, measured)
	p := SearchConsolePerformanceParams{From: day, To: day, Table: "pages", Sort: "clicks", Direction: "desc", Limit: 25}
	for _, filter := range []string{"", page} {
		p.Page = filter
		got := readPerformance(t, store, key, p)
		if got.Overview != nil || got.Previous != nil || got.Series[0].Status != "empty" || got.Series[0].Metrics != nil ||
			!got.Coverage.Partial || got.Coverage.EmptyDays != 1 || got.Coverage.MissingDays != 0 || !got.Table.Coverage.Partial {
			t.Fatalf("unconfirmed response became a decline: %+v", got)
		}
	}
	p.From, p.To = tomorrow, tomorrow
	if got := readPerformance(t, store, key, p); got.Overview.Clicks != 4 || got.Previous != nil {
		t.Fatalf("compared against an unconfirmed empty day: %+v", got)
	}
	p.From = day
	if got := readPerformance(t, store, key, p); got.Overview.Clicks != 4 || !got.Coverage.Partial || got.Series[0].Metrics != nil {
		t.Fatalf("mixed range lost the gap or the measured rows: %+v", got)
	}

	// Refresh both days newest first. The earlier empty now has evidence,
	// including when the later day falls outside the report selection.
	publishPerformance(t, store, key, day, nil, measured)
	p.To = day
	got := readPerformance(t, store, key, p)
	if got.Overview == nil || got.Overview.Clicks != 0 || got.Series[0].Status != "empty" ||
		got.Series[0].Metrics == nil || got.Series[0].Metrics.CTR != nil || got.Coverage.Partial || got.Table.Coverage.Partial {
		t.Fatalf("lost settled empty AI day: %+v", got)
	}

	// A dated row observed only after the empty reply cannot retroactively
	// prove availability. Use deterministic timestamps for the pause.
	requireNoDatabaseGoogleSearchConsoleError(t, store.Exec(t.Context(), `
		UPDATE search_console_v2_cells SET imported_at = TIMESTAMPTZ '2026-11-05 10:00:00+00'
			+ CASE WHEN date = ?::DATE THEN INTERVAL '1 day' ELSE INTERVAL '0 days' END
		WHERE scope = ? AND retired_at IS NULL`, tomorrow, key.Scope))
	p.Page = ""
	if got := readPerformance(t, store, key, p); got.Overview != nil || !got.Coverage.Partial || got.Previous != nil {
		t.Fatalf("backdated availability after a pause: %+v", got)
	}
}

func TestSearchConsolePerformanceRetainedHistory(t *testing.T) {
	t.Parallel()
	store := newSearchConsoleTenantTestStore(t)
	key := searchConsoleV2TestKey(uuid.New())
	key.Scope = SearchConsoleScopeOverall
	day := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	publishPerformance(t, store, key, day, performanceDay{"property": {{Clicks: 7, Impressions: 14}}})
	report := readPerformance(t, store, key, SearchConsolePerformanceParams{From: day, To: day})
	if report.Overview == nil || report.Overview.Clicks != 7 || report.Coverage.Partial {
		t.Fatalf("refresh cutoff hid retained history: %+v", report)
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

func TestSearchConsolePerformanceAIAudience(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := newSearchConsoleTenantTestStore(t)
	key := searchConsoleV2TestKey(uuid.New())
	day := searchConsoleV2TestDay
	publishPerformance(t, store, key, day.AddDate(0, 0, -1),
		performanceDay{
			"property": {{Clicks: 2, Impressions: 10}},
			"audience": {{Country: "USA", Device: "MOBILE", Clicks: 2, Impressions: 10}},
		},
		performanceDay{
			"property": {{Clicks: 17, Impressions: 90}},
			"pages":    {{Page: "https://example.test/", Clicks: 12, Impressions: 70}},
			"audience": {
				{Country: "USA", Device: "MOBILE", Clicks: 3, Impressions: 5},
				{Country: "USA", Device: "DESKTOP", Clicks: 1, Impressions: 15},
				{Country: "DEU", Device: "MOBILE", Clicks: 2, Impressions: 20},
			},
		})
	// Even unexpected position data must stay out of all AI projections.
	requireNoDatabaseGoogleSearchConsoleError(t, store.Exec(ctx, "UPDATE search_console_v2_facts SET position = 9 WHERE scope = ?", key.Scope))
	for _, tc := range []struct {
		table, country, device, overview, value string
		clicks, first                           int64
		ctr                                     float64
	}{
		{"countries", "", "", "property", "USA", 17, 4, 0.2},
		{"devices", "", "", "property", "MOBILE", 17, 5, 0.2},
		{"countries", "", "mobile", "audience", "USA", 5, 3, 0.6},
		{"devices", "us", "", "audience", "MOBILE", 4, 3, 0.6},
		{"devices", "USA", "mobile", "audience", "MOBILE", 3, 3, 0.6},
	} {
		p := SearchConsolePerformanceParams{
			From: day, To: day, Country: tc.country, Device: tc.device,
			Table: tc.table, Sort: "clicks", Direction: "desc", Limit: 25,
		}
		r := readPerformance(t, store, key, p)
		if r.Coverage.Dataset != tc.overview || r.Coverage.Partial || r.Overview == nil || r.Overview.Clicks != tc.clicks ||
			r.Series[0].Metrics.Clicks != tc.clicks || r.Table.Coverage.Dataset != "audience" || r.Table.Coverage.Partial || len(r.Table.Rows) == 0 {
			t.Fatalf("wrong AI projection for %+v: %+v", tc, r)
		}
		first := r.Table.Rows[0]
		if first.Value != tc.value || first.Clicks != tc.first || first.CTR == nil || *first.CTR != tc.ctr ||
			first.AveragePosition != nil || r.Overview.AveragePosition != nil || r.Series[0].Metrics.AveragePosition != nil {
			t.Fatalf("wrong AI metrics for %+v: %+v", tc, r)
		}
		if tc.overview == "audience" && (r.Previous == nil || r.Previous.Overview.Clicks != 2 || r.Previous.Overview.AveragePosition != nil) {
			t.Fatalf("lost comparable audience period: %+v", r.Previous)
		}
	}
	p := SearchConsolePerformanceParams{From: day, To: day, Country: "FR"}
	if r := readPerformance(t, store, key, p); r.Overview != nil || !r.Coverage.Partial || r.Series[0].Status != "no_match" || r.Previous != nil {
		t.Fatalf("unreported country became a zero: %+v", r)
	}
	requireNoDatabaseGoogleSearchConsoleError(t, store.Exec(ctx, `
		UPDATE search_console_v2_facts SET country = 'untrusted' WHERE scope = ? AND date = ? AND dataset = 'audience'`, key.Scope, day))
	p = SearchConsolePerformanceParams{From: day, To: day, Table: "countries", Sort: "ctr", Direction: "desc", Limit: 25, Device: "mobile"}
	if r := readPerformance(t, store, key, p); r.Overview != nil || !r.Coverage.Partial || len(r.Table.Rows) != 0 || r.Previous != nil {
		t.Fatalf("malformed AI dimensions escaped into a report: %+v", r)
	}

	// Simulate a pre-extension publication. No other dataset fills an
	// audience gap, and property totals remain independent of table coverage.
	requireNoDatabaseGoogleSearchConsoleError(t, store.Exec(ctx, "DELETE FROM search_console_v2_cells WHERE scope = ? AND dataset = 'audience' AND date = ?", key.Scope, day))
	p.Device = ""
	r := readPerformance(t, store, key, p)
	if r.Overview.Clicks != 17 || r.Coverage.Partial || r.Table.Coverage.MissingDays != 1 || !r.Table.Coverage.Partial || len(r.Table.Rows) != 0 {
		t.Fatalf("AI table inherited unrelated coverage: %+v", r)
	}
	p.Device = "mobile"
	if r := readPerformance(t, store, key, p); r.Overview != nil || r.Series[0].Status != "missing" || r.Previous != nil {
		t.Fatalf("missing AI audience was compared or filled: %+v", r)
	}
}
