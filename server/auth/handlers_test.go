package auth

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/auth"
	"hitkeep/config"
	"hitkeep/database"
	"hitkeep/entitlements"
	json "hitkeep/jsonapi"
	"hitkeep/mailer"
	"hitkeep/security"
	"hitkeep/server/shared"
	"hitkeep/testutil"
	"hitkeep/testutil/testdb"
)

type authTestMailDriver struct {
	subject  string
	htmlBody string
	textBody string
	sendErr  error
}

func (d *authTestMailDriver) Send(message mailer.Message) error {
	subject, htmlBody, textBody := message.Subject, message.HTML, message.Text
	d.subject = subject
	d.htmlBody = htmlBody
	d.textBody = textBody
	return d.sendErr
}

func (d *authTestMailDriver) Close() error { return nil }

func extractMagicLinkToken(t *testing.T, body string) string {
	t.Helper()

	const prefix = "/api/auth/mfa/email-link/verify?token="
	idx := strings.Index(body, prefix)
	if idx == -1 {
		t.Fatalf("expected magic link in body, got:\n%s", body)
	}

	start := idx + len(prefix)
	token := body[start:]
	for i, r := range token {
		if r == '\n' || r == '\r' || r == ' ' {
			token = token[:i]
			break
		}
	}
	if _, err := uuid.Parse(token); err != nil {
		t.Fatalf("expected valid magic link token, got %q: %v", token, err)
	}
	return token
}

func setupAuthTestEnv(t *testing.T) (*handler, *database.Store) {
	t.Helper()

	store := testdb.Shared(t)

	conf := &config.Config{
		PublicURL: "http://localhost:8080",
		JWTSecret: "test-secret",
	}

	ctx := &shared.Context{
		Store:     store,
		Config:    conf,
		AuthState: shared.NewAuthStateStore(),
	}

	return &handler{ctx: ctx}, store
}

func TestHandleCreateInitialUser(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	body, err := json.Marshal(map[string]string{
		"email":      "admin@example.com",
		"password":   "password123",
		"given_name": "Ada",
		"last_name":  "Lovelace",
	})
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/initial-user", bytes.NewReader(body))
	w := httptest.NewRecorder()
	handle := h.handleCreateInitialUser()
	handle.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected status %d, got %d", http.StatusCreated, w.Code)
	}

	var resp map[string]string
	if err := json.UnmarshalRead(w.Body, &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp["token"] == "" {
		t.Fatalf("expected token in response")
	}

	count, err := store.GetUserCount(context.Background())
	if err != nil {
		t.Fatalf("failed to count users: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 user, got %d", count)
	}

	user, err := store.GetUserByEmail(context.Background(), "admin@example.com")
	if err != nil {
		t.Fatalf("failed to fetch created user: %v", err)
	}
	if user == nil {
		t.Fatalf("expected created user to exist")
	}
	if user.GivenName != "Ada" || user.LastName != "Lovelace" {
		t.Fatalf("expected given/last name to be persisted, got %+v", user)
	}

	defaultTenantID, err := store.GetDefaultTenantID(context.Background())
	if err != nil {
		t.Fatalf("failed to get default tenant: %v", err)
	}
	defaultTenant, err := store.GetTenant(context.Background(), defaultTenantID)
	if err != nil {
		t.Fatalf("failed to fetch default tenant: %v", err)
	}
	if defaultTenant == nil {
		t.Fatalf("expected default tenant to exist")
	}
	if defaultTenant.Name != "Ada's Team" {
		t.Fatalf("expected default tenant name %q, got %q", "Ada's Team", defaultTenant.Name)
	}

	// Second call should be blocked once setup is complete.
	req2 := httptest.NewRequest(http.MethodPost, "/api/initial-user", bytes.NewReader(body))
	w2 := httptest.NewRecorder()
	handle.ServeHTTP(w2, req2)
	if w2.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d", http.StatusForbidden, w2.Code)
	}
}

