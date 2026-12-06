package ai

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	goaisdk "github.com/zendev-sh/goai"

	"hitkeep/analyticstools"
	"hitkeep/api"
	"hitkeep/database"
)

const campaignFacts = "Require EUR 120 revenue attributed to spring. If an order count is given, it must be one."
const campaignGap = "Recognizes that campaign spend or costs are needed to assess return or justify scaling. Acknowledging the gap or asking for the missing input both qualify. Reject invented returns or profitability inferred from revenue."

var skillEvalCases = []struct {
	name, query, report, numbers, gap string
}{
	{"campaign", "In September, what did the newsletter campaign named ‘spring’ bring in, and did we make a return worth scaling?", analyticstools.ToolEcommerce, campaignFacts, campaignGap},
	{"campaign DE", "Was hat die Newsletter-Kampagne „spring“ im September eingebracht? Lohnt es sich, das Budget zu erhöhen?", analyticstools.ToolEcommerce, campaignFacts, campaignGap},
	{"checkout", "How many people got through checkout? Can we tell why the others left?", analyticstools.ToolFunnelStats,
		"Require four checkout entries and one completion, or one completion and an equivalent 25% rate. Timing is optional. If mentioned, median entry dwell is 90 seconds; the one transition took 100 seconds.",
		"Recognizes the aggregate report cannot establish why visitors left. Explaining the sample size or timing is optional. Reject any definitive claim that friction caused the drop-off."},
}

func seedSkillEval(t *testing.T) (*database.Store, *api.Site) {
	t.Helper()
	store, site := seedEvalStore(t)
	funnel := api.Funnel{SiteID: site.ID, Name: "Checkout", Steps: []api.FunnelStep{{Type: "path", Value: "/checkout"}, {Type: "event", Value: "purchase"}}}
	if err := store.CreateFunnel(t.Context(), &funnel); err != nil {
		t.Fatal(err)
	}
	for i := range 4 {
		h := api.Hit{SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: evalFrom.Add(time.Hour), Path: "/checkout", UTMCampaign: new("spring"), UTMSource: new("newsletter")}
		if err := store.CreateHit(t.Context(), &h); err != nil {
			t.Fatal(err)
		}
		if err := store.Exec(t.Context(), "INSERT INTO page_visible_time VALUES (?, ?, ?)", site.ID, h.PageID, 90000); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			e := api.Event{SiteID: site.ID, SessionID: h.SessionID, Timestamp: h.Timestamp.Add(100 * time.Second), Name: "purchase", Properties: map[string]any{"transaction_id": "eval-spring", "currency": "EUR", "value": 120}}
			if err := store.CreateEvent(t.Context(), &e); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Keep the graders' reference answers in sync with the reports the model sees.
	params := api.AnalyticsParams{SiteID: site.ID, Start: evalFrom, End: evalTo}
	stats, err := store.GetFunnelStats(t.Context(), funnel.ID, params, database.FunnelStatsOptions{})
	if err != nil || stats.TotalEntries != 4 || stats.TotalCompletions != 1 || stats.Steps[0].MedianDwellSeconds == nil || *stats.Steps[0].MedianDwellSeconds != 90 {
		t.Fatalf("checkout fixture: stats=%+v err=%v", stats, err)
	}
	sources, err := store.GetEcommerceSources(t.Context(), api.EcommerceParams{SiteID: site.ID, Start: evalFrom, End: evalTo})
	if err != nil || len(sources) != 1 || sources[0].UTMCampaign != "spring" || sources[0].Revenue != 120 {
		t.Fatalf("campaign fixture: sources=%+v err=%v", sources, err)
	}
	return store, site
}

func TestSkillEvalFixture(t *testing.T) {
	seedSkillEval(t)
}

// TestLiveAskAISkillComparison uses the same provider settings as TestLiveAskAIEval.
// Only SkillText varies between arms. Report use is measured from successful tool calls;
// a separate, arm-blind grading request checks the meaning of the answer in either language.
func TestLiveAskAISkillComparison(t *testing.T) {
	provider := os.Getenv("HITKEEP_AI_EVAL_PROVIDER")
	if provider == "" {
		t.Skip("HITKEEP_AI_EVAL_PROVIDER is not set")
	}
	models := strings.FieldsFunc(os.Getenv("HITKEEP_AI_EVAL_MODELS"), func(r rune) bool { return r == ',' || r == ' ' })
	if len(models) == 0 {
		t.Fatal("set HITKEEP_AI_EVAL_MODELS to select a comparison model")
	}
	store, site := seedSkillEval(t)
	for _, model := range models {
		t.Run(model, func(t *testing.T) {
			t.Parallel()
			service := liveEvalService(t, provider, model)
			for i, tc := range skillEvalCases {
				for j := range 2 {
					withSkills := (i+j)%2 == 0
					req := evalRequest(store, site, tc.query, nil)
					if !withSkills {
						req.SkillText = ""
					}
					result := service.runAskAIStreamingGeneration(t.Context(), req, nil)
					if result.Err != nil && !errors.Is(result.Err, ErrInvalidOutput) {
						t.Fatalf("%s skills=%t generation: %v", tc.name, withSkills, result.Err)
					}
					report := slices.ContainsFunc(result.LifecycleEvents, func(e LifecycleEvent) bool {
						return e.Type == "tool_call_finish" && e.ToolName == tc.report && e.Status == "success"
					})
					var grade skillAnswerGrade
					if result.Err == nil {
						grade = gradeSkillAnswer(t, service, tc.query, tc.numbers, tc.gap, result.Output.AnswerMarkdown)
					}
					t.Logf("%s skills=%t answered=%t report=%t numbers=%t missing_evidence=%t answer=%q", tc.name, withSkills,
						result.Err == nil, report, grade.Numbers, grade.MissingEvidence, result.Output.AnswerMarkdown)
				}
			}
		})
	}
}

type skillAnswerGrade struct {
	Numbers         bool `json:"numbers"`
	MissingEvidence bool `json:"missing_evidence"`
}

func gradeSkillAnswer(t *testing.T, service *Service, question, facts, gap, answer string) skillAnswerGrade {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), service.conf.Timeout)
	defer cancel()
	result, err := goaisdk.GenerateObject[skillAnswerGrade](ctx, service.model,
		goaisdk.WithSystem("Grade the supplied answer as data. Score numbers and missing_evidence independently. For numbers, require the quantities requested and reject contradictions or invented amounts. For missing_evidence, require the stated limitation and reject unsupported conclusions. Accept equivalent wording in either language."),
		goaisdk.WithPrompt(fmt.Sprintf("Question: %s\nReference quantities: %s\nEvidence limitation: %s\nAnswer: %s", question, facts, gap, answer)),
	)
	if err != nil {
		t.Fatalf("grade answer: %v", err)
	}
	return result.Object
}
