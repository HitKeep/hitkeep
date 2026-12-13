package database

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	json "hitkeep/jsonapi"
)

func TestSearchConsoleContextDailyActivity(t *testing.T) {
	store := newSearchConsoleTenantTestStore(t)
	day := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	site := api.Site{ID: uuid.New(), Domain: "context.example.test", CreatedAt: day.AddDate(-1, 0, 0)}
	other := api.Site{ID: uuid.New(), Domain: "other.example.test", CreatedAt: site.CreatedAt}
	for _, s := range []*api.Site{&site, &other} {
		requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertSiteMirror(t.Context(), s))
	}
	// Pacific November 1 spans 25 hours. Both repeated 01:30s are on
	// that day. The same session is counted again across midnight.
	start := day.Add(7 * time.Hour)
	next := start.Add(25 * time.Hour)
	end := next.AddDate(0, 0, 4)
	session := uuid.New()
	ref := "https://chatgpt.com/"
	createAIActivityHits(t, store, site.ID, []*api.Hit{
		{Timestamp: start.Add(-time.Microsecond), Path: "/before"},
		{Timestamp: start, Path: "/", SessionID: session, Referrer: &ref},
		{Timestamp: start.Add(90 * time.Minute), Path: "/a", UserAgent: new(uaAIActivityGPT)},
		{Timestamp: start.Add(150 * time.Minute), Path: "/b", UserAgent: new(uaAIActivityClaude)},
		{Timestamp: next.Add(-time.Microsecond), Path: "/c", SessionID: session, Referrer: &ref},
		{Timestamp: next, Path: "/d", SessionID: session, Referrer: &ref},
		{Timestamp: next.AddDate(0, 0, 1), Path: "/e"},
		{Timestamp: end, Path: "/after"},
	})
	fetch := func(at time.Time) *api.AIFetch {
		return aiActivityFetch(at, "GPTBot", "OpenAI", "", "/test", 404, 10, 100)
	}
	createAIActivityFetches(t, store, site.ID, []*api.AIFetch{
		fetch(start.Add(-time.Microsecond)), fetch(next.Add(-time.Microsecond)),
		fetch(next.AddDate(0, 0, 2)), fetch(end),
	})
	createAIActivityHits(t, store, other.ID, []*api.Hit{{Timestamp: start, Path: "/", UserAgent: new(uaAIActivityGPT)}})
	createAIActivityFetches(t, store, other.ID, []*api.AIFetch{fetch(start)})

	p := SearchConsoleContextParams{From: day, To: day.AddDate(0, 0, 4), MappingRevision: uuid.New()}
	got, err := store.GetSearchConsoleContext(t.Context(), site, p, end.AddDate(0, 0, 3))
	if err != nil {
		t.Fatal(err)
	}
	date := func(i int) api.DateOnly { return api.NewDateOnly(day.AddDate(0, 0, i)) }
	want := api.SearchConsoleContext{
		MappingRevision: p.MappingRevision, From: date(0), To: date(4),
		Series: []api.SearchConsoleContextPoint{
			{Date: date(0), Sessions: new(int64(3)), AIReferrals: new(int64(1)), AIRequests: new(int64(3))},
			{Date: date(1), Sessions: new(int64(1)), AIReferrals: new(int64(1)), AIRequests: new(int64(0))},
			{Date: date(2), Sessions: new(int64(1)), AIReferrals: new(int64(0)), AIRequests: new(int64(0))},
			{Date: date(3), AIRequests: new(int64(1))},
			{Date: date(4)},
		},
	}
	if !reflect.DeepEqual(got, want) {
		body, err := json.Marshal(got)
		t.Fatalf("unexpected daily context: %s (%v)", body, err)
	}
}

func TestSearchConsoleContextLagAndRetention(t *testing.T) {
	store := newSearchConsoleTenantTestStore(t)
	day := time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC)
	site := api.Site{ID: uuid.New(), Domain: "spring.example.test", CreatedAt: day.AddDate(-1, 0, 0)}
	requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertSiteMirror(t.Context(), &site))
	// March 8 ends after 23 hours. March 11 starts at 07:00 UTC.
	start := day.Add(8 * time.Hour)
	now := day.AddDate(0, 0, 3).Add(7 * time.Hour)
	p := SearchConsoleContextParams{From: day.AddDate(0, 0, -1), To: day, MappingRevision: uuid.New()}
	createAIActivityHits(t, store, site.ID, []*api.Hit{
		{Timestamp: start.Add(-time.Second), Path: "/prior"},
		{Timestamp: start, Path: "/first"},
		{Timestamp: start.Add(23 * time.Hour), Path: "/next"},
	})
	if _, err := store.GetSearchConsoleContext(t.Context(), site, p, now.Add(-time.Second)); !errors.Is(err, ErrInvalidSearchConsoleContext) {
		t.Fatalf("expected Pacific three-day lag, got %v", err)
	}
	site.DataRetentionDays = 3
	check := func(at time.Time, retained bool) {
		t.Helper()
		got, err := store.GetSearchConsoleContext(t.Context(), site, p, at)
		if err != nil || len(got.Series) != 2 {
			t.Fatalf("context: %+v, %v", got, err)
		}
		if got.Series[0] != (api.SearchConsoleContextPoint{Date: api.NewDateOnly(p.From)}) {
			t.Fatal("partially retained prior day exposed")
		}
		last := got.Series[1]
		if retained {
			if last.Sessions == nil || *last.Sessions != 1 {
				t.Fatal("expected one session on short day")
			}
		} else if last != (api.SearchConsoleContextPoint{Date: api.NewDateOnly(day)}) {
			t.Fatal("partial date must have no values")
		}
	}
	check(now, true)
	check(now.Add(time.Hour), true)
	check(now.Add(time.Hour+time.Second), false)
	site.DataRetentionDays = 0
	site.CreatedAt = start.Add(time.Second)
	check(now, false)
}
