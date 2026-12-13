//go:build billing

package system

func init() {
	hostedOpenAPI = func(spec map[string]any) {
		paths := spec["paths"].(map[string]any)
		addDPAOpenAPI(paths)
		addCloudSetupOpenAPI(paths, spec["components"].(map[string]any)["schemas"].(map[string]any))
	}
}

func addCloudSetupOpenAPI(paths, schemas map[string]any) {
	activation := paths["/api/admin/system/activation"].(map[string]any)["get"].(map[string]any)
	activation["description"] = "Requires instance.view_activation. By default returns per-site setup status, aggregate hit/event counts, owner email, plan, and timestamps. The Cloud setup view returns only regional workspace counts from server milestones. Browser attempts, successful responses and paid-plan return page views are separate signals."
	activation["parameters"] = append(activation["parameters"].([]any),
		map[string]any{"name": "view", "in": "query", "schema": map[string]any{"type": "string", "enum": []string{"cloud_setup"}}, "description": "Managed Cloud only. Use alone, without filters or pagination."},
	)
	responses := activation["responses"].(map[string]any)
	responses["200"] = jsonSchemaResp("Activation rows or Cloud setup cohorts", map[string]any{"oneOf": []any{
		map[string]any{"$ref": "#/components/schemas/SystemActivationResponse", "required": []string{"rows"}},
		map[string]any{"$ref": "#/components/schemas/CloudSetupReport"},
	}})
	responses["400"] = errResp("Invalid activation view or filters")
	responses["404"] = errResp("Cloud setup is unavailable on this instance")
	responses["503"] = errResp("Control store unavailable")

	schemas["CloudSetupReport"] = map[string]any{
		"type":        "object",
		"description": "Last 12 complete Monday UTC verification weeks with seven days of follow-up. Weeks below five verified workspaces are omitted. No marketing attribution is inferred.",
		"required":    []string{"jurisdiction", "source", "cohorts"},
		"properties": map[string]any{
			"jurisdiction": map[string]any{"type": "string", "enum": []string{"EU", "US", "unknown"}},
			"source":       map[string]any{"type": "string", "const": "unknown"},
			"cohorts":      map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/CloudSetupCohort"}},
		},
	}
	schemas["CloudSetupCohort"] = map[string]any{
		"type":        "object",
		"description": "Distinct workspaces by first server verification. Site creation and ingested hit milestones count independently from verification until just before 168 hours. A test hit counts as setup. Null hides counts of one to four or small differences between counts.",
		"required":    []string{"week_start", "verified_workspaces", "first_site_7d", "first_hit_7d"},
		"properties": map[string]any{
			"week_start":          map[string]any{"type": "string", "format": "date-time"},
			"verified_workspaces": map[string]any{"type": "integer", "minimum": 5},
			"first_site_7d":       map[string]any{"type": []string{"integer", "null"}},
			"first_hit_7d":        map[string]any{"type": []string{"integer", "null"}},
		},
	}
}
