package database

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/webhooks"
)

type transferFixture struct {
	manager          *TenantStoreManager
	site, actor, hit uuid.UUID
	home, other      uuid.UUID
	ga4Job           uuid.UUID
}

func requireTransferOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newTransferFixture(t *testing.T, split bool) *transferFixture {
	t.Helper()
	ctx := t.Context()
	root := t.TempDir()
	control := newSharedTestFixtureStoreAt(t, filepath.Join(root, "control.db"))
	f := &transferFixture{hit: uuid.New()}
	t.Cleanup(func() {
		if f.manager != nil {
			_ = f.manager.Close()
			_ = f.manager.shared.Close()
		} else {
			_ = control.Close()
		}
	})
	actor, err := control.CreateUser(ctx, "transfer@example.test", "hash")
	requireTransferOK(t, err)
	site, err := control.CreateSite(ctx, actor, "example.org")
	requireTransferOK(t, err)
	home, err := control.GetSiteTenantID(ctx, site.ID)
	requireTransferOK(t, err)
	other, err := control.CreateTenant(ctx, actor, "Other", "")
	requireTransferOK(t, err)
	f.site, f.actor, f.home, f.other = site.ID, actor, home, other.ID
	if split {
		dir := filepath.Join(root, "tenants", home.String())
		requireTransferOK(t, os.MkdirAll(dir, 0o700))
		store, err := OpenMigratedTenantStore(ctx, filepath.Join(dir, "hitkeep.db"))
		requireTransferOK(t, err)
		requireTransferOK(t, store.Close())
	}
	f.manager = NewTenantStoreManager(control, root, WithTenantDataPlane(split))
	requireTransferOK(t, f.manager.SyncSite(ctx, site.ID))
	f.addHit(t, f.store(t, home), f.hit)
	f.ga4Job = f.importGA4(t, site.Domain)
	return f
}

func (f *transferFixture) store(t *testing.T, team uuid.UUID) *Store {
	t.Helper()
	store, err := f.manager.ForTenant(t.Context(), team)
	requireTransferOK(t, err)
	return store
}

func (f *transferFixture) addHit(t *testing.T, store *Store, id uuid.UUID) {
	t.Helper()
	requireTransferOK(t, store.CreateHit(t.Context(), &api.Hit{
		ID: id, SiteID: f.site, SessionID: uuid.New(), PageID: uuid.New(),
		Timestamp: time.Now().UTC(), Path: "/transfer",
	}))
}

func (f *transferFixture) move(t *testing.T, from, to uuid.UUID, failAudit bool) error {
	t.Helper()
	audit := func(team uuid.UUID, action string) AuditEntryParams {
		return AuditEntryParams{
			TeamID: team, ActorID: f.actor, Action: action, Outcome: "success",
			TargetType: "site", TargetID: f.site.String(),
		}
	}
	entries := []AuditEntryParams{audit(from, "site.transferred_out"), audit(to, "site.transferred_in")}
	mapping, err := f.manager.shared.GetGoogleSearchConsoleSiteMappingForTeam(t.Context(), f.site, from)
	requireTransferOK(t, err)
	if mapping != nil {
		entries = append(entries, audit(from, "google_search_console.property_unmapped"))
	}
	if failAudit {
		// Fail after both valid transfer audits, inside the owner transaction.
		entries = append(entries, AuditEntryParams{})
	}
	return f.manager.TransferSite(t.Context(), f.site, to, entries...)
}

func (f *transferFixture) assertOwner(t *testing.T, team uuid.UUID) {
	t.Helper()
	ctx := t.Context()
	id, err := f.manager.shared.GetSiteTenantID(ctx, f.site)
	requireTransferOK(t, err)
	if id != team {
		t.Fatalf("site owner = %s, want %s", id, team)
	}
	store := f.store(t, team)
	assertTableCount(t, ctx, store, "sites", "id", f.site, 1)
	assertTableCount(t, ctx, store, "hits", "site_id", f.site, 1)
	assertTableCount(t, ctx, store, "hits", "id", f.hit, 1)
	f.assertGA4History(t, store)
}

