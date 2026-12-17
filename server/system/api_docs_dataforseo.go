package system

import "maps"

func openAPIV1DataForSEOPaths() map[string]any {
	const base = "/api/user/teams/{id}/integrations/dataforseo"
	const access = "Requires a human session with team.manage_integrations on the active team (owner or admin). "
	const check = "Uses only the free authenticated DataForSEO locations and languages lookup. Supply both API credentials and the latest revision for this team. "
	team := paramRef("#/components/parameters/teamID")
	id := map[string]any{"type": "string", "format": "uuid"}
	status := map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"team_id", "revision", "available", "connected", "last_checked_at"},
		"properties": map[string]any{
			"team_id":         id,
			"revision":        id,
			"available":       map[string]any{"type": "boolean", "description": "Persistent encryption is configured and any stored credentials can be opened. Required for testing, saving, loading markets and checking citations. Disconnecting an existing connection does not require encryption."},
			"connected":       map[string]any{"type": "boolean", "description": "A validated pair is stored. This does not check current provider access."},
			"last_checked_at": map[string]any{"type": []string{"string", "null"}, "format": "date-time", "description": "Successful validation at save time, or null when disconnected."},
		},
	}
	test := map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"team_id", "revision", "checked_at"},
		"properties": map[string]any{
			"team_id": id, "revision": id, "checked_at": map[string]any{"type": "string", "format": "date-time"},
		},
	}
	marketRequest := jsonBody(map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"revision"}, "properties": map[string]any{"revision": id},
	})
	market := map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"location_code", "location_name", "language_code", "platforms"},
		"properties": map[string]any{
			"location_code": map[string]any{"type": "integer", "format": "int32", "minimum": 1},
			"location_name": map[string]any{"type": "string", "minLength": 1, "maxLength": 80},
			"language_code": map[string]any{"type": "string", "pattern": "^[a-z]{2}(-[A-Z]{2})?$"},
			"platforms": map[string]any{
				"type": "array", "minItems": 1, "maxItems": 2, "uniqueItems": true,
				"description": "Platforms for this location and language only. google means Google AI Overviews and chat_gpt means ChatGPT.",
				"items":       map[string]any{"type": "string", "enum": []string{"google", "chat_gpt"}},
			},
		},
	}
	markets := map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"team_id", "revision", "markets"},
		"properties": map[string]any{
			"team_id": id, "revision": id,
			"markets": map[string]any{"type": "array", "minItems": 1, "items": market},
		},
	}
	credentials := jsonBody(map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"login", "password", "revision"},
		"properties": map[string]any{
			"login":    map[string]any{"type": "string", "writeOnly": true, "minLength": 1, "maxLength": 256, "description": "API login, up to 256 UTF-8 bytes. No colon, surrounding whitespace or control characters."},
			"password": map[string]any{"type": "string", "writeOnly": true, "format": "password", "minLength": 1, "maxLength": 512, "description": "API password, up to 512 UTF-8 bytes. No surrounding whitespace or control characters."},
			"revision": id,
		},
	})
	revision := map[string]any{"name": "revision", "in": "query", "required": true, "schema": id}
	failure := func(description string, codes ...string) map[string]any {
		return jsonSchemaResp(description, map[string]any{
			"type": "object", "required": []string{"status", "code", "message"},
			"properties": map[string]any{
				"status":  map[string]any{"const": "error"},
				"code":    map[string]any{"type": "string", "enum": codes},
				"message": map[string]any{"type": "string"},
			},
		})
	}
	responses := func(schema map[string]any, edit, lookup bool) map[string]any {
		out := map[string]any{
			"200": jsonSchemaResp("Redacted connection information", schema),
			"400": failure("Invalid team or request. Invalid path parameters may return plain text.", "invalid_request"),
			"401": desc("Human session required"),
			"403": desc("Access denied or team inactive"),
			"429": desc("Too many requests"),
			"503": failure("Authoritative node unavailable. Middleware may return plain text.", "service_unavailable"),
		}
		if lookup {
			out["409"] = failure("Connection or team selection changed. Reload status.", "stale_revision")
			out["422"] = failure("DataForSEO rejected the credentials.", "credentials_rejected")
			out["502"] = failure("Provider lookup failed.", "provider_unavailable")
			out["503"] = failure("Node or credential encryption unavailable. Middleware may return plain text.", "service_unavailable", "encryption_unavailable")
		} else if edit {
			out["409"] = failure("No saved connection, stale revision or changed team selection. Reload status.", "stale_revision")
		}
		return out
	}
	marketResponses := responses(markets, false, true)
	marketResponses["200"] = jsonSchemaResp("Supported markets for the saved team connection", markets)
	marketResponses["409"] = failure("No saved connection, stale revision or changed team selection. Reload status.", "stale_revision")
	selection := map[string]any{
		"revision": id, "site_id": id,
		"domain":        map[string]any{"type": "string", "minLength": 1, "maxLength": 63, "description": "Exact current public site host, without scheme or www prefix. Subdomains excluded."},
		"location_code": map[string]any{"type": "integer", "format": "int32", "minimum": 1},
		"language_code": map[string]any{"type": "string", "pattern": "^[a-z]{2}(-[A-Z]{2})?$"},
		"platform":      map[string]any{"type": "string", "enum": []string{"google", "chat_gpt"}, "description": "Google AI Overviews or ChatGPT."},
	}
	citationInput := maps.Clone(selection)
	citationInput["request_id"] = id
	citationInput["confirm_paid"] = map[string]any{"type": "boolean", "const": true}
	citationRequest := jsonBody(map[string]any{"type": "object", "additionalProperties": false, "properties": citationInput,
		"required": []string{"revision", "request_id", "site_id", "domain", "location_code", "language_code", "platform", "confirm_paid"}})
	count := map[string]any{"type": []string{"integer", "null"}, "format": "int64", "minimum": 0, "maximum": 9007199254740991}
	selection["no_data"] = map[string]any{"type": "boolean", "description": "True if the provider returned no matching row. Both metrics are null in that case. A measured zero is a number."}
	selection["team_id"] = id
	selection["mentions"] = count
	selection["ai_search_volume"] = count
	selection["cost_usd"] = map[string]any{"type": "number", "minimum": 0}
	citationOutput := map[string]any{"type": "object", "additionalProperties": false, "properties": selection,
		"required": []string{"team_id", "revision", "site_id", "domain", "location_code", "language_code", "platform", "no_data", "mentions", "ai_search_volume", "cost_usd"}}
	citationResponses := responses(citationOutput, true, true)
	citationResponses["200"] = jsonSchemaResp("Source citations, estimated AI search volume and provider-reported task cost in USD for one exact market.", citationOutput)
	citationResponses["409"] = failure("Connection, domain or site state changed, or this confirmation was already used. Check provider billing before another lookup.", "stale_revision", "duplicate_request")
	citationResponses["502"] = failure("Unverified or missing result. A charge may still have occurred.", "provider_unavailable")

	promptItem := map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"question", "ai_search_volume", "cited_url", "source_title"},
		"properties": map[string]any{
			"question":         map[string]any{"type": "string", "minLength": 1, "maxLength": 500},
			"ai_search_volume": map[string]any{"type": "integer", "format": "int64", "minimum": 0, "maximum": 9007199254740991},
			"cited_url":        map[string]any{"type": "string", "maxLength": 1024},
			"source_title":     map[string]any{"type": "string", "maxLength": 200},
		},
	}
	promptInput := maps.Clone(citationInput)
	promptInput["limit"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 25, "default": 10}
	promptRequest := jsonBody(map[string]any{"type": "object", "additionalProperties": false, "properties": promptInput,
		"required": []string{"revision", "request_id", "site_id", "domain", "location_code", "language_code", "platform", "confirm_paid"}})
	promptOutput := map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"team_id", "revision", "site_id", "domain", "location_code", "language_code", "platform", "total_count", "prompts", "cost_usd"},
		"properties": map[string]any{
			"team_id": id, "revision": id, "site_id": id, "domain": selection["domain"],
			"location_code": selection["location_code"], "language_code": selection["language_code"], "platform": selection["platform"],
			"total_count": map[string]any{"type": "integer", "format": "int64", "minimum": 0},
			"prompts":     map[string]any{"type": "array", "maxItems": 25, "items": promptItem},
			"cost_usd":    selection["cost_usd"],
		},
	}
	promptResponses := responses(promptOutput, true, true)
	promptResponses["200"] = jsonSchemaResp("Top cited AI prompts and provider-reported task cost in USD for one exact market.", promptOutput)
	promptResponses["409"] = citationResponses["409"]
	promptResponses["502"] = citationResponses["502"]

	monthlyPoint := map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"year", "month", "ai_search_volume"},
		"properties": map[string]any{
			"year":             map[string]any{"type": "integer", "minimum": 2000, "maximum": 2100},
			"month":            map[string]any{"type": "integer", "minimum": 1, "maximum": 12},
			"ai_search_volume": map[string]any{"type": "integer", "format": "int64", "minimum": 0, "maximum": 9007199254740991},
		},
	}
	keywordVolumeItem := map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"keyword", "ai_search_volume", "monthly"},
		"properties": map[string]any{
			"keyword":          map[string]any{"type": "string", "minLength": 1, "maxLength": 250},
			"ai_search_volume": map[string]any{"type": "integer", "format": "int64", "minimum": 0, "maximum": 9007199254740991},
			"monthly":          map[string]any{"type": "array", "maxItems": 12, "items": monthlyPoint},
		},
	}
	keywordVolumeRequest := jsonBody(map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"revision", "request_id", "site_id", "domain", "location_code", "language_code", "keywords", "confirm_paid"},
		"properties": map[string]any{
			"revision": id, "request_id": id, "site_id": id, "domain": selection["domain"],
			"location_code": selection["location_code"], "language_code": selection["language_code"],
			"keywords":     map[string]any{"type": "array", "minItems": 1, "maxItems": 100, "items": map[string]any{"type": "string", "minLength": 1, "maxLength": 250}},
			"confirm_paid": map[string]any{"type": "boolean", "const": true},
		},
	})
	keywordVolumeOutput := map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"team_id", "revision", "site_id", "domain", "location_code", "language_code", "items", "cost_usd"},
		"properties": map[string]any{
			"team_id": id, "revision": id, "site_id": id, "domain": selection["domain"],
			"location_code": selection["location_code"], "language_code": selection["language_code"],
			"items":    map[string]any{"type": "array", "maxItems": 100, "items": keywordVolumeItem},
			"cost_usd": selection["cost_usd"],
		},
	}
	keywordVolumeResponses := responses(keywordVolumeOutput, true, true)
	keywordVolumeResponses["200"] = jsonSchemaResp("AI search volume and 12-month trend per keyword plus provider-reported task cost in USD.", keywordVolumeOutput)
	keywordVolumeResponses["409"] = citationResponses["409"]
	keywordVolumeResponses["502"] = citationResponses["502"]

	return map[string]any{
		"/api/sites/{id}/dataforseo/citations":      dataForSEOCitationHistoryPath(selection),
		"/api/sites/{id}/dataforseo/prompts":        dataForSEOPromptsHistoryPath(selection, promptItem),
		"/api/sites/{id}/dataforseo/keyword-volume": dataForSEOKeywordVolumeHistoryPath(selection, monthlyPoint),
		base + "/citations": map[string]any{
			"post": op([]string{"Integrations"}, "Check AI source citations", access+"Also requires site.manage_team on the selected site. Confirm a paid lookup with a fresh request UUID. After a free market check, sends one domain, market and platform to DataForSEO LLM Mentions Target Metrics Lite with source-only matching and a one-row limit. Records the request ID for duplicate protection in the team audit log. Validated results become available to site viewers for up to 90 days, limited to the latest 100 checks per site. Cost is returned only to the caller. An interrupted or failed response can still incur a charge. Never retry automatically.", secCookie(), []any{team}, citationRequest, citationResponses),
		},
		base + "/prompts": map[string]any{
			"post": op([]string{"Integrations"}, "Check cited AI prompts", access+"Also requires site.manage_team on the selected site. Confirm a paid lookup with a fresh request UUID. Sends one domain, market, platform and limit (up to 25) to DataForSEO LLM Mentions Search Mentions with source-only matching. Discards raw LLM answers and saves validated prompts and cited URLs locally for up to 90 days. Cost is returned only to the caller.", secCookie(), []any{team}, promptRequest, promptResponses),
		},
		base + "/keyword-volume": map[string]any{
			"post": op([]string{"Integrations"}, "Enrich queries with AI search volume", access+"Also requires site.manage_team on the selected site. Confirm a paid lookup with a fresh request UUID. Sends up to 100 keywords and one market to DataForSEO AI Keyword Data Search Volume and saves validated monthly volumes locally for up to 90 days. Cost is returned only to the caller.", secCookie(), []any{team}, keywordVolumeRequest, keywordVolumeResponses),
		},
		base + "/status": map[string]any{
			"get": op([]string{"Integrations"}, "Get DataForSEO status", access+"Reads local status without contacting DataForSEO.", secCookie(), []any{team}, nil, responses(status, false, false)),
		},
		base + "/test": map[string]any{
			"post": op([]string{"Integrations"}, "Test DataForSEO credentials", access+check+"Does not save credentials or change connection status.", secCookie(), []any{team}, credentials, responses(test, true, true)),
		},
		base + "/markets": map[string]any{
			"post": op([]string{"Integrations"}, "Load DataForSEO markets", access+"On explicit request, uses the saved connection and latest revision for one free locations and languages lookup. Sends no site data and leaves connection status unchanged.", secCookie(), []any{team}, marketRequest, marketResponses),
		},
		base: map[string]any{
			"put":    op([]string{"Integrations"}, "Save or replace DataForSEO credentials", access+check+"Encrypts and replaces the team connection only after successful validation.", secCookie(), []any{team}, credentials, responses(status, true, true)),
			"delete": op([]string{"Integrations"}, "Disconnect DataForSEO", access+"Requires an existing connection and the latest revision. Clears both stored credentials locally, even after key loss or rotation. Does not decrypt credentials, contact DataForSEO or revoke provider access.", secCookie(), []any{team, revision}, nil, responses(status, true, false)),
		},
	}
}

