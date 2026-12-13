package system

import (
	"slices"
	"testing"
)

func TestOpenAPISearchConsoleContext(t *testing.T) {
	spec := openAPISpecV1("http://localhost:8080")
	paths := requireMap(t, spec, "paths")
	get := requireMap(t, requireMap(t, paths, "/api/sites/{id}/search-console/context"), "get")
	params := get["parameters"].([]any)
	if len(params) != 4 || params[0].(map[string]any)["$ref"] != "#/components/parameters/siteID" {
		t.Fatal("expected only site, dates and mapping revision")
	}
	for _, name := range []string{"from", "to", "mapping_revision"} {
		if !hasNamedParam(params, name) {
			t.Fatalf("missing context parameter %s", name)
		}
	}
	for _, raw := range params[1:] {
		param := raw.(map[string]any)
		if param["in"] != "query" || param["required"] != true {
			t.Fatalf("expected required query parameter: %v", param)
		}
	}
	responses := requireMap(t, get, "responses")
	for _, status := range []string{"400", "401", "403", "412", "429", "500", "503"} {
		requireMap(t, responses, status)
	}
	ok := requireMap(t, responses, "200")
	requireMap(t, requireMap(t, ok, "headers"), "Cache-Control")
	content := requireMap(t, requireMap(t, ok, "content"), "application/json")
	if requireMap(t, content, "schema")["$ref"] != "#/components/schemas/SearchConsoleContext" {
		t.Fatal("wrong context response")
	}
	schemas := requireMap(t, requireMap(t, spec, "components"), "schemas")
	report := requireMap(t, schemas, "SearchConsoleContext")
	series := requireMap(t, requireMap(t, report, "properties"), "series")
	if series["minItems"] != 1 || series["maxItems"] != 90 || requireMap(t, series, "items")["$ref"] != "#/components/schemas/SearchConsoleContextPoint" {
		t.Fatal("wrong context series bounds or item schema")
	}
	point := requireMap(t, schemas, "SearchConsoleContextPoint")
	fields := requireMap(t, point, "properties")
	for _, name := range []string{"sessions", "ai_referrals", "ai_requests"} {
		if !slices.Contains(asStringSlice(t, point["required"]), name) ||
			!slices.Equal(asStringSlice(t, requireMap(t, fields, name)["type"]), []string{"integer", "null"}) {
			t.Fatalf("expected required nullable count %s", name)
		}
	}
}
