package database

import (
	"errors"
	"os"
	"testing"

	"github.com/google/uuid"
)

// Leave both a published day and an interrupted refresh in the store.
func seedSearchConsoleV2Lifecycle(t *testing.T, store *Store, key SearchConsoleV2Key) SearchConsoleV2Import {
	t.Helper()
	day := searchConsoleV2TestDay
	run := beginSearchConsoleV2(t, store, key, day, day)
	stageSearchConsoleV2(t, store, run, day, "property", SearchConsoleV2Fact{Clicks: 3, Impressions: 4})
	stageSearchConsoleV2(t, store, run, day, "pages")
	stageSearchConsoleV2(t, store, run, day, "audience")
	requireNoDatabaseGoogleSearchConsoleError(t, store.PublishSearchConsoleV2Import(t.Context(), run))
	refresh := beginSearchConsoleV2(t, store, key, day, day)
	stageSearchConsoleV2(t, store, refresh, day, "property", SearchConsoleV2Fact{Clicks: 7, Impressions: 8})
	return refresh
}

func assertSearchConsoleV2Cleared(t *testing.T, store *Store, run SearchConsoleV2Import) {
	t.Helper()
	ctx := t.Context()
	if err := store.StageSearchConsoleV2Cell(ctx, run, SearchConsoleV2Cell{Date: run.EndDate, Dataset: "pages"}); !errors.Is(err, ErrSearchConsoleV2Stale) {
		t.Fatalf("late write after cleanup: %v", err)
	}
	for _, table := range []string{"search_console_v2_imports", "search_console_v2_cells", "search_console_v2_facts"} {
		assertTableCount(t, ctx, store, table, "site_id", run.Key.SiteID, 0)
	}
}

func TestSearchConsoleV2RemappingRejectsLatePublicationAndResumption(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	control := newSharedTestFixtureStore(t)
	tenant := newSearchConsoleTenantTestStore(t)
	userID, teamID := createGoogleSearchConsoleTestTeam(t, control)
	requireNoDatabaseGoogleSearchConsoleError(t, control.UpsertGoogleSearchConsoleConnection(ctx, GoogleSearchConsoleConnectionInput{TeamID: teamID}))
	siteID := seedGoogleSearchConsoleCandidateSite(t, control, userID, teamID, "example.test")
	old, err := control.GetGoogleSearchConsoleSiteMapping(ctx, siteID)
	requireNoDatabaseGoogleSearchConsoleError(t, err)
	key := SearchConsoleV2Key{SiteID: siteID, PropertyURI: old.PropertyURI, Revision: old.Revision, Scope: SearchConsoleScopeGenerativeAI}
	refresh := seedSearchConsoleV2Lifecycle(t, tenant, key)
	day := refresh.StartDate
	wrong := key
	wrong.PropertyURI = "https://example.test/"
	assertSearchConsoleV2Active(t, tenant, wrong, "property", 0, 0)
	if pending, _, err := tenant.PendingSearchConsoleV2Import(ctx, wrong); err != nil || pending != nil {
		t.Fatalf("wrong property saw staging: %+v, %v", pending, err)
	}
	for _, uri := range []string{"https://example.test/", old.PropertyURI} {
		requireNoDatabaseGoogleSearchConsoleError(t, control.UpsertGoogleSearchConsoleSiteMapping(ctx, GoogleSearchConsoleSiteMappingInput{
			SiteID: siteID, TeamID: teamID, MappedBy: userID, PropertyURI: uri,
		}))
	}
	// Provider response returned after the mapping changed back to the same URI.
	stageSearchConsoleV2(t, tenant, refresh, day, "pages")
	stageSearchConsoleV2(t, tenant, refresh, day, "audience")
	err = control.WithGoogleSearchConsoleMapping(ctx, *old, func() error {
		return tenant.PublishSearchConsoleV2Import(ctx, refresh)
	})
	if !errors.Is(err, ErrGoogleSearchConsoleMappingChanged) {
		t.Fatalf("published after remap: %v", err)
	}
	current, err := control.GetGoogleSearchConsoleSiteMapping(ctx, siteID)
	requireNoDatabaseGoogleSearchConsoleError(t, err)
	key.Revision = current.Revision
	if pending, _, err := tenant.PendingSearchConsoleV2Import(ctx, key); err != nil || pending != nil {
		t.Fatalf("inherited old staging: %+v, %v", pending, err)
	}
	if cells, err := tenant.SearchConsoleV2Coverage(ctx, key, day, day); err != nil || len(cells) != 0 {
		t.Fatalf("inherited old coverage: %+v, %v", cells, err)
	}

	var next SearchConsoleV2Import
	requireNoDatabaseGoogleSearchConsoleError(t, control.WithGoogleSearchConsoleMapping(ctx, *current, func() error {
		var err error
		next, err = tenant.BeginSearchConsoleV2Import(ctx, key, day, day)
		return err
	}))
	stageSearchConsoleV2(t, tenant, next, day, "property")
	if err := tenant.StageSearchConsoleV2Cell(ctx, refresh, SearchConsoleV2Cell{Date: day, Dataset: "pages"}); !errors.Is(err, ErrSearchConsoleV2Stale) {
		t.Fatalf("old generation replaced new staging: %v", err)
	}
	assertTableCount(t, ctx, tenant, "search_console_v2_facts", "generation", refresh.Generation, 0)
	if err := tenant.PublishSearchConsoleV2Import(ctx, refresh); !errors.Is(err, ErrSearchConsoleV2Stale) {
		t.Fatalf("old generation still pending: %v", err)
	}
	stageSearchConsoleV2(t, tenant, next, day, "pages")
	stageSearchConsoleV2(t, tenant, next, day, "audience")
	requireNoDatabaseGoogleSearchConsoleError(t, control.WithGoogleSearchConsoleMapping(ctx, *current, func() error {
		return tenant.PublishSearchConsoleV2Import(ctx, next)
	}))
	assertSearchConsoleV2Active(t, tenant, key, "property", 0, 0)
	assertSearchConsoleV2Active(t, tenant, refresh.Key, "property", 0, 0)
	if cells, err := tenant.SearchConsoleV2Coverage(ctx, key, day, day); err != nil || len(cells) != 3 {
		t.Fatalf("missing empty publication: %+v, %v", cells, err)
	}
	assertTableCount(t, ctx, control, "search_console_v2_cells", "site_id", siteID, 0)
}

