package system

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	json "hitkeep/jsonapi"
)

func TestDashboardResponseFieldsMatchOpenAPI(t *testing.T) {
	const origin = "https://example.test"
	now := time.Now().UTC()
	intent := "portfolio"
	median := 123.0
	user := uuid.New()
	// Empty responses define the always-present keys. The second fixture exercises optional keys.
	payloads := map[string][2]any{
		"UserPreferences": {api.UserPreferences{}, api.UserPreferences{
			DefaultLocale: "nl", OnboardingIntent: &intent, DismissedOnboardingAt: &now,
			MetricCardOrders: map[string][]string{"dashboard": {"content"}},
			MetricCardSpans:  map[string]map[string]int{"dashboard": {"content": 4}},
		}},
		"SiteStats": {api.SiteStats{}, api.SiteStats{
			TopBrowsers: []api.MetricStat{{}}, TopVisibleTimePages: []api.VisibleTimePage{{}},
			MedianVisibleMS: &median, TopAIBotsByCategory: map[string][]api.MetricStat{"search": {{}}},
			Comparison: &api.ComparisonStats{}, ImportedExcluded: []api.ImportExclusionReason{{Reason: "partial_day"}},
		}},
		"TeamInvite": {api.TeamInvite{}, api.TeamInvite{
			InvitedUserID: &user, CreatedBy: &user, RequiresPasswordSetup: true, AcceptedAt: &now, RevokedAt: &now,
		}},
		"ReportRun": {api.ReportRun{}, api.ReportRun{
			StartedAt: &now, CompletedAt: &now, SafeErrorCode: "empty", Deliveries: []api.ReportDelivery{{}},
		}},
	}
	for variant, spec := range map[string]map[string]any{"published": OpenAPISpecV1(origin), "minimal": OpenAPISpecV1ForRuntime(origin, nil)} {
		schemas := requireMap(t, requireMap(t, spec, "components"), "schemas")
		for name, fixtures := range payloads {
			t.Run(variant+"/"+name, func(t *testing.T) {
				schema := requireMap(t, schemas, name)
				properties := requireMap(t, schema, "properties")
				for i, fixture := range fixtures {
					raw, err := json.Marshal(fixture)
					if err != nil {
						t.Fatal(err)
					}
					var fields map[string]any
					if err := json.Unmarshal(raw, &fields); err != nil {
						t.Fatal(err)
					}
					want := slices.Sorted(maps.Keys(properties))
					if i == 0 {
						want = asStringSlice(t, schema["required"])
						slices.Sort(want)
					}
					if got := slices.Sorted(maps.Keys(fields)); !slices.Equal(got, want) {
						t.Errorf("fixture %d serialized keys %v, schema keys %v", i, got, want)
					}
				}
			})
		}
	}
}
