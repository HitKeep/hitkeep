package server

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"hitkeep/api"
	"hitkeep/config"
	"hitkeep/database"
	"hitkeep/entitlements"
	"hitkeep/server/shared"
	"hitkeep/testutil/testdb"
)

func TestServerUsesInjectedLoggerForConfigurationWarnings(t *testing.T) {
	conf := testServerConfig(t)
	conf.MCPDocsURL = "not-a-valid-url"
	store := testServerStore(t)
	defer store.Close()

	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, logger)
	defer func() { _ = srv.Shutdown(context.Background()) }()

	if !strings.Contains(logs.String(), "Invalid MCP docs URL") {
		t.Fatalf("injected logger did not receive configuration warning: %s", logs.String())
	}
}

func TestServerDoesNotLogRawAIProviderSetupError(t *testing.T) {
	conf := testServerConfig(t)
	conf.AIEnabled = true
	conf.AIProvider = "provider-secret"
	conf.AIModel = "test-model"
	store := testServerStore(t)
	defer store.Close()

	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, logger)
	defer func() { _ = srv.Shutdown(context.Background()) }()

	if strings.Contains(logs.String(), conf.AIProvider) {
		t.Fatalf("raw AI provider setup error leaked into logs: %s", logs.String())
	}
	if !strings.Contains(logs.String(), "error_category=not_configured") {
		t.Fatalf("expected classified AI setup error, got: %s", logs.String())
	}
	for _, field := range []string{
		"ai.enabled=true",
		"ai.provider_configured=true",
		"ai.model_configured=true",
		"ai.base_url_configured=false",
		"ai.api_key_configured=false",
		"ai.region_configured=false",
	} {
		if !strings.Contains(logs.String(), field) {
			t.Fatalf("expected %s in AI setup diagnostics, got: %s", field, logs.String())
		}
	}
}

func TestCustomTrackingHostLookupLogsOnlyAtHTTPBoundary(t *testing.T) {
	store := database.NewStore(filepath.Join(t.TempDir(), "tracking.db"))
	if err := store.Connect(); err != nil {
		t.Fatalf("connect store: %v", err)
	}
	defer store.Close()

	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	server := &Server{store: store, logger: logger}
	request := httptest.NewRequest(http.MethodGet, "http://tracking.example.com/hk.js", nil)
	request.Host = "tracking.example.com"
	request = request.WithContext(shared.WithLogger(request.Context(), logger))

	_, known, err := server.customTrackingDomainForRequest(request)
	if err == nil || !known {
		t.Fatalf("expected custom tracking lookup failure, known=%t err=%v", known, err)
	}
	if logs.Len() != 0 {
		t.Fatalf("lookup helper logged before reaching the HTTP boundary: %s", logs.String())
	}

	recorder := httptest.NewRecorder()
	server.customTrackingHostMiddleware(
		testPublicFS(),
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}),
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}),
	).ServeHTTP(recorder, request)

	if count := strings.Count(logs.String(), "stage=tracking_host"); count != 1 {
		t.Fatalf("expected one boundary log, got %d: %s", count, logs.String())
	}
}

func TestServerMountsMCPRouteWhenEnabled(t *testing.T) {
	conf := testServerConfig(t)
	conf.MCPEnabled = true
	store := testServerStore(t)
	defer store.Close()

	srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, testServerLogger())
	defer func() {
		_ = srv.Shutdown(context.Background())
	}()

	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Host = "localhost:8080"
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	srv.httpServer.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected MCP route to require bearer auth with 401, got %d", rec.Code)
	}
}

func TestServerNormalizesRootMCPPath(t *testing.T) {
	conf := testServerConfig(t)
	conf.MCPEnabled = true
	conf.MCPPath = "/"
	store := testServerStore(t)
	defer store.Close()

	srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, testServerLogger())
	defer func() {
		_ = srv.Shutdown(context.Background())
	}()

	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Host = "localhost:8080"
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	srv.httpServer.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected normalized MCP route to require bearer auth with 401, got %d", rec.Code)
	}
	if conf.MCPPath != "/mcp" {
		t.Fatalf("expected server to normalize root MCPPath to /mcp, got %q", conf.MCPPath)
	}
}

