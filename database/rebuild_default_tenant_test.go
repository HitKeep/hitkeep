package database

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

// buildSplitTenantFixture migrates a shared database with one user, one
// default-tenant site, and one hit, runs the full split, and returns the
// site ID, default tenant ID, and tenant file path.
func buildSplitTenantFixture(t *testing.T, ctx context.Context, sharedPath, dataPath string) (uuid.UUID, uuid.UUID, string) {
	t.Helper()
	shared := newSharedTestFixtureStoreAt(t, sharedPath)
	userID, err := shared.CreateUser(ctx, "rebuild-fixture@example.test", "hashed")
	if err != nil {
		_ = shared.Close()
		t.Fatalf("create user: %v", err)
	}
	site, err := shared.CreateSite(ctx, userID, "rebuild-fixture.example.test")
	if err != nil {
		_ = shared.Close()
		t.Fatalf("create site: %v", err)
	}
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	if err := shared.CreateHitsBulk(ctx, []*api.Hit{
		{ID: uuid.New(), SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: now, Path: "/fixture"},
	}); err != nil {
		_ = shared.Close()
		t.Fatalf("create hit: %v", err)
	}
	defaultID, err := shared.GetDefaultTenantID(ctx)
	if err != nil {
		_ = shared.Close()
		t.Fatalf("resolve default tenant: %v", err)
	}
	if err := shared.Close(); err != nil {
		t.Fatalf("close shared before split: %v", err)
	}
	if err := RunDefaultTenantSplit(ctx, sharedPath, dataPath); err != nil {
		t.Fatalf("run split: %v", err)
	}
	return site.ID, defaultID, filepath.Join(dataPath, "tenants", defaultID.String(), "hitkeep.db")
}

func TestRebuildDefaultTenantFileRebuildsMissingFile(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	sharedPath := filepath.Join(root, "hitkeep.db")
	dataPath := filepath.Join(root, "data")
	siteID, defaultID, tenantPath := buildSplitTenantFixture(t, ctx, sharedPath, dataPath)

	if err := os.Remove(tenantPath); err != nil {
		t.Fatalf("remove tenant file: %v", err)
	}

	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	rebuilt, err := RebuildDefaultTenantFile(ctx, sharedPath, dataPath, WithLogger(logger))
	if err != nil {
		t.Fatalf("rebuild default tenant file: %v", err)
	}
	if !strings.Contains(logs.String(), "Rebuilt an empty default tenant database") {
		t.Fatalf("expected injected logger to receive rebuild event, got %q", logs.String())
	}
	if rebuilt != tenantPath {
		t.Fatalf("rebuilt path = %s, want %s", rebuilt, tenantPath)
	}

	control := NewStore(sharedPath)
	if err := control.Connect(); err != nil {
		t.Fatalf("connect control after rebuild: %v", err)
	}
	defer control.Close()
	mgr := NewTenantStoreManager(control, dataPath, WithTenantDataPlane(true))
	defer mgr.Close()
	store, err := mgr.ForTenant(ctx, defaultID)
	if err != nil {
		t.Fatalf("open rebuilt tenant data plane: %v", err)
	}
	var mirrors, hits int
	if err := store.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM sites WHERE id = ?", siteID).Scan(&mirrors); err != nil {
		t.Fatalf("count rebuilt site mirrors: %v", err)
	}
	if mirrors != 1 {
		t.Fatalf("expected rebuilt site mirror, got %d", mirrors)
	}
	if err := store.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM hits").Scan(&hits); err != nil {
		t.Fatalf("count rebuilt hits: %v", err)
	}
	if hits != 0 {
		t.Fatalf("expected empty rebuilt analytics, got %d hits", hits)
	}
}

