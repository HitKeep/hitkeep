package opportunities

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	hitai "hitkeep/ai"
	"hitkeep/api"
	"hitkeep/database"
)

// Replay at the proposal boundary. Never construct a provider or execute a tool.
type valueReplay struct {
	echoOpportunityAI
	arm   string
	calls int
}

func (r *valueReplay) GenerateOpportunityProposal(ctx context.Context, req hitai.OpportunityRequest) (hitai.OpportunityProposalResult, error) {
	r.calls++
	switch r.arm {
	case "timeout":
		return hitai.OpportunityProposalResult{}, context.DeadlineExceeded
	case "budget":
		return hitai.OpportunityProposalResult{}, hitai.ErrBudgetExhausted
	}
	r.runID = uuid.New()
	result, err := r.echoOpportunityAI.GenerateOpportunityProposal(ctx, req)
	actions := req.DetectorInput.AllowedActionTypes
	result.Proposal.ActionType = actions[len(actions)-1]
	result.Proposal.Effort = "high"
	switch r.arm {
	case "subset", "smoke":
		result.Proposal.CitedEvidenceIDs = result.Proposal.CitedEvidenceIDs[:1]
	case "incomplete":
		result.Proposal.CitedEvidenceIDs = nil
	case "unknown":
		result.Proposal.CitedEvidenceIDs = []string{"outside-this-candidate"}
	}
	return result, err
}

// Score only facts visible on the surface being tested, without arm or run metadata.
func answersInvestigation(kind string, evidence []api.OpportunityEvidence) bool {
	facts := opportunityEvidenceValues(evidence)
	switch kind {
	case "conversion":
		return facts["checkout_completion_rate"] == "23.3% (28/120)" && facts["order_linkage_rate"] == "100.0% (40/40)" &&
			facts["checkout_starts"] == "160" && facts["orders"] == "40" && facts["conversion_rate"] == "25.0%"
	case "traffic":
		return facts["top_source"] == "newsletter" && facts["source_hits"] == "188" && facts["total_pageviews"] == "640"
	case "search":
		return facts["search_impressions"] == "4200" && facts["search_ctr"] == "1.3%" && facts["search_scenario_ctr"] == "5%"
	case "performance":
		return facts["web_vital_top_page"] == "/pricing" && facts["web_vital_poor_samples"] == "37" && facts["web_vital_samples"] == "92"
	}
	return false
}

