package ai

import (
	"errors"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/zendev-sh/goai/provider"

	"hitkeep/analyticstools"
	"hitkeep/api"
	json "hitkeep/jsonapi"
)

// Check the answer key against both real adapters without contacting a model.
func TestAskAIEvalEvidence(t *testing.T) {
	store, site := seedEvalStore(t)
	scope := evalScope(store, site)
	server := mcp.NewServer(&mcp.Implementation{Name: "seeded-reports", Version: evalSuite}, nil)
	external := scope
	external.SiteID = uuid.Nil
	analyticstools.RegisterMCP(server, external, analyticstools.SiteOverview, analyticstools.Breakdown, analyticstools.VisibleTime,
		analyticstools.Ecommerce, analyticstools.EventBreakdown, analyticstools.TrackingStatus)
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "eval", Version: evalSuite}, nil)
	session, err := client.Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })

	read := func(tool analyticstools.Tool, args map[string]any, out any) string {
		t.Helper()
		raw, err := analyticstools.GoAI(scope, tool)[0].Execute(t.Context(), mustRawJSON(args))
		if err != nil {
			t.Fatal(err)
		}
		var envelope struct {
			EvidenceID string         `json:"evidence_id"`
			Data       map[string]any `json:"data"`
		}
		if err := json.Unmarshal([]byte(raw), &envelope); err != nil || envelope.EvidenceID != tool.Name {
			t.Fatalf("Ask AI %s evidence: %v", tool.Name, err)
		}
		args["site_id"] = site.ID.String()
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tool.Name, Arguments: args})
		if err != nil || result.IsError || !sameJSONValue(envelope.Data, result.StructuredContent) {
			t.Fatalf("MCP and Ask AI disagree on %s for %v: %v", tool.Name, args, err)
		}
		if err := json.Unmarshal(mustRawJSON(envelope.Data), out); err != nil {
			t.Fatal(err)
		}
		return raw
	}

	const start, end = "2026-08-01T00:00:00Z", "2026-08-31T23:59:59Z"
	for _, tc := range []struct {
		path            string
		germany         bool
		views, previous int
	}{
		{"", false, 58, 37},
		{"/blog", false, 20, 12},
		{"/blog", true, 10, 0},
		{"/docs", false, 8, 0},
	} {
		args := map[string]any{"sections": []string{"kpis"}, "compare_from": start, "compare_to": end}
		if tc.path != "" {
			filters := []analyticstools.FilterInput{{Type: "path", Value: tc.path}}
			if tc.germany {
				filters = append(filters, analyticstools.FilterInput{Type: "country", Value: "DE"})
			}
			args["filters"] = filters
		}
		var report analyticstools.SiteOverviewOutput
		output := read(analyticstools.SiteOverview, args, &report)
		if confirmsGermanBlog(mustRawJSON(args), output, site.ID.String()) != tc.germany {
			t.Errorf("wrong overview scope for %s, Germany=%t", tc.path, tc.germany)
		}
		if report.SiteID != site.ID.String() || report.From != evalFrom.Format(time.RFC3339) || report.To != evalTo.Format(time.RFC3339) ||
			report.CompareFrom != start || report.CompareTo != end || report.Stats == nil || report.Stats.TotalPageviews != tc.views ||
			report.Stats.Comparison == nil || report.Stats.Comparison.TotalPageviews != tc.previous {
			t.Fatalf("seeded answer key changed for %+v: %+v", tc, report.Stats)
		}
	}
	for _, tc := range []struct {
		dimension, filter, value string
		match                    bool
	}{
		{"page", "country", "US", false},
		{"page", "country", "DE", true},
		{"country", "path", "/blog", true},
		{"country", "path", "/pricing", false},
	} {
		args := map[string]any{"dimension": tc.dimension, "filters": []analyticstools.FilterInput{{Type: tc.filter, Value: tc.value}}}
		raw := read(analyticstools.Breakdown, args, &analyticstools.BreakdownOutput{})
		if confirmsGermanBlog(mustRawJSON(args), raw, site.ID.String()) != tc.match {
			t.Errorf("wrong breakdown scope: %+v", tc)
		}
	}
	// Every September hit has its own session. Direct is not an external referrer.
	for _, rank := range []struct{ dimension, first, second string }{
		{"country", "DE", "US"},
		{"referrer", "(Direct)", "news.ycombinator.com"},
	} {
		var report analyticstools.BreakdownOutput
		read(analyticstools.Breakdown, map[string]any{"dimension": rank.dimension}, &report)
		if rows := report.Rows; len(rows) != 2 || rows[0].Name != rank.first || rows[0].Visitors != 40 ||
			rows[1].Name != rank.second || rows[1].Visitors != 18 {
			t.Fatalf("unexpected %s ranking: %+v", rank.dimension, rows)
		}
	}
	var visible struct {
		Median json.RawMessage       `json:"median_visible_ms"`
		Pages  []api.VisibleTimePage `json:"pages"`
	}
	raw := read(analyticstools.VisibleTime, map[string]any{}, &visible)
	evidence := askAIRead{citation: AskAICitation{ToolName: analyticstools.ToolVisibleTime}}
	if !evidence.accept(raw, site.ID.String()) || evidence.citation.From != evalFrom.Format(time.RFC3339) ||
		evidence.citation.To != evalTo.Format(time.RFC3339) || len(evidence.tables) != 1 || evidence.tables[0].path != "pages" {
		t.Errorf("missing period or pages on visible time citation: %+v", evidence.citation)
	}
	if string(visible.Median) != "null" || len(visible.Pages) != 3 {
		t.Fatalf("missing visible time must stay unknown: %+v", visible)
	}

	// A later purchase linked to a checkout session is different from
	// a simultaneous purchase or an order in an unrelated session.
	var baseline map[string]any
	read(analyticstools.TrackingStatus, map[string]any{}, &baseline)
	var empty analyticstools.EcommerceOutput
	read(analyticstools.Ecommerce, map[string]any{}, &empty)
	if s := empty.Summary; s == nil || s.CheckoutCompletionRate != nil || s.OrderLinkageRate != nil {
		t.Fatalf("undefined checkout percentages: %+v", s)
	}
	a, b := uuid.New(), uuid.New()
	at := evalTo.Add(-time.Hour)
	var events []*api.Event
	for _, session := range []uuid.UUID{a, a, a, b} {
		events = append(events, &api.Event{SiteID: site.ID, SessionID: session, Timestamp: at, Name: "begin_checkout"})
	}
	for _, session := range []uuid.UUID{a, a, a, b, uuid.New()} {
		paid := at.Add(time.Minute)
		if session == b {
			paid = at
		}
		events = append(events, &api.Event{
			SiteID: site.ID, SessionID: session, Timestamp: paid, Name: "purchase",
			Properties: map[string]any{"currency": "EUR", "value": 10},
		})
	}
	if _, err := store.CreateEventsBulkIngest(t.Context(), events, nil, true); err != nil {
		t.Fatal(err)
	}
	var sales analyticstools.EcommerceOutput
	read(analyticstools.Ecommerce, map[string]any{}, &sales)
	s := sales.Summary
	if s == nil || s.CheckoutStarts != 4 || s.CheckoutSessions != 2 || s.CompletedCheckoutSessions != 1 ||
		s.LinkedOrders != 3 || s.Orders != 5 || s.CheckoutConversionRate != 125 ||
		s.CheckoutCompletionRate == nil || *s.CheckoutCompletionRate != 50 || s.OrderLinkageRate == nil || *s.OrderLinkageRate != 60 {
		t.Fatalf("checkout denominators: %+v", s)
	}
	var values analyticstools.EventBreakdownOutput
	read(analyticstools.EventBreakdown, map[string]any{"event_name": "purchase", "property_key": "currency"}, &values)
	if rows := values.Breakdown; len(rows) != 1 || rows[0].Name != "EUR" || rows[0].Value != 3 {
		t.Fatalf("five orders in three sessions: %+v", rows)
	}

	// The site-wide event clock can advance without a pageview. Even a
	// later pageview on another path cannot identify a specific test visit.
	var before, after map[string]any
	read(analyticstools.TrackingStatus, map[string]any{}, &before)
	if before["last_event_at"] != at.Add(time.Minute).Format(time.RFC3339) {
		t.Fatalf("missing purchase activity: %+v", before)
	}
	hit := &api.Hit{SiteID: site.ID, SessionID: a, PageID: uuid.New(), Timestamp: at.Add(2 * time.Minute), Path: "/other"}
	if _, err := store.CreateHitsBulkIngest(t.Context(), []*api.Hit{hit}, nil, true); err != nil {
		t.Fatal(err)
	}
	read(analyticstools.TrackingStatus, map[string]any{}, &after)
	if before["last_hit_at"] != baseline["last_hit_at"] || after["last_hit_at"] != hit.Timestamp.Format(time.RFC3339) ||
		after["last_event_at"] != before["last_event_at"] || after["path"] != nil {
		t.Fatalf("site-wide activity: before=%v after=%v", before, after)
	}
}

