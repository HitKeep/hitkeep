package system

func searchConsoleContextOp() map[string]any {
	description := "Read site-wide HitKeep activity alongside Search Console performance. Requires site view access and the current mapping revision. " +
		"Use 1–90 inclusive Pacific dates ending at least three calendar days before today in Pacific time. " +
		"Only local hits and AI fetch logs count. There is no attribution to Google clicks or queries. " +
		"Filters, including the page and query headers, and unknown, empty or duplicate parameters are invalid. " +
		"Dates without observations or outside full-day site retention have null counts. A day with only fetch logs has a request count alone."
	responses := privateSearchConsoleResponses("Daily site activity", "#/components/schemas/SearchConsoleContext")
	responses["400"] = searchConsoleReportError("Invalid dates, revision or extra filters")
	responses["412"] = searchConsoleReportError("Site or mapping changed or unavailable")
	return op([]string{"Reports"}, "Get site activity alongside Search Console", description, secAnyAuth(), searchConsoleNativeParams(), nil, responses)
}

func openAPIV1SearchConsoleContextSchemas() map[string]any {
	date := map[string]any{"type": "string", "format": "date"}
	count := func(description string) map[string]any {
		return map[string]any{"type": []string{"integer", "null"}, "minimum": 0, "description": description}
	}
	return map[string]any{
		"SearchConsoleContext": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"mapping_revision": map[string]any{"type": "string", "format": "uuid"},
				"from":             date,
				"to":               date,
				"series": map[string]any{
					"type": "array", "minItems": 1, "maxItems": 90,
					"description": "One point per Pacific date in ascending order. A session can count on multiple days.",
					"items":       map[string]any{"$ref": "#/components/schemas/SearchConsoleContextPoint"},
				},
			},
			"required": []string{"mapping_revision", "from", "to", "series"},
		},
		"SearchConsoleContextPoint": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"date":         date,
				"sessions":     count("Distinct sessions with a native hit that day."),
				"ai_referrals": count("Distinct sessions with at least one AI referral that day."),
				"ai_requests":  count("Tracked AI bot hits plus AI fetch log records, as in AI Agents."),
			},
			"required": []string{"date", "sessions", "ai_referrals", "ai_requests"},
		},
	}
}
