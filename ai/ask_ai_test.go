package ai

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	goaisdk "github.com/zendev-sh/goai"
	"github.com/zendev-sh/goai/provider"

	"hitkeep/exportfmt"
	json "hitkeep/jsonapi"
)

func TestRunAskAIStreamingGenerationAnswersInPlainText(t *testing.T) {
	var streamed strings.Builder
	calls := 0
	service := &Service{
		conf: Config{Enabled: true, Provider: "openai", Model: "gpt-test", Timeout: time.Second},
		model: &fakeLanguageModel{
			id: "gpt-test",
			streamFn: func(_ context.Context, params provider.GenerateParams) (*provider.StreamResult, error) {
				calls++
				switch calls {
				case 1:
					// Text before an analytics call is draft, not the answer.
					return providerStreamFromChunks(
						provider.StreamChunk{Type: provider.ChunkText, Text: "Let me check. "},
						provider.StreamChunk{Type: provider.ChunkToolCall, ToolCallID: "c1", ToolName: "hitkeep_get_site_overview", ToolInput: `{}`},
						provider.StreamChunk{Type: provider.ChunkFinish, FinishReason: provider.FinishToolCalls},
					), nil
				case 2:
					return providerStreamFromChunks(
						provider.StreamChunk{Type: provider.ChunkText, Text: "**/pricing** led with 30 pageviews."},
						provider.StreamChunk{Type: provider.ChunkToolCall, ToolCallID: "c2", ToolName: "show_chart", ToolInput: `{"type":"table","title":"Pages","columns":["path","pageviews"],"rows":[["/pricing","30"]]}`},
						provider.StreamChunk{Type: provider.ChunkFinish, FinishReason: provider.FinishToolCalls},
					), nil
				}
				return providerStreamFromChunks(
					provider.StreamChunk{Type: provider.ChunkFinish, FinishReason: provider.FinishStop, Usage: provider.Usage{InputTokens: 6, OutputTokens: 4}},
				), nil
			},
		},
	}
	site := uuid.New()
	overview := goaisdk.NewTool("hitkeep_get_site_overview", "overview", func(context.Context, struct{}) (string, error) {
		return `{"evidence_id":"hitkeep_get_site_overview","data":{"site_id":"` + site.String() + `","from":"2026-09-01T00:00:00Z","to":"2026-09-30T00:00:00Z","stats":{"total_pageviews":58,"top_pages":[{"name":"/pricing","value":30}]}}}`, nil
	})

	generation := service.runAskAIStreamingGeneration(context.Background(), AskAIRequest{
		SiteID: site, Query: "Which page led?",
		From: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC),
		Tools:      []goaisdk.Tool{overview},
		Snapshot:   map[string]string{"hitkeep_get_site_overview": `{}`, "hitkeep_not_offered": `{}`},
		ToolTitles: map[string]string{"hitkeep_get_site_overview": "Site overview"},
	}, func(delta AskAIStreamDelta) error {
		streamed.WriteString(delta.TextDelta)
		return nil
	})

	if generation.Err != nil {
		t.Fatalf("generation failed: %v", generation.Err)
	}
	out := generation.Output
	if out.AnswerMarkdown != "**/pricing** led with 30 pageviews." {
		t.Fatalf("answer = %q, want only the final step", out.AnswerMarkdown)
	}
	if !strings.Contains(streamed.String(), "Let me check.") {
		t.Fatalf("draft text was not streamed: %q", streamed.String())
	}
	// Two successful reads of one report, never the output tool.
	if len(out.Citations) != 2 || out.Citations[0].ToolCallID == out.Citations[1].ToolCallID || out.Citations[1].Label != "Site overview" || out.Citations[1].From != "2026-09-01T00:00:00Z" {
		t.Fatalf("citations = %+v", out.Citations)
	}
	if len(out.Charts) != 1 || out.Charts[0].SourceID != out.Citations[0].ToolCallID || out.Charts[0].Rows[0]["pageviews"] != float64(30) || len(out.Actions) != 0 {
		t.Fatalf("charts = %+v, actions = %+v", out.Charts, out.Actions)
	}
}

