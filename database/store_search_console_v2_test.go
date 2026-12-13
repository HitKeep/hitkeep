package database

import (
	"errors"
	"math"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
)

var searchConsoleV2TestDay = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

func searchConsoleV2TestKey(siteID uuid.UUID) SearchConsoleV2Key {
	return SearchConsoleV2Key{
		SiteID: siteID, PropertyURI: "sc-domain:example.test", Revision: uuid.New(), Scope: SearchConsoleScopeGenerativeAI,
	}
}

func beginSearchConsoleV2(t *testing.T, store *Store, key SearchConsoleV2Key, start, end time.Time) SearchConsoleV2Import {
	t.Helper()
	run, err := store.BeginSearchConsoleV2Import(t.Context(), key, start, end)
	requireNoDatabaseGoogleSearchConsoleError(t, err)
	return run
}

func stageSearchConsoleV2(t *testing.T, store *Store, run SearchConsoleV2Import, date time.Time, dataset string, facts ...SearchConsoleV2Fact) {
	t.Helper()
	aggregation := "byProperty"
	if dataset == "pages" || dataset == "detail" {
		aggregation = "byPage"
	}
	requireNoDatabaseGoogleSearchConsoleError(t, store.StageSearchConsoleV2Cell(t.Context(), run, SearchConsoleV2Cell{
		Date: date, Dataset: dataset, AggregationType: aggregation, Facts: facts,
	}))
}

func assertSearchConsoleV2Active(t *testing.T, store *Store, key SearchConsoleV2Key, dataset string, rows, clicks int64) {
	t.Helper()
	var count, sum int64
	err := store.DB().QueryRowContext(t.Context(), `
		SELECT count(*), coalesce(sum(f.clicks), 0)::BIGINT
		FROM search_console_v2_cells c
		JOIN search_console_v2_facts f USING (site_id, scope, generation, date, dataset)
		WHERE c.site_id = ? AND c.scope = ? AND c.property_uri = ? AND c.mapping_revision = ?
			AND c.published_at IS NOT NULL AND c.retired_at IS NULL AND c.dataset = ?`,
		key.SiteID, key.Scope, key.PropertyURI, key.Revision, dataset).Scan(&count, &sum)
	if err != nil || count != rows || sum != clicks {
		t.Fatalf("active %s %s: got (%d, %d), want (%d, %d), err=%v", key.Scope, dataset, count, sum, rows, clicks, err)
	}
}