func TestTransferSiteFinalAuditRollbackAndRetry(t *testing.T) {
	for _, split := range []bool{false, true} {
		t.Run(fmt.Sprintf("split=%t", split), func(t *testing.T) {
			ctx := t.Context()
			f := newTransferFixture(t, split)
			control := f.manager.shared
			home, other := f.store(t, f.home), f.store(t, f.other)
			sourceRun := f.seedSearchConsole(t, f.home)
			requireTransferOK(t, control.UpsertGoogleSearchConsoleSyncState(ctx, GoogleSearchConsoleSyncStateInput{
				SiteID: f.site, TeamID: f.home, State: "needs_attention", LastErrorCategory: "property_access_lost",
			}))
			requireTransferOK(t, home.Exec(ctx, `INSERT INTO search_console_facts (site_id, property_uri, date, clicks)
				VALUES (?, ?, current_date, 17)`, f.site, sourceRun.Key.PropertyURI))
			requireTransferOK(t, home.Exec(ctx, `INSERT INTO search_console_totals_days (site_id, property_uri, data_state, date)
				VALUES (?, ?, 'final', current_date)`, f.site, sourceRun.Key.PropertyURI))
			if err := f.move(t, f.home, f.other, true); err == nil || !strings.Contains(err.Error(), "audit action is required") {
				t.Fatalf("expected final audit failure, got %v", err)
			}
			f.assertOwner(t, f.home)
			assertTableCount(t, ctx, control, "google_search_console_sync_state", "team_id", f.home, 1)
			assertTableCount(t, ctx, home, "search_console_facts", "site_id", f.site, 1)
			assertTableCount(t, ctx, home, "search_console_totals_days", "site_id", f.site, 1)
			assertTableCount(t, ctx, other, "hits", "site_id", f.site, 0)
			assertTableCount(t, ctx, other, "imported_ga4_views_daily", "site_id", f.site, 0)
			assertTableCount(t, ctx, other, "sites", "id", f.site, 0)
			assertTableCount(t, ctx, control, "site_transfer_cleanup", "site_id", f.site, 0)
			f.assertSearchConsoleOwner(t, f.home, sourceRun)
			assertSearchConsoleV2Cleared(t, other, sourceRun)
			_, total, err := control.ListTeamAuditEntries(ctx, f.home, "site.transferred_out", 5, 0)
			if err != nil || total != 0 {
				t.Fatalf("rolled-back transfer audits = %d, %v", total, err)
			}

			// Stale destination data must also be cleared on the successful retry.
			stale := seedSearchConsoleV2Lifecycle(t, other, searchConsoleV2TestKey(f.site))
			requireTransferOK(t, other.Exec(ctx, `INSERT INTO search_console_facts (site_id, property_uri, date, clicks)
				VALUES (?, 'sc-domain:old.example.test', current_date, 23)`, f.site))
			requireTransferOK(t, f.move(t, f.home, f.other, false))
			f.assertOwner(t, f.other)
			f.assertRetiredMapping(t, f.home, sourceRun)
			assertSearchConsoleV2Cleared(t, home, sourceRun)
			assertSearchConsoleV2Cleared(t, other, stale)
			assertTableCount(t, ctx, control, "google_search_console_sync_state", "site_id", f.site, 0)
			assertTableCount(t, ctx, home, "hits", "site_id", f.site, 0)
			assertTableCount(t, ctx, home, "imported_ga4_views_daily", "site_id", f.site, 0)
			for _, store := range []*Store{home, other} {
				assertTableCount(t, ctx, store, "search_console_facts", "site_id", f.site, 0)
				assertTableCount(t, ctx, store, "search_console_totals_days", "site_id", f.site, 0)
			}
			if split {
				assertTableCount(t, ctx, home, "sites", "id", f.site, 0)
			}

			destinationRun := f.seedSearchConsole(t, f.other)
			if destinationRun.Key.Revision == sourceRun.Key.Revision {
				t.Fatal("new team inherited the previous mapping revision")
			}
			// A failed move into the legacy control catalog must roll back
			// changes to its pre-existing rows and keep the real site row.
			previous := uuid.New()
			previousRun := seedSearchConsoleV2Lifecycle(t, home, sourceRun.Key)
			if !split {
				f.addHit(t, control, previous)
				seedGA4View(t, control, f.site)
			}
			if err := f.move(t, f.other, f.home, true); err == nil || !strings.Contains(err.Error(), "audit action is required") {
				t.Fatalf("expected reverse audit failure, got %v", err)
			}
			f.assertOwner(t, f.other)
			f.assertSearchConsoleOwner(t, f.other, destinationRun)
			assertTableCount(t, ctx, home, "hits", "id", f.hit, 0)
			assertTableCount(t, ctx, home, "imported_ga4_views_daily", "import_id", f.ga4Job, 0)
			if !split {
				assertTableCount(t, ctx, control, "hits", "id", previous, 1)
				assertTableCount(t, ctx, control, "imported_ga4_views_daily", "site_id", f.site, 1)
				assertSearchConsoleV2Active(t, home, previousRun.Key, "property", 1, 3)
				assertTableCount(t, ctx, home, "search_console_v2_imports", "generation", previousRun.Generation, 1)
			} else {
				assertSearchConsoleV2Cleared(t, home, previousRun)
			}
			requireTransferOK(t, f.move(t, f.other, f.home, false))
			f.assertOwner(t, f.home)
			f.assertRetiredMapping(t, f.other, destinationRun)
			assertSearchConsoleV2Cleared(t, other, destinationRun)
			assertSearchConsoleV2Cleared(t, home, previousRun)
			assertTableCount(t, ctx, other, "sites", "id", f.site, 0)
			assertTableCount(t, ctx, other, "hits", "site_id", f.site, 0)
			assertTableCount(t, ctx, other, "imported_ga4_views_daily", "site_id", f.site, 0)
			assertTableCount(t, ctx, control, "site_transfer_cleanup", "site_id", f.site, 0)
		})
	}
}