func TestAskAIOutputToolsRejectInvalidInputAndCap(t *testing.T) {
	run := newAskAIRun(Config{}, AskAIRequest{SiteID: uuid.New(), Tools: []goaisdk.Tool{{Name: "example"}}}, nil, func() {})
	addChartRead(run, "example", "test", `[{"a":1}]`, nil)
	tools := run.outputTools()
	chart, action := tools[0], tools[1]

	if _, err := chart.Execute(context.Background(), []byte(`{"type":"pie","title":"Share","columns":[],"rows":[]}`)); err == nil {
		t.Fatal("unsupported chart type accepted")
	}
	if _, err := chart.Execute(context.Background(), []byte(`{"type":"table","title":"T","columns":["a","b"],"rows":[["1"]]}`)); err == nil {
		t.Fatal("ragged row accepted")
	}
	if _, err := action.Execute(context.Background(), []byte(`{"type":"navigate","label":"Open","target":"https://evil.example"}`)); err == nil {
		t.Fatal("off-dashboard navigation accepted")
	}
	for i := range askAIMaxCharts + 1 {
		_, err := chart.Execute(context.Background(), []byte(`{"type":"table","title":"T","columns":["a"],"rows":[["1"]]}`))
		if (err != nil) != (i == askAIMaxCharts) {
			t.Fatalf("chart %d: err = %v", i, err)
		}
	}
}

func TestAskAIChartColumnsAndPrecision(t *testing.T) {
	in := askAIChartInput{
		Type: "bar", Title: "Views", Columns: []string{"day", "views"}, XKey: "day",
		Series: []AskAIChartSeries{{Key: "views", Label: "Views"}}, Rows: [][]string{{"01", "4"}},
	}
	chart, err := in.chart()
	if err != nil || chart.Rows[0]["day"] != "01" || chart.Rows[0]["views"] != float64(4) {
		t.Fatalf("lost category or value: %+v, %v", chart, err)
	}
	for _, columns := range [][]string{{"day", "day"}, {"day", "other"}, {"other", "views"}} {
		in.Columns = columns
		if _, err := in.chart(); err == nil {
			t.Errorf("accepted invalid columns %v", columns)
		}
	}
	const views = "9007199254740993"
	in.Columns = []string{"day", "views"}
	in.Rows = [][]string{{"01", views}}
	if _, err := in.chart(); err == nil {
		t.Fatal("accepted an unsafe integer as a plotted value")
	}
	in.Rows = [][]string{{"01", ""}}
	if _, err := in.chart(); err == nil {
		t.Fatal("accepted an empty cell as a measured series value")
	}
	table := askAIChartInput{Type: "table", Title: "Imported views", Columns: []string{"views"}, Rows: [][]string{{views}}}
	if chart, err := table.chart(); err != nil || chart.Rows[0]["views"] != views {
		t.Fatalf("rounded exact counts: %+v, %v", chart, err)
	}
}

func TestValidateAskAIAction(t *testing.T) {
	siteID := uuid.New()
	for target, want := range map[string]string{
		"/dashboard":                         "/dashboard",
		"/ai-agents":                         "/ai-agents",
		"/ai-visibility":                     "/ai-visibility", // the dashboard redirects it to /ai-agents
		"https://example.com/phish":          "",
		"/dashboard?raw=Traffic%20increased": "",
		"/events#latest":                     "",
		"/ai-agents/unknown-tab":             "",
		"/ai-agents-secret":                  "",
	} {
		action, err := validateAskAIAction(AskAIAction{Type: "navigate", Label: "Open", Target: target}, siteID)
		if (err == nil) != (want != "") || (err == nil && action.Target != want) {
			t.Errorf("navigate %q = %q, %v; want %q", target, action.Target, err, want)
		}
	}
	for _, route := range []string{"/import-export/import", "/import-export/export", "/import-export/migration", "/import-export/activity", "/broken-links", "/ai-chatbots"} {
		if normalizeDashboardRoute(route) != route || normalizeDashboardRouteContext(route+"?job=private") != route || normalizeDashboardRoute(route+"?job=private") != "" {
			t.Errorf("wrong navigation rules for %s", route)
		}
	}
	for _, format := range exportfmt.SupportedFormats() {
		action, err := validateAskAIAction(AskAIAction{Type: "download_export", Label: "Export", Target: "ignored", Format: format}, siteID)
		if err != nil || action.Target != "/api/sites/"+siteID.String()+"/takeout?format="+format {
			t.Fatalf("export = %+v, %v", action, err)
		}
	}
	for _, format := range []string{"csv&from=anything", "xml", "duckdb", "hitkeep.zip"} {
		if _, err := validateAskAIAction(AskAIAction{Type: "download_export", Label: "Export", Format: format}, siteID); err == nil {
			t.Fatalf("unexpected export action for %q", format)
		}
	}
}