func TestServerDoesNotMountMCPRouteWhenDisabled(t *testing.T) {
	conf := testServerConfig(t)
	store := testServerStore(t)
	defer store.Close()

	srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, testServerLogger())
	defer func() {
		_ = srv.Shutdown(context.Background())
	}()

	req := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	req.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()

	srv.httpServer.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected disabled MCP path to remain outside the SPA, got %d %q", rec.Code, rec.Body.String())
	}
}

func TestServerSelectsSSONetworkPolicyForDeploymentMode(t *testing.T) {
	for _, test := range []struct {
		name           string
		cloudHosted    bool
		wantHTTPClient bool
	}{
		{name: "managed cloud", cloudHosted: true, wantHTTPClient: true},
		{name: "self-hosted", cloudHosted: false, wantHTTPClient: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			conf := testServerConfig(t)
			conf.CloudHosted = test.cloudHosted
			store := testServerStore(t)
			defer store.Close()

			srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, testServerLogger())
			defer func() {
				_ = srv.Shutdown(context.Background())
			}()

			if srv.ctx == nil || srv.ctx.SSO == nil {
				t.Fatal("server did not initialize the SSO client")
			}
			if got := srv.ctx.SSO.HTTPClient != nil; got != test.wantHTTPClient {
				t.Fatalf("hardened SSO HTTP client configured=%t want=%t", got, test.wantHTTPClient)
			}
		})
	}
}

func TestNormalizePublicBasePath(t *testing.T) {
	tests := []struct {
		name      string
		publicURL string
		want      string
	}{
		{name: "empty", publicURL: "", want: "/"},
		{name: "root", publicURL: "https://analytics.example.com", want: "/"},
		{name: "root slash", publicURL: "https://analytics.example.com/", want: "/"},
		{name: "relative value", publicURL: "hitkeep", want: "/"},
		{name: "single segment", publicURL: "https://www.example.net/hitkeep", want: "/hitkeep/"},
		{name: "single segment slash", publicURL: "https://www.example.net/hitkeep/", want: "/hitkeep/"},
		{name: "rejects repeated slashes and dots", publicURL: "https://www.example.net//tools/./hitkeep//", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := normalizePublicBasePath(tt.publicURL); got != tt.want {
				t.Fatalf("normalizePublicBasePath(%q) = %q, want %q", tt.publicURL, got, tt.want)
			}
		})
	}
}

func TestServerInjectsPublicBasePathIntoDashboardIndex(t *testing.T) {
	conf := testServerConfig(t)
	conf.PublicURL = "https://www.example.net/hitkeep/"
	store := testServerStore(t)
	defer store.Close()

	srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, testServerLogger())
	defer func() {
		_ = srv.Shutdown(context.Background())
	}()

	req := httptest.NewRequest(http.MethodGet, "/hitkeep/dashboard", nil)
	req.Host = "www.example.net"
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	rec := httptest.NewRecorder()

	srv.httpServer.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected dashboard shell, got status %d", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, `<base href="/hitkeep/" />`) {
		t.Fatalf("expected injected subdirectory base href, got %q", body)
	}
}

func TestServerPreservesRootBasePathInDashboardIndex(t *testing.T) {
	conf := testServerConfig(t)
	store := testServerStore(t)
	defer store.Close()

	srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, testServerLogger())
	defer func() {
		_ = srv.Shutdown(context.Background())
	}()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()

	srv.httpServer.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected dashboard shell, got status %d", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, `<base href="/" />`) {
		t.Fatalf("expected root base href, got %q", body)
	}
}

func TestServerRoutesPrefixedAPIRequests(t *testing.T) {
	conf := testServerConfig(t)
	conf.PublicURL = "https://www.example.net/hitkeep/"
	store := testServerStore(t)
	defer store.Close()

	srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, testServerLogger())
	defer func() {
		_ = srv.Shutdown(context.Background())
	}()

	for _, path := range []string{"/hitkeep/api/status"} {
		t.Run(path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Host = "www.example.net"
			rec := httptest.NewRecorder()

			srv.httpServer.Handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected status endpoint, got status %d body %q", rec.Code, rec.Body.String())
			}
			if contentType := rec.Header().Get("Content-Type"); !strings.Contains(contentType, "application/json") {
				t.Fatalf("expected JSON status response, got content type %q body %q", contentType, rec.Body.String())
			}
		})
	}
}

