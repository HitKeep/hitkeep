package hitkeepcmd

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/spf13/afero"

	"hitkeep/database"
	json "hitkeep/jsonapi"
)

// Use the on-disk marker convention without opening the target database.
func restoreTestDatabaseID(t *testing.T, target string) string {
	t.Helper()
	path, err := filepath.Abs(target)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(path))
	return fmt.Sprintf("%x", sum[:8])
}

func writeRestoreTestFile(t *testing.T, path, value string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertRestoreTestFile(t *testing.T, path, want string) {
	t.Helper()
	if data, err := os.ReadFile(path); err != nil || string(data) != want {
		t.Errorf("unexpected contents of %s: %v", path, err)
	}
}

func TestRecoverBackupRefusesPendingRecoveryBeforeActivation(t *testing.T) {
	const stamp = "2026-08-09T120000Z"
	source := t.TempDir()
	team := uuid.NewString()
	exportRestoreTestSnapshot(t, filepath.Join(source, "shared", stamp), `
		CREATE TABLE tenants(id UUID, is_default BOOLEAN, created_at INTEGER);
		INSERT INTO tenants VALUES ('`+team+`', false, 1);
		CREATE TABLE tenant_archives(tenant_id UUID)`)
	exportRestoreTestSnapshot(t, filepath.Join(source, "tenants", team, stamp), "CREATE TABLE probe AS SELECT 42 AS value")

	for _, tc := range []struct {
		name   string
		custom bool
		prior  bool
		shared bool
		local  bool
		broken bool
		swap   bool
	}{
		{name: "control data override"},
		{name: "tenant configured root", custom: true},
		{name: "tenant prior data root", prior: true},
		{name: "control prior data root", prior: true, shared: true},
		{name: "tenant local guard", local: true},
		{name: "unreadable root", broken: true},
		{name: "unfinished control swap", swap: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			data := filepath.Join(root, "target-data")
			control := filepath.Join(root, "control.db")
			tenant := filepath.Join(data, "tenants", team, "hitkeep.db")
			t.Setenv("HITKEEP_DB_AUTO_RECOVER", "false")
			t.Setenv("HITKEEP_DATA_PATH", filepath.Join(root, "configured-data"))
			t.Setenv("HITKEEP_DB_RECOVERY_PATH", "")
			originals := []string{control, control + ".wal", tenant, tenant + ".wal"}
			for _, file := range originals {
				writeRestoreTestFile(t, file, file)
			}
			dir, target := filepath.Join(data, "recovery"), control
			switch {
			case tc.prior:
				if tc.shared {
					dir = filepath.Join(root, "configured-data", "recovery")
				} else {
					target = tenant
				}
				t.Setenv("HITKEEP_DB_RECOVERY_PATH", filepath.Join(root, "custom"))
			case tc.custom:
				dir, target = filepath.Join(root, "custom"), tenant
				t.Setenv("HITKEEP_DB_RECOVERY_PATH", dir)
			case tc.local:
				dir, target = filepath.Join(filepath.Dir(tenant), "recovery"), tenant
			}
			id := restoreTestDatabaseID(t, target)
			marker := filepath.Join(dir, id+".recovery.json")
			state := fmt.Sprintf(`{"version":1,"database_id":%q,"kind":"remove_unsafe_indexes","phase":"drop_unsafe_indexes"}`, id)
			switch {
			case tc.local:
				marker += ".migration"
				state = fmt.Sprintf(`{"version":1,"database_id":%q,"scope":"tenant","pending_migrations":["next.sql"],"checkpoint_token":"test"}`, id)
			case tc.broken:
				marker, state = dir, "not a directory"
			case tc.swap:
				marker, state = control+".pre-compact", "authoritative source"
			}
			writeRestoreTestFile(t, marker, state)

			var stdout, stderr bytes.Buffer
			err := Recover(t.Context(), afero.NewOsFs(), []string{
				"restore-backup", "-from", source, "-db", control, "-data-path", data, "-yes",
			}, strings.NewReader(""), &stdout, &stderr, slog.New(slog.DiscardHandler), "")
			if recoveryExitCode(err) != 1 || !strings.Contains(stderr.String(), "recovery state") || strings.Contains(stdout.String(), "Restore completed successfully.") {
				t.Errorf("expected blocked restore: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
			}
			for _, file := range originals {
				assertRestoreTestFile(t, file, file)
			}
			assertRestoreTestFile(t, marker, state)
		})
	}
}

func TestRecoverBundleChecksExplicitTargetAndAllowsSeparateRestore(t *testing.T) {
	t.Setenv("HITKEEP_DB_RECOVERY_PATH", "")
	root := t.TempDir()
	data := filepath.Join(root, "data")
	t.Setenv("HITKEEP_DATA_PATH", data)
	recovery := filepath.Join(root, "configured-recovery")
	conf := filepath.Join(root, "server.yaml")
	writeRestoreTestFile(t, conf, "db-recovery-path: '"+recovery+"'\n")
	original := filepath.Join(root, "live.db")
	clean := filepath.Join(root, "isolated.db")
	id := restoreTestDatabaseID(t, original)
	guard := filepath.Join(recovery, id+".recovery.json.migration")
	writeRestoreTestFile(t, guard, "incomplete guard")
	writeRestoreTestFile(t, original, "live")
	writeRestoreTestFile(t, original+".wal", "live WAL")

	// A completed bundle for this target and a different database's guard
	// in the same root must not prevent an isolated restore.
	cleanID := restoreTestDatabaseID(t, clean)
	bundle := filepath.Join(recovery, "20260809T120000.000000000Z-"+cleanID)
	writeRestoreTestFile(t, filepath.Join(bundle, "result.json"), `{"version":1,"status":"completed"}`)
	manifest, err := json.Marshal(struct {
		Version    int                              `json:"version"`
		DatabaseID string                           `json:"database_id"`
		Artifacts  []databaseRecoveryBundleArtifact `json:"artifacts"`
	}{
		Version:    1,
		DatabaseID: cleanID,
		Artifacts: []databaseRecoveryBundleArtifact{
			writeRecoveryBundleTestArtifact(t, bundle, "database.zst", []byte("restored")),
			writeRecoveryBundleTestArtifact(t, bundle, "wal.zst", []byte("restored WAL")),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	writeRestoreTestFile(t, filepath.Join(bundle, "manifest.json"), string(manifest))
	var stdout, stderr bytes.Buffer
	restore := func(path string) error {
		stdout.Reset()
		stderr.Reset()
		return Recover(t.Context(), afero.NewOsFs(), []string{
			"restore-database-bundle", "-from", bundle, "-db", path, "-yes",
		}, strings.NewReader(""), &stdout, &stderr, slog.New(slog.DiscardHandler), conf)
	}
	if err := restore(original); recoveryExitCode(err) != 1 || !strings.Contains(stderr.String(), "recovery state") || strings.Contains(stdout.String(), "restored successfully") {
		t.Errorf("expected blocked bundle restore: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	assertRestoreTestFile(t, original, "live")
	assertRestoreTestFile(t, original+".wal", "live WAL")
	prior := filepath.Join(data, "tenants", "prior", "hitkeep.db")
	priorGuard := filepath.Join(data, "recovery", restoreTestDatabaseID(t, prior)+".recovery.json.migration")
	writeRestoreTestFile(t, priorGuard, "prior guard")
	writeRestoreTestFile(t, prior, "prior database")
	if err := restore(prior); recoveryExitCode(err) != 1 || !strings.Contains(stderr.String(), "recovery state") {
		t.Errorf("expected blocked prior target: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	assertRestoreTestFile(t, prior, "prior database")
	assertRestoreTestFile(t, priorGuard, "prior guard")
	if err := restore(clean); err != nil || !strings.Contains(stdout.String(), "restored successfully") {
		t.Fatalf("isolated restore: err=%v stderr=%s", err, stderr.String())
	}
	assertRestoreTestFile(t, clean, "restored")
	assertRestoreTestFile(t, clean+".wal", "restored WAL")
	assertRestoreTestFile(t, guard, "incomplete guard")
}

func TestActivateSnapshotRejectsAliasedDatabaseAndWALPaths(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	target := filepath.Join(root, "tenants", "team", "hitkeep.db")
	relative := filepath.Join("tenants", "team", "hitkeep.db")
	writeRestoreTestFile(t, target, "original")
	writeRestoreTestFile(t, target+".wal", "journal")
	for _, first := range []string{target, target + ".wal"} {
		staged := []stagedDatabase{
			{target: first, temp: filepath.Join(root, "shared-stage")},
			{target: relative, temp: filepath.Join(root, "tenant-stage")},
		}
		writeRestoreTestFile(t, staged[0].temp, "control")
		writeRestoreTestFile(t, staged[1].temp, "tenant")
		if err := activateSnapshot(staged); err == nil || !strings.Contains(err.Error(), "overlap") {
			t.Fatalf("expected an overlap error before activation, got %v", err)
		}
		assertRestoreTestFile(t, target, "original")
		assertRestoreTestFile(t, target+".wal", "journal")
		assertRestoreTestFile(t, staged[0].temp, "control")
		assertRestoreTestFile(t, staged[1].temp, "tenant")
	}
}

func TestRestoreRejectsDirectoryInsteadOfDatabaseOrWAL(t *testing.T) {
	for _, suffix := range []string{"", ".wal"} {
		target := filepath.Join(t.TempDir(), "hitkeep.db")
		child := filepath.Join(target+suffix, "existing")
		writeRestoreTestFile(t, child, "untouched")
		if err := database.CheckRestoreTarget(target); err == nil {
			t.Fatal("expected non-file destination to block restore")
		}
		assertRestoreTestFile(t, child, "untouched")
	}
}
