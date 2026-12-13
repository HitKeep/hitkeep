package searchconsolereports

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/auth"
	"hitkeep/database"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
)

const landingPageHeader = "X-HitKeep-Search-Page"

func landingRequest(site uuid.UUID, token, params string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/api/sites/"+site.String()+"/search-console/landings?"+params, nil)
	if token != "" {
		req.Header.Set("X-API-Key", token)
	}
	req.Header.Set(landingPageHeader, base64.RawURLEncoding.EncodeToString([]byte("https://reports.example.com/")))
	return req
}

func serveLanding(t *testing.T, mux *http.ServeMux, req *http.Request, status int) api.SearchConsoleLandings {
	t.Helper()
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != status || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("unexpected landing status or cache policy: %d %v", w.Code, w.Header())
	}
	if strings.Contains(w.Body.String(), "reports.example.com") || strings.Contains(w.Body.String(), "sensitive") ||
		(status != http.StatusOK && strings.Contains(w.Body.String(), "sessions")) {
		t.Fatal("exposed sensitive data")
	}
	var report api.SearchConsoleLandings
	if status == http.StatusOK {
		if err := json.UnmarshalRead(w.Body, &report); err != nil {
			t.Fatal(err)
		}
	}
	return report
}

func TestLandingRequestBoundsAndPrivacy(t *testing.T) {
	site, revision := uuid.New(), uuid.New()
	required := performanceDates + "&mapping_revision=" + revision.String()
	for _, params := range []string{
		performanceDates, performanceDates + "&mapping_revision=" + uuid.Nil.String(),
		"from=2026-01-01&to=2026-04-01&mapping_revision=" + revision.String(),
		"from=2026-03-01&to=2026-02-28&mapping_revision=" + revision.String(),
		"from=2026-02-29&to=2026-03-01&mapping_revision=" + revision.String(),
		required + "&goal_id=", required + "&goal_id=abc", required + "&goal_id=" + uuid.Nil.String(),
		required + "&goal_id=" + uuid.NewString() + "&goal_id=" + uuid.NewString(),
		required + "&from=2026-06-01", required + "&scope=generativeAi", required + "&country=US",
		required + "&page=bad", required + "&query=bad", required + "&device=MOBILE",
	} {
		if _, ok := parseLandingParams(landingRequest(site, "", params)); ok {
			t.Fatalf("accepted invalid parameters %q", params)
		}
	}
	for _, values := range [][]string{nil, {""}, {"YQ=="}, {"AA"}, {"YQ", "YQ"}, {strings.Repeat("a", 5463)}} {
		req := landingRequest(site, "", required)
		req.Header[http.CanonicalHeaderKey(landingPageHeader)] = values
		if _, ok := parseLandingParams(req); ok {
			t.Fatal("accepted missing or invalid page header")
		}
	}
	req := landingRequest(site, "", "from=2026-01-01&to=2026-03-31&mapping_revision="+revision.String())
	if p, ok := parseLandingParams(req); !ok || p.MappingRevision != revision || p.GoalID != uuid.Nil ||
		strings.Contains(req.URL.String(), req.Header.Get(landingPageHeader)) || strings.Contains(req.URL.String(), "reports.example.com") {
		t.Fatal("valid private 90-day request rejected")
	}
	req.Header.Set("X-HitKeep-Search-Query", "YQ")
	if _, ok := parseLandingParams(req); ok {
		t.Fatal("accepted a Search query")
	}
	req.SetPathValue("id", site.String())
	if shared.EmbedAnalyticsRoute(req) {
		t.Fatal("landing route exposed to embeds")
	}
}

