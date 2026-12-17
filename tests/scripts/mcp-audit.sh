#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
SCHEMA_URL="${MCP_REGISTRY_SCHEMA_URL:-https://static.modelcontextprotocol.io/schemas/2025-12-11/server.schema.json}"
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

curl -fsSL "$SCHEMA_URL" -o "$TMP_DIR/server.schema.json"
npx -y -p ajv-cli@5 -p ajv-formats ajv validate \
  --strict=false \
  -c ajv-formats \
  -s "$TMP_DIR/server.schema.json" \
  -d "$ROOT_DIR/server.json"

if [[ "${1:-}" == "--schema-only" ]]; then
  exit 0
fi

if [[ -z "${HITKEEP_MCP_URL:-}" || -z "${HITKEEP_MCP_TOKEN:-}" ]]; then
  echo "Skipping live MCP audit: set HITKEEP_MCP_URL and HITKEEP_MCP_TOKEN to audit a running server."
  exit 0
fi

rpc() {
  local method="$1"
  local body
  body=$(printf '{"jsonrpc":"2.0","id":1,"method":"%s","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"hitkeep-audit","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}}}' "$method")
  curl -fsSL "$HITKEEP_MCP_URL" \
    -H "Accept: application/json, text/event-stream" \
    -H "Content-Type: application/json" \
    -H "Authorization: Bearer $HITKEEP_MCP_TOKEN" \
    -H "Mcp-Protocol-Version: 2026-07-28" \
    -H "Mcp-Method: $method" \
    --data "$body"
}

DISCOVER_JSON="$(rpc "server/discover")"
TOOLS_JSON="$(rpc "tools/list")"
RESOURCES_JSON="$(rpc "resources/list")"
TEMPLATES_JSON="$(rpc "resources/templates/list")"
if ! DISCOVER_JSON="$DISCOVER_JSON" node -e 'process.exit(JSON.parse(process.env.DISCOVER_JSON).result?.capabilities?.extensions?.["io.modelcontextprotocol/skills"] ? 0 : 1)'; then
  echo "server/discover did not advertise the Skills extension" >&2
  exit 1
fi
SKILLS_JSON="$(rpc "skills/list")"

DISCOVER_JSON="$DISCOVER_JSON" TOOLS_JSON="$TOOLS_JSON" RESOURCES_JSON="$RESOURCES_JSON" TEMPLATES_JSON="$TEMPLATES_JSON" SKILLS_JSON="$SKILLS_JSON" node <<'NODE'
const discover = JSON.parse(process.env.DISCOVER_JSON);
const tools = JSON.parse(process.env.TOOLS_JSON);
const resources = JSON.parse(process.env.RESOURCES_JSON);
const templates = JSON.parse(process.env.TEMPLATES_JSON);
const skills = JSON.parse(process.env.SKILLS_JSON);

function assert(condition, message) {
  if (!condition) {
    throw new Error(message);
  }
}

const expectedTools = new Set([
  "hitkeep_list_sites",
  "hitkeep_get_site_overview",
  "hitkeep_get_breakdown",
  "hitkeep_get_broken_links",
  "hitkeep_get_event_names",
  "hitkeep_get_event_breakdown",
  "hitkeep_get_ecommerce",
  "hitkeep_get_ai_visibility",
  "hitkeep_get_web_vitals",
  "hitkeep_get_annotations",
  "hitkeep_list_saved_segments",
  "hitkeep_get_opportunities",
  "hitkeep_get_funnel_stats",
  "hitkeep_get_entry_journeys",
  "hitkeep_get_qr_campaigns",
  "hitkeep_get_search_console_performance",
  "hitkeep_get_search_console_context",
  "hitkeep_get_search_console_landings",
  "hitkeep_get_dataforseo_citations",
  "hitkeep_get_ai_activity",
  "hitkeep_get_visible_time",
  "hitkeep_get_tracking_status",
  "hitkeep_get_excluded_crawlers",
  "hitkeep_get_ga4_views",
  "hitkeep_get_search_console_status",
  "hitkeep_get_search_console",
  "hitkeep_get_mcp_help",
]);
// Import history cannot be granted by the MCP analytics OAuth scope.
if (process.env.HITKEEP_MCP_TOKEN?.startsWith("hk_oauth_at_")) {
  expectedTools.delete("hitkeep_get_ga4_views");
}
const openWorldTools = new Set([
  "hitkeep_search_docs",
  "hitkeep_get_doc",
  "hitkeep_get_api_reference",
]);
const forbidden = [
  "create",
  "delete",
  "update",
  "mutate",
  "write",
  "export_hits",
  "raw_hits",
  "billing",
  "takeout",
  "exclusion",
];