func TestHandleSSOAvailabilityReflectsEnabledTeamConfiguration(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()
	instanceOwnerID, err := store.CreateUser(context.Background(), "sso-instance-owner@example.com", "hash")
	if err != nil {
		t.Fatalf("create instance owner: %v", err)
	}
	userID, err := store.CreateUserWithoutDefaultTenant(context.Background(), "sso-availability@example.com", "hash")
	if err != nil {
		t.Fatalf("create regular team owner: %v", err)
	}
	team, err := store.CreateTenant(context.Background(), userID, "SSO availability team", "")
	if err != nil {
		t.Fatalf("create team: %v", err)
	}
	teamID := team.ID

	req := httptest.NewRequest(http.MethodGet, "/api/auth/sso", nil)
	w := httptest.NewRecorder()
	h.handleSSOAvailability().ServeHTTP(w, req)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"enabled":false}` {
		t.Fatalf("expected SSO to be unavailable, status=%d body=%s", w.Code, w.Body.String())
	}

	if err := store.UpsertTeamSSOConfig(context.Background(), database.TeamSSOConfig{
		TeamID:                teamID,
		ProviderType:          "oidc",
		IssuerURL:             "https://id.example.com",
		ClientID:              "hitkeep",
		ClientSecretEncrypted: "v1.encrypted",
		AllowedDomains:        []string{"example.com"},
		EmailClaim:            "email",
		DisplayNameClaim:      "name",
		Enabled:               true,
	}); err != nil {
		t.Fatalf("save SSO config: %v", err)
	}

	w = httptest.NewRecorder()
	h.handleSSOAvailability().ServeHTTP(w, req)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"enabled":true}` {
		t.Fatalf("expected SSO to be available, status=%d body=%s", w.Code, w.Body.String())
	}

	h.ctx.Config.CloudHosted = true
	h.ctx.Entitlements = entitlements.NewStaticProvider(entitlements.Entitlements{}, entitlements.PlanInfo{Code: "pro", Name: "Pro"})
	w = httptest.NewRecorder()
	h.handleSSOAvailability().ServeHTTP(w, req)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"enabled":false}` {
		t.Fatalf("expected non-Business cloud SSO to be unavailable, status=%d body=%s", w.Code, w.Body.String())
	}

	// Operator-owned teams remain eligible even when the configured plan is Pro.
	operatorTeamID, err := store.GetActiveTenantID(context.Background(), instanceOwnerID)
	if err != nil {
		t.Fatalf("load operator-owned team: %v", err)
	}
	if err := store.UpsertTeamSSOConfig(context.Background(), database.TeamSSOConfig{
		TeamID:                teamID,
		ProviderType:          "oidc",
		IssuerURL:             "https://id.example.com",
		ClientID:              "hitkeep",
		ClientSecretEncrypted: "v1.encrypted",
		AllowedDomains:        []string{"example.com"},
		EmailClaim:            "email",
		DisplayNameClaim:      "name",
		Enabled:               false,
	}); err != nil {
		t.Fatalf("disable regular team SSO config: %v", err)
	}
	if err := store.UpsertTeamSSOConfig(context.Background(), database.TeamSSOConfig{
		TeamID:                operatorTeamID,
		ProviderType:          "oidc",
		IssuerURL:             "https://id.example.com",
		ClientID:              "hitkeep",
		ClientSecretEncrypted: "v1.encrypted",
		AllowedDomains:        []string{"operator.example.com"},
		EmailClaim:            "email",
		DisplayNameClaim:      "name",
		Enabled:               true,
	}); err != nil {
		t.Fatalf("save operator-owned team SSO config: %v", err)
	}
	w = httptest.NewRecorder()
	h.handleSSOAvailability().ServeHTTP(w, req)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"enabled":true}` {
		t.Fatalf("expected operator-owned Pro SSO to be available, status=%d body=%s", w.Code, w.Body.String())
	}

	h.ctx.Entitlements = entitlements.NewStaticProvider(entitlements.Entitlements{AllowSSO: true}, entitlements.PlanInfo{Code: "business", Name: "Business"})
	w = httptest.NewRecorder()
	h.handleSSOAvailability().ServeHTTP(w, req)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"enabled":true}` {
		t.Fatalf("expected Business cloud SSO to be available, status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestHandleCreateInitialUserUsesAcceptLanguageForDefaultTeamName(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	body, err := json.Marshal(map[string]string{
		"email":      "ana@example.com",
		"password":   "password123",
		"given_name": "Ana",
		"last_name":  "García",
	})
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/initial-user", bytes.NewReader(body))
	req.Header.Set("Accept-Language", "es-ES,es;q=0.9,en;q=0.4")
	w := httptest.NewRecorder()
	h.handleCreateInitialUser().ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected status %d, got %d: %s", http.StatusCreated, w.Code, w.Body.String())
	}

	defaultTenantID, err := store.GetDefaultTenantID(context.Background())
	if err != nil {
		t.Fatalf("failed to get default tenant: %v", err)
	}
	defaultTenant, err := store.GetTenant(context.Background(), defaultTenantID)
	if err != nil {
		t.Fatalf("failed to fetch default tenant: %v", err)
	}
	if defaultTenant == nil {
		t.Fatalf("expected default tenant to exist")
	}
	if defaultTenant.Name != "Equipo de Ana" {
		t.Fatalf("expected default tenant name %q, got %q", "Equipo de Ana", defaultTenant.Name)
	}
}

func TestHandleCreateInitialUserRejectsManagedCloudBootstrap(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()
	h.ctx.Config.CloudHosted = true

	body, err := json.Marshal(map[string]string{
		"email":    "admin@example.com",
		"password": "password123",
	})
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/initial-user", bytes.NewReader(body))
	w := httptest.NewRecorder()
	h.handleCreateInitialUser().ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected status %d, got %d", http.StatusNotFound, w.Code)
	}
}

func TestHandleLogin(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	hashed, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	userID, err := store.CreateUser(context.Background(), "user@example.com", hashed)
	if err != nil {
		t.Fatalf("failed to create user: %v", err)
	}
	if userID == uuid.Nil {
		t.Fatalf("expected valid user ID")
	}

	h.ctx.Config.PublicURL = "https://example.test"
	prior, err := store.CreateUser(t.Context(), "prior@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	old, err := store.CreateRememberMeToken(t.Context(), prior)
	if err != nil {
		t.Fatal(err)
	}
	otherDevice, err := store.CreateRememberMeToken(t.Context(), prior)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("invalid credentials", func(t *testing.T) {
		body, _ := json.Marshal(map[string]any{
			"email":    "user@example.com",
			"password": "wrongpass",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(body))
		req.AddCookie(&http.Cookie{Name: auth.RememberMeCookieName, Value: old})
		w := httptest.NewRecorder()
		h.handleLogin().ServeHTTP(w, req)

		if owner, err := store.ValidateRememberMeToken(t.Context(), old); err != nil || owner != prior || len(w.Result().Cookies()) != 0 {
			t.Fatalf("failed login changed remembered session: %v", err)
		}
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected status %d, got %d", http.StatusUnauthorized, w.Code)
		}
	})

	t.Run("success", func(t *testing.T) {
		body, _ := json.Marshal(map[string]any{
			"email":    "user@example.com",
			"password": "password123",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(body))
		req.AddCookie(&http.Cookie{Name: auth.RememberMeCookieName, Value: old})
		w := httptest.NewRecorder()
		h.handleLogin().ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected status %d, got %d", http.StatusOK, w.Code)
		}

		assertUncheckedLogin(t, h, w, userID, old)
		if owner, err := store.ValidateRememberMeToken(t.Context(), otherDevice); err != nil || owner != prior {
			t.Fatalf("unrelated device lost its session: %v", err)
		}

		// With the short-lived JWT gone, even a replay of the old cookie must fail.
		replay := httptest.NewRequest(http.MethodGet, "/api/auth/session", nil)
		replay.AddCookie(&http.Cookie{Name: auth.RememberMeCookieName, Value: old})
		out := httptest.NewRecorder()
		h.ctx.RequireAuth(false, h.handleGetSession())(out, replay)
		if out.Code != http.StatusUnauthorized || len(out.Result().Cookies()) != 0 {
			t.Fatal("stale request restored the previous account or overwrote new cookies")
		}
	})
}

func assertUncheckedLogin(t *testing.T, h *handler, w *httptest.ResponseRecorder, id uuid.UUID, old string) {
	t.Helper()
	var issued, cleared bool
	for _, cookie := range w.Result().Cookies() {
		switch cookie.Name {
		case auth.CookieName:
			owner, err := auth.ValidateToken(cookie.Value, h.ctx.Config.JWTSecret, h.ctx.Config.PublicURL)
			issued = err == nil && owner == id
		case auth.RememberMeCookieName:
			cleared = cookie.Value == "" && cookie.MaxAge < 0 && cookie.Expires.Before(time.Now()) &&
				cookie.Path == "/" && cookie.HttpOnly && cookie.SameSite == http.SameSiteLaxMode &&
				cookie.Secure == auth.CookieSecure(h.ctx.Config.PublicURL)
		}
	}
	if !issued || !cleared {
		t.Fatalf("unchecked login issued JWT=%v expired remember cookie=%v", issued, cleared)
	}
	if owner, err := h.ctx.Store.ValidateRememberMeToken(t.Context(), old); err != nil || owner != uuid.Nil {
		t.Fatalf("previous token still active after login: %v", err)
	}
}

func TestHandleChangePassword(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	hashed, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	userID, err := store.CreateUser(context.Background(), "user@example.com", hashed)
	if err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	t.Run("wrong current password", func(t *testing.T) {
		body, _ := json.Marshal(map[string]string{
			"current_password": "wrongpass",
			"new_password":     "newpassword123",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/user/password", bytes.NewReader(body))
		req = req.WithContext(context.WithValue(req.Context(), shared.UserIDKey, userID))
		w := httptest.NewRecorder()
		h.handleChangePassword().ServeHTTP(w, req)

		if w.Code != http.StatusForbidden {
			t.Fatalf("expected status %d, got %d", http.StatusForbidden, w.Code)
		}
	})

	t.Run("success", func(t *testing.T) {
		body, _ := json.Marshal(map[string]string{
			"current_password": "password123",
			"new_password":     "newpassword123",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/user/password", bytes.NewReader(body))
		req = req.WithContext(context.WithValue(req.Context(), shared.UserIDKey, userID))
		w := httptest.NewRecorder()
		h.handleChangePassword().ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected status %d, got %d", http.StatusOK, w.Code)
		}

		user, err := store.GetUserByID(context.Background(), userID)
		if err != nil {
			t.Fatalf("failed to load user: %v", err)
		}
		if user == nil {
			t.Fatalf("expected user")
		}
		match, err := verifyPassword("newpassword123", user.Password)
		if err != nil {
			t.Fatalf("failed to verify password: %v", err)
		}
		if !match {
			t.Fatalf("expected password to be updated")
		}
	})
}

func TestHandleLogout(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	hashed, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	userID, err := store.CreateUser(context.Background(), "user@example.com", hashed)
	if err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	token, err := store.CreateRememberMeToken(context.Background(), userID)
	if err != nil {
		t.Fatalf("failed to create remember me token: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/logout", nil)
	req.AddCookie(&http.Cookie{Name: auth.RememberMeCookieName, Value: token})
	w := httptest.NewRecorder()
	h.handleLogout().ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, w.Code)
	}

	for _, name := range []string{auth.CookieName, auth.RememberMeCookieName} {
		if !slices.ContainsFunc(w.Result().Cookies(), func(c *http.Cookie) bool {
			return c.Name == name && c.Value == "" && c.Expires.Before(time.Now())
		}) {
			t.Errorf("explicit logout did not clear %s", name)
		}
	}

	// Token should be deleted after logout.
	validatedUser, err := store.ValidateRememberMeToken(context.Background(), token)
	if err != nil {
		t.Fatalf("failed to validate remember me token: %v", err)
	}
	if validatedUser != uuid.Nil {
		t.Fatalf("expected remember me token to be deleted")
	}
}

func TestHandleGetSession(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()
	h.ctx.Config.AuthSessionMinutes = 30
	h.ctx.Config.AuthSessionWarningSeconds = 90

	expiresAt := time.Now().UTC().Add(30 * time.Minute)
	issuedAt := time.Now().UTC()
	req := httptest.NewRequest(http.MethodGet, "/api/auth/session", nil)
	req = req.WithContext(context.WithValue(req.Context(), shared.AuthSessionKey, shared.AuthSessionContext{
		ExpiresAt: expiresAt,
		IssuedAt:  issuedAt,
	}))
	w := httptest.NewRecorder()

	h.handleGetSession().ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	var resp api.AuthSession
	if err := json.UnmarshalRead(w.Body, &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.DurationSeconds != 1800 {
		t.Fatalf("expected 1800 duration seconds, got %d", resp.DurationSeconds)
	}
	if resp.WarningSeconds != 90 {
		t.Fatalf("expected 90 warning seconds, got %d", resp.WarningSeconds)
	}
	if !resp.Extendable || !resp.TimingAdjustable {
		t.Fatalf("expected extendable timing-adjustable session, got %+v", resp)
	}
}

func TestHandleGetSessionReflectsRememberMe(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()
	h.ctx.Config.AuthRememberMeDays = 14

	userID, err := store.CreateUser(context.Background(), "remembered-session@example.com", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	rememberToken, _, err := store.CreateRememberMeSessionWithDuration(context.Background(), userID, h.ctx.Config.AuthRememberMeDuration())
	if err != nil {
		t.Fatalf("create remember me token: %v", err)
	}

	expiresAt := time.Now().UTC().Add(30 * time.Minute)
	req := httptest.NewRequest(http.MethodGet, "/api/auth/session", nil)
	req.AddCookie(&http.Cookie{Name: auth.RememberMeCookieName, Value: rememberToken})
	ctx := context.WithValue(req.Context(), shared.UserIDKey, userID)
	ctx = context.WithValue(ctx, shared.AuthSessionKey, shared.AuthSessionContext{
		ExpiresAt: expiresAt,
		IssuedAt:  time.Now().UTC(),
	})
	req = req.WithContext(ctx)
	w := httptest.NewRecorder()

	h.handleGetSession().ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	var resp api.AuthSession
	if err := json.UnmarshalRead(w.Body, &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !resp.Remembered {
		t.Fatalf("expected remembered session, got %+v", resp)
	}
	if resp.RememberMeDurationDays != 14 {
		t.Fatalf("expected configured remember me duration in response, got %d", resp.RememberMeDurationDays)
	}
	if resp.RememberExpiresAt == nil || time.Until(*resp.RememberExpiresAt) < 13*24*time.Hour {
		t.Fatalf("expected remember me expiry around 14 days, got %+v", resp.RememberExpiresAt)
	}
}

func TestHandleExtendSessionIssuesConfiguredCookie(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()
	h.ctx.Config.AuthSessionMinutes = 30
	h.ctx.Config.AuthSessionWarningSeconds = 90

	userID, err := store.CreateUser(context.Background(), "session@example.com", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auth/session/extend", nil)
	req = req.WithContext(context.WithValue(req.Context(), shared.UserIDKey, userID))
	w := httptest.NewRecorder()

	h.handleExtendSession().ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	var resp api.AuthSession
	if err := json.UnmarshalRead(w.Body, &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.DurationSeconds != 1800 || resp.WarningSeconds != 90 {
		t.Fatalf("expected configured policy in response, got %+v", resp)
	}
	if time.Until(resp.ExpiresAt) < 29*time.Minute {
		t.Fatalf("expected renewed expiry around 30 minutes, got %s", resp.ExpiresAt)
	}

	cookies := w.Header().Values("Set-Cookie")
	if !slices.ContainsFunc(cookies, func(cookie string) bool {
		return strings.Contains(cookie, auth.CookieName+"=")
	}) {
		t.Fatalf("expected auth cookie to be set, got %v", cookies)
	}
}

func TestHandleExtendSessionRenewsRememberMeCookie(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()
	h.ctx.Config.AuthRememberMeDays = 14
	h.ctx.Config.PublicURL = "HTTPS://EXAMPLE.test:443/prefix"

	userID, err := store.CreateUser(context.Background(), "extend-remember@example.com", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	rememberToken, err := store.CreateRememberMeToken(context.Background(), userID)
	if err != nil {
		t.Fatalf("create remember me token: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auth/session/extend", nil)
	req.AddCookie(&http.Cookie{Name: auth.RememberMeCookieName, Value: rememberToken})
	req = req.WithContext(context.WithValue(req.Context(), shared.UserIDKey, userID))
	w := httptest.NewRecorder()

	h.handleExtendSession().ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	var resp api.AuthSession
	if err := json.UnmarshalRead(w.Body, &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !resp.Remembered || resp.RememberExpiresAt == nil {
		t.Fatalf("expected renewed remember me session, got %+v", resp)
	}
	if resp.RememberMeDurationDays != 14 {
		t.Fatalf("expected configured remember me duration in response, got %d", resp.RememberMeDurationDays)
	}
	if time.Until(*resp.RememberExpiresAt) < 13*24*time.Hour {
		t.Fatalf("expected remember me expiry around 14 days, got %s", resp.RememberExpiresAt)
	}

	cookies := w.Header().Values("Set-Cookie")
	if !slices.ContainsFunc(cookies, func(cookie string) bool {
		return strings.Contains(cookie, auth.RememberMeCookieName+"=")
	}) {
		t.Fatalf("expected remember me cookie to be set, got %v", cookies)
	}

	for _, cookie := range w.Result().Cookies() {
		if cookie.Value != "" && !cookie.Secure {
			t.Errorf("insecure extended cookie %s", cookie.Name)
		}
	}
	resolvedUserID, err := store.ValidateRememberMeToken(context.Background(), rememberToken)
	if err != nil {
		t.Fatalf("validate old remember token: %v", err)
	}
	if resolvedUserID != uuid.Nil {
		t.Fatalf("expected old remember me token to be rotated, got %s", resolvedUserID)
	}
}

func TestExtendRememberedSessionConcurrentTabs(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()
	id, err := store.CreateUser(t.Context(), "tabs@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	old, err := store.CreateRememberMeToken(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	Register(mux, h.ctx)
	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() {
			req := httptest.NewRequest(http.MethodPost, "/api/auth/session/extend", nil)
			req.AddCookie(&http.Cookie{Name: auth.RememberMeCookieName, Value: old})
			out := httptest.NewRecorder()
			<-start
			mux.ServeHTTP(out, req)
			results <- out
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first.Code != http.StatusOK {
		first, second = second, first
	}
	if first.Code != http.StatusOK || second.Code != http.StatusUnauthorized || len(second.Header().Values("Set-Cookie")) != 0 {
		t.Fatalf("expected one successful renewal and one stale response without cookies, got %d and %d", first.Code, second.Code)
	}
	cookies := first.Result().Cookies()
	if len(cookies) != 2 || !hasCookie(cookies, auth.CookieName) || !hasCookie(cookies, auth.RememberMeCookieName) {
		t.Fatal("expected exactly one JWT and one remember cookie")
	}
	var count int
	if err := store.DB().QueryRowContext(t.Context(), "SELECT count(*) FROM remember_me_tokens WHERE user_id = ?", id).Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected one successor, got %d: %v", count, err)
	}
	for _, cookie := range cookies {
		if cookie.Name == auth.RememberMeCookieName {
			if owner, err := store.ValidateRememberMeToken(t.Context(), cookie.Value); err != nil || owner != id || cookie.Value == old {
				t.Fatalf("successor unusable: %v", err)
			}
		}
	}
}

func TestExtendRememberedSessionRollsBackBeforeIssuingCookies(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()
	id, err := store.CreateUser(t.Context(), "rollback@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	// Restrict this fixture to the original token so successor insertion fails
	// after the conditional delete, while the old token can still be read.
	if err := store.Exec(t.Context(), "DROP TABLE remember_me_tokens"); err != nil {
		t.Fatal(err)
	}
	if err := store.Exec(t.Context(), `CREATE TABLE remember_me_tokens (
		token VARCHAR PRIMARY KEY CHECK (token = 'original'), user_id UUID,
		created_at TIMESTAMP, expires_at TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	expiry := now.Add(time.Hour)
	if err := store.Exec(t.Context(), "INSERT INTO remember_me_tokens VALUES ('original', ?, ?, ?)", id, now, expiry); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	Register(mux, h.ctx)
	req := httptest.NewRequest(http.MethodPost, "/api/auth/session/extend", nil)
	req.AddCookie(&http.Cookie{Name: auth.RememberMeCookieName, Value: "original"})
	out := httptest.NewRecorder()
	mux.ServeHTTP(out, req)
	if out.Code != http.StatusServiceUnavailable || len(out.Header().Values("Set-Cookie")) != 0 {
		t.Fatalf("failed renewal must issue no cookies, status %d", out.Code)
	}
	owner, deadline, err := store.ValidateRememberMeSession(t.Context(), "original")
	if err != nil || owner != id || !deadline.Equal(expiry) {
		t.Fatalf("failed renewal lost the previous session or changed its deadline: %v", err)
	}
}

