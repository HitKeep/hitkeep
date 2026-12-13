package system

func searchConsoleLandingsOp() map[string]any {
	description := "On request, read HitKeep sessions for one saved page and 1–90 complete Pacific dates. Requires site view access. " +
		"All tracked traffic on the normalized site host and path counts, independently of Search filters. " +
		"HitKeep groups www with the bare host and ignores URL parameters for entry paths. " +
		"No visitor is attributed to a Google click or query. Imported counts are excluded. " +
		"Require the exact page on the current mapping, full untruncated overall pages coverage, no conflicting saved variant, " +
		"retained native history before the period, known site hostnames, activity each day and an observed path. " +
		"Only sessions starting in the period count. Count later actions within that period only. " +
		"Omit all other filters, including the query header. Duplicate, empty and unknown parameters are invalid."
	date := map[string]any{"type": "string", "format": "date"}
	id := map[string]any{"type": "string", "format": "uuid"}
	params := []any{
		paramRef("#/components/parameters/siteID"),
		map[string]any{"name": "from", "in": "query", "required": true, "description": "First Pacific calendar date.", "schema": date},
		map[string]any{"name": "to", "in": "query", "required": true, "description": "Last Pacific calendar date.", "schema": date},
		map[string]any{"name": "mapping_revision", "in": "query", "required": true, "description": "Original opaque revision from the performance response.", "schema": id},
		map[string]any{"name": "goal_id", "in": "query", "description": "Optional current path or event goal of this site.", "schema": id},
		map[string]any{
			"name": "X-HitKeep-Search-Page", "in": "header", "required": true,
			"description": "Exact HTTP(S) page URL without credentials, ports, query, fragment or path escapes, encoded as unpadded base64url of 1–4096 UTF-8 bytes. Keep this value out of URLs and logs.",
			"schema":      map[string]any{"type": "string", "pattern": "^[A-Za-z0-9_-]+$", "minLength": 2, "maxLength": 5462},
		},
	}
	responses := privateSearchConsoleResponses("Tracked landing outcomes", "#/components/schemas/SearchConsoleLandings")
	responses["400"] = searchConsoleReportError("Invalid dates, selection or goal parameters")
	responses["404"] = searchConsoleReportError("Goal unavailable for this site")
	responses["412"] = searchConsoleReportError("Site or mapping changed or unavailable")
	responses["422"] = searchConsoleReportError("Page cannot be uniquely matched or coverage is insufficient. No measured zero.")
	return op([]string{"Reports"}, "Get tracked landing outcomes", description, secAnyAuth(), params, nil, responses)
}

func openAPIV1SearchConsoleLandingSchemas() map[string]any {
	date := map[string]any{"type": "string", "format": "date"}
	period := map[string]any{"$ref": "#/components/schemas/SearchConsoleLandingPeriod"}
	return map[string]any{
		"SearchConsoleLandings": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"mapping_revision": map[string]any{"type": "string", "format": "uuid"},
				"data_source":      map[string]any{"type": "string", "const": "hitkeep"},
				"goal_id":          map[string]any{"type": []string{"string", "null"}, "format": "uuid"},
				"current":          period,
				"previous": map[string]any{
					"description": "The immediately preceding equal number of Pacific dates. Null when evidence is insufficient for a comparison.",
					"anyOf":       []any{period, map[string]any{"type": "null"}},
				},
			},
			"required": []string{"mapping_revision", "data_source", "goal_id", "current", "previous"},
		},
		"SearchConsoleLandingPeriod": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"from":              date,
				"to":                date,
				"sessions":          map[string]any{"type": "integer", "minimum": 0, "description": "Sessions whose first recorded hit landed on the selected site and path."},
				"one_page_sessions": map[string]any{"type": "integer", "minimum": 0, "description": "Entry sessions with exactly one recorded hit during the period."},
				"one_page_rate":     map[string]any{"type": []string{"number", "null"}, "minimum": 0, "maximum": 1, "description": "Fraction of entry sessions with one hit, or null for no entries."},
				"goal_sessions":     map[string]any{"type": []string{"integer", "null"}, "minimum": 0, "description": "Distinct entry sessions matching the selected goal strictly after entry. Null without a goal."},
			},
			"required": []string{"from", "to", "sessions", "one_page_sessions", "one_page_rate", "goal_sessions"},
		},
	}
}
