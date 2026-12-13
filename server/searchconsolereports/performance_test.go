package searchconsolereports

import (
	"bytes"
	"context"
	"encoding/base64"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/auth"
	"hitkeep/database"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
)

const (
	performanceDates = "from=2026-06-01&to=2026-06-01"
	privateQuery     = "synthetic π & ?"
)

func seedPerformance(t *testing.T, store *database.Store, mapping *database.GoogleSearchConsoleSiteMapping, scope string, clicks int64) {
	t.Helper()
	day := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	key := database.SearchConsoleV2Key{
		SiteID: mapping.SiteID, PropertyURI: mapping.PropertyURI, Revision: mapping.Revision, Scope: scope,
	}
	run, err := store.BeginSearchConsoleV2Import(t.Context(), key, day, day)
	if err != nil {
		t.Fatal(err)
	}
	for _, dataset := range database.SearchConsoleV2Datasets(scope) {
		cell := database.SearchConsoleV2Cell{Date: day, Dataset: dataset, AggregationType: "byProperty"}
		switch dataset {
		case "property":
			cell.Facts = []database.SearchConsoleV2Fact{{Clicks: clicks, Impressions: 100}}
		case "queries":
			cell.Facts = []database.SearchConsoleV2Fact{{Query: privateQuery, Clicks: 2, Impressions: 10}}
		case "pages":
			cell.AggregationType = "byPage"
			cell.Facts = []database.SearchConsoleV2Fact{{Page: "https://reports.example.com/", Clicks: 3, Impressions: 10}}
		case "audience":
			cell.Facts = []database.SearchConsoleV2Fact{{Country: "USA", Device: "MOBILE", Clicks: 1, Impressions: 4}}
		case "detail":
			cell.AggregationType = "byPage"
		}
		if err := store.StageSearchConsoleV2Cell(t.Context(), run, cell); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.PublishSearchConsoleV2Import(t.Context(), run); err != nil {
		t.Fatal(err)
	}
}

func performanceRequest(siteID uuid.UUID, token, params string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/api/sites/"+siteID.String()+"/search-console/performance?"+params, nil)
	if token != "" {
		r.Header.Set("X-API-Key", token)
	}
	return r
}

func servePerformance(t *testing.T, mux *http.ServeMux, req *http.Request, status int) api.SearchConsolePerformance {
	t.Helper()
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != status || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("unexpected status or cache policy: %d %v", w.Code, w.Header())
	}
	var report api.SearchConsolePerformance
	if status == http.StatusOK {
		if err := json.UnmarshalRead(w.Body, &report); err != nil {
			t.Fatal(err)
		}
	} else if strings.Contains(w.Body.String(), privateQuery) || strings.Contains(w.Body.String(), "synthetic") ||
		strings.Contains(w.Body.String(), "overview") {
		t.Fatal("error exposed report or request details")
	}
	return report
}

