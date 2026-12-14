package system

func openAPIMigrationPaths() map[string]any {
	const base = "/api/user/teams/{id}/migrations"
	const item = base + "/{jobID}"
	const access = "Requires the active team's owner and a human session. Only the creator can access a job. Jobs expire after 24 hours. Verified uploads and completed staging files are removed early. "
	id := map[string]any{"type": "string", "format": "uuid"}
	count := map[string]any{"type": "integer", "format": "int64", "minimum": 0}
	timestamp := map[string]any{"type": "string", "format": "date-time"}
	date := map[string]any{"type": "string", "format": "date"}
	team := []any{paramRef("#/components/parameters/teamID")}
	params := []any{team[0], map[string]any{"name": "jobID", "in": "path", "required": true, "schema": id}}
	siteList := map[string]any{"type": "array", "items": map[string]any{"type": "object", "required": []string{"id", "domain", "rows", "status"}, "properties": map[string]any{
		"id": id, "new_site_id": id, "domain": map[string]any{"type": "string"}, "first_day": date, "last_day": date, "rows": count,
		"status": map[string]any{"enum": []string{"ready", "exists", "retention", "completed", "failed"}},
	}}}
	job := map[string]any{"type": "object", "required": []string{"id", "direction", "sites", "size_bytes", "received_bytes", "created_at", "expires_at", "status"}, "properties": map[string]any{
		"id": id, "direction": map[string]any{"enum": []string{"export", "import"}}, "sites": siteList, "size_bytes": count, "received_bytes": count,
		"created_at": timestamp, "expires_at": timestamp, "status": map[string]any{"enum": []string{"uploading", "validating", "review", "running", "ready", "completed", "partial", "failed"}},
	}}
	directory := map[string]any{"type": "object", "required": []string{"jobs", "sites", "max_sites", "retention_days"}, "properties": map[string]any{"jobs": map[string]any{"type": "array", "items": job}, "sites": siteList, "max_sites": count, "retention_days": count}}
	ids := map[string]any{"type": "array", "items": id, "uniqueItems": true, "minItems": 1, "maxItems": 1000}
	create := jsonBody(map[string]any{"oneOf": []any{
		map[string]any{"type": "object", "additionalProperties": false, "required": []string{"direction", "site_ids"}, "properties": map[string]any{"direction": map[string]any{"const": "export"}, "site_ids": ids}},
		map[string]any{"type": "object", "additionalProperties": false, "required": []string{"direction", "size_bytes"}, "properties": map[string]any{"direction": map[string]any{"const": "import"}, "size_bytes": map[string]any{"type": "integer", "format": "int64", "minimum": 1}}},
	}})
	operation := func(title, detail string, p []any, body any, responses map[string]any) map[string]any {
		responses["400"] = desc("Invalid request")
		responses["401"] = desc("Human session required")
		responses["403"] = desc("Active team owner required")
		responses["404"] = desc("Unknown or expired job")
		responses["409"] = desc("Job busy, changed selection or conflicting data")
		responses["413"] = desc("Upload or chunk too large")
		responses["500"] = desc("Migration request failed")
		responses["507"] = desc("Insufficient staging space")
		return op([]string{"Data migration"}, title, access+detail, secCookie(), p, body, responses)
	}
	accepted := func() map[string]any { return map[string]any{"202": jsonSchemaResp("Action started", job)} }
	binary := map[string]any{"schema": map[string]any{"type": "string", "format": "binary"}}
	chunk := map[string]any{"required": true, "content": map[string]any{"application/octet-stream": binary}}
	offset := map[string]any{"name": "offset", "in": "query", "required": true, "schema": count}
	return map[string]any{
		base: map[string]any{
			"get":  operation("List migrations", "Shows eligible sites and destination limits.", team, nil, map[string]any{"200": jsonSchemaResp("Migration directory", directory)}),
			"post": operation("Create a migration", "Select sites for export or declare a HitKeep archive's byte length for upload.", team, create, map[string]any{"201": jsonSchemaResp("Upload created", job), "202": jsonSchemaResp("Export started", job)}),
		},
		item: map[string]any{
			"get":    operation("Check migration progress", "Poll to review verified sites, check conflicts or obtain new site IDs.", params, nil, map[string]any{"200": jsonSchemaResp("Job", job)}),
			"delete": operation("Discard migration files", "Completed sites stay in place.", params, nil, map[string]any{"204": desc("Discarded")}),
		},
		item + "/chunks":   map[string]any{"put": operation("Upload archive bytes", "Send sequential chunks up to 8 MiB. Replay identical chunks to resume.", []any{params[0], params[1], offset}, chunk, map[string]any{"200": jsonSchemaResp("Accepted byte count", job)})},
		item + "/validate": map[string]any{"post": operation("Validate an archive", "Send an empty JSON object after the last chunk. Review creates no sites.", params, jsonBody(map[string]any{"type": "object", "maxProperties": 0, "additionalProperties": false}), accepted())},
		item + "/start":    map[string]any{"post": operation("Import selected sites", "Creates fresh sites. Retry incomplete sites only.", params, jsonBody(map[string]any{"type": "object", "additionalProperties": false, "required": []string{"site_ids"}, "properties": map[string]any{"site_ids": ids}}), accepted())},
		item + "/download": map[string]any{"get": operation("Download a HitKeep archive", "The ZIP contains sensitive unencrypted data. Store it securely.", params, nil, map[string]any{"200": map[string]any{"description": "HitKeep migration package", "content": map[string]any{"application/zip": binary}}})},
	}
}
