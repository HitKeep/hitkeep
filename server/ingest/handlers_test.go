package ingest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nsqio/go-nsq"
	"golang.org/x/time/rate"

	"hitkeep/api"
	"hitkeep/auth"
	"hitkeep/blocking"
	"hitkeep/config"
	"hitkeep/database"
	"hitkeep/ipmeta"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
	"hitkeep/testutil/testdb"
)

func TestGeoNetworkFromVisitorIPLooksUpMetadataOnce(t *testing.T) {
	lookups := 0
	countryCode, metadata := geoNetworkFromVisitorAddr(netip.MustParseAddr("8.8.8.8"), func(ip netip.Addr) ipmeta.Metadata {
		lookups++
		if got := ip.String(); got != "8.8.8.8" {
			t.Fatalf("expected lookup for 8.8.8.8, got %s", got)
		}
		return ipmeta.Metadata{
			CountryCode: "US",
			Region:      "California",
			City:        "Mountain View",
			Provider:    "Google LLC",
			ASN:         15169,
			ASNOrg:      "Google LLC",
		}
	})

	if lookups != 1 {
		t.Fatalf("expected one metadata lookup, got %d", lookups)
	}
	if countryCode == nil || *countryCode != "US" {
		t.Fatalf("expected country US, got %v", countryCode)
	}
	if metadata.City != "Mountain View" || metadata.ASN != 15169 {
		t.Fatalf("unexpected metadata: %+v", metadata)
	}
}

func testServerIngestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestLeaderForwardErrorKindUsesStableCategories(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		want string
	}{
		{name: "canceled", err: context.Canceled, want: "canceled"},
		{name: "timeout", err: context.DeadlineExceeded, want: "timeout"},
		{name: "leader request", err: errors.New("dial tcp 10.0.0.8:8080: internal transport details"), want: "leader_request_failed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := leaderForwardErrorKind(test.err); got != test.want {
				t.Fatalf("leaderForwardErrorKind() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestMetadataFromVisitorIPWithCountryReusesResolvedCountry(t *testing.T) {
	lookups := 0
	metadata := metadataFromAddrWithCountry(netip.MustParseAddr("8.8.8.8"), "US", func(ip netip.Addr, countryCode string) ipmeta.Metadata {
		lookups++
		if got := ip.String(); got != "8.8.8.8" {
			t.Fatalf("expected lookup for 8.8.8.8, got %s", got)
		}
		if countryCode != "US" {
			t.Fatalf("expected resolved country US, got %q", countryCode)
		}
		return ipmeta.Metadata{CountryCode: countryCode, City: "Mountain View", ASN: 15169}
	})

	if lookups != 1 {
		t.Fatalf("expected one metadata lookup, got %d", lookups)
	}
	if metadata.CountryCode != "US" || metadata.City != "Mountain View" || metadata.ASN != 15169 {
		t.Fatalf("unexpected metadata: %+v", metadata)
	}
}

func TestIngestCORSPreflightAddsCachingHeaders(t *testing.T) {
	handler := WithBrowserCORS(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	req := httptest.NewRequest(http.MethodOptions, "/ingest", nil)
	req.Header.Set("Origin", "https://app.example")
	req.Header.Set("Access-Control-Request-Method", http.MethodPost)
	req.Header.Set("Access-Control-Request-Headers", "content-type")

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected status %d, got %d", http.StatusNoContent, rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example" {
		t.Fatalf("expected echoed origin, got %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("expected credentials header, got %q", got)
	}
	if got := rec.Header().Get("Access-Control-Max-Age"); got != "86400" {
		t.Fatalf("expected max age header, got %q", got)
	}
	if got := rec.Header().Values("Vary"); len(got) == 0 {
		t.Fatal("expected vary header to be set")
	}
}

func TestIngestCORSActualRequestEchoesOrigin(t *testing.T) {
	handler := WithBrowserCORS(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))

	req := httptest.NewRequest(http.MethodPost, "/ingest", nil)
	req.Header.Set("Origin", "https://app.example")

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected status %d, got %d", http.StatusAccepted, rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example" {
		t.Fatalf("expected echoed origin, got %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("expected credentials header, got %q", got)
	}
}

func TestBrowserPageviewPaidClickPersistsAfterQueue(t *testing.T) {
	producer := &capturingProducer{}
	h, cleanup := setupIngestHandler(t, func(ctx *shared.Context) {
		ctx.Producer = producer
	})
	defer cleanup()
	mux := http.NewServeMux()
	Register(mux, h.ctx)

	ctx := t.Context()
	site, err := h.ctx.Store.FindSiteByDomain(ctx, "example.com")
	if err != nil || site == nil {
		t.Fatalf("find site: %v", err)
	}
	for _, tc := range []struct {
		name       string
		field      string
		want       *bool
		wantStatus int
	}{
		{name: "true", field: `,"pc":true`, want: new(true), wantStatus: http.StatusAccepted},
		{name: "false", field: `,"pc":false`, want: new(false), wantStatus: http.StatusAccepted},
		{name: "null", field: `,"pc":null`, wantStatus: http.StatusAccepted},
		{name: "omitted", wantStatus: http.StatusAccepted},
		{name: "string is invalid", field: `,"pc":"true"`, wantStatus: http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sessionID, pageID := uuid.New(), uuid.New()
			count := producer.messageCount("hits")
			body := `{"path":"/landing?gclid=landing-secret#fragment","referrer":"https://external.example/a?fbclid=referrer-secret#fragment","u_med":"email","session_id":"` +
				sessionID.String() + `","page_id":"` + pageID.String() + `"` + tc.field + `}`
			req := httptest.NewRequest(http.MethodPost, "/ingest", strings.NewReader(body))
			req.Header.Set("Origin", "https://example.com")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			messages := producer.messagesForTopic("hits")
			if rec.Code != http.StatusAccepted {
				if len(messages) != count {
					t.Fatal("invalid input published a hit")
				}
				return
			}
			if len(messages) != count+1 {
				t.Fatalf("published %d hits, want one", len(messages)-count)
			}
			if got := bytes.Contains(messages[count], []byte(`"paid_click":`)); got != (tc.want != nil) {
				t.Fatalf("queued paid_click presence = %t, want %t", got, tc.want != nil)
			}
			var hit api.Hit
			if err := json.Unmarshal(messages[count], &hit); err != nil {
				t.Fatalf("decode queued hit: %v", err)
			}
			if hit.Path != "/landing" || stringValue(hit.Referrer) != "https://external.example/a" || stringValue(hit.UTMMedium) != "email" {
				t.Fatalf("queued hit path or attribution differs: %+v", hit)
			}
			created, err := h.ctx.Store.CreateHitsBulkIdempotent(t.Context(), []*api.Hit{&hit})
			if err != nil || len(created) != 1 {
				t.Fatalf("persist queued hit: %d created, %v", len(created), err)
			}
			result, err := h.ctx.Store.GetHits(t.Context(), api.HitQueryParams{
				SiteID: site.ID,
				Start:  hit.Timestamp.Add(-time.Minute),
				End:    hit.Timestamp.Add(time.Minute),
				Limit:  count + 1,
			})
			if err != nil {
				t.Fatalf("get persisted hit: %v", err)
			}
			for _, stored := range result.Data {
				if stored.PageID != pageID {
					continue
				}
				if got := stored.PaidClick; (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
					t.Fatalf("paid_click = %v, want %v", got, tc.want)
				}
				return
			}
			t.Fatal("persisted hit missing")
		})
	}
}

func TestRegisteredBrowserIngestDropsSpeculativeRequests(t *testing.T) {
	producer := &capturingProducer{}
	h, cleanup := setupIngestHandler(t, func(ctx *shared.Context) {
		ctx.Producer = producer
	})
	defer cleanup()

	mux := http.NewServeMux()
	Register(mux, h.ctx)

	headers := []struct {
		name  string
		value string
	}{
		{name: "Sec-Purpose", value: "prefetch"},
		{name: "Sec-Purpose", value: "prefetch;prerender"},
		{name: "Sec-Purpose", value: "PRERENDER"},
		{name: "Purpose", value: "PREFETCH"},
	}
	paths := []string{"/ingest", "/ingest/event", "/ingest/web-vitals"}

	for _, header := range headers {
		for _, path := range paths {
			t.Run(header.name+"_"+header.value+"_"+path, func(t *testing.T) {
				payload := map[string]any{}
				switch path {
				case "/ingest":
					payload = map[string]any{
						"path":       "/speculative",
						"session_id": uuid.New(),
						"page_id":    uuid.New(),
					}
				case "/ingest/event":
					payload = map[string]any{
						"n":    "speculative_event",
						"p":    map[string]any{"plan": "pro"},
						"sid":  uuid.New(),
						"path": "/speculative",
					}
				case "/ingest/web-vitals":
					payload = map[string]any{
						"n":   "LCP",
						"v":   1200,
						"p":   "/speculative",
						"sid": uuid.New(),
						"pid": uuid.New(),
					}
				}
				body, err := json.Marshal(payload)
				if err != nil {
					t.Fatalf("marshal payload: %v", err)
				}
				req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
				req.Header.Set("Origin", "https://example.com")
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set(header.name, header.value)
				rec := httptest.NewRecorder()

				mux.ServeHTTP(rec, req)

				if rec.Code != http.StatusAccepted {
					t.Fatalf("expected speculative ingest to return %d, got %d body=%s", http.StatusAccepted, rec.Code, rec.Body.String())
				}
				if rec.Body.Len() != 0 {
					t.Fatalf("expected empty response body, got %q", rec.Body.String())
				}
			})
		}
	}

	for _, topic := range []string{"hits", "events", "web_vitals"} {
		if got := producer.messageCount(topic); got != 0 {
			t.Fatalf("expected speculative requests to publish no %s messages, got %d", topic, got)
		}
	}
	if got := h.ctx.SystemCounters.Rejections.Load(); got != 0 {
		t.Fatalf("expected speculative requests not to count as rejections, got %d", got)
	}
	if got := h.ctx.SystemCounters.Spam.Load(); got != 0 {
		t.Fatalf("expected speculative requests not to count as spam, got %d", got)
	}
}

func TestSpeculativePurposeHeadersDoNotBypassServerIngestAuthentication(t *testing.T) {
	ctx := &shared.Context{
		Config:         &config.Config{},
		SystemCounters: &database.SystemCounter{},
	}
	mux := http.NewServeMux()
	Register(mux, ctx)

	req := httptest.NewRequest(http.MethodPost, "/api/ingest/server/pageview", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Purpose", "prefetch;prerender")
	rec := httptest.NewRecorder()

	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected server ingest authentication to remain in force, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestHandleIngestLeaderDropsBlockedReferrerBeforePublish(t *testing.T) {
	h, cleanup := setupIngestHandler(t, func(ctx *shared.Context) {
		filter := mustNewTestSpamFilter(t, blocking.SpamFeedData{
			ReferrerHostDenylist: []string{"buttons-for-website.example"},
		})
		ctx.SpamFilter = filter
	})
	defer cleanup()

	req := newIngestRequest(t, "https://example.com", "198.51.100.22:1234", map[string]any{
		"path":       "/docs",
		"referrer":   "https://www.buttons-for-website.example/landing",
		"session_id": uuid.New(),
		"page_id":    uuid.New(),
	})

	rec := httptest.NewRecorder()
	h.handleIngestLeader(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected status %d, got %d", http.StatusAccepted, rec.Code)
	}
	if got := h.ctx.SystemCounters.Spam.Load(); got != 1 {
		t.Fatalf("expected spam counter 1, got %d", got)
	}
}

func TestBrowserAutomationSignals(t *testing.T) {
	const chrome = "Mozilla/5.0 Chrome/130.0.0.0 Safari/537.36"
	for _, tc := range []struct {
		header, tracker, hints string
		drop                   bool
	}{
		{"Mozilla/5.0 HeadlessChrome/130.0", chrome, "", true},
		{chrome, "Mozilla/5.0 Chrome-Lighthouse", "", true},
		{chrome, chrome, `"Chromium";v="130", "HeadlessChrome";v="130"`, true},
		{chrome, chrome, "", false},
		{chrome, chrome + " Mobile GoogleApp/2.0", `"Chromium";v="130"`, false},
		{chrome, "MyPlaywrightApp/1.0 (https://example.org/Selenium)", "", false},
	} {
		h := handler{ctx: &shared.Context{SystemCounters: &database.SystemCounter{}}}
		req := httptest.NewRequest(http.MethodPost, "/ingest", nil)
		req.Header.Set("User-Agent", tc.header)
		req.Header.Set("Sec-Ch-Ua", tc.hints)
		rec := httptest.NewRecorder()
		allowed := h.allowBrowserTraffic(rec, req, uuid.Nil, database.ExcludedPageview, blocking.TrafficExclusionContext{UserAgent: tc.tracker})
		if allowed == tc.drop || (h.ctx.SystemCounters.Spam.Load() == 1) != tc.drop || (tc.drop && rec.Code != http.StatusAccepted) {
			t.Fatalf("automation check for %+v: allowed = %t, status = %d", tc, allowed, rec.Code)
		}
	}
}

func TestHandleIngestLeaderDropsPageSweepBeforePublish(t *testing.T) {
	producer := &capturingProducer{}
	h, cleanup := setupIngestHandler(t, func(ctx *shared.Context) {
		ctx.SpamFilter = blocking.NewSpamFilter("", testServerIngestLogger())
		ctx.Producer = producer
	})
	defer cleanup()

	// Rotate through 30 different browser sessions, each landing on three pages.
	for i := range 90 {
		req := newIngestRequest(t, "https://example.com", "8.8.8.8:1234", map[string]any{
			"path": fmt.Sprintf("/docs/%d", i), "referrer": "https://www.google.com/",
			"ua": fmt.Sprintf("Mozilla/5.0 Chrome/130.0.%d", i%30), "page_id": uuid.New(),
		})
		rec := httptest.NewRecorder()
		h.handleIngestLeader(rec, req)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("request %d: status %d", i, rec.Code)
		}
	}
	if queued, spam := producer.messageCount("hits"), h.ctx.SystemCounters.Spam.Load(); queued != 60 || spam != 30 {
		t.Fatalf("queued %d, dropped %d", queued, spam)
	}
}

func TestHandleIngestLeaderDropsBlockedNetworkBeforePublish(t *testing.T) {
	h, cleanup := setupIngestHandler(t, func(ctx *shared.Context) {
		filter := mustNewTestSpamFilter(t, blocking.SpamFeedData{
			NetworkDenylist: []string{"203.0.113.0/24"},
		})
		ctx.SpamFilter = filter
	})
	defer cleanup()

	req := newIngestRequest(t, "https://example.com", "203.0.113.42:1234", map[string]any{
		"path":       "/pricing",
		"session_id": uuid.New(),
		"page_id":    uuid.New(),
	})

	rec := httptest.NewRecorder()
	h.handleIngestLeader(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected status %d, got %d", http.StatusAccepted, rec.Code)
	}
	if got := h.ctx.SystemCounters.Spam.Load(); got != 1 {
		t.Fatalf("expected spam counter 1, got %d", got)
	}
}

func TestHandleIngestLeaderDropsCountryExclusionBeforePublish(t *testing.T) {
	producer := &capturingProducer{}
	h, cleanup := setupIngestHandler(t, func(ctx *shared.Context) {
		ctx.Producer = producer
		if _, err := ctx.Store.CreateInstanceCountryExclusion(context.Background(), "US", "United States", uuid.Nil); err != nil {
			t.Fatalf("CreateInstanceCountryExclusion: %v", err)
		}
		filter := blocking.NewIPFilter(ctx.Store, testServerIngestLogger())
		if err := filter.Refresh(context.Background()); err != nil {
			t.Fatalf("Refresh IP filter: %v", err)
		}
		ctx.IPFilter = filter
	})
	defer cleanup()

	req := newIngestRequest(t, "https://example.com", "8.8.8.8:1234", map[string]any{
		"path":       "/blocked-country",
		"session_id": uuid.New(),
		"page_id":    uuid.New(),
	})

	rec := httptest.NewRecorder()
	h.handleIngestLeader(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected status %d, got %d", http.StatusAccepted, rec.Code)
	}
	if got := producer.messageCount("hits"); got != 0 {
		t.Fatalf("expected country exclusion to publish no hits, got %d", got)
	}
	if got := h.ctx.SystemCounters.Rejections.Load(); got != 1 {
		t.Fatalf("expected rejection counter 1, got %d", got)
	}
}

func TestPageviewPathExclusionsMinimizeOnlyInternalReferrers(t *testing.T) {
	producer := &capturingProducer{}
	store, ctx, owner, site, token := setupServerIngestTestEnv(t, auth.SiteOwner, func(ctx *shared.Context) {
		ctx.Producer = producer
	})
	if _, err := store.CreateSiteTrafficExclusion(t.Context(), site, database.TrafficExclusionValues{Type: "path", Path: "/admin"}, owner); err != nil {
		t.Fatal(err)
	}
	ctx.IPFilter = blocking.NewIPFilter(store, testServerIngestLogger())
	if err := ctx.IPFilter.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	Register(mux, ctx)
	for _, tc := range []struct {
		name, referrer, want string
		server               bool
		status               int
	}{
		{"same host", "https://example.com/admin?sort=asc#list", "https://example.com", false, 200},
		{"alias", "https://www.example.com/admin//users/../", "https://www.example.com", false, 404},
		{"scheme relative", "//www.example.com:8080/admin/post", "//www.example.com:8080", false, 200},
		{"bare host", "example.com:8080/admin/post", "example.com:8080", false, 200},
		{"relative", "/admin/post", "", false, 200},
		{"sibling", "https://example.com/administrator?q=1", "https://example.com/administrator", false, 200},
		{"case sensitive", "https://example.com/Admin/start", "https://example.com/Admin/start", false, 200},
		{"external", "https://example.com.other.test/admin/post", "https://example.com.other.test/admin/post", false, 200},
		{"different site", "https://news.example.com/admin", "https://news.example.com/admin", false, 200},
		{"missing", "", "", false, 200},
		{"invalid", "https://example.com/%zz", "", false, 200},
		{"server", "http://example.com/admin/one?q=2", "http://example.com", true, 200},
		{"server error", "https://WWW.Example.com:8443/admin/one", "https://www.example.com:8443", true, 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var req *http.Request
			if tc.server {
				body, err := json.Marshal(map[string]any{
					"url": "https://www.example.com/public", "status_code": tc.status, "referrer": tc.referrer,
					"timestamp": time.Now().UTC().Format(time.RFC3339), "visitor_ip": "192.0.2.42", "user_agent": "ExampleBrowser",
				})
				if err != nil {
					t.Fatal(err)
				}
				req = httptest.NewRequest(http.MethodPost, "/api/ingest/server/pageview", bytes.NewReader(body))
				req.Header.Set("X-API-Key", token)
			} else {
				payload := map[string]any{"path": "/public", "sc": tc.status, "page_id": uuid.New(), "u_src": "newsletter"}
				if tc.referrer != "" {
					payload["referrer"] = tc.referrer
				}
				req = newIngestRequest(t, "https://www.example.com", "192.0.2.42:1200", payload)
			}
			before := producer.messageCount("hits")
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			hits := producer.messagesForTopic("hits")
			if w.Code != http.StatusAccepted || len(hits) != before+1 {
				t.Fatalf("allowed destination status %d, published %d hits", w.Code, len(hits)-before)
			}
			var hit api.Hit
			if err := json.Unmarshal(hits[before], &hit); err != nil {
				t.Fatal(err)
			}
			if hit.Path != "/public" || hit.SiteID != site || hit.StatusCode == nil || *hit.StatusCode != tc.status ||
				stringValue(hit.Referrer) != tc.want || (hit.Referrer == nil) != (tc.want == "") {
				t.Fatalf("unexpected queued page or referrer: %q %q", hit.Path, stringValue(hit.Referrer))
			}
			if !tc.server && stringValue(hit.UTMSource) != "newsletter" {
				t.Fatal("lost campaign attribution")
			}
			if tc.server && tc.status == 404 {
				if err := store.CreateHit(t.Context(), &hit); err != nil {
					t.Fatal(err)
				}
				params := api.AnalyticsParams{SiteID: site, Start: hit.Timestamp.Add(-time.Minute), End: hit.Timestamp.Add(time.Minute)}
				report, err := store.GetBrokenLinks(t.Context(), params, api.BrokenLinkFilters{Path: "/public", SourceKind: "internal"}, 10, 0)
				if err != nil || len(report.Items) != 1 || len(report.Items[0].Sources) != 1 || report.Items[0].Sources[0].Page != "www.example.com:8443" {
					t.Fatalf("expected an internal host without a source page: %+v, %v", report, err)
				}
			}
		})
	}
}

func TestBrowserIngestContextExclusionsDropPageviewsEventsAndWebVitals(t *testing.T) {
	producer := &capturingProducer{}
	h, cleanup := setupIngestHandler(t, func(ctx *shared.Context) {
		ctx.Producer = producer
		site, err := ctx.Store.FindSiteByDomain(context.Background(), "example.com")
		if err != nil || site == nil {
			t.Fatalf("find ingest site: site=%v err=%v", site, err)
		}
		if _, err := ctx.Store.CreateSiteTrafficExclusion(context.Background(), site.ID, database.TrafficExclusionValues{Type: "path", Path: "/blocked-path"}, uuid.Nil); err != nil {
			t.Fatalf("create path exclusion: %v", err)
		}
		if _, err := ctx.Store.CreateSiteTrafficExclusion(context.Background(), site.ID, database.TrafficExclusionValues{Type: "user_agent", UserAgent: "blocked-agent"}, uuid.Nil); err != nil {
			t.Fatalf("create user-agent exclusion: %v", err)
		}
		filter := blocking.NewIPFilter(ctx.Store, testServerIngestLogger())
		if err := filter.Refresh(context.Background()); err != nil {
			t.Fatalf("refresh traffic exclusions: %v", err)
		}
		ctx.IPFilter = filter
	})
	defer cleanup()

	pageReq := newIngestRequest(t, "https://example.com", "198.51.100.22:1234", map[string]any{
		"path":       "/blocked-path?query=ignored",
		"ua":         "Mozilla/5.0",
		"session_id": uuid.New(),
		"page_id":    uuid.New(),
	})
	pageRec := httptest.NewRecorder()
	h.handleIngestLeader(pageRec, pageReq)
	if pageRec.Code != http.StatusAccepted || producer.messageCount("hits") != 0 {
		t.Fatalf("expected path-blocked pageview to be accepted without publish, status=%d messages=%d", pageRec.Code, producer.messageCount("hits"))
	}

	eventReq := newIngestEventRequest(t, "https://example.com", "198.51.100.23:1234", map[string]any{
		"n":    "signup",
		"p":    map[string]any{"plan": "pro"},
		"sid":  uuid.New(),
		"path": "/allowed",
		"ua":   "Mozilla BLOCKED-AGENT/1.0",
	})
	eventRec := httptest.NewRecorder()
	h.handleIngestEventLeader(eventRec, eventReq)
	if eventRec.Code != http.StatusAccepted || producer.messageCount("events") != 0 {
		t.Fatalf("expected user-agent-blocked event to be accepted without publish, status=%d messages=%d", eventRec.Code, producer.messageCount("events"))
	}

	vitalReq := newIngestWebVitalsRequest(t, "https://example.com", "198.51.100.24:1234", map[string]any{
		"n":   "LCP",
		"v":   1800,
		"p":   "/allowed",
		"sid": uuid.New(),
		"pid": uuid.New(),
	})
	vitalReq.Header.Set("User-Agent", "Older Tracker Blocked-Agent/1.0")
	vitalRec := httptest.NewRecorder()
	h.handleIngestWebVitalsLeader(vitalRec, vitalReq)
	if vitalRec.Code != http.StatusAccepted || producer.messageCount("web_vitals") != 0 {
		t.Fatalf("expected header-fallback user-agent-blocked vital to be accepted without publish, status=%d messages=%d", vitalRec.Code, producer.messageCount("web_vitals"))
	}
}

func TestHandleIngestLeaderCountsUnknownSiteRejection(t *testing.T) {
	h, cleanup := setupIngestHandler(t, nil)
	defer cleanup()

	req := newIngestRequest(t, "https://unknown.example", "198.51.100.22:1234", map[string]any{
		"path":       "/docs",
		"session_id": uuid.New(),
		"page_id":    uuid.New(),
	})

	rec := httptest.NewRecorder()
	h.handleIngestLeader(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected status %d, got %d", http.StatusAccepted, rec.Code)
	}
	if got := h.ctx.SystemCounters.Rejections.Load(); got != 1 {
		t.Fatalf("expected rejection counter 1, got %d", got)
	}
}

func TestHandleIngestLeaderCountsBadBodyRejection(t *testing.T) {
	h, cleanup := setupIngestHandler(t, nil)
	defer cleanup()

	req := httptest.NewRequest(http.MethodPost, "/ingest", bytes.NewBufferString("{"))
	req.Header.Set("Origin", "https://example.com")
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "198.51.100.22:1234"

	rec := httptest.NewRecorder()
	h.handleIngestLeader(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d", http.StatusBadRequest, rec.Code)
	}
	if got := h.ctx.SystemCounters.Rejections.Load(); got != 1 {
		t.Fatalf("expected rejection counter 1, got %d", got)
	}
}

func TestHandleIngestLeaderDropsCrossTeamCustomTrackingHost(t *testing.T) {
	producer := &capturingProducer{}
	h, cleanup := setupIngestHandler(t, func(ctx *shared.Context) {
		ctx.Producer = producer
		ownerID, err := ctx.Store.CreateUser(context.Background(), "cross-team-track@example.com", "hashed_secret")
		if err != nil {
			t.Fatalf("create other team owner: %v", err)
		}
		otherTeam, err := ctx.Store.CreateTenant(context.Background(), ownerID, "Cross Team Tracking", "")
		if err != nil {
			t.Fatalf("create other team: %v", err)
		}
		createActiveIngestTrackingDomainForTeam(t, ctx.Store, otherTeam.ID, "track.example.net")
	})
	defer cleanup()

	req := newIngestRequest(t, "https://example.com", "198.51.100.22:1234", map[string]any{
		"path":       "/docs",
		"session_id": uuid.New(),
		"page_id":    uuid.New(),
	})
	req.Host = "track.example.net"

	rec := httptest.NewRecorder()
	h.handleIngestLeader(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected status %d, got %d", http.StatusAccepted, rec.Code)
	}
	if got := producer.messageCount("hits"); got != 0 {
		t.Fatalf("expected cross-team custom tracking host to publish no hits, got %d", got)
	}
	if got := h.ctx.SystemCounters.Rejections.Load(); got != 1 {
		t.Fatalf("expected rejection counter 1, got %d", got)
	}

	leaderConf, err := config.LoadArgs(nil, []string{"--trusted-proxies=127.0.0.1/32"}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	h.ctx.Config = leaderConf
	if _, err := h.ctx.Store.CreateInstanceCountryExclusion(t.Context(), "US", "United States", uuid.Nil); err != nil {
		t.Fatal(err)
	}
	h.ctx.IPFilter = blocking.NewIPFilter(h.ctx.Store, testServerIngestLogger())
	if err := h.ctx.IPFilter.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	limiter := shared.NewIPRateLimiter(0, 1)
	defer limiter.Stop()
	leader := httptest.NewServer(h.ctx.WithRateLimit(limiter, h.handleIngestLeader))
	defer leader.Close()
	addr := leader.Listener.Addr().String()
	conf, err := config.LoadArgs(nil, []string{"--trusted-proxies=10.0.0.1/32", "--http-addr=" + addr}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	follower := &handler{ctx: &shared.Context{Config: conf, Cluster: testClusterState{leaderAddr: addr}}}
	for _, tc := range []struct {
		ip, host     string
		status, hits int
	}{
		{"198.51.100.1", "track.example.net:443", 202, 0},
		{"8.8.8.8", "app.example.net", 202, 0},
		{"8.8.8.8", "app.example.net", 429, 0},
		{"198.51.100.2", "app.example.net,track.example.net", 400, 0},
		{"198.51.100.2", "app.example.net", 202, 1},
	} {
		r := newIngestRequest(t, "https://example.com", "10.0.0.1:80", map[string]any{"path": "/docs", "session_id": uuid.New(), "page_id": uuid.New()})
		r.Host = "internal"
		r.Header.Set("X-Forwarded-Host", tc.host)
		r.Header.Set("X-Forwarded-For", "192.0.2.1, "+tc.ip)
		r.Header.Set("CF-Connecting-IP", "192.0.2.2")
		r.Header.Set("Cf-Ipcountry", "DE")
		out := httptest.NewRecorder()
		follower.handleIngestFollower(out, r)
		if out.Code != tc.status || producer.messageCount("hits") != tc.hits {
			t.Fatalf("%+v: got %d, %d hits: %s", tc, out.Code, producer.messageCount("hits"), out.Body)
		}
	}
}

func TestHandleIngestLeaderAllowsAnyActiveTeamCustomTrackingHost(t *testing.T) {
	producer := &capturingProducer{}
	h, cleanup := setupIngestHandler(t, func(ctx *shared.Context) {
		ctx.Producer = producer
		createActiveIngestTrackingDomain(t, ctx.Store, "track.example.net")
		createActiveIngestTrackingDomain(t, ctx.Store, "metrics.example.net")
	})
	defer cleanup()

	req := newIngestRequest(t, "https://example.com", "198.51.100.22:1234", map[string]any{
		"path":       "/docs",
		"session_id": uuid.New(),
		"page_id":    uuid.New(),
	})
	req.Host = "metrics.example.net"

	rec := httptest.NewRecorder()
	h.handleIngestLeader(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusAccepted, rec.Code, rec.Body.String())
	}
	if got := producer.messageCount("hits"); got != 1 {
		t.Fatalf("expected team custom tracking host to publish 1 hit, got %d", got)
	}
	if got := h.ctx.SystemCounters.Rejections.Load(); got != 0 {
		t.Fatalf("expected rejection counter 0, got %d", got)
	}
}

func TestHandleIngestLeaderAllowsInstanceHostWhenTeamCustomTrackingDomainsExist(t *testing.T) {
	producer := &capturingProducer{}
	h, cleanup := setupIngestHandler(t, func(ctx *shared.Context) {
		ctx.Producer = producer
		createActiveIngestTrackingDomain(t, ctx.Store, "track.example.net")
	})
	defer cleanup()

	req := newIngestRequest(t, "https://example.com", "198.51.100.22:1234", map[string]any{
		"path":       "/docs",
		"session_id": uuid.New(),
		"page_id":    uuid.New(),
	})
	req.Host = "cloud.hitkeep.test"

	rec := httptest.NewRecorder()
	h.handleIngestLeader(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusAccepted, rec.Code, rec.Body.String())
	}
	if got := producer.messageCount("hits"); got != 1 {
		t.Fatalf("expected instance host to publish 1 hit, got %d", got)
	}
	if got := h.ctx.SystemCounters.Rejections.Load(); got != 0 {
		t.Fatalf("expected rejection counter 0, got %d", got)
	}
}

func TestHandleIngestLeaderAllowsSameSiteReferrerToContinueToPublish(t *testing.T) {
	producer, err := newTestProducer()
	if err != nil {
		t.Fatalf("create nsq producer: %v", err)
	}
	defer producer.Stop()

	h, cleanup := setupIngestHandler(t, func(ctx *shared.Context) {
		filter := mustNewTestSpamFilter(t, blocking.SpamFeedData{
			ReferrerHostDenylist: []string{"example.com"},
		})
		ctx.SpamFilter = filter
		ctx.Producer = producer
	})
	defer cleanup()

	req := newIngestRequest(t, "https://www.example.com", "198.51.100.33:1234", map[string]any{
		"path":       "/docs/start",
		"referrer":   "https://www.example.com/blog/post",
		"session_id": uuid.New(),
		"page_id":    uuid.New(),
	})

	rec := httptest.NewRecorder()
	h.handleIngestLeader(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected publish attempt to fail with status %d, got %d", http.StatusInternalServerError, rec.Code)
	}
}

func TestHandleIngestEventLeaderDropsBlockedReferrerBeforePublish(t *testing.T) {
	h, cleanup := setupIngestHandler(t, func(ctx *shared.Context) {
		filter := mustNewTestSpamFilter(t, blocking.SpamFeedData{
			ReferrerHostDenylist: []string{"buttons-for-website.example"},
		})
		ctx.SpamFilter = filter
	})
	defer cleanup()

	req := newIngestEventRequest(t, "https://example.com", "198.51.100.22:1234", map[string]any{
		"n":   "signup",
		"p":   map[string]any{"plan": "pro"},
		"r":   "https://www.buttons-for-website.example/landing",
		"sid": uuid.New(),
	})

	rec := httptest.NewRecorder()
	h.handleIngestEventLeader(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected status %d, got %d", http.StatusAccepted, rec.Code)
	}
	if got := h.ctx.SystemCounters.Spam.Load(); got != 1 {
		t.Fatalf("expected spam counter 1, got %d", got)
	}
	if got := h.ctx.SystemCounters.Rejections.Load(); got != 0 {
		t.Fatalf("expected rejection counter 0, got %d", got)
	}
}

func TestHandleIngestEventLeaderCountsUnknownSiteRejection(t *testing.T) {
	h, cleanup := setupIngestHandler(t, nil)
	defer cleanup()

	req := newIngestEventRequest(t, "https://unknown.example", "198.51.100.22:1234", map[string]any{
		"n":   "signup",
		"sid": uuid.New(),
	})

	rec := httptest.NewRecorder()
	h.handleIngestEventLeader(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected status %d, got %d", http.StatusAccepted, rec.Code)
	}
	if got := h.ctx.SystemCounters.Rejections.Load(); got != 1 {
		t.Fatalf("expected rejection counter 1, got %d", got)
	}
}

func TestHandleIngestEventLeaderAllowsSameSiteReferrerToContinueToPublish(t *testing.T) {
	producer, err := newTestProducer()
	if err != nil {
		t.Fatalf("create nsq producer: %v", err)
	}
	defer producer.Stop()

	h, cleanup := setupIngestHandler(t, func(ctx *shared.Context) {
		filter := mustNewTestSpamFilter(t, blocking.SpamFeedData{
			ReferrerHostDenylist: []string{"example.com"},
		})
		ctx.SpamFilter = filter
		ctx.Producer = producer
	})
	defer cleanup()

	req := newIngestEventRequest(t, "https://www.example.com", "198.51.100.33:1234", map[string]any{
		"n":   "signup",
		"p":   map[string]any{"plan": "pro"},
		"r":   "https://www.example.com/blog/post",
		"sid": uuid.New(),
	})

	rec := httptest.NewRecorder()
	h.handleIngestEventLeader(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected publish attempt to fail with status %d, got %d", http.StatusInternalServerError, rec.Code)
	}
}

func TestHandleIngestWebVitalsLeaderPublishesSanitizedCanonicalPayload(t *testing.T) {
	producer := &capturingProducer{}
	h, cleanup := setupIngestHandler(t, func(ctx *shared.Context) {
		ctx.Producer = producer
	})
	defer cleanup()

	sessionID := uuid.New()
	pageID := uuid.New()
	req := newIngestWebVitalsRequest(t, "https://www.example.com", "198.51.100.22:1234", map[string]any{
		"n":      "LCP",
		"v":      2600,
		"p":      "/pricing?plan=pro#cta",
		"nt":     "navigate",
		"mid":    "  v5-1234567890-1234567890123  ",
		"rating": "poor",
		"sid":    sessionID,
		"pid":    pageID,
		"tsrc":   "browser",
		"tv":     "dev",
	})

	rec := httptest.NewRecorder()
	h.handleIngestWebVitalsLeader(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusAccepted, rec.Code, rec.Body.String())
	}

	msg := producer.onlyMessage(t, "web_vitals")
	var got api.WebVital
	if err := json.Unmarshal(msg, &got); err != nil {
		t.Fatalf("unmarshal web vital: %v", err)
	}
	if got.Metric != api.WebVitalLCP {
		t.Fatalf("expected metric LCP, got %q", got.Metric)
	}
	if got.Value != 2600 {
		t.Fatalf("expected value 2600, got %f", got.Value)
	}
	if got.Rating != "" {
		t.Fatalf("expected rating to be derived by storage, got %q", got.Rating)
	}
	if got.MetricID != "v5-1234567890-1234567890123" {
		t.Fatalf("expected trimmed metric id, got %q", got.MetricID)
	}
	if got.Path != "/pricing" {
		t.Fatalf("expected sanitized path /pricing, got %q", got.Path)
	}
	if got.NavigationType == nil || *got.NavigationType != "navigate" {
		t.Fatalf("expected navigation type navigate, got %v", got.NavigationType)
	}
	if got.SessionID != sessionID || got.PageID != pageID {
		t.Fatalf("expected forwarded IDs %s/%s, got %s/%s", sessionID, pageID, got.SessionID, got.PageID)
	}
}

func TestHandleIngestWebVitalsLeaderCountsUnknownSiteRejection(t *testing.T) {
	h, cleanup := setupIngestHandler(t, nil)
	defer cleanup()

	req := newIngestWebVitalsRequest(t, "https://unknown.example", "198.51.100.22:1234", map[string]any{
		"n":   "CLS",
		"v":   0.08,
		"p":   "/docs",
		"sid": uuid.New(),
		"pid": uuid.New(),
	})

	rec := httptest.NewRecorder()
	h.handleIngestWebVitalsLeader(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected status %d, got %d", http.StatusAccepted, rec.Code)
	}
	if got := h.ctx.SystemCounters.Rejections.Load(); got != 1 {
		t.Fatalf("expected rejection counter 1, got %d", got)
	}
}

func TestHandleIngestWebVitalsLeaderRejectsInvalidMetricOrValue(t *testing.T) {
	h, cleanup := setupIngestHandler(t, func(ctx *shared.Context) {
		ctx.Producer = &capturingProducer{}
	})
	defer cleanup()

	req := newIngestWebVitalsRequest(t, "https://example.com", "198.51.100.22:1234", map[string]any{
		"n":   "FID",
		"v":   -1,
		"p":   "/docs",
		"sid": uuid.New(),
		"pid": uuid.New(),
	})

	rec := httptest.NewRecorder()
	h.handleIngestWebVitalsLeader(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d", http.StatusBadRequest, rec.Code)
	}
	if got := h.ctx.SystemCounters.Rejections.Load(); got != 1 {
		t.Fatalf("expected rejection counter 1, got %d", got)
	}
}

func TestTrimWebVitalMetricIDCapsCompactPayloadField(t *testing.T) {
	got := trimWebVitalMetricID("  " + strings.Repeat("a", 140) + "  ")
	if len(got) != 128 {
		t.Fatalf("expected metric id capped to 128 bytes, got %d", len(got))
	}
	if got != strings.Repeat("a", 128) {
		t.Fatalf("expected trimmed and capped metric id, got %q", got)
	}
}

func TestHandleIngestWebVitalsLeaderDropsBlockedNetworkBeforePublish(t *testing.T) {
	producer := &capturingProducer{}
	h, cleanup := setupIngestHandler(t, func(ctx *shared.Context) {
		ctx.Producer = producer
		filter := mustNewTestSpamFilter(t, blocking.SpamFeedData{
			NetworkDenylist: []string{"203.0.113.0/24"},
		})
		ctx.SpamFilter = filter
	})
	defer cleanup()

	req := newIngestWebVitalsRequest(t, "https://example.com", "203.0.113.42:1234", map[string]any{
		"n":   "INP",
		"v":   220,
		"p":   "/checkout",
		"sid": uuid.New(),
		"pid": uuid.New(),
	})

	rec := httptest.NewRecorder()
	h.handleIngestWebVitalsLeader(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected status %d, got %d", http.StatusAccepted, rec.Code)
	}
	if got := h.ctx.SystemCounters.Spam.Load(); got != 1 {
		t.Fatalf("expected spam counter 1, got %d", got)
	}
	if got := producer.messageCount("web_vitals"); got != 0 {
		t.Fatalf("expected no web vitals to publish, got %d", got)
	}
}

func TestHandleIngestWebVitalsLeaderDropsCountryExclusionBeforePublish(t *testing.T) {
	producer := &capturingProducer{}
	h, cleanup := setupIngestHandler(t, func(ctx *shared.Context) {
		ctx.Producer = producer
		if _, err := ctx.Store.CreateInstanceCountryExclusion(context.Background(), "US", "United States", uuid.Nil); err != nil {
			t.Fatalf("CreateInstanceCountryExclusion: %v", err)
		}
		filter := blocking.NewIPFilter(ctx.Store, testServerIngestLogger())
		if err := filter.Refresh(context.Background()); err != nil {
			t.Fatalf("Refresh IP filter: %v", err)
		}
		ctx.IPFilter = filter
	})
	defer cleanup()

	req := newIngestWebVitalsRequest(t, "https://example.com", "8.8.8.8:1234", map[string]any{
		"n":   "LCP",
		"v":   1800,
		"p":   "/docs",
		"sid": uuid.New(),
		"pid": uuid.New(),
	})

	rec := httptest.NewRecorder()
	h.handleIngestWebVitalsLeader(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected status %d, got %d", http.StatusAccepted, rec.Code)
	}
	if got := producer.messageCount("web_vitals"); got != 0 {
		t.Fatalf("expected country exclusion to publish no web vitals, got %d", got)
	}
}

func TestHandleIngestWebVitalsFollowerForwardsToLeader(t *testing.T) {
	leader := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ingest/web-vitals" {
			t.Fatalf("expected forwarded path /ingest/web-vitals, got %q", r.URL.Path)
		}
		if got := r.Header.Get("Origin"); got != "https://example.com" {
			t.Fatalf("expected forwarded origin, got %q", got)
		}
		if r.Header.Get("Authorization") != "Bearer test" || r.Header.Get("X-HitKeep-Visitor-IP") != "8.8.8.8" {
			t.Error("lost authorized visitor headers")
		}
		if xff := r.Header.Values("X-Forwarded-For"); len(xff) != 1 || xff[0] != "192.0.2.1" {
			t.Errorf("unexpected forwarded chain: %v", xff)
		}
		for _, name := range []string{"Forwarded", "X-Forwarded-Proto", "X-Real-IP", "CF-Connecting-IP", "Fastly-Client-IP", "CloudFront-Viewer-Address"} {
			if r.Header.Get(name) != "" {
				t.Errorf("forwarded %s", name)
			}
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer leader.Close()

	ctx := &shared.Context{
		Cluster:        testClusterState{leader: false, leaderAddr: leader.Listener.Addr().String()},
		Config:         &config.Config{HTTPAddr: leader.Listener.Addr().String()},
		SystemCounters: &database.SystemCounter{},
	}

	mux := http.NewServeMux()
	Register(mux, ctx)

	payload, _ := json.Marshal(map[string]any{
		"n":   "TTFB",
		"v":   900,
		"p":   "/docs",
		"sid": uuid.New(),
		"pid": uuid.New(),
	})
	req := httptest.NewRequest(http.MethodPost, "/ingest/web-vitals", bytes.NewReader(payload))
	req.RemoteAddr = "192.0.2.1:443"
	req.Header.Set("Authorization", "Bearer test")
	req.Header.Set("X-HitKeep-Visitor-IP", "8.8.8.8")
	for _, name := range []string{"X-Forwarded-For", "Forwarded", "X-Forwarded-Proto", "X-Real-IP", "CF-Connecting-IP", "Fastly-Client-IP", "CloudFront-Viewer-Address"} {
		req.Header.Set(name, "1.1.1.1")
	}
	req.Header.Set("Origin", "https://example.com")
	req.Header.Set("Content-Type", "application/json")

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected follower to forward and return %d, got %d body=%s", http.StatusAccepted, rec.Code, rec.Body.String())
	}
}

func TestHandleServerPageviewIngestPublishesCanonicalTimestamp(t *testing.T) {
	producer := &capturingProducer{}
	_, ctx, _, siteID, token := setupServerIngestTestEnv(t, auth.SiteOwner, func(ctx *shared.Context) {
		ctx.Producer = producer
	})

	mux := http.NewServeMux()
	Register(mux, ctx)

	canonical := time.Date(2026, 4, 3, 12, 30, 45, 0, time.UTC)
	sessionID := uuid.New()
	pageID := uuid.New()
	body := map[string]any{
		"url":        "https://www.example.com/docs/start?utm_source=newsletter&utm_medium=email&utm_campaign=spring&utm_term=analytics&utm_content=hero#intro",
		"timestamp":  canonical.Format(time.RFC3339),
		"visitor_ip": "198.51.100.22",
		"user_agent": "Mozilla/5.0 server-side replay",
		"session_id": sessionID,
		"page_id":    pageID,
		"utm_source": "ignored-request-field",
	}
	payload, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/ingest/server/pageview", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", token)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected %d, got %d body=%s", http.StatusAccepted, rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("expected empty response body, got %q", rec.Body.String())
	}

	msg := producer.onlyMessage(t, "hits")
	var got api.Hit
	if err := json.Unmarshal(msg, &got); err != nil {
		t.Fatalf("unmarshal published hit: %v", err)
	}
	if got.SiteID != siteID {
		t.Fatalf("expected site_id %s, got %s", siteID, got.SiteID)
	}
	if !got.Timestamp.Equal(canonical) {
		t.Fatalf("expected timestamp %s, got %s", canonical, got.Timestamp)
	}
	if got.SessionID != sessionID {
		t.Fatalf("expected session_id %s, got %s", sessionID, got.SessionID)
	}
	if got.PageID != pageID {
		t.Fatalf("expected page_id %s, got %s", pageID, got.PageID)
	}
	if got.Path != "/docs/start?utm_source=newsletter&utm_medium=email&utm_campaign=spring&utm_term=analytics&utm_content=hero" {
		t.Fatalf("expected server path with query, got %q", got.Path)
	}
	if got.Hostname == nil || *got.Hostname != "example.com" {
		t.Fatalf("expected normalized hostname example.com, got %v", got.Hostname)
	}
	if got.UserAgent == nil || *got.UserAgent != "Mozilla/5.0 server-side replay" {
		t.Fatalf("expected stored user agent, got %v", got.UserAgent)
	}
	if got.UTMSource == nil || *got.UTMSource != "newsletter" {
		t.Fatalf("expected utm_source from url, got %v", got.UTMSource)
	}
	if got.UTMMedium == nil || *got.UTMMedium != "email" {
		t.Fatalf("expected utm_medium from url, got %v", got.UTMMedium)
	}
	if got.UTMCampaign == nil || *got.UTMCampaign != "spring" {
		t.Fatalf("expected utm_campaign from url, got %v", got.UTMCampaign)
	}
	if got.UTMTerm == nil || *got.UTMTerm != "analytics" {
		t.Fatalf("expected utm_term from url, got %v", got.UTMTerm)
	}
	if got.UTMContent == nil || *got.UTMContent != "hero" {
		t.Fatalf("expected utm_content from url, got %v", got.UTMContent)
	}
}

