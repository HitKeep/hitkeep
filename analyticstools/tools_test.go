package analyticstools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	goaisdk "github.com/zendev-sh/goai"

	"hitkeep/api"
	"hitkeep/database"
	json "hitkeep/jsonapi"
	"hitkeep/testutil/testdb"
)

func TestOverviewKPISelector(t *testing.T) {
	sections, err := parseOverviewSections([]string{"kpis"})
	if err != nil || len(sections) != 0 {
		t.Fatalf("KPI selection = %v, %v", sections, err)
	}
	for _, input := range [][]string{nil, {}} {
		sections, err := parseOverviewSections(input)
		if err != nil || len(sections) != len(overviewSections) {
			t.Fatalf("default selection = %v, %v", sections, err)
		}
	}
	for _, input := range [][]string{{"kpis", "chart"}, {"kpis", "kpis"}, {"invalid"}} {
		if _, err := parseOverviewSections(input); err == nil {
			t.Fatalf("invalid selection accepted: %v", input)
		}
	}
	if _, err := parseSections([]string{"kpis"}, searchConsoleSections, nil); err == nil {
		t.Fatal("overview-only selector accepted by Search Console")
	}
}

func TestEvidenceToolsNeverIncludeAnnotations(t *testing.T) {
	// Opportunities cites evidence tools: notes explain data but must never become evidence.
	for _, tool := range Evidence() {
		if tool.Name == ToolAnnotations || tool.Name == ToolSavedSegments {
			t.Fatal("annotations offered as evidence")
		}
	}
}

