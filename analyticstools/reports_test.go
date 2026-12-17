package analyticstools

import (
	"context"
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"hitkeep/api"
	json "hitkeep/jsonapi"
)

func TestReportToolsUseSameSiteAndEvidence(t *testing.T) {
	store, siteID, userID := setupAnnotationsStore(t)
	teamID, err := store.GetSiteTenantID(t.Context(), siteID)
	if err != nil {
		t.Fatal(err)
	}
	permit := func(context.Context) error { return nil }
	site := Site{ID: siteID, TeamID: teamID, UserID: userID, Control: store, Analytics: store, Recheck: permit, CheckImports: permit}
	scope := Scope{Resolve: func(_ context.Context, id uuid.UUID) (Site, error) {
		if id != siteID {
			return Site{}, errors.New("forbidden")
		}
		return site, nil
	}}
	session := reportTestClient(t, scope)
	scope.SiteID = siteID
	scope.From = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	scope.To = scope.From.Add(24 * time.Hour)
	dates := map[string]any{"from": "2026-01-01", "to": "2026-01-01"}
	window := map[string]any{"from": formatTime(scope.From), "to": formatTime(scope.To)}
	for _, tc := range []struct {
		tool Tool
		args map[string]any
		want string
	}{
		{AIActivity, window, `"fetch_count":0`},
		{VisibleTime, window, `"median_visible_ms":null`},
		{TrackingStatus, nil, `"status":"waiting"`},
		{ExcludedCrawlers, dates, `"rows":[]`},
		{DataForSEOCitations, window, `"snapshots":[]`},
		{GA4Views, dates, `"missing_days":1`},
	} {
		t.Run(tc.tool.Name, func(t *testing.T) {
			input := map[string]any{}
			maps.Copy(input, tc.args)
			raw, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			tool := goaiTool(t, scope, tc.tool)
			if strings.Contains(string(tool.InputSchema), "site_id") {
				t.Fatal("scope escaped")
			}
			response, err := tool.Execute(t.Context(), raw)
			if err != nil || !strings.Contains(response, tc.want) || !strings.Contains(response, tc.tool.Name) {
				t.Fatalf("Ask AI response %s, error %v", response, err)
			}
			input["site_id"] = siteID.String()
			result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tc.tool.Name, Arguments: input})
			if err != nil || result.IsError {
				t.Fatalf("MCP: %v %v", result, err)
			}
			out, err := json.Marshal(result.StructuredContent)
			if err != nil || !strings.Contains(string(out), tc.want) {
				t.Fatalf("MCP output %s, error %v", out, err)
			}
			denied := scope
			denied.Resolve = func(context.Context, uuid.UUID) (Site, error) {
				revoked := site
				revoked.Recheck = func(context.Context) error { return errors.New("sensitive detail") }
				return revoked, nil
			}
			if text, err := goaiTool(t, denied, tc.tool).Execute(t.Context(), raw); err == nil || text != "" || strings.Contains(err.Error(), "sensitive") {
				t.Fatal("late revocation did not discard report")
			}
		})
	}
}

func TestReportToolsNeverBroadenScope(t *testing.T) {
	scope := Scope{SiteID: uuid.New(), Resolve: func(_ context.Context, id uuid.UUID) (Site, error) { return Site{ID: id}, nil }}
	dates := []byte(`{"from":"2026-03-01","to":"2026-03-02"}`)
	if _, err := goaiTool(t, scope, GA4Views).Execute(t.Context(), dates); err == nil || !strings.Contains(err.Error(), "permission") {
		t.Fatal("unprivileged import history")
	}
	for _, input := range []string{`{"confirm_paid":true}`, `{"login":"test"}`, `{"domain":"example.com"}`, `{"request_id":"a"}`} {
		if _, err := goaiTool(t, scope, DataForSEOCitations).Execute(t.Context(), []byte(input)); err == nil {
			t.Fatal("accepted paid lookup fields")
		}
	}
	scope.Filters = []api.Filter{{Type: "path", Value: "/docs"}}
	for _, tool := range []Tool{DataForSEOCitations, TrackingStatus, ExcludedCrawlers, GA4Views} {
		raw := []byte("{}")
		if tool.Name == ToolExcludedCrawlers || tool.Name == ToolGA4Views {
			raw = dates
		}
		if _, err := goaiTool(t, scope, tool).Execute(t.Context(), raw); err == nil || !strings.Contains(err.Error(), "dashboard filters") {
			t.Errorf("%s ignored filter: %v", tool.Name, err)
		}
	}
}

func TestOverviewPaidMeasurementCoverage(t *testing.T) {
	out := toSiteStats(&api.SiteStats{PaidSignalSessions: 3, PaidSignalMeasuredSessions: 12,
		ImportedExcluded: []api.ImportExclusionReason{{Reason: "unsupported_filter"}},
		Comparison:       &api.ComparisonStats{PaidSignalSessions: 2, PaidSignalMeasuredSessions: 9}})
	out.keep(map[string]bool{}, 1)
	if out.PaidSignalSessions != 3 || out.PaidSignalMeasuredSessions != 12 || len(out.ImportedExcluded) != 1 || out.Comparison.PaidSignalSessions != 2 || out.Comparison.PaidSignalMeasuredSessions != 9 {
		t.Fatal("lost measurement coverage")
	}
}

