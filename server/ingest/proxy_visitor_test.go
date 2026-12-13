package ingest

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"uuid"

	legacyuuid "github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/auth"
	"hitkeep/blocking"
	"hitkeep/database"
	json "hitkeep/jsonapi"
	"hitkeep/oauth"
	"hitkeep/server/aifetch"
	"hitkeep/server/shared"
)

func TestBrowserIngestCrawlerSignals(t *testing.T) {
	producer := &capturingProducer{}
	store, app, user, site, _ := setupServerIngestTestEnv(t, auth.SiteOwner, func(c *shared.Context) { c.Producer = producer })
	_, token, err := store.CreateIngestAPIClient(t.Context(), user, site, "Proxy")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	Register(mux, app)
	const browser = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	const crawler = browser + "; compatible; OAI-SearchBot/1.4; +https://openai.com/searchbot"
	id := uuid.NewV7().String()
	start := time.Now()
	for _, route := range []struct{ path, body string }{
		{"/ingest", `{"path":"/","referrer":"https://chatgpt.com/","ua":%q}`},
		{"/ingest/event", `{"n":"click","ua":%q}`},
		{"/ingest/web-vitals", `{"n":"LCP","v":10,"p":"/","sid":"` + id + `","pid":"` + id + `","ua":%q}`},
		{visibleTimePath, `{"pid":"` + id + `","ms":100}`},
	} {
		for _, tc := range []struct {
			name, header, payload string
			proxy, drop           bool
		}{
			{"proxy header", crawler, browser, true, true},
			{"direct header", crawler, browser, false, true},
			{"tracker only", browser, crawler, false, true},
			{"both declared", crawler, "GPTBot/1.0", false, true},
			{"browser", browser, browser, true, false},
			{"assistant", "ChatGPT-User/1.0", browser, false, false},
		} {
			body := route.body
			if route.path != visibleTimePath {
				body = fmt.Sprintf(body, tc.payload)
			} else if tc.payload != browser {
				continue // Visible time carries no user agent in its body.
			}
			t.Run(route.path+"/"+tc.name, func(t *testing.T) {
				r := httptest.NewRequest(http.MethodPost, route.path, strings.NewReader(body))
				r.Header.Set("Origin", "https://example.com")
				r.Header.Set("User-Agent", tc.header)
				if tc.proxy {
					r.Header.Set("Authorization", "Bearer "+token)
					r.Header.Set("X-HitKeep-Visitor-IP", "198.51.100.7")
				}
				producer.messages = nil
				before := app.SystemCounters.Rejections.Load()
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, r)
				want := 1
				if tc.drop {
					want = 0
				}
				if w.Code != http.StatusAccepted || len(producer.messages) != want || (app.SystemCounters.Rejections.Load() > before) != tc.drop {
					t.Fatalf("status %d, queued %d, want 202 and %d messages", w.Code, len(producer.messages), want)
				}
			})
		}
	}
	report, err := store.GetExcludedCrawlers(t.Context(), site, start, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var totals [4]int64
	for _, row := range report.Rows {
		if row.Product != "OAI-SearchBot" {
			t.Fatalf("unexpected crawler product %q", row.Product)
		}
		totals[0] += row.Pageviews
		totals[1] += row.Events
		totals[2] += row.WebVitals
		totals[3] += row.VisibleTime
	}
	if totals != [4]int64{4, 4, 4, 2} {
		t.Fatalf("excluded browser requests = %v", totals)
	}
}

