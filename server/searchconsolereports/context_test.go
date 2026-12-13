package searchconsolereports

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"hitkeep/auth"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
)

func contextRequest(site uuid.UUID, token, params string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/api/sites/"+site.String()+"/search-console/context?"+params, nil)
	if token != "" {
		req.Header.Set("X-API-Key", token)
	}
	return req
}

func TestContextOnlyAcceptsDatesAndRevision(t *testing.T) {
	site, revision := uuid.New(), uuid.New()
	suffix := "&mapping_revision=" + revision.String()
	valid := performanceDates + suffix
	for _, params := range []string{
		"", performanceDates, performanceDates + "&mapping_revision=", performanceDates + "&mapping_revision=" + uuid.Nil.String(),
		performanceDates + "&mapping_revision=" + strings.ReplaceAll(revision.String(), "-", ""),
		"from=2026-01-01&to=2026-04-01" + suffix, "from=2026-03-01&to=2026-02-28" + suffix,
		"from=2026-02-29&to=2026-03-01" + suffix, "from=2026-02-01T00:00:00Z&to=2026-03-01" + suffix,
		valid + suffix, valid + "&to=2026-06-01", valid + "&from=2026-06-01", valid + "&goal_id=" + uuid.NewString(),
		valid + "&scope=overall", valid + "&page=x", valid + "&query=x", valid + "&device=MOBILE",
		valid + "&country=US", valid + "&table=pages", valid + "&filters=", valid + "&%xx",
	} {
		if _, ok := parseContextParams(contextRequest(site, "", params)); ok {
			t.Fatalf("accepted invalid params %q", params)
		}
	}
	for _, name := range []string{landingPageHeader, "X-HitKeep-Search-Query"} {
		req := contextRequest(site, "", valid)
		req.Header.Set(name, "YQ")
		if _, ok := parseContextParams(req); ok {
			t.Fatalf("accepted private filter %s", name)
		}
	}
	req := contextRequest(site, "", "from=2026-01-01&to=2026-03-31"+suffix)
	if p, ok := parseContextParams(req); !ok || p.MappingRevision != revision {
		t.Fatal("rejected 90 Pacific dates")
	}
	req.SetPathValue("id", site.String())
	if shared.EmbedAnalyticsRoute(req) {
		t.Fatal("context exposed to embeds")
	}
}

func TestContextViewerTenantAndWireContract(t *testing.T) {
	store, app, owner, site, _ := setupSearchConsoleReportsTestEnv(t)
	ctx := t.Context()
	team, err := store.CreateTenant(ctx, owner, "Context", "")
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
	serve := func(req *http.Request, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != status || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("expected %d private response, got %d %v", status, w.Code, w.Header())
		}
		if status != http.StatusOK && (strings.Contains(w.Body.String(), "sessions") || strings.Contains(w.Body.String(), "sensitive")) {
			t.Fatal("error exposed report or filter")
		}
		return w.Body.String()
	}
	const dates = "from=2026-06-01&to=2026-06-02"
	stale := dates + "&mapping_revision=" + uuid.NewString()
	serve(contextRequest(site, "", stale), http.StatusUnauthorized)
	serve(contextRequest(uuid.New(), token, stale), http.StatusForbidden)
	serve(contextRequest(site, token, stale), http.StatusPreconditionFailed)
	seedSearchConsoleReportMapping(t, store, site)
	mapping, err := store.GetGoogleSearchConsoleSiteMapping(ctx, site)
	if err != nil || mapping == nil {
		t.Fatalf("get mapping: %v", err)
	}
	serve(contextRequest(site, token, stale), http.StatusPreconditionFailed)
	revision := "&mapping_revision=" + mapping.Revision.String()
	serve(contextRequest(site, token, dates+revision+"&query=sensitive"), http.StatusBadRequest)
	serve(contextRequest(site, token, "from=9999-01-01&to=9999-01-01"+revision), http.StatusBadRequest)
	tenant, teamID, err := app.TenantStores.ResolveSiteStore(ctx, site)
	if err != nil || tenant == store || teamID != team.ID {
		t.Fatalf("expected isolated tenant store: %v", err)
	}
	if err := tenant.Exec(ctx, `INSERT INTO hits(site_id, session_id, page_id, timestamp, path)
		VALUES (?, uuid(), uuid(), '2026-06-01 07:00:00Z', '/sensitive')`, site); err != nil {
		t.Fatal(err)
	}
	body := serve(contextRequest(site, token, dates+revision), http.StatusOK)
	var got map[string]any
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"mapping_revision": mapping.Revision.String(), "from": "2026-06-01", "to": "2026-06-02",
		"series": []any{
			map[string]any{"date": "2026-06-01", "sessions": 1.0, "ai_referrals": 0.0, "ai_requests": 0.0},
			map[string]any{"date": "2026-06-02", "sessions": nil, "ai_referrals": nil, "ai_requests": nil},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected context response: %s", body)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/share/token/sites/"+site.String()+"/search-console/context?"+dates+revision, nil))
	if w.Code != http.StatusNotFound {
		t.Fatal("exposed a shared context route")
	}
	app.TenantStores = nil
	serve(contextRequest(site, token, dates+revision), http.StatusServiceUnavailable)
}
