package user

import (
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
	"uuid"

	"hitkeep/api"
	"hitkeep/database"
)

func TestHandleGetUserOnboardingConnectAgentGating(t *testing.T) {
	t.Parallel()
	h, store, userID := setupUserSecurityTestEnv(t)
	defer store.Close()

	site, err := store.CreateSite(t.Context(), userID, "onboarding-agent.example.com")
	if err != nil {
		t.Fatal(err)
	}
	teamID, err := store.GetActiveTenantID(t.Context(), userID)
	if err != nil {
		t.Fatal(err)
	}
	provider := bootstrapOAuthProvider(t, h, true)
	h.ctx.OAuthProvider = provider

	getOnboarding := func() api.UserOnboarding {
		t.Helper()
		req := withTestUser(httptest.NewRequest(http.MethodGet, "/api/user/onboarding", nil), userID)
		w := httptest.NewRecorder()
		h.handleGetUserOnboarding().ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
		var out api.UserOnboarding
		if err := json.UnmarshalRead(w.Body, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	hasConnectAgent := func(o api.UserOnboarding) (api.OnboardingStep, bool) {
		for _, step := range o.Steps {
			if step.Key == "connect_agent" {
				return step, true
			}
		}
		return api.OnboardingStep{}, false
	}

	// AI disabled -> connect_agent omitted even when MCP is enabled.
	h.ctx.Config.AIEnabled = false
	h.ctx.Config.MCPEnabled = true
	if _, ok := hasConnectAgent(getOnboarding()); ok {
		t.Fatal("connect_agent must be omitted when AI is disabled")
	}

	// AI enabled but MCP disabled -> connect_agent omitted so user is not sent to unavailable page.
	h.ctx.Config.AIEnabled = true
	h.ctx.Config.MCPEnabled = false
	if _, ok := hasConnectAgent(getOnboarding()); ok {
		t.Fatal("connect_agent must be omitted when MCP is disabled")
	}

	// AI + MCP + OAuth ready -> connect_agent included and initially incomplete.
	h.ctx.Config.AIEnabled = true
	h.ctx.Config.MCPEnabled = true
	step, ok := hasConnectAgent(getOnboarding())
	if !ok || step.Complete {
		t.Fatalf("expected incomplete connect_agent step, got present=%v step=%+v", ok, step)
	}

	// Active MCP grant marks connect_agent complete and bootstrap assistant connected.
	now := time.Now().UTC()
	tx, err := store.BeginOAuth(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.CreateGrant(t.Context(), database.OAuthGrant{
		ID:         uuid.NewV7(),
		UserID:     uuid.UUID(userID),
		TeamID:     uuid.UUID(teamID),
		SiteIDs:    []uuid.UUID{uuid.UUID(site.ID)},
		ClientID:   "https://claude.ai/oauth/client",
		ClientName: "Claude",
		Audience:   provider.Resource("mcp"),
		Scopes:     []string{"sites:read", "analytics:read"},
		CreatedAt:  now,
		ExpiresAt:  now.Add(time.Hour),
	}); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	step, ok = hasConnectAgent(getOnboarding())
	if !ok || !step.Complete {
		t.Fatalf("expected complete connect_agent step after MCP grant, got present=%v step=%+v", ok, step)
	}
	if conn := h.assistantConnectionResponse(t.Context(), userID); !conn.Connected {
		t.Fatalf("expected bootstrap assistant connection connected=true, got %+v", conn)
	}
}
