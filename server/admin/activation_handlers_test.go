package admin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"hitkeep/config"
	"hitkeep/server/shared"
)

func TestCloudSetupUnavailableSelfHosted(t *testing.T) {
	t.Parallel()
	h := &handler{ctx: &shared.Context{Config: &config.Config{}}}
	w := httptest.NewRecorder()
	h.handleGetActivation()(w, httptest.NewRequest(http.MethodGet, "/api/admin/system/activation?view=cloud_setup", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("self-hosted setup report returned %d", w.Code)
	}
}
