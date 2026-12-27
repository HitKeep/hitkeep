package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPublicAgentSetup(t *testing.T) {
	const route = "/agent-setup/prompt.md"
	for _, tc := range []struct{ name, publicURL, requestURL, mcpPath, expectedBase string }{
		{"cloud", "https://cloud.example", "http://alias.example", "/mcp", "https://cloud.example"},
		{"prefixed", "https://self.example/tenant", "http://alias.example", "/tools/analytics", "https://self.example/tenant"},
		{"request host", "", "http://localhost:8181", "/mcp", "http://localhost:8181"},
		{"request TLS", "", "https://[::1]:8181", "/mcp", "https://[::1]:8181"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newDiscoveryServer()
			s.conf.PublicURL, s.conf.MCPPath = tc.publicURL, tc.mcpPath
			s.conf.JWTSecret, s.conf.AIEnabled, s.conf.MCPEnabled = "private-config-marker", false, false
			mux := http.NewServeMux()
			s.registerDiscoveryRoutes(mux)
			req := httptest.NewRequest("GET", tc.requestURL+route+"?site=Shop.Example&token=private-query-marker", nil)
			req.Header.Set("Authorization", "Bearer private-token-marker")
			req.Header.Set("Cookie", "session=private-cookie-marker")
			req.Header.Set("X-Forwarded-Host", "private-header-marker")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != 200 || rec.Header().Get("Content-Type") != "text/markdown; charset=utf-8" || rec.Header().Get("Cache-Control") != discoveryCacheControl || rec.Header().Get("ETag") == "" {
				t.Fatalf("unexpected response %d %v", rec.Code, rec.Header())
			}
			text := rec.Body.String()
			for _, want := range []string{tc.expectedBase + tc.mcpPath, tc.expectedBase + "/hk.js", "shop.example", "npx skills add HitKeep/skills"} {
				if !strings.Contains(text, want) {
					t.Errorf("missing %q", want)
				}
			}
			if strings.Contains(text, "private-") || strings.Contains(text, "alias.example") {
				t.Fatal("response included private configuration or request metadata")
			}
			req.Header.Set("If-None-Match", rec.Header().Get("ETag"))
			rec = httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
				t.Fatalf("conditional GET returned %d", rec.Code)
			}
		})
	}
	s := newDiscoveryServer()
	for _, invalid := range []string{"bad%2Fpath", "%3Cb%3E", "user%40example.com", "-example.com", strings.Repeat("a", 64) + ".test"} {
		rec := discoveryRequest(s, "GET", route+"?site="+invalid)
		if rec.Code != 400 || rec.Body.String() != "Expected a site hostname\n" {
			t.Errorf("unexpected invalid hostname response %d", rec.Code)
		}
	}
	if rec := discoveryRequest(s, "GET", route); rec.Code != 200 || !strings.Contains(rec.Body.String(), "the site selected in HitKeep") {
		t.Fatal("missing generic instructions")
	}
}

func enableWorkerSetupOAuth(t *testing.T, s *Server) {
	t.Helper()
	s.conf.JWTSecret = strings.Repeat("k", 32)
	provider, err := newOAuthProvider(s.conf, s.ctx.Store, func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	s.ctx.OAuthProvider = provider
}

func TestCloudflareWorkerSetupUsesConfiguredIssuer(t *testing.T) {
	const path = "/agent-setup/prompt.md?site=shop.example&integration=cloudflare-worker"
	for _, tc := range []struct{ base, argument string }{
		{"https://self.example:8443/", "https://self.example:8443"},
		{"https://SELF.example:443/team/analytics/", "https://self.example:443/team/analytics"},
		{"https://self.example/team$ops&sales", "'https://self.example/team$ops&sales'"},
	} {
		s := newDiscoveryServer()
		s.conf.PublicURL = tc.base
		enableWorkerSetupOAuth(t, s)
		rec := discoveryRequest(s, "GET", path)
		body := rec.Body.String()
		for _, want := range []string{"npm install @hitkeep/cloudflare-worker@0.1.0-beta.8", "node node_modules/@hitkeep/cloudflare-worker/dist/cli.js --help", "node node_modules/@hitkeep/cloudflare-worker/dist/cli.js init --url " + tc.argument + "\n", "--dry-run", "real token", "--pages --project", "onRequest"} {
			if rec.Code != http.StatusOK || !strings.Contains(body, want) {
				t.Errorf("status %d, missing %q", rec.Code, want)
			}
		}
	}

	for _, endpoint := range []string{"http://localhost:8181", "https://self.example/team%20name"} {
		s := newDiscoveryServer()
		s.conf.PublicURL = endpoint
		rec := discoveryRequest(s, "GET", path)
		body := rec.Body.String()
		if rec.Code != http.StatusOK || strings.Contains(body, " init --url") || !strings.Contains(body, "manual guide") || !strings.Contains(body, "as "+endpoint) {
			t.Errorf("manual setup must retain %q, status %d", endpoint, rec.Code)
		}
	}
}

func TestPublicCloudflareWorkerSetup(t *testing.T) {
	s := newDiscoveryServer()
	s.conf.PublicURL = "https://self.example/tenant"
	rec := discoveryRequest(s, "GET", "/agent-setup/prompt.md?site=Shop.Example&integration=cloudflare-worker")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	for _, want := range []string{"shop.example", "npm install @hitkeep/cloudflare-worker@0.1.0-beta.8", "manual guide", "as https://self.example/tenant", "HITKEEP_TOKEN", "createHitKeepMiddleware", "onRequest", "functions/_middleware.ts", "functions/_middleware.js", "withHitKeep", "'hybrid'", `<script defer src="/hk/hk.js?v=20261211"></script>`, "cached HTML", "/hk/ingest/visible-time"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(rec.Body.String(), " init --url") {
		t.Fatal("must not offer init when OAuth discovery is unavailable")
	}
	if rec := discoveryRequest(s, "GET", "/agent-setup/prompt.md?site=bad%2Fpath&integration=cloudflare-worker"); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid site returned %d", rec.Code)
	}
}

func TestSetupMatchesSelectedMethod(t *testing.T) {
	const path = "/agent-setup/prompt.md?site=shop.example&integration="
	s := newDiscoveryServer()
	s.conf.PublicURL = "https://self.example"
	enableWorkerSetupOAuth(t, s)
	for method, want := range map[string]string{
		"script":            `src="https://self.example/hk.js"`,
		"npm":               "@hitkeep/tracker",
		"server":            "https://self.example/api/ingest/server/pageview",
		"wordpress":         "WordPress Settings → HitKeep",
		"cloudflare-worker": "node node_modules/@hitkeep/cloudflare-worker/dist/cli.js init --url https://self.example",
	} {
		rec := discoveryRequest(s, "GET", path+method+"&password=private-marker")
		body := rec.Body.String()
		for _, check := range []string{want, "shop.example", "one pageview request", "newer Last pageview", "path and time", "HTTP 202", "verification pending"} {
			if rec.Code != http.StatusOK || !strings.Contains(body, check) {
				t.Errorf("%s: status %d, expected %q", method, rec.Code, check)
			}
		}
		if strings.Contains(body, "private-marker") || (method != "script" && strings.Contains(body, "<script async")) {
			t.Errorf("%s: included private data or a second integration", method)
		}
	}
	if rec := discoveryRequest(s, "GET", path+"other"); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown installation returned %d", rec.Code)
	}
}
