package system

import (
	"strings"

	"hitkeep/exportfmt"
)

var ordinaryExportFormats = strings.Join(exportfmt.SupportedFormats(), ", ")

func exportFileResponse() map[string]any {
	content := make(map[string]any)
	for _, format := range exportfmt.SupportedFormats() {
		mediaType, _, _ := strings.Cut(exportfmt.ContentType(format), ";")
		content[mediaType] = map[string]any{"schema": map[string]any{"type": "string", "format": "binary"}}
	}
	return map[string]any{"description": "Private file attachment. Gzip files retain their compression. Both Parquet codecs use the .parquet extension.", "content": content}
}

func exportResponses() map[string]any {
	return map[string]any{
		"200": exportFileResponse(),
		"400": desc("Invalid or unsupported export parameter"),
		"401": desc("Authentication required"),
		"403": desc("Insufficient permission"),
		"500": desc("File generation failed. Discard any interrupted download."),
		"503": desc("Service unavailable"),
	}
}

func sharedExportResponses() map[string]any {
	return map[string]any{
		"200": exportFileResponse(),
		"400": desc("Invalid or unsupported export parameter"),
		"404": desc("Share unavailable"),
		"500": desc("File generation failed. Discard any interrupted download."),
		"413": desc("Shared tsv, csv.gz, ndjson.gz and parquet-zstd downloads are limited to 256 MiB."),
	}
}

