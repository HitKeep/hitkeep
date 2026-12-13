package worker

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/database"
)

func TestRetentionSearchConsolePublishedAndPending(t *testing.T) {
	ctx := t.Context()
	store := newTestStore(t)
	site := seedSite(t, ctx, store, 7)
	dir := filepath.Join(t.TempDir(), "archive")
	w := NewRetentionWorker(newTestTenantMgr(t, store), dir, 365, nil)
	now := time.Now().UTC().Truncate(24 * time.Hour)
	old, recent := now.AddDate(0, 0, -14), now.AddDate(0, 0, -2)
	key := database.SearchConsoleV2Key{
		SiteID: site, PropertyURI: "sc-domain:example.org", Revision: uuid.New(),
		Scope: database.SearchConsoleScopeGenerativeAI,
	}
	// Publish twice so the superseded generation cannot leak into Parquet.
	publish := func(day time.Time, clicks int64) {
		t.Helper()
		run, err := store.BeginSearchConsoleV2Import(ctx, key, day, day)
		if err != nil {
			t.Fatal(err)
		}
		for _, cell := range []database.SearchConsoleV2Cell{
			{Date: day, Dataset: "property", AggregationType: "byProperty", Facts: []database.SearchConsoleV2Fact{{Clicks: clicks, Impressions: 9}}},
			{Date: day, Dataset: "pages", AggregationType: "byPage"},
			{Date: day, Dataset: "audience", AggregationType: "byProperty", Facts: []database.SearchConsoleV2Fact{{Country: "USA", Device: "DESKTOP", Impressions: 5}}},
		} {
			if err := store.StageSearchConsoleV2Cell(ctx, run, cell); err != nil {
				t.Fatal(err)
			}
		}
		if err := store.PublishSearchConsoleV2Import(ctx, run); err != nil {
			t.Fatal(err)
		}
	}
	publish(recent, 1)
	publish(old, 2)
	publish(old, 3)
	pending := key
	pending.Scope = database.SearchConsoleScopeOverall
	stageRetentionCell(t, ctx, store, pending, old)

	// Refuse deletion when the archive cannot be written.
	badPath := filepath.Join(t.TempDir(), strings.Repeat("a", 256)+".parquet")
	if err := w.archiveAndPrune(ctx, store.DB(), site, now.AddDate(0, 0, -7), badPath); err == nil {
		t.Fatal("expected oversized archive filename to fail")
	}
	if got, err := store.SearchConsoleV2Coverage(ctx, key, old, old); err != nil || len(got) != 3 {
		t.Fatalf("failed archive lost data: %+v %v", got, err)
	}
	if run, cells, err := store.PendingSearchConsoleV2Import(ctx, pending); err != nil || run == nil || len(cells) != 1 {
		t.Fatalf("failed archive pruned pending work: %+v %v", run, err)
	}
	if err := w.Run(ctx); err != nil {
		t.Fatal(err)
	}
	files, err := findParquetFiles(dir)
	if err != nil || len(files) != 1 {
		t.Fatalf("archives: %v %v", files, err)
	}
	var rows, clicks, emptyDays int64
	err = store.DB().QueryRowContext(ctx, `
		SELECT count(*), sum(clicks)::BIGINT, count(*) FILTER (WHERE dataset = 'pages' AND clicks IS NULL)
		FROM read_parquet(?)
		WHERE _source = 'search_console_v2' AND scope = 'generativeAi'
	`, files[0]).Scan(&rows, &clicks, &emptyDays)
	if err != nil || rows != 3 || clicks != 3 || emptyDays != 1 {
		t.Fatalf("unexpected archived rows=%d clicks=%d empty=%d err=%v", rows, clicks, emptyDays, err)
	}
	var other int64
	if err := store.DB().QueryRowContext(ctx, "SELECT count(*) FROM read_parquet(?) WHERE scope <> 'generativeAi'", files[0]).Scan(&other); err != nil || other != 0 {
		t.Fatalf("staging data in archive: %d %v", other, err)
	}
	if got, err := store.SearchConsoleV2Coverage(ctx, key, old, recent); err != nil || len(got) != 3 || !got[0].Date.Equal(recent) {
		t.Fatalf("remaining coverage: %+v %v", got, err)
	}
	if run, _, err := store.PendingSearchConsoleV2Import(ctx, pending); err != nil || run != nil {
		t.Fatalf("expired pending run: %+v %v", run, err)
	}
}

func TestRetentionSearchConsoleUnpublishedOnly(t *testing.T) {
	ctx := t.Context()
	store := newTestStore(t)
	dir := filepath.Join(t.TempDir(), "archive")
	key := database.SearchConsoleV2Key{
		SiteID: seedSite(t, ctx, store, 7), PropertyURI: "sc-domain:example.org",
		Revision: uuid.New(), Scope: database.SearchConsoleScopeOverall,
	}
	old := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -15)
	stageRetentionCell(t, ctx, store, key, old)
	w := NewRetentionWorker(newTestTenantMgr(t, store), dir, 365, nil)
	if err := w.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if files, err := findParquetFiles(dir); err != nil || len(files) > 0 {
		t.Fatalf("unexpected archive: %v %v", files, err)
	}
	if run, _, err := store.PendingSearchConsoleV2Import(ctx, key); err != nil || run != nil {
		t.Fatalf("expired pending run: %+v %v", run, err)
	}
}

func stageRetentionCell(t *testing.T, ctx context.Context, store *database.Store, key database.SearchConsoleV2Key, day time.Time) {
	t.Helper()
	run, err := store.BeginSearchConsoleV2Import(ctx, key, day, day)
	if err != nil {
		t.Fatal(err)
	}
	cell := database.SearchConsoleV2Cell{
		Date: day, Dataset: "property", AggregationType: "byProperty",
		Facts: []database.SearchConsoleV2Fact{{Clicks: 8, Impressions: 9}},
	}
	if err := store.StageSearchConsoleV2Cell(ctx, run, cell); err != nil {
		t.Fatal(err)
	}
}
