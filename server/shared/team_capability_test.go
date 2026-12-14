package shared

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"hitkeep/auth"
	"hitkeep/database"
	"hitkeep/testutil/testdb"
)

func TestHandlerConfigAuthHelpers(t *testing.T) {
	tests := []struct {
		name         string
		config       HandlerConfig
		requiresAuth bool
		allowsAPIKey bool
	}{
		{"explicit auth", HandlerConfig{RequireAuth: true}, true, false},
		{"instance permission", HandlerConfig{InstancePerm: auth.PermInstanceViewSystem}, true, true},
		{"site permission", HandlerConfig{SitePerm: auth.PermSiteView}, true, true},
		{"human-only permission", HandlerConfig{SitePerm: auth.PermSiteManageWebhooks, HumanOnly: true}, true, false},
		{"team capability", HandlerConfig{TeamCap: auth.CapTeamManageSettings}, true, false},
		{"active team capability", HandlerConfig{ActiveTeamCap: auth.CapTeamManageSettings}, true, false},
		{"oauth action", HandlerConfig{OAuthScope: "annotations:write"}, true, false},
		{"api client only", HandlerConfig{APIClientOnly: true}, false, false},
		{"open route", HandlerConfig{}, false, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.config.requiresUserAuth(); got != tc.requiresAuth {
				t.Fatalf("requiresUserAuth = %v, want %v", got, tc.requiresAuth)
			}
			if got := tc.config.allowsAPIKey(); got != tc.allowsAPIKey {
				t.Fatalf("allowsAPIKey = %v, want %v", got, tc.allowsAPIKey)
			}
		})
	}
}

func TestRequireTeamCapability(t *testing.T) {
	ctx := context.Background()
	store := newSharedTestStore(t)
	defer store.Close()

	ownerID, err := store.CreateUser(ctx, "team-cap-owner@example.test", "hash")
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	memberID, err := store.CreateUser(ctx, "team-cap-member@example.test", "hash")
	if err != nil {
		t.Fatalf("create member: %v", err)
	}
	teamID, err := store.GetActiveTenantID(ctx, ownerID)
	if err != nil {
		t.Fatalf("active tenant: %v", err)
	}
	if err := store.AddTeamMember(ctx, teamID, memberID, database.TenantRoleMember, ownerID); err != nil {
		t.Fatalf("add member: %v", err)
	}

	app := &Context{Store: store}
	nextCalled := false
	next := func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
		w.WriteHeader(http.StatusNoContent)
	}

	t.Run("allows matching team capability", func(t *testing.T) {
		nextCalled = false
		w := httptest.NewRecorder()
		req := teamRequest(ownerID, teamID.String())

		app.RequireTeamCapability(auth.CapTeamManageSettings)(next).ServeHTTP(w, req)

		if w.Code != http.StatusNoContent || !nextCalled {
			t.Fatalf("expected next handler, got status %d called=%v body=%q", w.Code, nextCalled, w.Body.String())
		}
	})

	t.Run("rejects missing auth context", func(t *testing.T) {
		nextCalled = false
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/user/teams/"+teamID.String(), nil)
		req.SetPathValue("id", teamID.String())

		app.RequireTeamCapability(auth.CapTeamViewMembers)(next).ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized || nextCalled {
			t.Fatalf("expected unauthorized without next handler, got status %d called=%v", w.Code, nextCalled)
		}
	})

	t.Run("rejects invalid team id", func(t *testing.T) {
		nextCalled = false
		w := httptest.NewRecorder()
		req := teamRequest(ownerID, "not-a-uuid")

		app.RequireTeamCapability(auth.CapTeamViewMembers)(next).ServeHTTP(w, req)

		if w.Code != http.StatusBadRequest || nextCalled {
			t.Fatalf("expected bad request without next handler, got status %d called=%v", w.Code, nextCalled)
		}
	})

	t.Run("rejects missing capability", func(t *testing.T) {
		nextCalled = false
		w := httptest.NewRecorder()
		req := teamRequest(memberID, teamID.String())

		app.RequireTeamCapability(auth.CapTeamArchive)(next).ServeHTTP(w, req)

		if w.Code != http.StatusForbidden || nextCalled {
			t.Fatalf("expected forbidden without next handler, got status %d called=%v", w.Code, nextCalled)
		}
	})
}

