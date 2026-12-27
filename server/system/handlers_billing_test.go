//go:build billing

package system

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"hitkeep/config"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
	"hitkeep/testutil/testdb"
)

func TestHandleGetStatusIncludesCloudMetadata(t *testing.T) {
	store := testdb.Shared(t)

	h := &handler{
		ctx: &shared.Context{
			Store: store,
			Config: &config.Config{
				Version:            "v2.0.0",
				CloudHosted:        true,
				AuthRememberMeDays: 7,
				CloudSignupEnabled: true,
				CloudJurisdiction:  "eu-central-1",
				CloudRegion:        "eu-central-1",
				CloudUpgradeURL:    "https://hitkeep.com/cloud/upgrade",
				CloudSupportURL:    "https://hitkeep.com/cloud/support",
			},
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	w := httptest.NewRecorder()
	h.handleGetStatus().ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, w.Code)
	}

	var resp struct {
		RememberDays int             `json:"remember_me_duration_days"`
		NeedsSetup   bool            `json:"needs_setup"`
		Version      string          `json:"version"`
		Cloud        *map[string]any `json:"cloud"`
	}
	if err := json.UnmarshalRead(w.Body, &resp); err != nil {
		t.Fatalf("decode status response: %v", err)
	}
	if resp.RememberDays != 7 {
		t.Fatalf("expected the configured remember-me duration, got %d", resp.RememberDays)
	}
	if resp.Cloud == nil {
		t.Fatalf("expected cloud metadata in status response")
	}
	if resp.NeedsSetup {
		t.Fatalf("expected managed cloud status to suppress setup bootstrap")
	}
	if got := (*resp.Cloud)["jurisdiction"]; got != "EU" {
		t.Fatalf("expected jurisdiction EU, got %#v", got)
	}
	if got := (*resp.Cloud)["region"]; got != "eu-central-1" {
		t.Fatalf("expected physical region eu-central-1, got %#v", got)
	}
}

func TestCloudStatusPreservesConfiguredRoutingLabels(t *testing.T) {
	for _, tc := range []struct{ configured, region, want string }{
		{"eu-central-1", "eu-central-1", "EU"},
		{"us-east-1", "us-east-1", "US"},
		{" US-EAST-1 ", "us-east-1", "US"},
		{"EU", "eu-central-1", "EU"},
		{"US", "us-east-1", "US"},
		{" EU-Custom ", "eu-central-1", "EU-Custom"},
		{"us-west-2", "us-west-2", "us-west-2"},
		{"", "us-east-1", ""},
	} {
		ctx := &shared.Context{Config: &config.Config{
			CloudHosted:       true,
			CloudJurisdiction: tc.configured,
			CloudRegion:       tc.region,
		}}
		got := ctx.CloudStatus()
		if got == nil || got.Jurisdiction != tc.want || got.Region != tc.region {
			t.Errorf("configured %q: got %+v, want jurisdiction %q and region %q", tc.configured, got, tc.want, tc.region)
		}
		if ctx.Config.CloudJurisdiction != tc.configured || ctx.Config.CloudRegion != tc.region {
			t.Fatalf("status changed the configured routing labels for %q", tc.configured)
		}
	}
}