// Go keeps valid raw pchars in RawPath even when the decoded path is unchanged.
func TestNativeAuthSupportsServedRawPathPrefix(t *testing.T) {
	conf := testServerConfig(t)
	conf.PublicURL = "https://example.test/team!stats/"
	store := testServerStore(t)
	defer store.Close()
	srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, testServerLogger())
	defer func() { _ = srv.Shutdown(t.Context()) }()
	const issuer = "https://example.test/team!stats"
	for _, prefix := range []string{"/team!stats", "/team%21stats"} {
		t.Run(prefix, func(t *testing.T) {
			for _, path := range []string{"/dashboard", "/api/status"} {
				req := httptest.NewRequest(http.MethodGet, "https://example.test"+prefix+path, nil)
				req.Header.Set("Accept", "text/html")
				out := httptest.NewRecorder()
				srv.httpServer.Handler.ServeHTTP(out, req)
				if out.Code != 200 {
					t.Fatalf("ordinary route %s status=%d", path, out.Code)
				}
				if path == "/api/status" && !strings.Contains(out.Body.String(), `"issuer":"`+issuer+`"`) {
					t.Fatal("native status missing canonical issuer")
				}
			}
			body := `{"client_id":"hitkeep-ios","redirect_uri":"https://hitkeep.com/auth/native/ios/callback","code_challenge":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","code_challenge_method":"S256","state":"prefix-state-0123456789","intent":"login","remember_me":false}`
			req := httptest.NewRequest(http.MethodPost, "https://example.test"+prefix+"/api/auth/native/start", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", "https://example.test")
			out := httptest.NewRecorder()
			srv.httpServer.Handler.ServeHTTP(out, req)
			if out.Code != 200 || !strings.Contains(out.Body.String(), issuer+"/api/auth/native/authorize?request=") {
				t.Fatalf("native start status=%d body=%s", out.Code, out.Body.String())
			}
		})
	}
	if got := shared.AccountDeletionIssuer("http://EXAMPLE.test:80/team!stats/"); got != "http://example.test/team!stats" {
		t.Fatalf("browser canonical issuer=%q", got)
	}
	if got := shared.NativeAuthIssuer("http://example.test/team!stats"); got != "" {
		t.Fatal("native accepted HTTP")
	}
}

func TestServerRejectsUnprefixedAPIRequestsWhenPublicURLHasPath(t *testing.T) {
	conf := testServerConfig(t)
	conf.PublicURL = "https://www.example.net/hitkeep/"
	store := testServerStore(t)
	defer store.Close()

	srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, testServerLogger())
	defer func() {
		_ = srv.Shutdown(context.Background())
	}()

	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.Host = "www.example.net"
	rec := httptest.NewRecorder()

	srv.httpServer.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected unprefixed API request to be rejected, got status %d body %q", rec.Code, rec.Body.String())
	}
}

func TestServerPreservesRootHealthEndpointsForLocalChecksWhenPublicURLHasPath(t *testing.T) {
	conf := testServerConfig(t)
	conf.PublicURL = "https://www.example.net/hitkeep/"
	store := testServerStore(t)
	defer store.Close()

	srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, testServerLogger())
	defer func() {
		_ = srv.Shutdown(context.Background())
	}()

	for _, path := range []string{"/healthz", "/readyz"} {
		t.Run(path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			rec := httptest.NewRecorder()

			srv.httpServer.Handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected root health endpoint to remain available, got status %d body %q", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestServerServesPrefixedStaticAssets(t *testing.T) {
	conf := testServerConfig(t)
	conf.PublicURL = "https://www.example.net/hitkeep/"
	store := testServerStore(t)
	defer store.Close()

	srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, testServerLogger())
	defer func() {
		_ = srv.Shutdown(context.Background())
	}()

	req := httptest.NewRequest(http.MethodGet, "/hitkeep/main.abc123.js", nil)
	req.Host = "www.example.net"
	rec := httptest.NewRecorder()

	srv.httpServer.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected prefixed asset, got status %d body %q", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); body != "console.log('hitkeep');" {
		t.Fatalf("expected static asset body, got %q", body)
	}
	if cacheControl := rec.Header().Get("Cache-Control"); cacheControl != cacheControlImmutable {
		t.Fatalf("expected immutable cache control, got %q", cacheControl)
	}
}

