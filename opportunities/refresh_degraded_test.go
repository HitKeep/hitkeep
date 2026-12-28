package opportunities

import (
	"testing"
	"time"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/testutil/testdb"
)

func TestGenerateUnavailableReadsWithEmptyInbox(t *testing.T) {
	ctx := t.Context()
	shared, site, teamID, actorID := setupOpportunityServiceTestStore(t)
	analytics := testdb.Shared(t)
	requireNoError(t, analytics.Close(), "simulate unavailable analytics")
	events := fixtureDetectorContract("events")
	events.RequiredSignals = []OpportunitySignal{OpportunitySignalEvents}
	ai := &countingEchoOpportunityAI{}
	service := Service{Shared: shared, AI: ai, Catalog: NewDetectorCatalog(
		noOpportunityDetector{contract: events}, searchVisibilityOpportunityDefinition.Detector(),
	)}
	input := GenerateInput{TeamID: teamID, Site: site, Store: analytics, ActorID: actorID, Audit: &database.AuditEntryParams{
		ActorID: actorID, TeamID: teamID, Action: "opportunities.generated", TargetType: "site", TargetID: site.ID.String(),
	}}
	for _, actor := range []string{"user", "ai_scheduler"} {
		input.ActorType = actor
		if actor == "ai_scheduler" {
			input.Audit = nil
			input.SchedulerScope = SchedulerScope{TeamID: teamID, SiteID: site.ID}
		}
		alerts, run, status, err := service.Generate(ctx, input)
		if err == nil || err.Error() != "required opportunity signals unavailable" || status != "detector_failed" ||
			len(alerts) != 0 || run != nil || ai.calls != 0 {
			t.Fatalf("%s returned alerts=%d run=%v status=%q calls=%d err=%v", actor, len(alerts), run, status, ai.calls, err)
		}
	}
	entries, _, err := shared.ListInstanceAuditEntries(ctx, database.InstanceAuditFilter{Action: "opportunities.generated", Limit: 10})
	requireNoError(t, err, "read audit")
	if len(entries) != 1 || entries[0].Outcome != "degraded" || entries[0].Details != "signals=incomplete; ai_status=detector_failed" {
		t.Fatalf("expected one safe audit entry, got %#v", entries)
	}
}

func TestGenerateQuietDetectorAndUnmappedSearchDoNotFail(t *testing.T) {
	ctx := t.Context()
	shared, site, teamID, actorID := setupOpportunityServiceTestStore(t)
	analytics := testdb.Shared(t)
	requireNoError(t, analytics.Close(), "simulate unavailable analytics")
	input := GenerateInput{TeamID: teamID, Site: site, Store: analytics, ActorID: actorID}
	events := fixtureDetectorContract("events")
	events.RequiredSignals = []OpportunitySignal{OpportunitySignalEvents}
	quiet := noOpportunityDetector{contract: fixtureDetectorContract("quiet")}
	search := searchVisibilityOpportunityDefinition.Contract()
	search.OptionalSignals = []OpportunitySignal{OpportunitySignalEvents}
	for _, catalog := range []DetectorCatalog{
		NewDetectorCatalog(searchVisibilityOpportunityDefinition.Detector()),
		NewDetectorCatalog(noOpportunityDetector{contract: search}),
		NewDetectorCatalog(noOpportunityDetector{contract: events}, quiet),
	} {
		service := Service{Shared: shared, Catalog: catalog, AI: &countingEchoOpportunityAI{}}
		alerts, run, status, err := service.Generate(ctx, input)
		requireNoError(t, err, "quiet refresh")
		if status != "no_opportunities" || len(alerts) != 0 || run != nil {
			t.Fatalf("unexpected quiet refresh status=%q alerts=%d run=%v", status, len(alerts), run)
		}
	}
}

func TestGenerateUnavailableReadsRetainIncompleteObservation(t *testing.T) {
	ctx := t.Context()
	shared, site, teamID, actorID := setupOpportunityServiceTestStore(t)
	analytics := testdb.Shared(t)
	requireNoError(t, analytics.Close(), "simulate unavailable analytics")
	start := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	row := fixtureOpportunity(teamID, site.ID, "events")
	row.Status = "saved"
	row.Observation = &api.OpportunityObservation{State: api.OpportunityObserved, From: start, To: start.Add(24*time.Hour - time.Millisecond)}
	_, err := shared.UpsertOpportunities(ctx, []database.OpportunityInput{row})
	requireNoError(t, err, "seed measured opportunity")
	events := fixtureDetectorContract("events")
	events.RequiredSignals = []OpportunitySignal{OpportunitySignalEvents}
	service := Service{Shared: shared, Catalog: NewDetectorCatalog(noOpportunityDetector{contract: events})}
	alerts, run, _, err := service.Generate(ctx, GenerateInput{
		TeamID: teamID, Site: site, Store: analytics, ActorID: actorID,
		From: start.Add(24 * time.Hour), To: start.Add(48*time.Hour - time.Millisecond),
	})
	requireNoError(t, err, "refresh retained observation")
	saved, err := shared.GetOpportunity(ctx, site.ID, row.ID)
	requireNoError(t, err, "read retained observation")
	if len(alerts) != 0 || run != nil || saved == nil || saved.Status != row.Status || saved.ImpactValue != row.ImpactValue ||
		saved.Observation == nil || saved.Observation.State != api.OpportunityIncomplete ||
		saved.Observation.LastObserved == nil || !saved.Observation.LastObserved.From.Equal(start) {
		t.Fatalf("failed to retain the last measurement without alerting: %#v", saved)
	}
}
