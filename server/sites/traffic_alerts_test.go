package sites

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"hitkeep/auth"
	"hitkeep/database"
	"hitkeep/entitlements"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
)

func TestTrafficAlertPatchContract(t *testing.T) {
	h, store, _ := setupTestEnv(t)
	ctx := t.Context()
	owner, err := store.CreateUser(ctx, "alert-manager@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	team, err := store.CreateTenant(ctx, owner, "Alert settings", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetActiveTenantID(ctx, owner, team.ID); err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, owner, "alert-settings.example.test")
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.CreateUser(ctx, "other-account@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/sites/" + site.ID.String() + "/traffic-alerts"
	mux := http.NewServeMux()
	Register(mux, h.ctx)
	guarded := h.ctx.RequirePermission(auth.PermSiteManageData)(h.trafficAlerts)
	call := func(method, body string, user uuid.UUID, client *database.APIClientAuth, want int) database.TrafficAlertRule {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		rec := httptest.NewRecorder()
		if user == uuid.Nil {
			mux.ServeHTTP(rec, req)
		} else {
			req.SetPathValue("id", site.ID.String())
			req = req.WithContext(context.WithValue(req.Context(), shared.UserIDKey, user))
			if client != nil {
				req = req.WithContext(context.WithValue(req.Context(), shared.APIClientAuthKey, client))
			}
			guarded.ServeHTTP(rec, req)
		}
		if rec.Code != want {
			t.Fatalf("%s: got %d, want %d", method, rec.Code, want)
		}
		var result struct {
			Rule database.TrafficAlertRule `json:"rule"`
		}
		if want == http.StatusOK {
			if err := json.UnmarshalRead(rec.Body, &result); err != nil {
				t.Fatal(err)
			}
		}
		return result.Rule
	}

	patch := func(body string, status int) database.TrafficAlertRule {
		t.Helper()
		return call(http.MethodPatch, body, owner, nil, status)
	}
	want := database.TrafficAlertRule{Enabled: true, Spike: true, Drop: true, Outage: true}
	if got := patch(`{"enabled":true,"notify_email":false}`, http.StatusOK); got != want {
		t.Fatalf("initial patch: %+v", got)
	}
	want.Drop = false
	if got := patch(`{"drop_enabled":false}`, http.StatusOK); got != want {
		t.Fatalf("editing a detector changed delivery settings: %+v", got)
	}
	for _, body := range []string{
		"", "null", "{}", "[]", `{"enabled":null}`, `{"enabled":false,"notify_email":null}`,
		`{"enabled":false,"unknown":true}`, `{"enabled":"false"}`, `{"enabled":1}`,
		`{"enabled":true,"enabled":false}`, `{"enabled":false}{}`, strings.Repeat(" ", 4096) + `{"enabled":false}`,
	} {
		patch(body, http.StatusBadRequest)
	}
	for _, method := range []string{http.MethodPut, http.MethodPatch} {
		const body = `{"notify_email":true}`
		call(method, body, uuid.Nil, nil, http.StatusUnauthorized)
		call(method, body, other, nil, http.StatusForbidden)
		client := &database.APIClientAuth{UserID: owner, InstanceRole: auth.InstanceUser}
		call(method, body, owner, client, http.StatusForbidden)
		client.SiteRoles = map[uuid.UUID]auth.SiteRole{site.ID: auth.SiteViewer}
		call(method, body, owner, client, http.StatusForbidden)
		h.ctx.Config.CloudHosted = true
		h.ctx.Entitlements = entitlements.NewStaticProvider(entitlements.Entitlements{}, entitlements.PlanInfo{})
		call(method, body, owner, nil, http.StatusForbidden)
		h.ctx.Config.CloudHosted = false
	}
	if got := call(http.MethodGet, "", owner, nil, http.StatusOK); got != want {
		t.Fatalf("rejected write changed settings: %+v", got)
	}
	if got := call(http.MethodPut, `{"notify_webhook":true}`, owner, nil, http.StatusOK); got != (database.TrafficAlertRule{Webhook: true}) {
		t.Fatalf("PUT stopped replacing the complete rule: %+v", got)
	}
}
