package system

import (
	"bytes"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/google/uuid"

	json "hitkeep/jsonapi"
	"hitkeep/webhooks"
)

func TestWebhookDataMatchesPublishedContract(t *testing.T) {
	schemas := openAPIV1WebhookSchemas()
	raw, err := json.Marshal(map[string]any{"$defs": schemas, "$ref": "#/$defs/WebhookEventPayload"})
	if err != nil {
		t.Fatal(err)
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(bytes.ReplaceAll(raw, []byte("#/components/schemas/"), []byte("#/$defs/")), &schema); err != nil {
		t.Fatal(err)
	}
	contract, err := schema.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	site := webhooks.Reference{ID: uuid.New()}
	user := webhooks.Reference{ID: uuid.New()}
	team := webhooks.Reference{ID: uuid.New()}
	goal := webhooks.Goal{ID: uuid.New(), Name: "Trial", Type: "event", Value: "signup", CreatedAt: now}
	siteData := webhooks.SiteData{Site: webhooks.Site{ID: site.ID, TeamID: team.ID, Domain: "example.org", CreatedAt: now}, Actor: &user}
	teamData := webhooks.TeamData{Team: webhooks.Team{ID: team.ID, Name: "Example", CreatedAt: now}, Actor: &user}
	goalData := webhooks.GoalData{Site: site, Goal: goal, Actor: &user}
	traffic := webhooks.TrafficData{Site: site, WindowStart: now.Add(-time.Hour), WindowEnd: now, Observed: 42, Expected: 10}
	cases := map[string]any{
		webhooks.EventSiteCreated: siteData, webhooks.EventSiteDeleted: siteData,
		webhooks.EventSiteUpdated: webhooks.SiteData{Site: siteData.Site, Actor: &user, Changes: &webhooks.SiteChanges{Domain: webhooks.Changed("old.example.org", "example.org")}},
		webhooks.EventTeamCreated: teamData, webhooks.EventTeamArchived: teamData,
		webhooks.EventTeamUpdated:       webhooks.TeamData{Team: teamData.Team, Actor: &user, Changes: &webhooks.TeamChanges{Name: webhooks.Changed("Old", "Example")}},
		webhooks.EventTeamMemberAdded:   webhooks.MembershipData{Team: team, Member: user, Cause: "invite_accepted", Actor: &user},
		webhooks.EventTeamMemberRemoved: webhooks.MembershipData{Team: team, Member: user, Cause: "left", Actor: &user},
		webhooks.EventSystemUserUpdated: webhooks.UserData{User: user, Actor: &user, Changes: &webhooks.UserChanges{InstanceRole: webhooks.Change[string]{From: "user", To: "admin"}}},
		webhooks.EventSystemUserDeleted: webhooks.UserData{User: user, Actor: &user},
		webhooks.EventGoalCreated:       goalData, webhooks.EventGoalDeleted: goalData,
		webhooks.EventGoalUpdated:     webhooks.GoalData{Site: site, Goal: goal, Actor: &user, Changes: &webhooks.GoalChanges{Name: webhooks.Changed("Old", "Trial")}},
		webhooks.EventGoalConverted:   webhooks.ConversionData{Site: site, Goal: goal, Source: webhooks.EventSource{Type: "event", ID: uuid.New(), SessionID: uuid.New(), OccurredAt: now, Name: "signup", Properties: map[string]any{"plan": "pro"}}},
		webhooks.EventWebhookTest:     webhooks.TestData{Actor: &user, Site: &site, Webhook: webhooks.Webhook{ID: uuid.New(), Name: "test", Scope: "site"}},
		webhooks.EventImportCompleted: webhooks.ImportData{Site: site, Import: webhooks.Import{ID: uuid.New(), Provider: "ga4", CreatedAt: now, Status: "completed", RowsImported: 10}},
		webhooks.EventImportFailed:    webhooks.ImportData{Site: site, Import: webhooks.Import{ID: uuid.New(), Provider: "ga4", CreatedAt: now, Status: "failed", Error: "Import interrupted"}},
		webhooks.EventTrafficSpike:    traffic, webhooks.EventTrafficDrop: traffic, webhooks.EventTrackingOutage: traffic,
	}
	for _, event := range webhooks.Catalog(webhooks.ScopeInstance) {
		t.Run(event.Type, func(t *testing.T) {
			data := cases[event.Type]
			var siteID *uuid.UUID
			if event.SiteScoped || event.Type == webhooks.EventSiteCreated {
				siteID = &site.ID
			}
			if !webhooks.ValidData(event.Type, data, siteID) || webhooks.ValidData(event.Type, map[string]any{"user_id": user.ID}, siteID) {
				t.Fatal("payload validation does not enforce the typed contract")
			}
			payload, err := json.Marshal(map[string]any{"api_version": "2.22", "id": uuid.New(), "delivery_id": uuid.New(), "type": event.Type, "created_at": now, "data": data})
			if err != nil {
				t.Fatal(err)
			}
			var body any
			if err := json.Unmarshal(payload, &body); err != nil {
				t.Fatal(err)
			}
			if err := contract.Validate(body); err != nil {
				t.Fatalf("schema mismatch: %v", err)
			}
		})
	}
	if webhooks.ValidData(webhooks.EventGoalConverted, goalData, &site.ID) || webhooks.ValidData(webhooks.EventSiteCreated, siteData, &user.ID) {
		t.Fatal("wrong type or site accepted")
	}
}