func TestAskAIMessagesReplayHistoryAsTurns(t *testing.T) {
	req := AskAIRequest{
		Query: "And last month?",
		Tools: []goaisdk.Tool{{Name: "hitkeep_get_site_overview"}},
		History: []AskAIMessage{
			{Role: "assistant", Content: "Welcome."},
			{Role: "user", Content: "How is traffic?"},
			{Role: "assistant", Content: "Traffic is stable."},
		},
	}
	messages, err := askAIMessages(req, `{"evidence_id":"hitkeep_get_site_overview"}`)
	if err != nil {
		t.Fatal(err)
	}
	roles := make([]provider.Role, 0, len(messages))
	for _, message := range messages {
		roles = append(roles, message.Role)
	}
	// The leading assistant turn is dropped: providers expect a user turn first.
	want := []provider.Role{provider.RoleUser, provider.RoleAssistant, provider.RoleUser}
	if len(roles) != len(want) || roles[0] != want[0] || roles[1] != want[1] || roles[2] != want[2] {
		t.Fatalf("roles = %v, want %v", roles, want)
	}
	last := messages[len(messages)-1].Content[0].Text
	if !strings.Contains(last, "Analytics already read") || strings.Contains(last, "tool_names") || strings.Contains(last, "How is traffic?") {
		t.Fatalf("missing snapshot or duplicate context: %q", last)
	}
	if audit := askAIAuditInput(req); len(audit.ToolNames) != 1 || len(audit.History) != 3 {
		t.Fatal("audit hash must include tools and recent history")
	}
}

func TestPromptCachingOnlyForProvidersWithCacheMarkers(t *testing.T) {
	for providerName, want := range map[string]int{"anthropic": 1, "Bedrock": 1, "openai": 0, "cohere": 0, "openai-compatible": 0} {
		if got := len(promptCachingOptions(Config{Provider: providerName})); got != want {
			t.Errorf("%s: %d caching options, want %d", providerName, got, want)
		}
	}
}

func TestAskAIAnswerIsTextAfterTheLastAnalyticsCall(t *testing.T) {
	run := newAskAIRun(Config{}, AskAIRequest{Tools: []goaisdk.Tool{{Name: "hitkeep_get_site_overview"}}}, nil, func() {})
	answer := run.answer([]goaisdk.StepResult{
		{Text: "Let me look.", ToolCalls: []provider.ToolCall{{Name: "hitkeep_get_site_overview"}}},
		{Text: "Traffic rose 57%.", ToolCalls: []provider.ToolCall{{Name: "suggest_action"}}},
		{Text: "Use the button to open the dashboard."},
	})
	if answer != "Traffic rose 57%.\n\nUse the button to open the dashboard." {
		t.Fatalf("answer = %q", answer)
	}
}

func addChartRead(run *askAIRun, name, id, rows string, err error) {
	run.onToolCallStart(goaisdk.ToolCallStartInfo{ToolName: name, ToolCallID: id})
	output := `{"evidence_id":"` + name + `","data":{"site_id":"` + run.req.SiteID.String() + `","from":"2026-03-01","to":"2026-03-02","rows":` + rows + `}}`
	run.onToolCall(goaisdk.ToolCallInfo{ToolName: name, ToolCallID: id, Output: output, Error: err})
}