// Force only the separate parent-row delete to fail after the transfer commits.
func (f *transferFixture) blockMirrorDeletion(t *testing.T, store *Store) {
	t.Helper()
	ctx := t.Context()
	requireTransferOK(t, store.Exec(ctx, "CREATE TABLE mirror_guard (parent_id UUID REFERENCES sites(id))"))
	requireTransferOK(t, store.Exec(ctx, "INSERT INTO mirror_guard VALUES (?)", f.site))
}

func TestTransferSiteFailedDestinationCleanupBlocksReuse(t *testing.T) {
	ctx := t.Context()
	f := newTransferFixture(t, false)
	control := f.manager.shared
	upload, file := f.stageGA4Upload(t)
	other := f.store(t, f.other)
	site, err := control.GetSiteByID(ctx, f.site)
	requireTransferOK(t, err)
	requireTransferOK(t, other.UpsertSiteMirror(ctx, site))
	f.blockMirrorDeletion(t, other)
	if err := f.move(t, f.home, f.other, true); err == nil || !strings.Contains(err.Error(), "audit action is required") {
		t.Fatalf("expected final audit failure, got %v", err)
	}
	f.assertOwner(t, f.home)
	assertTableCount(t, ctx, other, "hits", "site_id", f.site, 0)
	assertTableCount(t, ctx, other, "imported_ga4_views_daily", "site_id", f.site, 0)
	assertTableCount(t, ctx, other, "sites", "id", f.site, 1)
	assertTableCount(t, ctx, control, "site_transfer_cleanup", "tenant_id", f.other, 1)

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := f.manager.resumeSiteTransferCleanup(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled cleanup = %v", err)
	}
	if err := f.move(t, f.home, f.other, false); err == nil {
		t.Fatal("retried a transfer before cleaning its abandoned destination")
	}
	if err := f.manager.DeleteSite(ctx, f.site); err == nil {
		t.Fatal("deleted site with unresolved destination cleanup")
	}
	f.assertGA4UploadPending(t, upload, file)
	f.assertOwner(t, f.home)
	assertTableCount(t, ctx, control, "site_transfer_cleanup", "tenant_id", f.other, 1)
	requireTransferOK(t, other.Exec(ctx, "DROP TABLE mirror_guard"))
	requireTransferOK(t, f.move(t, f.home, f.other, false))
	f.assertOwner(t, f.other)
	assertTableCount(t, ctx, control, "site_transfer_cleanup", "site_id", f.site, 0)
	f.assertGA4UploadPending(t, upload, file)
	requireTransferOK(t, f.manager.DeleteSite(ctx, f.site))
	f.assertGA4Deleted(t, upload, file, other)
}