func TestProxyVisitorIPRoutes(t *testing.T) {
	producer := &capturingProducer{}
	store, app, user, site, ordinary := setupServerIngestTestEnv(t, auth.SiteOwner, func(c *shared.Context) { c.Producer = producer })
	app.TenantStores = database.NewTenantStoreManager(store, t.TempDir(), database.WithTenantDataPlane(false))
	t.Cleanup(func() { _ = app.TenantStores.Close() })
	other, err := store.CreateSite(t.Context(), user, "other.example")
	if err != nil {
		t.Fatal(err)
	}
	_, scoped, err := store.CreateIngestAPIClient(t.Context(), user, site, "Proxy")
	if err != nil {
		t.Fatal(err)
	}
	_, cross, err := store.CreateIngestAPIClient(t.Context(), user, other.ID, "Other proxy")
	if err != nil {
		t.Fatal(err)
	}
	app.OAuthProvider, err = oauth.New(store, oauth.Options{Issuer: "https://example.test", MCPPath: "/mcp", BrowserSigningKey: []byte(strings.Repeat("k", 32)), IsLeader: func() bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	grant := proxyOAuthToken(t, app, user, site, oauth.ScopeIngestWrite)
	readOnly := proxyOAuthToken(t, app, user, site, oauth.ScopeSitesRead)
	otherGrant := proxyOAuthToken(t, app, user, other.ID, oauth.ScopeIngestWrite)
	const excluded = "198.51.100.2"
	const spam = "203.0.113.2"
	if _, err := store.CreateSiteExclusion(t.Context(), site, excluded, "Proxy test", user); err != nil {
		t.Fatal(err)
	}
	app.IPFilter = blocking.NewIPFilter(store, testServerIngestLogger())
	if err := app.IPFilter.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	app.SpamFilter = mustNewTestSpamFilter(t, blocking.SpamFeedData{NetworkDenylist: []string{spam + "/32"}})
	mux := http.NewServeMux()
	Register(mux, app)
	aifetch.Register(mux, app)
	id := uuid.NewV7().String()
	aiPath := "/api/sites/" + site.String() + "/ingest/ai-fetch"
	for _, route := range []struct{ path, body string }{
		{"/ingest", `{"path":"/"}`},
		{"/ingest/event", `{"n":"click"}`},
		{"/ingest/web-vitals", fmt.Sprintf(`{"n":"LCP","v":10,"p":"/","sid":%q,"pid":%q}`, id, id)},
		{"/ingest/visible-time", fmt.Sprintf(`{"pid":%q,"ms":100}`, id)},
		{aiPath, `{"path":"/","status_code":200,"user_agent":"GPTBot/1.0"}`},
	} {
		for _, tc := range []struct {
			name, authHeader, token, ip string
			exclude, spam               bool
			aiStatus                    int
		}{
			{"site credential", "Authorization", "Bearer " + scoped, excluded, true, false, 202},
			{"personal credential", "Authorization", "Bearer " + ordinary, spam, false, true, 202},
			{"ingest grant", "Authorization", "Bearer " + grant, spam, false, true, 202},
			{"uncredentialed", "", "", excluded, false, false, 401},
			{"wrong site", "Authorization", "Bearer " + cross, excluded, false, false, 403},
			{"wrong consent site", "Authorization", "Bearer " + otherGrant, excluded, false, false, 403},
			{"wrong scope", "Authorization", "Bearer " + readOnly, excluded, false, false, 403},
			{"invalid token", "Authorization", "Bearer invalid", excluded, false, false, 401},
			{"address with port", "Authorization", "Bearer " + scoped, excluded + ":1", false, false, 202},
			{"api key only", "X-Api-Key", scoped, excluded, false, false, 202},
		} {
			t.Run(route.path+"/"+tc.name, func(t *testing.T) {
				r := httptest.NewRequest(http.MethodPost, route.path, strings.NewReader(route.body))
				r.RemoteAddr = "192.0.2.1:80"
				r.Header.Set("Origin", "https://example.com")
				if tc.authHeader != "" {
					r.Header.Set(tc.authHeader, tc.token)
				}
				r.Header.Set("X-HitKeep-Visitor-IP", tc.ip)
				spamBefore, rejectsBefore := app.SystemCounters.Spam.Load(), app.SystemCounters.Rejections.Load()
				producer.messages = nil
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, r)
				wantStatus := http.StatusAccepted
				if route.path == aiPath {
					wantStatus = tc.aiStatus
				}
				if w.Code != wantStatus {
					t.Fatalf("status %d, want %d: %s", w.Code, wantStatus, w.Body.String())
				}
				if (app.SystemCounters.Spam.Load() > spamBefore) != tc.spam || (app.SystemCounters.Rejections.Load() > rejectsBefore) != tc.exclude {
					t.Fatal("unexpected spam or exclusion decision")
				}
				if route.path != aiPath && (len(producer.messages) == 1) != (!tc.exclude && !tc.spam) {
					t.Fatalf("published %d messages", len(producer.messages))
				}
			})
		}
	}
	stats, err := store.GetAIFetchOverview(t.Context(), api.AIFetchQueryParams{SiteID: site, Start: time.Now().Add(-time.Hour), End: time.Now().Add(time.Hour)})
	if err != nil || stats.TotalRequests != 2 {
		t.Fatalf("AI fetch fallback records: %+v, %v", stats, err)
	}
	post := func(path, topic, body, peer, forwarded, token string) []byte {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		r.RemoteAddr = peer + ":80"
		r.Header.Set("Origin", "https://example.com")
		r.Header.Set("User-Agent", "Browser")
		if forwarded != "" {
			r.Header.Set("X-HitKeep-Visitor-IP", forwarded)
		}
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		producer.messages = nil
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != http.StatusAccepted {
			t.Fatalf("%s returned %d", path, w.Code)
		}
		return producer.onlyMessage(t, topic)
	}
	pageview := func(peer, forwarded, token, browserID string) api.Hit {
		t.Helper()
		body := fmt.Sprintf(`{"path":"/","session_id":%q}`, browserID)
		var hit api.Hit
		if err := json.Unmarshal(post("/ingest", "hits", body, peer, forwarded, token), &hit); err != nil {
			t.Fatal(err)
		}
		return hit
	}
	const visitor, edge = "8.8.8.8", "192.0.2.1"
	direct := pageview(visitor, "", "", uuid.NewV7().String())
	proxied := pageview(edge, visitor, scoped, id)
	if direct.SessionID == legacyuuid.Nil || direct.SessionID != proxied.SessionID {
		t.Fatal("direct and proxied pageviews from the same visitor must share a session")
	}
	if stringValue(proxied.CountryCode) != "US" || stringValue(proxied.City) != "Mountain View" || stringValue(proxied.Provider) != "Google LLC" || proxied.ASN == nil || *proxied.ASN != 15169 {
		t.Fatalf("forwarded metadata: %+v", proxied)
	}
	if pageview(edge, "192.0.2.42", scoped, id).SessionID == proxied.SessionID {
		t.Fatal("distinct visitor addresses behind the same proxy must have distinct sessions")
	}
	untrusted := pageview(edge, visitor, "", id)
	if untrusted.SessionID != pageview(edge, "", "", id).SessionID || untrusted.SessionID == proxied.SessionID || (untrusted.ASN != nil && *untrusted.ASN == 15169) {
		t.Fatal("an unauthenticated address must not affect session or network attribution")
	}
	for _, route := range []struct{ path, topic, body string }{
		{"/ingest/event", "events", fmt.Sprintf(`{"n":"click","sid":%q}`, id)},
		{"/ingest/web-vitals", "web_vitals", fmt.Sprintf(`{"n":"LCP","v":10,"p":"/","sid":%q,"pid":%q}`, id, id)},
	} {
		var record struct {
			SessionID legacyuuid.UUID `json:"session_id"`
		}
		if err := json.Unmarshal(post(route.path, route.topic, route.body, edge, visitor, scoped), &record); err != nil {
			t.Fatal(err)
		}
		if record.SessionID != direct.SessionID {
			t.Fatalf("%s did not join the visitor's pageview session", route.path)
		}
	}
}

func proxyOAuthToken(t *testing.T, app *shared.Context, user, site legacyuuid.UUID, scope string) string {
	t.Helper()
	team, err := app.Store.GetSiteTenantID(t.Context(), site)
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewV7()
	entropy := sha256.Sum256(id[:])
	token := "hk_oauth_at_" + base64.RawURLEncoding.EncodeToString(entropy[:])
	tx, err := app.Store.BeginOAuth(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UTC()
	g := database.OAuthGrant{ID: id, UserID: uuid.UUID(user), TeamID: uuid.UUID(team), ClientID: "proxy-test", ClientName: "Proxy test", Audience: app.OAuthProvider.Resource("api"), Scopes: []string{scope}, SiteIDs: []uuid.UUID{uuid.UUID(site)}, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := tx.CreateGrant(t.Context(), g); err != nil {
		t.Fatal(err)
	}
	if err := tx.CreateCredential(t.Context(), database.OAuthCredential{Kind: "access", Signature: fmt.Sprintf("%x", sha256.Sum256([]byte(token))), GrantID: id, TeamID: g.TeamID, Payload: []byte(`{}`), ExpiresAt: g.ExpiresAt}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return token
}
