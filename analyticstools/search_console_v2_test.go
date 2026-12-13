package analyticstools

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"hitkeep/api"
	"hitkeep/database"
	json "hitkeep/jsonapi"
)

func TestSearchConsoleToolBounds(t *testing.T) {
	scope := Scope{SiteID: uuid.New(), Resolve: func(_ context.Context, id uuid.UUID) (Site, error) { return Site{ID: id}, nil }}
	check := func(in searchConsolePerformanceInput, allowed bool) {
		t.Helper()
		call, err := scope.call(t.Context(), in)
		if err == nil {
			var p database.SearchConsolePerformanceParams
			p, _, err = in.params(call)
			if err == nil && (formatDate(p.From) != in.From || formatDate(p.To) != in.To || p.Query != in.Query) {
				t.Fatalf("dates or exact query changed: %+v", p)
			}
		}
		if allowed != (err == nil) {
			t.Fatalf("allowed=%v, got %v for %+v", allowed, err, in)
		}
	}
	for _, day := range []string{"2026-03-08", "2026-11-01"} {
		check(searchConsolePerformanceInput{From: day, To: day, Query: "  π  "}, true)
	}
	window := reportDates{From: "2026-06-01", To: "2026-08-29"}
	check(searchConsolePerformanceInput{reportDates: window, Table: "pages", Offset: 100000}, true)
	for _, in := range []searchConsolePerformanceInput{
		{Scope: "ai"}, {Scope: "generativeAi", Query: "private"},
		{Scope: "generativeAi", Table: "queries"}, {Scope: "generativeAi", Table: "appearance"},
		{Scope: "generativeAi", Table: "pages", Country: "US"},
		{Scope: "generativeAi", Table: "devices", Page: "https://notes.example/"},
		{Scope: "generativeAi", Table: "countries", Sort: "average_position"},
		{Table: "pages", Offset: 100001}, {Table: "pages", Offset: -1}, {Sort: "clicks"},
		{Table: "appearance", Device: "MOBILE"}, {Page: "https://user@notes.example/"},
		{Page: "file:///tmp/"}, {Page: "https://notes.example/a b"}, {Page: "/page"},
		{Query: "a\nb"}, {Query: strings.Repeat("x", 2049)},
	} {
		in.reportDates = window
		check(in, false)
	}
	check(searchConsolePerformanceInput{From: "2026-06-01", To: "2026-08-30"}, false)
	scope.MaxRangeDays = 31
	check(searchConsolePerformanceInput{reportDates: window}, false)
	scope.Filters = []api.Filter{{Type: "path", Value: "/"}}
	check(searchConsolePerformanceInput{From: "2026-06-01", To: "2026-06-01"}, false)
}