func TestAskAIRepeatsReadsOnlyInResponse(t *testing.T) {
	const name = "hitkeep_get_breakdown"
	req := AskAIRequest{SiteID: uuid.New(), Tools: []goaisdk.Tool{{Name: name}}}
	run := newAskAIRun(Config{}, req, nil, func() {})
	addChartRead(run, name, "failed", "", context.DeadlineExceeded)
	addChartRead(run, name, "one", `[{"name":"a","pageviews":1}]`, nil)
	addChartRead(run, name, "two", `[{"name":"b","pageviews":2}]`, nil)
	result := run.finish("Two reads", provider.Usage{})
	if len(result.Output.Citations) != 2 || len(result.Output.FailedReads) != 1 || result.Output.Citations[0].ToolCallID == result.Output.Citations[1].ToolCallID {
		t.Fatal("each read needs an independent outcome in the response")
	}
	record := (runLedger{}).askAIRunRecord(uuid.New(), req, &result.Output, result.EvidenceIDs, "success", "", 0, result.Usage, result.LifecycleEvents)
	var summary struct {
		Citations []struct {
			ID string `json:"tool_call_id"`
		} `json:"citations"`
	}
	if err := json.Unmarshal([]byte(record.OutputJSON), &summary); err != nil {
		t.Fatal(err)
	}
	if len(summary.Citations) != 1 || summary.Citations[0].ID != name || len(record.EvidenceIDs) != 1 || record.EvidenceIDs[0] != name {
		t.Fatal("the ledger should still retain one citation per successful tool")
	}
}

func TestAskAIChartRequiresOneSuccessfulRead(t *testing.T) {
	const name = "hitkeep_get_breakdown"
	var progress []AskAIStreamDelta
	run := newAskAIRun(Config{}, AskAIRequest{SiteID: uuid.New(), Tools: []goaisdk.Tool{{Name: name}}}, func(delta AskAIStreamDelta) error { progress = append(progress, delta); return nil }, func() {})
	addChartRead(run, name, "provider-secret-1", `[{"name":"/one","pageviews":30,"visitors":12},{"name":"/two","pageviews":7,"visitors":0}]`, nil)
	addChartRead(run, name, "provider-secret-2", `[{"name":"/private","pageviews":58}]`, context.DeadlineExceeded)
	if len(progress) != 4 || progress[0].ToolCallID != progress[1].ToolCallID || progress[2].ToolCallID != progress[3].ToolCallID || progress[0].ToolCallID == progress[2].ToolCallID || progress[3].Status != "tool_call_failed" || progress[3].MessageKey != "askAi.progress.readFailed" {
		t.Fatal("a failed read must finish only its own progress item")
	}
	chart := run.outputTools()[0]
	for _, tc := range []struct {
		values string
		valid  bool
	}{
		{`[["/one","30"],["/two","7"]]`, true},
		{`[["/one","31"]]`, false},
		{`[["/other","30"]]`, false},
		{`[["/one","7"],["/two","30"]]`, false},
		{`[["/one","30"],["/one","30"]]`, false},
		{`[["/private","58"]]`, false},
	} {
		_, err := chart.Execute(t.Context(), []byte(`{"type":"table","title":"Pages","columns":["name","pageviews"],"rows":`+tc.values+`}`))
		if (err == nil) != tc.valid {
			t.Errorf("row check %s: %v", tc.values, err)
		}
	}
	ratio := `{"type":"bar","title":"Pageviews per visitor","columns":["name","pageviews_per_visitor"],"x_key":"name","series":[{"key":"pageviews_per_visitor","label":"Pages"}],"rows":[["/one","2.50"]]}`
	if _, err := chart.Execute(t.Context(), []byte(ratio)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(ratio, "2.50", "2.55", 1), strings.Replace(ratio, "/one", "/two", 1)} {
		if _, err := chart.Execute(t.Context(), []byte(bad)); err == nil {
			t.Fatal("unsupported calculation accepted")
		}
	}
	result := run.finish("An answer.", provider.Usage{}).Output
	if len(result.Citations) != 1 || len(result.FailedReads) != 1 || len(result.Charts) != 2 || result.Charts[1].SourceID != result.Citations[0].ToolCallID || result.FailedReads[0].ToolCallID != progress[2].ToolCallID {
		t.Fatalf("unexpected reads or charts: %+v", result)
	}
	audit, err := json.Marshal(askAIOutputSummary(&result))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"provider-secret-", "2026-03-01", "/one", "/private", "deadline exceeded"} {
		if strings.Contains(string(audit), secret) {
			t.Fatal("read details persisted to audit metadata")
		}
	}
}