func TestPerformanceViewerAndSensitiveFilter(t *testing.T) {
	store, app, owner, site, token := setupSearchConsoleReportsTestEnv(t)
	var logs bytes.Buffer
	app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	mux := http.NewServeMux()
	Register(mux, app)
	servePerformance(t, mux, performanceRequest(site, token, performanceDates), http.StatusPreconditionFailed)
	seedSearchConsoleReportMapping(t, store, site)
	mapping, err := store.GetGoogleSearchConsoleSiteMapping(t.Context(), site)
	if err != nil {
		t.Fatal(err)
	}
	seedPerformance(t, store, mapping, database.SearchConsoleScopeOverall, 8)
	seedPerformance(t, store, mapping, database.SearchConsoleScopeGenerativeAI, 4)
	viewer, err := store.CreateUser(t.Context(), "performance-viewer@example.test", "hashed")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddSiteMember(t.Context(), site, viewer, auth.SiteViewer, owner); err != nil {
		t.Fatal(err)
	}
	app.Config.JWTSecret = uuid.NewString()
	app.Config.PublicURL = "https://example.test"
	session, err := auth.GenerateToken(app.Config.JWTSecret, app.Config.PublicURL, viewer)
	if err != nil {
		t.Fatal(err)
	}
	req := performanceRequest(site, "", performanceDates+"&table=queries")
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: session})
	r := servePerformance(t, mux, req, http.StatusOK)
	if r.MappingRevision != mapping.Revision || r.Scope != "overall" || r.DataSource != "google_search_console" || r.Overview.Clicks != 8 || r.Table.Limit != 25 ||
		len(r.Table.Rows) != 1 || r.Table.Rows[0].Value != privateQuery || r.Table.Rows[0].Clicks != 2 || !r.Table.Coverage.Partial {
		t.Fatal("viewer did not receive the expected property and query rows")
	}
	encoded := base64.RawURLEncoding.EncodeToString([]byte(privateQuery))
	req = performanceRequest(site, token, performanceDates)
	req.Header.Set("X-Hitkeep-Search-Query", encoded)
	r = servePerformance(t, mux, req, http.StatusOK)
	if r.Overview.Clicks != 2 || !r.Coverage.Partial || r.Table != nil || strings.Contains(req.URL.String(), encoded) {
		t.Fatal("query filter was not applied privately")
	}
	req = performanceRequest(site, token, performanceDates+"&scope=generativeAi&table=pages")
	r = servePerformance(t, mux, req, http.StatusOK)
	if r.Scope != "generativeAi" || r.Overview.Clicks != 4 || r.Overview.AveragePosition != nil || r.Table.Rows[0].Clicks != 3 {
		t.Fatalf("unexpected AI report %+v", r)
	}
	req.Header.Set("X-Hitkeep-Search-Query", encoded)
	servePerformance(t, mux, req, http.StatusBadRequest)
	req = performanceRequest(site, token, performanceDates+"&scope=generativeAi&country=us&table=devices")
	r = servePerformance(t, mux, req, http.StatusOK)
	if r.Coverage.Dataset != "audience" || r.Overview.Clicks != 1 || r.Overview.AveragePosition != nil ||
		r.Table.Coverage.Dataset != "audience" || len(r.Table.Rows) != 1 || r.Table.Rows[0].Value != "MOBILE" {
		t.Fatalf("unexpected AI audience %+v", r)
	}
	req.Header.Set("X-Hitkeep-Search-Query", encoded)
	servePerformance(t, mux, req, http.StatusBadRequest)
	servePerformance(t, mux, performanceRequest(site, token, performanceDates+"&query=synthetic"), http.StatusBadRequest)
	if strings.Contains(logs.String(), "synthetic") || strings.Contains(logs.String(), encoded) {
		t.Fatal("sensitive filter was logged")
	}
}

func TestPerformanceParameterBounds(t *testing.T) {
	site := uuid.New()
	for _, params := range []string{
		"", "from=2026-06-01", "from=2026-02-29&to=2026-03-01", "from=2026-01-01&to=2026-04-01",
		"from=2026-06-02&to=2026-06-01", "from=2026-06-01T00:00:00Z&to=2026-06-02",
	} {
		if _, _, ok := parsePerformanceParams(performanceRequest(site, "", params)); ok {
			t.Fatalf("accepted invalid dates %q", params)
		}
	}
	for _, extra := range []string{
		"device=", "scope=ai", "table=detail", "table=pages&table=queries", "direction=asc",
		"limit=25", "offset=0", "table=pages&limit=0", "table=pages&limit=30", "table=pages&offset=-1",
		"table=pages&offset=100001", "table=pages&sort=clicks%20DESC", "table=pages&direction=up",
		"query=hidden", "page=/relative", "page=%ff", "page=https://user@example.test", "country=123",
		"device=unknown", "table=appearance&country=US", "appearance=VIDEO", "brand=BRANDED",
		"scope=generativeAi&table=queries", "scope=generativeAi&table=appearance", "scope=generativeAi&table=audience",
		"scope=generativeAi&table=pages&sort=average_position", "scope=generativeAi&table=countries&sort=average_position",
		"scope=generativeAi&table=devices&country=USA&sort=average_position",
		"scope=generativeAi&table=pages&country=US", "scope=generativeAi&table=pages&device=mobile",
		"page=https://example.test/",
	} {
		if _, _, ok := parsePerformanceParams(performanceRequest(site, "", performanceDates+"&"+extra)); ok {
			t.Fatalf("accepted invalid parameter %q", extra)
		}
	}
	for _, filters := range [][]string{{""}, {"YQ=="}, {"_w"}, {"AA"}, {"YQ", "Yg"}, {strings.Repeat("a", 2732)}} {
		req := performanceRequest(site, "", performanceDates)
		req.Header["X-Hitkeep-Search-Query"] = filters
		if _, _, ok := parsePerformanceParams(req); ok {
			t.Fatal("accepted invalid query header")
		}
	}
	for _, limit := range []string{"25", "50", "100"} {
		req := performanceRequest(site, "", "from=2026-01-01&to=2026-03-31&scope=generativeAi&table=pages&offset=100000&limit="+limit)
		req.Header.Set("X-HitKeep-Search-Page", base64.RawURLEncoding.EncodeToString([]byte("https://example.test/")))
		p, scope, ok := parsePerformanceParams(req)
		if !ok || scope != "generativeAi" || p.Sort != "clicks" || p.Direction != "desc" || p.Offset != 100000 || p.Page != "https://example.test/" {
			t.Fatalf("valid 90-day range and limit %s rejected", limit)
		}
	}
}

