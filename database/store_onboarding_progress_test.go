package database

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func TestOnboardingUsesTheSiteThatReachedEachMilestone(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, user, first := setupAppenderStore(t)
	second, err := store.CreateSite(ctx, user, "second.example")
	if err != nil {
		t.Fatal(err)
	}
	intent := "conversions"
	if err := store.UpsertUserPreferences(ctx, user, api.UserPreferences{OnboardingIntent: &intent}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := store.RecordHitActivity(ctx, []*api.Hit{{SiteID: second.ID, Timestamp: now}}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordEventActivity(ctx, []*api.Event{{SiteID: second.ID, Timestamp: now, Name: "outbound_click"}}); err != nil {
		t.Fatal(err)
	}
	steps := func() map[string]api.OnboardingStep {
		t.Helper()
		state, err := store.GetUserOnboarding(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		out := make(map[string]api.OnboardingStep)
		for _, step := range state.Steps {
			out[step.Key] = step
		}
		return out
	}
	current := steps()
	for _, key := range []string{"verify_tracking", "automatic_events"} {
		step := current[key]
		if !step.Complete || step.SiteID != second.ID.String() || step.SiteDomain != second.Domain {
			t.Fatalf("wrong activity target: %+v", step)
		}
	}
	if step := current["create_goal"]; step.Complete || step.SiteID != "" || step.SiteDomain != "" {
		t.Fatalf("ambiguous target: %+v", step)
	}
	if err := store.CreateGoal(ctx, &api.Goal{SiteID: first.ID, Name: "Signup", Type: "path", Value: "/signup"}); err != nil {
		t.Fatal(err)
	}
	if step := steps()["create_goal"]; !step.Complete || step.SiteID != first.ID.String() || step.SiteDomain != first.Domain {
		t.Fatalf("wrong goal target: %+v", step)
	}
}

func TestOnboardingSiteActivityQueryCount(t *testing.T) {
	ctx := t.Context()
	store := listQueryTestStore(t)
	user, err := store.CreateUser(ctx, "onboarding@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	var sites []api.Site
	for i := range 10 {
		site, err := store.CreateSite(ctx, user, fmt.Sprintf("s%d.example.test", i))
		if err != nil {
			t.Fatal(err)
		}
		sites = append(sites, *site)
	}
	perSite, _ := measureQueryLog(t, store, func() {
		for _, site := range sites {
			if _, err := store.GetSiteTrackingStatus(ctx, site.ID, time.Now()); err != nil {
				t.Fatal(err)
			}
		}
	})
	// Calibrate against the same parameterized read for a single site.
	measure := func(sites []api.Site) int {
		t.Helper()
		count, _ := measureQueryLog(t, store, func() {
			_, err := store.onboardingSiteProgress(ctx, sites, "conversions", func(context.Context, uuid.UUID) (*Store, error) { return store, nil })
			if err != nil {
				t.Fatal(err)
			}
		})
		return count
	}
	one, many := measure(sites[:1]), measure(sites)
	t.Logf("onboarding activity query log entries: per-site=%d grouped-one=%d grouped-ten=%d", perSite, one, many)
	if one < 1 || many != one || perSite <= many {
		t.Fatal("expected one grouped read per resolved analytics store")
	}
}