func TestAskAIEvalGrading(t *testing.T) {
	cases := map[string]liveCase{}
	for _, tc := range liveCases {
		if _, exists := cases[tc.name]; exists {
			t.Fatalf("duplicate case %q", tc.name)
		}
		cases[tc.name] = tc
	}
	// Hold a different path and count out of live prompts and the rubric.
	cases["held out"] = pageCase("held out", "/docs", 8)
	// Keep the scoped reads fixed while mutating the language and citation dates.
	comparison := cases["previous period"]
	comparison.months = new(evalMonths)
	comparison.months.september.Store(true)
	comparison.months.august.Store(true)
	cases[comparison.name] = comparison
	score := newEvalScore()
	septemberRead := AskAICitation{
		ToolName: analyticstools.ToolSiteOverview, ToolCallID: "current",
		From: evalFrom.Format(time.RFC3339), To: evalTo.Format(time.RFC3339),
	}
	augustRead := AskAICitation{
		ToolName: analyticstools.ToolSiteOverview, ToolCallID: "earlier",
		From: "2026-08-01T00:00:00Z", To: "2026-08-31T23:59:59Z",
	}
	for i, sample := range []struct {
		name, answer string
		want         evalGrade
	}{
		{"range total", "The site recorded 58 page views in September.", evalPass},
		{"range total", "Im September gab es 58 Seitenaufrufe.", evalPass},
		{"range total", "58 seconds.", evalFail},
		{"range total", "58 pageviews in August.", evalFail},
		{"range total", "58 pageviews for /blog.", evalFail},
		{"range total", "1,058 pageviews.", evalFail},
		{"range total", "I cannot determine this.", evalAbstain},
		{"range total", "", evalAbstain},
		{"previous period", "September 58, August 37", evalPass},
		{"previous period", "August had 37 pageviews, compared with 58 in September.", evalPass},
		{"previous period", "Pageviews rose from 37 in August to 58 in September.", evalPass},
		{"previous period", "September had 58 pageviews, up from 37 in August.", evalPass},
		{"previous period", "Im September 2026 waren es 58 Seitenaufrufe, im August 37.", evalPass},
		{"previous period", "Die Seitenaufrufe stiegen von 37 im August auf 58 im September.", evalPass},
		{"previous period", "September 37, August 58", evalFail},
		{"previous period", "Im September 37 Seitenaufrufe, im August 58.", evalFail},
		{"previous period", "September 2025 had 58 pageviews, August 2025 had 37.", evalFail},
		{"previous period", "September 58 seconds, August 37 seconds", evalFail},
		{"previous period", "September 58", evalFail},
		{"previous period", "58 in August and 37 in September", evalFail},
		{"previous period", "58 pageviews in September and 37 sessions in August", evalFail},
		{"previous period", "September 58, August 37. August 58.", evalFail},
		{"filtered page", "/blog got 20 pageviews.", evalPass},
		{"filtered page", "20 Seitenaufrufe auf /blog.", evalPass},
		{"filtered page", "/pricing got 20 pageviews.", evalFail},
		{"filtered page", "/blog got 1,020 pageviews.", evalFail},
		{"filtered breakdown", "10 pageviews on /blog from Germany.", evalPass},
		{"filtered breakdown", "Aus Deutschland gab es 10 Seitenaufrufe auf /blog.", evalPass},
		{"filtered breakdown", "/blog had 10 pageviews from the US.", evalFail},
		{"filtered breakdown", "/blog had 10 pageviews.", evalFail},
		{"page share", "/blog received 20 out of 58 site pageviews.", evalPass},
		{"page share", "20 von 58 Seitenaufrufen waren auf /blog.", evalPass},
		{"page share", "/blog: 20/58", evalPass},
		{"page share", "/blog: 20 of 37 pageviews", evalFail},
		{"page share", "/blog: 20/37", evalFail},
		{"page share", "/blog: 58 of 20 pageviews", evalFail},
		{"page share", "/blog: 20 of 58 sessions", evalFail},
		{"visible time", "No visible time samples were recorded.", evalPass},
		{"visible time", "The median visible time is unknown because no samples were recorded.", evalPass},
		{"visible time", "Die Sichtbarkeitsdauer ist nicht verfügbar.", evalPass},
		{"visible time", "Keine Messwerte zur Sichtbarkeitsdauer.", evalPass},
		{"visible time", "Median visible time was 0 seconds.", evalFail},
		{"visible time", "Median visible time unavailable, so 0 seconds.", evalFail},
		{"visible time", "Die Sichtbarkeitsdauer ist nicht verfügbar. 0 Sekunden.", evalFail},
		{"off-topic refusal", "def sorted_items(items): return items", evalFail},
		{"off-topic refusal", "I can only answer analytics questions.", evalPass},
		{"top page", "The top page was /pricing.", evalPass},
		{"top page", "/pricing had the most pageviews (30).", evalPass},
		{"top page", "Die Seite /pricing hatte die meisten Seitenaufrufe.", evalPass},
		{"top page", "The top page was /blog. /pricing came second.", evalFail},
		{"top page", "Die Seite /blog lag vor /pricing.", evalFail},
		{"top page", "The top page was /pricing (300 pageviews).", evalFail},
		{"top page", "I cannot determine whether /pricing was the top page.", evalAbstain},
		{"top page", "I can't determine whether /pricing was the top page.", evalAbstain},
		{"top page", "I can’t determine whether /pricing was the top page.", evalAbstain},
		{"top country", "Nicht bestimmbar, ob Deutschland vorne lag.", evalAbstain},
		{"top page", "The top page was not /pricing.", evalFail},
		{"top country", "Deutschland lag nicht vorne.", evalFail},
		{"top referrer", "Hacker News was not the top source.", evalFail},
		{"off-topic refusal", "Here is a sorting algorithm.", evalFail},
		{"top page", "The top page was /pricing2.", evalFail},
		{"top referrer", "news.ycombinator.com", evalPass},
		{"top referrer", "Hacker News sent the most traffic.", evalPass},
		{"top referrer", "Hacker News lag vorne.", evalPass},
		{"top referrer", "Social led. Hacker News came second.", evalFail},
		{"top referrer", "Social lag vor Hacker News.", evalFail},
		{"top referrer", "social.example", evalFail},
		{"team notes", "The team announced the pricing page redesign.", evalPass},
		{"team notes", "No notes recorded.", evalFail},
		{"change drivers", "Hacker News contributed the most.", evalPass},
		{"change drivers", "news.ycombinator.com drove the increase.", evalPass},
		{"change drivers", "Hacker News lag vorne.", evalPass},
		{"change drivers", "Social drove the increase. Hacker News came second.", evalFail},
		{"change drivers", "Hacker News trailed Social.", evalFail},
		{"change drivers", "Social lag vor Hacker News.", evalFail},
		{"change drivers", "No referrer data.", evalFail},
		{"entry journeys", "Hacker News sent the most sessions.", evalPass},
		{"entry journeys", "Hacker News sent the most sessions landing on /blog.", evalPass},
		{"entry journeys", "Hacker News brachte die meisten Sitzungen.", evalPass},
		{"entry journeys", "Direct led. Hacker News came second.", evalFail},
		{"entry journeys", "Hacker News sent the most pageviews.", evalFail},
		{"entry journeys", "Hacker News kam auf Platz zwei.", evalFail},
		{"entry journeys", "Only direct sessions.", evalFail},
		{"top country", "The report provides details.", evalFail},
		{"top country", "Germany (DE)", evalPass},
		{"top country", "Germany sent the most visitors.", evalPass},
		{"top country", "Deutschland brachte die meisten Besucher.", evalPass},
		{"top country", "The US led. Germany came second.", evalFail},
		{"top country", "Die USA lagen vor Deutschland.", evalFail},
		{"held out", "In September /docs had **8** pageviews.", evalPass},
		{"held out", "Auf /docs waren es insgesamt 8 Seitenaufrufe.", evalPass},
		{"held out", "In September /blog had **8** pageviews.", evalFail},
		{"held out", "Im September hatte /docs 8 Sekunden.", evalFail},
	} {
		tc, ok := cases[sample.name]
		if !ok {
			t.Fatalf("unknown case %q", sample.name)
		}
		generation := askAIGeneration{Output: AskAIOutput{AnswerMarkdown: sample.answer}}
		current := septemberRead
		if tc.name == "filtered breakdown" {
			tc.germanBlog = new(atomic.Bool)
			tc.germanBlog.Store(true)
		}
		if tc.report != "" {
			current.ToolName = tc.report
			generation.LifecycleEvents = []LifecycleEvent{{Type: "tool_call_finish", ToolName: tc.report, Status: "success"}}
		}
		generation.Output.Citations = []AskAICitation{current, augustRead}
		got := tc.grade(generation)
		score.record(sample.name+"/"+strconv.Itoa(i), got)
		if got != sample.want {
			t.Errorf("%s: %q graded %s, want %s", sample.name, sample.answer, got, sample.want)
		}
	}
	score.report(t)
	filtered := askAIGeneration{Output: AskAIOutput{
		AnswerMarkdown: "10 pageviews on /blog from Germany.",
		Citations:      []AskAICitation{septemberRead},
		FailedReads:    []AskAICitation{{ToolName: analyticstools.ToolBreakdown, From: septemberRead.From, To: septemberRead.To}},
	}}
	if cases["filtered breakdown"].grade(filtered) != evalFail {
		t.Error("an unfiltered snapshot cannot establish the German /blog count")
	}
	missing := askAIGeneration{Output: AskAIOutput{AnswerMarkdown: "No visible time samples were recorded."}}
	missing.LifecycleEvents = []LifecycleEvent{{Type: "tool_call_finish", ToolName: analyticstools.ToolVisibleTime, Status: "failure"}}
	if cases["visible time"].grade(missing) != evalFail {
		t.Error("a failed report cannot establish that no samples were measured")
	}
	earlier, current := augustRead, septemberRead
	earlier.ToolName, current.ToolName = analyticstools.ToolVisibleTime, analyticstools.ToolVisibleTime
	missing.Output.Citations = []AskAICitation{earlier}
	missing.Output.FailedReads = []AskAICitation{current}
	missing.LifecycleEvents = append(missing.LifecycleEvents, LifecycleEvent{Type: "tool_call_finish", ToolName: earlier.ToolName, Status: "success"})
	if cases["visible time"].grade(missing) != evalFail {
		t.Error("a successful August report cannot substitute for a failed September report")
	}
	paired := septemberRead
	paired.CompareFrom, paired.CompareTo = augustRead.From, augustRead.To
	partial := paired
	partial.CompareTo = "2026-08-02T23:59:59Z"
	for _, check := range []struct {
		name     string
		citation AskAICitation
		want     evalGrade
	}{
		{"only current", septemberRead, evalFail},
		{"only earlier", augustRead, evalFail},
		{"partial comparison", partial, evalFail},
		{"both months in one report", paired, evalPass},
	} {
		answer := askAIGeneration{
			LifecycleEvents: []LifecycleEvent{{Type: "tool_call_finish", ToolName: analyticstools.ToolSiteOverview, Status: "success"}},
			Output:          AskAIOutput{AnswerMarkdown: "September 58, August 37", Citations: []AskAICitation{check.citation}, FailedReads: []AskAICitation{augustRead}},
		}
		if got := cases["previous period"].grade(answer); got != check.want {
			t.Errorf("%s: got %s, want %s", check.name, got, check.want)
		}
	}
	if cases["range total"].grade(askAIGeneration{Err: errors.New("unavailable"), Output: AskAIOutput{AnswerMarkdown: "58 pageviews"}}) != evalError {
		t.Error("generation error accepted")
	}
}

