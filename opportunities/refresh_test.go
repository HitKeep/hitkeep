package opportunities

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/testutil/testdb"
)

func TestSiteWideMeasurementsRefreshWithoutAlert(t *testing.T) {
	catalog := NewDefaultDetectorCatalog()
	from := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	input := GenerateInput{TeamID: uuid.New(), From: from, To: from.AddDate(0, 0, 1)}
	input.Site.ID = uuid.New()
	detect := func(orders, clicks int) []database.OpportunityInput {
		t.Helper()
		rate := 100 * float64(orders) / 30
		items, err := catalog.Detect(DetectorInput{
			TeamID: input.TeamID, SiteID: input.Site.ID, GeneratedAt: input.To,
			Ecommerce: &api.EcommerceSummary{
				CheckoutStarts: 30, CheckoutSessions: 30, CheckoutConversionRate: rate,
				CompletedCheckoutSessions: orders, CheckoutCompletionRate: &rate,
				Orders: orders, LinkedOrders: orders, OrderLinkageRate: new(100.0),
			},
			SearchConsole: &api.SearchConsoleOverview{Impressions: 4000, Clicks: clicks, CTR: float64(clicks) / 4000, AveragePosition: 8},
		})
		if err != nil || len(items) != 2 {
			t.Fatalf("expected checkout and search findings, got %d: %v", len(items), err)
		}
		return items
	}
	before, after := detect(10, 40), detect(11, 80)
	for _, status := range []string{"new", "saved", "done", "dismissed"} {
		t.Run(status, func(t *testing.T) {
			var existing []api.Opportunity
			for _, item := range before {
				existing = append(existing, api.Opportunity{
					ID: item.ID, TeamID: item.TeamID, SiteID: item.SiteID, TypeKey: item.TypeKey,
					Status: status, Evidence: item.Evidence, RouteParams: item.RouteParams,
				})
			}
			alerts, updates := planOpportunityRefresh(input, catalog, opportunitySignals{}, after, existing)
			if len(alerts) != 0 || len(updates) != 2 {
				t.Fatalf("measurement changes produced %d alerts and %d updates", len(alerts), len(updates))
			}
			for _, item := range updates {
				if item.Observation == nil || item.Observation.State != api.OpportunityObserved || len(item.Evidence) == 0 {
					t.Errorf("%s lost a qualifying measurement", item.TypeKey)
				}
			}
		})
	}
}

func TestRefreshRetainsLastMeasurementOnMissingAndFailedRead(t *testing.T) {
	ctx := t.Context()
	shared, site, teamID, actorID := setupOpportunityServiceTestStore(t)
	id := uuid.New()
	detector := &sequenceDetector{
		contract: identityDetectorContract("semantic"),
		outputs:  []database.OpportunityInput{identityOpportunity(teamID, site.ID, id, "example.test", 709)},
	}
	detector.contract.RequiredSignals = []OpportunitySignal{OpportunitySignalEvents}
	start := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	input := GenerateInput{TeamID: teamID, Site: site, Store: shared, ActorID: actorID, From: start, To: start.Add(24*time.Hour - time.Millisecond)}
	service := Service{Shared: shared, Catalog: NewDetectorCatalog(detector)}
	_, _, _, err := service.Generate(ctx, input)
	requireNoError(t, err, "initial read")
	for _, state := range []string{api.OpportunityNoSignal, api.OpportunityIncomplete} {
		input.From, input.To = input.From.Add(24*time.Hour), input.To.Add(24*time.Hour)
		if state == api.OpportunityIncomplete {
			input.Store = testdb.Shared(t)
			requireNoError(t, input.Store.Close(), "simulate unavailable analytics")
			service.Catalog = NewDetectorCatalog(detector, fakeDetector{contract: fixtureDetectorContract("other"), output: fixtureOpportunity(teamID, site.ID, "other")})
		}
		alerts, _, _, err := service.Generate(ctx, input)
		requireNoError(t, err, "refresh")
		if state == api.OpportunityIncomplete && (len(alerts) != 1 || alerts[0].TypeKey != fixtureDetectorContract("other").TypeKey) {
			t.Fatalf("unrelated detector must run independently: %#v", alerts)
		}
		item, err := shared.GetOpportunity(ctx, site.ID, id)
		requireNoError(t, err, "get opportunity")
		if item == nil || item.Status != "new" || item.ImpactValue != "709" || item.Observation == nil {
			t.Fatalf("last measured values were lost: %#v", item)
		}
		o := item.Observation
		if o.State != state || !o.From.Equal(input.From) || o.LastObserved == nil || !o.LastObserved.From.Equal(start) || o.Previous != nil {
			t.Fatalf("incorrect observation state: %#v", o)
		}
		preview := SelectDigestPreview(DigestSelectionInput{Frequency: api.ReportFrequencyWeekly, Opportunities: []api.Opportunity{*item}})
		if preview.ShouldSend {
			t.Fatalf("stale observation should not enter a digest: %#v", preview)
		}
	}
}