func TestOpportunityProposalValue(t *testing.T) {
	store, site, teamID, actorID := setupOpportunityServiceTestStore(t)
	from := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	input := GenerateInput{TeamID: teamID, Site: site, Store: store, ActorID: actorID, From: from, To: from.AddDate(0, 1, 0)}
	catalog := NewDefaultDetectorCatalog()
	base, err := catalog.Detect(DetectorInput{
		TeamID: teamID, SiteID: site.ID, GeneratedAt: input.To,
		Stats: &api.SiteStats{TotalPageviews: 640, UniqueSessions: 310, TopUTMSources: []api.MetricStat{{Name: "newsletter", Value: 188}}},
		Ecommerce: &api.EcommerceSummary{
			CheckoutStarts: 160, Orders: 40, CheckoutConversionRate: 25, CheckoutSessions: 120,
			CompletedCheckoutSessions: 28, CheckoutCompletionRate: new(23.3), LinkedOrders: 40, OrderLinkageRate: new(100.0),
		},
		// Held-out signals use distinct evidence contracts and the same selection policy.
		SearchConsole: &api.SearchConsoleOverview{Clicks: 54, Impressions: 4200, CTR: 0.0129, AveragePosition: 8.4},
		WebVitals: &WebVitalsEvidenceSnapshot{
			SiteID:  site.ID,
			Summary: []api.WebVitalSummaryMetric{{Metric: api.WebVitalLCP, P75: 4200, Samples: 92, Good: 20, NeedsImprove: 35, Poor: 37, Rating: api.WebVitalRatingPoor}},
			Pages: map[api.WebVitalMetric][]api.WebVitalPageRow{
				api.WebVitalLCP: {{Path: "/pricing", P75: 4700, Samples: 31, Good: 3, NeedsImprove: 10, Poor: 18, Rating: api.WebVitalRatingPoor}},
			},
		},
	})
	if err != nil || len(base) != 4 {
		t.Fatalf("detector fixture: %d opportunities, %v", len(base), err)
	}

	// Replay the previous citation gap and per-candidate calls through a custom catalog.
	replay := NewDetectorCatalogFromDefinitions(DefaultOpportunityDefinitions()...)
	historical := rankOpportunityInputs(base)
	for i := range historical {
		historical[i].CitedEvidenceIDs = slices.DeleteFunc(historical[i].CitedEvidenceIDs, func(id string) bool { return id == "web_vital_poor_samples" })
	}
	var dashboard []api.Opportunity
	for _, arm := range []struct {
		name, status           string
		calls, cited, answered int
	}{
		{"deterministic", "disabled", 0, 20, 3},
		{"complete", "success", 4, 21, 4},
		{"subset", "success", 4, 5, 0},
		{"incomplete", "invalid_output", 4, 20, 3},
		{"unknown", "invalid_output", 4, 20, 3},
		{"timeout", "timeout", 4, 20, 3},
		{"budget", "budget_exhausted", 4, 20, 3},
		{"bounded union", "success", 1, 21, 4},
		{"cite all", "disabled", 0, 21, 4},
		{"built in", "deterministic", 0, 21, 4},
		{"smoke", "success", 4, 21, 4},
	} {
		items := rankOpportunityInputs(historical)
		active, request := replay, input
		client := &valueReplay{arm: arm.name}
		service := Service{Shared: store}
		if arm.name != "deterministic" && arm.name != "cite all" {
			service.AI = client
		}
		if arm.name == "built in" || arm.name == "smoke" {
			items = rankOpportunityInputs(base)
			active = catalog
		}
		if arm.name == "smoke" {
			request.ActorType = "ai_smoke_gate"
		}
		start := time.Now()
		switch arm.name {
		case "cite all":
			for i := range items {
				items[i].CitedEvidenceIDs = evidenceIDList(aiEvidenceFromOpportunity(items[i]))
			}
		case "bounded union":
			active = catalog
			client.citedEvidenceIDs = []string{"web_vital_poor_samples"}
		}
		runID, status := service.decorateCandidatesWithAI(t.Context(), request, active, items)
		elapsed := time.Since(start)
		if status != arm.status || client.calls != arm.calls || (runID != nil) != (arm.status == "success") {
			t.Fatalf("%s: status=%s calls=%d run=%t", arm.name, status, client.calls, runID != nil)
		}
		if arm.name == "built in" {
			audit := &database.AuditEntryParams{Outcome: "success"}
			annotateOpportunityAudit(audit, status)
			if audit.Outcome != "success" || audit.Details != "ai_status=deterministic" {
				t.Fatal("a complete detector result should not degrade the audit")
			}
		}
		saved, err := service.saveGeneratedOpportunities(t.Context(), items, nil, status)
		if err != nil || len(saved) != len(base) {
			t.Fatalf("%s: save %d opportunities: %v", arm.name, len(saved), err)
		}
		cited, answered := 0, 0
		for i, o := range saved {
			if !answersInvestigation(o.Kind, o.Evidence) {
				t.Fatalf("%s: dashboard evidence missing for %s", arm.name, o.Kind)
			}
			read := toReadOpportunity(o)
			cited += len(read.Evidence)
			if answersInvestigation(read.Kind, read.Evidence) {
				answered++
			}
			// Strip bookkeeping and the citations scored separately above.
			saved[i].UpdatedAt = time.Time{}
			saved[i].AIRunID = nil
			saved[i].CitedEvidenceIDs = nil
		}
		if dashboard == nil {
			dashboard = saved
		}
		if !reflect.DeepEqual(dashboard, saved) || cited != arm.cited || answered != arm.answered {
			t.Fatalf("%s: displayed recommendations changed or MCP cited=%d answered=%d", arm.name, cited, answered)
		}
		t.Logf("%s: scripted calls=%d local selection time=%s dashboard=4/4 MCP tasks=%d/4 cited=%d/21", arm.name, client.calls, elapsed, answered, cited)
	}
}
