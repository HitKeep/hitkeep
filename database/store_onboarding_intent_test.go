package database

import (
	"testing"
	"time"
	"uuid"

	"hitkeep/api"
)

func TestOnboardingIntentPreservesLocaleAndSelectsSteps(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, user, _ := setupAppenderStore(t)
	if err := store.UpsertUserPreferences(ctx, user, api.UserPreferences{DefaultLocale: "nl"}); err != nil {
		t.Fatal(err)
	}
	for _, intent := range []string{"portfolio", "referrals", "conversions", "plausible_migration", ""} {
		if err := store.UpsertUserPreferences(ctx, user, api.UserPreferences{OnboardingIntent: &intent}); err != nil {
			t.Fatal(err)
		}
		prefs, err := store.GetUserPreferences(ctx, user)
		if err != nil || prefs.DefaultLocale != "nl" {
			t.Fatalf("prefs=%+v err=%v", prefs, err)
		}
		onboarding, err := store.GetUserOnboarding(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		if onboarding.Intent != intent || onboarding.Steps[0].Key != "create_site" || onboarding.Steps[1].Key != "verify_tracking" {
			t.Fatal(onboarding)
		}
		steps := map[string]bool{}
		for _, step := range onboarding.Steps {
			steps[step.Key] = true
		}
		if steps["invite_teammate"] != (intent == "portfolio") || steps["create_goal"] != (intent == "conversions") || steps["import_plausible"] != (intent == "plausible_migration") || steps["connect_agent"] {
			t.Fatal(intent, steps)
		}
	}
}

func TestOnboardingConnectAgentReflectsActiveMCPGrant(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, user, site := setupAppenderStore(t)
	teamID, err := store.GetActiveTenantID(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	const mcpAudience = "https://analytics.example/mcp"
	const apiAudience = "https://analytics.example/api"
	opts := OnboardingOptions{IncludeConnectAgent: true, AgentAudience: mcpAudience}

	findConnectAgent := func() api.OnboardingStep {
		t.Helper()
		onboarding, err := store.GetUserOnboardingWithOptions(ctx, user, opts, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(onboarding.Steps) < 3 || onboarding.Steps[0].Key != "create_site" || onboarding.Steps[1].Key != "connect_agent" || onboarding.Steps[2].Key != "verify_tracking" {
			t.Fatalf("unexpected step order: %+v", onboarding.Steps)
		}
		return onboarding.Steps[1]
	}

	if step := findConnectAgent(); step.Complete || step.Current != 0 || step.Target != 1 {
		t.Fatalf("expected incomplete connect_agent before grants, got %+v", step)
	}

	runOAuth := func(fn func(*OAuthTransaction) error) {
		t.Helper()
		tx, err := store.BeginOAuth(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := fn(tx); err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}

	// An API-audience grant (e.g. WordPress) must not mark connect_agent complete.
	now := time.Now().UTC()
	runOAuth(func(tx *OAuthTransaction) error {
		return tx.CreateGrant(ctx, OAuthGrant{
			ID:         uuid.NewV7(),
			UserID:     uuid.UUID(user),
			TeamID:     uuid.UUID(teamID),
			SiteIDs:    []uuid.UUID{uuid.UUID(site.ID)},
			ClientID:   "https://wordpress.example/client",
			ClientName: "WordPress",
			Audience:   apiAudience,
			Scopes:     []string{"analytics:read"},
			CreatedAt:  now,
			ExpiresAt:  now.Add(time.Hour),
		})
	})
	if step := findConnectAgent(); step.Complete {
		t.Fatalf("api-audience grant must not complete connect_agent: %+v", step)
	}

	// Active MCP grant completes connect_agent.
	mcpGrantID := uuid.NewV7()
	runOAuth(func(tx *OAuthTransaction) error {
		return tx.CreateGrant(ctx, OAuthGrant{
			ID:         mcpGrantID,
			UserID:     uuid.UUID(user),
			TeamID:     uuid.UUID(teamID),
			SiteIDs:    []uuid.UUID{uuid.UUID(site.ID)},
			ClientID:   "https://claude.ai/oauth/client",
			ClientName: "Claude",
			Audience:   mcpAudience,
			Scopes:     []string{"sites:read", "analytics:read"},
			CreatedAt:  now,
			ExpiresAt:  now.Add(time.Hour),
		})
	})
	if step := findConnectAgent(); !step.Complete || step.Current != 1 || step.Target != 1 {
		t.Fatalf("expected complete connect_agent with active MCP grant, got %+v", step)
	}

	// Revoking the MCP grant resets connect_agent back to incomplete.
	runOAuth(func(tx *OAuthTransaction) error {
		return tx.RevokeGrant(ctx, mcpGrantID)
	})
	if step := findConnectAgent(); step.Complete || step.Current != 0 {
		t.Fatalf("revoked MCP grant must not complete connect_agent: %+v", step)
	}
}
