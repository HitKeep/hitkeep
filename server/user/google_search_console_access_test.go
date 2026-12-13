package user

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"hitkeep/api"
	"hitkeep/auth"
	"hitkeep/database"
	json "hitkeep/jsonapi"
	"hitkeep/searchconsole"
	"hitkeep/server/searchconsolereports"
)

func TestSearchConsoleSiteAccessIsIndependentOfTeamIntegrationAccess(t *testing.T) {
	t.Parallel()
	h, store, owner := setupUserSecurityTestEnv(t)
	defer store.Close()
	defer h.ctx.TenantStores.Close()
	ctx := t.Context()
	team, site := seedGoogleSearchConsoleMappableSite(t, store, owner, "example.test", "https://example.test/")
	h.ctx.SearchConsole = &fakeSearchConsoleClient{properties: []searchconsole.Property{{URI: "sc-domain:example.test", PermissionLevel: "siteOwner"}}}
	mux := googleSearchConsoleUserMux(h)
	searchconsolereports.Register(mux, h.ctx)
	sitePath := "/api/sites/" + site.ID.String()
	mapping := sitePath + "/integrations/google-search-console"
	account := "/api/user/teams/" + team.String() + "/integrations/google-search-console"

	// Only the manager lists the account. Both URIs match this site, but
	// the old URL-prefix property is no longer in the response.
	list := httptest.NewRecorder()
	mux.ServeHTTP(list, withTestUser(httptest.NewRequest(http.MethodGet, account+"/properties", nil), owner))
	if list.Code != http.StatusOK {
		t.Fatalf("owner list status = %d", list.Code)
	}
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
		if canManage {
			check(http.MethodPut, mapping+"/property", `{"property_uri":"https://example.test/"}`, http.StatusBadRequest)
		} else {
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

func TestSearchConsoleFailedAndEmptyPropertyListsPreserveMapping(t *testing.T) {
	t.Parallel()
	h, store, owner := setupUserSecurityTestEnv(t)
	defer store.Close()
	defer h.ctx.TenantStores.Close()
	ctx := t.Context()
	const uri = "sc-domain:example.test"
	team, site := seedGoogleSearchConsoleMappableSite(t, store, owner, "example.test", uri)
	partial := searchconsole.Property{URI: "https://example.test/", PermissionLevel: "siteOwner"}
	client := &fakeSearchConsoleClient{properties: []searchconsole.Property{partial}, listErr: errors.New("private provider error")}
	h.ctx.SearchConsole = client
	mux := googleSearchConsoleUserMux(h)
	searchconsolereports.Register(mux, h.ctx)
	mapping := "/api/sites/" + site.ID.String() + "/integrations/google-search-console"
	list := "/api/user/teams/" + team.String() + "/integrations/google-search-console/properties"
	request := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		out := httptest.NewRecorder()
		mux.ServeHTTP(out, withTestUser(httptest.NewRequest(method, path, strings.NewReader(body)), owner))
		if out.Code != want {
			t.Fatalf("%s %s: got %d, want %d", method, path, out.Code, want)
		}
		return out
	}
	payload := `{"property_uri":"sc-domain:example.test"}`
	out := request(http.MethodPut, mapping+"/property", payload, http.StatusOK)
	var original api.GoogleSearchConsoleSiteMappingResponse
	if err := json.UnmarshalRead(out.Body, &original); err != nil || original.PropertyPermissionLevel == "" {
		t.Fatalf("original mapping missing permission: %v", err)
	}
	_, day, _ := seedSucceededGoogleSearchConsoleSyncState(t, store, site.ID, team)
	tenant, _, err := h.ctx.TenantStores.ResolveSiteStore(ctx, site.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := tenant.ReplaceSearchConsoleFacts(ctx, database.SearchConsoleFactScope{
		SiteID: site.ID, PropertyURI: uri, StartDate: day, EndDate: day,
	}, []database.SearchConsoleFactInput{{Date: day, Clicks: 3, Impressions: 10}}); err != nil {
		t.Fatal(err)
	}
	out = request(http.MethodGet, list, "", http.StatusBadGateway)
	if strings.Contains(out.Body.String(), "private provider error") || strings.Contains(out.Body.String(), partial.URI) {
		t.Fatal("property list exposed a partial result or raw provider error")
	}
	if got, err := store.GetGoogleSearchConsoleProperty(ctx, team, uri); err != nil || got == nil || got.PermissionLevel != original.PropertyPermissionLevel {
		t.Fatalf("failed refresh lost current property: %v", err)
	}
	if got, err := store.GetGoogleSearchConsoleProperty(ctx, team, partial.URI); err != nil || got != nil {
		t.Fatalf("published partial list: %v", err)
	}
	client.properties, client.listErr = nil, nil
	out = request(http.MethodGet, list, "", http.StatusOK)
	var empty api.GoogleSearchConsolePropertiesResponse
	if err := json.UnmarshalRead(out.Body, &empty); err != nil || empty.Properties == nil || len(empty.Properties) != 0 || out.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("expected an uncached empty list: %v", err)
	}
	request(http.MethodPut, mapping+"/property", payload, http.StatusBadRequest)
	out = request(http.MethodGet, mapping, "", http.StatusOK)
	var after api.GoogleSearchConsoleSiteMappingResponse
	if err := json.UnmarshalRead(out.Body, &after); err != nil || !after.Mapped || after.PropertyURI != uri || after.MappingRevision != original.MappingRevision || after.PropertyPermissionLevel != "" {
		t.Fatalf("empty list changed mapping or retained permission: %+v, %v", after, err)
	}
	out = request(http.MethodGet, "/api/sites/"+site.ID.String()+"/search-console/overview", "", http.StatusOK)
	var overview api.SearchConsoleOverview
	if err := json.UnmarshalRead(out.Body, &overview); err != nil || overview.Clicks != 3 || after.SyncStatus == nil || after.SyncStatus.State != "succeeded" {
		t.Fatalf("lost imported history or progress: %+v, %v", overview, err)
	}
	requireGoogleSearchConsoleAuditEntries(t, store, team, "google_search_console.properties_refreshed")
	request(http.MethodDelete, mapping+"/property", "", http.StatusOK)
}

func TestSearchConsoleRejectsLatePropertyList(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		change    string
		status    int
		successes int
		oldLevel  string
		newLevel  string
	}{
		{"disconnect", http.StatusPreconditionFailed, 0, "", ""},
		{"regrant", http.StatusPreconditionFailed, 1, "", "siteFullUser"},
		{"demotion", http.StatusForbidden, 0, "SITE_OWNER", ""},
	} {
		t.Run(tc.change, func(t *testing.T) {
			h, store, owner := setupUserSecurityTestEnv(t)
			defer store.Close()
			defer h.ctx.TenantStores.Close()
			ctx := t.Context()
			const old = "sc-domain:example.test"
			const fresh = "sc-domain:other.test"
			team, _ := seedGoogleSearchConsoleMappableSite(t, store, owner, "example.test", old)
			manager, err := store.CreateUserWithoutDefaultTenant(ctx, "manager@example.test", "unused")
			if err != nil {
				t.Fatal(err)
			}
			if err := store.AddTeamMember(ctx, team, manager, database.TenantRoleAdmin, owner); err != nil {
				t.Fatal(err)
			}
			if err := store.SetActiveTenantID(ctx, manager, team); err != nil {
				t.Fatal(err)
			}
			mux := googleSearchConsoleUserMux(h)
			list := func() *httptest.ResponseRecorder {
				out := httptest.NewRecorder()
				path := "/api/user/teams/" + team.String() + "/integrations/google-search-console/properties"
				mux.ServeHTTP(out, withTestUser(httptest.NewRequest(http.MethodGet, path, nil), manager))
				return out
			}
			client := &fakeSearchConsoleClient{properties: []searchconsole.Property{{URI: old, PermissionLevel: "siteOwner"}}}
			h.ctx.SearchConsole = client
			// These operations take the lifecycle lock while the first
			// provider call is in flight, before its response is available.
			client.onList = func() {
				if tc.change == "demotion" {
					if _, err := store.UpdateTeamMemberRole(ctx, team, owner, manager, database.TenantRoleMember); err != nil {
						t.Fatal(err)
					}
					return
				}
				if err := store.DisconnectGoogleSearchConsoleConnection(ctx, team, time.Now()); err != nil {
					t.Fatal(err)
				}
				if tc.change == "regrant" {
					if err := store.UpsertGoogleSearchConsoleConnection(ctx, database.GoogleSearchConsoleConnectionInput{TeamID: team, GoogleAccountID: "second"}); err != nil {
						t.Fatal(err)
					}
					h.ctx.SearchConsole = &fakeSearchConsoleClient{properties: []searchconsole.Property{{URI: fresh, PermissionLevel: "siteFullUser"}}}
					if out := list(); out.Code != http.StatusOK {
						t.Fatalf("new grant list status = %d", out.Code)
					}
				}
			}
			out := list()
			if out.Code != tc.status || strings.Contains(out.Body.String(), old) {
				t.Fatalf("late response status = %d, want %d without old URI", out.Code, tc.status)
			}
			if tc.status == http.StatusPreconditionFailed && !strings.Contains(out.Body.String(), `"code":"properties_changed"`) {
				t.Fatal("missing property refresh precondition code")
			}
			for uri, level := range map[string]string{old: tc.oldLevel, fresh: tc.newLevel} {
				got, err := store.GetGoogleSearchConsoleProperty(ctx, team, uri)
				if err != nil || (level == "" && got != nil) || (level != "" && (got == nil || got.PermissionLevel != level)) {
					t.Fatalf("expected %q permission %q after late reply, got %+v, %v", uri, level, got, err)
				}
			}
			entries, _, err := store.ListTeamAuditEntries(ctx, team, "google_search_console.properties_refreshed", 5, 0)
			if err != nil || len(entries) != tc.successes {
				t.Fatalf("successful lists = %d, want %d: %v", len(entries), tc.successes, err)
			}
		})
	}
}
