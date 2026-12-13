package system

import "hitkeep/database"

func searchConsolePerformanceOp() map[string]any {
	description := "Read the current mapping's published final Web data locally. Requires site view access. " +
		"Use 1–90 inclusive Pacific dates. The overview and daily series use property totals unless filtered. " +
		"Exact filters apply together. Each panel selects its narrowest available dataset. " +
		"Appearance is an unfiltered overall table only. Its categories overlap. " +
		"Generative AI is a subset of overall from 2026-05-18. Its tables are pages, countries and devices. " +
		"Use a page filter or combine country and device filters. Never combine a page table or filter with a country or device table or filter in this scope. " +
		"Country and device breakdowns use the audience dataset. Generative AI has no query, appearance or position. " +
		"Sorting and pagination require a table. Omit unused parameters. Duplicate, empty and unknown parameters are invalid."
	date := map[string]any{"type": "string", "format": "date"}
	params := []any{
		paramRef("#/components/parameters/siteID"),
		map[string]any{"name": "from", "in": "query", "required": true, "description": "First Pacific calendar date.", "schema": date},
		map[string]any{"name": "to", "in": "query", "required": true, "description": "Last Pacific calendar date.", "schema": date},
		map[string]any{"name": "scope", "in": "query", "schema": map[string]any{"type": "string", "enum": []string{"overall", "generativeAi"}, "default": "overall"}},
		map[string]any{"name": "table", "in": "query", "description": "Select one table or omit for the overview and series alone.", "schema": performanceTableNameSchema()},
		map[string]any{"name": "X-HitKeep-Search-Query", "in": "header", "description": "Exact overall query filter, encoded as unpadded base64url of 1–2048 UTF-8 bytes without control characters. Keep sensitive values out of URLs and logs.", "schema": map[string]any{"type": "string", "pattern": "^[A-Za-z0-9_-]+$", "minLength": 2, "maxLength": 2731}},
		map[string]any{"name": "X-HitKeep-Search-Page", "in": "header", "description": "Exact HTTP or HTTPS page URL without credentials, encoded as unpadded base64url of up to 4096 UTF-8 bytes. Keep sensitive values out of URLs and logs.", "schema": map[string]any{"type": "string", "pattern": "^[A-Za-z0-9_-]+$", "minLength": 2, "maxLength": 5462}},
		map[string]any{"name": "country", "in": "query", "description": "Two- or three-letter country code, case insensitive.", "schema": map[string]any{"type": "string", "pattern": "^[a-zA-Z]{2,3}$"}},
		map[string]any{"name": "device", "in": "query", "description": "Device type, case insensitive.", "schema": map[string]any{"type": "string", "pattern": "^([Dd][Ee][Ss][Kk][Tt][Oo][Pp]|[Mm][Oo][Bb][Ii][Ll][Ee]|[Tt][Aa][Bb][Ll][Ee][Tt])$"}},
		map[string]any{"name": "sort", "in": "query", "description": "average_position is available only for overall. Nulls sort last. Metric ties use ascending value.", "schema": map[string]any{"type": "string", "enum": []string{"clicks", "impressions", "ctr", "average_position", "value"}, "default": "clicks"}},
		map[string]any{"name": "direction", "in": "query", "schema": map[string]any{"type": "string", "enum": []string{"asc", "desc"}, "default": "desc"}},
		map[string]any{"name": "limit", "in": "query", "schema": map[string]any{"type": "integer", "enum": []int{25, 50, 100}, "default": 25}},
		map[string]any{"name": "offset", "in": "query", "schema": map[string]any{"type": "integer", "minimum": 0, "maximum": database.SearchConsolePerformanceMaxOffset, "default": 0}},
	}
	responses := privateSearchConsoleResponses("Search Console performance", "#/components/schemas/SearchConsolePerformance")
	responses["400"] = searchConsoleReportError("Invalid dates, filters or table parameters")
	responses["412"] = searchConsoleReportError("Search Console property is unmapped or the mapping changed")
	return op([]string{"Reports"}, "Get Search Console performance", description, secAnyAuth(), params, nil, responses)
}

func searchConsoleReportError(message string) map[string]any {
	return map[string]any{
		"description": message,
		"content":     map[string]any{"text/plain": map[string]any{"schema": map[string]any{"type": "string"}}},
	}
}

func privateSearchConsoleResponses(description, ref string) map[string]any {
	ok := jsonRefResp(description, ref)
	ok["headers"] = map[string]any{"Cache-Control": map[string]any{"schema": map[string]any{"type": "string", "const": "private, no-store"}}}
	unavailable := searchConsoleReportError("Service or database unavailable")
	unavailable["content"].(map[string]any)["application/json"] = map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/DatabaseUnavailable"}}
	return map[string]any{
		"200": ok,
		"401": searchConsoleReportError("Unauthorized"),
		"403": searchConsoleReportError("Access denied"),
		"429": searchConsoleReportError("Too many requests"),
		"500": searchConsoleReportError("Report unavailable"),
		"503": unavailable,
	}
}