func TestAskAIChartCannotPlotNumericCategoryAsMeasure(t *testing.T) {
	const name = "hitkeep_get_breakdown"
	run := newAskAIRun(Config{}, AskAIRequest{SiteID: uuid.New(), Tools: []goaisdk.Tool{{Name: name}}}, nil, func() {})
	addChartRead(run, name, "campaigns", `[{"name":"2026","pageviews":30,"visitors":12}]`, nil)
	chart := run.outputTools()[0]
	for _, field := range []string{"name", " name "} {
		input := askAIChartInput{
			Type: "bar", Title: "Campaigns", Columns: []string{"pageviews", "name"}, XKey: "pageviews",
			Series: []AskAIChartSeries{{Key: field, Label: "Seconds"}}, Rows: [][]string{{"30", "2026"}},
		}
		if _, err := chart.Execute(t.Context(), mustRawJSON(input)); err == nil {
			t.Errorf("accepted campaign label %q as a measurement", field)
		}
	}
	input := askAIChartInput{
		Type: "bar", Title: "Campaigns", Columns: []string{"name", "pageviews"}, XKey: "name",
		Series: []AskAIChartSeries{{Key: "pageviews", Label: "Pageviews"}}, Rows: [][]string{{"2026", "30"}},
	}
	if _, err := chart.Execute(t.Context(), mustRawJSON(input)); err != nil {
		t.Fatalf("rejected numeric-looking category: %v", err)
	}
	input.Type, input.XKey, input.Series = "table", "", nil
	if _, err := chart.Execute(t.Context(), mustRawJSON(input)); err != nil {
		t.Fatal(err)
	}
	out := run.finish("Campaigns", provider.Usage{}).Output
	if len(out.Charts) != 2 {
		t.Fatalf("expected bar and table, got %d", len(out.Charts))
	}
	for _, view := range out.Charts {
		if row := view.Rows[0]; row["name"] != "2026" || row["pageviews"] != float64(30) {
			t.Errorf("%s changed the campaign or metric type: %#v", view.Type, row)
		}
	}
}

func TestAskAIChartKeepsEachPeriodAndItsLabelsTogether(t *testing.T) {
	run := newAskAIRun(Config{}, AskAIRequest{SiteID: uuid.New(), Tools: []goaisdk.Tool{{Name: "overview"}}}, nil, func() {})
	addChartRead(run, "overview", "first", `[{"time":"2026-03-01","pageviews":10},{"time":"2026-03-02","pageviews":50}]`, nil)
	addChartRead(run, "overview", "second", `[{"time":"2026-03-02","pageviews":45}]`, nil)
	chart := run.outputTools()[0]
	for _, rows := range []string{`[["2026-03-01","50"],["2026-03-02","10"]]`, `[["2026-03-01","10"],["2026-03-02","45"]]`} {
		if _, err := chart.Execute(t.Context(), []byte(`{"type":"table","title":"Trend","columns":["time","pageviews"],"rows":`+rows+`}`)); err == nil {
			t.Fatal("swapped or mixed read accepted")
		}
	}
}