func TestPerformancePageHeader(t *testing.T) {
	const page = "https://example.test/docs;lang=de?q=café&b=2+#section"
	const header = "X-HitKeep-Search-Page"
	req := performanceRequest(uuid.New(), "", performanceDates)
	encode := func(value string) string { return base64.RawURLEncoding.EncodeToString([]byte(value)) }
	req.Header.Set(header, encode(page))
	p, _, ok := parsePerformanceParams(req)
	if !ok || p.Page != page || strings.Contains(req.URL.String(), "docs") {
		t.Fatal("page URL was not preserved privately")
	}
	req.Header.Add(header, encode(page))
	if _, _, ok := parsePerformanceParams(req); ok {
		t.Fatal("accepted repeated page")
	}
	for _, value := range []string{"", "/relative", "http://", "https://person@example.test/", "https://example.test/\x7f", "https://example.test/\xff", "https://example.test/has spaces", "ftp://example.test/", "https://example.test/" + strings.Repeat("a", 4096)} {
		req.Header.Set(header, encode(value))
		if _, _, ok := parsePerformanceParams(req); ok {
			t.Fatal("accepted invalid page")
		}
	}
	for _, extra := range []string{"country=US", "device=mobile", "table=devices", "table=countries"} {
		req := performanceRequest(uuid.New(), "", performanceDates+"&scope=generativeAi&"+extra)
		req.Header.Set(header, encode(page))
		if _, _, ok := parsePerformanceParams(req); ok {
			t.Fatalf("combined AI page with %s", extra)
		}
	}
}

func TestPerformanceRouteAccess(t *testing.T) {
	store, app, _, site, token := setupSearchConsoleReportsTestEnv(t)
	mux := http.NewServeMux()
	Register(mux, app)
	servePerformance(t, mux, performanceRequest(site, "", performanceDates), http.StatusUnauthorized)
	servePerformance(t, mux, performanceRequest(uuid.New(), token, performanceDates), http.StatusForbidden)
	share := httptest.NewRequest(http.MethodGet, "/api/share/token/sites/"+site.String()+"/search-console/performance", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, share)
	if w.Code != http.StatusNotFound {
		t.Fatal("public route exposed")
	}
	seedSearchConsoleReportMapping(t, store, site)
	app.ApiLimiter = shared.NewIPRateLimiter(0, 1)
	t.Cleanup(app.ApiLimiter.Stop)
	limited := http.NewServeMux()
	Register(limited, app)
	r := servePerformance(t, limited, performanceRequest(site, token, performanceDates+"&table=pages"), http.StatusOK)
	if r.Overview != nil || r.Series[0].Metrics != nil || r.Table.Rows == nil || r.Previous != nil {
		t.Fatal("missing report lost null or empty-array semantics")
	}
	servePerformance(t, limited, performanceRequest(site, token, performanceDates), http.StatusTooManyRequests)
	app.TenantStores = nil
	servePerformance(t, mux, performanceRequest(site, token, performanceDates), http.StatusServiceUnavailable)
}