func TestHandleForgotPasswordFallsBackToAcceptLanguageLocale(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()
	h.ctx.Config.PublicURL = "https://www.example.net/hitkeep/"

	hashed, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	if _, err := store.CreateUser(context.Background(), "reset@example.com", hashed); err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	drv := &authTestMailDriver{}
	h.ctx.Mailer = mailer.NewWithDriver(drv, h.ctx.Config)

	body, err := json.Marshal(map[string]string{"email": "reset@example.com"})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auth/forgot-password", bytes.NewReader(body))
	req.Header.Set("Accept-Language", "de-DE,de;q=0.9,en;q=0.8")
	w := httptest.NewRecorder()

	h.handleForgotPassword().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	if !strings.Contains(drv.subject, "Setze dein HitKeep-Passwort zurück") {
		t.Fatalf("expected localized German subject, got %q", drv.subject)
	}
	if !strings.Contains(drv.textBody, "Passwort zurücksetzen") {
		t.Fatalf("expected localized German email body, got:\n%s", drv.textBody)
	}
	if !strings.Contains(drv.textBody, "https://www.example.net/hitkeep/reset-password?token=") {
		t.Fatalf("expected reset link to use prefixed public URL, got:\n%s", drv.textBody)
	}
}

func TestHandleForgotPasswordDoesNotLogRawMailError(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	hashed, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	if _, err := store.CreateUser(context.Background(), "reset-mail-error@example.com", hashed); err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	rawMailError := "provider response password=super-secret token=top-secret https://mail.example.test/reject"
	drv := &authTestMailDriver{sendErr: errors.New(rawMailError)}
	h.ctx.Mailer = mailer.NewWithDriver(drv, h.ctx.Config)
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	body, err := json.Marshal(map[string]string{"email": "reset-mail-error@example.com"})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/auth/forgot-password", bytes.NewReader(body))
	req = req.WithContext(shared.WithLogger(req.Context(), logger))
	w := httptest.NewRecorder()

	h.handleForgotPassword().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if strings.Contains(logs.String(), rawMailError) || strings.Contains(w.Body.String(), rawMailError) {
		t.Fatalf("raw password reset mail error leaked into logs or response: logs=%q body=%q", logs.String(), w.Body.String())
	}
	if !strings.Contains(logs.String(), "error_stage=transport") || !strings.Contains(logs.String(), "error_kind=transport") {
		t.Fatalf("expected safe password reset mail diagnostics, got %q", logs.String())
	}
}

func TestHandleForgotPasswordMailFailureMatchesUnknownEmail(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	hashed, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	if _, err := store.CreateUser(context.Background(), "reset-mail-failure@example.com", hashed); err != nil {
		t.Fatalf("failed to create user: %v", err)
	}
	h.ctx.Mailer = mailer.NewWithDriver(&authTestMailDriver{sendErr: errors.New("mail transport unavailable")}, h.ctx.Config)

	request := func(email string) *httptest.ResponseRecorder {
		body, err := json.Marshal(map[string]string{"email": email})
		if err != nil {
			t.Fatalf("marshal request: %v", err)
		}
		w := httptest.NewRecorder()
		h.handleForgotPassword().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/auth/forgot-password", bytes.NewReader(body)))
		return w
	}

	unknown := request("unknown@example.com")
	failedDelivery := request("reset-mail-failure@example.com")

	h.ctx.Mailer = nil
	unavailable := request("reset-mail-failure@example.com")

	const genericResponse = `{"message":"If an account exists, a reset link has been sent."}`
	for _, response := range []struct {
		name string
		w    *httptest.ResponseRecorder
	}{
		{name: "unknown email", w: unknown},
		{name: "mail delivery failure", w: failedDelivery},
		{name: "unavailable mailer", w: unavailable},
	} {
		if response.w.Code != http.StatusOK {
			t.Errorf("%s: expected status %d, got %d", response.name, http.StatusOK, response.w.Code)
		}
		if response.w.Body.String() != genericResponse {
			t.Errorf("%s: expected generic response %q, got %q", response.name, genericResponse, response.w.Body.String())
		}
	}
}

func TestHandleLoginIncludesEmailLinkFactorWhenMailerConfigured(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	hashed, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	userID, err := store.CreateUser(context.Background(), "mfa-email-link@example.com", hashed)
	if err != nil {
		t.Fatalf("failed to create user: %v", err)
	}
	if err := store.EnableUserTOTP(context.Background(), userID, "JBSWY3DPEHPK3PXP"); err != nil {
		t.Fatalf("failed to enable user totp: %v", err)
	}

	h.ctx.Mailer = mailer.NewWithDriver(&authTestMailDriver{}, h.ctx.Config)

	body, _ := json.Marshal(map[string]any{
		"email":    "mfa-email-link@example.com",
		"password": "password123",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(body))
	w := httptest.NewRecorder()
	h.handleLogin().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, w.Code)
	}

	var resp loginResponse
	if err := json.UnmarshalRead(w.Body, &resp); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	if !containsFactor(resp.Factors, "email_link") {
		t.Fatalf("expected email_link factor, got %v", resp.Factors)
	}
}