func searchConsoleToolsFixture(t *testing.T) (Site, uuid.UUID) {
	t.Helper()
	ctx := t.Context()
	store, id, user := setupAnnotationsStore(t)
	team, err := store.GetSiteTenantID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Exec(ctx, "UPDATE sites SET created_at = '2025-01-01', data_retention_days = 0 WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertGoogleSearchConsoleSiteMapping(ctx, database.GoogleSearchConsoleSiteMappingInput{
		SiteID: id, TeamID: team, PropertyURI: "sc-domain:notes.example", MappedBy: user, MappedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	mapping, err := store.GetGoogleSearchConsoleSiteMapping(ctx, id)
	if err != nil || mapping == nil {
		t.Fatalf("mapping missing: %v", err)
	}
	return Site{
		ID: id, TeamID: team, UserID: user, Analytics: store, Control: store,
		Recheck: func(context.Context) error { return nil },
	}, mapping.Revision
}

func publishSearchConsoleToolDays(t *testing.T, site Site, revision uuid.UUID, scope string, clicks int64) {
	t.Helper()
	ctx := t.Context()
	day := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	key := database.SearchConsoleV2Key{SiteID: site.ID, PropertyURI: "sc-domain:notes.example", Revision: revision, Scope: scope}
	run, err := site.Analytics.BeginSearchConsoleV2Import(ctx, key, day.AddDate(0, 0, -1), day)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		for _, dataset := range database.SearchConsoleV2Datasets(scope) {
			cell := database.SearchConsoleV2Cell{Date: day.AddDate(0, 0, -i), Dataset: dataset, AggregationType: "byProperty"}
			switch dataset {
			case "property":
				cell.Facts = []database.SearchConsoleV2Fact{{Clicks: clicks - int64(i), Impressions: 100}}
			case "pages":
				cell.AggregationType = "byPage"
				cell.Facts = []database.SearchConsoleV2Fact{{Page: "https://notes.example/story", Clicks: 3, Impressions: 10}}
			case "audience":
				cell.Facts = []database.SearchConsoleV2Fact{{Country: "USA", Device: "MOBILE", Clicks: 1, Impressions: 4}}
			case "queries":
				cell.Facts = []database.SearchConsoleV2Fact{{Query: "π", Clicks: 1, Impressions: 4}}
			case "detail":
				cell.AggregationType = "byPage"
			}
			if err := site.Analytics.StageSearchConsoleV2Cell(ctx, run, cell); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := site.Analytics.PublishSearchConsoleV2Import(ctx, run); err != nil {
		t.Fatal(err)
	}
}

func TestSearchConsoleToolsSharedReports(t *testing.T) {
	ctx := t.Context()
	site, revision := searchConsoleToolsFixture(t)
	publishSearchConsoleToolDays(t, site, revision, database.SearchConsoleScopeOverall, 8)
	publishSearchConsoleToolDays(t, site, revision, database.SearchConsoleScopeGenerativeAI, 4)
	scope := Scope{SiteID: site.ID, Resolve: func(_ context.Context, id uuid.UUID) (Site, error) {
		if id != site.ID {
			return Site{}, errors.New("forbidden")
		}
		return site, nil
	}}
	tool := goaiTool(t, scope, SearchConsolePerformance)
	if strings.Contains(string(tool.InputSchema), "site_id") || !strings.Contains(string(tool.InputSchema), "generativeAi") {
		t.Fatalf("bad bound schema: %s", tool.InputSchema)
	}
	raw, err := tool.Execute(ctx, []byte(`{"from":"2026-06-01","to":"2026-06-01","scope":"generativeAi","table":"pages"}`))
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		EvidenceID string                         `json:"evidence_id"`
		Data       SearchConsolePerformanceOutput `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
		t.Fatal(err)
	}
	r := envelope.Data
	if envelope.EvidenceID != ToolSearchConsolePerformance || r.MappingRevision != revision.String() ||
		r.Scope != "generativeAi" || r.Overview == nil || r.Overview.Clicks != 4 || r.Overview.AveragePosition != nil ||
		r.Coverage.Partial || len(r.Series) != 1 || r.Series[0].Status != "available" ||
		r.Previous == nil || r.Previous.From != "2026-05-31" || r.Previous.Overview.Clicks != 3 ||
		r.Table == nil || r.Table.Coverage.Dataset != "pages" || len(r.Table.Rows) != 1 || r.Table.Rows[0].Clicks != 3 {
		t.Fatalf("incorrect Google AI evidence: %s", raw)
	}
	for _, at := range []string{"2026-05-31T14:00:00Z", "2026-06-01T14:00:00Z"} {
		if err := site.Analytics.Exec(ctx, `INSERT INTO hits(site_id, session_id, page_id, timestamp, path, hostname, referrer)
			VALUES (?, uuid(), uuid(), ?::TIMESTAMPTZ, '/story', 'notes.example', 'https://chatgpt.com/')`, site.ID, at); err != nil {
			t.Fatal(err)
		}
	}
	goal := api.Goal{SiteID: site.ID, Name: "Register", Type: "event", Value: "register"}
	if err := site.Analytics.CreateGoal(ctx, &goal); err != nil {
		t.Fatal(err)
	}
	scope.SiteID = uuid.Nil
	session := reportTestClient(t, scope)
	args := map[string]any{"site_id": site.ID.String(), "from": r.From, "to": r.To, "table": "queries"}
	var web SearchConsolePerformanceOutput
	callReportMCP(t, session, ToolSearchConsolePerformance, args, &web)
	if web.Overview == nil || web.Overview.Clicks != 8 || web.Table == nil || !web.Table.Coverage.Partial || len(web.Table.Rows) != 1 || web.Table.Rows[0].Value != "π" {
		t.Fatalf("incorrect Web query breakdown: %+v", web)
	}
	args["scope"], args["country"], args["table"] = "generativeAi", "US", "devices"
	var audience SearchConsolePerformanceOutput
	callReportMCP(t, session, ToolSearchConsolePerformance, args, &audience)
	if audience.Overview == nil || audience.Overview.Clicks != 1 || audience.Table == nil || len(audience.Table.Rows) != 1 || audience.Table.Rows[0].Value != "MOBILE" {
		t.Fatalf("incorrect Google AI audience: %+v", audience)
	}
	args = map[string]any{"site_id": site.ID.String(), "from": r.From, "to": r.To, "mapping_revision": r.MappingRevision}
	var overlay SearchConsoleContextOutput
	callReportMCP(t, session, ToolSearchConsoleContext, args, &overlay)
	if len(overlay.Series) != 1 || overlay.Series[0].Date != r.From || overlay.Series[0].Sessions == nil || *overlay.Series[0].Sessions != 1 ||
		overlay.Series[0].AIReferrals == nil || *overlay.Series[0].AIReferrals != 1 || overlay.Series[0].AIRequests == nil || *overlay.Series[0].AIRequests != 0 {
		t.Fatalf("incorrect traffic overlay: %+v", overlay)
	}
	args["page"], args["goal_id"] = r.Table.Rows[0].Value, goal.ID.String()
	var landing SearchConsoleLandingsOutput
	callReportMCP(t, session, ToolSearchConsoleLandings, args, &landing)
	if landing.GoalID == nil || *landing.GoalID != goal.ID.String() || landing.Current.Sessions != 1 ||
		landing.Current.OnePageSessions != 1 || landing.Current.GoalSessions == nil || *landing.Current.GoalSessions != 0 || landing.Previous != nil {
		t.Fatalf("incorrect landing outcome: %+v", landing)
	}
}

func reportTestClient(t *testing.T, scope Scope) *mcp.ClientSession {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "search-test", Version: "test"}, nil)
	RegisterMCP(server, scope, Analytics()...)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "search-client", Version: "test"}, nil)
	session, err := client.Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func callReportMCP[T any](t *testing.T, session *mcp.ClientSession, name string, args map[string]any, out *T) {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil || result.IsError {
		t.Fatalf("%s failed: %+v %v", name, result, err)
	}
	schema, err := jsonschema.For[T](nil)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := resolved.Validate(result.StructuredContent); err != nil {
		t.Fatalf("%s schema mismatch: %v", name, err)
	}
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.UnmarshalStrict(raw, out); err != nil {
		t.Fatal(err)
	}
}

func TestSearchConsoleToolLateChanges(t *testing.T) {
	ctx := t.Context()
	site, revision := searchConsoleToolsFixture(t)
	scope := Scope{SiteID: site.ID, Resolve: func(context.Context, uuid.UUID) (Site, error) { return site, nil }}
	performance := goaiTool(t, scope, SearchConsolePerformance)
	overlay := goaiTool(t, scope, SearchConsoleContext)
	const window = `"from":"2026-06-01","to":"2026-06-01"`
	performanceInput := []byte("{" + window + "}")
	contextInput := []byte("{" + window + `,"mapping_revision":"` + revision.String() + `"}`)
	for _, test := range []struct {
		name string
		run  func(context.Context) error
		want string
	}{
		{"revoked", func(context.Context) error { return errors.New("sensitive") }, "access changed"},
		{"retention", func(ctx context.Context) error {
			return site.Control.Exec(ctx, "UPDATE sites SET data_retention_days = 1 WHERE id = ?", site.ID)
		}, "retention policy changed"},
		{"mapping", func(ctx context.Context) error {
			return site.Control.DeleteGoogleSearchConsoleSiteMapping(ctx, site.ID)
		}, "mapping changed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			site.Recheck = test.run
			tool, input := performance, performanceInput
			if test.name == "retention" {
				tool, input = overlay, contextInput
			}
			if data, err := tool.Execute(ctx, input); err == nil || data != "" || !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), "sensitive") {
				t.Fatalf("unexpected late change result: %q, %v", data, err)
			}
		})
	}
	site.TeamID = uuid.New()
	if data, err := overlay.Execute(ctx, contextInput); err == nil || data != "" {
		t.Fatalf("wrong team received data: %q", data)
	}
}
