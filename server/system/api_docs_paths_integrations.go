package system

func openAPIV1IntegrationPaths() map[string]any {
	return map[string]any{
		"/agent-setup/prompt.md": map[string]any{"get": op([]string{"Integrations"}, "Read agent setup instructions", "Public, cacheable instructions for connecting MCP, installing analytics skills and verifying site tracking.", nil, []any{map[string]any{"name": "site", "in": "query", "schema": map[string]any{"type": "string", "format": "hostname"}}, map[string]any{"name": "integration", "in": "query", "schema": map[string]any{"type": "string", "enum": []string{"script", "npm", "cloudflare-worker", "wordpress", "server"}}}}, nil, map[string]any{"200": map[string]any{"description": "Agent setup instructions", "content": map[string]any{"text/markdown": map[string]any{"schema": map[string]any{"type": "string"}}}}, "400": map[string]any{"description": "Invalid hostname or installation method", "content": map[string]any{"text/plain": map[string]any{"schema": map[string]any{"type": "string"}}}}})},
		"/api/user/teams/{id}/integrations/google-search-console/status": map[string]any{
			"get": op([]string{"Integrations"}, "Get Google Search Console status", "Returns team-level Google Search Console connection and credential status.", secCookie(), []any{paramRef("#/components/parameters/teamID")}, nil,
				map[string]any{
					"200": jsonSchemaResp("Google Search Console status", googleSearchConsoleStatusSchema()),
					"403": errResp("Access denied"),
				}),
		},
		"/api/user/teams/{id}/integrations/google-search-console/connect": map[string]any{
			"post": op([]string{"Integrations"}, "Start Google Search Console OAuth", "Creates a state-bound read-only Google Search Console OAuth URL for the team.", secCookie(), []any{paramRef("#/components/parameters/teamID")},
				jsonBody(map[string]any{
					"type":       "object",
					"properties": map[string]any{"return_path": map[string]any{"type": "string", "description": "Accepted for compatibility. Web callbacks always return to the Search Console Connection tab."}},
				}),
				map[string]any{
					"200": jsonSchemaResp("Google Search Console OAuth URL", map[string]any{
						"type":       "object",
						"properties": map[string]any{"auth_url": map[string]any{"type": "string", "format": "uri"}},
						"required":   []string{"auth_url"},
					}),
					"403": errResp("Access denied"),
					"412": errResp("Credentials missing"),
				}),
		},
		"/api/user/teams/{id}/integrations/google-search-console/properties": map[string]any{
			"get": op([]string{"Integrations"}, "List Google Search Console properties", "Each successful response replaces the team's available properties, including an empty list. Disconnecting or reconnecting clears the list. Existing mappings and imported reports are retained.", secCookie(), []any{paramRef("#/components/parameters/teamID")}, nil,
				map[string]any{
					"200": jsonSchemaResp("Google Search Console properties", googleSearchConsolePropertiesSchema()),
					"403": errResp("Access denied"),
					"412": errResp("Google Search Console is disconnected (not_connected), or the connection or property list changed during the request (properties_changed)"),
					"502": errResp("Could not retrieve a complete property list from Google"),
				}),
		},
		"/api/sites/{id}/integrations/google-search-console": map[string]any{
			"get": op([]string{"Integrations"}, "Get site Search Console mapping", "Returns the Search Console property mapping for a site.", secCookie(), []any{paramRef("#/components/parameters/siteID")}, nil,
				map[string]any{
					"200": jsonSchemaResp("Google Search Console site mapping", googleSearchConsoleSiteMappingSchema()),
					"403": errResp("Access denied"),
				}),
		},
		"/api/sites/{id}/integrations/google-search-console/property": map[string]any{
			"put": op([]string{"Integrations"}, "Map Search Console property", "Site administrators can map a known matching URI from the team's current property list without permission to list the account. Replacing the property resets sync status and schedules an initial import. Saving the same property preserves progress.", secCookie(), []any{paramRef("#/components/parameters/siteID")},
				jsonBody(map[string]any{
					"type":       "object",
					"properties": map[string]any{"property_uri": map[string]any{"type": "string"}},
					"required":   []string{"property_uri"},
				}),
				map[string]any{
					"200": jsonSchemaResp("Google Search Console site mapping", googleSearchConsoleSiteMappingSchema()),
					"400": errResp("Invalid or unavailable property"),
					"403": errResp("Access denied"),
					"412": errResp("Google Search Console is not connected"),
				}),
			"delete": op([]string{"Integrations"}, "Unmap Search Console property", "Removes the mapping and sync status. Imported history stays in the same team and is hidden while unmapped.", secCookie(), []any{paramRef("#/components/parameters/siteID")}, nil,
				map[string]any{
					"200": jsonSchemaResp("Google Search Console site mapping", googleSearchConsoleSiteMappingSchema()),
					"403": errResp("Access denied"),
					"412": errResp("Google Search Console is not connected"),
				}),
		},
		"/api/sites/{id}/integrations/google-search-console/sync": map[string]any{
			"post": op([]string{"Integrations"}, "Request Search Console sync", "Requests an immediate Web import for the current mapping. Also requeues a scheduled Google AI import that needs attention. Active quota delays and unfinished custom refreshes are preserved. Refreshes recent days and fills missing days within the last 90 finalized days, limited by the site's inclusive UTC retention date. Returns current status and discards late results for a replaced mapping or expired date.", secCookie(), []any{paramRef("#/components/parameters/siteID")}, nil,
				map[string]any{
					"200": jsonSchemaResp("Google Search Console site mapping", googleSearchConsoleSiteMappingSchema()),
					"403": errResp("Access denied"),
					"412": errResp("Google Search Console is disconnected, unmapped, or the mapping changed before the request was recorded"),
				}),
		},
		"/api/sites/{id}/integrations/google-search-console/sync-v2": searchConsoleV2RefreshPath(),
		"/api/user/teams/{id}/integrations/google-search-console": map[string]any{
			"delete": op([]string{"Integrations"}, "Disconnect Google Search Console", "Disconnects the team-level Google Search Console connection and clears stored token material.", secCookie(), []any{paramRef("#/components/parameters/teamID")}, nil,
				map[string]any{
					"200": jsonRefResp("Status", "#/components/schemas/Status"),
					"403": errResp("Access denied"),
				}),
		},
		"/api/integrations/google-search-console/oauth/callback": map[string]any{
			"get": op([]string{"Integrations"}, "Complete Google Search Console OAuth", "Completes the authenticated Google Search Console OAuth callback.", secCookie(), []any{
				map[string]any{"name": "state", "in": "query", "required": true, "schema": map[string]any{"type": "string"}},
				map[string]any{"name": "code", "in": "query", "description": "Authorization code on success.", "schema": map[string]any{"type": "string"}},
				map[string]any{"name": "error", "in": "query", "description": "Provider failure or cancellation.", "schema": map[string]any{"type": "string"}},
			}, nil,
				map[string]any{
					"302": desc("Valid web state redirects to /search-console?tab=connection with oauth=connected, cancelled, denied or failed."),
					"303": desc("Returns to native management after a successful native connection."),
					"403": errResp("Native management access denied"),
					"400": errResp("Invalid OAuth state or callback"),
					"502": errResp("Native OAuth exchange failed"),
				}),
		},
	}
}
