package worker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/duckdb/duckdb-go/v2"
	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/hklog"
)

func TestBackupErrorKindUsesStableCategories(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "canceled", err: context.Canceled, want: "canceled"},
		{name: "timeout", err: context.DeadlineExceeded, want: "timeout"},
		{name: "not found", err: fmt.Errorf("open snapshot: %w", os.ErrNotExist), want: "not_found"},
		{name: "permission denied", err: fmt.Errorf("write snapshot: %w", os.ErrPermission), want: "permission_denied"},
		{name: "storage IO", err: &duckdb.Error{Type: duckdb.ErrorTypeIO}, want: "io"},
		{name: "storage HTTP", err: &duckdb.Error{Type: duckdb.ErrorTypeHTTP}, want: "network"},
		{name: "unrelated transaction", err: &duckdb.Error{Type: duckdb.ErrorTypeTransaction, Msg: "Conflict on update!"}, want: "backup_failed"},
		{name: "storage failure", err: errors.New("provider returned credentials=secret"), want: "backup_failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := backupErrorKind(tt.err); got != tt.want {
				t.Fatalf("backupErrorKind() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBackupStartupLogOmitsPrivateURLFields(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	ctx, cancel := context.WithCancel(hklog.WithLogger(t.Context(), logger))
	cancel()
	target := "s3://hidden-user:hidden-value@example.invalid/recovery?hidden=query#hidden-fragment"
	w := NewBackupWorker(nil, t.TempDir(), target, 15, 4, nil, nil)
	w.Start(ctx)
	if !strings.Contains(logs.String(), "S3 backup enabled") || strings.Contains(logs.String(), "hidden") {
		t.Fatal("expected a safe backup startup message")
	}
	if w.backupPath != target {
		t.Fatal("logging changed the configured backup destination")
	}
}

func TestBackupFailureLogDoesNotIncludeRawError(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	ctx := hklog.WithLogger(context.Background(), logger)
	rawError := errors.New("provider response credentials=secret")

	failure := &backupStageError{"export", rawError}
	logBackupFailure(ctx, "Backup worker failed", fmt.Errorf("backup shared database: %w", failure))

	if strings.Contains(logs.String(), rawError.Error()) || strings.Contains(logs.String(), "error=") || strings.Contains(failure.Error(), "secret") {
		t.Fatalf("backup failure log included raw error: %q", logs.String())
	}
	if !strings.Contains(logs.String(), "stage=export") || !strings.Contains(logs.String(), "error_kind=backup_failed") {
		t.Fatalf("expected stable backup failure kind, got %q", logs.String())
	}
}

func TestBackupFailsWhenTenantDiscoveryFails(t *testing.T) {
	store := newTestStore(t)
	if err := store.Exec(t.Context(), "DROP TABLE tenant_archives CASCADE"); err != nil {
		t.Fatal(err)
	}
	status := &database.BackupStatusTracker{}
	w := NewBackupWorker(newTestTenantMgr(t, store), t.TempDir(), t.TempDir(), 60, 24, nil, status)
	err := w.Run(t.Context())
	got := status.Status()
	if err == nil || got.LastBackup != nil || got.RecentFailures != 1 || !strings.Contains(got.LastError, "tenant_discovery") {
		t.Fatalf("incomplete backup reported success: %v", err)
	}
}

func TestBackupExportsSharedDatabase(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	backupDir := filepath.Join(t.TempDir(), "backups")

	// Seed some data.
	seedSite(t, ctx, store, 365)

	mgr := newTestTenantMgr(t, store)
	w := NewBackupWorker(mgr, t.TempDir(), backupDir, 60, 24, nil, nil)
	if err := w.Run(ctx); err != nil {
		t.Fatalf("backup run: %v", err)
	}

	// Check that shared backup was created.
	sharedDir := filepath.Join(backupDir, "shared")
	entries, err := os.ReadDir(sharedDir)
	if err != nil {
		t.Fatalf("read shared backup dir: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("expected at least one snapshot directory under shared/")
	}

	// Check Parquet files exist within the snapshot.
	snapshotDir := filepath.Join(sharedDir, entries[0].Name())
	files, err := findParquetFiles(snapshotDir)
	if err != nil {
		t.Fatalf("find parquet files: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("expected parquet files in backup snapshot")
	}
}

func TestBackupRunKeepsStageProgressAtDebug(t *testing.T) {
	store := newTestStore(t)
	backupDir := filepath.Join(t.TempDir(), "backups")
	mgr := newTestTenantMgr(t, store)

	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	ctx := hklog.WithLogger(context.Background(), logger)
	w := NewBackupWorker(mgr, t.TempDir(), backupDir, 60, 24, nil, nil)
	if err := w.Run(ctx); err != nil {
		t.Fatalf("backup run: %v", err)
	}

	if strings.Contains(logs.String(), "Starting database backup") || strings.Contains(logs.String(), "Shared database backed up") {
		t.Fatalf("expected backup stage messages to be omitted at INFO, got %s", logs.String())
	}
	if !strings.Contains(logs.String(), "Database backup completed") {
		t.Fatalf("expected backup completion at INFO, got %s", logs.String())
	}
}

func TestBackupUpdatesStatusTracker(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	backupDir := filepath.Join(t.TempDir(), "backups")
	status := &database.BackupStatusTracker{}
	status.SetConfig(true, backupDir, 15, 24)

	seedSite(t, ctx, store, 365)

	mgr := newTestTenantMgr(t, store)
	dataPath := t.TempDir()
	if err := status.StartMonitoring(dataPath, time.Now().UTC().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	w := NewBackupWorker(mgr, dataPath, backupDir, 15, 24, nil, status)
	if err := w.Run(ctx); err != nil {
		t.Fatalf("backup run: %v", err)
	}

	got := status.Status()
	if got.LastBackup == nil {
		t.Fatal("expected last backup to be recorded")
	}
	if got.NextBackup == nil {
		t.Fatal("expected next backup to be recorded")
	}
	if got.LastError != "" {
		t.Fatalf("expected last error to be cleared on success, got %q", got.LastError)
	}
	if got.RecentFailures != 0 {
		t.Fatalf("expected no recent failures, got %d", got.RecentFailures)
	}
	restarted := &database.BackupStatusTracker{}
	restarted.SetConfig(true, backupDir, 15, 24)
	if err := restarted.StartMonitoring(dataPath, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if recovered := restarted.Status(); recovered.Freshness != "current" || recovered.LastBackup == nil || recovered.LastBackup.Unix() != got.LastBackup.Unix() {
		t.Fatalf("completed snapshot lost across restart: %+v", recovered)
	}
}

func TestBackupRecordsFailureInStatusTracker(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	blockedBackupPath := filepath.Join(t.TempDir(), "backups")
	if err := os.WriteFile(blockedBackupPath, []byte("not a directory"), 0600); err != nil {
		t.Fatalf("create blocking backup path: %v", err)
	}
	status := &database.BackupStatusTracker{}
	status.SetConfig(true, blockedBackupPath, 15, 24)

	mgr := newTestTenantMgr(t, store)
	w := NewBackupWorker(mgr, t.TempDir(), blockedBackupPath, 15, 24, nil, status)
	if err := w.Run(ctx); err == nil {
		t.Fatal("expected backup run to fail")
	}

	got := status.Status()
	if got.LastBackup != nil {
		t.Fatalf("expected no last backup after failure, got %v", got.LastBackup)
	}
	if got.LastFailedAt == nil {
		t.Fatal("expected last failure time to be recorded")
	}
	if !strings.Contains(got.LastError, "backup shared database") {
		t.Fatalf("expected backup error to be recorded, got %q", got.LastError)
	}
	if got.RecentFailures != 1 {
		t.Fatalf("expected one recent failure, got %d", got.RecentFailures)
	}
	if got.NextBackup == nil {
		t.Fatal("expected next backup to be recorded after failure")
	}
}

func TestBackupDisabledWhenPathEmpty(t *testing.T) {
	store := newTestStore(t)
	mgr := newTestTenantMgr(t, store)

	w := NewBackupWorker(mgr, t.TempDir(), "", 60, 24, nil, nil)

	// Start should return immediately (no-op).
	w.Start(t.Context())
}

func TestBackupRefusesToPublishBehindLatestControl(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	shared := filepath.Join(root, "shared")
	const future = "9999-01-01T000000Z"
	for _, stamp := range []string{"2001-01-01T000000Z", future, "notes"} {
		if err := os.MkdirAll(filepath.Join(shared, stamp), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	status := &database.BackupStatusTracker{}
	status.SetConfig(true, root, 60, 1)
	w := NewBackupWorker(newTestTenantMgr(t, newTestStore(t)), t.TempDir(), root, 60, 1, nil, status)
	if err := w.Run(ctx); err == nil {
		t.Fatal("reported success for a backup that would be pruned immediately")
	}
	got := status.Status()
	if got.LastBackup != nil || got.LastFailedAt == nil || !strings.Contains(got.LastError, "backup_time_not_newer") {
		t.Fatalf("unexpected backup status: %+v", got)
	}
	entries, err := os.ReadDir(shared)
	if err != nil || len(entries) != 3 || entries[0].Name() != "2001-01-01T000000Z" || entries[1].Name() != future || entries[2].Name() != "notes" {
		t.Fatalf("existing snapshots changed: %v, %v", entries, err)
	}

	// Repeat against a normal local timeline. Unrelated directories do not block backups.
	if err := os.Rename(filepath.Join(shared, future), filepath.Join(shared, "2002-01-01T000000Z")); err != nil {
		t.Fatal(err)
	}
	if err := w.Run(ctx); err != nil {
		t.Fatal(err)
	}
	entries, err = os.ReadDir(shared)
	if err != nil || len(entries) != 2 || !backupStamp(entries[0].Name()) || entries[1].Name() != "notes" {
		t.Fatalf("expected a fresh backup and notes: %v, %v", entries, err)
	}
	if got := status.Status(); got.LastBackup == nil || got.LastError != "" {
		t.Fatalf("backup did not recover: %+v", got)
	}
}

func TestBackupPrunesOldLocalSnapshots(t *testing.T) {
	root := t.TempDir()
	dirs := []string{"shared", "tenants/" + uuid.NewString()}
	for _, dir := range dirs {
		for _, name := range []string{"2026-01-01T000000Z", "2026-01-02T000000Z", "2026-01-03T000000Z", "notes"} {
			if err := os.MkdirAll(filepath.Join(root, dir, name), 0o700); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Simulate a failure after publishing a tenant but before publishing shared.
	if err := os.Mkdir(filepath.Join(root, dirs[1], "2026-01-02T120000Z"), 0o700); err != nil {
		t.Fatal(err)
	}
	w := &BackupWorker{backupPath: root, retentionCount: 2}
	w.pruneLocalSnapshots(t.Context(), dirs)
	for _, dir := range dirs {
		entries, err := os.ReadDir(filepath.Join(root, dir))
		if err != nil || len(entries) != 3 || entries[0].Name() != "2026-01-02T000000Z" || entries[1].Name() != "2026-01-03T000000Z" || entries[2].Name() != "notes" {
			t.Fatalf("unexpected snapshots in %s after pruning: %v, %v", dir, entries, err)
		}
	}
	w.retentionCount = 0
	w.pruneLocalSnapshots(t.Context(), dirs)
	for _, dir := range dirs {
		if _, err := os.Stat(filepath.Join(root, dir, "2026-01-03T000000Z")); err != nil {
			t.Fatalf("lost the newest restore point: %v", err)
		}
	}
}

func TestBackupAndRestoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	backupDir := filepath.Join(t.TempDir(), "backups")
	siteID := seedSite(t, ctx, store, 365)

	// Insert a hit.
	isUnique := true
	pageID := uuid.New()
	if err := store.CreateHit(ctx, &api.Hit{
		SiteID:    siteID,
		SessionID: uuid.New(),
		PageID:    pageID,
		Timestamp: time.Now().UTC(),
		Path:      "/test-roundtrip",
		IsUnique:  &isUnique,
	}); err != nil {
		t.Fatalf("create hit: %v", err)
	}

	if err := store.Exec(ctx, "INSERT INTO page_visible_time VALUES (?, ?, ?)", siteID, pageID, 1200); err != nil {
		t.Fatalf("seed page visible time: %v", err)
	}

	// A backup should see committed rows without waiting for an active writer.
	tx, err := store.DB().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE hits SET path = '/uncommitted' WHERE site_id = ?", siteID); err != nil {
		t.Fatal(err)
	}

	mgr := newTestTenantMgr(t, store)
	w := NewBackupWorker(mgr, t.TempDir(), backupDir, 60, 24, nil, nil)
	if err := w.Run(ctx); err != nil {
		t.Fatalf("backup run: %v", err)
	}

	// Find the snapshot directory.
	sharedDir := filepath.Join(backupDir, "shared")
	entries, err := os.ReadDir(sharedDir)
	if err != nil {
		t.Fatalf("read shared dir: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("no snapshot created")
	}
	snapshotPath := filepath.Join(sharedDir, entries[0].Name())

	// Restore into a fresh DB.
	restoredDBPath := filepath.Join(t.TempDir(), "restored.db")
	restoredStore := database.NewStore(restoredDBPath)
	if err := restoredStore.Connect(); err != nil {
		t.Fatalf("connect restored db: %v", err)
	}
	defer restoredStore.Close()

	safePath := filepath.ToSlash(snapshotPath)
	importQuery := "IMPORT DATABASE '" + safePath + "';"
	if _, err := restoredStore.DB().ExecContext(ctx, importQuery); err != nil {
		t.Fatalf("import database: %v", err)
	}

	// Verify data survived the round-trip.
	var count int
	if err := restoredStore.DB().QueryRowContext(ctx,
		"SELECT COUNT(*) FROM hits WHERE site_id = ?", siteID,
	).Scan(&count); err != nil {
		t.Fatalf("count restored hits: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 hit in restored DB, got %d", count)
	}

	var path string
	if err := restoredStore.DB().QueryRowContext(ctx,
		"SELECT path FROM hits WHERE site_id = ? LIMIT 1", siteID,
	).Scan(&path); err != nil {
		t.Fatalf("query restored hit path: %v", err)
	}
	if path != "/test-roundtrip" {
		t.Fatalf("expected path=/test-roundtrip, got %q", path)
	}
	var visibleMS int
	if err := restoredStore.DB().QueryRowContext(ctx,
		"SELECT visible_ms FROM page_visible_time WHERE site_id = ? AND page_id = ?", siteID, pageID,
	).Scan(&visibleMS); err != nil || visibleMS != 1200 {
		t.Fatalf("restored page visible time: ms=%d err=%v", visibleMS, err)
	}
}

func TestBackupHandlesMultipleTenants(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	backupDir := filepath.Join(t.TempDir(), "backups")
	dataPath := t.TempDir()

	// Seed shared data.
	seedSite(t, ctx, store, 365)

	// Create a non-default tenant.
	customTenantID := uuid.New()
	if _, err := store.DB().ExecContext(ctx,
		"INSERT INTO tenants (id, name, created_at) VALUES (?, ?, ?)",
		customTenantID, "Test Tenant", time.Now().UTC(),
	); err != nil {
		t.Fatalf("insert custom tenant: %v", err)
	}

	mgr := database.NewTenantStoreManager(store, dataPath)
	t.Cleanup(func() { _ = mgr.Close() })

	// Open tenant store to create the DB file.
	tenantStore, err := mgr.ForTenant(ctx, customTenantID)
	if err != nil {
		t.Fatalf("open tenant store: %v", err)
	}

	// Seed tenant data.
	if _, err := tenantStore.DB().ExecContext(ctx,
		"INSERT INTO hits (id, site_id, session_id, page_id, timestamp, path, is_unique) VALUES (?, ?, ?, ?, ?, ?, ?)",
		uuid.New(), uuid.New(), uuid.New(), uuid.New(), time.Now().UTC(), "/tenant-page", true,
	); err != nil {
		t.Fatalf("seed tenant hit: %v", err)
	}

	w := NewBackupWorker(mgr, dataPath, backupDir, 60, 24, nil, nil)
	if err := w.Run(ctx); err != nil {
		t.Fatalf("backup run: %v", err)
	}

	// Verify shared backup exists.
	sharedEntries, err := os.ReadDir(filepath.Join(backupDir, "shared"))
	if err != nil {
		t.Fatalf("read shared dir: %v", err)
	}
	if len(sharedEntries) == 0 {
		t.Fatal("expected shared backup snapshot")
	}

	// Verify tenant backup exists.
	tenantDir := filepath.Join(backupDir, "tenants", customTenantID.String())
	tenantEntries, err := os.ReadDir(tenantDir)
	if err != nil {
		t.Fatalf("read tenant backup dir: %v", err)
	}
	if len(tenantEntries) == 0 {
		t.Fatal("expected tenant backup snapshot")
	}

	// Check parquet files in tenant snapshot.
	files, err := findParquetFiles(filepath.Join(tenantDir, tenantEntries[0].Name()))
	if err != nil {
		t.Fatalf("find tenant parquet files: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("expected parquet files in tenant backup snapshot")
	}
	inventory, err := InspectLocalBackups(ctx, backupDir)
	if err != nil || inventory != (LocalBackupInventory{Controls: 1, Required: 1}) {
		t.Fatalf("pre-split control should require only its separate tenant: %+v, err=%v", inventory, err)
	}
}

func newSplitBackupFixture(t *testing.T, dataPath string) (*database.TenantStoreManager, uuid.UUID) {
	t.Helper()
	ctx := t.Context()
	sharedPath := filepath.Join(t.TempDir(), "hitkeep.db")
	shared := database.NewStore(sharedPath)
	if err := shared.Connect(); err != nil {
		t.Fatalf("connect shared database: %v", err)
	}
	if err := shared.Migrate(ctx); err != nil {
		t.Fatalf("migrate shared database: %v", err)
	}
	defaultSiteID := seedSite(t, ctx, shared, 365)
	isUnique := true
	if err := shared.CreateHit(ctx, &api.Hit{
		SiteID: defaultSiteID, SessionID: uuid.New(), PageID: uuid.New(),
		Timestamp: time.Now().UTC(), Path: "/default-backup", IsUnique: &isUnique,
	}); err != nil {
		t.Fatalf("seed default hit: %v", err)
	}
	otherTenantID := uuid.New()
	if _, err := shared.DB().ExecContext(ctx,
		"INSERT INTO tenants (id, name, is_default, created_at) VALUES (?, ?, FALSE, ?)",
		otherTenantID, "Attached Backup Tenant", time.Now().UTC(),
	); err != nil {
		t.Fatalf("insert attached tenant: %v", err)
	}
	if err := shared.Close(); err != nil {
		t.Fatalf("close shared database before split: %v", err)
	}
	if err := database.RunDefaultTenantSplit(ctx, sharedPath, dataPath); err != nil {
		t.Fatalf("split default tenant: %v", err)
	}

	control := database.NewStore(sharedPath)
	if err := control.Connect(); err != nil {
		t.Fatalf("reopen control database: %v", err)
	}
	t.Cleanup(func() { _ = control.Close() })
	mgr := database.NewTenantStoreManager(control, dataPath, database.WithTenantDataPlane(true))
	t.Cleanup(func() { _ = mgr.Close() })
	otherStore, err := mgr.ForTenant(ctx, otherTenantID)
	if err != nil {
		t.Fatalf("open attached tenant store: %v", err)
	}
	otherSiteID := uuid.New()
	if _, err := otherStore.DB().ExecContext(ctx, `
		INSERT INTO sites (id, domain, data_retention_days) VALUES (?, ?, ?)
	`, otherSiteID, "attached-backup.test", 365); err != nil {
		t.Fatalf("seed attached tenant site: %v", err)
	}
	if err := otherStore.CreateHit(ctx, &api.Hit{
		SiteID: otherSiteID, SessionID: uuid.New(), PageID: uuid.New(),
		Timestamp: time.Now().UTC(), Path: "/attached-backup", IsUnique: &isUnique,
	}); err != nil {
		t.Fatalf("seed attached tenant hit: %v", err)
	}

	return mgr, otherTenantID
}

func TestBackupExportsSplitDefaultAndAttachedTenantCatalogs(t *testing.T) {
	ctx := t.Context()
	dataPath, backupDir := t.TempDir(), t.TempDir()
	mgr, otherTenantID := newSplitBackupFixture(t, dataPath)
	defaultID, err := mgr.DefaultTenantID(ctx)
	if err != nil {
		t.Fatalf("resolve default tenant: %v", err)
	}
	w := NewBackupWorker(mgr, dataPath, backupDir, 60, 24, nil, nil)
	if err := w.Run(ctx); err != nil {
		t.Fatalf("backup split data plane: %v", err)
	}

	assertBackupContainsOnlyHitPath(t, ctx, latestTenantSnapshot(t, backupDir, defaultID), "/default-backup")
	assertBackupContainsOnlyHitPath(t, ctx, latestTenantSnapshot(t, backupDir, otherTenantID), "/attached-backup")
	inventory, err := InspectLocalBackups(ctx, backupDir)
	if err != nil || inventory != (LocalBackupInventory{Controls: 1, Required: 2}) {
		t.Fatalf("split control should require both tenants: %+v, err=%v", inventory, err)
	}
}

func TestBackupRetainsArchivedDefaultAsSplitRoot(t *testing.T) {
	ctx := t.Context()
	dataPath, backupDir := t.TempDir(), t.TempDir()
	mgr, other := newSplitBackupFixture(t, dataPath)
	root, err := mgr.DefaultTenantID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Closing the default Cloud account leaves its catalog as the attachment root.
	store, err := mgr.ForTenant(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Exec(ctx, "DELETE FROM hits"); err != nil {
		t.Fatal(err)
	}
	retired := uuid.New()
	if err := mgr.Control().Exec(ctx, "INSERT INTO tenants (id, name, is_default, created_at) VALUES (?, 'Retired', FALSE, now())", retired); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Control().Exec(ctx, "INSERT INTO tenant_archives (tenant_id, archived_at) VALUES (?, now()), (?, now())", root, retired); err != nil {
		t.Fatal(err)
	}
	if err := NewBackupWorker(mgr, dataPath, backupDir, 60, 24, nil, nil).Run(ctx); err != nil {
		t.Fatal(err)
	}
	ids, err := mgr.Control().ListActiveTenantIDs(ctx)
	if err != nil || len(ids) != 1 || ids[0] != other {
		t.Fatalf("archived team became active: %v, %v", ids, err)
	}
	inventory, err := InspectLocalBackups(ctx, backupDir)
	if err != nil || inventory != (LocalBackupInventory{Controls: 1, Required: 2}) {
		t.Fatalf("the attached team still requires its root: %+v, %v", inventory, err)
	}
	assertBackupContainsOnlyHitPath(t, ctx, latestTenantSnapshot(t, backupDir, other), "/attached-backup")
	if err := os.RemoveAll(latestTenantSnapshot(t, backupDir, root)); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectLocalBackups(ctx, backupDir); !errors.Is(err, errAmbiguousBackup) {
		t.Fatalf("missing root classified as a complete backup: %v", err)
	}
}

func latestTenantSnapshot(t *testing.T, backupDir string, tenantID uuid.UUID) string {
	t.Helper()
	dir := filepath.Join(backupDir, "tenants", tenantID.String())
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read tenant backup directory %s: %v", tenantID, err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected one backup for tenant %s, got %d", tenantID, len(entries))
	}
	return filepath.Join(dir, entries[0].Name())
}

func assertBackupContainsOnlyHitPath(t *testing.T, ctx context.Context, snapshotPath, wantPath string) {
	t.Helper()
	restored := database.NewStore(filepath.Join(t.TempDir(), "restored.db"))
	if err := restored.Connect(); err != nil {
		t.Fatalf("connect restored tenant database: %v", err)
	}
	defer restored.Close()
	query := "IMPORT DATABASE '" + strings.ReplaceAll(filepath.ToSlash(snapshotPath), "'", "''") + "';"
	if _, err := restored.DB().ExecContext(ctx, query); err != nil {
		t.Fatalf("import tenant backup: %v", err)
	}
	var paths []string
	rows, err := restored.DB().QueryContext(ctx, "SELECT path FROM hits ORDER BY path")
	if err != nil {
		t.Fatalf("query restored tenant hits: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			t.Fatalf("scan restored tenant hit: %v", err)
		}
		paths = append(paths, path)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read restored tenant hits: %v", err)
	}
	if len(paths) != 1 || paths[0] != wantPath {
		t.Fatalf("expected isolated backup path %q, got %v", wantPath, paths)
	}
}

func TestBackupFailsWhenTenantSnapshotFails(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	backupDir := filepath.Join(t.TempDir(), "backups")
	dataPath := t.TempDir()

	customTenantID := uuid.New()
	if _, err := store.DB().ExecContext(ctx,
		"INSERT INTO tenants (id, name, created_at) VALUES (?, ?, ?)",
		customTenantID, "Broken Backup Tenant", time.Now().UTC(),
	); err != nil {
		t.Fatalf("insert custom tenant: %v", err)
	}

	mgr := database.NewTenantStoreManager(store, dataPath)
	t.Cleanup(func() { _ = mgr.Close() })
	tenantStore, err := mgr.ForTenant(ctx, customTenantID)
	if err != nil {
		t.Fatalf("open tenant store: %v", err)
	}
	if err := tenantStore.Close(); err != nil {
		t.Fatalf("close tenant store: %v", err)
	}

	const prior = "2020-01-01T000000Z"
	if err := os.MkdirAll(filepath.Join(backupDir, "shared", prior), 0o700); err != nil {
		t.Fatal(err)
	}
	status := &database.BackupStatusTracker{}
	status.SetConfig(true, backupDir, 60, 1)
	if err := status.StartMonitoring(dataPath, time.Now().UTC().Add(-3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	w := NewBackupWorker(mgr, dataPath, backupDir, 60, 1, nil, status)
	err = w.Run(ctx)
	if err == nil || !strings.Contains(err.Error(), customTenantID.String()) {
		t.Fatalf("expected tenant-specific backup failure, got %v", err)
	}
	if got := status.Status(); got.Freshness != "overdue" || got.LastBackup != nil {
		t.Fatalf("failed tenant export advanced the snapshot: %+v", got)
	}

	if entries, err := os.ReadDir(filepath.Join(backupDir, "shared")); err != nil || len(entries) != 1 || entries[0].Name() != prior {
		t.Fatalf("failed tenant export displaced the previous backup: %v, %v", entries, err)
	}
	tenantBackupDir := filepath.Join(backupDir, "tenants", customTenantID.String())
	if entries, readErr := os.ReadDir(tenantBackupDir); readErr == nil && len(entries) != 0 {
		t.Fatalf("expected incomplete tenant snapshot cleanup, found %d entries", len(entries))
	} else if readErr != nil && !os.IsNotExist(readErr) {
		t.Fatalf("inspect tenant backup directory: %v", readErr)
	}
}