func TestServerReturnsNotFoundForMissingStaticAssets(t *testing.T) {
	conf := testServerConfig(t)
	store := testServerStore(t)
	defer store.Close()

	srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, testServerLogger())
	defer func() {
		_ = srv.Shutdown(context.Background())
	}()

	req := httptest.NewRequest(http.MethodGet, "/missing.abc123.js", nil)
	req.Header.Set("Accept", "*/*")
	rec := httptest.NewRecorder()

	srv.httpServer.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected missing static asset to return 404, got %d body %q", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "hitkeep test shell") {
		t.Fatalf("expected missing static asset not to receive the dashboard shell")
	}
}

func TestServerServesDashboardShellForHTMLNavigation(t *testing.T) {
	conf := testServerConfig(t)
	store := testServerStore(t)
	defer store.Close()

	srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, testServerLogger())
	defer func() {
		_ = srv.Shutdown(context.Background())
	}()

	req := httptest.NewRequest(http.MethodGet, "/missing-client-route", nil)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	rec := httptest.NewRecorder()

	srv.httpServer.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTML navigation to receive dashboard shell, got %d body %q", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "hitkeep test shell") {
		t.Fatalf("expected HTML navigation to receive dashboard shell")
	}
}

func TestServerSPAFallbackRequiresDocumentNavigation(t *testing.T) {
	conf := testServerConfig(t)
	store := testServerStore(t)
	defer store.Close()

	srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, testServerLogger())
	defer func() {
		_ = srv.Shutdown(context.Background())
	}()

	tests := []struct {
		name       string
		method     string
		path       string
		accept     string
		fetchDest  string
		wantStatus int
	}{
		{name: "unknown API without accept", method: http.MethodGet, path: "/api/unknown", wantStatus: http.StatusNotFound},
		{name: "unknown API with HTML accept", method: http.MethodGet, path: "/api/unknown", accept: "text/html", wantStatus: http.StatusNotFound},
		{name: "mutation with HTML accept", method: http.MethodPost, path: "/unknown", accept: "text/html", wantStatus: http.StatusNotFound},
		{name: "mutation of static asset", method: http.MethodPost, path: "/main.abc123.js", accept: "*/*", wantStatus: http.StatusNotFound},
		{name: "missing asset with HTML accept", method: http.MethodGet, path: "/missing.js", accept: "text/html", wantStatus: http.StatusNotFound},
		{name: "HEAD missing asset", method: http.MethodHead, path: "/missing.js", accept: "*/*", wantStatus: http.StatusNotFound},
		{name: "mutation of explicit index", method: http.MethodPost, path: "/index.html", accept: "text/html", wantStatus: http.StatusNotFound},
		{name: "HTML explicitly refused", method: http.MethodGet, path: "/unknown", accept: "text/html;q=0,application/json", wantStatus: http.StatusNotFound},
		{name: "specific HTML refusal overrides text wildcard", method: http.MethodGet, path: "/unknown", accept: "text/html;q=0,text/*;q=1", wantStatus: http.StatusNotFound},
		{name: "document signal with non-HTML accept", method: http.MethodGet, path: "/unknown", accept: "application/json", fetchDest: "document", wantStatus: http.StatusOK},
		{name: "document signal cannot override HTML refusal", method: http.MethodGet, path: "/unknown", accept: "text/html;q=0", fetchDest: "document", wantStatus: http.StatusNotFound},
		{name: "wildcard is not enough without document signal", method: http.MethodGet, path: "/unknown", accept: "*/*", wantStatus: http.StatusNotFound},
		{name: "document signal permits extensionless wildcard", method: http.MethodGet, path: "/unknown", accept: "*/*", fetchDest: "document", wantStatus: http.StatusOK},
		{name: "scalar assets are never SPA routes", method: http.MethodGet, path: "/scalar/unknown.js", accept: "text/html", wantStatus: http.StatusNotFound},
		{name: "configured MCP path is never an SPA route", method: http.MethodGet, path: "/mcp/unknown", accept: "text/html", wantStatus: http.StatusNotFound},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(test.method, test.path, nil)
			if test.accept != "" {
				req.Header.Set("Accept", test.accept)
			}
			if test.fetchDest != "" {
				req.Header.Set("Sec-Fetch-Dest", test.fetchDest)
			}
			rec := httptest.NewRecorder()

			srv.httpServer.Handler.ServeHTTP(rec, req)

			if rec.Code != test.wantStatus {
				t.Fatalf("expected status %d, got %d body %q", test.wantStatus, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestServerRoutesPrefixedIngestPreflight(t *testing.T) {
	conf := testServerConfig(t)
	conf.PublicURL = "https://www.example.net/hitkeep/"
	store := testServerStore(t)
	defer store.Close()

	srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, testServerLogger())
	defer func() {
		_ = srv.Shutdown(context.Background())
	}()

	for _, path := range []string{"/hitkeep/ingest", "/hitkeep/ingest/visible-time"} {
		req := httptest.NewRequest(http.MethodOptions, path, nil)
		req.Host = "www.example.net"
		req.Header.Set("Origin", "https://app.example")
		req.Header.Set("Access-Control-Request-Method", http.MethodPost)
		req.Header.Set("Access-Control-Request-Headers", "content-type")
		rec := httptest.NewRecorder()

		srv.httpServer.Handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("expected prefixed ingest preflight for %s, got status %d body %q", path, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example" {
			t.Fatalf("expected echoed origin for %s, got %q", path, got)
		}
	}
}

func TestServerAppliesCrossOriginProtectionAfterPrefixStripping(t *testing.T) {
	conf := testServerConfig(t)
	conf.PublicURL = "https://www.example.net/hitkeep/"
	store := testServerStore(t)
	defer store.Close()

	srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, testServerLogger())
	defer func() {
		_ = srv.Shutdown(context.Background())
	}()

	req := httptest.NewRequest(http.MethodPost, "/hitkeep/api/login", nil)
	req.Host = "www.example.net"
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()

	srv.httpServer.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected prefixed cross-site API request to be blocked with %d, got %d", http.StatusNotFound, rec.Code)
	}
}