func TestDelayedCheckCannotRelabelNewerEvidence(t *testing.T) {
	ctx := t.Context()
	store, site, teamID, _ := setupOpportunityServiceTestStore(t)
	id := uuid.New()
	start := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	measure := func(day time.Time, views int) []api.Opportunity {
		t.Helper()
		item := identityOpportunity(teamID, site.ID, id, "example.test", views)
		item.GeneratedAt = day.Add(24 * time.Hour)
		item.Observation = &api.OpportunityObservation{State: api.OpportunityObserved, From: day, To: item.GeneratedAt.Add(-time.Millisecond)}
		saved, err := store.UpsertOpportunities(ctx, []database.OpportunityInput{item})
		requireNoError(t, err, "measure traffic")
		return saved
	}
	prior := measure(start, 709)
	catalog := NewDetectorCatalog(&sequenceDetector{contract: identityDetectorContract("semantic")})
	input := GenerateInput{TeamID: teamID, Site: site, From: start.Add(24 * time.Hour), To: start.Add(48 * time.Hour)}
	_, delayed := planOpportunityRefresh(input, catalog, opportunitySignals{}, nil, prior)
	if len(delayed) != 1 {
		t.Fatal("expected one pending check")
	}

	latest := measure(input.From, 985)
	if _, err := store.UpsertOpportunities(ctx, delayed); err == nil {
		t.Fatal("an earlier check overwrote newer observation dates")
	}
	saved, err := store.GetOpportunity(ctx, site.ID, id)
	requireNoError(t, err, "read latest measurement")
	if saved == nil || saved.Observation == nil || saved.Observation.State != api.OpportunityObserved || !saved.Observation.From.Equal(input.From) || saved.ImpactValue != "985" {
		t.Fatalf("lost updated evidence: %#v", saved)
	}

	_, current := planOpportunityRefresh(input, catalog, opportunitySignals{}, nil, latest)
	_, err = store.UpdateOpportunityStatus(ctx, site.ID, id, "saved")
	requireNoError(t, err, "save opportunity")
	items, err := store.UpsertOpportunities(ctx, current)
	requireNoError(t, err, "record check after a status edit")
	if len(items) != 1 || items[0].Status != "saved" || items[0].Observation == nil || items[0].Observation.LastObserved == nil || !items[0].Observation.LastObserved.From.Equal(input.From) {
		t.Fatalf("status or measurement lost: %#v", items)
	}
}

func TestRefreshHonorsClosedActions(t *testing.T) {
	for _, status := range []string{"done", "dismissed"} {
		t.Run(status, func(t *testing.T) {
			ctx := t.Context()
			shared, site, teamID, actorID := setupOpportunityServiceTestStore(t)
			id := uuid.New()
			detector := &sequenceDetector{
				contract: identityDetectorContract("semantic"),
				outputs: []database.OpportunityInput{
					identityOpportunity(teamID, site.ID, id, "example.test", 709),
					identityOpportunity(teamID, site.ID, id, "example.test", 985),
					identityOpportunity(teamID, site.ID, id, "other.test", 1050),
				},
			}
			ai := &countingEchoOpportunityAI{}
			service := Service{Shared: shared, AI: ai, Catalog: NewDetectorCatalog(detector)}
			input := GenerateInput{TeamID: teamID, Site: site, Store: shared, ActorID: actorID}
			_, _, _, err := service.Generate(ctx, input)
			requireNoError(t, err, "initial read")
			_, err = shared.UpdateOpportunityStatus(ctx, site.ID, id, status)
			requireNoError(t, err, "close opportunity")
			for range 2 {
				alerts, run, _, err := service.Generate(ctx, input)
				requireNoError(t, err, "refresh")
				item, err := shared.GetOpportunity(ctx, site.ID, id)
				requireNoError(t, err, "read closed opportunity")
				if len(alerts) != 0 || run != nil || ai.calls != 1 || item == nil || item.Status != status || item.ImpactValue != "985" {
					t.Fatalf("closed action resurfaced or lost its measurement: %#v", item)
				}
			}
		})
	}
}

func TestPreviousTrafficObservationRejectsIncomparableRanges(t *testing.T) {
	start := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(24*time.Hour - time.Millisecond)
	prior := api.Opportunity{Kind: "traffic", ImpactValue: "709", GeneratedAt: end, Observation: &api.OpportunityObservation{State: api.OpportunityObserved, From: start, To: end}}
	next := database.OpportunityInput{Kind: "traffic", GeneratedAt: end.Add(72 * time.Hour), Observation: &api.OpportunityObservation{From: start.Add(24 * time.Hour), To: end.Add(24 * time.Hour)}}
	if previousTrafficObservation(prior, next) == nil {
		t.Fatal("adjacent observations should be comparable")
	}
	for _, change := range []func(*api.OpportunityObservation){
		func(o *api.OpportunityObservation) {
			o.From, o.To = o.From.Add(-time.Millisecond), o.To.Add(-time.Millisecond)
		},
		func(o *api.OpportunityObservation) { o.From, o.To = o.From.Add(time.Hour), o.To.Add(time.Hour) },
		func(o *api.OpportunityObservation) { o.To = o.To.Add(time.Hour) },
		func(o *api.OpportunityObservation) { o.State = api.OpportunityIncomplete },
	} {
		altered := prior
		window := *prior.Observation
		change(&window)
		altered.Observation = &window
		if previousTrafficObservation(altered, next) != nil {
			t.Fatalf("unexpected comparison: %#v", window)
		}
	}
}