func TestHandleServerEventIngestPublishesCanonicalTimestamp(t *testing.T) {
	producer := &capturingProducer{}
	_, ctx, _, siteID, token := setupServerIngestTestEnv(t, auth.SiteOwner, func(ctx *shared.Context) {
		ctx.Producer = producer
	})

	mux := http.NewServeMux()
	Register(mux, ctx)

	canonical := time.Date(2026, 4, 4, 8, 15, 0, 0, time.UTC)
	sessionID := uuid.New()
	body := map[string]any{
		"url":        "https://www.example.com/pricing",
		"timestamp":  canonical.Format(time.RFC3339),
		"visitor_ip": "198.51.100.23",
		"user_agent": "Mozilla/5.0 server-side event",
		"name":       "signup_started",
		"properties": map[string]any{"plan": "pro"},
		"session_id": sessionID,
	}
	payload, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/ingest/server/event", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", token)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected %d, got %d body=%s", http.StatusAccepted, rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("expected empty response body, got %q", rec.Body.String())
	}

	msg := producer.onlyMessage(t, "events")
	var got api.Event
	if err := json.Unmarshal(msg, &got); err != nil {
		t.Fatalf("unmarshal published event: %v", err)
	}
	if got.SiteID != siteID {
		t.Fatalf("expected site_id %s, got %s", siteID, got.SiteID)
	}
	if got.SessionID != sessionID {
		t.Fatalf("expected session_id %s, got %s", sessionID, got.SessionID)
	}
	if !got.Timestamp.Equal(canonical) {
		t.Fatalf("expected timestamp %s, got %s", canonical, got.Timestamp)
	}
	if got.Name != "signup_started" {
		t.Fatalf("expected event name signup_started, got %q", got.Name)
	}
	if got.Properties["plan"] != "pro" {
		t.Fatalf("expected properties to include plan, got %+v", got.Properties)
	}
}