func TestPerformanceTenantAndRemap(t *testing.T) {
	store, app, owner, _, _ := setupSearchConsoleReportsTestEnv(t)
	ctx := t.Context()
	team, err := store.CreateTenant(ctx, owner, "Performance", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetActiveTenantID(ctx, owner, team.ID); err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, owner, "tenant-performance.example.test")
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := store.CreateTeamAPIClient(ctx, team.ID, "Viewer", "", map[uuid.UUID]auth.SiteRole{site.ID: auth.SiteViewer}, nil)
	if err != nil {
		t.Fatal(err)
	}
	seedSearchConsoleReportMapping(t, store, site.ID)
	mapping, err := store.GetGoogleSearchConsoleSiteMapping(ctx, site.ID)
	if err != nil {
		t.Fatal(err)
	}
	tenant, _, err := app.TenantStores.ResolveSiteStore(ctx, site.ID)
	if err != nil || tenant == store {
		t.Fatalf("expected isolated tenant store: %v", err)
	}
	seedPerformance(t, store, mapping, database.SearchConsoleScopeOverall, 99)
	seedPerformance(t, tenant, mapping, database.SearchConsoleScopeOverall, 7)
	mux := http.NewServeMux()
	Register(mux, app)
	report := servePerformance(t, mux, performanceRequest(site.ID, token, performanceDates), http.StatusOK)
	if report.Overview.Clicks != 7 {
		t.Fatal("read from wrong tenant")
	}
	for _, uri := range []string{"https://tenant-performance.example.test/", mapping.PropertyURI} {
		if err := store.UpsertGoogleSearchConsoleSiteMapping(ctx, database.GoogleSearchConsoleSiteMappingInput{
			SiteID: site.ID, TeamID: team.ID, MappedBy: owner, PropertyURI: uri,
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Simulate a remap between loading a snapshot and writing the response.
	req := performanceRequest(site.ID, "", performanceDates)
	req.SetPathValue("id", site.ID.String())
	req = req.WithContext(context.WithValue(ctx, shared.UserIDKey, owner))
	w := httptest.NewRecorder()
	h := &handler{ctx: app}
	h.writePerformance(w, req, mapping, report)
	if w.Code != http.StatusPreconditionFailed || strings.Contains(w.Body.String(), "overview") {
		t.Fatal("remap released old snapshot")
	}
	if got := servePerformance(t, mux, performanceRequest(site.ID, token, performanceDates), http.StatusOK); got.Overview != nil {
		t.Fatal("remap restored stale facts")
	}
}

func TestPerformanceTransferClosesOldAccess(t *testing.T) {
	store, app, owner, site, _ := setupSearchConsoleReportsTestEnv(t)
	ctx := t.Context()
	source := seedSearchConsoleReportMapping(t, store, site)
	mapping, err := store.GetGoogleSearchConsoleSiteMapping(ctx, site)
	if err != nil {
		t.Fatal(err)
	}
	seedPerformance(t, store, mapping, database.SearchConsoleScopeOverall, 9)
	roles := map[uuid.UUID]auth.SiteRole{site: auth.SiteViewer}
	_, oldToken, err := store.CreateTeamAPIClient(ctx, source, "Source", "", roles, nil)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	Register(mux, app)
	report := servePerformance(t, mux, performanceRequest(site, oldToken, performanceDates), http.StatusOK)
	grant, err := store.GetAPIClientAuth(ctx, oldToken)
	if err != nil || grant == nil {
		t.Fatalf("expected old grant: %v", err)
	}
	destination, err := store.CreateTenant(ctx, owner, "Destination", "")
	if err != nil {
		t.Fatal(err)
	}
	// Deliberately leave the old mapping in place to exercise the ownership
	// join independently of the normal transfer cleanup.
	if err := store.TransferSiteTeamWithAudit(ctx, site, destination.ID, false, nil); err != nil {
		t.Fatal(err)
	}
	req := performanceRequest(site, oldToken, performanceDates)
	req.SetPathValue("id", site.String())
	req = req.WithContext(context.WithValue(ctx, shared.APIClientAuthKey, grant))
	w := httptest.NewRecorder()
	h := &handler{ctx: app}
	h.writePerformance(w, req, mapping, report)
	if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "overview") {
		t.Fatal("captured grant survived transfer")
	}
	servePerformance(t, mux, performanceRequest(site, oldToken, performanceDates), http.StatusForbidden)
	_, token, err := store.CreateTeamAPIClient(ctx, destination.ID, "Destination", "", roles, nil)
	if err != nil {
		t.Fatal(err)
	}
	servePerformance(t, mux, performanceRequest(site, token, performanceDates), http.StatusPreconditionFailed)
	seedSearchConsoleReportMapping(t, store, site)
	if got := servePerformance(t, mux, performanceRequest(site, token, performanceDates), http.StatusOK); got.Overview != nil {
		t.Fatal("destination inherited the previous property's report")
	}
}
