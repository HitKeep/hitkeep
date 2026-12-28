package mcpserver

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"hitkeep/analyticstools"
	"hitkeep/api"
	authcore "hitkeep/auth"
	"hitkeep/config"
	"hitkeep/database"
	json "hitkeep/jsonapi"
	"hitkeep/mcptest"
	"hitkeep/opportunities"
	"hitkeep/testutil/testdb"
)

func TestMCPLogMiddlewareDoesNotLogRawErrors(t *testing.T) {
	const rawError = "provider response authorization=Bearer do-not-log"
	var logs bytes.Buffer
	service := &service{logger: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	next := func(context.Context, string, mcp.Request) (mcp.Result, error) {
		return nil, errors.New(rawError)
	}

	_, err := service.logMiddleware()(next)(context.Background(), "tools/call", nil)
	if err == nil {
		t.Fatal("expected protocol error")
	}
	if strings.Contains(logs.String(), rawError) {
		t.Fatalf("raw protocol error appeared in logs: %s", logs.String())
	}
	if !strings.Contains(logs.String(), "outcome=protocol_error") || !strings.Contains(logs.String(), "error_kind=protocol_error") {
		t.Fatalf("expected safe protocol error fields: %s", logs.String())
	}
	if !strings.Contains(logs.String(), "mcp.method=tools/call") {
		t.Fatalf("expected MCP request fields to be grouped: %s", logs.String())
	}

	logs.Reset()
	toolResult := &mcp.CallToolResult{}
	toolResult.SetError(errors.New(rawError))
	toolNext := func(context.Context, string, mcp.Request) (mcp.Result, error) {
		return toolResult, nil
	}
	if _, err := service.logMiddleware()(toolNext)(context.Background(), "tools/call", nil); err != nil {
		t.Fatalf("tool result should not return protocol error: %v", err)
	}
	if strings.Contains(logs.String(), rawError) {
		t.Fatalf("raw tool error appeared in logs: %s", logs.String())
	}
	if !strings.Contains(logs.String(), "outcome=tool_error") || !strings.Contains(logs.String(), "error_kind=tool_error") {
		t.Fatalf("expected safe tool error fields: %s", logs.String())
	}
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: rawError, Arguments: json.RawMessage(`{"site_id":"do-not-log"}`)}}
	for _, tc := range []struct {
		err  error
		kind string
	}{
		{nil, "tool_error"},
		{analyticstools.InvalidInput("bad filter %s", rawError), "invalid_input"},
		{errForbidden, "access_denied"},
		{errSiteUnavailable, "storage"},
		{analyticstools.ErrDocsFetch, "upstream"},
		{context.DeadlineExceeded, "timeout"},
		{context.Canceled, "canceled"},
	} {
		logs.Reset()
		toolResult = &mcp.CallToolResult{IsError: true}
		if tc.err != nil {
			toolResult.SetError(tc.err)
		}
		got, err := service.logMiddleware()(toolNext)(t.Context(), "tools/call", req)
		if got != toolResult || err != nil || toolResult.GetError() != tc.err {
			t.Fatal("middleware changed the result")
		}
		if line := logs.String(); !strings.Contains(line, "error_kind="+tc.kind) || !strings.Contains(line, "tool=unknown") || strings.Contains(line, "do-not-log") || strings.Contains(line, "site_id") {
			t.Fatalf("unsafe or incorrect tool diagnostic: %s", line)
		}
	}
	logs.Reset()
	rpc := &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: rawError}
	_, err = service.logMiddleware()(func(context.Context, string, mcp.Request) (mcp.Result, error) {
		return nil, rpc
	})(t.Context(), rawError, nil)
	if err != rpc || !strings.Contains(logs.String(), "error_kind=unsupported_method") || strings.Contains(logs.String(), "do-not-log") {
		t.Fatalf("unexpected protocol result or log: %v, %s", err, logs.String())
	}
}

func TestMCPServerRequiresBearerToken(t *testing.T) {
	store, _, _ := setupMCPStore(t)
	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+conf.MCPPath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}
}