func performanceTableNameSchema() map[string]any {
	return map[string]any{"type": "string", "enum": []string{"queries", "pages", "countries", "devices", "appearance"}}
}

func openAPIV1SearchConsolePerformanceSchemas() map[string]any {
	date := map[string]any{"type": "string", "format": "date"}
	timestamp := map[string]any{"type": []string{"string", "null"}, "format": "date-time"}
	count := map[string]any{"type": "integer", "minimum": 0}
	coverage := map[string]any{"$ref": "#/components/schemas/SearchConsolePerformanceCoverage"}
	metrics := map[string]any{"$ref": "#/components/schemas/SearchConsolePerformanceMetrics"}
	optionalMetrics := map[string]any{"anyOf": []any{metrics, map[string]any{"type": "null"}}}
	return map[string]any{
		"SearchConsolePerformance": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"mapping_revision": map[string]any{"type": "string", "format": "uuid", "description": "Opaque version of the property and Google grant used for this report."},
				"data_source":      map[string]any{"type": "string", "const": "google_search_console"},
				"scope":            map[string]any{"type": "string", "enum": []string{"overall", "generativeAi"}},
				"from":             date,
				"to":               date,
				"coverage":         coverage,
				"overview":         optionalMetrics,
				"series":           map[string]any{"type": "array", "minItems": 1, "maxItems": 90, "items": map[string]any{"$ref": "#/components/schemas/SearchConsolePerformancePoint"}},
				"previous": map[string]any{
					"type": []string{"object", "null"}, "description": "Immediately preceding equal-length overview only when both periods have full, comparable coverage. A missing comparison implies no change estimate.",
					"properties": map[string]any{"from": date, "to": date, "overview": metrics},
					"required":   []string{"from", "to", "overview"},
				},
				"table": map[string]any{"anyOf": []any{map[string]any{"$ref": "#/components/schemas/SearchConsolePerformanceTable"}, map[string]any{"type": "null"}}},
			},
			"required": []string{"mapping_revision", "data_source", "scope", "from", "to", "coverage", "overview", "series", "previous", "table"},
		},
		"SearchConsolePerformanceMetrics": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"clicks":           count,
				"impressions":      count,
				"ctr":              map[string]any{"type": []string{"number", "null"}, "description": "Clicks divided by impressions, null without impressions."},
				"average_position": map[string]any{"type": []string{"number", "null"}, "description": "Weighted by impressions with known position. Null when unavailable and always for generative AI."},
			},
			"required": []string{"clicks", "impressions", "ctr", "average_position"},
		},
		"SearchConsolePerformancePoint": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"date":    date,
				"status":  map[string]any{"type": "string", "enum": []string{"available", "empty", "missing", "unsupported", "no_match"}, "description": "Empty means a successful response with no rows. Empty counts are zero only when the same import had already observed a later final property day in this scope. Otherwise metrics are null and coverage is partial. Missing, unsupported and no matching returned row also have null metrics."},
				"metrics": optionalMetrics,
			},
			"required": []string{"date", "status", "metrics"},
		},
		"SearchConsolePerformanceCoverage": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"dataset":           map[string]any{"type": "string", "enum": []string{"property", "queries", "pages", "countries", "devices", "audience", "appearance", "detail"}},
				"covered_days":      count,
				"missing_days":      count,
				"unsupported_days":  count,
				"empty_days":        map[string]any{"type": "integer", "minimum": 0, "description": "Covered days with no returned rows before filtering."},
				"truncated":         map[string]any{"type": "boolean", "description": "At least one covered day reached the import row limit."},
				"partial":           map[string]any{"type": "boolean", "description": "Coverage gaps, unconfirmed empty responses, truncation, unmatched filter days in the overview and any table using that dataset, pagination cap or possible omission of anonymous data in queries and detail. Page rows can be omitted even below the import limit."},
				"last_imported_at":  timestamp,
				"last_published_at": timestamp,
			},
			"required": []string{"dataset", "covered_days", "missing_days", "unsupported_days", "empty_days", "truncated", "partial", "last_imported_at", "last_published_at"},
		},
		"SearchConsolePerformanceTable": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name":     performanceTableNameSchema(),
				"limit":    map[string]any{"type": "integer", "enum": []int{25, 50, 100}},
				"offset":   count,
				"has_more": map[string]any{"type": "boolean", "description": "Another page can be requested by adding limit to offset."},
				"coverage": coverage,
				"rows": map[string]any{"type": "array", "maxItems": 100, "items": map[string]any{
					"allOf": []any{metrics, map[string]any{
						"type": "object", "properties": map[string]any{"value": map[string]any{"type": "string"}}, "required": []string{"value"},
					}},
				}},
			},
			"required": []string{"name", "limit", "offset", "has_more", "coverage", "rows"},
		},
	}
}