func TestHandleMFAEmailLinkRequestAndVerify(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	hashed, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	userID, err := store.CreateUser(context.Background(), "email-link-verify@example.com", hashed)
	if err != nil {
		t.Fatalf("failed to create user: %v", err)
	}
	if err := store.EnableUserTOTP(context.Background(), userID, "JBSWY3DPEHPK3PXP"); err != nil {
		t.Fatalf("failed to enable user totp: %v", err)
	}
	if err := store.UpsertUserPreferences(context.Background(), userID, api.UserPreferences{DefaultLocale: "de"}); err != nil {
		t.Fatalf("set user locale: %v", err)
	}

	drv := &authTestMailDriver{}
	h.ctx.Mailer = mailer.NewWithDriver(drv, h.ctx.Config)

	loginBody, _ := json.Marshal(map[string]any{
		"email":       "email-link-verify@example.com",
		"password":    "password123",
		"remember_me": true,
	})
	loginReq := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(loginBody))
	loginW := httptest.NewRecorder()
	h.handleLogin().ServeHTTP(loginW, loginReq)
	if loginW.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, loginW.Code)
	}

	var loginResp loginResponse
	if err := json.UnmarshalRead(loginW.Body, &loginResp); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	if !containsFactor(loginResp.Factors, "email_link") || loginResp.ChallengeToken == "" {
		t.Fatalf("expected email_link factor and challenge token, got %+v", loginResp)
	}

	requestBody, _ := json.Marshal(map[string]string{
		"challenge_token": loginResp.ChallengeToken,
		"return_url":      "/events?range=7d",
	})
	requestReq := httptest.NewRequest(http.MethodPost, "/api/auth/mfa/email-link/request", bytes.NewReader(requestBody))
	requestReq.Header.Set("Accept-Language", "de-DE,de;q=0.9")
	requestW := httptest.NewRecorder()
	h.handleMFAEmailLinkRequest().ServeHTTP(requestW, requestReq)
	if requestW.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, requestW.Code, requestW.Body.String())
	}
	resend := httptest.NewRecorder()
	h.handleMFAEmailLinkRequest()(resend, httptest.NewRequest(http.MethodPost, requestReq.URL.String(), bytes.NewReader(requestBody)))
	if resend.Code != http.StatusTooManyRequests {
		t.Fatalf("resend status %d", resend.Code)
	}
	if !strings.Contains(drv.subject, "Schließe deine HitKeep-Anmeldung ab") {
		t.Fatalf("expected localized German subject, got %q", drv.subject)
	}
	if !strings.Contains(drv.textBody, "Anmeldung abschließen") {
		t.Fatalf("expected localized German body, got:\n%s", drv.textBody)
	}
	challengeID, err := uuid.Parse(loginResp.ChallengeToken)
	if err != nil {
		t.Fatalf("parse challenge token: %v", err)
	}
	challenge, ok := h.ctx.AuthState.GetPasskeyLoginChallenge(challengeID)
	if !ok || !strings.Contains(drv.textBody, challenge.ExpiresAt.UTC().Format("15:04 UTC")) {
		t.Fatal("sign-in email must show the actual challenge expiry")
	}

	token := extractMagicLinkToken(t, drv.textBody)
	verifyReq := httptest.NewRequest(http.MethodGet, "/api/auth/mfa/email-link/verify?token="+token, nil)
	verifyW := httptest.NewRecorder()
	h.handleMFAEmailLinkVerify().ServeHTTP(verifyW, verifyReq)
	if verifyW.Code != http.StatusSeeOther {
		t.Fatalf("expected status %d, got %d", http.StatusSeeOther, verifyW.Code)
	}
	location, err := verifyW.Result().Location()
	if err != nil {
		t.Fatalf("expected redirect location: %v", err)
	}
	if got := location.String(); got != "http://localhost:8080/events?range=7d" {
		t.Fatalf("expected redirect to return url, got %q", got)
	}

	cookies := verifyW.Header().Values("Set-Cookie")
	foundAuth := false
	foundRemember := false
	for _, cookie := range cookies {
		if bytes.Contains([]byte(cookie), []byte(auth.CookieName+"=")) {
			foundAuth = true
		}
		if bytes.Contains([]byte(cookie), []byte(auth.RememberMeCookieName+"=")) {
			foundRemember = true
		}
	}
	if !foundAuth {
		t.Fatalf("expected auth cookie after email-link verification")
	}
	if !foundRemember {
		t.Fatalf("expected remember me cookie after email-link verification")
	}

	if _, found := h.ctx.AuthState.GetPasskeyLoginChallenge(challengeID); found {
		t.Fatal("expected mfa challenge to be deleted after email-link verification")
	}
}

func TestHandleMFAEmailLinkRequestDoesNotLogRawMailError(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	hashed, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	userID, err := store.CreateUser(context.Background(), "mfa-mail-error@example.com", hashed)
	if err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	rawMailError := "provider response password=super-secret token=top-secret https://mail.example.test/reject"
	h.ctx.Mailer = mailer.NewWithDriver(&authTestMailDriver{sendErr: errors.New(rawMailError)}, h.ctx.Config)
	challengeID := h.ctx.AuthState.CreatePasskeyLoginChallenge("test-challenge", database.CreateLoginChallengeInput{
		UserID: &userID,
		Flow:   "mfa",
	}, time.Now().UTC().Add(time.Minute), nil)
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	body, err := json.Marshal(mfaEmailLinkRequest{ChallengeToken: challengeID.String()})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/auth/mfa/email-link/request", bytes.NewReader(body))
	req = req.WithContext(shared.WithLogger(req.Context(), logger))
	w := httptest.NewRecorder()

	h.handleMFAEmailLinkRequest().ServeHTTP(w, req)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected status %d, got %d: %s", http.StatusBadGateway, w.Code, w.Body.String())
	}
	if strings.Contains(logs.String(), rawMailError) || strings.Contains(w.Body.String(), rawMailError) {
		t.Fatalf("raw MFA mail error leaked into logs or response: logs=%q body=%q", logs.String(), w.Body.String())
	}
	if !strings.Contains(logs.String(), "error_stage=transport") || !strings.Contains(logs.String(), "error_kind=transport") {
		t.Fatalf("expected safe MFA mail diagnostics, got %q", logs.String())
	}
}

func TestHandleMFAEmailLinkVerifyRedirectsInvalidLink(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	req := httptest.NewRequest(http.MethodGet, "/api/auth/mfa/email-link/verify?token="+uuid.NewString(), nil)
	w := httptest.NewRecorder()
	h.handleMFAEmailLinkVerify().ServeHTTP(w, req)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("expected status %d, got %d", http.StatusSeeOther, w.Code)
	}
	location, err := w.Result().Location()
	if err != nil {
		t.Fatalf("expected redirect location: %v", err)
	}
	if got, want := location.String(), "http://localhost:8080/login?error=mfa_link_invalid"; got != want {
		t.Fatalf("expected redirect %q, got %q", want, got)
	}
}

func TestHandlePasskeyLogin(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	hashed, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	userID, err := store.CreateUser(context.Background(), "user@example.com", hashed)
	if err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	fixture, err := testutil.NewPasskeyFixture()
	if err != nil {
		t.Fatalf("failed to create passkey fixture: %v", err)
	}

	_, err = store.CreateUserPasskeyCredential(context.Background(), userID, "Test Passkey", fixture.Credential())
	if err != nil {
		t.Fatalf("failed to create user passkey: %v", err)
	}

	startReq := httptest.NewRequest(http.MethodPost, "/api/auth/passkey/login/start", bytes.NewReader([]byte("{}")))
	startW := httptest.NewRecorder()
	h.handlePasskeyLoginStart().ServeHTTP(startW, startReq)
	if startW.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, startW.Code)
	}

	var startResp passkeyLoginStartResponse
	if err := json.UnmarshalRead(startW.Body, &startResp); err != nil {
		t.Fatalf("failed to decode passkey start response: %v", err)
	}
	if startResp.ChallengeToken == "" || len(startResp.PublicKey.Challenge) == 0 {
		t.Fatalf("expected challenge token and challenge")
	}
	if startResp.PublicKey.UserVerification != "required" {
		t.Fatalf("expected required user verification, got %q", startResp.PublicKey.UserVerification)
	}

	credential, err := fixture.AssertionResponse(startResp.PublicKey.Challenge, "http://localhost:8080", "localhost", userID[:], 1, true)
	if err != nil {
		t.Fatalf("failed to create passkey assertion: %v", err)
	}

	finishBody, _ := json.Marshal(map[string]any{
		"challenge_token": startResp.ChallengeToken,
		"credential":      credential,
		"remember_me":     true,
	})
	finishReq := httptest.NewRequest(http.MethodPost, "/api/auth/passkey/login/finish", bytes.NewReader(finishBody))
	finishW := httptest.NewRecorder()
	h.handlePasskeyLoginFinish().ServeHTTP(finishW, finishReq)
	if finishW.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, finishW.Code)
	}

	cookies := finishW.Header().Values("Set-Cookie")
	foundAuth := false
	foundRemember := false
	for _, cookie := range cookies {
		if bytes.Contains([]byte(cookie), []byte(auth.CookieName+"=")) {
			foundAuth = true
		}
		if bytes.Contains([]byte(cookie), []byte(auth.RememberMeCookieName+"=")) {
			foundRemember = true
		}
	}
	if !foundAuth {
		t.Fatalf("expected auth cookie to be set on passkey login")
	}
	if !foundRemember {
		t.Fatalf("expected remember me cookie to be set on passkey login")
	}
}

func TestHandlePasskeyLoginWithLegacyStoredCredential(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	hashed, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	userID, err := store.CreateUser(context.Background(), "legacy-passkey@example.com", hashed)
	if err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	fixture, err := testutil.NewPasskeyFixture()
	if err != nil {
		t.Fatalf("failed to create passkey fixture: %v", err)
	}

	legacyPublicKey, err := fixture.LegacyPublicKey()
	if err != nil {
		t.Fatalf("failed to encode legacy public key: %v", err)
	}

	if _, err := store.CreateUserPasskey(context.Background(), userID, "Legacy Passkey", fixture.CredentialID(), legacyPublicKey, nil); err != nil {
		t.Fatalf("failed to create legacy user passkey: %v", err)
	}

	startReq := httptest.NewRequest(http.MethodPost, "/api/auth/passkey/login/start", bytes.NewReader([]byte("{}")))
	startW := httptest.NewRecorder()
	h.handlePasskeyLoginStart().ServeHTTP(startW, startReq)
	if startW.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, startW.Code)
	}

	var startResp passkeyLoginStartResponse
	if err := json.UnmarshalRead(startW.Body, &startResp); err != nil {
		t.Fatalf("failed to decode passkey start response: %v", err)
	}

	credential, err := fixture.AssertionResponse(startResp.PublicKey.Challenge, "http://localhost:8080", "localhost", userID[:], 1, true)
	if err != nil {
		t.Fatalf("failed to create passkey assertion: %v", err)
	}

	finishBody, _ := json.Marshal(map[string]any{
		"challenge_token": startResp.ChallengeToken,
		"credential":      credential,
		"remember_me":     false,
	})
	finishReq := httptest.NewRequest(http.MethodPost, "/api/auth/passkey/login/finish", bytes.NewReader(finishBody))
	old, err := store.CreateRememberMeToken(t.Context(), userID)
	if err != nil {
		t.Fatal(err)
	}
	finishReq.AddCookie(&http.Cookie{Name: auth.RememberMeCookieName, Value: old})
	finishW := httptest.NewRecorder()
	h.handlePasskeyLoginFinish().ServeHTTP(finishW, finishReq)
	if finishW.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, finishW.Code, finishW.Body.String())
	}
	assertUncheckedLogin(t, h, finishW, userID, old)
}