func TestSearchConsoleV2RetentionPreservesResumableDaysAndOtherSites(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := newSearchConsoleTenantTestStore(t)
	key := searchConsoleV2TestKey(uuid.New())
	other := searchConsoleV2TestKey(uuid.New())
	other.Revision = key.Revision
	seedSearchConsoleV2Lifecycle(t, store, other)
	old := seedSearchConsoleV2Lifecycle(t, store, key)
	day := old.StartDate
	cutoff := day.AddDate(0, 0, 1)
	run := beginSearchConsoleV2(t, store, key, day, cutoff)
	stageSearchConsoleV2(t, store, run, day, "property", SearchConsoleV2Fact{Impressions: 2})
	stageSearchConsoleV2(t, store, run, cutoff, "property", SearchConsoleV2Fact{Clicks: 6, Impressions: 9})
	if err := store.PublishSearchConsoleV2Import(ctx, old); !errors.Is(err, ErrSearchConsoleV2Stale) {
		t.Fatalf("replaced window accepted: %v", err)
	}
	short := run
	short.StartDate = cutoff
	if err := store.PublishSearchConsoleV2Import(ctx, short); !errors.Is(err, ErrSearchConsoleV2Stale) {
		t.Fatalf("caller could change expected range: %v", err)
	}
	requireNoDatabaseGoogleSearchConsoleError(t, store.PruneSearchConsoleV2(ctx, key.SiteID, cutoff))
	if err := store.StageSearchConsoleV2Cell(ctx, run, SearchConsoleV2Cell{Date: day, Dataset: "pages"}); !errors.Is(err, ErrSearchConsoleV2Stale) {
		t.Fatalf("reintroduced expired date: %v", err)
	}
	pending, cells, err := store.PendingSearchConsoleV2Import(ctx, key)
	if err != nil || pending == nil || !pending.StartDate.Equal(cutoff) || len(cells) != 1 || !cells[0].Date.Equal(cutoff) {
		t.Fatalf("lost resume progress: %+v, %+v, %v", pending, cells, err)
	}
	assertTableCount(t, ctx, store, "search_console_v2_facts", "site_id", key.SiteID, 1)
	assertTableCount(t, ctx, store, "search_console_v2_cells", "site_id", key.SiteID, 1)
	stageSearchConsoleV2(t, store, *pending, cutoff, "pages")
	stageSearchConsoleV2(t, store, *pending, cutoff, "audience")
	requireNoDatabaseGoogleSearchConsoleError(t, store.PublishSearchConsoleV2Import(ctx, *pending))
	assertSearchConsoleV2Active(t, store, key, "property", 1, 6)
	expired := beginSearchConsoleV2(t, store, key, cutoff, cutoff)
	stageSearchConsoleV2(t, store, expired, cutoff, "pages")
	requireNoDatabaseGoogleSearchConsoleError(t, store.PruneSearchConsoleV2(ctx, key.SiteID, cutoff.AddDate(0, 0, 1)))
	assertSearchConsoleV2Cleared(t, store, expired)
	assertSearchConsoleV2Active(t, store, other, "property", 1, 3)
	assertTableCount(t, ctx, store, "search_console_v2_imports", "site_id", other.SiteID, 1)
}

func TestSearchConsoleV2TenantRestartIsolationAndPurge(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	control := newSharedTestFixtureStore(t)
	userID, teamID := createGoogleSearchConsoleNamedTeam(t, control, "purge@example.test", "Purge")
	manager := NewTenantStoreManager(control, t.TempDir())
	t.Cleanup(func() { _ = manager.Close() })
	tenant, err := manager.ForTenant(ctx, teamID)
	requireNoDatabaseGoogleSearchConsoleError(t, err)
	key := searchConsoleV2TestKey(uuid.New())
	run := seedSearchConsoleV2Lifecycle(t, tenant, key)
	requireNoDatabaseGoogleSearchConsoleError(t, manager.closeTenantStore(teamID))
	tenant, err = manager.ForTenant(ctx, teamID)
	requireNoDatabaseGoogleSearchConsoleError(t, err)
	pending, cells, err := tenant.PendingSearchConsoleV2Import(ctx, key)
	if err != nil || pending == nil || pending.Generation != run.Generation || len(cells) != 1 {
		t.Fatalf("restart lost import: %+v, %+v, %v", pending, cells, err)
	}
	assertSearchConsoleV2Active(t, tenant, key, "property", 1, 3)
	assertSearchConsoleV2Active(t, control, key, "property", 0, 0)
	requireNoDatabaseGoogleSearchConsoleError(t, control.ArchiveTenant(ctx, teamID, userID))
	if purged, err := manager.PurgeArchivedTenant(ctx, teamID); err != nil || purged == nil {
		t.Fatalf("purge: %+v, %v", purged, err)
	}
	if _, err := os.Stat(manager.tenantDataDir(teamID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("purge left tenant analytics: %v", err)
	}
}
