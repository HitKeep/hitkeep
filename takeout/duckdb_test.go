package takeout

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/google/uuid"

	"hitkeep/database"
)

func TestExportSiteDuckDB(t *testing.T) {
	ctx, store, service, owner, site := setupTakeoutFixture(t)
	other, err := store.CreateSite(ctx, owner, "other-analysis.test")
	requireTakeoutSuccess(t, err)
	createTakeoutHit(t, store, other.ID, "/excluded")
	requireTakeoutSuccess(t, store.Exec(ctx, "INSERT INTO events SELECT * FROM events WHERE site_id = ?", site))
	requireTakeoutSuccess(t, store.Exec(ctx, "INSERT INTO imported_ga4_views_daily VALUES (?, ?, DATE '2026-01-10', 0)", site, uuid.New()))

	file, err := service.ExportSiteDuckDB(ctx, site)
	requireTakeoutSuccess(t, err)
	info, err := os.Stat(file)
	requireTakeoutSuccess(t, err)
	if !strings.HasSuffix(file, ".duckdb") || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		t.Fatalf("invalid offline download %s (%v)", filepath.Base(file), info.Mode())
	}
	db, err := sql.Open("duckdb", file+"?access_mode=read_only")
	requireTakeoutSuccess(t, err)
	var tables int
	requireTakeoutSuccess(t, db.QueryRowContext(ctx, "SELECT count(*) FROM information_schema.tables").Scan(&tables))
	if tables != len(database.PortableAnalyticsColumns())+1 {
		t.Fatalf("unexpected tables in analysis file: %d", tables)
	}
	var ok bool
	requireTakeoutSuccess(t, db.QueryRowContext(ctx, `
		SELECT (SELECT count(*) FROM hits) = 1
			AND (SELECT path FROM hits) = '/utm'
			AND (SELECT count(*) FROM events) = 2
			AND (SELECT count(*) FROM events e JOIN hits h USING (site_id, session_id)) = 2
			AND (SELECT views FROM imported_ga4_views_daily) = 0
			AND (SELECT first_date FROM data_dictionary WHERE dataset = 'imported_ga4_views_daily') = DATE '2026-01-10'
			AND (SELECT row_count FROM data_dictionary WHERE dataset = 'events') = 2
			AND NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE column_name IN ('token', 'token_hash', 'created_by', 'user_id'))
	`).Scan(&ok))
	if !ok {
		t.Fatal("wrong scope, metadata or event multiplicity")
	}
	requireTakeoutSuccess(t, db.Close())
	service.CleanupExportFile(file)

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if f, err := service.ExportSiteDuckDB(cancelled, site); f != "" || err == nil {
		t.Fatal("cancelled analysis succeeded")
	}
	entries, err := os.ReadDir(service.path)
	requireTakeoutSuccess(t, err)
	if len(entries) != 0 {
		t.Fatalf("analysis files left after cleanup: %v", entries)
	}
}

func TestExportSiteDuckDBResolvedTenant(t *testing.T) {
	ctx, store, _, owner, _ := setupTakeoutFixture(t)
	manager := database.NewTenantStoreManager(store, t.TempDir())
	t.Cleanup(func() { _ = manager.Close() })
	team, err := store.CreateTenant(ctx, owner, "Offline team", "")
	requireTakeoutSuccess(t, err)
	requireTakeoutSuccess(t, store.SetActiveTenantID(ctx, owner, team.ID))
	site, err := store.CreateSite(ctx, owner, "offline-team.test")
	requireTakeoutSuccess(t, err)
	resolved, _, err := manager.ResolveSiteStore(ctx, site.ID)
	requireTakeoutSuccess(t, err)
	createTakeoutHit(t, store, site.ID, "/control")
	createTakeoutHit(t, resolved, site.ID, "/tenant")
	service := NewTakeoutServiceWithTenantStores(store, manager, t.TempDir())
	file, err := service.ExportSiteDuckDB(ctx, site.ID)
	requireTakeoutSuccess(t, err)
	defer service.CleanupExportFile(file)
	db, err := sql.Open("duckdb", file+"?access_mode=read_only")
	requireTakeoutSuccess(t, err)
	defer db.Close()
	var ok bool
	requireTakeoutSuccess(t, db.QueryRowContext(ctx, "SELECT count(*) = 1 AND min(path) = '/tenant' FROM hits").Scan(&ok))
	if !ok {
		t.Fatal("wrong store for offline analysis")
	}
}
