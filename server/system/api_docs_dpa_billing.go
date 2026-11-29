//go:build billing

package system

func init() { hostedOpenAPI = addDPAOpenAPI }

func addDPAOpenAPI(paths map[string]any) {
	fields := map[string]any{}
	required := []string{"company_name", "street", "postal_code", "city", "country", "contact_name", "language", "accepted", "version", "revision"}
	for _, field := range required[:6] {
		fields[field] = map[string]any{"type": "string", "minLength": 1, "maxLength": 160}
	}
	fields["accepted"] = map[string]any{"const": true}
	fields["language"] = map[string]any{"enum": []string{"de", "en"}}
	fields["version"] = map[string]any{"type": "string", "description": "Version returned with the reviewed terms."}
	fields["revision"] = map[string]any{"type": "string", "description": "Exact revision returned with the reviewed terms."}
	body := jsonBody(map[string]any{"type": "object", "required": required, "properties": fields})
	team := map[string]any{"name": "team_id", "in": "query", "description": "Expected active team. A mismatch returns 409.", "schema": map[string]any{"type": "string", "format": "uuid"}}
	params := []any{team}
	paths["/api/cloud/dpa"] = map[string]any{
		"get":  cloudOp("Read DPA status", "Team owners and admins can check eligibility, current_version, required_plan and the saved agreement. Eligible teams can also review both language versions and the revision of the configured regional terms.", secCookie(), params, nil, map[string]any{"200": desc("Eligibility and saved agreement or null."), "403": desc("Team settings permission required."), "409": desc("Active team changed.")}),
		"post": cloudOp("Conclude a DPA electronically", "Accept for the active Pro, Business or operator-owned team, replacing any previous agreement. The server records the accepting account and UTC timestamp.", secCookie(), params, body, map[string]any{"200": desc("Saved agreement metadata."), "400": desc("Invalid fields or acceptance."), "403": desc("Team settings permission or paid plan required."), "409": desc("Team or terms changed."), "503": desc("Regional agreement configuration unavailable.")}),
	}
	paths["/api/cloud/dpa/pdf"] = map[string]any{"get": cloudOp("Download executed DPA", "Download the saved agreement for the eligible active team.", secCookie(), []any{team, map[string]any{"name": "id", "in": "query", "description": "Expected document ID.", "schema": map[string]any{"type": "string", "format": "uuid"}}}, nil, map[string]any{
		"200": map[string]any{"description": "Private PDF attachment.", "content": map[string]any{"application/pdf": map[string]any{"schema": map[string]any{"type": "string", "format": "binary"}}}},
		"403": desc("Team settings permission or paid plan required."), "404": desc("No matching executed agreement."), "409": desc("Active team changed."),
	})}
}
