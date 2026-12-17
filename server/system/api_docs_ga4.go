package system

func openAPIGA4OAuthPaths() map[string]any {
	type obj = map[string]any
	const base = "/api/sites/{id}/imports/ga4/oauth"
	const access = "Requires a human session with import access. "
	tag := []string{"Imports"}
	site := []any{paramRef("#/components/parameters/siteID")}
	str := obj{"type": "string"}
	date := obj{"type": "string", "format": "date"}
	numberID := obj{"type": "string", "pattern": "^[0-9]+$"}
	boolean := obj{"type": "boolean"}
	property := closedSchema(obj{"property_id": numberID, "display_name": str, "account_name": str})
	stream := closedSchema(obj{"stream_id": numberID, "display_name": str, "default_uri": str, "host": str})
	details := closedSchema(obj{"property_id": numberID, "display_name": str, "time_zone": str, "streams": obj{"type": "array", "items": stream}})
	status := closedSchema(obj{"configured": boolean, "connected": boolean, "expires_at": obj{"type": "string", "format": "date-time"}}, "expires_at")
	return obj{
		base + "/status": obj{"get": op(tag, "Check Google Analytics connection", access+"Connection status for this user and site. No Google credentials are returned.", secCookie(), site, nil, obj{"200": jsonSchemaResp("Connection status", status)})},
		base + "/connect": obj{"post": op(tag, "Connect Google Analytics", access+"Open the returned URL to grant analytics.readonly. The short-lived token is held in server memory.", secCookie(), site, nil, obj{
			"200": jsonSchemaResp("Google authorization URL", closedSchema(obj{"auth_url": obj{"type": "string", "format": "uri"}})),
			"412": errResp("Google Analytics OAuth is not configured"),
		})},
		"/api/integrations/google-analytics/oauth/callback": obj{"get": op(tag, "Complete Google Analytics authorization", "Browser return from Google. Consumes the one-time state bound to the signed-in user and redirects to the import screen.", secCookie(), []any{
			obj{"in": "query", "name": "state", "required": true, "schema": str},
			obj{"in": "query", "name": "code", "schema": str},
			obj{"in": "query", "name": "error", "schema": str},
		}, nil, obj{"303": desc("Return to the GA4 import screen")})},
		base: obj{"delete": op(tag, "Disconnect Google Analytics", access+"Clear this user's temporary connection for the site. Existing imports remain.", secCookie(), site, nil, obj{"200": jsonSchemaResp("Disconnected", closedSchema(obj{"connected": obj{"const": false}}))})},
		base + "/properties": obj{"get": op(tag, "List Google Analytics properties", access+"Lists properties available to the connected Google account.", secCookie(), site, nil, obj{
			"200": jsonSchemaResp("GA4 properties", closedSchema(obj{"properties": obj{"type": "array", "items": property}})),
			"401": errResp("Connect Google Analytics first"),
		})},
		base + "/properties/{propertyID}/streams": obj{"get": op(tag, "List GA4 web streams", access+"Returns the property time zone and available web streams.", secCookie(), []any{
			site[0], obj{"in": "path", "name": "propertyID", "required": true, "schema": numberID},
		}, nil, obj{"200": jsonSchemaResp("Web streams", details), "401": errResp("Connect Google Analytics first"), "404": errResp("Property unavailable")})},
		base + "/import": obj{"post": op(tag, "Import from Google Analytics", access+"Read aggregate GA4 reports for up to five years, optionally filtered by hostname. Direct imports contribute to analytics and skip days with native traffic. Uploaded GA4 views files stay separate.", secCookie(), site,
			jsonBody(closedSchema(obj{"property_id": numberID, "host": str, "from": date, "to": date}, "host")), obj{
				"200": jsonRefResp("Completed import", "#/components/schemas/ImportJob"),
				"400": errResp("Invalid property, hostname or dates"), "401": errResp("Connect Google Analytics first"),
				"409": jsonRefResp("Already imported or site changed", "#/components/schemas/ImportConflict"),
				"429": errResp("Google Analytics quota exceeded"), "502": errResp("Google Analytics request failed"),
			})},
	}
}
