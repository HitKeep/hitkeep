package system

import (
	"maps"
	"slices"

	"hitkeep/webhooks"
)

func openAPIV1WebhookSchemas() map[string]any {
	webhookProperties := map[string]any{
		"id":          map[string]any{"type": "string", "format": "uuid"},
		"site_id":     map[string]any{"type": []string{"string", "null"}, "format": "uuid"},
		"scope":       map[string]any{"type": "string", "enum": []string{"instance", "site"}},
		"name":        map[string]any{"type": "string"},
		"description": map[string]any{"type": "string"},
		"url":         map[string]any{"type": "string", "format": "uri"},
		"enabled":     map[string]any{"type": "boolean"},
		"events":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		"created_at":  map[string]any{"type": "string", "format": "date-time"},
		"updated_at":  map[string]any{"type": "string", "format": "date-time"},
	}
	attempt := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id":              map[string]any{"type": "string", "format": "uuid"},
			"attempt_number":  map[string]any{"type": "integer"},
			"status":          map[string]any{"type": "string"},
			"response_status": map[string]any{"type": "integer"},
			"error_code":      map[string]any{"type": "string"},
			"error_message":   map[string]any{"type": "string"},
			"started_at":      map[string]any{"type": "string", "format": "date-time"},
			"completed_at":    map[string]any{"type": "string", "format": "date-time"},
			"next_attempt_at": map[string]any{"type": []string{"string", "null"}, "format": "date-time"},
		},
	}
	schemas := map[string]any{
		"WebhookEventDescriptor": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"type":        map[string]any{"type": "string"},
				"site_scoped": map[string]any{"type": "boolean"},
				"scopes":      map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": []string{"instance", "site"}}},
			},
			"required": []string{"type", "site_scoped", "scopes"},
		},
		"Webhook": map[string]any{
			"type":       "object",
			"properties": webhookProperties,
			"required":   []string{"id", "scope", "name", "description", "url", "enabled", "events", "created_at", "updated_at"},
		},
		"WebhookInput": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name":        map[string]any{"type": "string", "maxLength": 120},
				"description": map[string]any{"type": "string", "maxLength": 500},
				"url":         map[string]any{"type": "string", "format": "uri", "description": "HTTPS destination. Loopback, private, link-local, multicast, and otherwise unsafe addresses are rejected unless development targets are explicitly enabled."},
				"enabled":     map[string]any{"type": "boolean"},
				"events":      map[string]any{"type": "array", "minItems": 1, "uniqueItems": true, "items": map[string]any{"type": "string"}},
			},
			"required": []string{"name", "url", "enabled", "events"},
		},
		"WebhookSecretResponse": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"webhook": map[string]any{"$ref": "#/components/schemas/Webhook"},
				"secret":  map[string]any{"type": "string", "description": "One-time signing secret. It is returned only on creation or rotation."},
			},
			"required": []string{"webhook", "secret"},
		},
		"WebhookTestResponse": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"event_id":     map[string]any{"type": "string", "format": "uuid"},
				"delivery_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string", "format": "uuid"}},
			},
			"required": []string{"event_id", "delivery_ids"},
		},
		"WebhookDeliveryAttempt": attempt,
		"WebhookDelivery": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id":                 map[string]any{"type": "string", "format": "uuid"},
				"event_id":           map[string]any{"type": "string", "format": "uuid"},
				"webhook_id":         map[string]any{"type": "string", "format": "uuid"},
				"site_id":            map[string]any{"type": []string{"string", "null"}, "format": "uuid"},
				"event_type":         map[string]any{"type": "string"},
				"status":             map[string]any{"type": "string", "enum": []string{"pending", "processing", "retrying", "succeeded", "failed"}},
				"attempt_count":      map[string]any{"type": "integer"},
				"next_attempt_at":    map[string]any{"type": []string{"string", "null"}, "format": "date-time"},
				"last_attempt_at":    map[string]any{"type": []string{"string", "null"}, "format": "date-time"},
				"completed_at":       map[string]any{"type": []string{"string", "null"}, "format": "date-time"},
				"response_status":    map[string]any{"type": "integer"},
				"last_error_code":    map[string]any{"type": "string"},
				"last_error_message": map[string]any{"type": "string"},
				"created_at":         map[string]any{"type": "string", "format": "date-time"},
				"attempts":           map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/WebhookDeliveryAttempt"}},
			},
			"required": []string{"id", "event_id", "webhook_id", "event_type", "status", "attempt_count", "created_at", "attempts"},
		},
	}
	addWebhookEventSchemas(schemas)
	return schemas
}

// API response objects are closed by default. Explicitly list optional keys.
func closedSchema(properties map[string]any, optional ...string) map[string]any {
	required := slices.DeleteFunc(slices.Sorted(maps.Keys(properties)), func(key string) bool { return slices.Contains(optional, key) })
	return map[string]any{"type": "object", "additionalProperties": false, "properties": properties, "required": required}
}