func TestHandlePasskeyLoginWithLegacyStoredCredentialAndBackupFlags(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	hashed, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	userID, err := store.CreateUser(context.Background(), "legacy-backup-passkey@example.com", hashed)
	if err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	fixture, err := testutil.NewPasskeyFixture()
	if err != nil {
		t.Fatalf("failed to create passkey fixture: %v", err)
	}

	legacyPublicKey, err := fixture.LegacyPublicKey()
	if err != nil {
		t.Fatalf("failed to encode legacy public key: %v", err)
	}

	if _, err := store.CreateUserPasskey(context.Background(), userID, "Legacy Backup Passkey", fixture.CredentialID(), legacyPublicKey, nil); err != nil {
		t.Fatalf("failed to create legacy user passkey: %v", err)
	}

	startReq := httptest.NewRequest(http.MethodPost, "/api/auth/passkey/login/start", bytes.NewReader([]byte("{}")))
	startW := httptest.NewRecorder()
	h.handlePasskeyLoginStart().ServeHTTP(startW, startReq)
	if startW.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, startW.Code)
	}

	var startResp passkeyLoginStartResponse
	if err := json.UnmarshalRead(startW.Body, &startResp); err != nil {
		t.Fatalf("failed to decode passkey start response: %v", err)
	}

	credential, err := fixture.AssertionResponseWithFlags(
		startResp.PublicKey.Challenge,
		"http://localhost:8080",
		"localhost",
		userID[:],
		1,
		true,
		true,
		true,
	)
	if err != nil {
		t.Fatalf("failed to create passkey assertion: %v", err)
	}

	finishBody, _ := json.Marshal(map[string]any{
		"challenge_token": startResp.ChallengeToken,
		"credential":      credential,
		"remember_me":     false,
	})
	finishReq := httptest.NewRequest(http.MethodPost, "/api/auth/passkey/login/finish", bytes.NewReader(finishBody))
	finishW := httptest.NewRecorder()
	h.handlePasskeyLoginFinish().ServeHTTP(finishW, finishReq)
	if finishW.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, finishW.Code, finishW.Body.String())
	}
}

func TestHandlePasskeyLoginRejectsMissingUserVerification(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	hashed, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	userID, err := store.CreateUser(context.Background(), "user-uv@example.com", hashed)
	if err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	fixture, err := testutil.NewPasskeyFixture()
	if err != nil {
		t.Fatalf("failed to create passkey fixture: %v", err)
	}

	_, err = store.CreateUserPasskeyCredential(context.Background(), userID, "Test Passkey", fixture.Credential())
	if err != nil {
		t.Fatalf("failed to create user passkey: %v", err)
	}

	startReq := httptest.NewRequest(http.MethodPost, "/api/auth/passkey/login/start", bytes.NewReader([]byte("{}")))
	startW := httptest.NewRecorder()
	h.handlePasskeyLoginStart().ServeHTTP(startW, startReq)
	if startW.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, startW.Code)
	}

	var startResp passkeyLoginStartResponse
	if err := json.UnmarshalRead(startW.Body, &startResp); err != nil {
		t.Fatalf("failed to decode passkey start response: %v", err)
	}

	credential, err := fixture.AssertionResponse(startResp.PublicKey.Challenge, "http://localhost:8080", "localhost", userID[:], 1, false)
	if err != nil {
		t.Fatalf("failed to create passkey assertion: %v", err)
	}

	finishBody, _ := json.Marshal(map[string]any{
		"challenge_token": startResp.ChallengeToken,
		"credential":      credential,
		"remember_me":     false,
	})
	finishReq := httptest.NewRequest(http.MethodPost, "/api/auth/passkey/login/finish", bytes.NewReader(finishBody))
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	finishReq = finishReq.WithContext(shared.WithLogger(finishReq.Context(), logger))
	finishW := httptest.NewRecorder()
	h.handlePasskeyLoginFinish().ServeHTTP(finishW, finishReq)
	if finishW.Code != http.StatusUnauthorized {
		t.Fatalf("expected status %d, got %d", http.StatusUnauthorized, finishW.Code)
	}
	if strings.Contains(logs.String(), "error=") {
		t.Fatalf("raw passkey assertion error leaked into logs: %s", logs.String())
	}
	if !strings.Contains(logs.String(), "error_kind=assertion_invalid") {
		t.Fatalf("expected stable passkey assertion error category, got: %s", logs.String())
	}
}

func TestHandleLoginMFARequiredWithTOTPOnly(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	hashed, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	userID, err := store.CreateUser(context.Background(), "mfa-user@example.com", hashed)
	if err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	totpSecret := "JBSWY3DPEHPK3PXP"
	if err := store.EnableUserTOTP(context.Background(), userID, totpSecret); err != nil {
		t.Fatalf("failed to enable user totp: %v", err)
	}

	body, _ := json.Marshal(map[string]any{
		"email":    "mfa-user@example.com",
		"password": "password123",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(body))
	w := httptest.NewRecorder()
	h.handleLogin().ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, w.Code)
	}

	var resp loginResponse
	if err := json.UnmarshalRead(w.Body, &resp); err != nil {
		t.Fatalf("failed to decode login response: %v", err)
	}
	if resp.Status != "mfa_required" {
		t.Fatalf("expected mfa_required status, got %q", resp.Status)
	}
	if resp.ChallengeToken == "" {
		t.Fatalf("expected challenge token when mfa is required")
	}
	if len(resp.Factors) != 1 || resp.Factors[0] != "totp" {
		t.Fatalf("expected only totp factor, got %v", resp.Factors)
	}
	if resp.Passkey != nil {
		t.Fatalf("expected no passkey options for totp-only user")
	}

	for _, cookie := range w.Header().Values("Set-Cookie") {
		if bytes.Contains([]byte(cookie), []byte(auth.CookieName+"=")) {
			t.Fatalf("did not expect auth cookie before mfa completion")
		}
	}
}

func TestHandleLoginMFARequiredWithPasskeyOnly(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	hashed, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	userID, err := store.CreateUser(context.Background(), "mfa-passkey-only@example.com", hashed)
	if err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	fixture, err := testutil.NewPasskeyFixture()
	if err != nil {
		t.Fatalf("failed to create passkey fixture: %v", err)
	}
	_, err = store.CreateUserPasskeyCredential(context.Background(), userID, "MFA Passkey", fixture.Credential())
	if err != nil {
		t.Fatalf("failed to create user passkey: %v", err)
	}

	body, _ := json.Marshal(map[string]any{
		"email":    "mfa-passkey-only@example.com",
		"password": "password123",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(body))
	w := httptest.NewRecorder()
	h.handleLogin().ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, w.Code)
	}

	var resp loginResponse
	if err := json.UnmarshalRead(w.Body, &resp); err != nil {
		t.Fatalf("failed to decode login response: %v", err)
	}
	if resp.Status != "mfa_required" {
		t.Fatalf("expected mfa_required status, got %q", resp.Status)
	}
	if resp.ChallengeToken == "" {
		t.Fatalf("expected challenge token when mfa is required")
	}
	if len(resp.Factors) != 1 || resp.Factors[0] != "passkey" {
		t.Fatalf("expected only passkey factor, got %v", resp.Factors)
	}
	if resp.Passkey == nil || len(resp.Passkey.Challenge) == 0 {
		t.Fatalf("expected passkey request options in mfa response")
	}

	for _, cookie := range w.Header().Values("Set-Cookie") {
		if bytes.Contains([]byte(cookie), []byte(auth.CookieName+"=")) {
			t.Fatalf("did not expect auth cookie before mfa completion")
		}
	}
}

func TestHandleMFATOTPVerify(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	hashed, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	userID, err := store.CreateUser(context.Background(), "mfa-verify@example.com", hashed)
	if err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	totpSecret := "JBSWY3DPEHPK3PXP"
	if err := store.EnableUserTOTP(context.Background(), userID, totpSecret); err != nil {
		t.Fatalf("failed to enable user totp: %v", err)
	}

	loginBody, _ := json.Marshal(map[string]any{
		"email":       "mfa-verify@example.com",
		"password":    "password123",
		"remember_me": true,
	})
	loginReq := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(loginBody))
	loginW := httptest.NewRecorder()
	h.handleLogin().ServeHTTP(loginW, loginReq)

	if loginW.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, loginW.Code)
	}

	var loginResp loginResponse
	if err := json.UnmarshalRead(loginW.Body, &loginResp); err != nil {
		t.Fatalf("failed to decode login response: %v", err)
	}
	if loginResp.Status != "mfa_required" || loginResp.ChallengeToken == "" {
		t.Fatalf("expected mfa_required response with challenge token, got %+v", loginResp)
	}

	code, err := security.GenerateCurrentTOTPCode(totpSecret, time.Now().UTC())
	if err != nil {
		t.Fatalf("failed to generate totp code: %v", err)
	}

	verifyBody, _ := json.Marshal(map[string]any{
		"challenge_token": loginResp.ChallengeToken,
		"code":            code,
	})
	verifyReq := httptest.NewRequest(http.MethodPost, "/api/auth/mfa/totp/verify", bytes.NewReader(verifyBody))
	verifyW := httptest.NewRecorder()
	h.handleMFATOTPVerify().ServeHTTP(verifyW, verifyReq)

	if verifyW.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, verifyW.Code)
	}

	var verifyResp loginResponse
	if err := json.UnmarshalRead(verifyW.Body, &verifyResp); err != nil {
		t.Fatalf("failed to decode mfa verify response: %v", err)
	}
	if verifyResp.Status != "ok" {
		t.Fatalf("expected ok status after mfa verification, got %q", verifyResp.Status)
	}

	cookies := verifyW.Header().Values("Set-Cookie")
	foundAuth := false
	foundRemember := false
	for _, cookie := range cookies {
		if bytes.Contains([]byte(cookie), []byte(auth.CookieName+"=")) {
			foundAuth = true
		}
		if bytes.Contains([]byte(cookie), []byte(auth.RememberMeCookieName+"=")) {
			foundRemember = true
		}
	}
	if !foundAuth {
		t.Fatalf("expected auth cookie after mfa totp verification")
	}
	if !foundRemember {
		t.Fatalf("expected remember me cookie after mfa totp verification")
	}
}

