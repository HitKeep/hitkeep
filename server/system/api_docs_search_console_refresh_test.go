package system

import "testing"

func TestOpenAPISearchConsoleV2Refresh(t *testing.T) {
	spec := OpenAPISpecV1("https://hitkeep.test")
	item := requireMap(t, requireMap(t, spec, "paths"), "/api/sites/{id}/integrations/google-search-console/sync-v2")
	for _, method := range []string{"get", "post"} {
		operation := requireMap(t, item, method)
		if operation["x-internal"] != true || operation["security"] == nil {
			t.Fatalf("unprotected %s operation", method)
		}
		responses := requireMap(t, operation, "responses")
		for _, status := range []string{"400", "401", "403", "412", "429", "500", "503"} {
			requireMap(t, responses, status)
		}
		body := requireMap(t, requireMap(t, responses, "200"), "content")
		schema := requireMap(t, requireMap(t, body, "application/json"), "schema")
		fields := requireMap(t, schema, "properties")
		for _, field := range []string{"scope", "mapping_revision", "state", "generation", "min_date", "max_date", "completed_cells", "total_cells", "error_category", "next_retry_at"} {
			requireMap(t, fields, field)
		}
		if method == "post" {
			requireMap(t, responses, "409")
			request := requireMap(t, requireMap(t, operation, "requestBody"), "content")
			requestSchema := requireMap(t, requireMap(t, request, "application/json"), "schema")
			variants, ok := requestSchema["oneOf"].([]any)
			if !ok || len(variants) != 2 {
				t.Fatalf("expected start and resume schemas, got %v", requestSchema)
			}
			start := variants[0].(map[string]any)
			requireMap(t, requireMap(t, start, "properties"), "replace_generation")
		}
	}
}