function assertCache(result, label, ttlMs) {
  assert(result?.resultType === "complete", `${label} missing resultType=complete`);
  assert(result?.cacheScope === "private", `${label} must be private-cache scoped`);
  assert(result?.ttlMs === ttlMs, `${label} ttlMs=${result?.ttlMs}, want ${ttlMs}`);
}

assert(!discover.error, `server/discover failed: ${JSON.stringify(discover.error)}`);
assert(discover.result?.supportedVersions?.includes("2026-07-28"), "server/discover did not advertise 2026-07-28");
assert(!discover.result?.capabilities?.logging, "deprecated logging capability advertised");
const caps = discover.result?.capabilities;
for (const name of ["tools", "resources", "prompts"]) {
  assert(caps?.[name] && [false, undefined].includes(caps[name].listChanged), `missing or stateful ${name} capability`);
}
assert([false, undefined].includes(caps.resources.subscribe), "resource subscriptions must be disabled");
assertCache(discover.result, "server/discover", 300000);

assert(!tools.error, `tools/list failed: ${JSON.stringify(tools.error)}`);
assert(Array.isArray(tools.result?.tools), "tools/list did not return result.tools");
assertCache(tools.result, "tools/list", 300000);
// Optional docs must be consistent across tools, resources and templates.
const docsEnabled = tools.result.tools.some((tool) => openWorldTools.has(tool.name));
if (docsEnabled) for (const name of openWorldTools) expectedTools.add(name);
assert(tools.result.tools.length === expectedTools.size, "unexpected tool inventory size");
for (const name of expectedTools) {
  assert(tools.result.tools.some((tool) => tool.name === name), `missing tool ${name}`);
}
for (const tool of tools.result.tools) {
  assert(tool.name?.startsWith("hitkeep_"), `unexpected tool namespace ${tool.name}`);
  assert(tool.title && tool.description, `tool ${tool.name} needs title and description`);
  assert(tool.annotations?.readOnlyHint === true, `tool ${tool.name} must be read-only`);
  assert(tool.annotations?.idempotentHint === true, `tool ${tool.name} must be idempotent`);
  assert(tool.inputSchema?.type === "object", `tool ${tool.name} input schema must be an object`);
  assert(tool.outputSchema?.type === "object", `tool ${tool.name} output schema must be an object`);
  assert(tool.annotations?.openWorldHint === openWorldTools.has(tool.name), `unexpected openWorldHint for ${tool.name}`);
  assert(!forbidden.some((part) => tool.name.includes(part)), `forbidden tool surface ${tool.name}`);
}

const eventTool = tools.result.tools.find((tool) => tool.name === "hitkeep_get_event_breakdown");
assert(eventTool.inputSchema.required?.includes("event_name"), "event inspection must require event_name");
assert(!eventTool.inputSchema.required?.includes("property_key"), "property_key must be optional for discovery");
const propertyKeyType = eventTool.inputSchema.properties?.property_key?.type;
const optionalString = propertyKeyType === "string" || (Array.isArray(propertyKeyType) && propertyKeyType.length === 2 && propertyKeyType.includes("string") && propertyKeyType.includes("null"));
assert(optionalString, "property_key must be an optional string (nullable on MCP)");
assert(!eventTool.outputSchema.required?.includes("property_keys"), "property_keys must be optional outside discovery");
for (const field of ["breakdown", "property_keys", "property_keys_truncated"]) {
  assert(eventTool.outputSchema.properties?.[field], `event output missing ${field}`);
}

assert(!resources.error, `resources/list failed: ${JSON.stringify(resources.error)}`);
assertCache(resources.result, "resources/list", 300000);
const resourceUris = new Set((resources.result?.resources ?? []).map((resource) => resource.uri));
assert(resourceUris.has("hitkeep://docs/llms") === docsEnabled, "docs resource and tools disagree");
for (const uri of ["hitkeep://help/mcp", "hitkeep://help/metrics"]) {
  assert(resourceUris.has(uri), `missing resource ${uri}`);
}

assert(!templates.error, `resources/templates/list failed: ${JSON.stringify(templates.error)}`);
assertCache(templates.result, "resources/templates/list", 300000);
assert(
  (templates.result?.resourceTemplates ?? []).some((template) => template.uriTemplate === "hitkeep://docs/{+path}") === docsEnabled,
  "docs resource template and tools disagree",
);

assertCache(skills.result, "skills/list", 300000);
assert(skills.result.skills?.length === 5, "expected five product skills");
for (const entry of skills.result.skills) {
  assert(entry.uri === `skill://${entry.frontmatter.name}/SKILL.md`, "invalid skill URI");
  assert(entry.resources.length === 2 && entry.resources.every(file => resourceUris.has(file.uri)), "missing skill resources");
}

console.log("Live MCP audit passed");
NODE