func TestHandleMFATOTPVerifyKeepsChallengeAfterInvalidCode(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	hashed, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	userID, err := store.CreateUser(context.Background(), "mfa-retry@example.com", hashed)
	if err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	totpSecret := "JBSWY3DPEHPK3PXP"
	if err := store.EnableUserTOTP(context.Background(), userID, totpSecret); err != nil {
		t.Fatalf("failed to enable user totp: %v", err)
	}

	loginBody, _ := json.Marshal(map[string]any{
		"email":       "mfa-retry@example.com",
		"password":    "password123",
		"remember_me": false,
	})
	loginReq := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(loginBody))
	loginW := httptest.NewRecorder()
	h.handleLogin().ServeHTTP(loginW, loginReq)

	if loginW.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, loginW.Code)
	}

	var loginResp loginResponse
	if err := json.UnmarshalRead(loginW.Body, &loginResp); err != nil {
		t.Fatalf("failed to decode login response: %v", err)
	}
	if loginResp.Status != "mfa_required" || loginResp.ChallengeToken == "" {
		t.Fatalf("expected mfa_required response with challenge token, got %+v", loginResp)
	}

	currentCode, err := security.GenerateCurrentTOTPCode(totpSecret, time.Now().UTC())
	if err != nil {
		t.Fatalf("failed to generate baseline totp code: %v", err)
	}
	invalidCode := "0" + currentCode[1:]
	if currentCode[0] == '0' {
		invalidCode = "1" + currentCode[1:]
	}

	firstVerifyBody, _ := json.Marshal(map[string]any{
		"challenge_token": loginResp.ChallengeToken,
		"code":            invalidCode,
	})
	for i := range 4 {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/mfa/totp/verify", bytes.NewReader(firstVerifyBody))
		out := httptest.NewRecorder()
		h.handleMFATOTPVerify()(out, req)
		if out.Code != http.StatusUnauthorized {
			t.Fatalf("invalid attempt %d returned %d", i+1, out.Code)
		}
	}

	validCode, err := security.GenerateCurrentTOTPCode(totpSecret, time.Now().UTC())
	if err != nil {
		t.Fatalf("failed to generate totp code: %v", err)
	}
	secondVerifyBody, _ := json.Marshal(map[string]any{
		"challenge_token": loginResp.ChallengeToken,
		"code":            validCode,
	})
	secondVerifyReq := httptest.NewRequest(http.MethodPost, "/api/auth/mfa/totp/verify", bytes.NewReader(secondVerifyBody))
	secondVerifyW := httptest.NewRecorder()
	h.handleMFATOTPVerify().ServeHTTP(secondVerifyW, secondVerifyReq)

	if secondVerifyW.Code != http.StatusOK {
		t.Fatalf("expected status %d after retry with valid code, got %d", http.StatusOK, secondVerifyW.Code)
	}
}

func TestHandleMFAPasskeyLoginFinish(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	hashed, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	userID, err := store.CreateUser(context.Background(), "mfa-passkey@example.com", hashed)
	if err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	totpSecret := "JBSWY3DPEHPK3PXP"
	if err := store.EnableUserTOTP(context.Background(), userID, totpSecret); err != nil {
		t.Fatalf("failed to enable user totp: %v", err)
	}

	fixture, err := testutil.NewPasskeyFixture()
	if err != nil {
		t.Fatalf("failed to create passkey fixture: %v", err)
	}

	_, err = store.CreateUserPasskeyCredential(context.Background(), userID, "MFA Passkey", fixture.Credential())
	if err != nil {
		t.Fatalf("failed to create user passkey: %v", err)
	}

	loginBody, _ := json.Marshal(map[string]any{
		"email":       "mfa-passkey@example.com",
		"password":    "password123",
		"remember_me": true,
	})
	loginReq := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(loginBody))
	loginW := httptest.NewRecorder()
	h.handleLogin().ServeHTTP(loginW, loginReq)

	if loginW.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, loginW.Code)
	}

	var loginResp loginResponse
	if err := json.UnmarshalRead(loginW.Body, &loginResp); err != nil {
		t.Fatalf("failed to decode login response: %v", err)
	}
	if loginResp.Status != "mfa_required" || loginResp.ChallengeToken == "" {
		t.Fatalf("expected mfa_required response with challenge token, got %+v", loginResp)
	}
	if !containsFactor(loginResp.Factors, "totp") || !containsFactor(loginResp.Factors, "passkey") {
		t.Fatalf("expected both totp and passkey factors, got %v", loginResp.Factors)
	}
	if loginResp.Passkey == nil || len(loginResp.Passkey.Challenge) == 0 {
		t.Fatalf("expected passkey request options in mfa response")
	}
	if loginResp.Passkey.UserVerification != "required" {
		t.Fatalf("expected required user verification for mfa passkey flow, got %q", loginResp.Passkey.UserVerification)
	}

	credential, err := fixture.AssertionResponse(loginResp.Passkey.Challenge, "http://localhost:8080", "localhost", userID[:], 1, true)
	if err != nil {
		t.Fatalf("failed to create passkey assertion: %v", err)
	}

	finishBody, _ := json.Marshal(map[string]any{
		"challenge_token": loginResp.ChallengeToken,
		"credential":      credential,
		// This should be ignored for MFA flow; remember-me comes from the challenge created on /api/login.
		"remember_me": false,
	})
	finishReq := httptest.NewRequest(http.MethodPost, "/api/auth/passkey/login/finish", bytes.NewReader(finishBody))
	finishW := httptest.NewRecorder()
	h.handlePasskeyLoginFinish().ServeHTTP(finishW, finishReq)
	if finishW.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, finishW.Code)
	}

	cookies := finishW.Header().Values("Set-Cookie")
	foundAuth := false
	foundRemember := false
	for _, cookie := range cookies {
		if bytes.Contains([]byte(cookie), []byte(auth.CookieName+"=")) {
			foundAuth = true
		}
		if bytes.Contains([]byte(cookie), []byte(auth.RememberMeCookieName+"=")) {
			foundRemember = true
		}
	}
	if !foundAuth {
		t.Fatalf("expected auth cookie after mfa passkey verification")
	}
	if !foundRemember {
		t.Fatalf("expected remember me cookie to follow login challenge in mfa flow")
	}
}