func dataForSEOCitationHistoryPath(selection map[string]any) map[string]any {
	timestamp := map[string]any{"type": "string", "format": "date-time"}
	params := []any{
		paramRef("#/components/parameters/siteID"),
		map[string]any{"name": "from", "in": "query", "required": true, "description": "Inclusive capture time.", "schema": timestamp},
		map[string]any{"name": "to", "in": "query", "required": true, "description": "Exclusive capture time, at most 90 days after from.", "schema": timestamp},
		map[string]any{"name": "platform", "in": "query", "schema": selection["platform"]},
		map[string]any{"name": "location_code", "in": "query", "schema": selection["location_code"]},
		map[string]any{"name": "language_code", "in": "query", "schema": selection["language_code"]},
		map[string]any{"name": "limit", "in": "query", "schema": map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "default": 30}},
	}
	snapshot := map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"captured_at", "platform", "location_code", "language_code", "no_data", "mentions", "ai_search_volume"},
		"properties": map[string]any{
			"captured_at": timestamp, "platform": selection["platform"], "location_code": selection["location_code"],
			"language_code": selection["language_code"], "no_data": selection["no_data"],
			"mentions": selection["mentions"], "ai_search_volume": selection["ai_search_volume"],
		},
	}
	report := map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"snapshots", "truncated"},
		"properties": map[string]any{
			"snapshots": map[string]any{"type": "array", "maxItems": 100, "items": snapshot},
			"truncated": map[string]any{"type": "boolean", "description": "More matching snapshots are available than the requested limit."},
		},
	}
	const description = "Requires site.view. Reads local source-only observations for the site's current domain and team connection, newest first. No provider requests or charges. Each snapshot measures one market at lookup time. Do not sum repeated checks. At most the latest 100 checks per site are visible within 90 days. Expired rows are pruned on the next successful check. Replacing or disconnecting credentials, transferring or renaming the site, resetting statistics or deleting the site clears its history."
	return map[string]any{
		"get": op([]string{"Sites"}, "Read saved DataForSEO AI source citations", description, secAnyAuth(), params, nil, map[string]any{
			"200": jsonSchemaResp("Saved AI source citation snapshots", report),
			"400": desc("Invalid site, time window or filter"),
			"401": desc("Authentication required"),
			"403": desc("Site access denied"),
			"429": desc("Too many requests"),
			"503": desc("Local store unavailable"),
		}),
	}
}