func TestLandingsViewerTenantAndAccess(t *testing.T) {
	store, app, owner, site, _ := setupSearchConsoleReportsTestEnv(t)
	ctx := t.Context()
	var logs bytes.Buffer
	app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	team, err := store.CreateTenant(ctx, owner, "Landings", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateSiteTenant(ctx, site, team.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.Exec(ctx, "UPDATE sites SET created_at = '2025-01-01', data_retention_days = 0 WHERE id = ?", site); err != nil {
		t.Fatal(err)
	}
	_, token, err := store.CreateTeamAPIClient(ctx, team.ID, "Viewer", "", map[uuid.UUID]auth.SiteRole{site: auth.SiteViewer}, nil)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	Register(mux, app)
	params := performanceDates + "&mapping_revision=" + uuid.NewString()
	serveLanding(t, mux, landingRequest(site, "", params), http.StatusUnauthorized)
	serveLanding(t, mux, landingRequest(uuid.New(), token, params), http.StatusForbidden)
	serveLanding(t, mux, landingRequest(site, token, params), http.StatusPreconditionFailed)
	seedSearchConsoleReportMapping(t, store, site)
	mapping, err := store.GetGoogleSearchConsoleSiteMapping(ctx, site)
	if err != nil || mapping == nil {
		t.Fatalf("get mapping: %v", err)
	}
	serveLanding(t, mux, landingRequest(site, token, params), http.StatusPreconditionFailed)
	params = performanceDates + "&mapping_revision=" + mapping.Revision.String()
	tenant, _, err := app.TenantStores.ResolveSiteStore(ctx, site)
	if err != nil || tenant == store {
		t.Fatalf("expected isolated site store: %v", err)
	}
	seedPerformance(t, tenant, mapping, database.SearchConsoleScopeOverall, 91)
	serveLanding(t, mux, landingRequest(site, token, params), http.StatusUnprocessableEntity)
	if err := tenant.Exec(ctx, `INSERT INTO hits(site_id, session_id, page_id, timestamp, path, hostname)
		VALUES (?, uuid(), uuid(), '2026-06-01 06:59:59Z', '/earlier', 'reports.example.com'),
		       (?, uuid(), uuid(), '2026-06-01 07:00:00Z', '/', 'reports.example.com')`, site, site); err != nil {
		t.Fatal(err)
	}
	serveLanding(t, mux, landingRequest(site, token, params+"&goal_id="+uuid.NewString()), http.StatusNotFound)
	goal := api.Goal{SiteID: site, Type: "event", Name: "Test", Value: "signup"}
	if err := tenant.CreateGoal(ctx, &goal); err != nil {
		t.Fatal(err)
	}
	report := serveLanding(t, mux, landingRequest(site, token, params+"&goal_id="+goal.ID.String()), http.StatusOK)
	if report.DataSource != "hitkeep" || report.MappingRevision != mapping.Revision || report.Previous != nil ||
		report.Current.Sessions != 1 || report.Current.OnePageSessions != 1 || report.GoalID == nil || *report.GoalID != goal.ID ||
		report.Current.GoalSessions == nil || *report.Current.GoalSessions != 0 {
		t.Fatalf("unexpected native report: %+v", report)
	}
	badPage := landingRequest(site, token, params)
	badPage.Header.Set(landingPageHeader, base64.RawURLEncoding.EncodeToString([]byte("https://reports.example.com/?sensitive")))
	serveLanding(t, mux, badPage, http.StatusUnprocessableEntity)
	if strings.Contains(logs.String(), "sensitive") || strings.Contains(logs.String(), badPage.Header.Get(landingPageHeader)) {
		t.Fatal("logged private header")
	}
	share := httptest.NewRequest(http.MethodGet, "/api/share/token/sites/"+site.String()+"/search-console/landings", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, share)
	if w.Code != http.StatusNotFound {
		t.Fatal("public route exposed")
	}
	app.ApiLimiter = shared.NewIPRateLimiter(0, 1)
	t.Cleanup(app.ApiLimiter.Stop)
	limited := http.NewServeMux()
	Register(limited, app)
	serveLanding(t, limited, landingRequest(site, token, params), http.StatusOK)
	serveLanding(t, limited, landingRequest(site, token, params), http.StatusTooManyRequests)
	app.TenantStores = nil
	serveLanding(t, mux, landingRequest(site, token, params), http.StatusServiceUnavailable)
}

func TestLandingsFinalRecheck(t *testing.T) {
	store, app, owner, siteID, token := setupSearchConsoleReportsTestEnv(t)
	ctx := t.Context()
	team := seedSearchConsoleReportMapping(t, store, siteID)
	mapping, err := store.GetGoogleSearchConsoleSiteMapping(ctx, siteID)
	if err != nil || mapping == nil {
		t.Fatalf("get mapping: %v", err)
	}
	site, err := store.GetSiteByID(ctx, siteID)
	if err != nil || site == nil {
		t.Fatalf("get site: %v", err)
	}
	grant, err := store.GetAPIClientAuth(ctx, token)
	if err != nil || grant == nil {
		t.Fatalf("get client: %v", err)
	}
	h := &handler{ctx: app}
	report := api.SearchConsoleLandings{MappingRevision: mapping.Revision, DataSource: "hitkeep"}
	check := func(c context.Context, readErr error, status int) {
		t.Helper()
		req := landingRequest(siteID, token, performanceDates+"&mapping_revision="+mapping.Revision.String())
		req.SetPathValue("id", siteID.String())
		w := httptest.NewRecorder()
		h.writeLandings(w, req.WithContext(c), mapping, site, report, readErr)
		if w.Code != status || strings.Contains(w.Body.String(), "sessions") || strings.Contains(w.Body.String(), "sensitive") {
			t.Fatalf("wrong handoff response: %d", w.Code)
		}
	}
	human := context.WithValue(ctx, shared.UserIDKey, owner)
	check(human, errors.New("sensitive"), http.StatusInternalServerError)
	if err := store.DeleteAPIClient(ctx, owner, grant.ClientID); err != nil {
		t.Fatal(err)
	}
	check(context.WithValue(ctx, shared.APIClientAuthKey, grant), nil, http.StatusForbidden)
	original := site.Domain
	site.Domain = "earlier.example.test"
	check(human, nil, http.StatusPreconditionFailed)
	site.Domain = original
	site.DataRetentionDays++
	check(human, nil, http.StatusPreconditionFailed)
	site.DataRetentionDays--
	for _, property := range []string{"https://reports.example.com/", mapping.PropertyURI} {
		if err := store.UpsertGoogleSearchConsoleSiteMapping(ctx, database.GoogleSearchConsoleSiteMappingInput{
			SiteID: siteID, TeamID: team, PropertyURI: property, MappedBy: owner,
		}); err != nil {
			t.Fatal(err)
		}
	}
	check(human, nil, http.StatusPreconditionFailed)
}