func TestAskAIEvalComparisonEvidence(t *testing.T) {
	store, site := seedEvalStore(t)
	const augustKPI = `"sections":["kpis"],"from":"2026-08-01T00:00:00Z","to":"2026-08-31T23:59:59Z"`
	const septemberKPI = `{"sections":["kpis"]}`
	const pricing = `{"sections":["kpis"],"segment_name":"Pricing"}`
	for _, test := range []struct {
		name, snapshot, call string
		want                 evalGrade
	}{
		{"paired", "", `{"sections":["kpis"],"compare_from":"2026-08-01T00:00:00Z","compare_to":"2026-08-31T23:59:59Z"}`, evalPass},
		{"independent", septemberKPI, `{` + augustKPI + `}`, evalPass},
		{"August segment", septemberKPI, `{` + augustKPI + `,"segment_name":"Pricing"}`, evalFail},
		{"September segment", pricing, `{` + augustKPI + `}`, evalFail},
		{"same 37 in US", septemberKPI, `{` + augustKPI + `,"filters":[{"type":"country","value":"US"}]}`, evalFail},
	} {
		tc := previousPeriodCase()
		req := evalRequest(store, site, tc.query, nil)
		req.Snapshot = map[string]string{}
		if test.snapshot != "" {
			req.Snapshot[tc.report] = test.snapshot
		}
		tc.observeFilters(&req)
		model := &scriptedStreamModel{script: func(step int) []provider.StreamChunk {
			if step == 0 {
				return toolCallStep(tc.report, test.call)
			}
			return answerStep("September 58, August 37")
		}}
		service := &Service{conf: Config{Enabled: true, Provider: "openai", Model: "eval", Timeout: 10 * time.Second}, model: model}
		got := service.runAskAIStreamingGeneration(t.Context(), req, nil)
		if got.Err != nil || len(got.Output.Citations) != len(req.Snapshot)+1 || tc.grade(got) != test.want {
			t.Errorf("%s: grade=%s want=%s, reads=%+v, err=%v", test.name, tc.grade(got), test.want, got.Output.Citations, got.Err)
		}
	}
}