func TestRequireActiveTeamCapability(t *testing.T) {
	ctx := context.Background()
	store := newSharedTestStore(t)
	defer store.Close()

	ownerID, err := store.CreateUser(ctx, "active-cap-owner@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	memberID, err := store.CreateUser(ctx, "active-cap-member@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	teamID, err := store.GetActiveTenantID(ctx, ownerID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddTeamMember(ctx, teamID, memberID, database.TenantRoleMember, ownerID); err != nil {
		t.Fatal(err)
	}
	if err := store.SetActiveTenantID(ctx, memberID, teamID); err != nil {
		t.Fatal(err)
	}

	app := &Context{Store: store}
	next := func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }
	for _, tc := range []struct {
		name   string
		userID uuid.UUID
		want   int
	}{
		{"owner", ownerID, http.StatusNoContent},
		{"member", memberID, http.StatusForbidden},
		{"unauthenticated", uuid.Nil, http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/cloud/billing/state", nil)
			req = req.WithContext(context.WithValue(req.Context(), UserIDKey, tc.userID))
			w := httptest.NewRecorder()
			app.RequireActiveTeamCapability(auth.CapTeamManageSettings)(next).ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.want, w.Body.String())
			}
		})
	}
}

func TestRequirePermissionRequiresAPIClientSiteGrantBeforeInstanceBypass(t *testing.T) {
	ctx := context.Background()
	store := newSharedTestStore(t)
	defer store.Close()

	userID, err := store.CreateUser(ctx, "api-client-site-grant@example.test", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	site, err := store.CreateSite(ctx, userID, "api-client-site-grant.example.test")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	app := &Context{Store: store}
	next := func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}

	t.Run("human owner can still use instance site permission", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := sitePermissionRequest(userID, site.ID)

		app.RequirePermission(auth.PermSiteView)(next).ServeHTTP(w, req)

		if w.Code != http.StatusNoContent {
			t.Fatalf("expected human owner to pass, got status %d body=%q", w.Code, w.Body.String())
		}
	})

	t.Run("api client owner role without site grant is denied", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := sitePermissionRequest(userID, site.ID)
		req = req.WithContext(context.WithValue(req.Context(), APIClientAuthKey, &database.APIClientAuth{
			ClientID:     uuid.New(),
			UserID:       userID,
			InstanceRole: auth.InstanceOwner,
			SiteRoles:    map[uuid.UUID]auth.SiteRole{},
		}))

		app.RequirePermission(auth.PermSiteView)(next).ServeHTTP(w, req)

		if w.Code != http.StatusForbidden {
			t.Fatalf("expected api client without site grant to be denied, got status %d body=%q", w.Code, w.Body.String())
		}
	})

	t.Run("api client with site grant is allowed", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := sitePermissionRequest(userID, site.ID)
		req = req.WithContext(context.WithValue(req.Context(), APIClientAuthKey, &database.APIClientAuth{
			ClientID:     uuid.New(),
			UserID:       userID,
			InstanceRole: auth.InstanceOwner,
			SiteRoles: map[uuid.UUID]auth.SiteRole{
				site.ID: auth.SiteViewer,
			},
		}))

		app.RequirePermission(auth.PermSiteView)(next).ServeHTTP(w, req)

		if w.Code != http.StatusNoContent {
			t.Fatalf("expected api client with site grant to pass, got status %d body=%q", w.Code, w.Body.String())
		}
	})
}

func teamRequest(userID uuid.UUID, teamID string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/api/user/teams/"+teamID, nil)
	req.SetPathValue("id", teamID)
	return req.WithContext(context.WithValue(req.Context(), UserIDKey, userID))
}

func sitePermissionRequest(userID, siteID uuid.UUID) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/api/sites/"+siteID.String()+"/stats", nil)
	req.SetPathValue("id", siteID.String())
	return req.WithContext(context.WithValue(req.Context(), UserIDKey, userID))
}

func newSharedTestStore(t *testing.T) *database.Store {
	t.Helper()
	return testdb.Shared(t)
}

