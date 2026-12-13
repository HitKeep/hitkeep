package system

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
			"available":       map[string]any{"type": "boolean", "description": "Persistent encryption is configured and any stored credentials can be opened. Required for testing, saving and loading markets. Disconnecting an existing connection does not require encryption."},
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
	return map[string]any{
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
