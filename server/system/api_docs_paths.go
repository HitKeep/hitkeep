package system

import "hitkeep/api"

const serverSessionDescription = "An explicit session_id is preserved. When omitted, pageviews and events with the same site, visitor IP and user agent share a session for 30 minutes after their latest receipt. The server rotates its in-memory salt at UTC midnight. Cache eviction or a server restart can also start a new session."

func forwardedVisitorIPParam() map[string]any {
	return map[string]any{"in": "header", "name": "X-HitKeep-Visitor-IP", "schema": map[string]any{"type": "string"}, "description": "Optional single IPv4 or IPv6 address without a port or zone. A proxy may send it with a Bearer API client authorized for site.manage_data or an API-resource OAuth token with ingest:write and current site.manage_data for the destination site. It supplies the visitor IP for traffic exclusions, spam filtering and applicable geographic and network lookups. An unusable assertion falls back to ordinary request IP resolution."}
}

func openAPIV1Paths() map[string]any {
	return mergeOpenAPIPathMaps(
		openAPIV1CorePaths(),
		openAPIV1CommercePaths(),
		openAPIV1AdminSitePaths(),
		openAPIV1WebVitalPaths(),
		openAPIV1IntegrationPaths(),
		openAPIV1DataForSEOPaths(),
		openAPIGA4OAuthPaths(),
		openAPIMigrationPaths(),
		openAPIV1SSOPaths(),
		openAPIV1SocialAuthPaths(),
		nativeAuthPaths(),
		openAPIV1QRPaths(),
		openAPIV1SearchConsoleReportPaths(),
		openAPIV1WebhookPaths(),
	)
}

