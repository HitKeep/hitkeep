//go:build billing

package system

import (
	"testing"

	"hitkeep/config"
	"hitkeep/server/shared"
)

func TestCloudSetupOpenAPIRequiresHostedMode(t *testing.T) {
	t.Parallel()
	for _, hosted := range []bool{true, false} {
		ctx := &shared.Context{Config: &config.Config{CloudHosted: hosted}}
		spec := OpenAPISpecV1ForRuntime("https://example.test", ctx)
		paths := spec["paths"].(map[string]any)
		activation := paths["/api/admin/system/activation"].(map[string]any)["get"].(map[string]any)
		schemas := spec["components"].(map[string]any)["schemas"].(map[string]any)
		view := false
		for _, param := range activation["parameters"].([]any) {
			if param.(map[string]any)["name"] == "view" {
				view = true
			}
		}
		if view != hosted || (schemas["CloudSetupReport"] != nil) != hosted || (schemas["CloudSetupCohort"] != nil) != hosted {
			t.Fatalf("unexpected setup contract for hosted=%v", hosted)
		}
		if (paths["/api/cloud/dpa"] != nil) != hosted {
			t.Fatalf("unexpected DPA availability for hosted=%v", hosted)
		}
	}
}