func TestSearchConsoleV2OverallRequiresEveryDatasetAndPreservesV1(t *testing.T) {
	t.Parallel()
	store := newSearchConsoleTenantTestStore(t)
	ctx := t.Context()
	key := searchConsoleV2TestKey(uuid.New())
	key.Scope = SearchConsoleScopeOverall
	day := searchConsoleV2TestDay
	requireNoDatabaseGoogleSearchConsoleError(t, store.ReplaceSearchConsoleFacts(ctx, SearchConsoleFactScope{
		SiteID: key.SiteID, PropertyURI: key.PropertyURI, StartDate: day, EndDate: day, TotalsComplete: true,
	}, []SearchConsoleFactInput{{Date: day, Clicks: 13, Impressions: 20}}))

	datasets := []string{"property", "queries", "pages", "countries", "devices", "appearance", "audience", "detail"}
	if !slices.Equal(SearchConsoleV2Datasets(key.Scope), datasets) {
		t.Fatal("unexpected overall datasets")
	}
	const exact = 1<<53 + 1
	const page = "https://example.test/"
	run := beginSearchConsoleV2(t, store, key, day, day)
	stageSearchConsoleV2(t, store, run, day, "property", SearchConsoleV2Fact{Clicks: exact, Impressions: exact + 1})
	stageSearchConsoleV2(t, store, run, day, "queries", SearchConsoleV2Fact{Query: "example"})
	stageSearchConsoleV2(t, store, run, day, "pages", SearchConsoleV2Fact{Page: page})
	stageSearchConsoleV2(t, store, run, day, "countries", SearchConsoleV2Fact{Country: "usa"})
	stageSearchConsoleV2(t, store, run, day, "devices", SearchConsoleV2Fact{Device: "desktop"})
	stageSearchConsoleV2(t, store, run, day, "appearance", SearchConsoleV2Fact{Appearance: "VIDEO"})
	stageSearchConsoleV2(t, store, run, day, "audience", SearchConsoleV2Fact{Country: "usa", Device: "mobile"})

	// V1 checkpoints and a duplicate V2 checkpoint cannot fill the missing detail cell.
	_, err := store.DB().ExecContext(ctx, "INSERT INTO search_console_v2_cells SELECT * FROM search_console_v2_cells WHERE dataset = 'audience'")
	requireNoDatabaseGoogleSearchConsoleError(t, err)
	if err := store.PublishSearchConsoleV2Import(ctx, run); !errors.Is(err, ErrSearchConsoleV2Incomplete) {
		t.Fatalf("published duplicate in place of detail: %v", err)
	}
	if cells, err := store.SearchConsoleV2Coverage(ctx, key, day, day); err != nil || len(cells) != 0 {
		t.Fatalf("partial coverage leaked: %+v, %v", cells, err)
	}
	stageSearchConsoleV2(t, store, run, day, "audience", SearchConsoleV2Fact{Country: "usa", Device: "mobile"})
	stageSearchConsoleV2(t, store, run, day, "detail", SearchConsoleV2Fact{
		Query: "example", Page: page, Country: "us", Device: "desktop", Position: new(2.25),
	})
	requireNoDatabaseGoogleSearchConsoleError(t, store.PublishSearchConsoleV2Import(ctx, run))
	assertSearchConsoleV2Active(t, store, key, "property", 1, exact)
	var checked int
	err = store.DB().QueryRowContext(ctx, `
		SELECT count(*) FROM search_console_v2_facts WHERE
			(dataset = 'property' AND position IS NULL AND impressions = ?) OR
			(dataset = 'detail' AND query = 'example' AND page = ? AND country = 'USA' AND device = 'DESKTOP' AND position = 2.25) OR
			(dataset = 'appearance' AND appearance = 'VIDEO')`, int64(exact+1), page).Scan(&checked)
	if err != nil || checked != 3 {
		t.Fatalf("lost dimensions, nullable position or exact counts: %d, %v", checked, err)
	}
	assertTableCount(t, ctx, store, "search_console_facts", "site_id", key.SiteID, 1)
	assertTableCount(t, ctx, store, "search_console_totals_days", "site_id", key.SiteID, 1)

	ai := key
	ai.Scope = SearchConsoleScopeGenerativeAI
	aiRun := beginSearchConsoleV2(t, store, ai, day, day)
	stageSearchConsoleV2(t, store, aiRun, day, "property", SearchConsoleV2Fact{Clicks: 5, Impressions: 7})
	if err := store.PublishSearchConsoleV2Import(ctx, aiRun); !errors.Is(err, ErrSearchConsoleV2Incomplete) {
		t.Fatalf("overall pages completed AI: %v", err)
	}
	assertSearchConsoleV2Active(t, store, key, "property", 1, exact)
	assertSearchConsoleV2Active(t, store, ai, "property", 0, 0)
	stageSearchConsoleV2(t, store, aiRun, day, "pages")
	if err := store.PublishSearchConsoleV2Import(ctx, aiRun); !errors.Is(err, ErrSearchConsoleV2Incomplete) {
		t.Fatalf("published AI with no audience checkpoint: %v", err)
	}
	stageSearchConsoleV2(t, store, aiRun, day, "audience", SearchConsoleV2Fact{Country: "usa", Device: "mobile", Clicks: 1, Impressions: 3})
	requireNoDatabaseGoogleSearchConsoleError(t, store.PublishSearchConsoleV2Import(ctx, aiRun))
	assertSearchConsoleV2Active(t, store, ai, "property", 1, 5)
	assertSearchConsoleV2Active(t, store, ai, "audience", 1, 1)
	assertSearchConsoleV2Active(t, store, key, "property", 1, exact)
}