func TestMCPServerSupportsSessionlessDiscoveryAndCacheHints(t *testing.T) {
	store, _, token := setupMCPStore(t)
	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	meta := map[string]any{
		"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
		"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "test-client", "version": "test"},
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
	}
	call := func(method string, params map[string]any, headers map[string]string) (int, http.Header, []byte) {
		t.Helper()
		if params == nil {
			params = map[string]any{}
		}
		params["_meta"] = meta
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+conf.MCPPath, strings.NewReader(string(body)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Mcp-Protocol-Version", "2026-07-28")
		req.Header.Set("Mcp-Method", method)
		for key, value := range headers {
			req.Header.Set(key, value)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		responseBody, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, resp.Header, responseBody
	}

	status, headers, body := call("server/discover", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("server/discover status = %d, body = %s", status, body)
	}
	if headers.Get("Mcp-Session-Id") != "" {
		t.Fatalf("sessionless discover returned Mcp-Session-Id: %q", headers.Get("Mcp-Session-Id"))
	}
	var discover struct {
		Result mcp.DiscoverResult `json:"result"`
		Error  any                `json:"error"`
	}
	if err := json.Unmarshal(body, &discover); err != nil {
		t.Fatalf("decode server/discover: %v; body = %s", err, body)
	}
	if discover.Error != nil {
		t.Fatalf("server/discover returned error: %v", discover.Error)
	}
	if !slices.Contains(discover.Result.SupportedVersions, "2026-07-28") {
		t.Fatalf("server/discover versions = %v, want 2026-07-28", discover.Result.SupportedVersions)
	}
	if discover.Result.Capabilities == nil || discover.Result.Capabilities.Tools == nil || discover.Result.Capabilities.Resources == nil {
		t.Fatalf("server/discover capabilities unexpectedly advertise deprecated or missing features: %+v", discover.Result.Capabilities)
	}
	var capabilityFields map[string]json.RawMessage
	capabilityJSON, err := json.Marshal(discover.Result.Capabilities)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(capabilityJSON, &capabilityFields); err != nil {
		t.Fatal(err)
	}
	if _, advertised := capabilityFields["logging"]; advertised {
		t.Fatalf("deprecated logging capability advertised: %s", capabilityJSON)
	}
	if discover.Result.Capabilities.Tools.ListChanged || discover.Result.Capabilities.Resources.ListChanged || discover.Result.Capabilities.Resources.Subscribe {
		t.Fatalf("server/discover capabilities advertise stateful changes: %+v", discover.Result.Capabilities)
	}
	if discover.Result.TTLMs != int(mcpListCacheTTL/time.Millisecond) || discover.Result.CacheScope != "private" {
		t.Fatalf("server/discover cache = ttl %d scope %q, want %d/private", discover.Result.TTLMs, discover.Result.CacheScope, int(mcpListCacheTTL/time.Millisecond))
	}

	status, _, body = call("tools/list", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("tools/list status = %d, body = %s", status, body)
	}
	var list struct {
		Result mcp.ListToolsResult `json:"result"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("decode tools/list: %v; body = %s", err, body)
	}
	if list.Result.TTLMs != int(mcpListCacheTTL/time.Millisecond) || list.Result.CacheScope != "private" {
		t.Fatalf("tools/list cache = ttl %d scope %q, want %d/private", list.Result.TTLMs, list.Result.CacheScope, int(mcpListCacheTTL/time.Millisecond))
	}

	status, _, body = call("tools/list", nil, map[string]string{"Mcp-Method": "resources/list"})
	if status != http.StatusBadRequest || !strings.Contains(string(body), "header mismatch") {
		t.Fatalf("conflicting standardized header status/body = %d/%s, want 400/header mismatch", status, body)
	}

	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		req, err := http.NewRequestWithContext(t.Context(), method, ts.URL+conf.MCPPath, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("%s status = %d, want 405", method, resp.StatusCode)
		}
	}
}

func TestMCPServerInitializesWithConfiguredPublicHostBehindLoopback(t *testing.T) {
	store, _, token := setupMCPStore(t)
	conf := testMCPConfig(t, "")
	conf.PublicURL = "https://analytics.example.com"
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	req := newMCPInitializeHTTPRequest(t, ts.URL+conf.MCPPath, token)
	req.Host = "analytics.example.com"

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("initialize request: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected public host initialize to succeed, got %d %q", resp.StatusCode, string(body))
	}
}

func TestMCPServerReturnsUnauthorizedForValidPublicHostWithoutBearer(t *testing.T) {
	store, _, _ := setupMCPStore(t)
	conf := testMCPConfig(t, "")
	conf.PublicURL = "https://analytics.example.com"
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	req := newMCPInitializeHTTPRequest(t, ts.URL+conf.MCPPath, "")
	req.Host = "analytics.example.com:443"

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("initialize request: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected valid public host without bearer to get 401, got %d %q", resp.StatusCode, string(body))
	}
}

func TestMCPServerRejectsUnexpectedHostBeforeAuth(t *testing.T) {
	store, _, token := setupMCPStore(t)
	conf := testMCPConfig(t, "")
	conf.PublicURL = "https://analytics.example.com"
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	req := newMCPInitializeHTTPRequest(t, ts.URL+conf.MCPPath, token)
	req.Host = "unexpected.example.com"

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("initialize request: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected unexpected host to get 403, got %d %q", resp.StatusCode, string(body))
	}
}

func TestMCPRequestHostUsesForwardedHostFromTrustedProxy(t *testing.T) {
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "http://127.0.0.1:8080/mcp", nil)
	req.Host = "127.0.0.1:8080"
	req.RemoteAddr = "10.0.0.5:44321"
	req.Header.Set("X-Forwarded-Host", "analytics.example.com")

	host, allowLoopbackHost := mcpRequestHost(req, []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")})
	if host != "analytics.example.com" {
		t.Fatalf("expected trusted forwarded host, got %q", host)
	}
	if allowLoopbackHost {
		t.Fatal("expected trusted proxy forwarded host to disable loopback host allowance")
	}
}

func TestMCPRequestHostIgnoresForwardedHostFromUntrustedProxy(t *testing.T) {
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "http://127.0.0.1:8080/mcp", nil)
	req.Host = "127.0.0.1:8080"
	req.RemoteAddr = "198.51.100.10:44321"
	req.Header.Set("X-Forwarded-Host", "analytics.example.com")

	host, allowLoopbackHost := mcpRequestHost(req, []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")})
	if host != "127.0.0.1:8080" {
		t.Fatalf("expected direct request host, got %q", host)
	}
	if allowLoopbackHost {
		t.Fatal("expected untrusted external remote to disable loopback host allowance")
	}
}

func TestMCPRequestHostIgnoresStandardForwardedHost(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/mcp", nil)
	req.Host = "127.0.0.1:8080"
	req.RemoteAddr = "10.0.0.5:44321"
	req.Header.Set("Forwarded", `for=203.0.113.10;proto=https;host="analytics.example.com:443"`)

	host, allowLoopbackHost := mcpRequestHost(req, []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")})
	if host != req.Host {
		t.Fatalf("expected original host, got %q", host)
	}
	if allowLoopbackHost {
		t.Fatal("expected trusted proxy forwarded host to disable loopback host allowance")
	}
}

func TestMCPRequestHostIgnoresForwardedHostWhenTrustedProxiesTrustAll(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "http://unexpected.example.com/mcp", nil)
	req.Host = "unexpected.example.com"
	req.RemoteAddr = "198.51.100.10:44321"
	req.Header.Set("X-Forwarded-Host", "analytics.example.com")

	host, allowLoopbackHost := mcpRequestHost(req, []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/0"),
		netip.MustParsePrefix("::/0"),
	})
	if host != "unexpected.example.com" {
		t.Fatalf("expected direct request host for trust-all proxies, got %q", host)
	}
	if allowLoopbackHost {
		t.Fatal("expected external trust-all remote to disable loopback host allowance")
	}
}

func TestMCPRequestHostDisablesLoopbackAllowanceForProxyWithoutForwardedHost(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/mcp", nil)
	req.Host = "127.0.0.1:8080"
	req.RemoteAddr = "10.0.0.5:44321"

	host, allowLoopbackHost := mcpRequestHost(req, []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")})
	if host != "127.0.0.1:8080" {
		t.Fatalf("expected backend request host, got %q", host)
	}
	if allowLoopbackHost {
		t.Fatal("expected proxy request without forwarded host to disable loopback host allowance")
	}
}

func TestMCPSiteOverviewAcceptsAIVisibilityFilters(t *testing.T) {
	store, site, token := setupMCPStore(t)
	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	from := time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339)
	to := time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339)
	for _, filterType := range []string{"ai_bot", "ai_bot_category", "ai_source"} {
		res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
			Name: "hitkeep_get_site_overview",
			Arguments: map[string]any{
				"site_id": site.ID.String(),
				"from":    from,
				"to":      to,
				"filters": []map[string]any{{"type": filterType, "value": "GPTBot"}},
			},
		})
		if err != nil {
			t.Fatalf("CallTool %s: %v", filterType, err)
		}
		if res.IsError {
			t.Fatalf("expected %s filter to be accepted, got %s", filterType, mcpToolErrorText(res))
		}
	}

	rejected, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "hitkeep_get_site_overview",
		Arguments: map[string]any{
			"site_id": site.ID.String(),
			"from":    from,
			"to":      to,
			"filters": []map[string]any{{"type": "qr_code_id", "value": site.ID.String()}},
		},
	})
	if err != nil {
		t.Fatalf("CallTool qr_code_id: %v", err)
	}
	if !rejected.IsError {
		t.Fatal("expected the dashboard-only qr_code_id filter to be rejected")
	}
}

func TestMCPHostValidationNormalizesPublicURLAndLoopbackHosts(t *testing.T) {
	tests := []struct {
		name              string
		publicURL         string
		requestHost       string
		allowLoopbackHost bool
		want              bool
	}{
		{
			name:        "https public URL accepts omitted default port",
			publicURL:   "https://analytics.example.com",
			requestHost: "analytics.example.com",
			want:        true,
		},
		{
			name:        "https public URL accepts explicit default port",
			publicURL:   "https://analytics.example.com",
			requestHost: "analytics.example.com:443",
			want:        true,
		},
		{
			name:        "public host comparison ignores case and trailing dot",
			publicURL:   "https://analytics.example.com",
			requestHost: "ANALYTICS.EXAMPLE.COM.",
			want:        true,
		},
		{
			name:        "https public URL rejects wrong default port",
			publicURL:   "https://analytics.example.com",
			requestHost: "analytics.example.com:80",
			want:        false,
		},
		{
			name:        "http public URL accepts explicit default port",
			publicURL:   "http://analytics.example.com",
			requestHost: "analytics.example.com:80",
			want:        true,
		},
		{
			name:        "non-default public URL port requires request port",
			publicURL:   "http://analytics.example.com:8080",
			requestHost: "analytics.example.com",
			want:        false,
		},
		{
			name:        "non-default public URL port accepts matching request port",
			publicURL:   "http://analytics.example.com:8080",
			requestHost: "analytics.example.com:8080",
			want:        true,
		},
		{
			name:              "localhost stays accepted for development",
			publicURL:         "https://analytics.example.com",
			requestHost:       "localhost:8080",
			allowLoopbackHost: true,
			want:              true,
		},
		{
			name:              "ipv4 loopback stays accepted for development",
			publicURL:         "https://analytics.example.com",
			requestHost:       "127.0.0.1:8080",
			allowLoopbackHost: true,
			want:              true,
		},
		{
			name:              "ipv6 loopback stays accepted for development",
			publicURL:         "https://analytics.example.com",
			requestHost:       "[::1]:8080",
			allowLoopbackHost: true,
			want:              true,
		},
		{
			name:        "loopback host is rejected without local request allowance",
			publicURL:   "https://analytics.example.com",
			requestHost: "127.0.0.1:8080",
			want:        false,
		},
		{
			name:        "localhost suffix is not loopback",
			publicURL:   "https://analytics.example.com",
			requestHost: "localhost.evil.example",
			want:        false,
		},
		{
			name:        "unexpected public host is rejected",
			publicURL:   "https://analytics.example.com",
			requestHost: "other.example.com",
			want:        false,
		},
		{
			name:        "malformed trailing bracket is rejected",
			publicURL:   "https://analytics.example.com",
			requestHost: "analytics.example.com]",
			want:        false,
		},
		{
			name:        "malformed leading bracket is rejected",
			publicURL:   "https://analytics.example.com",
			requestHost: "[analytics.example.com",
			want:        false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isAllowedMCPHost(tt.requestHost, tt.publicURL, tt.allowLoopbackHost); got != tt.want {
				t.Fatalf("isAllowedMCPHost(%q, %q) = %v, want %v", tt.requestHost, tt.publicURL, got, tt.want)
			}
		})
	}
}

func TestMCPServerRejectsMalformedAndRevokedBearerToken(t *testing.T) {
	store, _, token := setupMCPStore(t)
	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	req := httptest.NewRequest(http.MethodPost, ts.URL+conf.MCPPath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Token "+token)
	req.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected malformed auth to get 401, got %d", rec.Code)
	}

	authz, err := store.GetAPIClientAuth(context.Background(), token)
	if err != nil {
		t.Fatalf("GetAPIClientAuth: %v", err)
	}
	if authz == nil {
		t.Fatalf("expected token to resolve before revocation")
	}
	if _, err := store.UpdateAPIClient(context.Background(), authz.UserID, authz.ClientID, "revoked", "", authz.InstanceRole, authz.SiteRoles, nil, true); err != nil {
		t.Fatalf("UpdateAPIClient revoke: %v", err)
	}

	req = httptest.NewRequest(http.MethodPost, ts.URL+conf.MCPPath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.RemoteAddr = "127.0.0.1:12345"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected revoked token to get 401, got %d", rec.Code)
	}
}

func TestMCPToolsListAndSiteOverview(t *testing.T) {
	store, site, token := setupMCPStore(t)
	if err := store.CreateFunnel(context.Background(), &api.Funnel{
		SiteID: site.ID,
		Name:   "Homepage funnel",
		Steps:  []api.FunnelStep{{Type: "path", Value: "/"}},
	}); err != nil {
		t.Fatalf("CreateFunnel: %v", err)
	}
	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if !hasTool(tools.Tools, "hitkeep_get_site_overview") {
		t.Fatalf("expected hitkeep_get_site_overview in tool list")
	}
	if !hasTool(tools.Tools, "hitkeep_get_web_vitals") {
		t.Fatalf("expected hitkeep_get_web_vitals in tool list")
	}
	for _, tool := range tools.Tools {
		mcptest.RequireObjectFormPropertySchemas(t, tool.Name, "input", tool.InputSchema)
		mcptest.RequireObjectFormPropertySchemas(t, tool.Name, "output", tool.OutputSchema)
	}

	sites, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "hitkeep_list_sites"})
	if err != nil {
		t.Fatalf("CallTool list sites: %v", err)
	}
	if sites.IsError {
		t.Fatalf("expected list sites success, got %+v", sites.Content)
	}

	from := time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339)
	to := time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339)
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "hitkeep_get_site_overview",
		Arguments: map[string]any{
			"site_id": site.ID.String(),
			"from":    from,
			"to":      to,
		},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res.IsError {
		t.Fatalf("expected successful tool call, got %+v", res.Content)
	}

	var raw []byte
	raw, err = json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	var output analyticstools.SiteOverviewOutput
	if err := json.Unmarshal(raw, &output); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	if output.Stats == nil || output.Stats.TotalPageviews != 1 {
		t.Fatalf("expected one pageview, got %+v", output.Stats)
	}
	if len(output.Stats.Goals) != 1 || output.Stats.Goals[0].GoalID == "" {
		t.Fatalf("expected string goal id in overview output, got %+v", output.Stats.Goals)
	}
	if len(output.Stats.Funnels) != 1 || output.Stats.Funnels[0].ID == "" || output.Stats.Funnels[0].SiteID != site.ID.String() {
		t.Fatalf("expected string funnel and site ids in overview output, got %+v", output.Stats.Funnels)
	}
	if len(output.Stats.TopCities) != 1 || output.Stats.TopCities[0].Name != "Mountain View" {
		t.Fatalf("expected city aggregate in overview output, got %+v", output.Stats.TopCities)
	}
	if len(output.Stats.TopProviders) != 1 || output.Stats.TopProviders[0].Name != "Google LLC" {
		t.Fatalf("expected provider aggregate in overview output, got %+v", output.Stats.TopProviders)
	}
	if len(output.Stats.TopASNs) != 1 || output.Stats.TopASNs[0].Name != "AS15169 Google LLC" {
		t.Fatalf("expected ASN aggregate in overview output, got %+v", output.Stats.TopASNs)
	}
}

func TestMCPEcommerceReturnsGeoNetworkAggregatesOnly(t *testing.T) {
	store, site, token := setupMCPStore(t)
	ctx := context.Background()
	eventTime := time.Now().UTC().Add(-30 * time.Minute)
	sessionID := uuid.New()
	city := "Berlin"
	provider := "Hetzner Online GmbH"
	asn := 24940
	asnOrg := "Hetzner Online GmbH"
	userAgent := "RawBot/1.0"
	if err := store.CreateHit(ctx, &api.Hit{
		SiteID:    site.ID,
		SessionID: sessionID,
		PageID:    uuid.New(),
		Timestamp: eventTime,
		Path:      "/checkout",
		UserAgent: &userAgent,
		City:      &city,
		Provider:  &provider,
		ASN:       &asn,
		ASNOrg:    &asnOrg,
	}); err != nil {
		t.Fatalf("CreateHit: %v", err)
	}
	if err := store.CreateEvent(ctx, &api.Event{
		SiteID:    site.ID,
		SessionID: sessionID,
		Name:      "begin_checkout",
		Timestamp: eventTime.Add(5 * time.Minute),
		Properties: map[string]any{
			"items": []map[string]any{
				{"item_id": "pro-plan", "item_name": "Pro Plan", "quantity": 1, "price": 120.0},
			},
		},
	}); err != nil {
		t.Fatalf("CreateEvent: %v", err)
	}
	for _, id := range []uuid.UUID{sessionID, uuid.New()} {
		if err := store.CreateEvent(ctx, &api.Event{
			SiteID: site.ID, SessionID: id, Name: "purchase", Timestamp: eventTime.Add(10 * time.Minute),
			Properties: map[string]any{"currency": "EUR", "value": 120},
		}); err != nil {
			t.Fatal(err)
		}
	}

	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	ecommerceTool := findTool(tools.Tools, "hitkeep_get_ecommerce")
	if ecommerceTool == nil {
		t.Fatalf("expected hitkeep_get_ecommerce in tool list")
	}
	requireMCPEcommerceToolDescribesGeoNetworkAggregates(t, ecommerceTool)

	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "hitkeep_get_ecommerce",
		Arguments: map[string]any{
			"site_id": site.ID.String(),
			"from":    eventTime.Add(-time.Hour).Format(time.RFC3339),
			"to":      eventTime.Add(time.Hour).Format(time.RFC3339),
		},
	})
	requireSuccessfulMCPTool(t, res, err)
	raw := marshalMCPStructuredContent(t, res)
	var output analyticstools.EcommerceOutput
	if err := json.Unmarshal([]byte(raw), &output); err != nil {
		t.Fatalf("unmarshal ecommerce output: %v", err)
	}
	if output.Summary == nil {
		t.Fatalf("expected ecommerce summary, got %+v", output)
	}
	requireMCPEcommerceGeoNetworkSummary(t, output.Summary)
	if s := output.Summary; s.CheckoutConversionRate != 200 || s.CompletedCheckoutSessions != 1 || s.LinkedOrders != 1 ||
		s.CheckoutCompletionRate == nil || *s.CheckoutCompletionRate != 100 || s.OrderLinkageRate == nil || *s.OrderLinkageRate != 50 {
		t.Fatalf("missing distinct checkout measures: %+v", s)
	}
	if strings.Contains(raw, "RawBot/1.0") || strings.Contains(raw, "session_id") || strings.Contains(raw, "page_id") {
		t.Fatalf("expected MCP ecommerce output to omit raw visitor fields, got %s", raw)
	}
}

func TestMCPWebVitalsReturnsAggregateOnly(t *testing.T) {
	store, site, token := setupMCPStore(t)
	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "hitkeep_get_web_vitals",
		Arguments: map[string]any{
			"site_id":       site.ID.String(),
			"from":          time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339),
			"to":            time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339),
			"metric":        "LCP",
			"include_pages": true,
		},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	requireSuccessfulMCPTool(t, res, err)

	raw := marshalMCPStructuredContent(t, res)
	var output analyticstools.WebVitalsOutput
	if err := json.Unmarshal([]byte(raw), &output); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	if len(output.Summary) == 0 || output.Summary[0].Samples == 0 {
		t.Fatalf("expected aggregate Web Vitals summary, got %+v", output.Summary)
	}
	if len(output.Pages) != 1 || output.Pages[0].Path != "/pricing" {
		t.Fatalf("expected aggregate page breakdown only, got %+v", output.Pages)
	}
	if strings.Contains(raw, "session_id") || strings.Contains(raw, "page_id") || strings.Contains(raw, "tracker_version") {
		t.Fatalf("expected MCP output to omit raw Web Vitals sample fields, got %s", raw)
	}
}

func TestMCPAnnotationsReturnsScopedNotesWithoutAuthors(t *testing.T) {
	store, site, token := setupMCPStore(t)
	ctx := context.Background()
	authorID, err := store.CreateUser(ctx, "annotation-author@example.test", "hash")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	otherSite, err := store.CreateSite(ctx, authorID, "unscoped-annotations.example.test")
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	now := time.Now().UTC()
	end := now.Add(time.Hour)
	if _, err := store.CreateAnnotation(ctx, site.ID, api.AnnotationInput{StartsAt: now, EndsAt: &end, Body: "Pricing launch"}, authorID); err != nil {
		t.Fatalf("CreateAnnotation: %v", err)
	}
	if _, err := store.CreateAnnotation(ctx, otherSite.ID, api.AnnotationInput{StartsAt: now, Body: "Other team"}, authorID); err != nil {
		t.Fatalf("CreateAnnotation other: %v", err)
	}

	conf := testMCPConfig(t, "")
	ts := httptest.NewServer(NewHandler(conf, store, nil, nil, testMCPLogger()))
	defer ts.Close()
	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "hitkeep_get_annotations",
		Arguments: map[string]any{"site_id": site.ID.String()},
	})
	requireSuccessfulMCPTool(t, res, err)
	raw := marshalMCPStructuredContent(t, res)
	var output analyticstools.AnnotationsOutput
	if err := json.Unmarshal([]byte(raw), &output); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	if len(output.Annotations) != 1 || output.Annotations[0].Body != "Pricing launch" || output.Annotations[0].EndsAt == "" {
		t.Fatalf("annotations = %+v", output.Annotations)
	}
	if strings.Contains(raw, "created_by") || strings.Contains(raw, authorID.String()) {
		t.Fatalf("annotations must not expose authors: %s", raw)
	}

	rejected, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "hitkeep_get_annotations",
		Arguments: map[string]any{"site_id": otherSite.ID.String()},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if !rejected.IsError {
		t.Fatalf("expected tool error for unscoped site")
	}
}

func TestMCPWebVitalsReturnsGeoNetworkBreakdown(t *testing.T) {
	store, site, token := setupMCPStore(t)
	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "hitkeep_get_web_vitals",
		Arguments: map[string]any{
			"site_id":             site.ID.String(),
			"from":                time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339),
			"to":                  time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339),
			"metric":              "LCP",
			"breakdown_dimension": "city",
		},
	})
	requireSuccessfulMCPTool(t, res, err)

	raw := marshalMCPStructuredContent(t, res)
	if !strings.Contains(raw, `"breakdown"`) || !strings.Contains(raw, "Mountain View") {
		t.Fatalf("expected aggregate city breakdown in Web Vitals MCP output, got %s", raw)
	}
	if strings.Contains(raw, "session_id") || strings.Contains(raw, "page_id") || strings.Contains(raw, "tracker_version") {
		t.Fatalf("expected MCP output to omit raw Web Vitals sample fields, got %s", raw)
	}
}

func TestMCPToolDeniesUnscopedSite(t *testing.T) {
	store, _, token := setupMCPStore(t)
	ctx := context.Background()
	otherUserID, err := store.CreateUser(ctx, "other@mcp.test", "hash")
	if err != nil {
		t.Fatalf("CreateUser other: %v", err)
	}
	otherSite, err := store.CreateSite(ctx, otherUserID, "other-mcp.example.com")
	if err != nil {
		t.Fatalf("CreateSite other: %v", err)
	}

	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "hitkeep_get_site_overview",
		Arguments: map[string]any{
			"site_id": otherSite.ID.String(),
		},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if !res.IsError {
		t.Fatalf("expected tool error for unscoped site")
	}
}

func TestMCPHistoryUsesClientGrantAndSite(t *testing.T) {
	store, site, reader := setupMCPStore(t)
	_, manager, err := store.CreateAPIClient(t.Context(), site.UserID, "history-reader", "", authcore.InstanceUser, map[uuid.UUID]authcore.SiteRole{site.ID: authcore.SiteOwner}, nil)
	if err != nil {
		t.Fatal(err)
	}
	conf := testMCPConfig(t, "")
	server := httptest.NewServer(NewHandler(conf, store, nil, nil, testMCPLogger()))
	defer server.Close()
	for _, tc := range []struct {
		token   string
		allowed bool
	}{{reader, false}, {manager, true}} {
		session := connectMCPClient(t, server.URL+conf.MCPPath, tc.token)
		for _, read := range []struct {
			name    string
			args    map[string]any
			allowed bool
		}{
			{analyticstools.ToolGA4Views, map[string]any{"from": "2026-04-01", "to": "2026-04-01"}, tc.allowed},
			{analyticstools.ToolDataForSEOCitations, map[string]any{"platform": "google"}, true},
			{analyticstools.ToolTrackingStatus, map[string]any{}, true},
		} {
			read.args["site_id"] = site.ID.String()
			response, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: read.name, Arguments: read.args})
			if err != nil || response.IsError == read.allowed {
				t.Fatalf("%s: expected allowed=%t, err=%v", read.name, read.allowed, err)
			}
		}
		_ = session.Close()
	}
}

func TestMCPToolRequiresExplicitSiteGrantEvenForOwnerAPIClient(t *testing.T) {
	store, site, _ := setupMCPStore(t)
	ctx := context.Background()
	userID, err := store.CreateUser(ctx, "mcp-owner-token@example.test", "hash")
	if err != nil {
		t.Fatalf("CreateUser owner token: %v", err)
	}
	_, token, err := store.CreateAPIClient(ctx, userID, "mcp-owner-no-sites", "", authcore.InstanceOwner, map[uuid.UUID]authcore.SiteRole{}, nil)
	if err != nil {
		t.Fatalf("CreateAPIClient owner token: %v", err)
	}

	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "hitkeep_get_site_overview",
		Arguments: map[string]any{
			"site_id": site.ID.String(),
			"from":    "2026-01-01T00:00:00Z",
			"to":      "2026-01-02T00:00:00Z",
		},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if !res.IsError {
		t.Fatalf("expected owner api client without site grant to be denied")
	}
}

func TestMCPOpportunitiesReturnsSafeFinalData(t *testing.T) {
	store, site, token := setupMCPStore(t)
	ctx := context.Background()
	seedMCPOpportunity(t, ctx, store, site)

	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "hitkeep_get_opportunities",
		Arguments: map[string]any{
			"site_id": site.ID.String(),
			"status":  "new",
			"limit":   10,
		},
	})
	requireSuccessfulMCPTool(t, res, err)
	raw := marshalMCPStructuredContent(t, res)
	requireNoMCPOpportunitySecrets(t, raw)
	requireMCPOpportunityOutput(t, raw, site.ID)

	// The dashboard must receive the same retained evidence and both
	// windows. A newer workflow timestamp cannot stand in for a measurement.
	scope := analyticstools.Scope{SiteID: site.ID, Resolve: func(_ context.Context, id uuid.UUID) (analyticstools.Site, error) {
		return analyticstools.Site{ID: id, Control: store, Analytics: store}, nil
	}}
	result, err := analyticstools.GoAI(scope, opportunities.ReadTool)[0].Execute(ctx, json.RawMessage(`{"status":"new","limit":10}`))
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(result), &envelope); err != nil {
		t.Fatal(err)
	}
	requireNoMCPOpportunitySecrets(t, result)
	requireMCPOpportunityOutput(t, string(envelope.Data), site.ID)
}

func TestMCPOpportunitiesReturnsEmptyArrayWhenNoRowsExist(t *testing.T) {
	store, site, token := setupMCPStore(t)
	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "hitkeep_get_opportunities",
		Arguments: map[string]any{
			"site_id": site.ID.String(),
			"status":  "all",
			"limit":   10,
		},
	})
	requireSuccessfulMCPTool(t, res, err)
	raw := marshalMCPStructuredContent(t, res)
	var output map[string]any
	if err := json.Unmarshal([]byte(raw), &output); err != nil {
		t.Fatalf("unmarshal opportunities output: %v", err)
	}
	opportunities, ok := output["opportunities"].([]any)
	if !ok {
		t.Fatalf("expected opportunities to be an array, got %#v in %s", output["opportunities"], raw)
	}
	if len(opportunities) != 0 {
		t.Fatalf("expected no opportunities, got %#v", opportunities)
	}
}

func TestMCPOpportunitiesExposeOnlyCitedEvidence(t *testing.T) {
	store, site, token := setupMCPStore(t)
	ctx := context.Background()
	teamID, err := store.GetSiteTenantID(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSiteTenantID: %v", err)
	}
	input := mcpOpportunityInput(teamID, site.ID, uuid.New())
	input.Evidence = append(input.Evidence, api.OpportunityEvidence{
		ID:       "uncited_internal_signal",
		LabelKey: "opportunities.evidence.fixture",
		Value:    "do-not-show-in-mcp",
	})
	input.CitedEvidenceIDs = []string{"checkout_starts"}
	if _, err := store.UpsertOpportunities(ctx, []database.OpportunityInput{input}); err != nil {
		t.Fatalf("UpsertOpportunities: %v", err)
	}

	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "hitkeep_get_opportunities",
		Arguments: map[string]any{
			"site_id": site.ID.String(),
		},
	})
	requireSuccessfulMCPTool(t, res, err)
	raw := marshalMCPStructuredContent(t, res)
	if strings.Contains(raw, "uncited_internal_signal") || strings.Contains(raw, "do-not-show-in-mcp") {
		t.Fatalf("MCP Opportunities leaked uncited evidence: %s", raw)
	}

	var output opportunities.ReadOutput
	if err := json.Unmarshal([]byte(raw), &output); err != nil {
		t.Fatalf("unmarshal opportunities output: %v", err)
	}
	if len(output.Opportunities) != 1 {
		t.Fatalf("expected one opportunity, got %+v", output.Opportunities)
	}
	if len(output.Opportunities[0].Evidence) != 1 || output.Opportunities[0].Evidence[0].ID != "checkout_starts" {
		t.Fatalf("expected only cited evidence in MCP output, got %+v", output.Opportunities[0].Evidence)
	}
}

func TestMCPOpportunitiesReturnsRankedFinalData(t *testing.T) {
	store, site, token := setupMCPStore(t)
	ctx := context.Background()
	teamID, err := store.GetSiteTenantID(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSiteTenantID: %v", err)
	}
	runID := uuid.New()
	lowActive := mcpOpportunityInput(teamID, site.ID, runID)
	lowActive.ID = uuid.New()
	lowActive.Status = "new"
	lowActive.Score = 60
	lowActive.ScoreBreakdown = api.OpportunityScoreBreakdown{Impact: 55, Actionability: 70, EvidenceFit: 70, Total: 60}
	highActive := mcpOpportunityInput(teamID, site.ID, runID)
	highActive.ID = uuid.New()
	highActive.Status = "saved"
	highActive.Score = 88
	highActive.ScoreBreakdown = api.OpportunityScoreBreakdown{Impact: 85, Actionability: 90, EvidenceFit: 90, Total: 88}
	done := mcpOpportunityInput(teamID, site.ID, runID)
	done.ID = uuid.New()
	done.Status = "done"
	done.Score = 99
	done.ScoreBreakdown = api.OpportunityScoreBreakdown{Impact: 99, Actionability: 99, EvidenceFit: 99, Total: 99}
	if _, err := store.UpsertOpportunities(ctx, []database.OpportunityInput{lowActive, done, highActive}); err != nil {
		t.Fatalf("UpsertOpportunities: %v", err)
	}

	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "hitkeep_get_opportunities",
		Arguments: map[string]any{
			"site_id": site.ID.String(),
			"status":  "all",
			"limit":   10,
		},
	})
	requireSuccessfulMCPTool(t, res, err)
	raw := marshalMCPStructuredContent(t, res)
	var output opportunities.ReadOutput
	if err := json.Unmarshal([]byte(raw), &output); err != nil {
		t.Fatalf("unmarshal opportunities output: %v", err)
	}
	got := mcpOpportunityIDs(output.Opportunities)
	want := []string{highActive.ID.String(), lowActive.ID.String(), done.ID.String()}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("expected ranked opportunities %v, got %v", want, got)
	}
}

func seedMCPOpportunity(t *testing.T, ctx context.Context, store *database.Store, site *api.Site) {
	t.Helper()
	teamID, err := store.GetSiteTenantID(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSiteTenantID: %v", err)
	}
	requireMCPAIRunRejectsRawPayload(t, ctx, store, teamID, site.ID)

	runID, err := store.AppendAIRun(ctx, database.AIRunParams{
		TeamID:          teamID,
		SiteID:          site.ID,
		Feature:         "opportunities",
		Provider:        "openai",
		Model:           "gpt-test",
		TemplateVersion: "opportunities.v1",
		EvidenceIDs:     []string{"checkout_starts"},
		InputHash:       "input-hash",
		OutputHash:      "output-hash",
		OutputJSON:      `{"title_key":"opportunities.catalog.checkout_conversion.title"}`,
		Status:          "success",
		CreatedAt:       time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("AppendAIRun: %v", err)
	}
	seed := mcpOpportunityInput(teamID, site.ID, runID)
	seed.ID = uuid.New()
	_, err = store.UpsertOpportunities(ctx, []database.OpportunityInput{seed})
	if err != nil {
		t.Fatalf("UpsertOpportunities: %v", err)
	}
	end := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	seed.Observation = &api.OpportunityObservation{
		State: api.OpportunityIncomplete, From: end.AddDate(0, 0, -7), To: end,
		LastObserved: &api.OpportunityWindow{From: end.AddDate(0, 0, -14), To: end.AddDate(0, 0, -7)},
	}
	if _, err := store.UpsertOpportunities(ctx, []database.OpportunityInput{seed}); err != nil {
		t.Fatalf("record incomplete check: %v", err)
	}
}

func requireMCPAIRunRejectsRawPayload(t *testing.T, ctx context.Context, store *database.Store, teamID, siteID uuid.UUID) {
	t.Helper()
	_, err := store.AppendAIRun(ctx, database.AIRunParams{
		TeamID:          teamID,
		SiteID:          siteID,
		Feature:         "opportunities",
		Provider:        "openai",
		Model:           "gpt-test",
		TemplateVersion: "opportunities.v1",
		OutputJSON:      `{"raw_provider_response":"do not persist","raw_prompt":"do not persist"}`,
		Status:          "success",
		CreatedAt:       time.Now().UTC(),
	})
	if err == nil || !strings.Contains(err.Error(), "raw") {
		t.Fatalf("expected raw AI payload to be rejected before MCP exposure, got %v", err)
	}
}

func mcpOpportunityInput(teamID, siteID, runID uuid.UUID) database.OpportunityInput {
	return database.OpportunityInput{
		TeamID:          teamID,
		SiteID:          siteID,
		Kind:            "conversion",
		TypeKey:         "opportunities.catalog.checkout_conversion.type",
		TitleKey:        "opportunities.catalog.checkout_conversion.title",
		SummaryKey:      "opportunities.catalog.checkout_conversion.summary",
		ActionKey:       "opportunities.catalog.checkout_conversion.action",
		DigestKey:       "opportunities.catalog.checkout_conversion.digest",
		CopyParams:      map[string]any{"conversion_rate": 1.8, "checkout_starts": 80},
		ImpactValue:     "+12%",
		ImpactLabelKey:  "opportunities.impact.traffic",
		Confidence:      "high",
		Score:           92,
		ScoreBreakdown:  api.OpportunityScoreBreakdown{Sample: 90, Impact: 88, Urgency: 70, EvidenceFit: 99, Total: 92},
		Status:          "new",
		RouteLabelKey:   "opportunities.routes.ecommerce",
		RouteParams:     map[string]any{"tab": "checkout"},
		RouteIcon:       "pi pi-shopping-cart",
		DetectorVersion: "checkout-conversion@v1",
		Evidence: []api.OpportunityEvidence{{
			ID:           "checkout_starts",
			LabelKey:     "opportunities.evidence.checkout_starts",
			Value:        "80",
			DetailKey:    "opportunities.evidence.checkout_starts.detail",
			DetailParams: map[string]any{"completed": 20},
		}},
		CitedEvidenceIDs: []string{"checkout_starts"},
		AIRunID:          runID,
		GeneratedAt:      time.Now().UTC(),
	}
}

func requireNoMCPOpportunitySecrets(t *testing.T, raw string) {
	t.Helper()
	for _, forbidden := range []string{"do not expose", "raw_provider_response", "output_json", "raw_prompt", "provider_error_body", "team_id", "ai_run_id"} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("MCP Opportunities leaked forbidden field %q in %s", forbidden, raw)
		}
	}
}

func requireMCPOpportunityOutput(t *testing.T, raw string, siteID uuid.UUID) {
	t.Helper()
	var output opportunities.ReadOutput
	if err := json.Unmarshal([]byte(raw), &output); err != nil {
		t.Fatalf("unmarshal opportunities output: %v", err)
	}
	if output.SiteID != siteID.String() {
		t.Fatalf("unexpected site id: %+v", output)
	}
	if len(output.Opportunities) != 1 {
		t.Fatalf("expected one opportunity, got %+v", output.Opportunities)
	}
	opp := output.Opportunities[0]
	if o := opp.Observation; o == nil || o.State != api.OpportunityIncomplete || o.From.Format(time.DateOnly) != "2026-05-25" ||
		o.LastObserved == nil || o.LastObserved.From.Format(time.DateOnly) != "2026-05-18" || !o.LastObserved.To.Equal(o.From) {
		t.Fatal("missing dates for retained opportunity evidence")
	}
	if len(opp.Evidence) != 1 || opp.Evidence[0].ID != "checkout_starts" || opp.Evidence[0].Value != "80" {
		t.Fatalf("missing retained measurement: %+v", opp.Evidence)
	}
	if opp.TitleKey != "opportunities.catalog.checkout_conversion.title" {
		t.Fatalf("expected localized title key, got %+v", opp)
	}
	if len(opp.CitedEvidenceIDs) != 1 || opp.CitedEvidenceIDs[0] != "checkout_starts" {
		t.Fatalf("expected cited evidence ids, got %+v", opp.CitedEvidenceIDs)
	}
	if opp.CopyParams["conversion_rate"] == nil {
		t.Fatalf("expected copy params for translation interpolation, got %+v", opp.CopyParams)
	}
	if opp.ScoreBreakdown.Total != opp.Score || opp.ScoreBreakdown.EvidenceFit == 0 {
		t.Fatalf("expected safe score breakdown, got %+v", opp.ScoreBreakdown)
	}
}

func mcpOpportunityIDs(opportunities []opportunities.SavedOpportunity) []string {
	out := make([]string, 0, len(opportunities))
	for _, opportunity := range opportunities {
		out = append(out, opportunity.ID)
	}
	return out
}

func TestMCPToolRejectsRangeBeyondConfiguredLimit(t *testing.T) {
	store, site, token := setupMCPStore(t)
	conf := testMCPConfig(t, "")
	conf.MCPMaxRangeDays = 1
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "hitkeep_get_event_names",
		Arguments: map[string]any{
			"site_id": site.ID.String(),
			"from":    time.Now().UTC().Add(-48 * time.Hour).Format(time.RFC3339),
			"to":      time.Now().UTC().Format(time.RFC3339),
		},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if !res.IsError {
		t.Fatalf("expected range limit tool error")
	}
}

func TestMCPToolRejectsComparisonRangeBeyondConfiguredLimit(t *testing.T) {
	store, site, token := setupMCPStore(t)
	conf := testMCPConfig(t, "")
	conf.MCPMaxRangeDays = 1
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	now := time.Now().UTC()
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "hitkeep_get_site_overview",
		Arguments: map[string]any{
			"site_id":      site.ID.String(),
			"from":         now.Add(-time.Hour).Format(time.RFC3339),
			"to":           now.Format(time.RFC3339),
			"compare_from": now.Add(-48 * time.Hour).Format(time.RFC3339),
			"compare_to":   now.Format(time.RFC3339),
		},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if !res.IsError {
		t.Fatalf("expected comparison range limit tool error")
	}
}

func TestMCPSearchConsoleStatusReportsMappedSite(t *testing.T) {
	store, site, token := setupMCPStore(t)
	teamID := seedSearchConsoleMapping(t, store, site)
	seedSearchConsoleSyncState(t, store, site.ID, teamID, "succeeded")

	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	raw, output := callSearchConsoleStatus(t, session, site.ID)
	requireNoSearchConsoleSecrets(t, raw)
	requireMappedSearchConsoleStatus(t, output, site, teamID, "ready")
}

func TestMCPSearchConsoleReturnsOverviewAndSeriesFromImportedFacts(t *testing.T) {
	store, tenantStores, site, token := setupMCPTenantSearchConsoleStore(t)
	defer tenantStores.Close()
	seedSearchConsoleMapping(t, store, site)
	sharedFact := searchConsoleFact(site, 99, 990)
	seedSearchConsoleFact(t, store, sharedFact)
	tenantStore, _, err := tenantStores.ResolveSiteStore(context.Background(), site.ID)
	if err != nil {
		t.Fatalf("ResolveSiteStore: %v", err)
	}
	tenantFact := sharedFact
	tenantFact.Query = "tenant scoped"
	tenantFact.Clicks = 4
	tenantFact.Impressions = 40
	tenantFact.CTR = 0.1
	seedSearchConsoleFact(t, tenantStore, tenantFact)

	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, tenantStores, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	output := callSearchConsoleReport(t, session, map[string]any{
		"site_id": site.ID.String(),
		"from":    "2026-05-01T00:00:00Z",
		"to":      "2026-05-03T00:00:00Z",
	})
	requireTenantSearchConsoleDefaultReport(t, output)
}

func TestMCPSearchConsoleReturnsExplicitSectionsWithFiltersAndCappedLimit(t *testing.T) {
	store, tenantStores, site, token := setupMCPTenantSearchConsoleStore(t)
	defer tenantStores.Close()
	seedSearchConsoleMapping(t, store, site)
	tenantStore, _, err := tenantStores.ResolveSiteStore(context.Background(), site.ID)
	if err != nil {
		t.Fatalf("ResolveSiteStore: %v", err)
	}
	for i := range 60 {
		fact := searchConsoleFact(site, i+1, (i+1)*10)
		fact.Query = "filtered query " + strconv.Itoa(i)
		fact.Page = "https://" + site.Domain + "/landing?utm=test"
		fact.Country = "US"
		fact.Device = "desktop"
		seedSearchConsoleFact(t, tenantStore, fact)
	}

	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, tenantStores, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	output := callSearchConsoleReport(t, session, map[string]any{
		"site_id":  site.ID.String(),
		"from":     "2026-05-01T00:00:00Z",
		"to":       "2026-05-03T00:00:00Z",
		"sections": []string{"queries", "pages", "country", "device"},
		"path":     "/landing",
		"country":  "US",
		"device":   "desktop",
		"limit":    99,
	})
	requireExplicitSearchConsoleSections(t, output)
}

func TestMCPSearchConsoleDeniesUnscopedSite(t *testing.T) {
	store, _, token := setupMCPStore(t)
	ctx := context.Background()
	otherUserID, err := store.CreateUser(ctx, "other-gsc@mcp.test", "hash")
	if err != nil {
		t.Fatalf("CreateUser other: %v", err)
	}
	otherSite, err := store.CreateSite(ctx, otherUserID, "other-gsc-mcp.example.com")
	if err != nil {
		t.Fatalf("CreateSite other: %v", err)
	}
	seedSearchConsoleMapping(t, store, otherSite)

	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	for _, name := range []string{"hitkeep_get_search_console_status", "hitkeep_get_search_console"} {
		res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      name,
			Arguments: map[string]any{"site_id": otherSite.ID.String()},
		})
		if err != nil {
			t.Fatalf("CallTool %s: %v", name, err)
		}
		if !res.IsError {
			t.Fatalf("expected tool error for unscoped site with %s", name)
		}
	}
}

func TestMCPSearchConsoleReportRequiresMappedSite(t *testing.T) {
	store, site, token := setupMCPStore(t)
	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "hitkeep_get_search_console",
		Arguments: map[string]any{"site_id": site.ID.String()},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if !res.IsError {
		t.Fatalf("expected unmapped site tool error")
	}
	if !strings.Contains(mcpToolErrorText(res), "Search Console property is not mapped") {
		t.Fatalf("expected clear unmapped error, got %+v", res.Content)
	}
}

func TestMCPSearchConsoleRejectsRangeBeyondConfiguredLimit(t *testing.T) {
	store, site, token := setupMCPStore(t)
	seedSearchConsoleMapping(t, store, site)
	conf := testMCPConfig(t, "")
	conf.MCPMaxRangeDays = 1
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "hitkeep_get_search_console",
		Arguments: map[string]any{
			"site_id": site.ID.String(),
			"from":    time.Now().UTC().Add(-48 * time.Hour).Format(time.RFC3339),
			"to":      time.Now().UTC().Format(time.RFC3339),
		},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if !res.IsError {
		t.Fatalf("expected range limit tool error")
	}
}

func TestMCPSearchConsoleReturnsImportedDataWithSyncWarnings(t *testing.T) {
	store, tenantStores, site, token := setupMCPTenantSearchConsoleStore(t)
	defer tenantStores.Close()
	teamID := seedSearchConsoleMapping(t, store, site)
	importedStart := time.Date(2026, 5, 2, 0, 0, 0, 0, time.UTC)
	importedEnd := time.Date(2026, 5, 2, 0, 0, 0, 0, time.UTC)
	lastAttempt := time.Date(2026, 5, 4, 9, 0, 0, 0, time.UTC)
	if err := store.UpsertGoogleSearchConsoleSyncState(context.Background(), database.GoogleSearchConsoleSyncStateInput{
		SiteID:            site.ID,
		TeamID:            teamID,
		State:             "needs_attention",
		ImportedStartDate: &importedStart,
		ImportedEndDate:   &importedEnd,
		LastAttemptAt:     &lastAttempt,
		LastErrorCategory: "authorization_revoked",
	}); err != nil {
		t.Fatalf("UpsertGoogleSearchConsoleSyncState: %v", err)
	}
	tenantStore, _, err := tenantStores.ResolveSiteStore(context.Background(), site.ID)
	if err != nil {
		t.Fatalf("ResolveSiteStore: %v", err)
	}
	seedSearchConsoleFact(t, tenantStore, searchConsoleFact(site, 7, 70))

	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, tenantStores, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	output := callSearchConsoleReport(t, session, map[string]any{
		"site_id":  site.ID.String(),
		"from":     "2026-05-01T00:00:00Z",
		"to":       "2026-05-04T00:00:00Z",
		"sections": []string{"overview"},
	})
	requireSearchConsoleSyncWarnings(t, output)
}

func TestMCPSearchConsoleWarnsWhenSyncFailedButImportedDataExists(t *testing.T) {
	store, tenantStores, site, token := setupMCPTenantSearchConsoleStore(t)
	defer tenantStores.Close()
	teamID := seedSearchConsoleMapping(t, store, site)
	importedStart := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	importedEnd := time.Date(2026, 5, 4, 0, 0, 0, 0, time.UTC)
	lastAttempt := time.Date(2026, 5, 4, 9, 0, 0, 0, time.UTC)
	if err := store.UpsertGoogleSearchConsoleSyncState(context.Background(), database.GoogleSearchConsoleSyncStateInput{
		SiteID:            site.ID,
		TeamID:            teamID,
		State:             "failed",
		ImportedStartDate: &importedStart,
		ImportedEndDate:   &importedEnd,
		LastAttemptAt:     &lastAttempt,
		LastErrorCategory: "quota_exceeded",
	}); err != nil {
		t.Fatalf("UpsertGoogleSearchConsoleSyncState: %v", err)
	}
	tenantStore, _, err := tenantStores.ResolveSiteStore(context.Background(), site.ID)
	if err != nil {
		t.Fatalf("ResolveSiteStore: %v", err)
	}
	seedSearchConsoleFact(t, tenantStore, searchConsoleFact(site, 7, 70))

	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, tenantStores, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	_, status := callSearchConsoleStatus(t, session, site.ID)
	if status.Reason != "failed" || status.NeedsAttention {
		t.Fatalf("expected failed status without needs-attention flag, got %+v", status)
	}

	output := callSearchConsoleReport(t, session, map[string]any{
		"site_id":  site.ID.String(),
		"from":     "2026-05-01T00:00:00Z",
		"to":       "2026-05-04T00:00:00Z",
		"sections": []string{"overview"},
	})
	if output.Overview == nil || output.Overview.Clicks != 7 {
		t.Fatalf("expected imported data despite failed sync, got %+v", output.Overview)
	}
	if !hasWarning(output.Warnings, "search_console_sync_failed") {
		t.Fatalf("expected failed sync warning in %+v", output.Warnings)
	}
	if output.SyncStatus == nil || output.SyncStatus.State != "failed" || output.SyncStatus.LastErrorCategory != "quota_exceeded" {
		t.Fatalf("expected failed sync status, got %+v", output.SyncStatus)
	}
}

func TestMCPSearchConsoleReturnsEmptyWarningsArrayWhenHealthy(t *testing.T) {
	store, tenantStores, site, token := setupMCPTenantSearchConsoleStore(t)
	defer tenantStores.Close()
	teamID := seedSearchConsoleMapping(t, store, site)
	seedSearchConsoleSyncState(t, store, site.ID, teamID, "succeeded")
	tenantStore, _, err := tenantStores.ResolveSiteStore(context.Background(), site.ID)
	if err != nil {
		t.Fatalf("ResolveSiteStore: %v", err)
	}
	seedSearchConsoleFact(t, tenantStore, searchConsoleFact(site, 7, 70))

	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, tenantStores, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	raw, output := callSearchConsoleReportRaw(t, session, map[string]any{
		"site_id":  site.ID.String(),
		"from":     "2026-04-02T00:00:00Z",
		"to":       "2026-04-03T00:00:00Z",
		"sections": []string{"overview"},
	})
	if len(output.Warnings) != 0 {
		t.Fatalf("expected no warnings, got %+v", output.Warnings)
	}
	if !strings.Contains(raw, `"warnings":[]`) {
		t.Fatalf("expected empty warnings array in raw output, got %s", raw)
	}
}

func TestMCPResourcesListAndReadHelp(t *testing.T) {
	store, _, token := setupMCPStore(t)
	conf := testMCPConfig(t, "")
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	resources, err := session.ListResources(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListResources: %v", err)
	}
	if !hasResource(resources.Resources, helpMCPURI) {
		t.Fatalf("expected %s in resource list", helpMCPURI)
	}

	templates, err := session.ListResourceTemplates(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListResourceTemplates: %v", err)
	}
	if len(templates.ResourceTemplates) == 0 {
		t.Fatalf("expected docs resource template")
	}

	help, err := session.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: helpMCPURI})
	if err != nil {
		t.Fatalf("ReadResource: %v", err)
	}
	if len(help.Contents) != 1 || !strings.Contains(help.Contents[0].Text, "HitKeep MCP") {
		t.Fatalf("expected MCP help markdown, got %+v", help.Contents)
	}
	if !strings.Contains(help.Contents[0].Text, "Search Console") || !strings.Contains(help.Contents[0].Text, "imported") {
		t.Fatalf("expected Search Console imported-data guidance, got %q", help.Contents[0].Text)
	}
	if !strings.Contains(help.Contents[0].Text, "Opportunities") || !strings.Contains(help.Contents[0].Text, "localization keys") {
		t.Fatalf("expected Opportunities safe-data guidance, got %q", help.Contents[0].Text)
	}
	if !strings.Contains(help.Contents[0].Text, "city, provider, and ASN") {
		t.Fatalf("expected geo/network aggregate guidance, got %q", help.Contents[0].Text)
	}
}

func TestMCPDocsToolsFetchMarkdown(t *testing.T) {
	var sawMarkdownAccept bool
	docsTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Accept"), "text/markdown") {
			sawMarkdownAccept = true
		}
		switch r.URL.Path {
		case "/llms.txt":
			w.Header().Set("Content-Type", "text/markdown")
			_, _ = w.Write([]byte("- [API Clients](/guides/security/api-clients/): Create scoped tokens\n"))
		case "/api/index.md":
			_, _ = w.Write([]byte("- [GET /api/sites/{id}/takeout](/api/operations/apisitesidtakeout/): Site data\n"))
		case "/api/operations/apisitesidtakeout/":
			_, _ = w.Write([]byte("# Site takeout\nGET /api/sites/{id}/takeout\nparquet-zstd"))
		case "/guides/security/api-clients/":
			w.Header().Set("Content-Type", "text/markdown")
			_, _ = w.Write([]byte("# API Clients\n\nUse bearer tokens for integrations.\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer docsTS.Close()

	store, _, token := setupMCPStore(t)
	conf := testMCPConfig(t, docsTS.URL)
	conf.MCPDocsCacheMinutes = 7
	handler := NewHandler(conf, store, nil, nil, testMCPLogger())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	session := connectMCPClient(t, ts.URL+conf.MCPPath, token)
	defer session.Close()

	search, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "hitkeep_search_docs",
		Arguments: map[string]any{"query": "api tokens"},
	})
	if err != nil {
		t.Fatalf("search docs: %v", err)
	}
	if search.IsError {
		t.Fatalf("expected docs search success")
	}

	doc, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "hitkeep_get_doc",
		Arguments: map[string]any{"path": "/guides/security/api-clients/"},
	})
	if err != nil {
		t.Fatalf("get doc: %v", err)
	}
	var raw []byte
	raw, err = json.Marshal(doc.StructuredContent)
	if err != nil {
		t.Fatalf("marshal doc output: %v", err)
	}
	var output analyticstools.DocOutput
	if err := json.Unmarshal(raw, &output); err != nil {
		t.Fatalf("unmarshal doc output: %v", err)
	}
	if !strings.Contains(output.Markdown, "# API Clients") {
		t.Fatalf("expected markdown doc, got %q", output.Markdown)
	}
	for _, query := range []string{"apisitesidtakeout", "GET /api/sites/{id}/takeout", docsTS.URL + "/api/#tag/takeout/GET/api/sites/%7Bid%7D/takeout"} {
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "hitkeep_get_api_reference", Arguments: map[string]any{"path_or_operation": query}})
		if err != nil || result.IsError {
			t.Fatalf("lookup %q failed: %v", query, err)
		}
		data, err := json.Marshal(result.StructuredContent)
		if err != nil || !strings.Contains(string(data), "parquet-zstd") {
			t.Fatalf("missing contract for %q", query)
		}
	}
	if !sawMarkdownAccept {
		t.Fatalf("expected docs client to request text/markdown")
	}
	catalog, err := session.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: docsLLMSURI})
	if err != nil {
		t.Fatalf("read docs catalog: %v", err)
	}
	if catalog.TTLMs != int((7*time.Minute)/time.Millisecond) || catalog.CacheScope != "private" {
		t.Fatalf("docs resource cache = ttl %d scope %q, want 420000/private", catalog.TTLMs, catalog.CacheScope)
	}
}

func setupMCPStore(t *testing.T) (*database.Store, *api.Site, string) {
	t.Helper()
	ctx := context.Background()
	store := testdb.Shared(t)
	userID, err := store.CreateUser(ctx, "mcp@example.com", "hash")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	site, err := store.CreateSite(ctx, userID, "mcp.example.com")
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	sessionID := uuid.New()
	pageID := uuid.New()
	city := "Mountain View"
	provider := "Google LLC"
	asn := 15169
	asnOrg := "Google LLC"
	if err := store.CreateHit(ctx, &api.Hit{
		SiteID:    site.ID,
		SessionID: sessionID,
		PageID:    pageID,
		Timestamp: time.Now().UTC(),
		Path:      "/",
		City:      &city,
		Provider:  &provider,
		ASN:       &asn,
		ASNOrg:    &asnOrg,
	}); err != nil {
		t.Fatalf("CreateHit: %v", err)
	}
	if err := store.CreateWebVitalsBulk(ctx, []*api.WebVital{
		{
			SiteID:    site.ID,
			SessionID: uuid.New(),
			PageID:    pageID,
			Metric:    api.WebVitalLCP,
			Value:     1800,
			Path:      "/pricing",
			Timestamp: time.Now().UTC(),
		},
		{
			SiteID:    site.ID,
			SessionID: uuid.New(),
			PageID:    pageID,
			Metric:    api.WebVitalLCP,
			Value:     3200,
			Path:      "/pricing",
			Timestamp: time.Now().UTC(),
		},
	}); err != nil {
		t.Fatalf("CreateWebVitalsBulk: %v", err)
	}
	if err := store.CreateGoal(ctx, &api.Goal{
		SiteID: site.ID,
		Name:   "Homepage Visit",
		Type:   "path",
		Value:  "/",
	}); err != nil {
		t.Fatalf("CreateGoal: %v", err)
	}
	_, token, err := store.CreateAPIClient(ctx, userID, "mcp-reader", "", authcore.InstanceUser, map[uuid.UUID]authcore.SiteRole{
		site.ID: authcore.SiteViewer,
	}, nil)
	if err != nil {
		t.Fatalf("CreateAPIClient: %v", err)
	}
	return store, site, token
}

func setupMCPTenantSearchConsoleStore(t *testing.T) (*database.Store, *database.TenantStoreManager, *api.Site, string) {
	t.Helper()
	ctx := context.Background()
	store := testdb.Shared(t)
	userID, err := store.CreateUser(ctx, "tenant-mcp@example.com", "hash")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	team, err := store.CreateTenant(ctx, userID, "MCP Tenant", "")
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	if err := store.SetActiveTenantID(ctx, userID, team.ID); err != nil {
		t.Fatalf("SetActiveTenantID: %v", err)
	}
	site, err := store.CreateSite(ctx, userID, "tenant-mcp.example.com")
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	_, token, err := store.CreateAPIClient(ctx, userID, "mcp-tenant-reader", "", authcore.InstanceUser, map[uuid.UUID]authcore.SiteRole{
		site.ID: authcore.SiteViewer,
	}, nil)
	if err != nil {
		t.Fatalf("CreateAPIClient: %v", err)
	}
	return store, database.NewTenantStoreManager(store, t.TempDir()), site, token
}

func callSearchConsoleStatus(t *testing.T, session *mcp.ClientSession, siteID uuid.UUID) (string, analyticstools.SearchConsoleStatusOutput) {
	t.Helper()
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "hitkeep_get_search_console_status",
		Arguments: map[string]any{"site_id": siteID.String()},
	})
	requireSuccessfulMCPTool(t, res, err)
	raw := marshalMCPStructuredContent(t, res)
	var output analyticstools.SearchConsoleStatusOutput
	if err := json.Unmarshal([]byte(raw), &output); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	return raw, output
}

func callSearchConsoleReport(t *testing.T, session *mcp.ClientSession, args map[string]any) analyticstools.SearchConsoleOutput {
	t.Helper()
	_, output := callSearchConsoleReportRaw(t, session, args)
	return output
}

func callSearchConsoleReportRaw(t *testing.T, session *mcp.ClientSession, args map[string]any) (string, analyticstools.SearchConsoleOutput) {
	t.Helper()
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "hitkeep_get_search_console", Arguments: args})
	requireSuccessfulMCPTool(t, res, err)
	raw := marshalMCPStructuredContent(t, res)
	var output analyticstools.SearchConsoleOutput
	if err := json.Unmarshal([]byte(raw), &output); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	return raw, output
}

func requireSuccessfulMCPTool(t *testing.T, res *mcp.CallToolResult, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res.IsError {
		t.Fatalf("expected Search Console tool success, got %+v", res.Content)
	}
}

func requireMCPEcommerceToolDescribesGeoNetworkAggregates(t *testing.T, tool *mcp.Tool) {
	t.Helper()
	description := tool.Description
	for _, want := range []string{"city", "provider", "ASN", "checkout_conversion_rate", "checkout_completion_rate", "order_linkage_rate", "abandonment"} {
		if !strings.Contains(description, want) {
			t.Fatalf("expected ecommerce tool description to mention %q, got %q", want, description)
		}
	}
}

func requireMCPEcommerceGeoNetworkSummary(t *testing.T, summary *api.EcommerceSummary) {
	t.Helper()
	requireMetricStat(t, summary.TopCities, "Berlin", "ecommerce city aggregate")
	requireMetricStat(t, summary.TopProviders, "Hetzner Online GmbH", "ecommerce provider aggregate")
	requireMetricStat(t, summary.TopASNs, "AS24940 Hetzner Online GmbH", "ecommerce ASN aggregate")
}

func requireMetricStat(t *testing.T, stats []api.MetricStat, name, label string) {
	t.Helper()
	if len(stats) != 1 || stats[0].Name != name {
		t.Fatalf("expected %s %q, got %+v", label, name, stats)
	}
}

func marshalMCPStructuredContent(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	return string(raw)
}

func requireNoSearchConsoleSecrets(t *testing.T, rawJSON string) {
	t.Helper()
	for _, forbidden := range []string{"access_token", "refresh_token", "client_secret", "google_account"} {
		if strings.Contains(rawJSON, forbidden) {
			t.Fatalf("Search Console status leaked forbidden field %q in %s", forbidden, rawJSON)
		}
	}
}

func requireMappedSearchConsoleStatus(t *testing.T, output analyticstools.SearchConsoleStatusOutput, site *api.Site, teamID uuid.UUID, reason string) {
	t.Helper()
	if output.SiteID != site.ID.String() || output.TeamID != teamID.String() {
		t.Fatalf("unexpected site/team in status: %+v", output)
	}
	requireMappedSearchConsoleProperty(t, output, site)
	requireSearchConsoleAvailability(t, output, reason)
}

func requireMappedSearchConsoleProperty(t *testing.T, output analyticstools.SearchConsoleStatusOutput, site *api.Site) {
	t.Helper()
	if !output.Mapped || output.PropertyURI != "sc-domain:"+site.Domain || output.PropertyPermissionLevel != "siteOwner" {
		t.Fatalf("expected mapped property details, got %+v", output)
	}
}

func requireSearchConsoleAvailability(t *testing.T, output analyticstools.SearchConsoleStatusOutput, reason string) {
	t.Helper()
	if output.SyncStatus == nil || output.SyncStatus.State != "succeeded" {
		t.Fatalf("expected succeeded sync status, got %+v", output.SyncStatus)
	}
	if !output.DataAvailable || output.AvailableFrom != "2026-04-01" || output.AvailableTo != "2026-05-01" {
		t.Fatalf("expected available imported date range, got %+v", output)
	}
	if output.NeedsAttention || output.Reason != reason {
		t.Fatalf("expected ready status, got %+v", output)
	}
}

func requireTenantSearchConsoleDefaultReport(t *testing.T, output analyticstools.SearchConsoleOutput) {
	t.Helper()
	if output.PropertyURI != "sc-domain:tenant-mcp.example.com" {
		t.Fatalf("expected property uri, got %+v", output)
	}
	if output.Overview == nil || output.Overview.Clicks != 4 || output.Overview.Impressions != 40 {
		t.Fatalf("expected tenant-scoped overview, got %+v", output.Overview)
	}
	requireTenantSearchConsoleSeries(t, output)
}

func requireTenantSearchConsoleSeries(t *testing.T, output analyticstools.SearchConsoleOutput) {
	t.Helper()
	if output.Series == nil || len(output.Series.Series) != 1 || output.Series.Series[0].Clicks != 4 || output.Series.Series[0].Date != "2026-05-02" {
		t.Fatalf("expected tenant-scoped series, got %+v", output.Series)
	}
	if output.Queries != nil || output.Pages != nil || output.Country != nil || output.Device != nil {
		t.Fatalf("default Search Console report should omit dimensions, got %+v", output)
	}
}

func requireExplicitSearchConsoleSections(t *testing.T, output analyticstools.SearchConsoleOutput) {
	t.Helper()
	if output.Overview != nil || output.Series != nil {
		t.Fatalf("explicit dimensions should omit unrequested overview/series, got %+v", output)
	}
	requireDimensionRows(t, output.Queries, 50, "")
	requireDimensionRows(t, output.Pages, 1, "https://tenant-mcp.example.com/landing?utm=test")
	requireDimensionRows(t, output.Country, 1, "USA")
	requireDimensionRows(t, output.Device, 1, "DESKTOP")
}

func requireDimensionRows(t *testing.T, rows *api.SearchConsoleDimensionResponse, count int, value string) {
	t.Helper()
	if rows == nil || len(rows.Rows) != count {
		t.Fatalf("expected %d dimension rows, got %+v", count, rows)
	}
	if value != "" && rows.Rows[0].Value != value {
		t.Fatalf("expected dimension value %q, got %+v", value, rows.Rows[0])
	}
}

func requireSearchConsoleSyncWarnings(t *testing.T, output analyticstools.SearchConsoleOutput) {
	t.Helper()
	if output.Overview == nil || output.Overview.Clicks != 7 {
		t.Fatalf("expected imported data despite sync warning, got %+v", output.Overview)
	}
	for _, warning := range []string{"search_console_sync_needs_attention", "requested_range_starts_before_imported_data", "requested_range_ends_after_imported_data"} {
		if !hasWarning(output.Warnings, warning) {
			t.Fatalf("expected warning %q in %+v", warning, output.Warnings)
		}
	}
	if output.SyncStatus == nil || output.SyncStatus.State != "needs_attention" || output.SyncStatus.LastErrorCategory != "authorization_revoked" {
		t.Fatalf("expected needs-attention sync status, got %+v", output.SyncStatus)
	}
}

func seedSearchConsoleMapping(t *testing.T, store *database.Store, site *api.Site) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	teamID, err := store.GetSiteTenantID(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSiteTenantID: %v", err)
	}
	propertyURI := "sc-domain:" + site.Domain
	if err := store.UpsertGoogleSearchConsoleProperty(ctx, database.GoogleSearchConsolePropertyInput{
		TeamID:          teamID,
		URI:             propertyURI,
		PermissionLevel: "siteOwner",
		SeenAt:          time.Now().UTC(),
	}); err != nil {
		t.Fatalf("UpsertGoogleSearchConsoleProperty: %v", err)
	}
	if err := store.UpsertGoogleSearchConsoleSiteMapping(ctx, database.GoogleSearchConsoleSiteMappingInput{
		SiteID:      site.ID,
		TeamID:      teamID,
		PropertyURI: propertyURI,
		MappedBy:    site.UserID,
		MappedAt:    time.Now().UTC(),
	}); err != nil {
		t.Fatalf("UpsertGoogleSearchConsoleSiteMapping: %v", err)
	}
	return teamID
}

func seedSearchConsoleSyncState(t *testing.T, store *database.Store, siteID, teamID uuid.UUID, state string) {
	t.Helper()
	importedStart := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	importedEnd := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	lastSuccess := time.Date(2026, 5, 3, 9, 30, 0, 0, time.UTC)
	if err := store.UpsertGoogleSearchConsoleSyncState(context.Background(), database.GoogleSearchConsoleSyncStateInput{
		SiteID:            siteID,
		TeamID:            teamID,
		State:             state,
		ImportedStartDate: &importedStart,
		ImportedEndDate:   &importedEnd,
		LastSuccessAt:     &lastSuccess,
		LastAttemptAt:     &lastSuccess,
	}); err != nil {
		t.Fatalf("UpsertGoogleSearchConsoleSyncState: %v", err)
	}
}

func searchConsoleFact(site *api.Site, clicks, impressions int) database.SearchConsoleFactInput {
	return database.SearchConsoleFactInput{
		SiteID:          site.ID,
		PropertyURI:     "sc-domain:" + site.Domain,
		Date:            time.Date(2026, 5, 2, 0, 0, 0, 0, time.UTC),
		Query:           "hitkeep analytics",
		Page:            "https://" + site.Domain + "/",
		Country:         "US",
		Device:          "DESKTOP",
		Clicks:          clicks,
		Impressions:     impressions,
		CTR:             float64(clicks) / float64(impressions),
		Position:        3.5,
		AggregationType: "auto",
		DataState:       "final",
		ImportedAt:      time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC),
	}
}

func seedSearchConsoleFact(t *testing.T, store *database.Store, fact database.SearchConsoleFactInput) {
	t.Helper()
	fact.Country = normalizeSearchConsoleTestCountry(fact.Country)
	fact.Device = strings.ToUpper(strings.TrimSpace(fact.Device))
	if _, err := store.DB().ExecContext(context.Background(), `
		INSERT INTO search_console_facts (
			site_id, property_uri, date, query, page, country, device,
			clicks, impressions, ctr, position, aggregation_type, data_state, imported_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, fact.SiteID, fact.PropertyURI, fact.Date, fact.Query, fact.Page, fact.Country, fact.Device,
		fact.Clicks, fact.Impressions, fact.CTR, fact.Position, fact.AggregationType, fact.DataState, fact.ImportedAt); err != nil {
		t.Fatalf("seed Search Console fact: %v", err)
	}
}

func normalizeSearchConsoleTestCountry(country string) string {
	country = strings.ToUpper(strings.TrimSpace(country))
	if country == "US" {
		return "USA"
	}
	return country
}

func testMCPConfig(t *testing.T, docsURL string) *config.Config {
	t.Helper()
	conf := &config.Config{
		ApiRateLimit:        1000,
		ApiBurst:            1000,
		DataPath:            t.TempDir(),
		MCPDocsCacheMinutes: 60,
		MCPDocsEnabled:      true,
		MCPDocsURL:          "https://hitkeep.com",
		MCPEnabled:          true,
		MCPMaxRangeDays:     366,
		MCPPath:             "/mcp",
		TrustedProxies:      "*",
		Version:             "test",
	}
	if docsURL != "" {
		conf.MCPDocsURL = docsURL
	}
	return conf
}

func connectMCPClient(t *testing.T, endpoint, token string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:             endpoint,
		DisableStandaloneSSE: true,
		HTTPClient: &http.Client{Transport: authRoundTripper{
			token: token,
			base:  http.DefaultTransport,
		}},
	}, nil)
	if err != nil {
		t.Fatalf("connect MCP client: %v", err)
	}
	return session
}

func newMCPInitializeHTTPRequest(t *testing.T, endpoint, token string) *http.Request {
	t.Helper()
	body := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test-client","version":"test"}}}`)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, endpoint, body)
	if err != nil {
		t.Fatalf("new initialize request: %v", err)
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}

type authRoundTripper struct {
	token string
	base  http.RoundTripper
}

func (t authRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+t.token)
	return t.base.RoundTrip(req)
}

func hasTool(tools []*mcp.Tool, name string) bool {
	return findTool(tools, name) != nil
}

func findTool(tools []*mcp.Tool, name string) *mcp.Tool {
	for _, tool := range tools {
		if tool.Name == name {
			return tool
		}
	}
	return nil
}

func hasResource(resources []*mcp.Resource, uri string) bool {
	for _, resource := range resources {
		if resource.URI == uri {
			return true
		}
	}
	return false
}

func hasWarning(warnings []string, want string) bool {
	return slices.Contains(warnings, want)
}

func mcpToolErrorText(res *mcp.CallToolResult) string {
	if res == nil {
		return ""
	}
	raw, err := json.Marshal(res.Content)
	if err != nil {
		return ""
	}
	return string(raw)
}

func testMCPLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestMCPEventInspectionSiteJourney(t *testing.T) {
	store, first, _ := setupMCPStore(t)
	second, err := store.CreateSite(t.Context(), first.UserID, "second-mcp.example")
	if err != nil {
		t.Fatal(err)
	}
	hidden, err := store.CreateSite(t.Context(), first.UserID, "hidden-mcp.example")
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := store.CreateAPIClient(t.Context(), first.UserID, "journey", "", authcore.InstanceUser, map[uuid.UUID]authcore.SiteRole{first.ID: authcore.SiteViewer, second.ID: authcore.SiteViewer}, nil)
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 9, 30, 23, 59, 59, 0, time.UTC)
	for _, site := range []*api.Site{first, second, hidden} {
		if err := store.CreateEvent(t.Context(), &api.Event{SiteID: site.ID, SessionID: uuid.New(), Timestamp: to, Name: "signup", Properties: map[string]any{"plan": site.Domain, "variant": "fixture"}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Exec(t.Context(), `
		INSERT INTO imported_event_properties_daily (site_id, import_id, date, event_name, property_key, property_value, visitors, events, source_file)
		VALUES (?, ?, ?, 'signup', 'plan', ?, 2, 10, 'fixture.csv')
	`, second.ID, uuid.New(), from, second.Domain); err != nil {
		t.Fatal(err)
	}
	conf := testMCPConfig(t, "")
	server := httptest.NewServer(NewHandler(conf, store, nil, nil, testMCPLogger()))
	defer server.Close()
	session := connectMCPClient(t, server.URL+conf.MCPPath, token)
	defer session.Close()
	catalog, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	published := findTool(catalog.Tools, analyticstools.ToolEventBreakdown)
	encodedSchema, err := json.Marshal(published.OutputSchema)
	if err != nil {
		t.Fatal(err)
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(encodedSchema, &schema); err != nil {
		t.Fatal(err)
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	validate := func(raw string) {
		t.Helper()
		var data any
		if err := json.Unmarshal([]byte(raw), &data); err != nil {
			t.Fatal(err)
		}
		if err := resolved.Validate(data); err != nil {
			t.Fatalf("event output violates published schema: %v", err)
		}
	}
	calls, structuredBytes, textBytes := 0, 0, 0
	call := func(name string, args map[string]any) (*mcp.CallToolResult, string) {
		t.Helper()
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		requireSuccessfulMCPTool(t, result, err)
		calls++
		raw := marshalMCPStructuredContent(t, result)
		if name == analyticstools.ToolEventBreakdown {
			validate(raw)
		}
		structuredBytes += len(raw)
		matchedText := false
		for _, content := range result.Content {
			if text, ok := content.(*mcp.TextContent); ok {
				textBytes += len(text.Text)
				var value any
				if err := json.Unmarshal([]byte(text.Text), &value); err == nil {
					encoded, _ := json.Marshal(value)
					matchedText = string(encoded) == raw
				}
			}
		}
		if !matchedText {
			t.Fatalf("MCP compatibility text differs from structured result for %s", name)
		}
		return result, raw
	}
	_, sites := call("hitkeep_list_sites", nil)
	if !strings.Contains(sites, first.ID.String()) || !strings.Contains(sites, second.ID.String()) || strings.Contains(sites, hidden.ID.String()) {
		t.Fatal("site discovery ignored explicit grants")
	}
	for _, args := range []map[string]any{
		{"event_name": "signup"},
		{"site_id": hidden.ID.String(), "event_name": "signup"},
		{"site_id": second.ID.String(), "event_name": "signup", "property_key": " "},
	} {
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: analyticstools.ToolEventBreakdown, Arguments: args})
		if err != nil || !result.IsError {
			t.Fatalf("invalid/ambiguous/denied call = %+v, %v", result, err)
		}
	}
	args := map[string]any{"site_id": second.ID.String(), "from": from.Format(time.RFC3339), "to": to.Format(time.RFC3339)}
	_, names := call(analyticstools.ToolEventNames, args)
	if !strings.Contains(names, `"names":["signup"]`) {
		t.Fatalf("names = %s", names)
	}
	args["event_name"] = "signup"
	args["limit"] = 1
	_, keys := call(analyticstools.ToolEventBreakdown, args)
	if !strings.Contains(keys, `"property_keys":["plan"]`) || !strings.Contains(keys, `"property_keys_truncated":true`) || strings.Contains(keys, second.Domain) {
		t.Fatalf("keys = %s", keys)
	}
	args["property_key"] = "plan"
	_, values := call(analyticstools.ToolEventBreakdown, args)
	if !strings.Contains(values, second.Domain) || strings.Contains(values, first.Domain) || strings.Contains(values, hidden.Domain) || !strings.Contains(values, `"value":1`) || strings.Contains(values, `"property_keys"`) {
		t.Fatalf("scoped values = %s", values)
	}
	if calls != 4 {
		t.Fatalf("completed discovery journey used %d calls", calls)
	}
	t.Logf("MCP completed site/names/keys/values calls=%d structured_bytes=%d compatibility_text_bytes=%d; invalid calls=3 measured separately", calls, structuredBytes, textBytes)
	delete(args, "property_key")
	args["event_name"] = "unknown"
	_, empty := call(analyticstools.ToolEventBreakdown, args)
	if !strings.Contains(empty, `"property_keys":[]`) || !strings.Contains(empty, `"breakdown":[]`) {
		t.Fatalf("empty MCP discovery = %s", empty)
	}
	goaiTools := analyticstools.GoAI(analyticstools.Scope{
		SiteID: second.ID, From: from, To: to,
		Resolve: func(_ context.Context, id uuid.UUID) (analyticstools.Site, error) {
			return analyticstools.Site{ID: id, Control: store, Analytics: store}, nil
		},
	}, analyticstools.EventBreakdown)
	for _, input := range []string{`{"event_name":"unknown"}`, `{"event_name":"signup","limit":1}`, `{"event_name":"signup","property_key":"plan"}`} {
		raw, err := goaiTools[0].Execute(t.Context(), []byte(input))
		if err != nil {
			t.Fatal(err)
		}
		var envelope struct {
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
			t.Fatal(err)
		}
		validate(string(envelope.Data))
	}
}

func TestBreakdownMoverCoverageAcrossMCPAndGoAI(t *testing.T) {
	store, site, token := setupMCPStore(t)
	// 497 common values, two tied movers, and two values trading places
	// across the scan boundary. The last two days have exactly 500 values.
	if err := store.Exec(t.Context(), `
		INSERT INTO hits (site_id, session_id, page_id, timestamp, path)
		SELECT ?, uuid(), uuid(), DATE '2025-03-01' + day_offset::INT, path
		FROM (
			SELECT day_offset, '/common-' || i AS path, 4 AS views
			FROM range(497) r(i), range(4) d(day_offset)
			UNION ALL
			SELECT * FROM (VALUES
				(0, '/a', 4), (0, '/b', 5), (0, '/stable', 2), (0, '/rising', 1),
				(1, '/a', 5), (1, '/b', 4), (1, '/stable', 2), (1, '/rising', 3),
				(2, '/a', 4), (2, '/b', 5), (2, '/other', 1),
				(3, '/a', 4), (3, '/b', 6), (3, '/other', 1)
			)
		) pages, range(views)
	`, site.ID); err != nil {
		t.Fatal(err)
	}
	conf := testMCPConfig(t, "")
	server := httptest.NewServer(NewHandler(conf, store, nil, nil, testMCPLogger()))
	defer server.Close()
	session := connectMCPClient(t, server.URL+conf.MCPPath, token)
	defer session.Close()
	tool := analyticstools.GoAI(analyticstools.Scope{SiteID: site.ID, Resolve: func(_ context.Context, id uuid.UUID) (analyticstools.Site, error) {
		return analyticstools.Site{ID: id, Control: store, Analytics: store}, nil
	}}, analyticstools.Breakdown)[0]
	for _, tc := range []struct {
		current, previous, first string
		unknown, net             int
		share                    float64
	}{
		{"02", "01", "/a", 2, 0, 0},
		{"03", "01", "/stable", 1, -2, 1},
		{"01", "03", "/stable", 1, 2, 1},
		{"01", "04", "/stable", 1, 1, 2}, // +2 over +1 before the display limit.
	} {
		args := map[string]any{
			"dimension": "page", "limit": 1,
			"from": "2025-03-" + tc.current + "T00:00:00Z", "to": "2025-03-" + tc.current + "T23:59:59Z",
			"compare_from": "2025-03-" + tc.previous + "T00:00:00Z", "compare_to": "2025-03-" + tc.previous + "T23:59:59Z",
		}
		input, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := tool.Execute(t.Context(), input)
		if err != nil {
			t.Fatal(err)
		}
		var envelope struct {
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
			t.Fatal(err)
		}
		args["site_id"] = site.ID.String()
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: analyticstools.ToolBreakdown, Arguments: args})
		requireSuccessfulMCPTool(t, result, err)
		for _, body := range []string{string(envelope.Data), marshalMCPStructuredContent(t, result)} {
			var out analyticstools.BreakdownOutput
			if err := json.Unmarshal([]byte(body), &out); err != nil {
				t.Fatal(err)
			}
			if out.ComparisonBasis == nil || out.ComparisonBasis.UnknownCounterparts != tc.unknown || out.ComparisonBasis.ShareDenominator != "comparable_pageview_change" ||
				out.PageviewChange == nil || *out.PageviewChange != tc.net || len(out.Rows) != 1 || out.Rows[0].Name != tc.first {
				t.Fatalf("expected %+v, got %s", tc, body)
			}
			share := out.Rows[0].ShareOfChange
			if (tc.net == 0 && share != nil) || (tc.net != 0 && (share == nil || *share != tc.share)) {
				t.Fatalf("unexpected share for %+v: %s", tc, body)
			}
		}
	}
}

func TestMCPOverviewKPISelectionPreservesStructuredAndTextValues(t *testing.T) {
	store, site, token := setupMCPStore(t)
	conf := testMCPConfig(t, "")
	server := httptest.NewServer(NewHandler(conf, store, nil, nil, testMCPLogger()))
	defer server.Close()
	session := connectMCPClient(t, server.URL+conf.MCPPath, token)
	defer session.Close()
	args := map[string]any{"site_id": site.ID.String(), "from": time.Now().UTC().Add(-time.Hour).Format(time.RFC3339), "to": time.Now().UTC().Add(time.Hour).Format(time.RFC3339)}
	all, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: analyticstools.ToolSiteOverview, Arguments: args})
	requireSuccessfulMCPTool(t, all, err)
	args["sections"] = []string{"kpis"}
	kpis, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: analyticstools.ToolSiteOverview, Arguments: args})
	requireSuccessfulMCPTool(t, kpis, err)
	allRaw, kpiRaw := marshalMCPStructuredContent(t, all), marshalMCPStructuredContent(t, kpis)
	var baseline, selected analyticstools.SiteOverviewOutput
	if err := json.Unmarshal([]byte(allRaw), &baseline); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(kpiRaw), &selected); err != nil {
		t.Fatal(err)
	}
	if baseline.Stats.TotalPageviews != selected.Stats.TotalPageviews || baseline.Stats.UniqueSessions != selected.Stats.UniqueSessions || baseline.Stats.BounceRate != selected.Stats.BounceRate || baseline.Stats.AvgSessionDuration != selected.Stats.AvgSessionDuration || baseline.Stats.PagesPerSession != selected.Stats.PagesPerSession || selected.Stats.ChartData != nil || selected.Stats.TopPages != nil || selected.Stats.Goals != nil {
		t.Fatal("KPI selection changed totals or kept optional sections")
	}
	textSize := func(result *mcp.CallToolResult) int {
		size := 0
		for _, content := range result.Content {
			if text, ok := content.(*mcp.TextContent); ok {
				size += len(text.Text)
			}
		}
		return size
	}
	if len(kpiRaw) >= len(allRaw) || textSize(kpis) >= textSize(all) {
		t.Fatal("KPI selection did not reduce both structured and compatibility text bytes")
	}
	t.Logf("MCP overview calls=1 baseline_structured_bytes=%d kpi_structured_bytes=%d baseline_text_bytes=%d kpi_text_bytes=%d", len(allRaw), len(kpiRaw), textSize(all), textSize(kpis))
}

func TestMCPRejectsAmbiguousForwardedHost(t *testing.T) {
	r := httptest.NewRequest("POST", "http://localhost/mcp", nil)
	r.RemoteAddr = "127.0.0.1:80"
	r.Header.Add("X-Forwarded-Host", "allowed.example")
	r.Header.Add("X-Forwarded-Host", "other.example")
	if host, loopback := mcpRequestHost(r, []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}); host != "" || loopback {
		t.Fatalf("ambiguous host allowed: %q %v", host, loopback)
	}
}