func addWebhookEventSchemas(schemas map[string]any) {
	type obj = map[string]any
	str := obj{"type": "string"}
	num := obj{"type": "integer"}
	id := obj{"type": "string", "format": "uuid"}
	stamp := obj{"type": "string", "format": "date-time"}
	null := obj{"type": "null"}
	ref := func(name string) obj { return obj{"$ref": "#/components/schemas/Webhook" + name} }
	change := func(kind obj) obj { return closedSchema(obj{"from": kind, "to": kind}) }
	schemas["WebhookReference"] = closedSchema(obj{"id": id})
	reference := ref("Reference")
	nullable := obj{"oneOf": []any{reference, null}}
	schemas["WebhookSite"] = closedSchema(obj{"id": id, "team_id": id, "domain": str, "data_retention_days": num, "created_at": stamp})
	schemas["WebhookGoal"] = closedSchema(obj{"id": id, "name": str, "type": obj{"enum": []string{"event", "path"}}, "value": str, "created_at": stamp})
	schemas["WebhookTeam"] = closedSchema(obj{"id": id, "name": str, "logo_url": str, "created_at": stamp})
	schemas["WebhookEventSource"] = closedSchema(obj{
		"type": obj{"const": "event"}, "id": id, "session_id": id, "occurred_at": stamp, "name": str,
		"properties": obj{"type": "object", "additionalProperties": true},
	})
	page := obj{"type": obj{"const": "pageview"}, "id": id, "session_id": id, "occurred_at": stamp, "path": str}
	optional := []string{"hostname", "referrer", "utm_source", "utm_medium", "utm_campaign", "utm_term", "utm_content"}
	for _, field := range optional {
		page[field] = str
	}
	schemas["WebhookPageviewSource"] = closedSchema(page, optional...)
	var variants []any
	add := func(event, name string, data obj) {
		schemas["Webhook"+name] = closedSchema(obj{
			"api_version": obj{"type": "string", "pattern": `^\d+\.\d+$`, "examples": []string{"2.22"}},
			"id":          id, "delivery_id": id, "type": obj{"const": event}, "created_at": stamp, "data": closedSchema(data),
		})
		variants = append(variants, ref(name))
	}
	site := ref("Site")
	goal := ref("Goal")
	team := ref("Team")
	add(webhooks.EventSiteCreated, "SiteCreated", obj{"site": site, "actor": nullable})
	add(webhooks.EventSiteDeleted, "SiteDeleted", obj{"site": site, "actor": nullable})
	add(webhooks.EventSiteUpdated, "SiteUpdated", obj{"site": site, "actor": nullable,
		"changes": closedSchema(obj{"domain": change(str), "data_retention_days": change(num)}, "domain", "data_retention_days")})
	add(webhooks.EventGoalCreated, "GoalCreated", obj{"site": reference, "goal": goal, "actor": nullable})
	add(webhooks.EventGoalDeleted, "GoalDeleted", obj{"site": reference, "goal": goal, "actor": nullable})
	add(webhooks.EventGoalUpdated, "GoalUpdated", obj{"site": reference, "goal": goal, "actor": nullable,
		"changes": closedSchema(obj{"name": change(str), "type": change(str), "value": change(str)}, "name", "type", "value")})
	add(webhooks.EventGoalConverted, "GoalConverted", obj{"site": reference, "goal": goal, "actor": null,
		"source": obj{"oneOf": []any{ref("EventSource"), ref("PageviewSource")}}})
	job := obj{"id": id, "provider": str, "status": obj{"const": "completed"}, "rows_imported": num,
		"created_at": stamp, "started_at": stamp, "finished_at": stamp}
	add(webhooks.EventImportCompleted, "ImportCompleted", obj{"site": reference, "actor": null, "import": closedSchema(job, "started_at", "finished_at")})
	failed := maps.Clone(job)
	failed["status"] = obj{"const": "failed"}
	failed["error"] = str
	add(webhooks.EventImportFailed, "ImportFailed", obj{"site": reference, "actor": null, "import": closedSchema(failed, "started_at", "finished_at")})
	add(webhooks.EventWebhookTest, "Test", obj{"webhook": closedSchema(obj{"id": id, "name": str, "scope": obj{"enum": []string{"site", "instance"}}}), "site": nullable, "actor": nullable})
	add(webhooks.EventSystemUserUpdated, "SystemUserUpdated", obj{"user": reference, "changes": closedSchema(obj{"instance_role": change(str)}), "actor": nullable})
	add(webhooks.EventSystemUserDeleted, "SystemUserDeleted", obj{"user": reference, "actor": nullable})
	add(webhooks.EventTeamCreated, "TeamCreated", obj{"team": team, "actor": nullable})
	add(webhooks.EventTeamUpdated, "TeamUpdated", obj{"team": team, "actor": nullable,
		"changes": closedSchema(obj{"name": change(str), "logo_url": change(str)}, "name", "logo_url")})
	add(webhooks.EventTeamArchived, "TeamArchived", obj{"team": team, "actor": nullable})
	add(webhooks.EventTeamMemberAdded, "TeamMemberAdded", obj{"team": reference, "member": reference, "cause": obj{"enum": []string{"invite_accepted", "sso_provisioned"}}, "actor": nullable})
	add(webhooks.EventTeamMemberRemoved, "TeamMemberRemoved", obj{"team": reference, "member": reference, "cause": obj{"enum": []string{"removed", "left"}}, "actor": nullable})
	traffic := obj{"site": reference, "actor": null, "observed": num, "expected": obj{"type": "number"}, "window_start": stamp, "window_end": stamp}
	add(webhooks.EventTrafficSpike, "TrafficSpike", traffic)
	add(webhooks.EventTrafficDrop, "TrafficDrop", traffic)
	add(webhooks.EventTrackingOutage, "TrackingOutage", traffic)
	schemas["WebhookEventPayload"] = obj{
		"description": "Signed delivery body. Select the contract by api_version (major.minor) and type. Retries retain their original bytes. For goal.converted, created_at is the source occurrence time.",
		"oneOf":       variants,
	}
}