func TestTrustedServerIngestContextExclusionsDropPageviewsAndEvents(t *testing.T) {
	producer := &capturingProducer{}
	store, ctx, userID, siteID, token := setupServerIngestTestEnv(t, auth.SiteOwner, func(ctx *shared.Context) {
		ctx.Producer = producer
	})
	if _, err := store.CreateSiteTrafficExclusion(context.Background(), siteID, database.TrafficExclusionValues{Type: "path", Path: "/blocked-server"}, userID); err != nil {
		t.Fatalf("create server path exclusion: %v", err)
	}
	if _, err := store.CreateSiteTrafficExclusion(context.Background(), siteID, database.TrafficExclusionValues{Type: "user_agent", UserAgent: "server-blocked-agent"}, userID); err != nil {
		t.Fatalf("create server user-agent exclusion: %v", err)
	}
	filter := blocking.NewIPFilter(store, testServerIngestLogger())
	if err := filter.Refresh(context.Background()); err != nil {
		t.Fatalf("refresh traffic exclusions: %v", err)
	}
	ctx.IPFilter = filter
	mux := http.NewServeMux()
	Register(mux, ctx)

	requests := []struct {
		path string
		body map[string]any
	}{
		{
			path: "/api/ingest/server/pageview",
			body: map[string]any{
				"url": "https://example.com/blocked-server?query=ignored", "timestamp": "2026-04-03T12:30:45Z",
				"visitor_ip": "198.51.100.22", "user_agent": "Mozilla/5.0",
			},
		},
		{
			path: "/api/ingest/server/event",
			body: map[string]any{
				"url": "https://example.com/allowed", "timestamp": "2026-04-03T12:30:45Z",
				"visitor_ip": "198.51.100.23", "user_agent": "SERVER-BLOCKED-AGENT/2.0", "name": "signup",
			},
		},
	}
	for _, test := range requests {
		payload, _ := json.Marshal(test.body)
		req := httptest.NewRequest(http.MethodPost, test.path, bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Key", token)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("expected %s to return accepted, got %d: %s", test.path, rec.Code, rec.Body.String())
		}
	}
	if producer.messageCount("hits") != 0 || producer.messageCount("events") != 0 {
		t.Fatalf("expected trusted context exclusions to suppress publish, messages=%+v", producer.messages)
	}
}