func TestServerAllowsSafeCrossOriginRequestAfterPrefixStripping(t *testing.T) {
	conf := testServerConfig(t)
	conf.PublicURL = "https://www.example.net/hitkeep/"
	store := testServerStore(t)
	defer store.Close()

	srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, testServerLogger())
	defer func() {
		_ = srv.Shutdown(context.Background())
	}()

	req := httptest.NewRequest(http.MethodGet, "/hitkeep/api/status", nil)
	req.Host = "www.example.net"
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()

	srv.httpServer.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected prefixed safe cross-origin request to reach the status handler, got %d body %q", rec.Code, rec.Body.String())
	}
}

func TestServerAllowsHeaderlessNonBrowserMutationToReachAuthentication(t *testing.T) {
	conf := testServerConfig(t)
	store := testServerStore(t)
	defer store.Close()

	srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, testServerLogger())
	defer func() {
		_ = srv.Shutdown(context.Background())
	}()

	req := httptest.NewRequest(http.MethodPost, "/api/sites", nil)
	rec := httptest.NewRecorder()

	srv.httpServer.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected headerless server request to reach authentication, got %d body %q", rec.Code, rec.Body.String())
	}
}

func TestServerBackupStatusReflectsConfig(t *testing.T) {
	conf := testServerConfig(t)
	conf.BackupPath = "s3://hitkeep-backups/backup"
	conf.BackupIntervalMinutes = 60
	conf.BackupRetentionCount = 24
	store := testServerStore(t)
	defer store.Close()

	srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, testServerLogger())
	defer func() {
		_ = srv.Shutdown(context.Background())
	}()

	tracker := srv.BackupStatus()
	if tracker == nil {
		t.Fatal("expected backup status tracker")
	}
	status := tracker.Status()
	if !status.Enabled {
		t.Fatal("expected backup status to be enabled")
	}
	if status.ConfigPath != conf.BackupPath {
		t.Fatalf("expected backup path %q, got %q", conf.BackupPath, status.ConfigPath)
	}
	if status.IntervalMin != 60 {
		t.Fatalf("expected interval 60, got %d", status.IntervalMin)
	}
	if status.Retention != 24 {
		t.Fatalf("expected retention 24, got %d", status.Retention)
	}
}