func TestSearchConsoleV2RefreshResumesAndReplacesOnlyCoveredWindow(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := newSearchConsoleTenantTestStore(t)
	key := searchConsoleV2TestKey(uuid.New())
	first := searchConsoleV2TestDay
	last := first.AddDate(0, 0, 1)
	initial := beginSearchConsoleV2(t, store, key, first, last)
	for _, day := range []time.Time{first, last} {
		stageSearchConsoleV2(t, store, initial, day, "audience")
		stageSearchConsoleV2(t, store, initial, day, "property", SearchConsoleV2Fact{Clicks: 8, Impressions: 11})
		stageSearchConsoleV2(t, store, initial, day, "pages", SearchConsoleV2Fact{Page: "https://example.test/old", Clicks: 4, Impressions: 5})
	}
	requireNoDatabaseGoogleSearchConsoleError(t, store.PublishSearchConsoleV2Import(ctx, initial))

	refresh := beginSearchConsoleV2(t, store, key, last, last)
	stageSearchConsoleV2(t, store, refresh, last, "pages", SearchConsoleV2Fact{Page: "https://example.test/transient", Clicks: 1, Impressions: 2})
	stageSearchConsoleV2(t, store, refresh, last, "pages")
	if err := store.PublishSearchConsoleV2Import(ctx, refresh); !errors.Is(err, ErrSearchConsoleV2Incomplete) {
		t.Fatalf("published incomplete refresh: %v", err)
	}
	assertSearchConsoleV2Active(t, store, key, "property", 2, 16)
	assertSearchConsoleV2Active(t, store, key, "pages", 2, 8)
	resumed, cells, err := store.PendingSearchConsoleV2Import(ctx, key)
	if err != nil || resumed == nil || resumed.Generation != refresh.Generation || len(cells) != 1 ||
		cells[0].Dataset != "pages" || cells[0].RowCount != 0 || cells[0].PublishedAt != nil || !cells[0].Date.Equal(last) {
		t.Fatalf("lost empty checkpoint: %+v, %+v, %v", resumed, cells, err)
	}
	if again := beginSearchConsoleV2(t, store, key, last, last); again.Generation != refresh.Generation {
		t.Fatal("same window discarded staging")
	}
	stageSearchConsoleV2(t, store, *resumed, last, "audience")
	stageSearchConsoleV2(t, store, *resumed, last, "property", SearchConsoleV2Fact{Clicks: 2, Impressions: 3})
	// Fail after the old cell has been removed and a new row appended.
	duplicate := SearchConsoleV2Fact{Clicks: 99, Impressions: 100}
	if err := store.StageSearchConsoleV2Cell(ctx, refresh, SearchConsoleV2Cell{
		Date: last, Dataset: "property", AggregationType: "byProperty", Facts: []SearchConsoleV2Fact{duplicate, duplicate},
	}); err == nil {
		t.Fatal("accepted duplicate dimension keys")
	}
	assertSearchConsoleV2Active(t, store, key, "property", 2, 16)
	requireNoDatabaseGoogleSearchConsoleError(t, store.PublishSearchConsoleV2Import(ctx, *resumed))
	assertSearchConsoleV2Active(t, store, key, "property", 2, 10)
	assertSearchConsoleV2Active(t, store, key, "pages", 1, 4)
	if pending, _, err := store.PendingSearchConsoleV2Import(ctx, key); err != nil || pending != nil {
		t.Fatalf("published generation remained pending: %+v, %v", pending, err)
	}
	if err := store.PublishSearchConsoleV2Import(ctx, refresh); !errors.Is(err, ErrSearchConsoleV2Stale) {
		t.Fatalf("reused published generation: %v", err)
	}
	cells, err = store.SearchConsoleV2Coverage(ctx, key, first.AddDate(0, 0, -1), last)
	if err != nil || len(cells) != 6 || !cells[0].Date.Equal(first) || !cells[4].Date.Equal(last) ||
		cells[4].Dataset != "pages" || cells[4].RowCount != 0 || cells[4].Truncated || cells[4].PublishedAt == nil ||
		cells[4].ImportedAt.IsZero() || cells[4].AggregationType != "byPage" {
		t.Fatalf("expected gap then two covered dates with vanished pages: %+v, %v", cells, err)
	}
	// Retain one superseded window only until the next import starts writing.
	assertTableCount(t, ctx, store, "search_console_v2_facts", "site_id", key.SiteID, 5)
	next := beginSearchConsoleV2(t, store, key, last, last)
	stageSearchConsoleV2(t, store, next, last, "property")
	assertTableCount(t, ctx, store, "search_console_v2_facts", "site_id", key.SiteID, 3)
	assertTableCount(t, ctx, store, "search_console_v2_cells", "site_id", key.SiteID, 7)
}

