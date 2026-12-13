package user

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hitkeep/api"
	"hitkeep/auth"
	json "hitkeep/jsonapi"
	"hitkeep/server/searchconsolereports"
)

func TestSearchConsoleSiteAccessIsIndependentOfTeamIntegrationAccess(t *testing.T) {
	t.Parallel()
	h, store, owner := setupUserSecurityTestEnv(t)
	defer store.Close()
	defer h.ctx.TenantStores.Close()
	ctx := t.Context()
	team, site := seedGoogleSearchConsoleMappableSite(t, store, owner, "example.test", "sc-domain:example.test")
	mux := googleSearchConsoleUserMux(h)
	searchconsolereports.Register(mux, h.ctx)
	sitePath := "/api/sites/" + site.ID.String()
	mapping := sitePath + "/integrations/google-search-console"
	account := "/api/user/teams/" + team.String() + "/integrations/google-search-console"

	for _, role := range []auth.SiteRole{auth.SiteAdmin, auth.SiteViewer} {
		user, err := store.CreateUserWithoutDefaultTenant(ctx, string(role)+"@example.test", "unused")
		if err != nil {
			t.Fatal(err)
		}
		if err := store.AddTeamMember(ctx, team, user, "member", owner); err != nil {
			t.Fatal(err)
		}
		if err := store.SetActiveTenantID(ctx, user, team); err != nil {
			t.Fatal(err)
		}
		if err := store.AddSiteMember(ctx, site.ID, user, role, owner); err != nil {
			t.Fatal(err)
		}
		check := func(method, path, body string, want int) *httptest.ResponseRecorder {
			t.Helper()
			out := httptest.NewRecorder()
			mux.ServeHTTP(out, withTestUser(httptest.NewRequest(method, path, strings.NewReader(body)), user))
			if out.Code != want {
				t.Fatalf("%s %s %s: got %d, want %d", role, method, path, out.Code, want)
			}
			return out
		}

		check(http.MethodGet, account+"/status", "", http.StatusForbidden)
		check(http.MethodGet, account+"/properties", "", http.StatusForbidden)
		check(http.MethodPost, account+"/connect", "{}", http.StatusForbidden)
		check(http.MethodDelete, account, "", http.StatusForbidden)

		// The site admin can use a known, cached property. The viewer sees
		// the resulting reports but cannot change the mapping or trigger work.
		canManage := role == auth.SiteAdmin
		want := http.StatusOK
		if !canManage {
			want = http.StatusForbidden
			check(http.MethodPost, mapping+"/sync", "", want)
			check(http.MethodDelete, mapping+"/property", "", want)
		}
		check(http.MethodPut, mapping+"/property", `{"property_uri":"sc-domain:example.test"}`, want)
		out := check(http.MethodGet, mapping, "", http.StatusOK)
		var response api.GoogleSearchConsoleSiteMappingResponse
		if err := json.UnmarshalRead(out.Body, &response); err != nil || !response.Mapped || response.CanManage != canManage {
			t.Fatalf("%s mapping: mapped=%v can_manage=%v error=%v", role, response.Mapped, response.CanManage, err)
		}
		check(http.MethodGet, sitePath+"/search-console/overview", "", http.StatusOK)
	}
}