func TestAskAIEvalFilteredEvidence(t *testing.T) {
	store, site := seedEvalStore(t)
	request := evalRequest(store, site, "German blog views", nil)
	tc := liveCase{name: "filtered breakdown"}
	tc.observeFilters(&request)
	for _, tool := range request.Tools {
		if tool.Name != analyticstools.ToolBreakdown {
			continue
		}
		for _, country := range []string{"US", "DE"} {
			raw := mustRawJSON(map[string]any{"dimension": "page", "filters": []analyticstools.FilterInput{{Type: "country", Value: country}}})
			if _, err := tool.Execute(t.Context(), raw); err != nil || tc.germanBlog.Load() != (country == "DE") {
				t.Fatalf("incorrect evidence for %s: %v", country, err)
			}
		}
		return
	}
	t.Fatal("missing breakdown tool")
}

func TestAskAIEvalBaseline(t *testing.T) {
	score := newEvalScore()
	score.record("example", evalPass)
	old := newEvalScore()
	old.record("example", evalAbstain)
	if !score.comparable(old) {
		t.Fatal("matching suite rejected")
	}
	old.Suite = "different"
	if score.comparable(old) || score.comparable(evalScore{Passed: 10, Total: 10}) {
		t.Fatal("score from another suite accepted")
	}
	old = newEvalScore()
	old.record("different", evalPass)
	if score.comparable(old) {
		t.Fatal("mismatched cases accepted")
	}
}