func TestAskAIChartDisambiguatesReadsAndReportsOnlyValidAttemptDates(t *testing.T) {
	const name = "overview"
	site := uuid.New()
	run := newAskAIRun(Config{}, AskAIRequest{SiteID: site, Tools: []goaisdk.Tool{{Name: name}}}, nil, func() {})
	for _, month := range []string{"03", "04", "05"} {
		scope := `"from":"2026-` + month + `-01","to":"2026-` + month + `-02"`
		run.onToolCallStart(goaisdk.ToolCallStartInfo{ToolName: name, ToolCallID: month})
		info := goaisdk.ToolCallInfo{ToolName: name, ToolCallID: month, Input: []byte(`{` + scope + `,"filters":"private"}`)}
		info.Output = `{"evidence_id":"overview","data":{"site_id":"` + site.String() + `",` + scope + `,"rows":[{"name":"A","visitors":3}]}}`
		if month == "05" {
			info.Error = context.DeadlineExceeded
		}
		run.onToolCall(info)
	}
	chart := run.outputTools()[0]
	const table = `{"type":"table","title":"Trend","dataset":"rows","columns":["name","visitors"],"rows":[["A","3"]]`
	if _, err := chart.Execute(t.Context(), []byte(table+`}`)); err == nil {
		t.Fatal("accepted an ambiguous chart")
	}
	if _, err := chart.Execute(t.Context(), []byte(table+`,"source_from":"2026-04-01"}`)); err != nil {
		t.Fatal(err)
	}
	out := run.finish("April", provider.Usage{}).Output
	if len(out.Citations) != 2 || len(out.Charts) != 1 || out.Charts[0].SourceID != out.Citations[1].ToolCallID ||
		len(out.FailedReads) != 1 || out.FailedReads[0].From != "2026-05-01" || out.FailedReads[0].To != "2026-05-02" {
		t.Fatalf("misattributed report: %+v", out)
	}
	for _, data := range []string{`null`, `"private"`, `{"site_id":"another"}`, `{"from":true}`} {
		read := askAIRead{citation: AskAICitation{ToolName: name}}
		if read.accept(`{"evidence_id":"overview","data":`+data+`}`, site.String()) {
			t.Fatalf("accepted invalid scope %s", data)
		}
	}
}

func TestAskAIChartDoesNotGuessBetweenFilters(t *testing.T) {
	const name = "hitkeep_get_breakdown"
	site := uuid.New()
	run := newAskAIRun(Config{}, AskAIRequest{SiteID: site, Tools: []goaisdk.Tool{{Name: name}}}, nil, func() {})
	for i, input := range []string{
		`{"dimension":"page","filters":[{"type":"country","value":"US"}]}`,
		`{"dimension":"page","filters":[{"type":"country","value":"DE"}]}`,
		`{ "filters": [{ "value": "DE", "type": "country" }], "dimension": "page" }`,
	} {
		rows := `[{"name":"/blog","pageviews":10}]`
		if i > 0 {
			rows = `[{"name":"/pricing","pageviews":30},{"name":"/blog","pageviews":10}]`
		}
		id := uuid.NewString()
		run.onToolCallStart(goaisdk.ToolCallStartInfo{ToolName: name, ToolCallID: id})
		run.onToolCall(goaisdk.ToolCallInfo{ToolName: name, ToolCallID: id,
			Input:  []byte(input),
			Output: `{"evidence_id":"` + name + `","data":{"site_id":"` + site.String() + `","from":"2026-09-01","to":"2026-09-30","dimension":"page","rows":` + rows + `}}`,
		})
	}
	chart := run.outputTools()[0]
	const prefix = `{"type":"table","title":"Pages","dataset":"rows","source_from":"2026-09-01","columns":["name","pageviews"],"rows":`
	if _, err := chart.Execute(t.Context(), []byte(prefix+`[["/blog","10"]]}`)); err == nil {
		t.Error("picked a country from an identical date and total")
	}
	if _, err := chart.Execute(t.Context(), []byte(prefix+`[["/blog","10"],["/pricing","30"]]}`)); err != nil {
		t.Fatal(err)
	}
	out := run.finish("Pages", provider.Usage{}).Output
	if len(out.Charts) != 1 || out.Charts[0].SourceID != out.Citations[1].ToolCallID {
		t.Fatal("expected only the German report, even after an equivalent retry")
	}
}