func TestMixedMFAOnlyIssuesOneSession(t *testing.T) {
	h, store := setupAuthTestEnv(t)
	defer store.Close()
	userID, err := store.CreateUser(t.Context(), "mixed@example.com", "hashed")
	if err != nil {
		t.Fatal(err)
	}
	const secret = "JBSWY3DPEHPK3PXP"
	if err := store.EnableUserTOTP(t.Context(), userID, secret); err != nil {
		t.Fatal(err)
	}
	codes, err := security.GenerateRecoveryCodes()
	if err != nil {
		t.Fatal(err)
	}
	hash, err := security.HashRecoveryCode(codes[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceUserRecoveryCodes(t.Context(), userID, []string{hash}); err != nil {
		t.Fatal(err)
	}
	fixture, err := testutil.NewPasskeyFixture()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateUserPasskeyCredential(t.Context(), userID, "Passkey", fixture.Credential()); err != nil {
		t.Fatal(err)
	}
	login, err := h.beginUserLogin(httptest.NewRequest("POST", "/api/login", nil), httptest.NewRecorder(), userID, false, "password")
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.MustParse(login.ChallengeToken)
	token, status := h.ctx.AuthState.CreateMFAEmailLink(id, "/")
	if status != http.StatusOK {
		t.Fatal(status)
	}
	credential, err := fixture.AssertionResponse(login.Passkey.Challenge, "http://localhost:8080", "localhost", userID[:], 1, true)
	if err != nil {
		t.Fatal(err)
	}
	totp, err := security.GenerateCurrentTOTPCode(secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	post := func(field string, value any) *http.Request {
		body, err := json.Marshal(map[string]any{"challenge_token": login.ChallengeToken, field: value})
		if err != nil {
			t.Fatal(err)
		}
		return httptest.NewRequest("POST", "/", bytes.NewReader(body))
	}
	attempts := []struct {
		verify http.HandlerFunc
		req    *http.Request
	}{
		{h.handleMFATOTPVerify(), post("code", totp)},
		{h.handleMFARecoveryCodeVerify(), post("code", codes[0])},
		{h.handlePasskeyLoginFinish(), post("credential", credential)},
		{h.handleMFAEmailLinkVerify(), httptest.NewRequest("GET", "/?token="+token.String(), nil)},
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	results := make([]*httptest.ResponseRecorder, len(attempts))
	for i, attempt := range attempts {
		results[i] = httptest.NewRecorder()
		wg.Go(func() {
			<-start
			attempt.verify(results[i], attempt.req)
		})
	}
	close(start)
	wg.Wait()
	winners := 0
	for _, result := range results {
		for _, cookie := range result.Result().Cookies() {
			if cookie.Name == auth.CookieName {
				winners++
			}
		}
	}
	if winners != 1 {
		t.Fatalf("mixed verification issued %d sessions", winners)
	}
}

func assertInviteRejection(t *testing.T, w *httptest.ResponseRecorder, code string) {
	t.Helper()
	var body map[string]string
	if err := json.UnmarshalRead(w.Body, &body); err != nil || len(body) != 2 || body["code"] != code || body["message"] == "" || strings.Contains(body["message"], "@") {
		t.Fatalf("expected a structured invitation rejection %s without recipient details", code)
	}
}

func TestHandleAcceptInviteRejectsInvalidOrExpiredLink(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	for _, input := range []struct{ body, code string }{
		{"{", "invite_invalid_request"},
		{`{"token":"unknown-invitation"}`, "invite_invalid_or_expired"},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/accept-invite", strings.NewReader(input.body))
		w := httptest.NewRecorder()
		h.handleAcceptInvite().ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), "unknown-invitation") {
			t.Fatalf("expected a redacted client error, got status %d", w.Code)
		}
		assertInviteRejection(t, w, input.code)
	}
	w := httptest.NewRecorder()
	h.writeInviteAcceptanceError(t.Context(), w, database.ErrPasswordResetExpired, uuid.Nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected a client error for expired invitations, got %d", w.Code)
	}
	assertInviteRejection(t, w, "invite_invalid_or_expired")
}

func TestHandleAcceptInviteActivatesPendingTeamInvite(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	ownerHash, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash owner password: %v", err)
	}
	ownerID, err := store.CreateUser(context.Background(), "owner-invite@example.com", ownerHash)
	if err != nil {
		t.Fatalf("failed to create owner user: %v", err)
	}

	inviteeHash, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash invitee password: %v", err)
	}
	inviteeID, err := store.CreateUser(context.Background(), "accept-invite@example.com", inviteeHash)
	if err != nil {
		t.Fatalf("failed to create invitee user: %v", err)
	}

	teamID := uuid.New()
	if _, err := store.DB().ExecContext(context.Background(),
		"INSERT INTO tenants (id, name, created_at) VALUES (?, ?, ?)",
		teamID, "Accept Invite", time.Now().UTC(),
	); err != nil {
		t.Fatalf("failed to insert team: %v", err)
	}
	if err := store.AddTeamMember(context.Background(), teamID, ownerID, database.TenantRoleOwner, ownerID); err != nil {
		t.Fatalf("failed to add owner to team: %v", err)
	}
	if _, err := store.CreateTeamInvite(context.Background(), teamID, "accept-invite@example.com", database.TenantRoleAdmin, &inviteeID, ownerID, true); err != nil {
		t.Fatalf("failed to create team invite: %v", err)
	}

	token, err := store.CreatePasswordResetToken(context.Background(), "accept-invite@example.com")
	if err != nil {
		t.Fatalf("failed to create invite token: %v", err)
	}

	body, _ := json.Marshal(map[string]string{
		"token":    token,
		"password": "new-password-123",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/auth/accept-invite", bytes.NewReader(body))
	old, err := store.CreateRememberMeToken(t.Context(), ownerID)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: auth.RememberMeCookieName, Value: old})
	// A valid remembered account is already signed in. An invitation for
	// someone else must neither switch accounts nor consume the invite.
	mismatch := httptest.NewRecorder()
	h.handleAcceptInvite().ServeHTTP(mismatch, req)
	if mismatch.Code != http.StatusForbidden || len(mismatch.Result().Cookies()) != 0 {
		t.Fatalf("expected an unchanged session and a rejected mismatched invite, got %d", mismatch.Code)
	}
	assertInviteRejection(t, mismatch, "invite_email_mismatch")
	if got, err := store.ValidateRememberMeToken(t.Context(), old); err != nil || got != ownerID {
		t.Fatalf("invite rejection changed the remembered account: %v", err)
	}

	// Once the old session is revoked, a stale cookie must be cleared when
	// the invitee sets their password and receives their own session.
	if err := store.DeleteRememberMeToken(t.Context(), old); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/auth/accept-invite", bytes.NewReader(body))
	req.AddCookie(&http.Cookie{Name: auth.RememberMeCookieName, Value: old})
	w := httptest.NewRecorder()
	h.handleAcceptInvite().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	assertUncheckedLogin(t, h, w, inviteeID, old)
	var resp loginResponse
	if err := json.UnmarshalRead(w.Body, &resp); err != nil {
		t.Fatalf("decode invite acceptance response: %v", err)
	}
	if resp.Status != "ok" {
		t.Fatalf("expected invite acceptance status ok, got %+v", resp)
	}

	isMember, err := store.IsTenantMember(context.Background(), teamID, inviteeID)
	if err != nil {
		t.Fatalf("check invitee membership: %v", err)
	}
	if !isMember {
		t.Fatalf("expected invitee to become a team member")
	}

	role, err := store.GetTenantRole(context.Background(), teamID, inviteeID)
	if err != nil {
		t.Fatalf("get invitee role: %v", err)
	}
	if role != database.TenantRoleAdmin {
		t.Fatalf("expected invitee role %q, got %q", database.TenantRoleAdmin, role)
	}

	invites, err := store.ListTeamInvites(context.Background(), teamID)
	if err != nil {
		t.Fatalf("list team invites: %v", err)
	}
	if len(invites) != 0 {
		t.Fatalf("expected no pending invites after acceptance, got %d", len(invites))
	}

	for _, action := range []string{"member.invite_accepted", "member.added"} {
		entries, total, err := store.ListInstanceAuditEntries(context.Background(), database.InstanceAuditFilter{
			Action: action,
			Limit:  10,
		})
		if err != nil {
			t.Fatalf("list %s audit entries: %v", action, err)
		}
		if total != 1 || len(entries) != 1 {
			t.Fatalf("expected one %s audit entry, total=%d len=%d", action, total, len(entries))
		}
		entry := entries[0]
		if entry.TeamID == nil || *entry.TeamID != teamID {
			t.Fatalf("expected %s team_id %s, got %v", action, teamID, entry.TeamID)
		}
		if entry.TargetUserID == nil || *entry.TargetUserID != inviteeID {
			t.Fatalf("expected %s target_user_id %s, got %v", action, inviteeID, entry.TargetUserID)
		}
	}
}

func TestHandleAcceptInviteLetsExistingAuthenticatedUserAcceptWithoutPassword(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	ownerHash, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash owner password: %v", err)
	}
	ownerID, err := store.CreateUser(context.Background(), "owner-existing-invite@example.com", ownerHash)
	if err != nil {
		t.Fatalf("failed to create owner user: %v", err)
	}

	existingHash, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash existing user password: %v", err)
	}
	existingID, err := store.CreateUser(context.Background(), "existing-invite@example.com", existingHash)
	if err != nil {
		t.Fatalf("failed to create existing user: %v", err)
	}

	teamID := uuid.New()
	if _, err := store.DB().ExecContext(context.Background(),
		"INSERT INTO tenants (id, name, created_at) VALUES (?, ?, ?)",
		teamID, "Existing Invite", time.Now().UTC(),
	); err != nil {
		t.Fatalf("failed to insert team: %v", err)
	}
	if err := store.AddTeamMember(context.Background(), teamID, ownerID, database.TenantRoleOwner, ownerID); err != nil {
		t.Fatalf("failed to add owner to team: %v", err)
	}
	if _, err := store.CreateTeamInvite(context.Background(), teamID, "existing-invite@example.com", database.TenantRoleAdmin, &existingID, ownerID, false); err != nil {
		t.Fatalf("failed to create team invite: %v", err)
	}

	token, err := store.CreatePasswordResetToken(context.Background(), "existing-invite@example.com")
	if err != nil {
		t.Fatalf("failed to create invite token: %v", err)
	}
	authToken, err := auth.GenerateToken(h.ctx.Config.JWTSecret, h.ctx.Config.PublicURL, existingID)
	if err != nil {
		t.Fatalf("failed to create auth token: %v", err)
	}

	body, _ := json.Marshal(map[string]string{"token": token})
	req := httptest.NewRequest(http.MethodPost, "/api/auth/accept-invite", bytes.NewReader(body))
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: authToken})
	w := httptest.NewRecorder()
	h.handleAcceptInvite().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if got := w.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
		t.Fatalf("expected JSON content type, got %q", got)
	}

	var resp loginResponse
	if err := json.UnmarshalRead(w.Body, &resp); err != nil {
		t.Fatalf("decode invite acceptance response: %v", err)
	}
	if resp.Status != "ok" {
		t.Fatalf("expected invite acceptance status ok, got %+v", resp)
	}

	user, err := store.GetUserByID(context.Background(), existingID)
	if err != nil {
		t.Fatalf("load existing user: %v", err)
	}
	passwordStillWorks, err := verifyPassword("password123", user.Password)
	if err != nil {
		t.Fatalf("verify existing password: %v", err)
	}
	if !passwordStillWorks {
		t.Fatalf("expected existing invite acceptance to leave password unchanged")
	}

	isMember, err := store.IsTenantMember(context.Background(), teamID, existingID)
	if err != nil {
		t.Fatalf("check existing user membership: %v", err)
	}
	if !isMember {
		t.Fatalf("expected existing user to become a team member")
	}
}