func TestTransferSiteCleanupSurvivesRestartAndReverseMove(t *testing.T) {
	ctx := t.Context()
	f := newTransferFixture(t, true)
	home := f.store(t, f.home)
	sourceRun := f.seedSearchConsole(t, f.home)
	// Fail the analytics transaction itself. The old catalog will still
	// have its full copy while the new team owns the site.
	requireTransferOK(t, home.Exec(ctx, "INSERT INTO site_activity_summary (site_id, tenant_id) VALUES (?, ?)", f.site, f.home))
	requireTransferOK(t, home.Exec(ctx, "CREATE TABLE activity_guard (parent_id UUID REFERENCES site_activity_summary(site_id))"))
	requireTransferOK(t, home.Exec(ctx, "INSERT INTO activity_guard VALUES (?)", f.site))
	requireTransferOK(t, f.move(t, f.home, f.other, false))
	f.assertOwner(t, f.other)
	f.assertRetiredMapping(t, f.home, sourceRun)
	assertSearchConsoleV2Active(t, home, sourceRun.Key, "property", 1, 3)
	assertTableCount(t, ctx, home, "search_console_v2_imports", "generation", sourceRun.Generation, 1)
	assertSearchConsoleV2Cleared(t, f.store(t, f.other), sourceRun)
	destinationRun := f.seedSearchConsole(t, f.other)
	assertTableCount(t, ctx, f.store(t, f.other), "site_activity_summary", "tenant_id", f.other, 1)
	assertTableCount(t, ctx, home, "sites", "id", f.site, 1)
	assertTableCount(t, ctx, home, "hits", "site_id", f.site, 1)
	assertTableCount(t, ctx, home, "imported_ga4_views_daily", "import_id", f.ga4Job, 7)
	assertTableCount(t, ctx, home, "site_activity_summary", "tenant_id", f.home, 1)
	assertTableCount(t, ctx, f.manager.shared, "site_transfer_cleanup", "tenant_id", f.home, 1)
	if err := f.move(t, f.other, f.home, false); err == nil {
		t.Fatal("reverse transfer ignored unfinished cleanup")
	}
	f.assertOwner(t, f.other)
	f.assertSearchConsoleOwner(t, f.other, destinationRun)

	requireTransferOK(t, home.Exec(ctx, "DROP TABLE activity_guard"))
	root, path := f.manager.basePath, f.manager.shared.path
	requireTransferOK(t, f.manager.Close())
	requireTransferOK(t, f.manager.shared.Close())
	control, err := OpenMigratedStore(ctx, path)
	requireTransferOK(t, err)
	f.manager = NewTenantStoreManager(control, root, WithTenantDataPlane(true))
	requireTransferOK(t, f.manager.SyncAllTenants(ctx))
	f.assertOwner(t, f.other)
	f.assertSearchConsoleOwner(t, f.other, destinationRun)
	home = f.store(t, f.home)
	assertSearchConsoleV2Cleared(t, home, sourceRun)
	assertTableCount(t, ctx, home, "sites", "id", f.site, 0)
	assertTableCount(t, ctx, home, "hits", "site_id", f.site, 0)
	assertTableCount(t, ctx, home, "imported_ga4_views_daily", "site_id", f.site, 0)
	assertTableCount(t, ctx, home, "site_activity_summary", "site_id", f.site, 0)
	assertTableCount(t, ctx, control, "site_transfer_cleanup", "site_id", f.site, 0)

	requireTransferOK(t, f.move(t, f.other, f.home, false))
	f.assertRetiredMapping(t, f.other, destinationRun)
	assertSearchConsoleV2Cleared(t, f.store(t, f.other), destinationRun)
	assertSearchConsoleV2Cleared(t, home, sourceRun)
	currentRun := f.seedSearchConsole(t, f.home)
	if currentRun.Key.Revision == sourceRun.Key.Revision {
		t.Fatal("move back reactivated the original mapping revision")
	}
	// A stale replay must not touch the new owner's copy, even with a
	// deliberately stale entry in the fast ingest cache.
	tables, err := listScopedCopyTables(ctx, home.db, f.store(t, f.other).db, "site_id", "sites", siteExtraEdges)
	requireTransferOK(t, err)
	requireTransferOK(t, control.Exec(ctx, "INSERT INTO site_transfer_cleanup VALUES (?, ?, ?)", f.site, f.home, strings.Join(tables, ",")))
	control.cacheSiteTenantID(f.site, f.other)
	requireTransferOK(t, f.manager.resumeSiteTransferCleanup(ctx))
	control.invalidateSiteTenantID(f.site)
	f.assertOwner(t, f.home)
	f.assertSearchConsoleOwner(t, f.home, currentRun)
	assertTableCount(t, ctx, control, "site_transfer_cleanup", "site_id", f.site, 0)
}

