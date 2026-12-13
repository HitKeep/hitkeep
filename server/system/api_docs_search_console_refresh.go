package system

import "hitkeep/searchconsole"

func searchConsoleV2RefreshPath() map[string]any {
	site := paramRef("#/components/parameters/siteID")
	scope := map[string]any{"type": "string", "enum": []string{searchconsole.ScopeOverall, searchconsole.ScopeGenerativeAI}}
	id := map[string]any{"type": "string", "format": "uuid"}
	date := map[string]any{"type": "string", "format": "date"}
	request := jsonBody(map[string]any{
		"oneOf": []any{
			map[string]any{
				"type": "object", "additionalProperties": false,
				"properties": map[string]any{"mapping_revision": id, "scope": scope, "start_date": date, "end_date": date},
				"required":   []string{"mapping_revision", "scope", "start_date", "end_date"},
			},
			map[string]any{
				"type": "object", "additionalProperties": false,
				"properties": map[string]any{"mapping_revision": id, "scope": scope, "generation": id},
				"required":   []string{"mapping_revision", "scope", "generation"},
			},
		},
	})
	status := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"site_id":          id,
			"property_uri":     map[string]any{"type": "string"},
			"mapping_revision": id,
			"scope":            scope,
			"min_date":         date,
			"max_date":         date,
			"state":            map[string]any{"type": "string", "enum": []string{"idle", "pending", "failed", "succeeded"}},
			"generation":       id,
			"start_date":       date,
			"end_date":         date,
			"completed_cells":  map[string]any{"type": "integer", "minimum": 0},
			"total_cells":      map[string]any{"type": "integer", "minimum": 0},
			"error_category":   map[string]any{"type": "string", "enum": searchconsole.ErrorCategories()},
			"next_retry_at":    map[string]any{"type": "string", "format": "date-time"},
		},
		"required": []string{"site_id", "property_uri", "mapping_revision", "scope", "max_date", "state", "completed_cells", "total_cells"},
	}
	responses := func() map[string]any {
		return map[string]any{
			"200": jsonSchemaResp("Progress in date and dataset pairs, including successful empty cells. A non-idle result includes the generation and inclusive window. A failed result includes a recovery category and may specify the earliest retry time.", status),
			"400": errResp("Invalid scope, dates or request"),
			"401": errResp("Unauthorized"),
			"403": errResp("Access denied or wrong active team"),
			"412": errResp("Mapping or connection unavailable or changed, or generation expired"),
			"429": errResp("Too many requests"),
			"500": errResp("Could not process refresh"),
			"503": errResp("Service unavailable"),
		}
	}
	postResponses := responses()
	postResponses["409"] = errResp("A sync is running or this window already has a pending generation. Read status before continuing.")
	return map[string]any{
		"get": internalOp(op([]string{"Integrations"}, "Get final Web refresh status",
			"Requires site.manage_team. Reads local progress and date limits for one scope. Idle means no unfinished work. Use report coverage to check published dates.",
			secAnyAuth(), []any{site, map[string]any{"name": "scope", "in": "query", "required": true, "schema": scope}}, nil, responses())),
		"post": internalOp(op([]string{"Integrations"}, "Advance a final Web refresh",
			"Requires site.manage_team and the current mapping revision. Start with 1–90 inclusive Pacific dates ending at least three days before today in Pacific time, within site retention and from May 18, 2026 for generativeAi. A different window replaces unfinished work for this scope. Continue with its generation and omit dates. Each call advances up to eight cells. Only succeeded means published. No background retries.",
			secAnyAuth(), []any{site}, request, postResponses)),
	}
}
