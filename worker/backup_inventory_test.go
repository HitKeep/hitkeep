package worker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"hitkeep/database"
)

func TestBackupInventoryTracksRetiredTenantAcrossRotations(t *testing.T) {
	store := database.NewStore(":memory:")
	if err := store.Connect(); err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := t.Context()
	active, retired := uuid.New(), uuid.New()
	if err := store.Exec(ctx, `
		CREATE TABLE tenants (id UUID, is_default BOOLEAN);
		CREATE TABLE tenant_archives (tenant_id UUID);
		CREATE TABLE data_migrations (name VARCHAR);
		INSERT INTO data_migrations VALUES ('default_tenant_split_v1');`); err != nil {
		t.Fatal(err)
	}
	if err := store.Exec(ctx, "INSERT INTO tenants VALUES (?, TRUE), (?, FALSE)", active, retired); err != nil {
		t.Fatal(err)
	}

	// Both directories model two retained controls. In the second rotation
	// the retired tenant no longer appears in either retained control.
	first, second := t.TempDir(), t.TempDir()
	const early = "2026-01-01T000000Z"
	const middle = "2026-01-02T000000Z"
	const latest = "2026-01-03T000000Z"
	control := func(root, stamp string) {
		t.Helper()
		dir := filepath.Join(root, "shared", stamp)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := store.Exec(ctx, "EXPORT DATABASE '"+strings.ReplaceAll(dir, "'", "''")+"' (FORMAT PARQUET)"); err != nil {
			t.Fatal(err)
		}
	}
	tenant := func(root string, id uuid.UUID, stamp string) {
		t.Helper()
		dir := filepath.Join(root, "tenants", id.String(), stamp)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"schema.sql", "load.sql", "hits.parquet"} {
			// The inventory only checks tenant file metadata. Never execute
			// restore scripts or import the synthetic tenant contents.
			if err := os.WriteFile(filepath.Join(dir, name), []byte("fixture"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	control(first, early)
	tenant(first, active, early)
	tenant(first, retired, early)
	if err := store.Exec(ctx, "INSERT INTO tenant_archives VALUES (?)", retired); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{first, second} {
		control(root, middle)
		tenant(root, active, middle)
		if err := os.MkdirAll(filepath.Join(root, "tenants", "notes"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	control(second, latest)
	tenant(second, active, latest)
	tenant(second, retired, early)
	for _, tc := range []struct {
		root string
		want LocalBackupInventory
	}{
		{first, LocalBackupInventory{Controls: 2, Required: 3}},
		{second, LocalBackupInventory{Controls: 2, Required: 2, Unreferenced: 1, UnreferencedBytes: 21}},
	} {
		got, err := InspectLocalBackups(ctx, tc.root)
		if err != nil || got != tc.want {
			t.Fatalf("inventory = %+v, err=%v, want %+v", got, err, tc.want)
		}
		t.Logf("BACKUP_INVENTORY controls=%d required=%d unreferenced=%d bytes=%d", got.Controls, got.Required, got.Unreferenced, got.UnreferencedBytes)
		if _, err := os.Stat(filepath.Join(tc.root, "tenants", retired.String(), early, "hits.parquet")); err != nil {
			t.Fatal("inventory changed tenant data")
		}
	}

	assertIncomplete := func(root string) {
		t.Helper()
		got, err := InspectLocalBackups(ctx, root)
		if err == nil || got != (LocalBackupInventory{}) || strings.Contains(err.Error(), root) {
			t.Fatal("ambiguous inventory must suppress classifications and paths")
		}
	}
	// Tenant published before its control, and an interrupted staging write.
	tenant(first, active, latest)
	assertIncomplete(first)
	if err := os.Mkdir(filepath.Join(second, ".backup-interrupted"), 0o700); err != nil {
		t.Fatal(err)
	}
	assertIncomplete(second)
	missing := t.TempDir()
	control(missing, latest)
	assertIncomplete(missing)
	if err := os.MkdirAll(filepath.Join(missing, "tenants", active.String()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(second, "tenants", active.String(), latest), filepath.Join(missing, "tenants", active.String(), latest)); err != nil {
		t.Fatal(err)
	}
	assertIncomplete(missing)
	assertIncomplete(filepath.Join(t.TempDir(), "unreadable"))
	assertIncomplete("s3://example.invalid/backups")
}