func TestServerCustomTrackingHostServesOnlyTrackerRoutes(t *testing.T) {
	conf := testServerConfig(t)
	conf.PublicURL = "https://app.example.net/hitkeep/"
	store := testServerStore(t)
	defer store.Close()
	createRouteableCustomTrackingDomain(t, store, "track.example.net")

	srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, testServerLogger())
	defer func() {
		_ = srv.Shutdown(context.Background())
	}()

	tests := []struct {
		name       string
		method     string
		path       string
		wantStatus int
		wantBody   string
	}{
		{name: "tracker asset", method: http.MethodGet, path: "/hk.js", wantStatus: http.StatusOK, wantBody: "tracker asset"},
		{name: "vitals asset", method: http.MethodHead, path: "/hk-vitals.js", wantStatus: http.StatusOK},
		{name: "ingest preflight", method: http.MethodOptions, path: "/ingest", wantStatus: http.StatusNoContent},
		{name: "visible time preflight", method: http.MethodOptions, path: "/ingest/visible-time", wantStatus: http.StatusNoContent},
		{name: "cross-site ingest", method: http.MethodPost, path: "/ingest", wantStatus: http.StatusAccepted},
		{name: "api denied", method: http.MethodGet, path: "/api/status", wantStatus: http.StatusNotFound},
		{name: "dashboard denied", method: http.MethodGet, path: "/", wantStatus: http.StatusNotFound},
		{name: "prefixed asset denied", method: http.MethodGet, path: "/hitkeep/hk.js", wantStatus: http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.path, nil)
			req.Host = "track.example.net"
			if tt.method == http.MethodOptions {
				req.Header.Set("Origin", "https://site.example")
				req.Header.Set("Access-Control-Request-Method", http.MethodPost)
				req.Header.Set("Access-Control-Request-Headers", "content-type")
			} else if tt.method == http.MethodPost {
				req.Header.Set("Origin", "https://unknown-site.example")
				req.Header.Set("Sec-Fetch-Site", "cross-site")
			}
			rec := httptest.NewRecorder()

			srv.httpServer.Handler.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("expected status %d, got %d body %q", tt.wantStatus, rec.Code, rec.Body.String())
			}
			if tt.wantBody != "" && rec.Body.String() != tt.wantBody {
				t.Fatalf("expected body %q, got %q", tt.wantBody, rec.Body.String())
			}
		})
	}
}

func TestServerCaddyOnDemandTLSAsk(t *testing.T) {
	conf := testServerConfig(t)
	conf.CaddyTLSAskToken = "ask-token"
	store := testServerStore(t)
	defer store.Close()
	allowed := createRouteableCustomTrackingDomain(t, store, "allowed.example.net")
	disabled := createRouteableCustomTrackingDomain(t, store, "disabled.example.net")
	if _, err := store.UpdateCustomTrackingDomainEnabled(context.Background(), disabled.TeamID, disabled.ID, false); err != nil {
		t.Fatalf("disable custom tracking domain: %v", err)
	}

	srv := New(conf, testPublicFS(), store, nil, entitlements.NewProvider(conf), nil, nil, nil, nil, testServerLogger())
	defer func() {
		_ = srv.Shutdown(context.Background())
	}()

	tests := []struct {
		name       string
		path       string
		wantStatus int
	}{
		{name: "allowed", path: "/internal/caddy/on-demand-tls/ask-token?domain=allowed.example.net", wantStatus: http.StatusNoContent},
		{name: "disabled", path: "/internal/caddy/on-demand-tls/ask-token?domain=disabled.example.net", wantStatus: http.StatusForbidden},
		{name: "unknown", path: "/internal/caddy/on-demand-tls/ask-token?domain=unknown.example.net", wantStatus: http.StatusForbidden},
		{name: "invalid token", path: "/internal/caddy/on-demand-tls/wrong-token?domain=allowed.example.net", wantStatus: http.StatusNotFound},
		{name: "malformed domain", path: "/internal/caddy/on-demand-tls/ask-token?domain=localhost", wantStatus: http.StatusBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			req.Host = "app.example.net"
			rec := httptest.NewRecorder()

			srv.httpServer.Handler.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("expected status %d, got %d body %q", tt.wantStatus, rec.Code, rec.Body.String())
			}
		})
	}

	refreshed, err := store.GetCustomTrackingDomain(context.Background(), allowed.ID)
	if err != nil {
		t.Fatalf("reload allowed custom tracking domain: %v", err)
	}
	if refreshed == nil || refreshed.LastTLSAskAt == nil {
		t.Fatalf("expected successful ask to record last_tls_ask_at, got %+v", refreshed)
	}
}