func TestHandleServerIngestRequiresAPIClientManageDataForResolvedURL(t *testing.T) {
	_, ctx, _, _, token := setupServerIngestTestEnv(t, auth.SiteViewer, func(ctx *shared.Context) {
		ctx.Producer = &capturingProducer{}
	})

	mux := http.NewServeMux()
	Register(mux, ctx)

	body := map[string]any{
		"url":        "https://example.com/docs",
		"timestamp":  "2026-04-03T12:30:45Z",
		"visitor_ip": "198.51.100.22",
		"user_agent": "Mozilla/5.0",
	}
	payload, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/ingest/server/pageview", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", token)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected %d, got %d body=%s", http.StatusForbidden, rec.Code, rec.Body.String())
	}
}

func TestHandleServerIngestRequiresExplicitSiteGrantEvenForOwnerAPIClient(t *testing.T) {
	store, ctx, userID, _, _ := setupServerIngestTestEnv(t, auth.SiteOwner, func(ctx *shared.Context) {
		ctx.Producer = &capturingProducer{}
	})
	_, token, err := store.CreateAPIClient(context.Background(), userID, "Owner without site grant", "admin-only", auth.InstanceOwner, map[uuid.UUID]auth.SiteRole{}, nil)
	if err != nil {
		t.Fatalf("create owner api client without site grant: %v", err)
	}

	mux := http.NewServeMux()
	Register(mux, ctx)

	body := map[string]any{
		"url":        "https://example.com/docs",
		"timestamp":  "2026-04-03T12:30:45Z",
		"visitor_ip": "198.51.100.22",
		"user_agent": "Mozilla/5.0",
	}
	payload, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/ingest/server/pageview", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", token)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected %d, got %d body=%s", http.StatusForbidden, rec.Code, rec.Body.String())
	}
}