func openAPIV1CorePaths() map[string]any {
	return map[string]any{
		"/healthz": map[string]any{
			"get": op([]string{"System"}, "Health check", "Liveness endpoint.", nil, nil, nil, map[string]any{"200": desc("OK")}),
		},
		"/readyz": map[string]any{
			"get": op([]string{"System"}, "Readiness check", "Readiness endpoint for leader state and shared or open tenant database availability. Recovery and operator-attention states return a stable reason with a short retry interval.", nil, nil, nil, map[string]any{
				"200": desc("Ready"),
				"503": map[string]any{
					"description": "Not ready",
					"headers": map[string]any{
						"Retry-After": map[string]any{
							"description": "Seconds before retrying the readiness check.",
							"schema":      map[string]any{"type": "integer", "minimum": 1},
						},
					},
					"content": map[string]any{
						"application/json": map[string]any{
							"schema": map[string]any{"$ref": "#/components/schemas/ReadinessUnavailable"},
						},
					},
				},
			}),
		},
		"/api/status": map[string]any{
			"get": op([]string{"System"}, "Instance status", "Setup and version status, plus optional managed-cloud metadata.", nil, nil, nil, map[string]any{
				"200": jsonRefResp("Status payload", "#/components/schemas/SystemStatus"),
			}),
		},
		"/api/docs/versions": map[string]any{
			"get": op([]string{"System"}, "List API doc versions", "Returns available OpenAPI document versions.", nil, nil, nil, map[string]any{"200": jsonRefResp("Version list", "#/components/schemas/OpenAPIVersionList")}),
		},
		"/api/docs/v1/openapi.json": map[string]any{
			"get": op([]string{"System"}, "OpenAPI v1 document", "Returns the full OpenAPI 3.1 specification for v1.", nil, nil, nil, map[string]any{"200": map[string]any{"description": "OpenAPI 3.1 JSON"}}),
		},

		"/ingest": map[string]any{
			"options": op([]string{"Ingest"}, "Preflight ingest", "CORS preflight for pageview ingest.", nil, nil, nil, map[string]any{"200": desc("Preflight response")}),
			"post": op([]string{"Ingest"}, "Ingest pageview", "Ingests a pageview hit from the browser tracker. This public endpoint expects the compact hk.js payload and browser Origin request context. The tracker sends initial hk_qr attribution as qr when a visitor arrives through a dynamic QR redirect. HitKeep uses the resolved request IP transiently for exclusions, spam filtering, and country, region, city, provider, and ASN lookup, stores derived country, region, city, provider, and ASN context, and does not store the raw visitor IP. Trusted server-side pageviews should use POST /api/ingest/server/pageview instead.", nil, []any{forwardedVisitorIPParam()},
				map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object", "properties": map[string]any{
					"path":     map[string]any{"type": "string", "description": "Page path. HitKeep strips query strings and fragments before storing it."},
					"referrer": map[string]any{"type": []string{"string", "null"}, "description": "Referrer URL. HitKeep strips query strings and fragments before storing it."},
					"ua":       map[string]any{"type": "string"},
					"vp_w":     map[string]any{"type": "integer"}, "vp_h": map[string]any{"type": "integer"}, "sc_w": map[string]any{"type": "integer"}, "sc_h": map[string]any{"type": "integer"},
					"lang": map[string]any{"type": "string"}, "u_src": map[string]any{"type": "string"}, "u_med": map[string]any{"type": "string"}, "u_cmp": map[string]any{"type": "string"}, "u_trm": map[string]any{"type": "string"}, "u_cnt": map[string]any{"type": "string"},
					"qr":     map[string]any{"type": "string", "format": "uuid", "description": "Initial hk_qr attribution captured by the browser tracker."},
					"sc":     map[string]any{"type": "integer", "minimum": 100, "maximum": 599, "description": "Document HTTP status. The tracker sends this field only for 4xx and 5xx pageviews."},
					"pc":     map[string]any{"type": []string{"boolean", "null"}, "description": "Whether the browser tracker detected a paid-click signal. False means measured with no signal. Null or omission means unmeasured."},
					"unique": map[string]any{"type": "boolean"}, "session_id": map[string]any{"type": "string", "format": "uuid"}, "page_id": map[string]any{"type": "string", "format": "uuid"},
				}, "required": []string{"path", "session_id", "page_id"}}}}},
				map[string]any{"202": desc("Accepted"), "400": errResp("Invalid request")}),
		},
		"/ingest/event": map[string]any{
			"options": op([]string{"Ingest"}, "Preflight event ingest", "CORS preflight for custom event ingest.", nil, nil, nil, map[string]any{"200": desc("Preflight response")}),
			"post": op([]string{"Ingest"}, "Ingest custom event", "Ingests a custom event from the browser tracker. Current trackers include transient path and user-agent context for exclusion matching; older trackers remain supported.", nil, []any{forwardedVisitorIPParam()},
				map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object", "properties": map[string]any{
					"n": map[string]any{"type": "string"}, "p": map[string]any{"type": "object", "additionalProperties": true}, "sid": map[string]any{"type": "string", "format": "uuid"},
					"path": map[string]any{"type": "string", "description": "Optional browser path used transiently for traffic exclusions."}, "ua": map[string]any{"type": "string", "description": "Optional browser user agent used transiently for traffic exclusions."},
				}, "required": []string{"n", "sid"}}}}},
				map[string]any{"202": desc("Accepted"), "400": errResp("Invalid request")}),
		},
		"/ingest/web-vitals": map[string]any{
			"options": op([]string{"Ingest"}, "Preflight Web Vitals ingest", "CORS preflight for opt-in Web Vitals ingest.", nil, nil, nil, map[string]any{"200": desc("Preflight response")}),
			"post": op([]string{"Ingest"}, "Ingest Web Vital", "Ingests one compact opt-in Web Vital sample from hk-vitals.js. The server resolves the site from Origin, derives the rating from standard thresholds, and strips browser-provided query strings or hashes from the path.", nil, []any{forwardedVisitorIPParam()},
				jsonBody(map[string]any{"$ref": "#/components/schemas/WebVitalIngestPayload"}),
				map[string]any{"202": desc("Accepted"), "400": errResp("Invalid request")}),
		},
		"/ingest/visible-time": map[string]any{
			"options": op([]string{"Ingest"}, "Preflight visible time ingest", "CORS preflight for opt-in visible time ingest.", nil, nil, nil, map[string]any{"204": desc("Preflight response")}),
			"post": op([]string{"Ingest"}, "Ingest page visible time", "Accepts cumulative visible milliseconds for a tracked pageview. Origin resolves the site. HitKeep retains the greatest accepted value for each matching site and page ID. An accepted request may be dropped if its pageview is unavailable.", nil, []any{forwardedVisitorIPParam()},
				pageVisibleTimeIngestBody(),
				map[string]any{"202": desc("Accepted"), "400": errResp("Invalid request"), "413": errResp("Body too large"), "429": errResp("Too many requests")}),
		},
		"/api/ingest/server/pageview": map[string]any{
			"post": op([]string{"Ingest"}, "Ingest server-side pageview", "Accepts one trusted server-side pageview from an API client. Use this endpoint for backend forwarding, CMS plugins, reverse proxy forwarding, edge workers, and historical pageview replay. It does not require browser Origin or Referer headers. HitKeep resolves the site from the submitted URL hostname, requires site.manage_data for that resolved site, and uses visitor_ip for ingest-time exclusions, spam filtering, and country, region, city, provider, and ASN lookup. UTM values and hk_qr QR attribution are read from the query string in url, for example utm_source, utm_campaign, and hk_qr on the visitor-facing URL, not from top-level JSON fields. Stored analytics records contain derived country, region, city, provider, and ASN context. HitKeep does not store the raw visitor IP. This endpoint uses the ingest rate limiter. OAuth requires an API-resource token with ingest:write, a nonzero site_id matching the URL-resolved site, an explicit site grant, and current site.manage_data authority. Existing API-client payloads remain supported without site_id. "+serverSessionDescription, append(secAPIClient(), map[string]any{"oauth2": []string{"ingest:write"}}), nil,
				jsonBody(serverPageviewIngestSchema()),
				map[string]any{
					"202": desc("Accepted. Empty response body."),
					"400": errResp("Invalid request"),
					"401": errResp("Unauthorized"),
					"403": errResp("Access denied"),
					"404": errResp("Site not found"),
					"429": errResp("Too many requests"),
					"503": errResp("Service not available"),
				}),
		},
		"/api/ingest/server/event": map[string]any{
			"post": op([]string{"Ingest"}, "Ingest server-side event", "Accepts one trusted server-side custom event from an API client. This server-to-server endpoint does not require browser Origin or Referer headers. HitKeep resolves the site from the submitted URL hostname, requires site.manage_data for that resolved site, and uses visitor_ip for ingest-time exclusions, spam filtering, and country, region, city, provider, and ASN lookup. Stored analytics records contain derived country, region, city, provider, and ASN context. HitKeep does not store the raw visitor IP. This endpoint uses the ingest rate limiter. OAuth requires an API-resource token with ingest:write, a nonzero site_id matching the URL-resolved site, an explicit site grant, and current site.manage_data authority. Existing API-client payloads remain supported without site_id. "+serverSessionDescription, append(secAPIClient(), map[string]any{"oauth2": []string{"ingest:write"}}), nil,
				jsonBody(serverEventIngestSchema()),
				map[string]any{
					"202": desc("Accepted. Empty response body."),
					"400": errResp("Invalid request"),
					"401": errResp("Unauthorized"),
					"403": errResp("Access denied"),
					"404": errResp("Site not found"),
					"429": errResp("Too many requests"),
					"503": errResp("Service not available"),
				}),
		},

		"/api/initial-user": map[string]any{
			"post": op([]string{"Auth"}, "Create initial admin", "Bootstraps first user account during setup.", nil, nil,
				jsonBody(map[string]any{
					"type": "object",
					"properties": map[string]any{
						"email":      map[string]any{"type": "string", "format": "email"},
						"password":   map[string]any{"type": "string", "minLength": 8},
						"given_name": map[string]any{"type": "string"},
						"last_name":  map[string]any{"type": "string"},
					},
					"required": []string{"email", "password"},
				}),
				map[string]any{"201": jsonSchemaResp("Token created", map[string]any{"type": "object", "properties": map[string]any{"token": map[string]any{"type": "string"}}}), "403": errResp("Setup already complete")}),
		},
		"/api/login": map[string]any{
			"post": op([]string{"Auth"}, "Login", "Authenticates user credentials and issues session cookie.", nil, nil,
				jsonBody(map[string]any{"type": "object", "properties": map[string]any{"email": map[string]any{"type": "string", "format": "email"}, "password": map[string]any{"type": "string"}, "remember_me": map[string]any{"type": "boolean"}, "return_url": map[string]any{"type": "string", "description": "Optional bounded native consent continuation; never grants approval."}}, "required": []string{"email", "password"}}),
				map[string]any{"200": jsonRefResp("Login response", "#/components/schemas/LoginResponse"), "401": errResp("Invalid credentials")}),
		},
		"/api/logout": map[string]any{
			"post": op([]string{"Auth"}, "Logout", "Clears session and remember-me cookies.", secCookie(), nil, nil, map[string]any{"200": jsonRefResp("Status", "#/components/schemas/Status")}),
		},
		"/api/auth/session": map[string]any{
			"get": op([]string{"Auth"}, "Get session policy", "Returns the authenticated session expiry and configured accessibility warning policy.", secCookie(), nil, nil,
				map[string]any{"200": jsonRefResp("Auth session", "#/components/schemas/AuthSession")}),
		},
		"/api/auth/session/extend": map[string]any{
			"post": op([]string{"Auth"}, "Extend session", "Issues a fresh session cookie and returns the updated expiry policy.", secCookie(), nil, nil,
				map[string]any{"200": jsonRefResp("Auth session", "#/components/schemas/AuthSession")}),
		},
		"/api/auth/forgot-password": map[string]any{
			"post": op([]string{"Auth"}, "Request password reset", "Sends password reset email if account exists. Hosted Cloud may include a validated plan and billing interval in the reset link.", nil, nil,
				jsonBody(map[string]any{"type": "object", "properties": map[string]any{
					"email":      map[string]any{"type": "string", "format": "email"},
					"return_url": map[string]any{"type": "string", "description": "Optional bounded native continuation preserved in server-created reset email."},
					"plan":       map[string]any{"type": "string", "enum": []string{"free", "pro", "business"}},
					"billing":    map[string]any{"type": "string", "enum": []string{"monthly", "annual"}},
				}, "required": []string{"email"}}),
				map[string]any{"200": jsonRefResp("Status", "#/components/schemas/Status")}),
		},
		"/api/auth/reset-password": map[string]any{
			"post": op([]string{"Auth"}, "Complete password reset", "Resets password using reset token.", nil, nil,
				jsonBody(map[string]any{"type": "object", "properties": map[string]any{"token": map[string]any{"type": "string"}, "password": map[string]any{"type": "string", "minLength": 8}}, "required": []string{"token", "password"}}),
				map[string]any{"200": jsonRefResp("Status", "#/components/schemas/Status"), "400": errResp("Invalid or expired link")}),
		},
		"/api/auth/accept-invite": map[string]any{
			"post": op([]string{"Auth"}, "Accept invite", "Accepts a team invite. New invite-created users provide a password and receive a session cookie; existing users must sign in first and can accept with the token only.", nil, nil,
				jsonBody(map[string]any{"type": "object", "properties": map[string]any{"token": map[string]any{"type": "string"}, "password": map[string]any{"type": "string", "minLength": 8}, "return_url": map[string]any{"type": "string"}}, "required": []string{"token"}}),
				map[string]any{
					"200": jsonRefResp("Login response", "#/components/schemas/LoginResponse"),
					"400": jsonRefResp("Invalid request (invite_invalid_request) or invalid or expired link (invite_invalid_or_expired)", "#/components/schemas/InviteAcceptanceError"),
					"401": jsonRefResp("Sign in to accept this invitation (invite_login_required)", "#/components/schemas/InviteAcceptanceError"),
					"403": jsonRefResp("The signed-in account differs from the invited account (invite_email_mismatch) or the team membership limit was reached (team_membership_limit). The invitation remains usable.", "#/components/schemas/InviteAcceptanceError"),
				}),
		},
		"/api/auth/passkey/login/start": map[string]any{
			"post": op([]string{"Auth"}, "Start passkey login", "Creates passkey login challenge. A deletion continuation must be frozen here before signing the assertion.", nil, nil, jsonBody(map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{"return_url": map[string]any{"type": "string", "description": "Optional bounded server-owned native or account-deletion continuation."}}}),
				map[string]any{"200": jsonSchemaResp("Passkey challenge", map[string]any{"type": "object", "properties": map[string]any{"challenge_token": map[string]any{"type": "string"}, "publicKey": map[string]any{"type": "object", "additionalProperties": true}}})}),
		},
		"/api/auth/passkey/login/finish": map[string]any{
			"post": op([]string{"Auth"}, "Finish passkey login", "Verifies passkey assertion and issues session.", nil, nil,
				jsonBody(map[string]any{"type": "object", "properties": map[string]any{"challenge_token": map[string]any{"type": "string"}, "credential": map[string]any{"type": "object", "additionalProperties": true}, "remember_me": map[string]any{"type": "boolean"}, "return_url": map[string]any{"type": "string", "description": "Optional bounded native consent continuation; never grants approval."}}, "required": []string{"challenge_token", "credential"}}),
				map[string]any{"200": jsonRefResp("Status", "#/components/schemas/Status")}),
		},
		"/api/auth/mfa/resume": map[string]any{
			"post": op([]string{"Auth"}, "Resume verified-primary MFA", "Retrieves only an existing deletion-purpose team OIDC MFA challenge and its configured factors. Browser reauthentication follows the configured HTTP or HTTPS instance; native handoff remains HTTPS-only. Requires strict same Origin, HttpOnly browser binding, no bearer/API/agent headers and bounded JSON. Never verifies a factor, creates proof, or issues session cookies. Expired, foreign-browser, wrong-subject or unrelated challenges fail closed.", nil, nil,
				jsonBody(map[string]any{"type": "object", "additionalProperties": false, "required": []string{"challenge_id"}, "properties": map[string]any{"challenge_id": map[string]any{"type": "string", "format": "uuid"}}}),
				map[string]any{"200": jsonRefResp("Existing MFA challenge", "#/components/schemas/LoginResponse"), "400": errResp("Unavailable challenge"), "403": errResp("Origin or browser binding rejected"), "503": errResp("Account store unavailable")}),
		},
		"/api/auth/mfa/totp/verify": map[string]any{
			"post": op([]string{"Auth"}, "Verify MFA TOTP", "Verifies TOTP code for pending MFA challenge.", nil, nil,
				jsonBody(map[string]any{"type": "object", "properties": map[string]any{"challenge_token": map[string]any{"type": "string", "format": "uuid"}, "code": map[string]any{"type": "string"}}, "required": []string{"challenge_token", "code"}}),
				map[string]any{"200": jsonRefResp("Status", "#/components/schemas/Status")}),
		},
		"/api/auth/mfa/email-link/request": map[string]any{
			"post": op([]string{"Auth"}, "Request MFA email sign-in link", "Sends a one-time email link for an active MFA challenge.", nil, nil,
				jsonBody(map[string]any{
					"type": "object",
					"properties": map[string]any{
						"challenge_token": map[string]any{"type": "string", "format": "uuid"},
						"return_url":      map[string]any{"type": "string"},
					},
					"required": []string{"challenge_token"},
				}),
				map[string]any{"200": jsonRefResp("Status", "#/components/schemas/Status"), "502": errResp("Failed to send email sign-in link")}),
		},
		"/api/auth/mfa/email-link/verify": map[string]any{
			"get": op([]string{"Auth"}, "Verify MFA email sign-in link", "Consumes a one-time MFA email link and completes the pending sign-in session.", nil,
				[]any{map[string]any{"name": "token", "in": "query", "required": true, "schema": map[string]any{"type": "string", "format": "uuid"}}},
				nil,
				map[string]any{"303": desc("Redirects to the requested return URL after a successful sign-in"), "503": errResp("Service not available")}),
		},
		"/api/auth/mfa/recovery-code/verify": map[string]any{
			"post": op([]string{"Auth"}, "Verify MFA recovery code", "Consumes a recovery code for a pending MFA challenge.", nil, nil,
				jsonBody(map[string]any{"type": "object", "properties": map[string]any{"challenge_token": map[string]any{"type": "string", "format": "uuid"}, "code": map[string]any{"type": "string"}}, "required": []string{"challenge_token", "code"}}),
				map[string]any{"200": jsonRefResp("Status", "#/components/schemas/Status")}),
		},
		"/api/cloud/signup": map[string]any{
			"post": cloudOp("Create managed cloud account", "Requests a hosted Cloud account. Password signup requires email verification before the user reviews payment for a paid plan.", nil, nil,
				jsonBody(map[string]any{
					"type": "object",
					"properties": map[string]any{
						"email":        map[string]any{"type": "string", "format": "email"},
						"password":     map[string]any{"type": "string", "minLength": 8},
						"given_name":   map[string]any{"type": "string"},
						"last_name":    map[string]any{"type": "string"},
						"return_url":   map[string]any{"type": "string", "description": "Optional bounded native continuation associated with the verification token server-side."},
						"team_name":    map[string]any{"type": "string"},
						"plan_code":    map[string]any{"type": "string", "enum": []string{"free", "pro", "business"}},
						"billing":      map[string]any{"type": "string", "enum": []string{"monthly", "annual"}},
						"sc_click":     map[string]any{"type": "string", "maxLength": 200, "pattern": "^[A-Za-z0-9._~-]+$", "description": "Optional creator campaign click ID for the new team."},
						"accepted_tos": map[string]any{"type": "boolean"},
						"jurisdiction": map[string]any{"type": "string"},
						"locale":       map[string]any{"type": "string"},
					},
					"required": []string{"email", "password", "plan_code", "accepted_tos"},
				}),
				map[string]any{
					"201": jsonSchemaResp("Cloud signup response", map[string]any{
						"type": "object",
						"properties": map[string]any{
							"status":              map[string]any{"type": "string"},
							"plan_code":           map[string]any{"type": "string"},
							"billing":             map[string]any{"type": "string", "enum": []string{"monthly", "annual"}},
							"retry_after_seconds": map[string]any{"type": "integer", "minimum": 0},
							"redirect_url":        map[string]any{"type": "string"},
							"checkout_url":        map[string]any{"type": "string"},
						},
						"required": []string{"status", "plan_code"},
					}),
					"400": errResp("Invalid request"),
					"404": errResp("Cloud signup disabled"),
					"409": errResp("Email already exists"),
					"502": errResp("Unable to start checkout"),
				}),
		},
		"/api/cloud/signup/resend-verification": map[string]any{
			"post": cloudOp("Resend managed cloud signup verification", "Requests another verification email for a password-based managed cloud signup. Valid requests receive the same response regardless of account state.", nil, nil,
				jsonBody(map[string]any{
					"type": "object",
					"properties": map[string]any{
						"email": map[string]any{"type": "string", "format": "email"},
					},
					"required": []string{"email"},
				}),
				map[string]any{
					"202": jsonSchemaResp("Signup verification resend accepted", map[string]any{
						"type": "object",
						"properties": map[string]any{
							"status":              map[string]any{"type": "string", "enum": []string{"accepted"}},
							"retry_after_seconds": map[string]any{"type": "integer", "minimum": 0},
						},
						"required": []string{"status", "retry_after_seconds"},
					}),
					"400": errResp("Invalid request"),
					"404": errResp("Cloud signup disabled"),
					"429": errResp("Too many requests"),
				}),
		},
		"/api/cloud/plans": map[string]any{
			"get": cloudOp("List Cloud plans", "Public managed Cloud plan catalog. Configured paid prices are resolved from Stripe; a missing price is omitted rather than estimated. Available paid offers may include a canonical purchase review URL for human approval; opening it does not create checkout or complete payment.", nil, nil, nil,
				map[string]any{"200": jsonSchemaResp("Cloud plan catalog", map[string]any{
					"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{
						"code":         map[string]any{"type": "string", "enum": []string{"free", "pro", "business"}},
						"name":         map[string]any{"type": "string"},
						"entitlements": map[string]any{"type": "object", "additionalProperties": true},
						"prices": map[string]any{"type": "object", "properties": map[string]any{
							"monthly": map[string]any{"type": "object", "properties": map[string]any{"amount_minor": map[string]any{"type": "integer", "minimum": 1}, "currency": map[string]any{"type": "string"}, "purchase_review_url": map[string]any{"type": "string", "format": "uri", "description": "Canonical Cloud app page where an authorized user reviews this plan and billing interval before starting checkout; opening this URL does not create a checkout session or complete a purchase."}}, "required": []string{"amount_minor", "currency"}},
							"annual":  map[string]any{"type": "object", "properties": map[string]any{"amount_minor": map[string]any{"type": "integer", "minimum": 1}, "currency": map[string]any{"type": "string"}, "purchase_review_url": map[string]any{"type": "string", "format": "uri", "description": "Canonical Cloud app page where an authorized user reviews this plan and billing interval before starting checkout; opening this URL does not create a checkout session or complete a purchase."}}, "required": []string{"amount_minor", "currency"}},
						}},
					}, "required": []string{"code", "name", "entitlements"}},
				})}),
		},
		"/api/cloud/billing/portal": map[string]any{
			"post": cloudOp("Create billing portal session", "Creates a Stripe Customer Portal session for the authenticated hosted Cloud team. Requires team.manage_settings on the active team.", secCookie(), nil,
				jsonBody(map[string]any{
					"type": "object",
					"properties": map[string]any{
						"locale": map[string]any{"type": "string"},
					},
				}),
				map[string]any{
					"200": jsonSchemaResp("Billing portal session", map[string]any{
						"type": "object",
						"properties": map[string]any{
							"url": map[string]any{"type": "string"},
						},
						"required": []string{"url"},
					}),
					"401": errResp("Unauthorized"),
					"404": errResp("Cloud billing account not found"),
					"409": errResp("Stripe customer is not configured"),
					"502": errResp("Unable to start billing portal"),
				}),
		},
		"/api/cloud/billing/checkout": map[string]any{
			"post": cloudOp("Create billing checkout session", "Creates a Stripe Checkout session to upgrade the authenticated hosted Cloud team to a paid plan. Requires team.manage_settings on the active team. The cancellation URL retains the requested plan, interval, and team for recovery.", secCookie(), nil,
				jsonBody(map[string]any{
					"type": "object",
					"properties": map[string]any{
						"plan_code":          map[string]any{"type": "string", "enum": []string{"pro", "business"}},
						"billing":            map[string]any{"type": "string", "enum": []string{"monthly", "annual"}},
						"locale":             map[string]any{"type": "string"},
						"team_id":            map[string]any{"type": "string", "format": "uuid", "description": "Reject checkout if the active team has changed since review."},
						"expected_promotion": map[string]any{"type": "string", "description": "Require manual Stripe promotion-code entry to be available for the reviewed code."},
					},
					"required": []string{"plan_code"},
				}),
				map[string]any{
					"200": jsonSchemaResp("Billing checkout session", map[string]any{
						"type": "object",
						"properties": map[string]any{
							"url": map[string]any{"type": "string"},
						},
						"required": []string{"url"},
					}),
					"400": errResp("Invalid request"),
					"401": errResp("Unauthorized"),
					"403": errResp("Team billing access denied"),
					"404": errResp("Cloud billing account not found"),
					"409": errResp("Existing paid plan, conflicting checkout, active team changed, or reviewed promotion is unavailable"),
					"502": errResp("Unable to start checkout"),
				}),
		},
		"/api/cloud/billing/promotion": map[string]any{
			"post": cloudOp("Redeem a Cloud billing promotion", "Apply the entered promotion code to the active team's existing subscription. Requires team.manage_settings. The next eligible invoice receives the once-only discount.", secCookie(), nil,
				jsonBody(map[string]any{"type": "object", "properties": map[string]any{"team_id": map[string]any{"type": "string", "format": "uuid"}, "code": map[string]any{"type": "string"}}, "required": []string{"team_id", "code"}}),
				map[string]any{"204": map[string]any{"description": "Stripe confirmed the promotion on this subscription."}, "400": errResp("Invalid code or team"), "401": errResp("Unauthorized"), "403": errResp("Team billing access denied"), "409": errResp("Team, promotion, or subscription is ineligible"), "502": errResp("Unable to confirm promotion")}),
		},
		"/api/cloud/billing/state": map[string]any{
			"get": cloudOp("Get Cloud billing state", "Returns authoritative billing state for the authenticated active Cloud team. Requires team.manage_settings. A pending plan is reported only while checkout is pending; a paid plan is never described as Free.", secCookie(), []any{map[string]any{"name": "sync", "in": "query", "description": "Set to 1 to check a pending checkout against Stripe.", "schema": map[string]any{"type": "string", "enum": []string{"1"}}}}, nil,
				map[string]any{
					"200": jsonSchemaResp("Cloud billing state", map[string]any{"type": "object", "properties": map[string]any{
						"team_id":             map[string]any{"type": "string", "format": "uuid"},
						"plan_code":           map[string]any{"type": "string"},
						"subscription_status": map[string]any{"type": "string"},
						"promotion": map[string]any{"type": "object", "description": "Optional promotion for this billing customer. Redeem strictly before ends_at.", "properties": map[string]any{
							"code": map[string]any{"type": "string"}, "percent_off": map[string]any{"type": "number", "description": "Percentage off one invoice on successful redemption."}, "ends_at": map[string]any{"type": "string", "format": "date-time"},
							"prices": map[string]any{"type": "object", "description": "Quotes keyed by eligible plan (pro or business) then billing interval (monthly or annual).", "additionalProperties": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "object", "properties": map[string]any{
								"with_code_minor": map[string]any{"type": "integer", "description": "Price only after successful redemption."}, "regular_minor": map[string]any{"type": "integer"}, "currency": map[string]any{"type": "string"},
							}, "required": []string{"with_code_minor", "regular_minor", "currency"}}}},
						}, "required": []string{"code", "percent_off", "ends_at", "prices"}},
						"pending_plan_code": map[string]any{"type": "string", "enum": []string{"pro", "business"}},
						"billing":           map[string]any{"type": "string", "enum": []string{"monthly", "annual"}},
					}, "required": []string{"team_id", "plan_code", "subscription_status"}}),
					"401": errResp("Unauthorized"), "403": errResp("Team billing access denied"), "404": errResp("Cloud not hosted"),
				}),
		},
		"/api/cloud/webhooks/stripe": map[string]any{
			"post": cloudOp("Stripe webhook", "Processes Stripe billing lifecycle events for managed cloud subscriptions.", nil, nil, nil, map[string]any{
				"200": desc("Webhook processed"),
				"400": errResp("Invalid webhook"),
			}),
		},
		"/api/user/password": map[string]any{
			"post": op([]string{"Auth"}, "Change password", "Changes password for authenticated user.", secCookie(), nil,
				jsonBody(map[string]any{"type": "object", "properties": map[string]any{"current_password": map[string]any{"type": "string"}, "new_password": map[string]any{"type": "string", "minLength": 8}}, "required": []string{"current_password", "new_password"}}),
				map[string]any{"200": jsonRefResp("Status", "#/components/schemas/Status"), "403": errResp("Current password is incorrect")}),
		},

		"/api/user/profile": map[string]any{
			"get": op([]string{"User"}, "Get profile", "Returns authenticated user profile.", secCookie(), nil, nil, map[string]any{"200": jsonRefResp("User profile", "#/components/schemas/UserProfile")}),
			"put": op([]string{"User"}, "Update profile", "Updates authenticated user profile details.", secCookie(), nil,
				jsonBody(map[string]any{
					"type": "object",
					"properties": map[string]any{
						"email":      map[string]any{"type": "string", "format": "email"},
						"given_name": map[string]any{"type": "string"},
						"last_name":  map[string]any{"type": "string"},
					},
					"required": []string{"email"},
				}),
				map[string]any{
					"200": jsonRefResp("Updated profile", "#/components/schemas/UserProfile"),
					"400": errResp("Invalid request"),
					"403": errResp("A team requires SSO for this email"),
					"404": errResp("User not found"),
					"409": errResp("Email already exists"),
				}),
		},
		"/api/user/bootstrap": map[string]any{
			"get": internalOp(op([]string{"User"}, "Get dashboard bootstrap", "Returns authenticated dashboard startup context in one response.", secCookie(), nil, nil, map[string]any{
				"200": jsonRefResp("Dashboard bootstrap", "#/components/schemas/UserBootstrap"),
				"401": errResp("Unauthorized"),
			})),
		},
		"/api/user/avatar": map[string]any{
			"get": op([]string{"User"}, "Get avatar", "Proxies authenticated user's avatar image.", secCookie(), []any{paramRef("#/components/parameters/avatarSize")}, nil, map[string]any{"200": desc("Avatar image")}),
		},
		"/api/user/current-ip": map[string]any{
			"get": op([]string{"User"}, "Get current IP", "Returns the resolved client IP and single-host CIDR for quick exclusion setup.", secCookie(), nil, nil, map[string]any{
				"200": jsonSchemaResp("Current IP", map[string]any{
					"type": "object",
					"properties": map[string]any{
						"ip":   map[string]any{"type": "string"},
						"cidr": map[string]any{"type": "string"},
					},
					"required": []string{"ip", "cidr"},
				}),
			}),
		},
		"/api/user/exclusions/path-preview": map[string]any{
			"post": op([]string{"User"}, "Preview an exclusion path", "Normalizes a path or URL without saving a rule. A result of / matches every path in the chosen scope.", secCookie(), nil,
				jsonBody(map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"properties":           map[string]any{"path": map[string]any{"type": "string"}},
					"required":             []string{"path"},
				}),
				map[string]any{
					"200": jsonSchemaResp("Normalized path", map[string]any{
						"type":       "object",
						"properties": map[string]any{"path": map[string]any{"type": "string"}},
						"required":   []string{"path"},
					}),
					"400": errResp("Invalid request or path"),
					"401": desc("Unauthorized"),
				}),
		},
		"/api/user/preferences": map[string]any{
			"get": op([]string{"User"}, "Get user preferences", "Returns authenticated user preferences.", secCookie(), nil, nil, map[string]any{"200": jsonRefResp("Preferences", "#/components/schemas/UserPreferences")}),
			"put": op([]string{"User"}, "Update user preferences", "Updates only supplied preferences. Each layout key replaces its saved order or widths. Send an empty array to reset an order or an empty object to reset widths for that layout. Zero removes a width override. Omitted layouts keep their settings.", secCookie(), nil,
				jsonBody(map[string]any{"$ref": "#/components/schemas/UpdateUserPreferencesRequest"}),
				map[string]any{"200": jsonRefResp("Preferences", "#/components/schemas/UserPreferences")}),
		},
		"/api/user/onboarding": map[string]any{
			"get": op([]string{"User"}, "Get onboarding checklist", "Returns an onboarding checklist computed from sites, tracking status, team membership, and scheduled report state.", secCookie(), nil, nil,
				map[string]any{"200": jsonRefResp("Onboarding state", "#/components/schemas/UserOnboarding")}),
		},
		"/api/user/onboarding/dismiss": map[string]any{
			"post": op([]string{"User"}, "Dismiss onboarding checklist", "Persists the authenticated user's onboarding dismissal timestamp.", secCookie(), nil, nil,
				map[string]any{"200": jsonRefResp("Status", "#/components/schemas/Status")}),
		},
		"/api/user/teams": map[string]any{
			"post": op([]string{"Teams"}, "Create team", "Creates a new team and returns the created team payload.", secCookie(), nil,
				jsonBody(map[string]any{
					"type": "object",
					"properties": map[string]any{
						"name":     map[string]any{"type": "string"},
						"logo_url": map[string]any{"type": "string"},
					},
					"required": []string{"name"},
				}),
				map[string]any{
					"201": jsonRefResp("Created team", "#/components/schemas/TeamCreateResponse"),
					"400": errResp("Invalid request"),
					"403": errResp("Team limit reached"),
				}),
			"get": op([]string{"Teams"}, "List teams", "Returns all teams for the authenticated user and the current active team.", secCookie(), nil, nil,
				map[string]any{"200": jsonRefResp("Team list", "#/components/schemas/TeamListResponse")}),
		},
		"/api/user/teams/active": map[string]any{
			"put": op([]string{"Teams"}, "Set active team", "Sets the current active team context for the authenticated user.", secCookie(), nil,
				jsonBody(map[string]any{
					"type": "object",
					"properties": map[string]any{
						"team_id": map[string]any{"type": "string", "format": "uuid"},
					},
					"required": []string{"team_id"},
				}),
				map[string]any{
					"200": jsonRefResp("Active team response", "#/components/schemas/TeamActiveResponse"),
					"403": errResp("Access denied"),
				}),
		},
		"/api/user/teams/{id}": map[string]any{
			"patch": op([]string{"Teams"}, "Update team", "Updates team settings. This is the canonical update route.", secCookie(), []any{paramRef("#/components/parameters/teamID")},
				jsonBody(map[string]any{
					"type": "object",
					"properties": map[string]any{
						"name":     map[string]any{"type": "string"},
						"logo_url": map[string]any{"type": "string"},
					},
					"required": []string{"name"},
				}),
				map[string]any{
					"200": jsonRefResp("Status", "#/components/schemas/Status"),
					"400": errResp("Invalid request"),
					"403": errResp("Access denied"),
				}),
			"put": op([]string{"Teams"}, "Update team (deprecated)", "Deprecated compatibility alias for team updates. Use PATCH /api/user/teams/{id}.", secCookie(), []any{paramRef("#/components/parameters/teamID")},
				jsonBody(map[string]any{
					"type": "object",
					"properties": map[string]any{
						"name":     map[string]any{"type": "string"},
						"logo_url": map[string]any{"type": "string"},
					},
					"required": []string{"name"},
				}),
				map[string]any{
					"200": jsonRefResp("Status", "#/components/schemas/Status"),
					"400": errResp("Invalid request"),
					"403": errResp("Access denied"),
				}),
		},
		"/api/user/teams/{id}/exclusions": map[string]any{
			"get": op([]string{"Teams"}, "List team traffic exclusions", "Lists traffic exclusions owned by the team. Set effective=true to include inherited instance rules before team rules, newest-first within each scope. Inherited rows are read-only and omit cross-scope creator IDs. Requires team.manage_settings.", secCookie(), []any{
				paramRef("#/components/parameters/teamID"),
				map[string]any{"name": "effective", "in": "query", "description": "Include inherited instance rules.", "schema": map[string]any{"type": "boolean", "default": false}},
			}, nil, map[string]any{
				"200": jsonSchemaResp("Team traffic exclusions", map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/IPExclusion"}}),
				"403": errResp("Access denied"),
			}),
			"post": op([]string{"Teams"}, "Create team traffic exclusion", "Creates a forward-only CIDR, country, user-agent, or path exclusion for every site currently owned by the team. Requires team.manage_settings.", secCookie(), []any{paramRef("#/components/parameters/teamID")},
				jsonBody(map[string]any{"$ref": "#/components/schemas/IPExclusionCreateRequest"}),
				map[string]any{"201": jsonRefResp("Created team exclusion", "#/components/schemas/IPExclusion"), "400": errResp("Invalid exclusion rule"), "403": errResp("Access denied")}),
		},
		"/api/user/teams/{id}/exclusions/{ruleID}": map[string]any{
			"delete": op([]string{"Teams"}, "Delete team traffic exclusion", "Deletes a rule owned by this team. Instance rules returned by effective reads cannot be deleted through this route. Requires team.manage_settings.", secCookie(), []any{paramRef("#/components/parameters/teamID"), paramRef("#/components/parameters/ruleID")}, nil,
				map[string]any{"204": desc("Deleted"), "403": errResp("Access denied"), "404": errResp("Not found")}),
		},
		"/api/user/teams/{id}/tracking-domains": map[string]any{
			"get": op([]string{"Teams"}, "List tracking domains", "Lists custom tracking domains configured for the team, including DNS instructions and verification state. Requires team.manage_settings.", secCookie(), []any{paramRef("#/components/parameters/teamID")}, nil,
				map[string]any{
					"200": jsonSchemaResp("Tracking domains", map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/CustomTrackingDomain"}}),
					"403": errResp("Access denied"),
				}),
			"post": op([]string{"Teams"}, "Create tracking domain", "Creates a custom tracking domain for the team and returns the DNS TXT ownership record plus DNS target instructions. Requires team.manage_settings.", secCookie(), []any{paramRef("#/components/parameters/teamID")},
				jsonBody(map[string]any{"$ref": "#/components/schemas/CreateCustomTrackingDomainRequest"}),
				map[string]any{
					"201": jsonRefResp("Created tracking domain", "#/components/schemas/CustomTrackingDomain"),
					"400": errResp("Invalid hostname"),
					"403": errResp("Access denied"),
					"409": errResp("Hostname conflict"),
				}),
		},
		"/api/user/teams/{id}/tracking-domains/{domainId}/verify": map[string]any{
			"post": op([]string{"Teams"}, "Verify tracking domain", "Checks TXT ownership, DNS target, and HTTPS tracker availability for a team custom tracking domain. Requires team.manage_settings.", secCookie(), []any{paramRef("#/components/parameters/teamID"), paramRef("#/components/parameters/trackingDomainID")}, nil,
				map[string]any{
					"200": jsonRefResp("Tracking domain", "#/components/schemas/CustomTrackingDomain"),
					"403": errResp("Access denied"),
					"404": errResp("Tracking domain not found"),
				}),
		},
		"/api/user/teams/{id}/tracking-domains/{domainId}": map[string]any{
			"patch": op([]string{"Teams"}, "Update tracking domain", "Enables or disables a team custom tracking domain. Disabled domains are not offered as snippet hosts and cannot serve tracker traffic. Requires team.manage_settings.", secCookie(), []any{paramRef("#/components/parameters/teamID"), paramRef("#/components/parameters/trackingDomainID")},
				jsonBody(map[string]any{"$ref": "#/components/schemas/UpdateCustomTrackingDomainRequest"}),
				map[string]any{
					"200": jsonRefResp("Tracking domain", "#/components/schemas/CustomTrackingDomain"),
					"400": errResp("Invalid request"),
					"403": errResp("Access denied"),
					"404": errResp("Tracking domain not found"),
				}),
			"delete": op([]string{"Teams"}, "Delete tracking domain", "Deletes a team custom tracking domain. Deleted domains are not offered as snippet hosts and cannot serve tracker traffic. Requires team.manage_settings.", secCookie(), []any{paramRef("#/components/parameters/teamID"), paramRef("#/components/parameters/trackingDomainID")}, nil,
				map[string]any{
					"204": desc("Deleted"),
					"403": errResp("Access denied"),
					"404": errResp("Tracking domain not found"),
				}),
		},
		"/api/user/teams/{id}/transfer-ownership": map[string]any{
			"post": op([]string{"Teams"}, "Transfer team ownership", "Transfers ownership from the current owner to another existing team member.", secCookie(), []any{paramRef("#/components/parameters/teamID")},
				jsonBody(map[string]any{
					"type": "object",
					"properties": map[string]any{
						"target_user_id": map[string]any{"type": "string", "format": "uuid"},
					},
					"required": []string{"target_user_id"},
				}),
				map[string]any{
					"200": jsonRefResp("Status", "#/components/schemas/Status"),
					"400": errResp("Invalid target user"),
					"403": errResp("Only owners can transfer ownership"),
					"409": errResp("Transfer conflict"),
				}),
		},
		"/api/user/teams/{id}/archive": map[string]any{
			"post": op([]string{"Teams"}, "Archive team", "Archives a non-default team after all sites have been transferred or removed.", secCookie(), []any{paramRef("#/components/parameters/teamID")}, nil,
				map[string]any{
					"200": jsonRefResp("Archive team response", "#/components/schemas/TeamArchiveResponse"),
					"400": errResp("Cannot archive the default team or a team that still owns sites"),
					"403": errResp("Only owners can archive teams"),
				}),
		},
		"/api/user/teams/{id}/members": map[string]any{
			"get": op([]string{"Teams"}, "List team members", "Lists members for the specified team.", secCookie(), []any{paramRef("#/components/parameters/teamID")}, nil,
				map[string]any{"200": jsonSchemaResp("Team members", map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/TeamMember"}})}),
			"post": op([]string{"Teams"}, "Invite team member", "Creates an invitation or updates an existing member within the acting user’s team role permissions.", secCookie(), []any{paramRef("#/components/parameters/teamID")},
				jsonBody(map[string]any{
					"type": "object",
					"properties": map[string]any{
						"email": map[string]any{"type": "string", "format": "email"},
						"role":  map[string]any{"type": "string", "enum": []string{"owner", "admin", "member"}},
					},
					"required": []string{"email", "role"},
				}),
				map[string]any{
					"200": jsonSchemaResp("Invite or update response", map[string]any{
						"type": "object",
						"properties": map[string]any{
							"status":    map[string]any{"type": "string"},
							"is_invite": map[string]any{"type": "boolean"},
							"invite":    map[string]any{"$ref": "#/components/schemas/TeamInvite"},
						},
					}),
					"400": errResp("Invalid request or last team owner"),
					"403": errResp("Access denied"),
					"404": errResp("Team member not found"),
					"409": errResp("Invite or role change conflicts with current state"),
				}),
		},
		"/api/user/teams/{id}/invites": map[string]any{
			"get": op([]string{"Teams"}, "List team invites", "Lists pending invites for the specified team.", secCookie(), []any{paramRef("#/components/parameters/teamID")}, nil,
				map[string]any{
					"200": jsonSchemaResp("Team invites", map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/TeamInvite"}}),
					"403": errResp("Access denied"),
				}),
		},
		"/api/user/teams/{id}/audit": map[string]any{
			"get": op([]string{"Teams"}, "List team audit log", "Lists recent audit events for team management actions.", secCookie(), []any{
				paramRef("#/components/parameters/teamID"),
				map[string]any{
					"name":        "action",
					"in":          "query",
					"description": "Optional exact audit action to filter by.",
					"schema":      map[string]any{"type": "string"},
				},
				map[string]any{
					"name":        "outcome",
					"in":          "query",
					"description": "Optional exact audit outcome to filter by.",
					"schema":      map[string]any{"type": "string"},
				},
				map[string]any{
					"name":        "target_type",
					"in":          "query",
					"description": "Optional exact audit target type to filter by.",
					"schema":      map[string]any{"type": "string"},
				},
				map[string]any{
					"name":        "query",
					"in":          "query",
					"description": "Searches actor, target, details, IP, country, and request ID fields.",
					"schema":      map[string]any{"type": "string"},
				},
				map[string]any{
					"name":        "from",
					"in":          "query",
					"description": "Inclusive RFC3339 start timestamp.",
					"schema":      map[string]any{"type": "string", "format": "date-time"},
				},
				map[string]any{
					"name":        "to",
					"in":          "query",
					"description": "Inclusive RFC3339 end timestamp.",
					"schema":      map[string]any{"type": "string", "format": "date-time"},
				},
				map[string]any{
					"name":        "limit",
					"in":          "query",
					"description": "Maximum number of audit rows to return (default 25, max 200).",
					"schema":      map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
				},
				map[string]any{
					"name":        "offset",
					"in":          "query",
					"description": "Zero-based audit row offset for pagination.",
					"schema":      map[string]any{"type": "integer", "minimum": 0},
				},
			}, nil,
				map[string]any{
					"200": jsonRefResp("Team audit entries", "#/components/schemas/TeamAuditListResponse"),
					"400": errResp("Invalid query parameters"),
					"403": errResp("Access denied"),
				}),
		},
		"/api/user/teams/{id}/invites/{inviteId}/resend": map[string]any{
			"post": op([]string{"Teams"}, "Resend team invite", "Refreshes and resends a pending invite.", secCookie(), []any{
				paramRef("#/components/parameters/teamID"),
				map[string]any{"name": "inviteId", "in": "path", "required": true, "schema": map[string]any{"type": "string", "format": "uuid"}},
			}, nil,
				map[string]any{
					"200": jsonSchemaResp("Invite resend response", map[string]any{
						"type": "object",
						"properties": map[string]any{
							"status": map[string]any{"type": "string"},
							"invite": map[string]any{"$ref": "#/components/schemas/TeamInvite"},
						},
					}),
					"403": errResp("Access denied"),
					"404": errResp("Invite not found"),
				}),
		},
		"/api/user/teams/{id}/invites/{inviteId}": map[string]any{
			"delete": op([]string{"Teams"}, "Revoke team invite", "Revokes a pending invite.", secCookie(), []any{
				paramRef("#/components/parameters/teamID"),
				map[string]any{"name": "inviteId", "in": "path", "required": true, "schema": map[string]any{"type": "string", "format": "uuid"}},
			}, nil,
				map[string]any{
					"200": jsonRefResp("Status", "#/components/schemas/Status"),
					"403": errResp("Access denied"),
					"404": errResp("Invite not found"),
				}),
		},
		"/api/user/teams/{id}/members/{userId}": map[string]any{
			"delete": op([]string{"Teams"}, "Remove team member", "Removes a member from the specified team.", secCookie(), []any{paramRef("#/components/parameters/teamID"), paramRef("#/components/parameters/userID")}, nil,
				map[string]any{
					"200": jsonRefResp("Status", "#/components/schemas/Status"),
					"400": errResp("Cannot remove last owner"),
					"403": errResp("Access denied"),
					"404": errResp("Team member not found"),
				}),
		},
		"/api/user/teams/{id}/leave": map[string]any{
			"delete": op([]string{"Teams"}, "Leave team", "Removes the authenticated user from the specified team and returns the new active team.", secCookie(), []any{paramRef("#/components/parameters/teamID")}, nil,
				map[string]any{
					"200": jsonRefResp("Leave team response", "#/components/schemas/TeamLeaveResponse"),
					"400": errResp("Cannot leave your only team or last owner"),
					"403": errResp("Access denied"),
				}),
		},
		"/api/user/security": map[string]any{
			"get": op([]string{"User"}, "Get user security status", "Returns TOTP/passkey status.", secCookie(), nil, nil, map[string]any{"200": jsonRefResp("Security status", "#/components/schemas/UserSecurityStatus")}),
		},
		"/api/user/security/totp/setup/start": map[string]any{
			"post": op([]string{"User"}, "Start TOTP setup", "Starts TOTP enrollment and returns secret + OTPAuth URI.", secCookie(), nil, nil, map[string]any{"200": jsonRefResp("TOTP setup", "#/components/schemas/UserTOTPSetup")}),
		},
		"/api/user/security/totp/setup/verify": map[string]any{
			"post": op([]string{"User"}, "Verify TOTP setup", "Verifies TOTP code and enables TOTP.", secCookie(), nil,
				jsonBody(map[string]any{"type": "object", "properties": map[string]any{"code": map[string]any{"type": "string"}}, "required": []string{"code"}}),
				map[string]any{"200": jsonRefResp("Security status", "#/components/schemas/UserSecurityStatus")}),
		},
		"/api/user/security/totp/disable": map[string]any{
			"post": op([]string{"User"}, "Disable TOTP", "Disables TOTP after current code verification.", secCookie(), nil,
				jsonBody(map[string]any{"type": "object", "properties": map[string]any{"code": map[string]any{"type": "string"}}, "required": []string{"code"}}),
				map[string]any{"200": jsonRefResp("Security status", "#/components/schemas/UserSecurityStatus")}),
		},
		"/api/user/security/passkeys/register/start": map[string]any{
			"post": op([]string{"User"}, "Start passkey registration", "Creates passkey registration challenge and options.", secCookie(), nil,
				jsonBody(map[string]any{"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string"}}}),
				map[string]any{"200": jsonSchemaResp("Passkey creation options", map[string]any{"type": "object", "properties": map[string]any{"publicKey": map[string]any{"type": "object", "additionalProperties": true}}})}),
		},
		"/api/user/security/passkeys/register/finish": map[string]any{
			"post": op([]string{"User"}, "Finish passkey registration", "Verifies passkey attestation and stores credential.", secCookie(), nil,
				jsonBody(map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}, "type": map[string]any{"type": "string"}, "rawId": map[string]any{"type": "string"}, "response": map[string]any{"type": "object", "additionalProperties": true}}, "required": []string{"id", "type", "rawId", "response"}}),
				map[string]any{"200": jsonRefResp("Security status", "#/components/schemas/UserSecurityStatus")}),
		},
		"/api/user/security/passkeys/{id}": map[string]any{
			"delete": op([]string{"User"}, "Delete passkey", "Deletes a registered passkey only when another passkey, social provider, or enabled password remains usable.", secCookie(), []any{paramRef("#/components/parameters/passkeyID")}, nil,
				map[string]any{"204": desc("Passkey deleted"), "404": errResp("Passkey not found"), "409": errResp("Passkey is the last usable primary login method")}),
		},
		"/api/user/security/recovery-codes/regenerate": map[string]any{
			"post": op([]string{"User"}, "Regenerate recovery codes", "Generates a new one-time set of backup recovery codes for the authenticated user.", secCookie(), nil, nil,
				map[string]any{"200": jsonRefResp("Recovery codes", "#/components/schemas/UserRecoveryCodesResponse"), "409": errResp("Enable TOTP or register a passkey before generating recovery codes")}),
		},
		"/api/user/api-clients": map[string]any{
			"get": op([]string{"User"}, "List API clients", "Lists API clients for authenticated user.", secCookie(), nil, nil, map[string]any{"200": jsonSchemaResp("API clients", map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/APIClient"}})}),
			"post": op([]string{"User"}, "Create API client", "Creates delegated API client and returns one-time token. Site analytics, MCP, and ingest access require explicit site_roles grants.", secCookie(), nil,
				jsonBody(map[string]any{"type": "object", "properties": map[string]any{
					"name":          map[string]any{"type": "string"},
					"description":   map[string]any{"type": "string"},
					"instance_role": map[string]any{"type": "string"},
					"expires_at":    map[string]any{"type": "string", "format": "date-time"},
					"site_roles":    map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"site_id": map[string]any{"type": "string", "format": "uuid"}, "role": map[string]any{"type": "string"}}}},
				}, "required": []string{"name"}}),
				map[string]any{"201": jsonRefResp("Created API client", "#/components/schemas/APIClientCreateResponse")}),
		},
		"/api/user/api-clients/{id}": map[string]any{
			"put": op([]string{"User"}, "Update API client", "Updates delegated API client.", secCookie(), []any{paramRef("#/components/parameters/apiClientID")},
				jsonBody(map[string]any{"type": "object", "properties": map[string]any{
					"name":          map[string]any{"type": "string"},
					"description":   map[string]any{"type": "string"},
					"instance_role": map[string]any{"type": "string"},
					"expires_at":    map[string]any{"type": "string", "format": "date-time"},
					"revoked":       map[string]any{"type": "boolean"},
					"site_roles":    map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/APIClientSiteRole"}},
				}, "required": []string{"name", "instance_role"}}),
				map[string]any{"200": jsonRefResp("Updated API client", "#/components/schemas/APIClient")}),
			"delete": op([]string{"User"}, "Delete API client", "Deletes delegated API client.", secCookie(), []any{paramRef("#/components/parameters/apiClientID")}, nil, map[string]any{"204": desc("Deleted")}),
		},
		"/api/user/api-clients/{id}/rotate": map[string]any{
			"post": op([]string{"User"}, "Roll API client token", "Generates a new one-time token for an active delegated API client and immediately invalidates the previous token.", secCookie(), []any{paramRef("#/components/parameters/apiClientID")}, nil,
				map[string]any{
					"200": jsonRefResp("Rolled API client token", "#/components/schemas/APIClientCreateResponse"),
					"409": desc("API client is revoked or expired"),
				}),
		},
		"/api/user/teams/{id}/api-clients": map[string]any{
			"get": op([]string{"Teams"}, "List team API clients", "Lists team-owned API clients for a team owner or admin.", secCookie(), []any{paramRef("#/components/parameters/teamID")}, nil, map[string]any{"200": jsonSchemaResp("Team API clients", map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/APIClient"}})}),
			"post": op([]string{"Teams"}, "Create team API client", "Creates a team-owned API client and returns a one-time token. Team-owned clients can access only delegated site_roles grants within the team.", secCookie(), []any{paramRef("#/components/parameters/teamID")},
				jsonBody(map[string]any{"type": "object", "properties": map[string]any{
					"name":        map[string]any{"type": "string"},
					"description": map[string]any{"type": "string"},
					"expires_at":  map[string]any{"type": "string", "format": "date-time"},
					"site_roles":  map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/APIClientSiteRole"}},
				}, "required": []string{"name"}}),
				map[string]any{"201": jsonRefResp("Created team API client", "#/components/schemas/APIClientCreateResponse")}),
		},
		"/api/user/teams/{id}/api-clients/{clientId}": map[string]any{
			"put": op([]string{"Teams"}, "Update team API client", "Updates a team-owned API client.", secCookie(), []any{paramRef("#/components/parameters/teamID"), paramRef("#/components/parameters/teamAPIClientID")},
				jsonBody(map[string]any{"type": "object", "properties": map[string]any{
					"name":        map[string]any{"type": "string"},
					"description": map[string]any{"type": "string"},
					"expires_at":  map[string]any{"type": "string", "format": "date-time"},
					"revoked":     map[string]any{"type": "boolean"},
					"site_roles":  map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/APIClientSiteRole"}},
				}, "required": []string{"name"}}),
				map[string]any{"200": jsonRefResp("Updated team API client", "#/components/schemas/APIClient")}),
			"delete": op([]string{"Teams"}, "Delete team API client", "Deletes a team-owned API client.", secCookie(), []any{paramRef("#/components/parameters/teamID"), paramRef("#/components/parameters/teamAPIClientID")}, nil, map[string]any{"204": desc("Deleted")}),
		},
		"/api/user/teams/{id}/api-clients/{clientId}/rotate": map[string]any{
			"post": op([]string{"Teams"}, "Roll team API client token", "Generates a new one-time token for an active team-owned API client and immediately invalidates the previous token.", secCookie(), []any{paramRef("#/components/parameters/teamID"), paramRef("#/components/parameters/teamAPIClientID")}, nil,
				map[string]any{
					"200": jsonRefResp("Rolled team API client token", "#/components/schemas/APIClientCreateResponse"),
					"409": desc("API client is revoked or expired"),
				}),
		},

		"/api/user/permissions": map[string]any{
			"get": op([]string{"Permissions"}, "Get permission context", "Returns authenticated user's roles, raw permissions, and derived access capabilities.", secCookie(), nil, nil, map[string]any{"200": jsonRefResp("Permission context", "#/components/schemas/PermissionContext")}),
		},
	}
}

func serverPageviewIngestSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"site_id":         map[string]any{"type": "string", "format": "uuid", "description": "Required for OAuth tokens; must match the granted site resolved from url. Legacy API clients do not require this field."},
			"status_code":     map[string]any{"type": "integer", "minimum": 100, "maximum": 599, "description": "Final HTTP response status for this HTML pageview. Error pageviews retain only the escaped path and sanitized HTTP(S) referrer."},
			"url":             map[string]any{"type": "string", "format": "uri", "description": "Absolute page URL. The hostname resolves the configured HitKeep site. UTM values and hk_qr QR attribution are read from this URL query string."},
			"timestamp":       map[string]any{"type": "string", "format": "date-time", "description": "Canonical analytics time in RFC3339 format."},
			"visitor_ip":      map[string]any{"type": "string", "format": "ip", "description": "Trusted transient visitor IP context. Used to derive country, region, city, provider, and ASN metadata. HitKeep does not store the raw visitor IP."},
			"user_agent":      map[string]any{"type": "string", "description": "User agent from the original visitor request context."},
			"referrer":        map[string]any{"type": "string"},
			"viewport_width":  map[string]any{"type": "integer"},
			"viewport_height": map[string]any{"type": "integer"},
			"screen_width":    map[string]any{"type": "integer"},
			"screen_height":   map[string]any{"type": "integer"},
			"language":        map[string]any{"type": "string"},
			"dnt":             map[string]any{"type": "boolean", "description": "When true, HitKeep drops the record consistently with browser tracker privacy behavior."},
			"session_id":      map[string]any{"type": "string", "format": "uuid", "description": serverSessionDescription},
			"page_id":         map[string]any{"type": "string", "format": "uuid", "description": "Optional page identifier. Generated when omitted."},
		},
		"required": []string{"url", "timestamp", "visitor_ip", "user_agent"},
	}
}

func serverEventIngestSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"event_id":   map[string]any{"type": "string", "maxLength": 128, "pattern": "^[A-Za-z0-9._:-]+$", "description": "Optional stable retry identifier, namespaced by the resolved site. Keep the same identifier and payload across retries; do not reuse it for different events. Omit to preserve independent-event behavior."},
			"site_id":    map[string]any{"type": "string", "format": "uuid", "description": "Required for OAuth tokens; must match the granted site resolved from url. Legacy API clients do not require this field."},
			"url":        map[string]any{"type": "string", "format": "uri", "description": "Absolute page or event context URL. The hostname resolves the configured HitKeep site."},
			"timestamp":  map[string]any{"type": "string", "format": "date-time", "description": "Canonical analytics time in RFC3339 format."},
			"visitor_ip": map[string]any{"type": "string", "format": "ip", "description": "Trusted transient visitor IP context. Used to derive country, region, city, provider, and ASN metadata. HitKeep does not store the raw visitor IP."},
			"user_agent": map[string]any{"type": "string", "description": "User agent from the original visitor request context."},
			"name":       map[string]any{"type": "string", "description": "Custom event name."},
			"properties": map[string]any{"type": "object", "additionalProperties": true},
			"referrer":   map[string]any{"type": "string"},
			"dnt":        map[string]any{"type": "boolean", "description": "When true, HitKeep drops the record consistently with browser tracker privacy behavior."},
			"session_id": map[string]any{"type": "string", "format": "uuid", "description": serverSessionDescription + " Events without visitor_ip and user_agent receive individual sessions."},
		},
		"required":          []string{"url", "timestamp", "name"},
		"dependentRequired": map[string]any{"visitor_ip": []string{"user_agent"}, "user_agent": []string{"visitor_ip"}},
	}
}

func pageVisibleTimeIngestBody() map[string]any {
	schema := map[string]any{
		"type": "object", "required": []string{"pid", "ms"}, "additionalProperties": false,
		"properties": map[string]any{
			"pid": map[string]any{"type": "string", "format": "uuid", "description": "Page ID sent with the pageview."},
			"ms":  map[string]any{"type": "integer", "minimum": 0, "maximum": api.MaxPageVisibleTimeMS},
		},
	}
	return map[string]any{"required": true, "content": map[string]any{
		"application/json": map[string]any{"schema": schema},
		"text/plain": map[string]any{"schema": map[string]any{
			"type": "string", "contentMediaType": "application/json", "contentSchema": schema,
		}, "example": `{"pid":"41440da4-8320-4476-83cf-3d8e3241a4a7","ms":1200}`},
	}}
}
