package database

import (
	"testing"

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
		if steps["invite_teammate"] != (intent == "portfolio") || steps["create_goal"] != (intent == "conversions") || steps["import_plausible"] != (intent == "plausible_migration") {
			t.Fatal(intent, steps)
		}
	}
}
