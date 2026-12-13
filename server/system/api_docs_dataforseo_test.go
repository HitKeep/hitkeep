package system

import (
	"slices"
	"testing"

	"hitkeep/server/shared"
)

func TestDataForSEOOpenAPIKeepsCredentialsWriteOnlyWithoutAI(t *testing.T) {
	const base = "/api/user/teams/{id}/integrations/dataforseo"
	paths := requireMap(t, OpenAPISpecV1ForRuntime("https://hitkeep.test", &shared.Context{}), "paths")
	properties := func(body map[string]any) map[string]any {
		t.Helper()
		content := requireMap(t, body, "content")
		schema := requireMap(t, requireMap(t, content, "application/json"), "schema")
		return requireMap(t, schema, "properties")
	}
	for method, suffix := range map[string]string{"get": "/status", "post": "/test", "put": "", "delete": ""} {
		operation := requireMap(t, requireMap(t, paths, base+suffix), method)
		security := operation["security"].([]any)
		if len(security) != 1 || security[0].(map[string]any)["cookieAuth"] == nil {
			t.Fatalf("%s must require cookie auth", method)
		}
		responses := requireMap(t, operation, "responses")
		output := properties(requireMap(t, responses, "200"))
		if output["team_id"] == nil || output["revision"] == nil || output["login"] != nil || output["password"] != nil {
			t.Fatalf("unexpected %s response", method)
		}
		if method != "get" && responses["409"] == nil {
			t.Fatalf("missing %s conflict", method)
		}
		lookup := method == "post" || method == "put"
		unavailable := properties(requireMap(t, responses, "503"))
		codes := requireMap(t, unavailable, "code")["enum"].([]string)
		if !slices.Contains(codes, "service_unavailable") || slices.Contains(codes, "encryption_unavailable") != lookup {
			t.Fatalf("unexpected %s availability errors", method)
		}
		if lookup {
			input := properties(requireMap(t, operation, "requestBody"))
			if input["revision"] == nil || requireMap(t, input, "login")["writeOnly"] != true || requireMap(t, input, "password")["writeOnly"] != true {
				t.Fatalf("unexpected %s credential schema", method)
			}
		}
	}
}
