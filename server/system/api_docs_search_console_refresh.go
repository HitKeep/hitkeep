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
				"properties": map[string]any{"mapping_revision": id, "scope": scope, "start_date": date, "end_date": date, "replace_generation": id},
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
			"min_date":         map[string]any{"type": "string", "format": "date", "description": "Earliest eligible fetch date. Pacific today minus 16 calendar months, clamped to the target month's last day, or a later site retention or scope cutoff. Previously retained local reports remain readable."},
			"max_date":         date,
			"state":            map[string]any{"type": "string", "enum": []string{"idle", "pending", "failed", "succeeded"}},
			"generation":       id,
			"start_date":       date,
			"end_date":         date,
			"scheduled":        map[string]any{"type": "boolean", "description": "HitKeep is importing this scope automatically. Wait for publication before starting a custom refresh in the same scope."},
			"completed_cells":  map[string]any{"type": "integer", "minimum": 0},
			"total_cells":      map[string]any{"type": "integer", "minimum": 0},
			"error_category":   map[string]any{"type": "string", "enum": searchconsole.ErrorCategories()},
			"next_retry_at":    map[string]any{"type": "string", "format": "date-time"},
		},
		"required": []string{"site_id", "property_uri", "mapping_revision", "scope", "min_date", "max_date", "state", "completed_cells", "total_cells"},
	}
	responses := func() map[string]any {
		return map[string]any{
			"200": jsonSchemaResp("Progress in date and dataset pairs, including empty responses. A non-idle result includes the generation and inclusive window. A failed result includes a recovery category and may specify the earliest retry time. An empty property conflicting with observed rows returns google_unavailable and resets the affected dates. After next_retry_at, HitKeep retries scheduled imports automatically. Resume custom imports explicitly. Prior publication is preserved.", status),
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
	postResponses["409"] = errResp("A sync is running or the scope has pending work. Read status before continuing.")
	return map[string]any{
		"get": internalOp(op([]string{"Integrations"}, "Get final Web refresh status",
			"Requires site.manage_team. Reads local progress and date limits for one scope. Idle means no unfinished work. Use report coverage to check published dates.",
			secAnyAuth(), []any{site, map[string]any{"name": "scope", "in": "query", "required": true, "schema": scope}}, nil, responses())),
		"post": internalOp(op([]string{"Integrations"}, "Advance a final Web refresh",
			"Requires site.manage_team and the current mapping revision. Start with 1–90 inclusive Pacific dates ending at least three days before today in Pacific time, within the past 16 months, within site retention and from May 18, 2026 for generativeAi. A new window requires idle status. To replace a different unfinished window, include its exact replace_generation with the dates. Continue a pending window with generation alone and omit dates and replace_generation. Each call advances up to eight cells. Each day requires eight cells for overall or three for generativeAi (property, pages and audience). Only succeeded means published. Custom windows require explicit continuation. Scheduled imports for either scope advance automatically and cannot be replaced here.",
			secAnyAuth(), []any{site}, request, postResponses)),
	}
}