func TestAgentApprovalFollowsCurrentSiteOwnership(t *testing.T) {
	store := newSharedTestStore(t)
	ctx := t.Context()
	user, err := store.CreateUser(ctx, "agent-site@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, user, "agent-site.example.test")
	if err != nil {
		t.Fatal(err)
	}
	// Warm the separate ingestion cache, then simulate another writer.
	previous, err := store.GetSiteTenantID(ctx, site.ID)
	if err != nil {
		t.Fatal(err)
	}
	team, err := store.CreateTenant(ctx, user, "New team", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Exec(ctx, "UPDATE site_tenants SET tenant_id = ? WHERE site_id = ?", team.ID, site.ID); err != nil {
		t.Fatal(err)
	}
	app := &Context{Store: store}
	r := sitePermissionRequest(user, site.ID)
	r.Header.Set("X-HitKeep-Agent", "test")
	r.Header.Set("X-HitKeep-Agent-Team", previous.String())
	w := httptest.NewRecorder()
	if app.checkAgentSiteTeam(w, r) || w.Code != http.StatusConflict {
		t.Fatal("stale team approval survived a site transfer")
	}
	r.Header.Set("X-HitKeep-Agent-Team", team.ID.String())
	if !app.checkAgentSiteTeam(httptest.NewRecorder(), r) {
		t.Fatal("current team approval refused")
	}
}

func TestRequireActiveTeamCapabilityAgentContext(t *testing.T) {
	store := newSharedTestStore(t)
	user, err := store.CreateUser(t.Context(), "agent-team-owner@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	team, err := store.GetActiveTenantID(t.Context(), user)
	if err != nil {
		t.Fatal(err)
	}
	app := &Context{Store: store}
	next := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }
	for _, tc := range []struct {
		name, expected string
		marked         bool
		want           int
	}{
		{"unmarked stale header", uuid.New().String(), false, 204},
		{"matching", team.String(), true, 204},
		{"changed team", uuid.New().String(), true, 409},
		{"missing team", "", true, 409},
		{"malformed", "invalid", true, 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/api/cloud/billing/state", nil)
			r = r.WithContext(context.WithValue(r.Context(), UserIDKey, user))
			r.Header.Set("X-HitKeep-Agent-Team", tc.expected)
			if tc.marked {
				r.Header.Set("X-HitKeep-Agent", "webmcp")
			}
			w := httptest.NewRecorder()
			app.RequireActiveTeamCapability(auth.CapTeamManageSettings)(next).ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestAgentExplicitResourcesStayOnApprovedTeam(t *testing.T) {
	store := newSharedTestStore(t)
	user, err := store.CreateUser(t.Context(), "agent-explicit-owner@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	approved, err := store.GetActiveTenantID(t.Context(), user)
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.CreateTenant(t.Context(), user, "Other administered team", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetActiveTenantID(t.Context(), user, other.ID); err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(t.Context(), user, "other-approved-team.example.test")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateInstanceRole(t.Context(), user, auth.InstanceOwner, user); err != nil {
		t.Fatal(err)
	}
	app := &Context{Store: store}
	next := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }
	for _, expected := range []uuid.UUID{approved, other.ID} {
		want := 409
		if expected == other.ID {
			want = 204
		}
		for _, strict := range []bool{false, true} {
			r := sitePermissionRequest(user, site.ID)
			r.Header.Set("X-HitKeep-Agent", "webmcp")
			r.Header.Set("X-HitKeep-Agent-Team", expected.String())
			w := httptest.NewRecorder()
			if strict {
				app.RequireSiteOrInstancePermission(auth.PermSiteManageData, auth.PermInstanceManageImports)(next)(w, r)
			} else {
				app.RequirePermission(auth.PermSiteView)(next)(w, r)
			}
			if w.Code != want {
				t.Fatalf("site strict=%v: got %d want %d", strict, w.Code, want)
			}
		}
		r := teamRequest(user, other.ID.String())
		r.Header.Set("X-HitKeep-Agent", "webmcp")
		r.Header.Set("X-HitKeep-Agent-Team", expected.String())
		w := httptest.NewRecorder()
		app.RequireTeamCapability(auth.CapTeamArchive)(next)(w, r)
		if w.Code != want {
			t.Fatalf("team: got %d want %d", w.Code, want)
		}
	}
}
