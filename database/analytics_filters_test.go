package database

import (
	"bytes"
	"encoding/csv"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func TestLandingFilterIncludesLaterHits(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, _, site := setupAppenderStore(t)
	session := uuid.New()
	start := time.Now().UTC()
	for _, h := range []api.Hit{
		{SessionID: session, Path: "/landing", Timestamp: start},
		{SessionID: session, Path: "/later", Timestamp: start.Add(time.Minute)},
		{SessionID: uuid.New(), Path: "/later", Timestamp: start},
		{SessionID: uuid.New(), Path: " ", Timestamp: start},
	} {
		h.SiteID, h.PageID = site.ID, uuid.New()
		if err := store.CreateHit(ctx, &h); err != nil {
			t.Fatal(err)
		}
	}
	for value, want := range map[string]int{"/landing": 2, " UNKNOWN ": 1, "(unknown)": 1} {
		clause, args := buildHitFilter(api.Filter{Type: "landing", Value: value}, "h", false)
		var count int
		if err := store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM hits h WHERE h.site_id = ?"+clause, append([]any{site.ID}, args...)...).Scan(&count); err != nil || count != want {
			t.Fatalf("landing %q cohort count=%d, want %d, err=%v", value, count, want, err)
		}
	}
}

func TestBuildHitFilter(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		field      string
		value      string
		wantClause string
		wantArgs   []any
	}{
		{
			name:       "utm source",
			field:      "utm_source",
			value:      "newsletter",
			wantClause: " AND COALESCE(NULLIF(TRIM(h.utm_source), ''), '(Unspecified)') = ?",
			wantArgs:   []any{"newsletter"},
		},
		{
			name:       "utm campaign unspecified",
			field:      "utm_campaign",
			value:      "unspecified",
			wantClause: " AND COALESCE(NULLIF(TRIM(h.utm_campaign), ''), '(Unspecified)') = ?",
			wantArgs:   []any{"(Unspecified)"},
		},
		{
			name:       "utm campaign parenthesized unspecified",
			field:      "utm_campaign",
			value:      "(unspecified)",
			wantClause: " AND COALESCE(NULLIF(TRIM(h.utm_campaign), ''), '(Unspecified)') = ?",
			wantArgs:   []any{"(Unspecified)"},
		},
		{
			name:       "language base code",
			field:      "language",
			value:      "de-DE",
			wantClause: " AND hk_language(h.language) = ?",
			wantArgs:   []any{"de"},
		},
		{
			name:       "language underscore code",
			field:      "language",
			value:      "en_US",
			wantClause: " AND hk_language(h.language) = ?",
			wantArgs:   []any{"en"},
		},
		{
			name:       "device",
			field:      "device",
			value:      "Mobile",
			wantClause: " AND (h.device_type = ? OR (h.device_type IS NULL AND hk_device(h.user_agent, h.viewport_width) = ?))",
			wantArgs:   []any{"Mobile", "Mobile"},
		},
		{
			name:       "hostname",
			field:      "hostname",
			value:      "blog.example.com",
			wantClause: " AND COALESCE(NULLIF(TRIM(h.hostname), ''), '(Unknown Host)') = ?",
			wantArgs:   []any{"blog.example.com"},
		},
		{
			name:  "referrer host",
			field: "referrer_host",
			value: "www.Google.com",
			wantClause: ` AND CASE
		WHEN hk_external_referrer(h.referrer, h.site_id) IS NULL THEN NULL
		WHEN h.referrer IS NULL OR NULLIF(TRIM(h.referrer), '') IS NULL THEN '(Direct)'
		WHEN lower(h.referrer) LIKE 'http%' THEN regexp_replace(regexp_extract(lower(h.referrer), 'https?://([^/:?#]+)', 1), '^www\.', '')
		ELSE regexp_replace(lower(TRIM(h.referrer)), '^www\.', '')
	END = ?`,
			wantArgs: []any{"google.com"},
		},
		{
			name:       "AI bot",
			field:      "ai_bot",
			value:      "GPTBot",
			wantClause: " AND hk_ai_bot(h.user_agent) = ?",
			wantArgs:   []any{"GPTBot"},
		},
		{
			name:       "AI source",
			field:      "ai_source",
			value:      "ChatGPT",
			wantClause: " AND hk_ai_source(h.referrer) = ?",
			wantArgs:   []any{"ChatGPT"},
		},
		{name: "AI source none", field: "ai_source", value: "(None)", wantClause: " AND hk_ai_source(h.referrer) IS NULL"},
		{name: "AI source none alias", field: "ai_source", value: " nOnE ", wantClause: " AND hk_ai_source(h.referrer) IS NULL"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clause, args := buildHitFilter(api.Filter{Type: tt.field, Value: tt.value}, "h", false)
			if clause != tt.wantClause {
				t.Fatalf("unexpected clause: got %q want %q", clause, tt.wantClause)
			}
			if !slices.Equal(args, tt.wantArgs) {
				t.Fatalf("unexpected args: got %#v want %#v", args, tt.wantArgs)
			}
		})
	}
}

