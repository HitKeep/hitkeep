package database

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func TestSearchConsoleScheduledCutover(t *testing.T) {
	ctx := t.Context()
	store := newSearchConsoleTenantTestStore(t)
	key := searchConsoleV2TestKey(uuid.New())
	key.Scope = SearchConsoleScopeOverall
	end := searchConsoleV2TestDay
	older := end.AddDate(0, 0, -1)
	for _, property := range []string{key.PropertyURI, "sc-domain:other.test"} {
		requireNoDatabaseGoogleSearchConsoleError(t, store.ReplaceSearchConsoleFacts(ctx, SearchConsoleFactScope{
			SiteID: key.SiteID, PropertyURI: property, StartDate: older, EndDate: end, TotalsComplete: true,
		}, []SearchConsoleFactInput{
			{Date: older, Country: "USA", Device: "MOBILE", Clicks: 3, Impressions: 9},
			{Date: end, Country: "USA", Device: "MOBILE", Clicks: 7, Impressions: 21},
		}))
	}
	params := api.SearchConsoleReportParams{SiteID: key.SiteID, PropertyURI: key.PropertyURI, MappingRevision: key.Revision, Start: older, End: end}
	check := func(want int) {
		t.Helper()
		got, err := store.GetSearchConsoleOverview(ctx, params)
		if err != nil || got.Clicks != want {
			t.Fatalf("overview = %+v, want %d, err %v", got, want, err)
		}
	}
	run, err := store.BeginScheduledSearchConsoleImport(ctx, key, end, end)
	requireNoDatabaseGoogleSearchConsoleError(t, err)
	stageSearchConsoleV2(t, store, run, end, "property", SearchConsoleV2Fact{Clicks: 12, Impressions: 30, Position: new(2.5)})
	if err := store.PublishSearchConsoleV2Import(ctx, run); !errors.Is(err, ErrSearchConsoleV2Incomplete) {
		t.Fatalf("incomplete publication: %v", err)
	}
	check(10)
	assertTableCount(t, ctx, store, "search_console_totals_days", "site_id", key.SiteID, 4)
	stageSearchConsoleV2(t, store, run, end, "queries", SearchConsoleV2Fact{Query: "visible", Clicks: 8, Impressions: 20})
	stageSearchConsoleV2(t, store, run, end, "pages", SearchConsoleV2Fact{Page: "https://example.test/", Clicks: 9, Impressions: 25})
	stageSearchConsoleV2(t, store, run, end, "audience", SearchConsoleV2Fact{Country: "USA", Device: "MOBILE", Clicks: 5, Impressions: 13})
	stageSearchConsoleV2(t, store, run, end, "detail", SearchConsoleV2Fact{
		Query: "visible", Page: "https://example.test/", Country: "USA", Device: "MOBILE", Clicks: 2, Impressions: 10,
	})
	for _, dataset := range []string{"countries", "devices", "appearance"} {
		stageSearchConsoleV2(t, store, run, end, dataset)
	}
	requireNoDatabaseGoogleSearchConsoleError(t, store.PublishSearchConsoleV2Import(ctx, run))
	check(15)
	assertTableCount(t, ctx, store, "search_console_facts", "site_id", key.SiteID, 3)
	assertTableCount(t, ctx, store, "search_console_totals_days", "site_id", key.SiteID, 3)
	series, err := store.GetSearchConsoleSeries(ctx, params)
	if err != nil || len(series.Series) != 2 || series.Series[1].Clicks != 12 {
		t.Fatalf("series = %+v, err %v", series, err)
	}
	params.Start = end
	for _, tc := range []struct {
		dimension, page, country, device string
		want                             int
	}{
		{"query", "", "", "", 8}, {"page", "", "", "", 9},
		{"query", "/", "us", "", 2}, {"device", "", "us", "", 5},
	} {
		p := params
		p.Path, p.Country, p.Device = tc.page, tc.country, tc.device
		rows, err := store.GetSearchConsoleDimension(ctx, p, tc.dimension)
		if err != nil || len(rows.Rows) != 1 || rows.Rows[0].Clicks != tc.want {
			t.Fatalf("%+v = %+v, err %v", tc, rows, err)
		}
	}
	params.MappingRevision = uuid.New()
	check(0)
	params.PropertyURI = "sc-domain:other.test"
	check(7)
}

func TestSearchConsoleScheduledReusesPublishedDays(t *testing.T) {
	ctx := t.Context()
	store := newSearchConsoleTenantTestStore(t)
	key := searchConsoleV2TestKey(uuid.New())
	key.Scope = SearchConsoleScopeOverall
	start := searchConsoleV2TestDay
	end := start.AddDate(0, 0, 7)
	prior := beginSearchConsoleV2(t, store, key, start, start)
	for _, dataset := range SearchConsoleV2Datasets(key.Scope) {
		stageSearchConsoleV2(t, store, prior, start, dataset)
	}
	requireNoDatabaseGoogleSearchConsoleError(t, store.PublishSearchConsoleV2Import(ctx, prior))
	run, err := store.BeginScheduledSearchConsoleImport(ctx, key, start, end)
	requireNoDatabaseGoogleSearchConsoleError(t, err)
	pending, cells, err := store.PendingSearchConsoleV2Import(ctx, key)
	if err != nil || pending == nil || !pending.Scheduled || len(cells) != 8 {
		t.Fatalf("expected full reuse of old published day, got run=%+v cells=%d err=%v", pending, len(cells), err)
	}
	for day := start.AddDate(0, 0, 1); !day.After(end); day = day.Add(24 * time.Hour) {
		for _, dataset := range SearchConsoleV2Datasets(key.Scope) {
			stageSearchConsoleV2(t, store, run, day, dataset)
		}
	}
	requireNoDatabaseGoogleSearchConsoleError(t, store.PublishSearchConsoleV2Import(ctx, run))
	active, err := store.SearchConsoleV2Coverage(ctx, key, start, end)
	if err != nil || len(active) != 64 {
		t.Fatalf("published coverage %d, err %v", len(active), err)
	}
}

func TestSearchConsoleScheduledBlankCannotEraseLegacyObservation(t *testing.T) {
	ctx := t.Context()
	store := newSearchConsoleTenantTestStore(t)
	key := searchConsoleV2TestKey(uuid.New())
	key.Scope = SearchConsoleScopeOverall
	day := searchConsoleV2TestDay
	requireNoDatabaseGoogleSearchConsoleError(t, store.ReplaceSearchConsoleFacts(ctx, SearchConsoleFactScope{
		SiteID: key.SiteID, PropertyURI: key.PropertyURI, StartDate: day, EndDate: day,
	}, []SearchConsoleFactInput{{Date: day, Query: "previous", Clicks: 4, Impressions: 8}}))
	run, err := store.BeginScheduledSearchConsoleImport(ctx, key, day, day)
	requireNoDatabaseGoogleSearchConsoleError(t, err)
	for _, dataset := range SearchConsoleV2Datasets(key.Scope) {
		stageSearchConsoleV2(t, store, run, day, dataset)
	}
	if err := store.PublishSearchConsoleV2Import(ctx, run); !errors.Is(err, ErrSearchConsoleV2Inconsistent) {
		t.Fatalf("blank property replaced known traffic: %v", err)
	}
	assertTableCount(t, ctx, store, "search_console_facts", "site_id", key.SiteID, 1)
	active, staged, err := store.PendingSearchConsoleV2Import(ctx, key)
	if err != nil || active == nil || len(staged) != 0 {
		t.Fatalf("expected affected day to reopen: %+v, cells=%d, err=%v", active, len(staged), err)
	}
}