func TestHandleServerPageviewIngestDNTDropsWithoutStoring(t *testing.T) {
	producer := &capturingProducer{}
	_, ctx, _, _, token := setupServerIngestTestEnv(t, auth.SiteOwner, func(ctx *shared.Context) {
		ctx.Producer = producer
	})

	mux := http.NewServeMux()
	Register(mux, ctx)

	canonical := time.Date(2026, 4, 3, 12, 30, 45, 0, time.UTC)
	body := map[string]any{
		"url":        "https://example.com/private",
		"timestamp":  canonical.Format(time.RFC3339),
		"visitor_ip": "198.51.100.22",
		"user_agent": "Mozilla/5.0",
		"dnt":        true,
	}
	payload, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/ingest/server/pageview", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", token)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected %d, got %d body=%s", http.StatusAccepted, rec.Code, rec.Body.String())
	}
	if got := producer.messageCount("hits"); got != 0 {
		t.Fatalf("expected DNT request to publish no hits, got %d", got)
	}
}

func TestHandleServerPageviewIngestPublishesGeoNetworkMetadata(t *testing.T) {
	producer := &capturingProducer{}
	_, ctx, _, _, token := setupServerIngestTestEnv(t, auth.SiteOwner, func(ctx *shared.Context) {
		ctx.Producer = producer
	})

	mux := http.NewServeMux()
	Register(mux, ctx)

	body := map[string]any{
		"url":        "https://www.example.com/geo",
		"timestamp":  "2026-04-03T12:30:45Z",
		"visitor_ip": "8.8.8.8",
		"user_agent": "Mozilla/5.0 server-side replay",
	}
	payload, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/ingest/server/pageview", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", token)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected %d, got %d body=%s", http.StatusAccepted, rec.Code, rec.Body.String())
	}

	msg := producer.onlyMessage(t, "hits")
	var got api.Hit
	if err := json.Unmarshal(msg, &got); err != nil {
		t.Fatalf("unmarshal published hit: %v", err)
	}
	if got.City == nil || *got.City != "Mountain View" {
		t.Fatalf("expected city Mountain View, got %+v", got.City)
	}
	if got.Provider == nil || *got.Provider != "Google LLC" {
		t.Fatalf("expected provider Google LLC, got %+v", got.Provider)
	}
	if got.ASN == nil || *got.ASN != 15169 {
		t.Fatalf("expected ASN 15169, got %+v", got.ASN)
	}
	if got.ASNOrg == nil || *got.ASNOrg != "Google LLC" {
		t.Fatalf("expected ASN org Google LLC, got %+v", got.ASNOrg)
	}
}