func TestSearchConsoleV2BoundsAndTruncation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := newSearchConsoleTenantTestStore(t)
	key := searchConsoleV2TestKey(uuid.New())
	day := time.Date(2026, 5, 18, 0, 0, 0, 0, time.UTC)
	for _, invalid := range []SearchConsoleV2Key{
		{Revision: key.Revision, PropertyURI: key.PropertyURI, Scope: key.Scope},
		{SiteID: key.SiteID, PropertyURI: key.PropertyURI, Scope: key.Scope},
		{SiteID: key.SiteID, Revision: key.Revision, Scope: key.Scope},
		{SiteID: key.SiteID, Revision: key.Revision, PropertyURI: key.PropertyURI, Scope: "other"},
	} {
		if _, err := store.BeginSearchConsoleV2Import(ctx, invalid, day, day); err == nil {
			t.Fatalf("accepted invalid key: %+v", invalid)
		}
	}
	for _, start := range []time.Time{day.AddDate(0, 0, -1), day.Add(time.Hour), day.AddDate(0, 0, 1)} {
		if _, err := store.BeginSearchConsoleV2Import(ctx, key, start, day); err == nil {
			t.Fatalf("accepted invalid AI date %v", start)
		}
	}
	if _, err := store.BeginSearchConsoleV2Import(ctx, key, day, day.AddDate(0, 0, 90)); err == nil {
		t.Fatal("accepted unbounded import")
	}
	run := beginSearchConsoleV2(t, store, key, day, day)
	page := SearchConsoleV2Fact{Page: "https://example.test/"}
	for _, cell := range []SearchConsoleV2Cell{
		{Date: day.AddDate(0, 0, 1), Dataset: "pages"},
		{Date: day, Dataset: "queries"},
		{Date: day, Dataset: "appearance"},
		{Date: day, Dataset: "countries"},
		{Date: day, Dataset: "devices"},
		{Date: day, Dataset: "audience", AggregationType: "byPage"},
		{Date: day, Dataset: "audience", AggregationType: "byProperty", Facts: []SearchConsoleV2Fact{{Country: "USA", Device: "TV"}}},
		{Date: day, Dataset: "audience", AggregationType: "byProperty", Facts: []SearchConsoleV2Fact{{Country: "123", Device: "mobile"}}},
		{Date: day, Dataset: "audience", AggregationType: "byProperty", Facts: []SearchConsoleV2Fact{{Country: "USA", Device: "mobile", Page: page.Page}}},
		{Date: day, Dataset: "audience", AggregationType: "byProperty", Facts: []SearchConsoleV2Fact{{Country: "USA", Device: "mobile", Position: new(1.5)}}},
		{Date: day, Dataset: "property", AggregationType: "auto"},
		{Date: day, Dataset: "property", AggregationType: "byProperty", Facts: []SearchConsoleV2Fact{page}},
		{Date: day, Dataset: "property", AggregationType: "byProperty", Facts: []SearchConsoleV2Fact{{Position: new(1.5)}}},
		{Date: day, Dataset: "pages", AggregationType: "byProperty", Facts: []SearchConsoleV2Fact{page}},
		{Date: day, Dataset: "pages", AggregationType: "byPage", Facts: []SearchConsoleV2Fact{{Page: page.Page, Clicks: -1}}},
	} {
		if err := store.StageSearchConsoleV2Cell(ctx, run, cell); err == nil {
			t.Fatalf("accepted invalid AI cell: %+v", cell)
		}
	}
	rows := make([]SearchConsoleV2Fact, SearchConsoleV2RowLimit+1)
	for i := range rows {
		rows[i] = SearchConsoleV2Fact{Page: page.Page + strconv.Itoa(i), Clicks: 1, Impressions: 2}
	}
	if err := store.StageSearchConsoleV2Cell(ctx, run, SearchConsoleV2Cell{Date: day, Dataset: "pages", AggregationType: "byPage", Facts: rows}); err == nil {
		t.Fatal("accepted too many rows")
	}
	rows = rows[:SearchConsoleV2RowLimit]
	stageSearchConsoleV2(t, store, run, day, "pages", rows...)
	stageSearchConsoleV2(t, store, run, day, "audience")
	stageSearchConsoleV2(t, store, run, day, "property", SearchConsoleV2Fact{Clicks: 50000, Impressions: 100000})
	requireNoDatabaseGoogleSearchConsoleError(t, store.PublishSearchConsoleV2Import(ctx, run))
	cells, err := store.SearchConsoleV2Coverage(ctx, key, day, day)
	if err != nil || len(cells) != 3 || cells[0].Truncated || !cells[1].Truncated || cells[1].RowCount != 50000 || cells[2].Truncated {
		t.Fatalf("unexpected truncation: %+v, %v", cells, err)
	}
	assertSearchConsoleV2Active(t, store, key, "pages", 50000, 50000)

	key.Scope = SearchConsoleScopeOverall
	run = beginSearchConsoleV2(t, store, key, day, day)
	if err := store.StageSearchConsoleV2Cell(ctx, run, SearchConsoleV2Cell{
		Date: day, Dataset: "property", AggregationType: "byProperty", Facts: []SearchConsoleV2Fact{{Position: new(math.NaN())}},
	}); err == nil {
		t.Fatal("accepted invalid position")
	}
}