func openAPIV1Parameters() map[string]any {
	return map[string]any{
		"siteID":       map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string", "format": "uuid"}},
		"goalID":       map[string]any{"name": "goalID", "in": "path", "required": true, "schema": map[string]any{"type": "string", "format": "uuid"}},
		"annotationID": map[string]any{"name": "annotationID", "in": "path", "required": true, "schema": map[string]any{"type": "string", "format": "uuid"}},
		"segmentID":    map[string]any{"name": "segmentID", "in": "path", "required": true, "schema": map[string]any{"type": "string", "format": "uuid"}},
		"funnelID":     map[string]any{"name": "funnelID", "in": "path", "required": true, "schema": map[string]any{"type": "string", "format": "uuid"}},
		"qrID":         map[string]any{"name": "qrID", "in": "path", "required": true, "schema": map[string]any{"type": "string", "format": "uuid"}},
		"shareID":      map[string]any{"name": "shareID", "in": "path", "required": true, "schema": map[string]any{"type": "string", "format": "uuid"}},
		"ruleID":       map[string]any{"name": "ruleID", "in": "path", "required": true, "schema": map[string]any{"type": "string", "format": "uuid"}},
		"userID":       map[string]any{"name": "userId", "in": "path", "required": true, "schema": map[string]any{"type": "string", "format": "uuid"}},
		"teamID":       map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string", "format": "uuid"}},
		"trackingDomainID": map[string]any{
			"name": "domainId", "in": "path", "required": true, "schema": map[string]any{"type": "string", "format": "uuid"},
		},
		"adminUserID":     map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string", "format": "uuid"}},
		"apiClientID":     map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string", "format": "uuid"}},
		"teamAPIClientID": map[string]any{"name": "clientId", "in": "path", "required": true, "schema": map[string]any{"type": "string", "format": "uuid"}},
		"passkeyID":       map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string", "format": "uuid"}},
		"token":           map[string]any{"name": "token", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
		"domain":          map[string]any{"name": "domain", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
		"from":            map[string]any{"name": "from", "in": "query", "schema": map[string]any{"type": "string", "format": "date-time"}},
		"to":              map[string]any{"name": "to", "in": "query", "schema": map[string]any{"type": "string", "format": "date-time"}},
		"limit":           map[string]any{"name": "limit", "in": "query", "schema": map[string]any{"type": "integer", "minimum": 1, "maximum": 100}},
		"offset":          map[string]any{"name": "offset", "in": "query", "schema": map[string]any{"type": "integer", "minimum": 0}},
		"query":           map[string]any{"name": "q", "in": "query", "schema": map[string]any{"type": "string"}},
		"sort":            map[string]any{"name": "sort", "in": "query", "schema": map[string]any{"type": "string", "enum": []string{"timestamp", "path", "referrer", "device"}, "default": "timestamp"}},
		"order":           map[string]any{"name": "order", "in": "query", "schema": map[string]any{"type": "string", "enum": []string{"asc", "desc"}, "default": "desc"}},
		"statsView":       map[string]any{"name": "view", "in": "query", "description": "Use utm for the campaign overview. It returns the traffic chart, pageview and session metrics, paid-signal counts, and up to ten nonblank values per UTM field. UTM filters match the entered value literally.", "schema": map[string]any{"type": "string", "enum": []string{"utm"}}},
		"filter":          map[string]any{"name": "filter", "in": "query", "description": "Repeat type:value or type[operator]:value to AND rules. All dimensions support eq (default) and neq. Path, landing, entry_source, hostname, referrer, referrer_host, city, provider and UTM fields also support case-insensitive literal contains and not_contains. Supported types: path, channel, entry_source, landing, hostname, referrer, referrer_host, device, country, city, provider, asn, browser, language, ai_bot, ai_bot_category, ai_source, utm_campaign, utm_content, utm_medium, utm_source, utm_term, qr_code_id.", "style": "form", "explode": true, "schema": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}},
		"filterType":      map[string]any{"name": "filter_type", "in": "query", "schema": map[string]any{"type": "string"}},
		"filterValue":     map[string]any{"name": "filter_value", "in": "query", "schema": map[string]any{"type": "string"}},
		"eventName":       map[string]any{"name": "event_name", "in": "query", "required": true, "schema": map[string]any{"type": "string"}},
		"eventPropertyKey": map[string]any{
			"name": "property_key",
			"in":   "query",
			"schema": map[string]any{
				"type": "string",
			},
		},
		"eventPropertyKeyRequired": map[string]any{"name": "property_key", "in": "query", "required": true, "schema": map[string]any{"type": "string"}},
		"eventPropertyValue":       map[string]any{"name": "property_value", "in": "query", "schema": map[string]any{"type": "string"}},
		"eventDimensionKey": map[string]any{
			"name":        "dimension_key",
			"in":          "query",
			"deprecated":  true,
			"description": "Deprecated single event dimension filter. Prefer repeatable filter=type:value.",
			"schema":      map[string]any{"type": "string", "enum": []string{"path", "hostname", "referrer", "referrer_host", "device", "country", "city", "provider", "asn", "browser", "language", "utm_campaign", "utm_content", "utm_medium", "utm_source", "utm_term"}},
		},
		"eventDimensionValue": map[string]any{
			"name":        "dimension_value",
			"in":          "query",
			"deprecated":  true,
			"description": "Deprecated single event dimension value. Requires dimension_key.",
			"schema":      map[string]any{"type": "string"},
		},
		"itemID":   map[string]any{"name": "item_id", "in": "query", "schema": map[string]any{"type": "string"}},
		"itemName": map[string]any{"name": "item_name", "in": "query", "schema": map[string]any{"type": "string"}},
		"webVitalMetric": map[string]any{
			"name":        "metric",
			"in":          "query",
			"description": "Web Vital metric.",
			"schema":      map[string]any{"type": "string", "enum": []string{"LCP", "INP", "CLS", "FCP", "TTFB"}},
		},
		"webVitalPath": map[string]any{"name": "path", "in": "query", "schema": map[string]any{"type": "string"}, "description": "Exact normalized page path."},
		"webVitalRating": map[string]any{
			"name":        "rating",
			"in":          "query",
			"description": "Web Vital threshold rating.",
			"schema":      map[string]any{"type": "string", "enum": []string{"good", "needs_improvement", "poor"}},
		},
		"goalIDQuery":   map[string]any{"name": "goal_id", "in": "query", "description": "Repeatable goal definition UUID used to select matching-session cohorts.", "schema": map[string]any{"type": "array", "items": map[string]any{"type": "string", "format": "uuid"}}},
		"funnelIDQuery": map[string]any{"name": "funnel_id", "in": "query", "description": "Repeatable funnel definition UUID used to select first-step session cohorts.", "schema": map[string]any{"type": "array", "items": map[string]any{"type": "string", "format": "uuid"}}},
		"format": map[string]any{
			"name":        "format",
			"in":          "query",
			"description": "Choose from " + ordinaryExportFormats + ". Takeout defaults to xlsx. Hit and AI exports default to csv. Standard parquet uses Snappy. Choose parquet-zstd for Zstandard. Omit format for the default. Unsupported formats and invalid date ranges return 400.",
			"schema":      map[string]any{"type": "string", "enum": exportfmt.SupportedFormats()},
		},
		"avatarSize":              map[string]any{"name": "s", "in": "query", "schema": map[string]any{"type": "integer", "minimum": 32, "maximum": 256}},
		"reportID":                map[string]any{"name": "report_id", "in": "path", "required": true, "schema": map[string]any{"type": "string", "format": "uuid"}, "description": "Report definition UUID."},
		"reportRunID":             map[string]any{"name": "run_id", "in": "path", "required": true, "schema": map[string]any{"type": "string", "format": "uuid"}, "description": "Report run UUID."},
		"reportRecipientID":       map[string]any{"name": "recipient_id", "in": "path", "required": true, "schema": map[string]any{"type": "string", "format": "uuid"}, "description": "Stable report recipient UUID."},
		"reportConfirmationToken": map[string]any{"name": "opaque_token", "in": "path", "required": true, "schema": map[string]any{"type": "string"}, "description": "Single-use opaque report-recipient confirmation token."},
		"unsubscribeToken":        map[string]any{"name": "opaque_token", "in": "path", "required": true, "schema": map[string]any{"type": "string"}, "description": "Opaque signed unsubscribe token."},
	}
}