func TestHandleServerPageviewIngestGeneratesIDsAndDoesNotExposeIsUnique(t *testing.T) {
	producer := &capturingProducer{}
	_, ctx, _, _, token := setupServerIngestTestEnv(t, auth.SiteOwner, func(ctx *shared.Context) {
		ctx.Producer = producer
	})

	mux := http.NewServeMux()
	Register(mux, ctx)

	for _, path := range []string{"/first", "/second"} {
		body := map[string]any{
			"url":        "https://example.com" + path,
			"timestamp":  "2026-04-03T12:30:45Z",
			"visitor_ip": "198.51.100.22",
			"user_agent": "Mozilla/5.0",
			"is_unique":  true,
		}
		payload, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/ingest/server/pageview", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Key", token)

		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusAccepted {
			t.Fatalf("expected %d, got %d body=%s", http.StatusAccepted, rec.Code, rec.Body.String())
		}
	}

	messages := producer.messagesForTopic("hits")
	if len(messages) != 2 {
		t.Fatalf("expected 2 hit messages, got %d", len(messages))
	}
	var first api.Hit
	var second api.Hit
	if err := json.Unmarshal(messages[0], &first); err != nil {
		t.Fatalf("unmarshal first hit: %v", err)
	}
	if err := json.Unmarshal(messages[1], &second); err != nil {
		t.Fatalf("unmarshal second hit: %v", err)
	}
	if first.SessionID == uuid.Nil || second.SessionID == uuid.Nil {
		t.Fatalf("expected generated session IDs, got %s and %s", first.SessionID, second.SessionID)
	}
	if first.SessionID != second.SessionID {
		t.Fatalf("expected pageviews to share a session, got %s and %s", first.SessionID, second.SessionID)
	}
	if first.PageID == uuid.Nil || second.PageID == uuid.Nil {
		t.Fatalf("expected generated page IDs, got %s and %s", first.PageID, second.PageID)
	}
	if first.IsUnique != nil || second.IsUnique != nil {
		t.Fatalf("expected server ingest not to expose is_unique, got %v and %v", first.IsUnique, second.IsUnique)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/ingest/server/event", strings.NewReader(`{"url":"https://example.com/second","timestamp":"2026-04-03T12:30:46Z","visitor_ip":"::ffff:198.51.100.22","user_agent":"Mozilla/5.0","name":"click"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var event api.Event
	if rec.Code != http.StatusAccepted {
		t.Fatalf("event: %d, %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(producer.onlyMessage(t, "events"), &event); err != nil {
		t.Fatal(err)
	}
	if event.SessionID != first.SessionID {
		t.Fatal("server pageviews and events must share a visitor session")
	}

}

func TestHandleServerPageviewIngestUsesVisitorIPForExclusionsBeforePublish(t *testing.T) {
	producer := &capturingProducer{}
	store, ctx, userID, siteID, token := setupServerIngestTestEnv(t, auth.SiteOwner, func(ctx *shared.Context) {
		ctx.Producer = producer
	})
	if _, err := store.CreateSiteExclusion(context.Background(), siteID, "198.51.100.0/24", "replay block", userID); err != nil {
		t.Fatalf("CreateSiteExclusion: %v", err)
	}
	filter := blocking.NewIPFilter(store, testServerIngestLogger())
	if err := filter.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh IP filter: %v", err)
	}
	ctx.IPFilter = filter

	mux := http.NewServeMux()
	Register(mux, ctx)

	body := map[string]any{
		"url":        "https://example.com/blocked",
		"timestamp":  "2026-04-03T12:30:45Z",
		"visitor_ip": "::ffff:198.51.100.22",
		"user_agent": "Mozilla/5.0",
	}
	payload, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/ingest/server/pageview", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", token)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected %d, got %d body=%s", http.StatusAccepted, rec.Code, rec.Body.String())
	}
	if got := producer.messageCount("hits"); got != 0 {
		t.Fatalf("expected blocked visitor_ip to publish no hits, got %d", got)
	}
	if got := ctx.SystemCounters.Rejections.Load(); got != 1 {
		t.Fatalf("expected rejection counter 1, got %d", got)
	}
}

func TestHandleServerPageviewIngestUsesVisitorCountryForExclusionsBeforePublish(t *testing.T) {
	producer := &capturingProducer{}
	store, ctx, userID, _, token := setupServerIngestTestEnv(t, auth.SiteOwner, func(ctx *shared.Context) {
		ctx.Producer = producer
	})
	if _, err := store.CreateInstanceCountryExclusion(context.Background(), "US", "United States", userID); err != nil {
		t.Fatalf("CreateInstanceCountryExclusion: %v", err)
	}
	filter := blocking.NewIPFilter(store, testServerIngestLogger())
	if err := filter.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh IP filter: %v", err)
	}
	ctx.IPFilter = filter

	mux := http.NewServeMux()
	Register(mux, ctx)

	body := map[string]any{
		"url":        "https://example.com/blocked-country",
		"timestamp":  "2026-04-03T12:30:45Z",
		"visitor_ip": "8.8.8.8",
		"user_agent": "Mozilla/5.0",
	}
	payload, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/ingest/server/pageview", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", token)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected %d, got %d body=%s", http.StatusAccepted, rec.Code, rec.Body.String())
	}
	if got := producer.messageCount("hits"); got != 0 {
		t.Fatalf("expected blocked visitor country to publish no hits, got %d", got)
	}
}

