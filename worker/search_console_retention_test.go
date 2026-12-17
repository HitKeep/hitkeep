package worker

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"hitkeep/database"
	"hitkeep/searchconsole"
)

func TestSearchConsoleRetentionLimitsSyncAndReopensExpiredDays(t *testing.T) {
	ctx := t.Context()
	f := newSearchConsoleWorkerFixture(t, "retention@example.test", "retention.example.test")
	tenant, _, err := f.tenantMgr.ResolveSiteStore(ctx, f.site.ID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	day := func(age int) time.Time { return searchConsoleDate(now.AddDate(0, 0, -age)) }
	source := &fakeSearchConsoleSource{rows: []searchconsole.SearchAnalyticsRow{{
		Date: day(10), Query: "example", Page: "/example", Country: "USA", Device: "DESKTOP",
		Clicks: 4, Impressions: 10, DataState: searchconsole.DataStateFinal,
	}}}
	syncer := NewSearchConsoleSyncWorker(f.tenantMgr, source)
	syncer.now = func() time.Time { return now }
	setDays := func(days int) {
		t.Helper()
		if err := f.shared.SetSiteRetentionDaysSystem(ctx, f.site.ID, days, true); err != nil {
			t.Fatal(err)
		}
	}
	run := func(oldest, wantDays int) {
		t.Helper()
		source.queries = nil
		if err := drainScheduledSearchConsole(ctx, syncer, f.site.ID); err != nil {
			t.Fatal(err)
		}
		if len(source.queries) != 8*wantDays {
			t.Fatalf("got %d requests, want %d days", len(source.queries), wantDays)
		}
		for _, q := range source.queries {
			if q.Query.StartDate.Before(day(oldest)) || q.Query.EndDate.After(day(3)) {
				t.Fatalf("outside retained range: %+v", q.Query)
			}
		}
		requireSearchConsoleSucceededState(t, f.shared, f.site.ID, day(oldest).Format(time.DateOnly), day(3).Format(time.DateOnly))
	}
	mapping, err := f.shared.GetGoogleSearchConsoleSiteMapping(ctx, f.site.ID)
	if err != nil || mapping == nil {
		t.Fatalf("read current grant: %v", err)
	}
	key := database.SearchConsoleV2Key{SiteID: f.site.ID, PropertyURI: f.propertyURI, Revision: mapping.Revision, Scope: database.SearchConsoleScopeOverall}
	checkCoverage := func(wantDays int) {
		t.Helper()
		days, err := tenant.SearchConsoleV2Coverage(ctx, key, day(90), day(3))
		if err != nil || len(days) != 8*wantDays {
			t.Fatalf("completed days=%v want=%d err=%v", days, wantDays, err)
		}
	}
	setDays(12)
	run(12, 10)
	checkCoverage(10)
	setDays(7)
	run(7, 5) // The recurring window normally starts nine days ago.
	dir := t.TempDir()
	w := NewRetentionWorker(f.tenantMgr, dir, 365, nil)
	file := filepath.Join(dir, "expired.parquet")
	if err := w.archiveAndPrune(ctx, tenant.DB(), f.site.ID, database.RetentionCutoff(now, 7), file); err != nil {
		t.Fatal(err)
	}
	checkCoverage(5)
	var valid bool
	if err := tenant.DB().QueryRowContext(ctx, `
		SELECT count(DISTINCT date) = 5 AND bool_and(mapping_revision IS NOT DISTINCT FROM ? AND published_at IS NOT NULL)
			AND count(DISTINCT (date, dataset)) = 40
			AND count(*) FILTER (WHERE row_count > 0) = 7
		FROM read_parquet(?) WHERE _source = 'search_console_v2'
	`, mapping.Revision, file).Scan(&valid); err != nil || !valid {
		t.Fatalf("missing Web checkpoint identity or incorrect fact counts: %v", err)
	}

	// An earlier property-level marker cannot hide expired facts or empty
	// checkpoints after an extension. A v1 empty day must be rechecked.
	setDays(12)
	if err := tenant.ReplaceSearchConsoleFacts(ctx, database.SearchConsoleFactScope{
		SiteID: f.site.ID, PropertyURI: f.propertyURI, StartDate: day(11), EndDate: day(11), TotalsComplete: true,
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := f.shared.UpsertGoogleSearchConsoleSyncState(ctx, database.GoogleSearchConsoleSyncStateInput{
		SiteID: f.site.ID, TeamID: f.teamID, State: "pending", Manual: true,
		LastSuccessAt: &now, TotalsBackfilledPropertyURI: f.propertyURI,
	}); err != nil {
		t.Fatal(err)
	}
	run(12, 10)
	checkCoverage(10)
	var clicks int
	if err := tenant.DB().QueryRowContext(ctx, "SELECT sum(clicks) FROM search_console_v2_facts WHERE site_id = ? AND date = ? AND dataset = 'detail'", f.site.ID, day(10)).Scan(&clicks); err != nil || clicks != 4 {
		t.Fatalf("missing restored day: clicks=%d err=%v", clicks, err)
	}
}

func TestSearchConsoleRetentionDropsLateDay(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	f := newSearchConsoleWorkerFixture(t, "late-retention@example.test", "late-retention.example.test")
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	source := &delayedSearchConsoleSource{started: make(chan struct{}), release: make(chan struct{})}
	source.rows = []searchconsole.SearchAnalyticsRow{{
		Date: searchConsoleDate(now.AddDate(0, 0, -3)), Query: "late", Clicks: 1, Impressions: 2, DataState: searchconsole.DataStateFinal,
	}}
	w := NewSearchConsoleSyncWorker(f.tenantMgr, source)
	w.now = func() time.Time { return now }
	done := make(chan error, 1)
	go func() { done <- w.ImportSite(ctx, f.site.ID) }()
	select {
	case <-source.started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := f.shared.UpdateSiteRetention(ctx, f.site.ID, f.site.UserID, 1, false); err != nil {
		t.Fatal(err)
	}
	close(source.release)
	if err := <-done; !errors.Is(err, database.ErrSearchConsoleV2Stale) {
		t.Fatal(err)
	}
	// With no eligible finalized dates, even the next sync must be local.
	if err := w.ImportSite(ctx, f.site.ID); err != nil || len(source.queries) != 1 {
		t.Fatalf("requests=%d err=%v", len(source.queries), err)
	}
	state, err := f.shared.GetGoogleSearchConsoleSyncState(ctx, f.site.ID)
	if err != nil || state == nil || state.ImportedStartDate != nil || state.ImportedEndDate != nil || state.TotalsBackfilledPropertyURI != "" {
		t.Fatalf("claimed expired dates: %+v err=%v", state, err)
	}
	tenant, _, err := f.tenantMgr.ResolveSiteStore(ctx, f.site.ID)
	if err != nil {
		t.Fatal(err)
	}
	var empty bool
	if err := tenant.DB().QueryRowContext(ctx, `
		SELECT NOT EXISTS (SELECT 1 FROM search_console_facts WHERE site_id = $1)
			AND NOT EXISTS (SELECT 1 FROM search_console_totals_days WHERE site_id = $1)
			AND NOT EXISTS (SELECT 1 FROM search_console_v2_cells WHERE site_id = $1)
	`, f.site.ID).Scan(&empty); err != nil || !empty {
		t.Fatalf("stored expired facts or empty checkpoint: %v", err)
	}
}

func TestRetentionArchivesEmptySearchConsoleCheckpointsWithoutInferringGrant(t *testing.T) {
	ctx := t.Context()
	store := newTestStore(t)
	id := seedSite(t, ctx, store, 7)
	old := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -30)
	if err := store.ReplaceSearchConsoleFacts(ctx, database.SearchConsoleFactScope{
		SiteID: id, PropertyURI: "sc-domain:example.org", StartDate: old, EndDate: old, TotalsComplete: true,
	}, nil); err != nil {
		t.Fatal(err)
	}
	w := NewRetentionWorker(newTestTenantMgr(t, store), t.TempDir(), 365, nil)
	if err := w.Run(ctx); err != nil {
		t.Fatal(err)
	}
	files, err := findParquetFiles(w.path)
	if err != nil || len(files) != 1 {
		t.Fatalf("empty-day archives=%v err=%v", files, err)
	}
	var valid bool
	if err := store.DB().QueryRowContext(ctx, `
		SELECT count(*) = 1 AND bool_and(_source = 'search_console_totals_days' AND date = ?
			AND mapping_revision IS NULL AND replaced_at IS NOT NULL AND web_fact_count = 0)
		FROM read_parquet(?)
	`, old, files[0]).Scan(&valid); err != nil || !valid {
		t.Fatalf("unbound completed day missing or attributed to a grant: %v", err)
	}
	if days, err := store.ListSearchConsoleAudienceTotalsDays(ctx, id, "sc-domain:example.org", old, old); err != nil || len(days) != 0 {
		t.Fatalf("expired empty checkpoint: %v err=%v", days, err)
	}
}