func testServerConfig(t *testing.T) *config.Config {
	t.Helper()
	return &config.Config{
		ApiBurst:         1000,
		ApiRateLimit:     1000,
		AuthBurst:        1000,
		AuthRateLimit:    1000,
		DataPath:         t.TempDir(),
		HTTPAddr:         "127.0.0.1:0",
		IngestBurst:      1000,
		IngestRateLimit:  1000,
		MCPPath:          "/mcp",
		PublicURL:        "http://localhost:8080",
		SpamFilterPath:   filepath.Join(t.TempDir(), "spam-filter.json"),
		Version:          "test",
		WebhookBurst:     1000,
		WebhookRateLimit: 1000,
	}
}

func testServerLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func testServerStore(t *testing.T) *database.Store {
	t.Helper()
	return testdb.Shared(t)
}

func testPublicFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html": {
			Data: []byte(`<html><head><base href="/" /></head><body>hitkeep test shell</body></html>`),
		},
		"main.abc123.js": {
			Data: []byte("console.log('hitkeep');"),
		},
		"hk.js": {
			Data: []byte("tracker asset"),
		},
		"hk-vitals.js": {
			Data: []byte("vitals tracker asset"),
		},
	}
}

func createRouteableCustomTrackingDomain(t *testing.T, store *database.Store, hostname string) *api.CustomTrackingDomain {
	t.Helper()

	ctx := context.Background()
	teamID, err := store.GetDefaultTenantID(ctx)
	if err != nil {
		t.Fatalf("get default tenant: %v", err)
	}
	domain, err := store.CreateCustomTrackingDomain(ctx, database.CustomTrackingDomainInput{
		TeamID: teamID,
		Host:   hostname,
	})
	if err != nil {
		t.Fatalf("create custom tracking domain %q: %v", hostname, err)
	}
	now := time.Now().UTC()
	verified, err := store.UpdateCustomTrackingDomainVerification(ctx, domain.ID, database.CustomTrackingDomainVerificationResult{
		VerificationStatus: database.CustomTrackingVerificationVerified,
		TargetStatus:       database.CustomTrackingVerificationVerified,
		TLSStatus:          database.CustomTrackingVerificationPending,
		VerifiedAt:         &now,
		LastCheckedAt:      now,
	})
	if err != nil {
		t.Fatalf("verify custom tracking domain %q: %v", hostname, err)
	}
	if verified == nil {
		t.Fatalf("expected custom tracking domain %q to exist after verification", hostname)
	}
	return verified
}

func TestCustomTrackingProxyHost(t *testing.T) {
	conf, err := config.LoadArgs(nil, []string{"--trusted-proxies=10.0.0.1/32"}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	store := testServerStore(t)
	defer store.Close()
	createRouteableCustomTrackingDomain(t, store, "track.example.net")
	srv := &Server{store: store, conf: conf}
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	handler := srv.customTrackingHostMiddleware(testPublicFS(), next, next)
	for _, tc := range []struct {
		directHost string
		path       string
		fwdHost    string
		status     int
	}{
		{"internal", "/hk.js", "track.example.net:443", http.StatusOK},
		{"internal", "/hk.js", "track.example.net,unknown.example", http.StatusNotFound},
		{"internal", "/hk.js", "track.example.net:bad", http.StatusNotFound},
		{"internal", "/hk.js", "app.example.net", http.StatusNoContent},
		{"track.example.net", "/api/status", "app.example.net", http.StatusNotFound},
	} {
		req := httptest.NewRequest(http.MethodGet, "http://"+tc.directHost+tc.path, nil)
		req.RemoteAddr = "10.0.0.1:8080"
		req.Header.Set("X-Forwarded-Host", tc.fwdHost)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Errorf("host=%q xfh=%q: got %d, want %d", tc.directHost, tc.fwdHost, rec.Code, tc.status)
		}
	}
}
