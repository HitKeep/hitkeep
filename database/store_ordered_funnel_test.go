package database

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func TestOrderedFunnelStatsAndSeries(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, _, site := setupAppenderStore(t)
	start := time.Date(2026, 1, 2, 23, 59, 0, 0, time.UTC)
	funnel := api.Funnel{Name: "Checkout", SiteID: site.ID, Steps: []api.FunnelStep{{Type: "path", Value: "/A"}, {Type: "event", Value: "B"}, {Type: "path", Value: "/C"}}}
	if err := store.CreateFunnel(ctx, &funnel); err != nil {
		t.Fatal(err)
	}
	for _, journey := range []string{"ABC", "BAC", "ACB", "BABCC"} {
		session := uuid.New()
		for i, step := range journey {
			at := start.Add(time.Duration(i) * time.Minute)
			var err error
			if step == 'B' {
				err = store.CreateEvent(ctx, &api.Event{SiteID: site.ID, SessionID: session, Name: "B", Timestamp: at})
			} else {
				err = store.CreateHit(ctx, &api.Hit{SiteID: site.ID, SessionID: session, PageID: uuid.New(), Path: "/" + string(step), Timestamp: at})
			}
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, span := range []time.Duration{time.Hour, 72 * time.Hour} {
		params := api.AnalyticsParams{SiteID: site.ID, Start: start.Add(-time.Minute), End: start.Add(span)}
		stats, err := store.GetFunnelStats(ctx, funnel.ID, params)
		if err != nil {
			t.Fatal(err)
		}
		for i, want := range []int{4, 3, 2} {
			if stats.Steps[i].Visitors != want {
				t.Fatalf("step %d: %+v", i, stats.Steps)
			}
		}
		series, err := store.GetFunnelTimeseries(ctx, params, []uuid.UUID{funnel.ID})
		if err != nil {
			t.Fatal(err)
		}
		var entries, completions int
		for _, point := range series {
			entries += point.Entries
			completions += point.Completions
			if point.Time.Before(start.Truncate(24*time.Hour).AddDate(0, 0, 1)) && point.Completions > 0 {
				t.Fatalf("completion attributed before final step: %+v", point)
			}
		}
		if entries != 4 || completions != 2 {
			t.Fatalf("entries=%d completions=%d", entries, completions)
		}
	}
}