func dataForSEOPromptsHistoryPath(selection, promptItem map[string]any) map[string]any {
	timestamp := map[string]any{"type": "string", "format": "date-time"}
	rowProps := maps.Clone(promptItem["properties"].(map[string]any))
	rowProps["captured_at"] = timestamp
	rowProps["platform"] = selection["platform"]
	rowProps["location_code"] = selection["location_code"]
	rowProps["language_code"] = selection["language_code"]
	row := map[string]any{
		"type": "object", "additionalProperties": false,
		"required":   []string{"captured_at", "platform", "location_code", "language_code", "question", "ai_search_volume", "cited_url", "source_title"},
		"properties": rowProps,
	}
	report := map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"prompts"},
		"properties": map[string]any{"prompts": map[string]any{"type": "array", "maxItems": 100, "items": row}},
	}
	params := []any{
		paramRef("#/components/parameters/siteID"),
		map[string]any{"name": "platform", "in": "query", "schema": selection["platform"]},
		map[string]any{"name": "limit", "in": "query", "schema": map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "default": 50}},
	}
	return map[string]any{
		"get": op([]string{"Sites"}, "Read saved DataForSEO cited AI prompts", "Requires site.view. Reads local saved cited prompts for the site's current domain and active connection revision. No provider requests or charges.", secAnyAuth(), params, nil, map[string]any{
			"200": jsonSchemaResp("Saved cited AI prompts", report),
			"400": desc("Invalid site or filter"),
			"401": desc("Authentication required"),
			"403": desc("Site access denied"),
			"429": desc("Too many requests"),
			"503": desc("Local store unavailable"),
		}),
	}
}

