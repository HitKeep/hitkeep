package imports

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/importables/ga4"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
)

func TestGA4OAuthSiteTransferLeavesNoImport(t *testing.T) {
	_, store, site := setupImportHandlerTest(t)
	defer store.Close()

	job, release, err := store.BeginGA4OAuthImport(t.Context(), site.ID, uuid.New(), site.UserID, "unrelated-team")
	release()
	if !errors.Is(err, database.ErrSiteAccessDenied) || job != nil {
		t.Fatalf("expected site transfer to stop import, got %v, %v", job, err)
	}
	if jobs, err := store.ListSiteImports(t.Context(), site.ID); err != nil || len(jobs) != 0 {
		t.Fatalf("unexpected import history after transfer: %v %v", jobs, err)
	}
}

func TestGA4OAuthConnectCallbackAndImportFlow(t *testing.T) {
	h, store, site := setupImportHandlerTest(t)
	defer store.Close()

	h.ctx.AuthState = shared.NewAuthStateStore()
	h.ctx.Config.PublicURL = "https://analytics.example.com"
	h.ctx.Config.GoogleSearchConsoleClientID = "gsc-shared-id"
	h.ctx.Config.GoogleSearchConsoleClientSecret = "gsc-shared-secret"

	googleMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/token":
			_, _ = w.Write([]byte(`{"access_token":"ga4-tok","expires_in":3600,"token_type":"Bearer","scope":"https://www.googleapis.com/auth/analytics.readonly"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/admin/accountSummaries":
			_, _ = w.Write([]byte(`{"accountSummaries":[{"displayName":"Acme","propertySummaries":[{"property":"properties/987654","displayName":"Acme Web"}]}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/admin/properties/987654":
			_, _ = w.Write([]byte(`{"displayName":"Acme Web","timeZone":"UTC"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/admin/properties/987654/dataStreams":
			_, _ = w.Write([]byte(`{"dataStreams":[{"name":"properties/987654/dataStreams/123456","type":"WEB_DATA_STREAM","displayName":"Main","webStreamData":{"defaultUri":"https://example.com"}}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/data/properties/987654:runReport":
			buf := make([]byte, 4096)
			n, _ := r.Body.Read(buf)
			raw := string(buf[:n])
			if strings.Contains(raw, `"pagePath"`) {
				_, _ = w.Write([]byte(`{"rows":[{"dimensionValues":[{"value":"20260401"},{"value":"/"}],"metricValues":[{"value":"10"},{"value":"12"},{"value":"20"},{"value":"0.25"},{"value":"100"}]}],"rowCount":1}`))
			} else if !strings.Contains(raw, `"landingPage"`) && !strings.Contains(raw, `"sessionSource"`) && !strings.Contains(raw, `"country"`) && !strings.Contains(raw, `"browser"`) && !strings.Contains(raw, `"operatingSystem"`) && !strings.Contains(raw, `"deviceCategory"`) {
				_, _ = w.Write([]byte(`{"rows":[{"dimensionValues":[{"value":"20260401"}],"metricValues":[{"value":"10"},{"value":"12"},{"value":"20"},{"value":"0.25"},{"value":"100"}]}],"rowCount":1}`))
			} else {
				_, _ = w.Write([]byte(`{"rows":[],"rowCount":0}`))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer googleMock.Close()

	h.ga4Client = ga4.NewOAuthClient(ga4.OAuthConfig{
		ClientID:     "gsc-shared-id",
		ClientSecret: "gsc-shared-secret",
		AuthURL:      googleMock.URL + "/auth",
		TokenURL:     googleMock.URL + "/token",
		AdminBaseURL: googleMock.URL + "/admin",
		DataBaseURL:  googleMock.URL + "/data",
		HTTPClient:   googleMock.Client(),
	})

	userID := site.UserID
	withUser := func(req *http.Request) *http.Request {
		return req.WithContext(context.WithValue(req.Context(), shared.UserIDKey, userID))
	}

	// 1. Status initially configured, disconnected
	w := httptest.NewRecorder()
	req := withUser(httptest.NewRequest(http.MethodGet, "/", nil))
	req.SetPathValue("id", site.ID.String())
	h.handleGA4OAuthStatus().ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"configured":true`) || !strings.Contains(w.Body.String(), `"connected":false`) {
		t.Fatalf("unexpected initial status: %d %s", w.Code, w.Body.String())
	}

	// 2. Connect returns Google OAuth URL with state
	w = httptest.NewRecorder()
	req = withUser(httptest.NewRequest(http.MethodPost, "/", nil))
	req.SetPathValue("id", site.ID.String())
	h.handleGA4OAuthConnect().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("connect failed: %d %s", w.Code, w.Body.String())
	}
	var connectResp struct {
		AuthURL string `json:"auth_url"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &connectResp); err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(connectResp.AuthURL)
	if err != nil {
		t.Fatal(err)
	}
	if scopes := parsed.Query()["scope"]; len(scopes) != 1 || scopes[0] != "https://www.googleapis.com/auth/analytics.readonly" {
		t.Fatalf("unexpected GA4 permissions: %v", scopes)
	}
	state := parsed.Query().Get("state")
	if state == "" {
		t.Fatalf("expected OAuth state in %q", connectResp.AuthURL)
	}

	// 3. Callback exchanges code and stores short-lived token
	w = httptest.NewRecorder()
	req = withUser(httptest.NewRequest(http.MethodGet, ga4OAuthCallbackPath+"?code=abc&state="+url.QueryEscape(state), nil))
	h.handleGA4OAuthCallback().ServeHTTP(w, req)
	if w.Code != http.StatusSeeOther || !strings.Contains(w.Header().Get("Location"), "ga4_oauth=connected") {
		t.Fatalf("unexpected callback redirect: %d %s", w.Code, w.Header().Get("Location"))
	}

	// 4. List properties
	w = httptest.NewRecorder()
	req = withUser(httptest.NewRequest(http.MethodGet, "/", nil))
	req.SetPathValue("id", site.ID.String())
	h.handleGA4OAuthProperties().ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"property_id":"987654"`) {
		t.Fatalf("list properties failed: %d %s", w.Code, w.Body.String())
	}

	// 5. Property streams
	w = httptest.NewRecorder()
	req = withUser(httptest.NewRequest(http.MethodGet, "/", nil))
	req.SetPathValue("id", site.ID.String())
	req.SetPathValue("propertyID", "987654")
	h.handleGA4OAuthPropertyDetails().ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"stream_id":"123456"`) {
		t.Fatalf("property details failed: %d %s", w.Code, w.Body.String())
	}

	// 6. Import into HitKeep analytics tables
	w = httptest.NewRecorder()
	req = withUser(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"property_id":"987654","host":"example.com","from":"2026-04-01","to":"2026-04-07"}`)))
	req.SetPathValue("id", site.ID.String())
	h.handleGA4OAuthImport().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GA4 OAuth import failed: %d %s", w.Code, w.Body.String())
	}
	var job api.ImportJob
	if err := json.Unmarshal(w.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	if job.ID == uuid.Nil || job.Status != "completed" || job.RowsImported < 2 || job.SourceHash == "" || len(job.Files) != 0 || job.BytesTotal != 0 {
		t.Fatalf("unexpected completed import job: %+v", job)
	}

	w = httptest.NewRecorder()
	req = withUser(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"property_id":"987654","host":"EXAMPLE.COM","from":"2026-04-01","to":"2026-04-07"}`)))
	req.SetPathValue("id", site.ID.String())
	h.handleGA4OAuthImport().ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("duplicate import: %d %s", w.Code, w.Body.String())
	}

	// 7. Disconnect clears token
	w = httptest.NewRecorder()
	req = withUser(httptest.NewRequest(http.MethodDelete, "/", nil))
	req.SetPathValue("id", site.ID.String())
	h.handleGA4OAuthDisconnect().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("disconnect failed: %d", w.Code)
	}
	if _, ok := h.ctx.AuthState.GetGA4OAuthToken(userID, site.ID); ok {
		t.Fatal("expected GA4 token to be deleted on disconnect")
	}
}