func TestRebuildDefaultTenantFileRefusesValidFile(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	sharedPath := filepath.Join(root, "hitkeep.db")
	dataPath := filepath.Join(root, "data")
	_, _, tenantPath := buildSplitTenantFixture(t, ctx, sharedPath, dataPath)

	_, err := RebuildDefaultTenantFile(ctx, sharedPath, dataPath)
	if err == nil || !strings.Contains(err.Error(), "refusing to rebuild") {
		t.Fatalf("expected refusal over valid tenant file %s, got %v", tenantPath, err)
	}
}

func TestRebuildDefaultTenantFileSetsAsideInvalidFile(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	sharedPath := filepath.Join(root, "hitkeep.db")
	dataPath := filepath.Join(root, "data")
	_, _, tenantPath := buildSplitTenantFixture(t, ctx, sharedPath, dataPath)

	if err := os.WriteFile(tenantPath, []byte("not a database"), 0o600); err != nil {
		t.Fatalf("write invalid tenant file: %v", err)
	}
	if _, err := RebuildDefaultTenantFile(ctx, sharedPath, dataPath); err != nil {
		t.Fatalf("rebuild over invalid tenant file: %v", err)
	}
	setAside, err := filepath.Glob(tenantPath + ".invalid-*")
	if err != nil || len(setAside) != 1 {
		t.Fatalf("expected one set-aside invalid tenant file, got %v (err=%v)", setAside, err)
	}
	tenant := NewStore(tenantPath)
	if err := tenant.Connect(); err != nil {
		t.Fatalf("open rebuilt tenant file: %v", err)
	}
	_ = tenant.Close()
}

func TestRebuildDefaultTenantFileRequiresSplitMarker(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	sharedPath := filepath.Join(root, "hitkeep.db")
	shared := newSharedTestFixtureStoreAt(t, sharedPath)
	if err := shared.Close(); err != nil {
		t.Fatal(err)
	}
	_, err := RebuildDefaultTenantFile(ctx, sharedPath, filepath.Join(root, "data"))
	if err == nil || !strings.Contains(err.Error(), "no default tenant split marker") {
		t.Fatalf("expected split marker requirement, got %v", err)
	}
}

func TestRebuildDefaultTenantRefusesUnfinishedRecovery(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	shared := filepath.Join(root, "hitkeep.db")
	data := filepath.Join(root, "data")
	_, _, tenant := buildSplitTenantFixture(t, ctx, shared, data)
	custom := filepath.Join(root, "custom")
	opts := []StoreOption{WithAutomaticRecovery(false, custom)}
	for _, target := range []string{shared, tenant} {
		backup := target + preCompactBackupSuffix
		if err := os.Rename(target, backup); err != nil {
			t.Fatal(err)
		}
		original, err := os.Stat(backup)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := RebuildDefaultTenantFile(ctx, shared, data, opts...); err == nil || !strings.Contains(err.Error(), "pending recovery") {
			t.Fatalf("expected refusal before a new file could replace the swap source: %v", err)
		}
		if _, err := os.Lstat(target); !os.IsNotExist(err) {
			t.Fatalf("created a replacement during pending swap: %v", err)
		}
		if current, err := os.Stat(backup); err != nil || !os.SameFile(original, current) || current.Size() != original.Size() {
			t.Fatalf("swap source changed: %v", err)
		}
		if err := os.Rename(backup, target); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.Remove(tenant); err != nil {
		t.Fatal(err)
	}
	probe := NewStore(tenant, opts...)
	for _, guard := range []string{probe.recovery.markerPath(), tenant + ".wal"} {
		if err := os.MkdirAll(filepath.Dir(guard), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(guard, []byte("pending"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := RebuildDefaultTenantFile(ctx, shared, data, opts...); err == nil {
			t.Fatal("expected refusal with unresolved tenant state")
		}
		if _, err := os.Stat(tenant); !os.IsNotExist(err) {
			t.Fatalf("created a replacement despite unresolved state: %v", err)
		}
		if got, err := os.ReadFile(guard); err != nil || string(got) != "pending" {
			t.Fatalf("pending state changed: %v", err)
		}
		if err := os.Remove(guard); err != nil {
			t.Fatal(err)
		}
	}
}
