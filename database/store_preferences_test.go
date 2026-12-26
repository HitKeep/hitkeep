package database

import (
	"testing"

	"hitkeep/api"
)

func TestPreferenceLayoutsPatchAndReset(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, user, _ := setupAppenderStore(t)
	for _, patch := range []api.UserPreferences{
		{
			DefaultLocale:    "nl",
			MetricCardOrders: map[string][]string{"dashboard": {"content"}, "events": {"goals"}},
			MetricCardSpans:  map[string]map[string]int{"dashboard": {"content": 4, "ai": 3}, "events": {"goals": 6}},
		},
		{MetricCardOrders: map[string][]string{"events": {}}},
		{MetricCardSpans: map[string]map[string]int{"dashboard": {"ai": 2}}},
	} {
		if err := store.UpsertUserPreferences(ctx, user, patch); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.GetUserPreferences(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	if got.DefaultLocale != "nl" || len(got.MetricCardOrders) != 1 || len(got.MetricCardOrders["dashboard"]) != 1 ||
		got.MetricCardSpans["events"]["goals"] != 6 || len(got.MetricCardSpans["dashboard"]) != 1 || got.MetricCardSpans["dashboard"]["ai"] != 2 {
		t.Fatalf("unexpected patched preferences: %+v", got)
	}
	if err := store.UpsertUserPreferences(ctx, user, api.UserPreferences{
		MetricCardOrders: map[string][]string{"dashboard": {}},
		MetricCardSpans:  map[string]map[string]int{"dashboard": {}, "events": {}},
	}); err != nil {
		t.Fatal(err)
	}
	got, err = store.GetUserPreferences(ctx, user)
	if err != nil || len(got.MetricCardSpans) != 0 || len(got.MetricCardOrders) != 0 {
		t.Fatalf("reset preferences: %+v, err %v", got, err)
	}
}