func TestSavedSourceSnapshotsPreserveCoverageAcrossAssistants(t *testing.T) {
	ctx := t.Context()
	store, id, user := setupAnnotationsStore(t)
	team, err := store.GetSiteTenantID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	revision := uuid.New()
	if err := store.Exec(ctx, `INSERT INTO dataforseo_connections VALUES (?,?,'opaque-marker',now())`, team, revision); err != nil {
		t.Fatal(err)
	}
	if err := store.Exec(ctx, `
        INSERT INTO dataforseo_citation_snapshots
        SELECT ?, ?, ?, uuid(), 'notes.example', now() - age_hours * INTERVAL 1 HOUR,
            platform, 2840, 'en', mentions, volume
        FROM (VALUES (1,'google',NULL,NULL),(2,'google',0,0),(3,'chat_gpt',8,57))
        AS observations(age_hours,platform,mentions,volume)
    `, id, team, revision); err != nil {
		t.Fatal(err)
	}
	if err := store.Exec(ctx, `
        INSERT INTO dataforseo_cited_prompts
        VALUES (?, ?, ?, uuid(), 'notes.example', now() - INTERVAL 1 HOUR, 'chat_gpt', 2840, 'en', 1, 'Best privacy analytics?', 1200, 'https://notes.example/docs', 'Docs')
    `, id, team, revision); err != nil {
		t.Fatal(err)
	}
	if err := store.Exec(ctx, `
        INSERT INTO dataforseo_keyword_volumes
        VALUES (?, ?, ?, 'notes.example', 2840, 'en', 'privacy analytics', 900, '[{"year":2026,"month":11,"ai_search_volume":900}]', now() - INTERVAL 1 HOUR)
    `, id, team, revision); err != nil {
		t.Fatal(err)
	}
	scope := Scope{Resolve: func(context.Context, uuid.UUID) (Site, error) {
		return Site{ID: id, TeamID: team, UserID: user, Control: store, Analytics: store, Recheck: func(context.Context) error { return nil }}, nil
	}}
	session := reportTestClient(t, scope)
	var report dataForSEOReport
	callReportMCP(t, session, ToolDataForSEOCitations, map[string]any{"site_id": id.String(), "platform": "google"}, &report)
	if len(report.Snapshots) != 2 || !report.Snapshots[0].NoData || report.Snapshots[0].Mentions != nil ||
		report.Snapshots[1].NoData || report.Snapshots[1].Mentions == nil || *report.Snapshots[1].Mentions != 0 ||
		len(report.Prompts) != 0 || len(report.KeywordVolumes) != 1 || report.Truncated {
		t.Fatal("MCP conflated a missing result and measured zero or missed keyword volumes")
	}
	scope.SiteID = id
	raw, err := goaiTool(t, scope, DataForSEOCitations).Execute(ctx, []byte(`{"platform":"chat_gpt"}`))
	if err != nil || !strings.Contains(raw, `"mentions":8`) || !strings.Contains(raw, `"ai_search_volume":57`) ||
		!strings.Contains(raw, `"Best privacy analytics?"`) || !strings.Contains(raw, `"privacy analytics"`) {
		t.Fatalf("Ask AI snapshot: %v %s", err, raw)
	}
	for _, s := range []string{"opaque-marker", "request_id", "site_id", "cost_usd", "google", revision.String(), team.String()} {
		if strings.Contains(raw, s) {
			t.Fatal("unrelated or restricted snapshot field")
		}
	}

	if err := store.Exec(ctx, `
        INSERT INTO dataforseo_cited_prompts
        SELECT ?, ?, ?, uuid(), 'notes.example', now() - INTERVAL 1 HOUR, 'chat_gpt', 2840, 'en', 1, 'Test ' || i, 42, 'https://notes.example/docs', 'Docs'
        FROM range(50) r(i)
    `, id, team, revision); err != nil {
		t.Fatal(err)
	}
	var prompts dataForSEOReport
	callReportMCP(t, session, ToolDataForSEOCitations, map[string]any{"site_id": id.String(), "platform": "chat_gpt"}, &prompts)
	if len(prompts.Prompts) != 50 || !prompts.Truncated {
		t.Fatal("missing truncation signal for prompts")
	}
	if err := store.Exec(ctx, `
        INSERT INTO dataforseo_keyword_volumes
        SELECT ?, ?, ?, 'notes.example', 2840, 'en', 'keyword ' || i, 42, '[]', now() - INTERVAL 1 HOUR
        FROM range(100) r(i)
    `, id, team, revision); err != nil {
		t.Fatal(err)
	}
	var keywords dataForSEOReport
	callReportMCP(t, session, ToolDataForSEOCitations, map[string]any{"site_id": id.String(), "platform": "google"}, &keywords)
	if len(keywords.KeywordVolumes) != 100 || !keywords.Truncated {
		t.Fatal("missing truncation signal for keyword volumes")
	}
}
