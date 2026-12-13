package system

func excludedCrawlersOp() map[string]any {
	description := "Read browser requests excluded by a declared AI crawler product. Requires site.view. " +
		"Use 1–90 inclusive UTC dates. Keeps up to 90 UTC dates including today, subject to site retention. " +
		"Rows cover observed dates and products only. Today is partial. Missing rows do not prove absence. " +
		"These request counts are separate from visitors, citations and AI fetch logs. Crawler identity is self-declared."
	date := func(name string) map[string]any {
		return map[string]any{
			"name": name, "in": "query", "required": true,
			"schema": map[string]any{"type": "string", "format": "date"},
		}
	}
	return op([]string{"Sites"}, "Get excluded AI crawler counts", description, secAnyAuth(), []any{
		paramRef("#/components/parameters/siteID"), date("from"), date("to"),
	}, nil, map[string]any{
		"200": jsonRefResp("Excluded requests by date and crawler product", "#/components/schemas/ExcludedCrawlerReport"),
		"400": desc("Invalid site ID, date range or query parameters"),
		"401": desc("Authentication required"),
		"403": desc("Site view permission required"),
		"500": desc("Could not read counters"),
		"503": desc("Service unavailable on this node"),
	})
}

func openAPIV1ExcludedCrawlerSchemas() map[string]any {
	date := map[string]any{"type": "string", "format": "date"}
	count := map[string]any{"type": "integer", "format": "int64", "minimum": 0}
	return map[string]any{
		"ExcludedCrawlerReport": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"from": date,
				"to":   date,
				"rows": map[string]any{
					"type":        "array",
					"description": "Observed UTC dates and declared products, sorted by date then product.",
					"items":       map[string]any{"$ref": "#/components/schemas/ExcludedCrawlerDay"},
				},
			},
			"required": []string{"from", "to", "rows"},
		},
		"ExcludedCrawlerDay": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"date":         date,
				"product":      map[string]any{"type": "string", "description": "Product name from the AI crawler catalog."},
				"pageviews":    count,
				"events":       count,
				"web_vitals":   count,
				"visible_time": count,
			},
			"required": []string{"date", "product", "pageviews", "events", "web_vitals", "visible_time"},
		},
	}
}