func TestAskAICitationOnlyAnswer(t *testing.T) {
	const name = "hitkeep_get_breakdown"
	const marker = "[Source: " + name + "]"
	run := newAskAIRun(Config{}, AskAIRequest{SiteID: uuid.New(), Tools: []goaisdk.Tool{{Name: name}}}, nil, func() {})
	addChartRead(run, name, "first", `[{"pageviews":0}]`, nil)
	addChartRead(run, name, "second", `[{"pageviews":2}]`, nil)
	addChartRead(run, name, "third", "", context.DeadlineExceeded)

	for _, text := range []string{"", "   ", "---", "##", marker, "- " + marker, "> " + marker, "## " + marker,
		"**" + marker + "**", "### " + marker + " ###", "1. " + marker + "\n2. [source:" + name + ":2 ]", marker + " " + marker} {
		got := run.finish(text, provider.Usage{})
		if !errors.Is(got.Err, ErrInvalidOutput) || got.Output.AnswerMarkdown != "" {
			t.Errorf("accepted empty response %q", text)
		}
	}
	for _, text := range []string{"0 " + marker, "`" + marker + "`", "```\n" + marker + "\n```",
		"0", marker + "\n\n    " + marker, "[Source: unknown]", "[Source: " + name + ":3]", marker + "\n\n0 visits"} {
		got := run.finish(text, provider.Usage{})
		if got.Err != nil || got.Output.AnswerMarkdown != text {
			t.Errorf("changed visible answer %q: %v", text, got.Err)
		}
	}

	tools := run.outputTools()
	chart, action := tools[0], tools[1]
	if _, err := chart.Execute(t.Context(), []byte(`{"type":"table","title":"Views","columns":["pageviews"],"rows":[["0"]]}`)); err != nil {
		t.Fatal(err)
	}
	if got := run.finish(marker, provider.Usage{}); got.Err != nil || len(got.Output.Charts) != 1 {
		t.Fatal("lost a validated chart")
	}
	run.charts = nil
	if _, err := action.Execute(t.Context(), []byte(`{"type":"navigate","label":"Events","target":"/events"}`)); err != nil {
		t.Fatal(err)
	}
	if got := run.finish(marker, provider.Usage{}); got.Err != nil || len(got.Output.Actions) != 1 {
		t.Fatal("lost a validated action")
	}
	if !errors.Is(run.finish(" ", provider.Usage{}).Err, ErrInvalidOutput) {
		t.Fatal("blank provider text must still fail")
	}
}

func TestAskAICitationOnlyFailsBeforeRecordingSuccess(t *testing.T) {
	const tool = "hitkeep_get_site_overview"
	const marker = "[Source: " + tool + "]"
	overview := goaisdk.NewTool(tool, "overview", func(context.Context, struct{}) (string, error) {
		return `{"evidence_id":"hitkeep_get_site_overview","data":{}}`, nil
	})
	for _, mode := range []string{"direct", "stream"} {
		t.Run(mode, func(t *testing.T) {
			recorder := &recordingRecorder{}
			service := &Service{
				conf:     Config{Enabled: true, Provider: "openai", Model: "gpt-test", Timeout: 5 * time.Second},
				recorder: recorder,
				model: &fakeLanguageModel{id: "gpt-test", streamFn: func(context.Context, provider.GenerateParams) (*provider.StreamResult, error) {
					return providerStreamFromChunks(
						provider.StreamChunk{Type: provider.ChunkText, Text: "[Source: "},
						provider.StreamChunk{Type: provider.ChunkText, Text: tool + "]"},
						provider.StreamChunk{Type: provider.ChunkFinish, FinishReason: provider.FinishStop, Usage: provider.Usage{InputTokens: 6, OutputTokens: 4}},
					), nil
				}},
			}
			req := AskAIRequest{SiteID: uuid.New(), Query: "Visits?", Tools: []goaisdk.Tool{overview}, Snapshot: map[string]string{tool: "{}"}}
			var result AskAIResult
			var err error
			if mode == "direct" {
				result, err = service.GenerateAskAI(t.Context(), req)
			} else {
				var draft strings.Builder
				result, err = service.StreamAskAI(t.Context(), req, func(delta AskAIStreamDelta) error {
					draft.WriteString(delta.TextDelta)
					return nil
				})
				if draft.String() != marker {
					t.Fatalf("unexpected draft: %q", draft.String())
				}
			}
			record := requireOneRecordedRun(t, recorder)
			if !errors.Is(err, ErrInvalidOutput) || result.RunID == uuid.Nil || record.ID != result.RunID ||
				record.Status != "failure" || record.ErrorCategory != "invalid_output" || record.OutputJSON != "{}" ||
				result.Usage.TotalTokens != 10 || result.Output.AnswerMarkdown != "" {
				t.Fatalf("expected invalid output, failure audit and retained usage, got %v, %q, %+v", err, record.Status, result.Usage)
			}
		})
	}
}