func dataForSEOKeywordVolumeHistoryPath(selection, monthlyPoint map[string]any) map[string]any {
	timestamp := map[string]any{"type": "string", "format": "date-time"}
	row := map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"keyword", "location_code", "language_code", "ai_search_volume", "monthly", "captured_at"},
		"properties": map[string]any{
			"keyword":          map[string]any{"type": "string", "minLength": 1, "maxLength": 250},
			"location_code":    selection["location_code"],
			"language_code":    selection["language_code"],
			"ai_search_volume": map[string]any{"type": "integer", "format": "int64", "minimum": 0, "maximum": 9007199254740991},
			"monthly":          map[string]any{"type": "array", "maxItems": 12, "items": monthlyPoint},
			"captured_at":      timestamp,
		},
	}
	report := map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"items"},
		"properties": map[string]any{"items": map[string]any{"type": "array", "maxItems": 500, "items": row}},
	}
	params := []any{
		paramRef("#/components/parameters/siteID"),
		map[string]any{"name": "location_code", "in": "query", "schema": selection["location_code"]},
		map[string]any{"name": "language_code", "in": "query", "schema": selection["language_code"]},
		map[string]any{"name": "limit", "in": "query", "schema": map[string]any{"type": "integer", "minimum": 1, "maximum": 500, "default": 250}},
	}
	return map[string]any{
		"get": op([]string{"Sites"}, "Read saved DataForSEO AI keyword volumes", "Requires site.view. Reads local saved AI search volumes for the site's current domain and active connection revision. No provider requests or charges.", secAnyAuth(), params, nil, map[string]any{
			"200": jsonSchemaResp("Saved AI keyword search volumes", report),
			"400": desc("Invalid site or filter"),
			"401": desc("Authentication required"),
			"403": desc("Site access denied"),
			"429": desc("Too many requests"),
			"503": desc("Local store unavailable"),
		}),
	}
}