func TestHandleServerIngestFollowerForwardsToLeader(t *testing.T) {
	for _, tc := range []struct {
		name    string
		path    string
		payload map[string]any
	}{
		{
			name: "pageview",
			path: "/api/ingest/server/pageview",
			payload: map[string]any{
				"url":        "https://example.com/docs",
				"timestamp":  "2026-04-03T12:30:45Z",
				"visitor_ip": "198.51.100.22",
				"user_agent": "Mozilla/5.0",
			},
		},
		{
			name: "event",
			path: "/api/ingest/server/event",
			payload: map[string]any{
				"url":        "https://example.com/docs",
				"timestamp":  "2026-04-03T12:30:45Z",
				"visitor_ip": "198.51.100.22",
				"user_agent": "Mozilla/5.0",
				"name":       "signup_started",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			leader := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path {
					t.Fatalf("expected forwarded path %s, got %q", tc.path, r.URL.Path)
				}
				if got := r.Header.Get("X-API-Key"); got != "hk_test_token" {
					t.Fatalf("expected forwarded API key, got %q", got)
				}
				w.WriteHeader(http.StatusAccepted)
			}))
			defer leader.Close()

			ctx := &shared.Context{
				Cluster:        testClusterState{leader: false, leaderAddr: leader.Listener.Addr().String()},
				Config:         &config.Config{HTTPAddr: leader.Listener.Addr().String()},
				SystemCounters: &database.SystemCounter{},
			}

			mux := http.NewServeMux()
			Register(mux, ctx)

			payload, _ := json.Marshal(tc.payload)
			req := httptest.NewRequest(http.MethodPost, tc.path, bytes.NewReader(payload))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-API-Key", "hk_test_token")

			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			if rec.Code != http.StatusAccepted {
				t.Fatalf("expected follower to forward and return %d, got %d body=%s", http.StatusAccepted, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestHandleServerPageviewIngestUsesIngestLimiter(t *testing.T) {
	producer := &capturingProducer{}
	_, ctx, _, _, token := setupServerIngestTestEnv(t, auth.SiteOwner, func(ctx *shared.Context) {
		ctx.Producer = producer
		ctx.ApiLimiter = shared.NewIPRateLimiter(rate.Limit(0), 0)
		ctx.IngestLimiter = shared.NewIPRateLimiter(rate.Inf, 1)
	})

	mux := http.NewServeMux()
	Register(mux, ctx)

	payload, _ := json.Marshal(map[string]any{
		"url":        "https://example.com/docs",
		"timestamp":  "2026-04-03T12:30:45Z",
		"visitor_ip": "198.51.100.22",
		"user_agent": "Mozilla/5.0",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/ingest/server/pageview", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", token)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected server ingest to use ingest limiter and return %d, got %d body=%s", http.StatusAccepted, rec.Code, rec.Body.String())
	}
	if got := producer.messageCount("hits"); got != 1 {
		t.Fatalf("expected accepted request to publish 1 hit, got %d", got)
	}
}

func setupIngestHandler(t *testing.T, mutateCtx func(*shared.Context)) (*handler, func()) {
	t.Helper()

	store := testdb.Shared(t)

	userID, err := store.CreateUser(context.Background(), "ingest-test@example.com", "hashed_secret")
	if err != nil {
		t.Fatalf("create test user: %v", err)
	}
	if _, err := store.CreateSite(context.Background(), userID, "example.com"); err != nil {
		t.Fatalf("create test site: %v", err)
	}

	ctx := &shared.Context{
		Store:          store,
		Config:         &config.Config{},
		SystemCounters: &database.SystemCounter{},
	}
	if mutateCtx != nil {
		mutateCtx(ctx)
	}

	return &handler{ctx: ctx}, func() {
		store.Close()
	}
}

func setupServerIngestTestEnv(t *testing.T, siteRole auth.SiteRole, mutateCtx func(*shared.Context)) (*database.Store, *shared.Context, uuid.UUID, uuid.UUID, string) {
	t.Helper()

	store := testdb.Shared(t)
	t.Cleanup(func() { _ = store.Close() })

	userID, err := store.CreateUser(context.Background(), "server-ingest-test@example.com", "hashed_secret")
	if err != nil {
		t.Fatalf("create test user: %v", err)
	}
	site, err := store.CreateSite(context.Background(), userID, "example.com")
	if err != nil {
		t.Fatalf("create test site: %v", err)
	}
	_, token, err := store.CreateAPIClient(context.Background(), userID, "Server Ingest", "test", auth.InstanceUser, map[uuid.UUID]auth.SiteRole{
		site.ID: siteRole,
	}, nil)
	if err != nil {
		t.Fatalf("create api client: %v", err)
	}

	ctx := &shared.Context{
		Store:          store,
		Config:         &config.Config{},
		SystemCounters: &database.SystemCounter{},
	}
	if mutateCtx != nil {
		mutateCtx(ctx)
	}
	return store, ctx, userID, site.ID, token
}

func createActiveIngestTrackingDomain(t *testing.T, store *database.Store, hostname string) api.CustomTrackingDomain {
	t.Helper()

	teamID, err := store.GetDefaultTenantID(context.Background())
	if err != nil {
		t.Fatalf("get default tenant: %v", err)
	}
	return createActiveIngestTrackingDomainForTeam(t, store, teamID, hostname)
}

func createActiveIngestTrackingDomainForTeam(t *testing.T, store *database.Store, teamID uuid.UUID, hostname string) api.CustomTrackingDomain {
	t.Helper()

	domain, err := store.CreateCustomTrackingDomain(context.Background(), database.CustomTrackingDomainInput{
		TeamID: teamID,
		Host:   hostname,
	})
	if err != nil {
		t.Fatalf("create custom tracking domain %q: %v", hostname, err)
	}
	now := time.Now().UTC()
	verified, err := store.UpdateCustomTrackingDomainVerification(context.Background(), domain.ID, database.CustomTrackingDomainVerificationResult{
		VerificationStatus: database.CustomTrackingVerificationVerified,
		TargetStatus:       database.CustomTrackingVerificationVerified,
		TLSStatus:          database.CustomTrackingVerificationVerified,
		VerifiedAt:         &now,
		LastCheckedAt:      now,
	})
	if err != nil {
		t.Fatalf("verify custom tracking domain %q: %v", hostname, err)
	}
	if verified == nil {
		t.Fatalf("expected verified custom tracking domain %q", hostname)
	}
	return *verified
}

type publishedMessage struct {
	topic string
	body  []byte
}

type capturingProducer struct {
	mu       sync.Mutex
	messages []publishedMessage
	err      error
}

type testClusterState struct {
	leader     bool
	leaderAddr string
}

func (c testClusterState) IsLeader() bool {
	return c.leader
}

func (c testClusterState) GetLeaderAddr() string {
	return c.leaderAddr
}

func (p *capturingProducer) Publish(topic string, body []byte) error {
	if p.err != nil {
		return p.err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.messages = append(p.messages, publishedMessage{
		topic: topic,
		body:  append([]byte(nil), body...),
	})
	return nil
}

func (p *capturingProducer) Ping() error {
	if p.err != nil {
		return p.err
	}
	return nil
}

func (p *capturingProducer) onlyMessage(t *testing.T, topic string) []byte {
	t.Helper()
	matches := p.messagesForTopic(topic)
	if len(matches) != 1 {
		t.Fatalf("expected 1 message for topic %q, got %d all=%+v", topic, len(matches), p.messages)
	}
	return matches[0]
}

func (p *capturingProducer) messagesForTopic(topic string) [][]byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	var matches [][]byte
	for _, msg := range p.messages {
		if msg.topic == topic {
			matches = append(matches, msg.body)
		}
	}
	return matches
}

func (p *capturingProducer) messageCount(topic string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	var count int
	for _, msg := range p.messages {
		if msg.topic == topic {
			count++
		}
	}
	return count
}

func newIngestRequest(t *testing.T, origin, remoteAddr string, payload map[string]any) *http.Request {
	t.Helper()

	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/ingest", bytes.NewReader(body))
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = remoteAddr
	return req
}

func newIngestEventRequest(t *testing.T, origin, remoteAddr string, payload map[string]any) *http.Request {
	t.Helper()

	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/ingest/event", bytes.NewReader(body))
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = remoteAddr
	return req
}

func newIngestWebVitalsRequest(t *testing.T, origin, remoteAddr string, payload map[string]any) *http.Request {
	t.Helper()

	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/ingest/web-vitals", bytes.NewReader(body))
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = remoteAddr
	return req
}

func newTestProducer() (*nsq.Producer, error) {
	cfg := nsq.NewConfig()
	cfg.DialTimeout = 100 * time.Millisecond
	cfg.ReadTimeout = 35 * time.Second
	cfg.WriteTimeout = 35 * time.Second
	return nsq.NewProducer("127.0.0.1:1", cfg)
}

func mustNewTestSpamFilter(t *testing.T, data blocking.SpamFeedData) *blocking.SpamFilter {
	t.Helper()

	path := t.TempDir() + "/spam-filter.json"
	if err := blocking.SaveSpamFeedData(path, data); err != nil {
		t.Fatalf("save spam filter data: %v", err)
	}

	filter := blocking.NewSpamFilter(path, testServerIngestLogger())
	if err := filter.RefreshFromDisk(); err != nil {
		t.Fatalf("refresh spam filter from disk: %v", err)
	}

	return filter
}

func TestBrowserPageviewAndEventShareVisitorSession(t *testing.T) {
	producer := &capturingProducer{}
	h, cleanup := setupIngestHandler(t, func(ctx *shared.Context) { ctx.Producer = producer })
	defer cleanup()
	page := newIngestRequest(t, "https://example.com", "192.0.2.7:1200", map[string]any{
		"session_id": uuid.New(), "page_id": uuid.New(), "path": "/", "ua": "ExampleBrowser/1",
	})
	event := newIngestEventRequest(t, "https://example.com", "192.0.2.7:1201", map[string]any{
		"sid": uuid.New(), "n": "signup", "ua": "ExampleBrowser/1",
	})
	h.handleIngestLeader(httptest.NewRecorder(), page)
	h.handleIngestEventLeader(httptest.NewRecorder(), event)
	var hit api.Hit
	var action api.Event
	if err := json.Unmarshal(producer.onlyMessage(t, "hits"), &hit); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(producer.onlyMessage(t, "events"), &action); err != nil {
		t.Fatal(err)
	}
	if hit.SessionID == uuid.Nil || hit.SessionID != action.SessionID {
		t.Fatalf("pageview and event sessions differ: %v, %v", hit.SessionID, action.SessionID)
	}
}

func TestVisitorSessionLifetimeAndIsolation(t *testing.T) {
	var visitors visitorSessions
	start := time.Date(2026, 11, 28, 22, 29, 0, 0, time.UTC)
	site := uuid.New()
	resolve := func(at time.Time) uuid.UUID {
		return visitors.resolve(site, "192.0.2.1", "Browser", uuid.New(), at)
	}
	first := resolve(start)
	if resolve(start.Add(29*time.Minute)) != first || resolve(start.Add(58*time.Minute)) != first {
		t.Fatal("active tabs did not retain their session")
	}
	if visitors.resolve(site, "192.0.2.1", "Other Browser", uuid.New(), start) == first ||
		visitors.resolve(uuid.New(), "192.0.2.1", "Browser", uuid.New(), start) == first {
		t.Fatal("unrelated visitors shared a session")
	}
	next := resolve(start.Add(89 * time.Minute))
	if next == first || resolve(start.Add(91*time.Minute)) == next {
		t.Fatal("session survived inactivity or UTC midnight")
	}
	fallback := uuid.New()
	if visitors.resolve(site, "", "Browser", fallback, start) != fallback || visitors.resolve(site, "192.0.2.1", "", fallback, start) != fallback {
		t.Fatal("missing visitor context must preserve supplied ID")
	}
}