func TestBoundScopeReadsOnlyItsSite(t *testing.T) {
	store, siteID, authorID := setupAnnotationsStore(t)
	from := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC)
	for _, input := range []api.AnnotationInput{
		{StartsAt: time.Date(2026, 9, 10, 0, 0, 0, 0, time.UTC), Body: "Pricing launch"},
		{StartsAt: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC), Body: "Outside the window"},
	} {
		if _, err := store.CreateAnnotation(t.Context(), siteID, input, authorID); err != nil {
			t.Fatalf("create annotation: %v", err)
		}
	}
	var resolved []uuid.UUID
	scope := Scope{
		SiteID: siteID,
		Resolve: func(_ context.Context, id uuid.UUID) (Site, error) {
			resolved = append(resolved, id)
			return Site{ID: id, Control: store, Analytics: store}, nil
		},
		From: from, To: to,
	}
	tool := goaiTool(t, scope, Annotations)
	if strings.Contains(string(tool.InputSchema), "site_id") {
		t.Fatalf("bound scope exposes site_id: %s", tool.InputSchema)
	}

	// A model that names another site anyway still reads the bound one.
	raw, err := tool.Execute(t.Context(), []byte(`{"site_id":"`+uuid.NewString()+`"}`))
	if err != nil {
		t.Fatalf("execute annotations tool: %v", err)
	}
	if !slices.Equal(resolved, []uuid.UUID{siteID}) {
		t.Fatalf("resolved sites = %v, want only %s", resolved, siteID)
	}
	var body struct {
		EvidenceID string `json:"evidence_id"`
		Data       struct {
			SiteID      string `json:"site_id"`
			Annotations []struct {
				Body string `json:"body"`
			} `json:"annotations"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatalf("decode tool output: %v", err)
	}
	if body.EvidenceID != ToolAnnotations || body.Data.SiteID != siteID.String() {
		t.Fatalf("envelope = %+v", body)
	}
	if len(body.Data.Annotations) != 1 || body.Data.Annotations[0].Body != "Pricing launch" {
		t.Fatalf("notes = %+v, want only the in-range note", body.Data.Annotations)
	}
	if strings.Contains(raw, "created_by") || strings.Contains(raw, authorID.String()) {
		t.Fatalf("tool output exposes the author: %s", raw)
	}
}

func TestScopedToolOperatorConstraints(t *testing.T) {
	pinned := api.Filter{Type: "qr_code_id", Value: uuid.NewString()}
	scope := Scope{SiteID: uuid.New(), Filters: []api.Filter{pinned}, Resolve: func(context.Context, uuid.UUID) (Site, error) { return Site{}, nil }}
	input := siteOverviewInput{Filters: []FilterInput{{Type: "path", Operator: api.FilterContains, Value: "/city/"}}}
	call, err := scope.call(t.Context(), input)
	if err != nil || !slices.Equal(call.Filters, []api.Filter{pinned, {Type: "path", Operator: api.FilterContains, Value: "/city/"}}) {
		t.Fatalf("scoped call = %+v, %v", call.Filters, err)
	}
	if _, err := scope.call(t.Context(), Target{}); err == nil {
		t.Fatal("unfilterable tool accepted a pinned scope")
	}
	scope.Filters = slices.Repeat(scope.Filters, 13)
	if _, err := scope.call(t.Context(), input); err == nil {
		t.Fatal("extra tool rules exceeded the combined budget")
	}
	call, err = scope.call(t.Context(), siteOverviewInput{})
	if err != nil || len(call.Filters) != 13 {
		t.Fatalf("existing dashboard scope lost: %d, %v", len(call.Filters), err)
	}
}

func TestScopeRanges(t *testing.T) {
	from := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC)
	scope := Scope{From: from, To: to, MaxRangeDays: 90}

	start, end, err := scope.window(Target{})
	if err != nil || !start.Equal(from) || !end.Equal(to) {
		t.Fatalf("default window = %v..%v (%v), want the scope range", start, end, err)
	}
	start, end, err = scope.window(Target{From: "2026-08-01T00:00:00Z", To: "2026-09-01T00:00:00Z"})
	if err != nil || start.Month() != time.August || end.Month() != time.September {
		t.Fatalf("named window = %v..%v (%v), want the previous period", start, end, err)
	}
	if _, _, err := scope.window(Target{From: "2025-01-01T00:00:00Z", To: "2026-01-01T00:00:00Z"}); err == nil {
		t.Fatal("window beyond MaxRangeDays accepted")
	}

	scope.LockRange = true
	start, end, err = scope.window(Target{From: "2026-08-01T00:00:00Z", To: "2026-09-01T00:00:00Z"})
	if err != nil || !start.Equal(from) || !end.Equal(to) {
		t.Fatalf("locked window = %v..%v (%v), want the scope range", start, end, err)
	}
	schema := string(goaiTool(t, scope, SiteOverview).InputSchema)
	for _, input := range rangeInputs {
		if strings.Contains(schema, `"`+input+`"`) {
			t.Fatalf("locked scope exposes %s: %s", input, schema)
		}
	}
}

func TestGoAIKeepsInternalErrorsFromTheModel(t *testing.T) {
	scope := Scope{SiteID: uuid.New(), Resolve: func(_ context.Context, id uuid.UUID) (Site, error) { return Site{ID: id}, nil }}
	for _, tc := range []struct {
		err       error
		wantShown bool
	}{
		{InvalidInput("event_name is required"), true},
		{fmt.Errorf("query events: %w", errors.New(`duckdb: table "hits" is locked`)), false},
	} {
		tool := Define("probe", "Probe", "Probe.", func(context.Context, Call, Target) (struct{}, error) { return struct{}{}, tc.err })
		_, err := goaiTool(t, scope, tool).Execute(t.Context(), []byte(`{}`))
		if shown := err != nil && err.Error() == tc.err.Error(); shown != tc.wantShown {
			t.Errorf("%v reached the model as %v", tc.err, err)
		}
		if err == nil || strings.Contains(err.Error(), "duckdb") {
			t.Errorf("tool error = %v", err)
		}
	}
}

func TestGoAISchemasAvoidTypeUnions(t *testing.T) {
	for _, tool := range GoAI(Scope{SiteID: uuid.New()}, Analytics()...) {
		if schema := string(tool.InputSchema); strings.Contains(schema, `"type":[`) {
			t.Fatalf("%s schema has a type union some providers reject: %s", tool.Name, schema)
		}
	}
}

func TestGoAISchemasRemainScoped(t *testing.T) {
	scope := Scope{SiteID: uuid.New()}
	first := goaiTool(t, scope, SiteOverview)
	want := string(first.InputSchema)
	first.InputSchema[0] = '!'
	scope.SiteID = uuid.New()
	if got := string(goaiTool(t, scope, SiteOverview).InputSchema); got != want || strings.Contains(got, "site_id") || !strings.Contains(got, `"from"`) {
		t.Fatal("bound tools must have independent schemas without a site selector")
	}
	scope.LockRange = true
	if got := string(goaiTool(t, scope, SiteOverview).InputSchema); strings.Contains(got, `"from"`) || strings.Contains(got, "site_id") {
		t.Fatal("locked tool reused an editable schema")
	}
	if got := string(goaiTool(t, Scope{}, SiteOverview).InputSchema); !strings.Contains(got, "site_id") {
		t.Fatal("unbound tool reused a site-bound schema")
	}
}

func TestSiteStatsKeepsRequestedSections(t *testing.T) {
	stats := &siteStats{
		TopPages:     make([]api.MetricStat, 10),
		TopCountries: make([]api.MetricStat, 10),
		ChartData:    make([]chartDataPoint, 3),
		Goals:        make([]goalStats, 1),
		Comparison:   &comparisonStats{ChartData: make([]chartDataPoint, 3)},
	}
	sections, err := parseSections([]string{"pages"}, overviewSections, overviewSections)
	if err != nil {
		t.Fatal(err)
	}
	stats.keep(sections, 3)
	if len(stats.TopPages) != 3 {
		t.Fatalf("top pages = %d, want capped at 3", len(stats.TopPages))
	}
	if stats.TopCountries != nil || stats.ChartData != nil || stats.Goals != nil || stats.Comparison.ChartData != nil {
		t.Fatalf("unrequested sections kept: %+v", stats)
	}
	if _, err := parseSections([]string{"raw_hits"}, overviewSections, overviewSections); err == nil {
		t.Fatal("unknown section accepted")
	}
}

func TestMoversRankChangesWithShares(t *testing.T) {
	rows, total, unknown := movers(
		api.DimensionBreakdownPage{Total: 3, Items: []api.DimensionStat{{Name: "/blog", Pageviews: 20}, {Name: "/pricing", Pageviews: 30}, {Name: "/docs", Pageviews: 8}}},
		api.DimensionBreakdownPage{Total: 3, Items: []api.DimensionStat{{Name: "/pricing", Pageviews: 25}, {Name: "/blog", Pageviews: 12}, {Name: "/old", Pageviews: 3}}},
	)
	if unknown != 0 || *total != 18 {
		t.Fatalf("total change = %d, want 18", *total)
	}
	got := make([]string, 0, len(rows))
	for _, row := range rows {
		got = append(got, fmt.Sprintf("%s %+d %.3f", row.Name, *row.PageviewChange, *row.ShareOfChange))
	}
	want := []string{"/blog +8 0.444", "/docs +8 0.444", "/pricing +5 0.278", "/old -3 -0.167"}
	if !slices.Equal(got, want) {
		t.Fatalf("movers = %v, want %v", got, want)
	}
}

func TestBreakdownToolReadsTrackedHits(t *testing.T) {
	store, siteID, _ := setupAnnotationsStore(t)
	hn := "https://news.ycombinator.com/item?id=1"
	for i := range 5 {
		hit := &api.Hit{SiteID: siteID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: time.Date(2026, 9, 2+i, 12, 0, 0, 0, time.UTC), Path: "/blog"}
		if i < 3 {
			hit.Referrer = &hn
		}
		if err := store.CreateHit(t.Context(), hit); err != nil {
			t.Fatal(err)
		}
	}
	scope := Scope{SiteID: siteID, Resolve: func(_ context.Context, id uuid.UUID) (Site, error) {
		return Site{ID: id, Control: store, Analytics: store}, nil
	}, From: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC)}
	raw, err := goaiTool(t, scope, Breakdown).Execute(t.Context(), []byte(`{"dimension":"referrer","compare_from":"2026-08-01T00:00:00Z","compare_to":"2026-08-31T00:00:00Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Data BreakdownOutput `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatal(err)
	}
	top := body.Data.Rows[0]
	if !strings.Contains(top.Name, "ycombinator") || top.Pageviews != 3 || *top.PageviewChange != 3 || *body.Data.PageviewChange != 5 {
		t.Fatalf("breakdown = %+v, top = %+v", body.Data, top)
	}
	scope.LockRange = true
	raw, err = goaiTool(t, scope, Breakdown).Execute(t.Context(), []byte(`{"dimension":"channel","filters":[{"type":"channel","value":"referral"}],"from":"2020-01-01T00:00:00Z","compare_from":"2026-08-01T00:00:00Z"}`))
	var locked struct {
		Data BreakdownOutput `json:"data"`
	}
	if err != nil || json.Unmarshal([]byte(raw), &locked) != nil || len(locked.Data.Rows) != 1 || locked.Data.Rows[0].Name != "referral" || locked.Data.Rows[0].Visitors != 3 || locked.Data.PageviewChange != nil {
		t.Fatalf("locked channel breakdown: %s, %v", raw, err)
	}
	if _, err := goaiTool(t, scope, Breakdown).Execute(t.Context(), []byte(`{"dimension":"ip_address"}`)); err == nil || !strings.Contains(err.Error(), "invalid dimension") {
		t.Fatalf("unknown dimension error = %v", err)
	}
}

func goaiTool(t *testing.T, scope Scope, tool Tool) goaisdk.Tool {
	t.Helper()
	tools := GoAI(scope, tool)
	if len(tools) != 1 {
		t.Fatalf("GoAI returned %d tools", len(tools))
	}
	return tools[0]
}

func setupAnnotationsStore(t *testing.T) (*database.Store, uuid.UUID, uuid.UUID) {
	t.Helper()
	store := testdb.Shared(t)
	userID, err := store.CreateUser(t.Context(), "notes@example.com", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	site, err := store.CreateSite(t.Context(), userID, "notes.example")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	return store, site.ID, userID
}

func TestMoversZeroDenominatorOmitsShare(t *testing.T) {
	rows, total, unknown := movers(
		api.DimensionBreakdownPage{Total: 1, Items: []api.DimensionStat{{Name: "/new", Pageviews: 3}}},
		api.DimensionBreakdownPage{Total: 1, Items: []api.DimensionStat{{Name: "/old", Pageviews: 3}}},
	)
	if unknown != 0 || *total != 0 || len(rows) != 2 {
		t.Fatalf("movers = %v, total = %v", rows, total)
	}
	for _, row := range rows {
		if row.ShareOfChange != nil {
			t.Fatal("zero denominator produced a share")
		}
	}
}

func TestMoversDistinguishMissingCounterpartsFromZero(t *testing.T) {
	current := api.DimensionBreakdownPage{Total: moverScan + 1}
	previous := api.DimensionBreakdownPage{Total: moverScan + 1}
	for i := range moverScan - 1 {
		stat := api.DimensionStat{Name: fmt.Sprintf("/head-%03d", i), Pageviews: 100}
		current.Items = append(current.Items, stat)
		previous.Items = append(previous.Items, stat)
	}
	current.Items = append(current.Items, api.DimensionStat{Name: "/rising", Pageviews: 91})
	previous.Items = append(previous.Items, api.DimensionStat{Name: "/stable", Pageviews: 90})
	rows, total, unknown := movers(current, previous)
	if unknown != 2 || len(rows) != moverScan-1 || total == nil || *total != 0 || *rows[0].PageviewChange != 0 || rows[0].ShareOfChange != nil {
		t.Fatalf("clipped pair: rows=%d total=%v unknown=%d", len(rows), total, unknown)
	}
	current.Items = append(current.Items, api.DimensionStat{Name: "/stable", Pageviews: 90})
	previous.Items = append(previous.Items, api.DimensionStat{Name: "/rising", Pageviews: 89})
	rows, total, unknown = movers(current, previous)
	if unknown != 0 || len(rows) != moverScan+1 || *total != 2 || rows[0].Name != "/rising" || *rows[0].PageviewChange != 2 || *rows[0].ShareOfChange != 1 {
		t.Fatalf("complete pair: rows=%d total=%v unknown=%d", len(rows), total, unknown)
	}

	current.Items = current.Items[moverScan-1 : moverScan]
	previous.Items = previous.Items[moverScan-1 : moverScan]
	if rows, total, unknown := movers(current, previous); len(rows) != 0 || total != nil || unknown != 2 {
		t.Fatalf("disjoint scans must not report zero: %+v, total=%v unknown=%d", rows, total, unknown)
	}
}

func TestEventInspectionDiscoveryAndExistingValues(t *testing.T) {
	store, siteID, _ := setupAnnotationsStore(t)
	from := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 9, 30, 23, 59, 59, 0, time.UTC)
	if err := store.CreateEvent(t.Context(), &api.Event{SiteID: siteID, SessionID: uuid.New(), Name: "signup", Timestamp: to, Properties: map[string]any{"plan": "pro", "variant": "secret-value"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().ExecContext(t.Context(), `INSERT INTO imported_event_properties_daily (site_id, import_id, date, event_name, property_key, property_value, visitors, events, source_file) VALUES (?, ?, ?, 'signup', 'imported_key', 'private-imported-value', 1, 2, 'fixture.csv')`, siteID, uuid.New(), from); err != nil {
		t.Fatal(err)
	}
	scope := Scope{SiteID: siteID, Resolve: func(_ context.Context, id uuid.UUID) (Site, error) {
		return Site{ID: id, Control: store, Analytics: store}, nil
	}, From: from, To: to}
	tool := goaiTool(t, scope, EventBreakdown)
	decode := func(input string) (string, EventBreakdownOutput) {
		t.Helper()
		raw, err := tool.Execute(t.Context(), []byte(input))
		if err != nil {
			t.Fatal(err)
		}
		var body struct {
			EvidenceID string               `json:"evidence_id"`
			Data       EventBreakdownOutput `json:"data"`
		}
		if err := json.Unmarshal([]byte(raw), &body); err != nil {
			t.Fatal(err)
		}
		if body.EvidenceID != ToolEventBreakdown || body.Data.SiteID != siteID.String() {
			t.Fatalf("envelope = %+v", body)
		}
		return raw, body.Data
	}
	raw, discovered := decode(`{"event_name":"signup"}`)
	if discovered.PropertyKeys == nil || !slices.Equal(discovered.PropertyKeys, []string{"imported_key", "plan", "variant"}) || discovered.PropertyKeysTruncated == nil || *discovered.PropertyKeysTruncated || discovered.Breakdown == nil || len(discovered.Breakdown) != 0 {
		t.Fatalf("discovery = %+v", discovered)
	}
	if strings.Contains(raw, "secret-value") || strings.Contains(raw, "private-imported-value") || strings.Contains(raw, "session_id") {
		t.Fatalf("discovery leaked event data: %s", raw)
	}
	_, limited := decode(`{"event_name":"signup","limit":1}`)
	if !slices.Equal(limited.PropertyKeys, []string{"imported_key"}) || !*limited.PropertyKeysTruncated {
		t.Fatalf("limited = %+v", limited)
	}
	_, imported := decode(`{"event_name":"signup","property_key":"imported_key"}`)
	if imported.Breakdown == nil || len(imported.Breakdown) != 0 {
		t.Fatalf("imported occurrences counted as sessions: %+v", imported)
	}
	_, values := decode(`{"event_name":"signup","property_key":"plan"}`)
	if values.PropertyKeys != nil || values.PropertyKeysTruncated != nil || len(values.Breakdown) != 1 || values.Breakdown[0].Name != "pro" || values.Breakdown[0].Value != 1 {
		t.Fatalf("values = %+v", values)
	}
	_, missing := decode(`{"event_name":"unknown"}`)
	if missing.PropertyKeys == nil || len(missing.PropertyKeys) != 0 || *missing.PropertyKeysTruncated {
		t.Fatalf("unknown = %+v", missing)
	}
	for _, input := range []string{`{}`, `{"event_name":" "}`, `{"event_name":"signup","property_key":" "}`, `{"event_name":"signup","property_key":42}`} {
		if _, err := tool.Execute(t.Context(), []byte(input)); err == nil {
			t.Fatalf("invalid input accepted: %s", input)
		}
	}
	emptyScope := scope
	emptyScope.From, emptyScope.To = from.AddDate(0, -1, 0), from.AddDate(0, -1, 1)
	emptyRaw, err := goaiTool(t, emptyScope, EventBreakdown).Execute(t.Context(), []byte(`{"event_name":"signup"}`))
	if err != nil || !strings.Contains(emptyRaw, `"property_keys":[]`) {
		t.Fatalf("empty period = %s, %v", emptyRaw, err)
	}
	scope.Resolve = func(context.Context, uuid.UUID) (Site, error) { return Site{}, InvalidInput("site access denied") }
	if _, err := goaiTool(t, scope, EventBreakdown).Execute(t.Context(), []byte(`{"event_name":"signup"}`)); err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("denial = %v", err)
	}
}

func TestBreakdownReportsBoundedTrackedComparisonBasis(t *testing.T) {
	store, siteID, _ := setupAnnotationsStore(t)
	from := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	for i := range moverScan + 1 {
		if err := store.CreateHit(t.Context(), &api.Hit{SiteID: siteID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: from.Add(time.Hour), Path: fmt.Sprintf("/tail-%03d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	scope := Scope{SiteID: siteID, Resolve: func(_ context.Context, id uuid.UUID) (Site, error) {
		return Site{ID: id, Control: store, Analytics: store}, nil
	}, From: from, To: from.AddDate(0, 1, 0)}
	raw, err := goaiTool(t, scope, Breakdown).Execute(t.Context(), []byte(`{"dimension":"page","compare_from":"2026-08-01T00:00:00Z","compare_to":"2026-08-31T23:59:59Z","limit":1}`))
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Data BreakdownOutput `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatal(err)
	}
	basis := body.Data.ComparisonBasis
	if basis == nil || basis.Population != "tracked_hits" || basis.ImportedHistoryIncluded || basis.ValuesPerPeriodLimit != moverScan || basis.CurrentValues != moverScan || !basis.CurrentLimitReached || basis.PreviousValues != 0 || basis.PreviousLimitReached || basis.ShareDenominator != "scanned_pageview_change" {
		t.Fatalf("basis = %+v", basis)
	}
	if *body.Data.PageviewChange != moverScan || len(body.Data.Rows) != 1 || *body.Data.Rows[0].ShareOfChange != .002 {
		t.Fatalf("bounded comparison = %+v", body.Data)
	}
	stats, err := store.GetSiteOverviewStats(t.Context(), api.AnalyticsParams{SiteID: siteID, Start: scope.From, End: scope.To})
	if err != nil || stats.TotalPageviews != moverScan+1 {
		t.Fatalf("sitewide = %+v, %v", stats, err)
	}
}

func TestOverviewKPIOnlyPreservesValuesWithFewerBytes(t *testing.T) {
	store, siteID, _ := setupAnnotationsStore(t)
	from := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	if err := store.CreateHit(t.Context(), &api.Hit{SiteID: siteID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: from.Add(time.Hour), Path: "/pricing"}); err != nil {
		t.Fatal(err)
	}
	scope := Scope{SiteID: siteID, Resolve: func(_ context.Context, id uuid.UUID) (Site, error) {
		return Site{ID: id, Control: store, Analytics: store}, nil
	}, From: from, To: from.AddDate(0, 1, 0)}
	tool := goaiTool(t, scope, SiteOverview)
	read := func(sections string) (string, SiteOverviewOutput) {
		t.Helper()
		raw, err := tool.Execute(t.Context(), []byte(`{"sections":`+sections+`,"compare_from":"2026-08-01T00:00:00Z","compare_to":"2026-08-31T23:59:59Z"}`))
		if err != nil {
			t.Fatal(err)
		}
		var body struct {
			Data SiteOverviewOutput `json:"data"`
		}
		if err := json.Unmarshal([]byte(raw), &body); err != nil {
			t.Fatal(err)
		}
		return raw, body.Data
	}
	allRaw, all := read(`[]`)
	kpiRaw, kpi := read(`["kpis"]`)
	if all.Stats.TotalPageviews != 1 || len(all.Stats.TopPages) != 1 || len(all.Stats.ChartData) == 0 {
		t.Fatalf("unpopulated default = %+v", all)
	}
	all.Stats.keep(map[string]bool{}, 10)
	want, _ := json.Marshal(all)
	got, _ := json.Marshal(kpi)
	if string(got) != string(want) || kpi.Stats.Comparison == nil {
		t.Fatalf("KPI values changed: %s != %s", got, want)
	}
	if len(kpiRaw) >= len(allRaw) {
		t.Fatalf("KPI bytes %d >= all %d", len(kpiRaw), len(allRaw))
	}
	t.Logf("GoAI overview calls=1 baseline_bytes=%d kpi_bytes=%d", len(allRaw), len(kpiRaw))
}

func TestEventDiscoveryPreservesInclusiveDSTAndOffsetRanges(t *testing.T) {
	store, siteID, _ := setupAnnotationsStore(t)
	end := time.Date(2026, 10, 25, 23, 59, 59, 0, time.UTC)
	for _, at := range []time.Time{end, time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC)} {
		if err := store.CreateEvent(t.Context(), &api.Event{SiteID: siteID, SessionID: uuid.New(), Timestamp: at, Name: "edge", Properties: map[string]any{"boundary": true}}); err != nil {
			t.Fatal(err)
		}
	}
	scope := Scope{SiteID: siteID, Resolve: func(_ context.Context, id uuid.UUID) (Site, error) {
		return Site{ID: id, Analytics: store, Control: store}, nil
	}}
	for _, input := range []string{
		`{"event_name":"edge","from":"2026-10-25T00:00:00Z","to":"2026-10-25T23:59:59Z"}`,
		`{"event_name":"edge","from":"2026-10-25T02:00:00+02:00","to":"2026-10-26T00:59:59+01:00"}`,
	} {
		raw, err := goaiTool(t, scope, EventBreakdown).Execute(t.Context(), []byte(input))
		if err != nil || !strings.Contains(raw, `"property_keys":["boundary"]`) {
			t.Fatalf("calendar discovery = %s, %v", raw, err)
		}
	}
	raw, err := goaiTool(t, scope, EventBreakdown).Execute(t.Context(), []byte(`{"event_name":"edge","property_key":"boundary","from":"2026-10-25T00:00:00Z","to":"2026-10-25T23:59:59Z"}`))
	if err != nil || !strings.Contains(raw, `"value":2`) {
		t.Fatalf("inclusive values = %s, %v", raw, err)
	}
	if _, err := goaiTool(t, scope, EventBreakdown).Execute(t.Context(), []byte(`{"event_name":"edge","from":"2026-10-26T00:00:00Z","to":"2026-10-25T00:00:00Z"}`)); err == nil {
		t.Fatal("inverted range accepted")
	}
}

func TestFunnelStatsRejectsInvalidInputs(t *testing.T) {
	siteID := uuid.New()
	scope := Scope{SiteID: siteID, Resolve: func(context.Context, uuid.UUID) (Site, error) { return Site{ID: siteID}, nil }}
	tool := goaiTool(t, scope, FunnelStats)
	for _, tc := range []struct{ fields, message string }{
		{`"breakdown":"invalid"`, "invalid breakdown dimension"},
		{`"filters":[{"type":"channel","value":"custom"}]`, "invalid acquisition channel"},
		{`"breakdown_limit":-1`, "invalid breakdown_limit"},
		{`"filters":[{"type":"invalid","value":"x"}]`, "invalid filter type"},
	} {
		raw := fmt.Sprintf(`{"funnel_id":%q,%s}`, uuid.NewString(), tc.fields)
		if _, err := tool.Execute(t.Context(), []byte(raw)); err == nil || !strings.Contains(err.Error(), tc.message) {
			t.Errorf("%s: got %v, want %q", raw, err, tc.message)
		}
	}
}

func TestEntryJourneys(t *testing.T) {
	store, siteID, _ := setupAnnotationsStore(t)
	from := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	sess := uuid.New()
	ref := "https://news.ycombinator.com/item?id=1"
	if err := store.CreateHit(t.Context(), &api.Hit{
		SiteID: siteID, SessionID: sess, PageID: uuid.New(),
		Timestamp: from.Add(time.Hour), Path: "/pricing", Referrer: &ref,
	}); err != nil {
		t.Fatal(err)
	}
	scope := Scope{SiteID: siteID, Resolve: func(_ context.Context, id uuid.UUID) (Site, error) {
		return Site{ID: id, Control: store, Analytics: store}, nil
	}, From: from, To: from.AddDate(0, 1, 0)}
	tool := goaiTool(t, scope, EntryJourneys)

	raw, err := tool.Execute(t.Context(), []byte(`{"limit":5,"filters":[{"type":"entry_source","value":"news.ycombinator.com"},{"type":"channel","value":"referral"}]}`))
	if err != nil {
		t.Fatalf("execute entry journeys: %v", err)
	}
	var body struct {
		EvidenceID string              `json:"evidence_id"`
		Data       EntryJourneysOutput `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatalf("decode entry journeys: %v", err)
	}
	if body.EvidenceID != ToolEntryJourneys || len(body.Data.Rows) != 1 || body.Data.Rows[0].LandingPath != "/pricing" || body.Data.Rows[0].Sessions != 1 {
		t.Fatalf("entry journeys = %+v", body)
	}
	if _, err := tool.Execute(t.Context(), []byte(`{"goal_id":"not-a-uuid"}`)); err == nil || !strings.Contains(err.Error(), "invalid goal_id") {
		t.Fatalf("invalid goal_id = %v", err)
	}
}

func TestSegmentExpansionPreservesPinnedAndExplicitFilters(t *testing.T) {
	store, site, _ := setupAnnotationsStore(t)
	segment, err := store.SaveSegment(t.Context(), site, uuid.Nil, 0, api.SegmentDefinition{Name: "City", Filters: []api.Filter{{Type: "path", Operator: api.FilterContains, Value: "/city/"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	pinned := api.Filter{Type: "qr_code_id", Value: uuid.NewString()}
	scope := Scope{SiteID: site, Filters: []api.Filter{pinned}, Resolve: func(context.Context, uuid.UUID) (Site, error) { return Site{ID: site, Control: store}, nil }}
	input := siteOverviewInput{SegmentName: new("City"), Filters: []FilterInput{{Type: "country", Value: "SE"}}}
	call, err := scope.call(t.Context(), input)
	if err != nil || !slices.Equal(call.Filters, []api.Filter{pinned, segment.Filters[0], {Type: "country", Value: "SE"}}) {
		t.Fatalf("combined scope %+v %v", call.Filters, err)
	}
	scope.Filters = slices.Repeat(scope.Filters, 11)
	if _, err := scope.call(t.Context(), input); err == nil {
		t.Fatal("expanded rules exceed budget")
	}
	if _, err := scope.call(t.Context(), segmentCatalogInput{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := Snapshot()[ToolSavedSegments]; ok {
		t.Fatal("segment definitions included in snapshot")
	}
}
