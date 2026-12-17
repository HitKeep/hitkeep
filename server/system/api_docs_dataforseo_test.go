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
	for _, route := range [][2]string{{"get", "/status"}, {"post", "/test"}, {"post", "/markets"}, {"post", "/citations"}, {"post", "/prompts"}, {"post", "/keyword-volume"}, {"put", ""}, {"delete", ""}} {
		method, suffix := route[0], route[1]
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
		if suffix == "/citations" {
			input := properties(requireMap(t, operation, "requestBody"))
			if len(input) != 8 || input["site_id"] == nil || input["request_id"] == nil || requireMap(t, input, "confirm_paid")["const"] != true || input["password"] != nil ||
				len(output) != 11 || output["cost_usd"] == nil || output["no_data"] == nil || output["mentions"] == nil || output["ai_search_volume"] == nil || responses["502"] == nil {
				t.Fatal("citation lookup requires an explicit paid confirmation and aggregate-only response")
			}
		} else if suffix == "/prompts" || suffix == "/keyword-volume" {
			input := properties(requireMap(t, operation, "requestBody"))
			if input["site_id"] == nil || input["request_id"] == nil || requireMap(t, input, "confirm_paid")["const"] != true || input["password"] != nil ||
				output["cost_usd"] == nil || responses["502"] == nil {
				t.Fatalf("%s requires explicit paid confirmation and safe response", suffix)
			}
		} else if suffix == "/markets" {
			input := properties(requireMap(t, operation, "requestBody"))
			if len(input) != 1 || input["revision"] == nil || len(output) != 3 || responses["422"] == nil || responses["502"] == nil {
				t.Fatal("market lookup must take only the saved revision and document provider failures")
			}
			item := requireMap(t, requireMap(t, output, "markets"), "items")
			choice := requireMap(t, item, "properties")
			if len(choice) != 4 || choice["location_code"] == nil || choice["location_name"] == nil || choice["language_code"] == nil {
				t.Fatal("unexpected market fields")
			}
			platform := requireMap(t, requireMap(t, choice, "platforms"), "items")
			if !slices.Equal(platform["enum"].([]string), []string{"google", "chat_gpt"}) {
				t.Fatal("unexpected market platforms")
			}
		} else if lookup {
			input := properties(requireMap(t, operation, "requestBody"))
			if input["revision"] == nil || requireMap(t, input, "login")["writeOnly"] != true || requireMap(t, input, "password")["writeOnly"] != true {
				t.Fatalf("unexpected %s credential schema", method)
			}
		}
	}
}

func TestDataForSEOCitationHistoryOpenAPI(t *testing.T) {
	const route = "/api/sites/{id}/dataforseo/citations"
	paths := requireMap(t, OpenAPISpecV1("https://hitkeep.test"), "paths")
	item := requireMap(t, paths, route)
	get := requireMap(t, item, "get")
	if len(item) != 1 || get["x-hitkeep-oauth-scope"] != "analytics:read" {
		t.Fatal("citation history must be a scoped read")
	}
	ok := requireMap(t, requireMap(t, get, "responses"), "200")
	schema := requireMap(t, requireMap(t, requireMap(t, ok, "content"), "application/json"), "schema")
	report := requireMap(t, schema, "properties")
	rows := requireMap(t, requireMap(t, report, "snapshots"), "items")
	fields := requireMap(t, rows, "properties")
	if len(fields) != 7 || report["truncated"] == nil || fields["no_data"] == nil || fields["captured_at"] == nil ||
		fields["cost_usd"] != nil || fields["domain"] != nil || fields["request_id"] != nil || fields["revision"] != nil {
		t.Fatal("unexpected saved citation fields")
	}
	for _, key := range []string{"mentions", "ai_search_volume"} {
		if !slices.Equal(requireMap(t, fields, key)["type"].([]string), []string{"integer", "null"}) {
			t.Fatalf("missing coverage must allow a null %s", key)
		}
	}
}