func TestTransferSiteCleanupPurgedWithArchivedTenant(t *testing.T) {
	ctx := t.Context()
	f := newTransferFixture(t, false)
	requireTransferOK(t, f.move(t, f.home, f.other, false))
	other := f.store(t, f.other)
	upload, file := f.stageGA4Upload(t)
	sourceRun := f.seedSearchConsole(t, f.other)
	requireTransferOK(t, other.Exec(ctx, "INSERT INTO site_activity_summary (site_id, tenant_id) VALUES (?, ?)", f.site, f.other))
	requireTransferOK(t, other.Exec(ctx, `
		INSERT INTO site_activity_hourly_counts (site_id, tenant_id, bucket, hits) VALUES (?, ?, now(), 12)
	`, f.site, f.other))
	f.blockMirrorDeletion(t, other)
	requireTransferOK(t, f.move(t, f.other, f.home, false))
	f.assertOwner(t, f.home)
	f.assertRetiredMapping(t, f.other, sourceRun)
	assertSearchConsoleV2Cleared(t, other, sourceRun)
	assertSearchConsoleV2Cleared(t, f.manager.shared, sourceRun)
	currentRun := f.seedSearchConsole(t, f.home)
	assertTableCount(t, ctx, f.manager.shared, "site_transfer_cleanup", "tenant_id", f.other, 1)
	event := WebhookEventInput{EventType: webhooks.EventSiteDeleted, APIVersion: "2.10", Data: webhooks.SiteData{Site: webhooks.Site{ID: f.site, TeamID: f.home}}}
	if _, err := f.manager.DeleteSiteWithWebhookEvent(ctx, f.site, event); err == nil {
		t.Fatal("deleted site with unresolved source cleanup")
	}
	f.assertGA4UploadPending(t, upload, file)
	requireTransferOK(t, f.manager.shared.ArchiveTenant(ctx, f.other, f.actor))
	deleted, err := f.manager.PurgeArchivedTenant(ctx, f.other)
	if err != nil || deleted == nil {
		t.Fatalf("purge = %+v, %v", deleted, err)
	}
	assertTableCount(t, ctx, f.manager.shared, "site_transfer_cleanup", "site_id", f.site, 0)
	requireTransferOK(t, f.manager.SyncAllTenants(ctx))
	if _, err := os.Stat(f.manager.tenantDataDir(f.other)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cleanup recreated purged tenant directory: %v", err)
	}
	f.assertOwner(t, f.home)
	f.assertSearchConsoleOwner(t, f.home, currentRun)
	assertTableCount(t, ctx, f.manager.shared, "site_activity_summary", "tenant_id", f.home, 1)
	assertTableCount(t, ctx, f.manager.shared, "site_activity_hourly_counts", "tenant_id", f.home, 1)
	f.assertGA4UploadPending(t, upload, file)
	_, err = f.manager.DeleteSiteWithWebhookEvent(ctx, f.site, event)
	requireTransferOK(t, err)
	f.assertGA4Deleted(t, upload, file, f.manager.shared)
	assertSearchConsoleV2Cleared(t, f.manager.shared, currentRun)
}