func TestSearchConsoleV2FailureBoundToPendingGeneration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := newSearchConsoleTenantTestStore(t)
	key := searchConsoleV2TestKey(uuid.New())
	day := searchConsoleV2TestDay
	run := beginSearchConsoleV2(t, store, key, day, day)
	stageSearchConsoleV2(t, store, run, day, "property")
	retry := day.Add(6 * time.Hour)
	requireNoDatabaseGoogleSearchConsoleError(t, store.RecordSearchConsoleV2Failure(ctx, run, "untrusted", &retry))
	var category string
	if err := store.DB().QueryRowContext(ctx, "SELECT error_category FROM search_console_v2_imports WHERE generation = ?", run.Generation).Scan(&category); err != nil || category != "unknown" {
		t.Fatalf("unsafe stored category %q, %v", category, err)
	}
	pending, cells, err := store.PendingSearchConsoleV2Import(ctx, key)
	if err != nil || pending == nil || pending.ErrorCategory != "unknown" || pending.NextRetryAt == nil || !pending.NextRetryAt.Equal(retry) || len(cells) != 1 {
		t.Fatalf("lost failure or checkpoint: %+v, %v, %v", pending, cells, err)
	}
	stageSearchConsoleV2(t, store, *pending, day, "pages")
	pending, cells, err = store.PendingSearchConsoleV2Import(ctx, key)
	if err != nil || pending == nil || pending.ErrorCategory != "" || pending.NextRetryAt != nil || len(cells) != 2 {
		t.Fatalf("failure did not clear on progress: %+v, %v, %v", pending, cells, err)
	}
	stageSearchConsoleV2(t, store, *pending, day, "audience")
	requireNoDatabaseGoogleSearchConsoleError(t, store.PublishSearchConsoleV2Import(ctx, *pending))
	beginSearchConsoleV2(t, store, key, day, day)
	if err := store.RecordSearchConsoleV2Failure(ctx, run, "quota_limited", &retry); !errors.Is(err, ErrSearchConsoleV2Stale) {
		t.Fatalf("late error: %v", err)
	}
}

func TestSearchConsoleV2InvalidatesOnlyConflictingDates(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := newSearchConsoleTenantTestStore(t)
	key := searchConsoleV2TestKey(uuid.New())
	key.Scope = SearchConsoleScopeOverall
	first := searchConsoleV2TestDay
	last := first.AddDate(0, 0, 1)
	datasets := SearchConsoleV2Datasets(key.Scope)
	run := beginSearchConsoleV2(t, store, key, first, last)
	for _, dataset := range datasets {
		if dataset == "property" {
			stageSearchConsoleV2(t, store, run, first, dataset, SearchConsoleV2Fact{Clicks: 1, Impressions: 5})
		} else {
			stageSearchConsoleV2(t, store, run, first, dataset)
		}
		if dataset == "audience" {
			stageSearchConsoleV2(t, store, run, last, dataset, SearchConsoleV2Fact{Country: "USA", Device: "MOBILE", Clicks: 4, Impressions: 8})
		} else {
			stageSearchConsoleV2(t, store, run, last, dataset)
		}
	}
	if err := store.PublishSearchConsoleV2Import(ctx, run); !errors.Is(err, ErrSearchConsoleV2Inconsistent) {
		t.Fatalf("published without a property observation: %v", err)
	}
	pending, cells, err := store.PendingSearchConsoleV2Import(ctx, key)
	if err != nil || pending == nil || pending.Generation != run.Generation || len(cells) != len(datasets) {
		t.Fatalf("lost unaffected progress: %+v, %+v, %v", pending, cells, err)
	}
	for _, cell := range cells {
		if !cell.Date.Equal(first) {
			t.Fatalf("kept a conflicting checkpoint: %+v", cell)
		}
	}
	assertSearchConsoleV2Active(t, store, key, "property", 0, 0)
	if err := store.PublishSearchConsoleV2Import(ctx, run); !errors.Is(err, ErrSearchConsoleV2Incomplete) {
		t.Fatalf("invalidated cells counted as complete: %v", err)
	}
	for _, dataset := range datasets {
		switch dataset {
		case "property":
			stageSearchConsoleV2(t, store, run, last, dataset, SearchConsoleV2Fact{Clicks: 2, Impressions: 6})
		case "audience":
			stageSearchConsoleV2(t, store, run, last, dataset, SearchConsoleV2Fact{Country: "USA", Device: "MOBILE", Clicks: 2, Impressions: 6})
		default:
			stageSearchConsoleV2(t, store, run, last, dataset)
		}
	}
	requireNoDatabaseGoogleSearchConsoleError(t, store.PublishSearchConsoleV2Import(ctx, run))
	assertSearchConsoleV2Active(t, store, key, "property", 2, 3)
	assertSearchConsoleV2Active(t, store, key, "audience", 1, 2)
}
