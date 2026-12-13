//go:build billing

package admin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"hitkeep/auth"
)

func TestCloudSetupActivationView(t *testing.T) {
	t.Parallel()
	h, _, _, _, admin, user := setupSystemTestEnv(t)
	h.ctx.Config.CloudHosted = true
	view := h.ctx.RequirePermission(auth.PermInstanceViewActivation)(h.handleGetActivation())
	request := func(id uuid.UUID, query string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/admin/system/activation?"+query, nil)
		w := httptest.NewRecorder()
		view(w, withAdminTestUser(req, id))
		return w
	}
	if w := request(user, "view=cloud_setup"); w.Code != http.StatusForbidden {
		t.Fatalf("ordinary user received %d", w.Code)
	}
	for _, query := range []string{"view=other", "view=%ZZ", "view=cloud_setup&team=one", "view=cloud_setup&view=cloud_setup"} {
		if w := request(admin, query); w.Code != http.StatusBadRequest {
			t.Fatalf("query %s received %d", query, w.Code)
		}
	}
	for _, jurisdiction := range []string{"US", "EU", "unknown"} {
		h.ctx.Config.CloudJurisdiction = jurisdiction
		if jurisdiction == "unknown" {
			h.ctx.Config.CloudJurisdiction = ""
		}
		w := request(admin, "view=cloud_setup")
		want := `{"jurisdiction":"` + jurisdiction + `","source":"unknown","cohorts":[]}`
		if w.Code != http.StatusOK || w.Body.String() != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("expected only aggregate fields, got %d %s", w.Code, w.Body.String())
		}
	}
	h.ctx.Store = nil
	w := httptest.NewRecorder()
	h.handleGetActivation()(w, httptest.NewRequest(http.MethodGet, "/api/admin/system/activation?view=cloud_setup", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected unavailable control store, got %d", w.Code)
	}
}