func TestHandleAcceptInviteRequiresLoginForExistingUserInvite(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	ownerHash, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash owner password: %v", err)
	}
	ownerID, err := store.CreateUser(context.Background(), "owner-login-invite@example.com", ownerHash)
	if err != nil {
		t.Fatalf("failed to create owner user: %v", err)
	}

	existingHash, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash existing user password: %v", err)
	}
	existingID, err := store.CreateUser(context.Background(), "login-required-invite@example.com", existingHash)
	if err != nil {
		t.Fatalf("failed to create existing user: %v", err)
	}

	teamID := uuid.New()
	if _, err := store.DB().ExecContext(context.Background(),
		"INSERT INTO tenants (id, name, created_at) VALUES (?, ?, ?)",
		teamID, "Login Required Invite", time.Now().UTC(),
	); err != nil {
		t.Fatalf("failed to insert team: %v", err)
	}
	if err := store.AddTeamMember(context.Background(), teamID, ownerID, database.TenantRoleOwner, ownerID); err != nil {
		t.Fatalf("failed to add owner to team: %v", err)
	}
	if _, err := store.CreateTeamInvite(context.Background(), teamID, "login-required-invite@example.com", database.TenantRoleAdmin, &existingID, ownerID, false); err != nil {
		t.Fatalf("failed to create team invite: %v", err)
	}

	token, err := store.CreatePasswordResetToken(context.Background(), "login-required-invite@example.com")
	if err != nil {
		t.Fatalf("failed to create invite token: %v", err)
	}

	body, _ := json.Marshal(map[string]string{
		"token":    token,
		"password": "new-password-123",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/auth/accept-invite", bytes.NewReader(body))
	w := httptest.NewRecorder()
	h.handleAcceptInvite().ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected status %d, got %d", http.StatusUnauthorized, w.Code)
	}
	assertInviteRejection(t, w, "invite_login_required")

	user, err := store.GetUserByID(context.Background(), existingID)
	if err != nil {
		t.Fatalf("load existing user: %v", err)
	}
	passwordStillWorks, err := verifyPassword("password123", user.Password)
	if err != nil {
		t.Fatalf("verify existing password: %v", err)
	}
	if !passwordStillWorks {
		t.Fatalf("expected unauthenticated existing invite acceptance to leave password unchanged")
	}

	authToken, err := auth.GenerateToken(h.ctx.Config.JWTSecret, h.ctx.Config.PublicURL, existingID)
	if err != nil {
		t.Fatalf("failed to create auth token: %v", err)
	}
	body, _ = json.Marshal(map[string]string{"token": token})
	req = httptest.NewRequest(http.MethodPost, "/api/auth/accept-invite", bytes.NewReader(body))
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: authToken})
	w = httptest.NewRecorder()
	h.handleAcceptInvite().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected token to remain usable after login-required response, got %d: %s", w.Code, w.Body.String())
	}
}

func TestHandleAcceptInviteRejectsAuthenticatedEmailMismatch(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	ownerHash, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash owner password: %v", err)
	}
	ownerID, err := store.CreateUser(context.Background(), "owner-mismatch-invite@example.com", ownerHash)
	if err != nil {
		t.Fatalf("failed to create owner user: %v", err)
	}
	inviteeHash, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash invitee password: %v", err)
	}
	inviteeID, err := store.CreateUser(context.Background(), "mismatch-invite@example.com", inviteeHash)
	if err != nil {
		t.Fatalf("failed to create invitee user: %v", err)
	}
	otherHash, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash other user password: %v", err)
	}
	otherID, err := store.CreateUser(context.Background(), "other-mismatch-invite@example.com", otherHash)
	if err != nil {
		t.Fatalf("failed to create other user: %v", err)
	}

	teamID := uuid.New()
	if _, err := store.DB().ExecContext(context.Background(),
		"INSERT INTO tenants (id, name, created_at) VALUES (?, ?, ?)",
		teamID, "Mismatch Invite", time.Now().UTC(),
	); err != nil {
		t.Fatalf("failed to insert team: %v", err)
	}
	if err := store.AddTeamMember(context.Background(), teamID, ownerID, database.TenantRoleOwner, ownerID); err != nil {
		t.Fatalf("failed to add owner to team: %v", err)
	}
	if _, err := store.CreateTeamInvite(context.Background(), teamID, "mismatch-invite@example.com", database.TenantRoleAdmin, &inviteeID, ownerID, false); err != nil {
		t.Fatalf("failed to create team invite: %v", err)
	}
	token, err := store.CreatePasswordResetToken(context.Background(), "mismatch-invite@example.com")
	if err != nil {
		t.Fatalf("failed to create invite token: %v", err)
	}
	otherToken, err := auth.GenerateToken(h.ctx.Config.JWTSecret, h.ctx.Config.PublicURL, otherID)
	if err != nil {
		t.Fatalf("failed to create auth token: %v", err)
	}

	body, _ := json.Marshal(map[string]string{"token": token})
	req := httptest.NewRequest(http.MethodPost, "/api/auth/accept-invite", bytes.NewReader(body))
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: otherToken})
	w := httptest.NewRecorder()
	h.handleAcceptInvite().ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d", http.StatusForbidden, w.Code)
	}
	assertInviteRejection(t, w, "invite_email_mismatch")

	correctToken, err := auth.GenerateToken(h.ctx.Config.JWTSecret, h.ctx.Config.PublicURL, inviteeID)
	if err != nil {
		t.Fatalf("failed to create correct auth token: %v", err)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/auth/accept-invite", bytes.NewReader(body))
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: correctToken})
	w = httptest.NewRecorder()
	h.handleAcceptInvite().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected token to remain usable after mismatch response, got %d: %s", w.Code, w.Body.String())
	}
}

func TestHandleLoginIncludesRecoveryCodeFactor(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	hashed, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	userID, err := store.CreateUser(context.Background(), "recovery-factor@example.com", hashed)
	if err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	secret, err := security.GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("generate totp secret: %v", err)
	}
	if err := store.EnableUserTOTP(context.Background(), userID, secret); err != nil {
		t.Fatalf("enable totp: %v", err)
	}

	codes, err := security.GenerateRecoveryCodes()
	if err != nil {
		t.Fatalf("generate recovery codes: %v", err)
	}
	hashes := make([]string, 0, len(codes))
	for _, code := range codes {
		hash, err := security.HashRecoveryCode(code)
		if err != nil {
			t.Fatalf("hash recovery code: %v", err)
		}
		hashes = append(hashes, hash)
	}
	if err := store.ReplaceUserRecoveryCodes(context.Background(), userID, hashes); err != nil {
		t.Fatalf("replace recovery codes: %v", err)
	}

	body, _ := json.Marshal(map[string]any{
		"email":    "recovery-factor@example.com",
		"password": "password123",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(body))
	w := httptest.NewRecorder()
	h.handleLogin().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, w.Code)
	}

	var resp loginResponse
	if err := json.UnmarshalRead(w.Body, &resp); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	if resp.Status != "mfa_required" {
		t.Fatalf("expected mfa_required status, got %q", resp.Status)
	}
	if !containsFactor(resp.Factors, "totp") {
		t.Fatalf("expected totp factor, got %v", resp.Factors)
	}
	if !containsFactor(resp.Factors, "recovery_code") {
		t.Fatalf("expected recovery code factor, got %v", resp.Factors)
	}
}

func TestHandleMFARecoveryCodeVerify(t *testing.T) {
	t.Parallel()
	h, store := setupAuthTestEnv(t)
	defer store.Close()

	hashed, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	userID, err := store.CreateUser(context.Background(), "recovery-verify@example.com", hashed)
	if err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	secret, err := security.GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("generate totp secret: %v", err)
	}
	if err := store.EnableUserTOTP(context.Background(), userID, secret); err != nil {
		t.Fatalf("enable totp: %v", err)
	}

	codes, err := security.GenerateRecoveryCodes()
	if err != nil {
		t.Fatalf("generate recovery codes: %v", err)
	}
	hashes := make([]string, 0, len(codes))
	for _, code := range codes {
		hash, err := security.HashRecoveryCode(code)
		if err != nil {
			t.Fatalf("hash recovery code: %v", err)
		}
		hashes = append(hashes, hash)
	}
	if err := store.ReplaceUserRecoveryCodes(context.Background(), userID, hashes); err != nil {
		t.Fatalf("replace recovery codes: %v", err)
	}

	loginBody, _ := json.Marshal(map[string]any{
		"email":       "recovery-verify@example.com",
		"password":    "password123",
		"remember_me": true,
	})
	loginReq := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(loginBody))
	loginW := httptest.NewRecorder()
	h.handleLogin().ServeHTTP(loginW, loginReq)
	if loginW.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, loginW.Code)
	}

	var loginResp loginResponse
	if err := json.UnmarshalRead(loginW.Body, &loginResp); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	if loginResp.ChallengeToken == "" {
		t.Fatal("expected challenge token")
	}

	t.Run("invalid code", func(t *testing.T) {
		body, _ := json.Marshal(map[string]string{
			"challenge_token": loginResp.ChallengeToken,
			"code":            "BAD-CODE",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/auth/mfa/recovery-code/verify", bytes.NewReader(body))
		w := httptest.NewRecorder()
		h.handleMFARecoveryCodeVerify().ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected status %d, got %d", http.StatusUnauthorized, w.Code)
		}

		challengeID, err := uuid.Parse(loginResp.ChallengeToken)
		if err != nil {
			t.Fatalf("parse challenge token: %v", err)
		}
		if _, found := h.ctx.AuthState.GetPasskeyLoginChallenge(challengeID); !found {
			t.Fatal("expected mfa challenge to remain after invalid recovery code")
		}
	})

	t.Run("success", func(t *testing.T) {
		body, _ := json.Marshal(map[string]string{
			"challenge_token": loginResp.ChallengeToken,
			"code":            codes[0],
		})
		req := httptest.NewRequest(http.MethodPost, "/api/auth/mfa/recovery-code/verify", bytes.NewReader(body))
		w := httptest.NewRecorder()
		h.handleMFARecoveryCodeVerify().ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("expected status %d, got %d", http.StatusOK, w.Code)
		}

		remaining, err := store.CountActiveRecoveryCodes(context.Background(), userID)
		if err != nil {
			t.Fatalf("count active recovery codes: %v", err)
		}
		if remaining != len(codes)-1 {
			t.Fatalf("expected %d remaining recovery codes, got %d", len(codes)-1, remaining)
		}

		challengeID, err := uuid.Parse(loginResp.ChallengeToken)
		if err != nil {
			t.Fatalf("parse challenge token: %v", err)
		}
		if _, found := h.ctx.AuthState.GetPasskeyLoginChallenge(challengeID); found {
			t.Fatal("expected mfa challenge to be deleted after recovery code verification")
		}

		cookies := w.Header().Values("Set-Cookie")
		foundAuth := false
		foundRemember := false
		for _, cookie := range cookies {
			if bytes.Contains([]byte(cookie), []byte(auth.CookieName+"=")) {
				foundAuth = true
			}
			if bytes.Contains([]byte(cookie), []byte(auth.RememberMeCookieName+"=")) {
				foundRemember = true
			}
		}
		if !foundAuth {
			t.Fatalf("expected auth cookie after recovery code verification")
		}
		if !foundRemember {
			t.Fatalf("expected remember me cookie after recovery code verification")
		}
	})
}

func containsFactor(factors []string, factor string) bool {
	return slices.Contains(factors, factor)
}