func TestBuildHitFiltersIncludesUTMClauses(t *testing.T) {
	t.Parallel()
	filters := []api.Filter{
		{Type: "utm_medium", Value: "paid"},
		{Type: "path", Value: "/pricing"},
	}
	clause, args := buildHitFilters(filters, "h")
	wantClause := " AND COALESCE(NULLIF(TRIM(h.utm_medium), ''), '(Unspecified)') = ? AND h.path = ?"
	if clause != wantClause {
		t.Fatalf("unexpected clause: got %q want %q", clause, wantClause)
	}
	if !slices.Equal(args, []any{"paid", "/pricing"}) {
		t.Fatalf("unexpected args: got %#v want %#v", args, []any{"paid", "/pricing"})
	}
}

func TestFilterOperatorPartitions(t *testing.T) {
	store, _, site := setupAppenderStore(t)
	ctx := t.Context()
	start := time.Now().UTC()
	session := uuid.New()
	literal := "/cITY/雪_%'\\"
	for i, h := range []api.Hit{
		{SessionID: session, Path: literal, UserAgent: new("Firefox/120 Mobile"), UTMSource: new("weekly.news"), Language: new("de-DE"), Referrer: new("https://chatgpt.com/")},
		{SessionID: session, Path: "/later", UTMSource: new("late")},
		{SessionID: uuid.New(), Path: "/other", Referrer: new("https://" + site.Domain + "/internal")},
	} {
		h.SiteID, h.PageID, h.Timestamp = site.ID, uuid.New(), start.Add(time.Duration(i)*time.Minute)
		// Tied first hits use the page ID to resolve the landing and entry source.
		if h.SessionID == session {
			h.Timestamp = start
			h.PageID = uuid.Nil
			h.PageID[15] = byte(i + 1)
		}
		if err := store.CreateHit(ctx, &h); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Exec(ctx, "UPDATE hits SET device_type = NULL, browser = NULL WHERE site_id = ? AND path = ?", site.ID, literal); err != nil {
		t.Fatal(err)
	}
	count := func(filters ...api.Filter) int {
		t.Helper()
		clause, args := buildHitFilters(filters, "h")
		var n int
		if err := store.db.QueryRowContext(ctx, "SELECT count(*) FROM hits h WHERE h.site_id = ?"+clause, append([]any{site.ID}, args...)...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, tc := range []struct {
		dim, value         string
		positive, negative api.FilterOperator
		want               int
	}{
		{"path", "/City/雪_%'\\", api.FilterContains, api.FilterNotContains, 1},
		{"landing", "/ciTy", api.FilterContains, api.FilterNotContains, 2},
		{"entry_source", "WEEKLY", api.FilterContains, api.FilterNotContains, 2},
		{"referrer_host", "CHATGPT", api.FilterContains, api.FilterNotContains, 1},
		{"device", "Mobile", api.FilterEqual, api.FilterNotEqual, 1},
		{"browser", "Mobile Firefox", api.FilterEqual, api.FilterNotEqual, 1},
		{"language", "de-AT", api.FilterEqual, api.FilterNotEqual, 1},
		{"ai_source", "none", api.FilterEqual, api.FilterNotEqual, 2},
		{"utm_source", "(Unspecified)", api.FilterEqual, api.FilterNotEqual, 1},
		{"qr_code_id", uuid.NewString(), api.FilterEqual, api.FilterNotEqual, 0},
	} {
		if a, b := count(api.Filter{Type: tc.dim, Operator: tc.positive, Value: tc.value}), count(api.Filter{Type: tc.dim, Operator: tc.negative, Value: tc.value}); a != tc.want || a+b != 3 {
			t.Errorf("%s %s %q: positive=%d, negative=%d", tc.dim, tc.positive, tc.value, a, b)
		}
	}
	for _, f := range []api.Filter{{Type: "qr_code_id", Operator: api.FilterNotEqual, Value: "bogus"}, {Type: "path", Operator: "unknown", Value: "x"}, {Type: "device", Operator: api.FilterContains, Value: "Desk"}, {Type: "path", Operator: api.FilterContains, Value: "' OR 1=1 --"}} {
		if got := count(f); got != 0 {
			t.Errorf("%+v matched %d rows", f, got)
		}
	}
}

func TestFilteredConversionSeriesUsesQualifyingSessionsAcrossBuckets(t *testing.T) {
	ctx := t.Context()
	store, owner, site := setupAppenderStore(t)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	goal := api.Goal{SiteID: site.ID, Name: "Purchase", Type: "event", Value: "purchase"}
	funnel := api.Funnel{SiteID: site.ID, Name: "Purchase", Steps: []api.FunnelStep{{Type: "path", Value: "/checkout"}, {Type: "event", Value: "purchase"}}}
	if err := store.CreateGoal(ctx, &goal); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateFunnel(ctx, &funnel); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/city/Berlin", "/city/preview", "/other"} {
		session := uuid.New()
		for i, page := range []string{path, "/checkout"} {
			if err := store.CreateHit(ctx, &api.Hit{SiteID: site.ID, SessionID: session, PageID: uuid.New(), Path: page, Timestamp: start.Add(time.Duration(i) * 25 * time.Hour)}); err != nil {
				t.Fatal(err)
			}
		}
		for _, hour := range []time.Duration{26, 27} {
			if err := store.CreateEvent(ctx, &api.Event{SiteID: site.ID, SessionID: session, Name: "purchase", Timestamp: start.Add(hour * time.Hour)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	params := api.AnalyticsParams{SiteID: site.ID, Start: start, End: start.AddDate(0, 0, 7), Filters: []api.Filter{{Type: "path", Operator: api.FilterContains, Value: "/CITY/"}, {Type: "path", Operator: api.FilterNotContains, Value: "PREVIEW"}}}
	other, err := store.CreateSite(ctx, owner, "another.example")
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []api.Hit{
		{SiteID: other.ID, Path: "/city/other-site", Timestamp: start},
		{SiteID: site.ID, Path: "/city/previous", Timestamp: start.Add(-time.Hour)},
		{SiteID: site.ID, Path: "/city/previous-2", Timestamp: start.Add(-time.Hour)},
	} {
		h.SessionID, h.PageID = uuid.New(), uuid.New()
		if err := store.CreateHit(ctx, &h); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Exec(ctx, `INSERT INTO imported_traffic_daily (site_id, import_id, date, visitors, visits, pageviews, bounces, visit_duration, source_file) VALUES (?, uuid(), ?, 9, 9, 100, 0, 0, 'traffic.csv')`, site.ID, start); err != nil {
		t.Fatal(err)
	}
	params.CompareStart, params.CompareEnd = start.AddDate(0, 0, -7), start.Add(-time.Millisecond)
	stats, err := store.GetSiteStats(ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	if stats.TotalPageviews != 1 || stats.Comparison == nil || stats.Comparison.TotalPageviews != 2 || len(stats.ImportedExcluded) == 0 || stats.ImportedExcluded[0].Reason != "aggregate_filter" {
		t.Fatalf("unexpected scoped counts or imported coverage: %+v", stats)
	}
	listParams := api.HitQueryParams{SiteID: site.ID, Start: params.Start, End: params.End, Filters: params.Filters, Limit: 10}
	hits, err := store.GetHits(ctx, listParams)
	if err != nil || hits.Total != 1 || len(hits.Data) != 1 || hits.Data[0].Path != "/city/Berlin" {
		t.Fatalf("hits %+v, err %v", hits, err)
	}
	var buf bytes.Buffer
	if err := store.ExportHitsCSV(ctx, listParams, &buf); err != nil {
		t.Fatal(err)
	}
	exported, err := csv.NewReader(&buf).ReadAll()
	if err != nil || len(exported) != 2 || exported[1][5] != "/city/Berlin" {
		t.Fatalf("export %+v, err %v", exported, err)
	}
	goals, err := store.GetGoalTimeseries(ctx, params, []uuid.UUID{goal.ID})
	if err != nil {
		t.Fatal(err)
	}
	funnels, err := store.GetFunnelTimeseries(ctx, params, []uuid.UUID{funnel.ID})
	if err != nil {
		t.Fatal(err)
	}
	var converted, entries, completed int
	for _, g := range goals {
		converted += g.Conversions
	}
	for _, f := range funnels {
		entries += f.Entries
		completed += f.Completions
	}
	if converted != 1 || entries != 1 || completed != 1 {
		t.Fatalf("converted=%d entries=%d completed=%d", converted, entries, completed)
	}
	journeys, err := store.GetEntryJourneys(ctx, params, nil, 10)
	if err != nil || len(journeys.Rows) != 1 || journeys.Rows[0].NextPath == nil || *journeys.Rows[0].NextPath != "/checkout" {
		t.Fatalf("journeys=%+v err=%v", journeys, err)
	}
}

func TestFilteredGoalBucketsCountEachSelectedDefinition(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, _, site := setupAppenderStore(t)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	session := uuid.New()
	for _, path := range []string{"/landing", "/pricing", "/pricing"} {
		if err := store.CreateHit(ctx, &api.Hit{
			SiteID: site.ID, SessionID: session, PageID: uuid.New(), Path: path,
			Timestamp: start.Add(time.Minute), Provider: new("One %_Net"), UTMSource: new("google"),
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"finish", "pay", "pay"} {
		if err := store.CreateEvent(ctx, &api.Event{SiteID: site.ID, SessionID: session, Name: name, Timestamp: start.Add(2 * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	goals := []api.Goal{
		{SiteID: site.ID, Name: "Finish", Type: "event", Value: "finish"},
		{SiteID: site.ID, Name: "Pay", Type: "event", Value: "pay"},
		{SiteID: site.ID, Name: "Also finish", Type: "event", Value: "finish"},
		{SiteID: site.ID, Name: "Land", Type: "path", Value: "/landing"},
		{SiteID: site.ID, Name: "Price", Type: "path", Value: "/pricing"},
	}
	for i := range goals {
		if err := store.CreateGoal(ctx, &goals[i]); err != nil {
			t.Fatal(err)
		}
	}
	params := api.AnalyticsParams{SiteID: site.ID, Start: start, End: start.AddDate(0, 0, 4)}
	check := func(want int, ids ...uuid.UUID) {
		t.Helper()
		points, err := store.GetGoalTimeseries(ctx, params, ids)
		if err != nil {
			t.Fatal(err)
		}
		var total int
		for _, point := range points {
			total += point.Conversions
		}
		if total != want {
			t.Errorf("goals %v filters %v: got %d conversions, want %d", ids, params.Filters, total, want)
		}
	}
	check(5) // A full day uses per-goal rollups.
	params.Filters = []api.Filter{{Type: "channel", Value: "organic_search"}, {Type: "provider", Operator: api.FilterContains, Value: "%_nE"}}
	check(5)
	check(2, goals[0].ID, goals[1].ID)
	check(2, goals[0].ID, goals[2].ID)
	check(1, goals[1].ID, goals[1].ID)
	params.Filters[1].Operator = api.FilterNotContains
	check(0)
	params.Filters = nil
	params.End = start.Add(10 * time.Minute)
	check(5) // A partial bucket uses raw hits and events.
	if err := store.Exec(ctx, `INSERT INTO imported_event_daily(site_id, import_id, date, event_name, visitors, events, source_file)
		VALUES (?, uuid(), ?, 'finish', 4, 8, 'events.csv')`, site.ID, start.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	params.End = start.AddDate(0, 0, 4)
	check(13)
	check(5, goals[0].ID)
}
