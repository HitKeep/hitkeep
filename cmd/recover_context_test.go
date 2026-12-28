package hitkeepcmd

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/spf13/afero"

	"hitkeep/database"
)

func TestRecoverUsesRootConfig(t *testing.T) {
	missingConfig := filepath.Join(t.TempDir(), "missing.yaml")
	for _, args := range [][]string{
		{"disable-2fa", "-email", "recovery@example.com"},
		{"restore-backup", "-from", t.TempDir()},
		{"restore-database-bundle", "-from", t.TempDir()},
		{"rebuild-default-tenant"},
		{"import-archives"},
	} {
		t.Run(args[0], func(t *testing.T) {
			for _, prefix := range [][]string{{"--config", missingConfig}, {"--config=" + missingConfig}} {
				root := NewRootCommand(slog.New(slog.NewTextHandler(io.Discard, nil)))
				root.SetIn(strings.NewReader("no\n"))
				root.SetOut(io.Discard)
				root.SetErr(io.Discard)
				commandArgs := append(append(prefix, "recover"), args...)
				err := ExecuteRoot(t.Context(), root, commandArgs)
				if err == nil || !strings.Contains(err.Error(), "load recovery configuration:") || !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("ExecuteRoot(%q) = %v, want missing configuration error", commandArgs, err)
				}
			}
		})
	}
}

func TestRecoverConfigurationPrecedence(t *testing.T) {
	for _, source := range []string{"file", "environment", "flag"} {
		t.Run(source, func(t *testing.T) {
			dir := t.TempDir()
			configFile := filepath.Join(dir, "recovery.yaml")
			fileDB, fileData := filepath.Join(dir, "file.db"), filepath.Join(dir, "file-data")
			if err := os.WriteFile(configFile, []byte("db-path: '"+fileDB+"'\ndata-path: '"+fileData+"'\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("HITKEEP_DB_PATH", "")
			t.Setenv("HITKEEP_DATA_PATH", "")
			wantDB, wantData := fileDB, fileData
			if source != "file" {
				wantDB, wantData = filepath.Join(dir, "env.db"), filepath.Join(dir, "env-data")
				t.Setenv("HITKEEP_DB_PATH", wantDB)
				t.Setenv("HITKEEP_DATA_PATH", wantData)
			}
			args := []string{"--config", configFile, "recover", "rebuild-default-tenant"}
			if source == "flag" {
				wantDB, wantData = filepath.Join(dir, "flag.db"), filepath.Join(dir, "flag-data")
				args = append(args, "-db", wantDB, "-data-path", wantData)
			}
			var stdout bytes.Buffer
			root := NewRootCommand(slog.New(slog.NewTextHandler(io.Discard, nil)))
			root.SetIn(strings.NewReader("no\n"))
			root.SetOut(&stdout)
			root.SetErr(io.Discard)
			if err := ExecuteRoot(t.Context(), root, args); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"Control DB: " + wantDB + "\n", "Data path:  " + wantData + "\n", "Aborted."} {
				if !strings.Contains(stdout.String(), want) {
					t.Fatalf("stdout = %q, want %q", stdout.String(), want)
				}
			}
			if _, err := os.Stat(wantDB); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("aborted recovery touched database: %v", err)
			}
		})
	}
}

func TestRecoverIgnoresProcessConfigArguments(t *testing.T) {
	originalArgs := os.Args
	os.Args = []string{"hitkeep", "--config", filepath.Join(t.TempDir(), "missing.yaml")}
	t.Cleanup(func() { os.Args = originalArgs })
	configFile := filepath.Join(t.TempDir(), "recovery.yaml")
	if err := os.WriteFile(configFile, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	root := NewRootCommand(slog.New(slog.NewTextHandler(io.Discard, nil)))
	root.SetIn(strings.NewReader("no\n"))
	root.SetOut(&stdout)
	root.SetErr(io.Discard)
	dbPath, dataPath := filepath.Join(t.TempDir(), "control.db"), t.TempDir()
	err := ExecuteRoot(t.Context(), root, []string{"--config", configFile, "recover", "rebuild-default-tenant", "-db", dbPath, "-data-path", dataPath})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{dbPath, dataPath, "Aborted."} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("stdout = %q, want %q", stdout.String(), want)
		}
	}
}

func TestRecoverRestoreBackupHonorsCanceledContext(t *testing.T) {
	originalArgs := os.Args
	os.Args = []string{"hitkeep"}
	t.Cleanup(func() { os.Args = originalArgs })

	backup := t.TempDir()
	if err := os.MkdirAll(filepath.Join(backup, "shared", "2026-03-01T010000Z"), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var stdout, stderr bytes.Buffer
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	err := Recover(ctx, afero.NewMemMapFs(), []string{
		"restore-backup",
		"-from", backup,
		"-db", filepath.Join(t.TempDir(), "hitkeep.db"),
		"-data-path", t.TempDir(),
	}, strings.NewReader("yes\n"), &stdout, &stderr, logger, "")

	recoveryErr, ok := errors.AsType[*ExitError](err)
	if !ok || recoveryErr.Code != 1 {
		t.Fatalf("Recover() error = %v, want ExitError code 1", err)
	}
	if !strings.Contains(stderr.String(), "Error restoring shared database:") || !strings.Contains(stderr.String(), context.Canceled.Error()) {
		t.Fatalf("stderr = %q, want canceled restore failure", stderr.String())
	}
}

func exportRestoreTestSnapshot(t *testing.T, dir, schema string) {
	t.Helper()
	store := database.NewStore(filepath.Join(t.TempDir(), "source.db"))
	if err := store.Connect(); err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Exec(t.Context(), schema); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := store.Exec(t.Context(), "EXPORT DATABASE '"+strings.ReplaceAll(dir, "'", "''")+"' (FORMAT PARQUET)"); err != nil {
		t.Fatal(err)
	}
}

func TestRecoverBackupBeforeTeamArchival(t *testing.T) {
	ctx := t.Context()
	source := t.TempDir()
	var stdout, stderr bytes.Buffer
	restore := func(snapshot, root string) error {
		stdout.Reset()
		stderr.Reset()
		return Recover(ctx, afero.NewMemMapFs(), []string{
			"restore-backup", "-from", source, "-snapshot", snapshot, "-db", filepath.Join(root, "hitkeep.db"), "-data-path", root,
		}, strings.NewReader("yes\n"), &stdout, &stderr, slog.New(slog.DiscardHandler), "")
	}

	// A control snapshot from before teams existed needs no tenant files.
	const completed = "Restore completed successfully."
	const preTenant = "2026-02-28T000000Z"
	exportRestoreTestSnapshot(t, filepath.Join(source, "shared", preTenant), "CREATE TABLE legacy_control(id INTEGER)")
	if err := restore(preTenant, t.TempDir()); err != nil || !strings.Contains(stdout.String(), completed) {
		t.Fatalf("pre-tenant restore: %v, %s", err, stderr.String())
	}

	// Between the tenants and tenant_archives migrations, only the default
	// tenant lived in the control database. Omit the other tenant's export.
	const stamp = "2026-03-03T000000Z"
	other := uuid.NewString()
	exportRestoreTestSnapshot(t, filepath.Join(source, "shared", stamp), `
		CREATE TABLE tenants(id UUID PRIMARY KEY, name VARCHAR NOT NULL, is_default BOOLEAN DEFAULT FALSE, created_at TIMESTAMPTZ DEFAULT now());
		INSERT INTO tenants (id, name, is_default) VALUES (uuidv7(), 'Default', true), ('`+other+`', 'Other', false)`)
	root := t.TempDir()
	target := filepath.Join(root, "hitkeep.db")
	tenant := filepath.Join(root, "tenants", other, "hitkeep.db")
	if err := os.MkdirAll(filepath.Dir(tenant), 0o700); err != nil {
		t.Fatal(err)
	}
	originals := []string{target, target + ".wal", tenant, tenant + ".wal"}
	for _, name := range originals {
		if err := os.WriteFile(name, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	err := restore(stamp, root)
	if recoveryExitCode(err) != 1 || !strings.Contains(stderr.String(), "restoring tenant "+other) {
		t.Errorf("expected missing non-default tenant to stop the restore: %v, %s", err, stderr.String())
	}
	if strings.Contains(stdout.String(), completed) {
		t.Error("reported completion for an incomplete backup")
	}
	for _, name := range originals {
		if data, err := os.ReadFile(name); err != nil || string(data) != name {
			t.Errorf("changed %s before staging all required files: %v", name, err)
		}
	}

	exportRestoreTestSnapshot(t, filepath.Join(source, "tenants", other, stamp), "CREATE TABLE probe AS SELECT 42 AS value")
	if err := restore(stamp, root); err != nil || !strings.Contains(stdout.String(), completed) {
		t.Fatalf("complete pre-archive restore: %v, %s", err, stderr.String())
	}
	assertRestoredTenantProbe(t, tenant, 42)
}

func TestDiscoverTenantBackupsRejectsInvalidLegacyTables(t *testing.T) {
	for _, schema := range []string{
		"CREATE TABLE tenants(id UUID)",
		"CREATE VIEW tenants AS SELECT uuidv7() AS id, false AS is_default, 1 AS created_at",
		"CREATE TABLE tenant_archives(tenant_id UUID)",
		"CREATE TABLE tenants(id UUID, is_default BOOLEAN, created_at INTEGER); CREATE TABLE tenant_archives(id UUID)",
	} {
		control := database.NewStore(":memory:")
		if err := control.Connect(); err != nil {
			t.Fatal(err)
		}
		if err := control.Exec(t.Context(), schema); err != nil {
			_ = control.Close()
			t.Fatal(err)
		}
		_, err := discoverTenantBackupsFromControl(t.Context(), control)
		_ = control.Close()
		if err == nil {
			t.Errorf("invalid control schema treated as a pre-tenant snapshot: %s", schema)
		}
	}
}

func TestRecoverBackupStagesAllTenantsBeforeReplacingFiles(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	source := filepath.Join(root, "source")
	target := filepath.Join(root, "hitkeep.db")
	const stamp = "2026-03-01T010000Z"
	first, second := uuid.NewString(), uuid.NewString()
	exportRestoreTestSnapshot(t, filepath.Join(source, "shared", stamp), `
		CREATE TABLE tenants(id UUID, is_default BOOLEAN, created_at INTEGER);
		INSERT INTO tenants VALUES ('`+first+`', false, 1), ('`+second+`', false, 2);
		CREATE TABLE tenant_archives(tenant_id UUID)`)
	exportRestoreTestSnapshot(t, filepath.Join(source, "tenants", first, stamp), "CREATE TABLE probe AS SELECT 42 AS value")
	tenant := filepath.Join(root, "tenants", first, "hitkeep.db")
	if err := os.MkdirAll(filepath.Dir(tenant), 0o700); err != nil {
		t.Fatal(err)
	}
	originals := []string{target, target + ".wal", tenant, tenant + ".wal"}
	for _, name := range originals {
		if err := os.WriteFile(name, []byte("original"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var stderr bytes.Buffer
	restore := func() error {
		return Recover(ctx, afero.NewMemMapFs(), []string{
			"restore-backup", "-from", source, "-db", target, "-data-path", root, "-yes",
		}, strings.NewReader(""), io.Discard, &stderr, slog.New(slog.DiscardHandler), "")
	}
	if err := restore(); err == nil || !strings.Contains(stderr.String(), second) {
		t.Fatalf("missing tenant went unnoticed: %v, %s", err, stderr.String())
	}
	for _, name := range originals {
		if data, err := os.ReadFile(name); err != nil || string(data) != "original" {
			t.Fatalf("changed %s before validating the whole backup: %v", name, err)
		}
	}
	secondDir := filepath.Join(source, "tenants", second, stamp)
	exportRestoreTestSnapshot(t, secondDir, "CREATE TABLE probe AS SELECT 43 AS value")
	// Rehearse recovery of an older Parquet-only export on an isolated copy.
	// Matching scripts must load the destination's data, not the donor's.
	for _, script := range []string{"schema.sql", "load.sql"} {
		if err := os.Remove(filepath.Join(secondDir, script)); err != nil {
			t.Fatal(err)
		}
	}
	if err := restore(); err == nil {
		t.Fatal("accepted an incomplete tenant export")
	}
	for _, script := range []string{"schema.sql", "load.sql"} {
		data, err := os.ReadFile(filepath.Join(source, "tenants", first, stamp, script))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(secondDir, script), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := restore(); err != nil {
		t.Fatalf("restore complete backup: %v, %s", err, stderr.String())
	}
	for id, want := range map[string]int{first: 42, second: 43} {
		assertRestoredTenantProbe(t, filepath.Join(root, "tenants", id, "hitkeep.db"), want)
	}
}

func TestRecoverBackupRequiresArchivedSplitRoot(t *testing.T) {
	const stamp = "2026-08-10T000000Z"
	source, target := t.TempDir(), t.TempDir()
	root, active, archived := uuid.NewString(), uuid.NewString(), uuid.NewString()
	exportRestoreTestSnapshot(t, filepath.Join(source, "shared", stamp), `
		CREATE TABLE tenants(id UUID, is_default BOOLEAN, created_at INTEGER);
		INSERT INTO tenants VALUES ('`+root+`', true, 1), ('`+active+`', false, 2), ('`+archived+`', false, 3);
		CREATE TABLE tenant_archives(tenant_id UUID);
		INSERT INTO tenant_archives VALUES ('`+root+`'), ('`+archived+`');
		CREATE TABLE data_migrations(name VARCHAR);
		INSERT INTO data_migrations VALUES ('default_tenant_split_v1')`)
	exportRestoreTestSnapshot(t, filepath.Join(source, "tenants", active, stamp), "CREATE TABLE probe AS SELECT 42 AS value")
	path := filepath.Join(target, "hitkeep.db")
	if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	restore := func() error {
		stderr.Reset()
		return Recover(t.Context(), afero.NewMemMapFs(), []string{
			"restore-backup", "-from", source, "-db", path, "-data-path", target, "-yes",
		}, strings.NewReader(""), io.Discard, &stderr, slog.New(slog.DiscardHandler), "")
	}
	if err := restore(); err == nil || !strings.Contains(stderr.String(), root) {
		t.Fatalf("accepted a split snapshot without its archived root: %v, %s", err, stderr.String())
	}
	assertRestoreTestFile(t, path, "original")
	exportRestoreTestSnapshot(t, filepath.Join(source, "tenants", root, stamp), "CREATE TABLE probe AS SELECT 43 AS value")
	if err := restore(); err != nil {
		t.Fatalf("restore with structural root: %v, %s", err, stderr.String())
	}
	assertRestoredTenantProbe(t, filepath.Join(target, "tenants", root, "hitkeep.db"), 43)
	assertRestoredTenantProbe(t, filepath.Join(target, "tenants", active, "hitkeep.db"), 42)
}

func assertRestoredTenantProbe(t *testing.T, path string, want int) {
	t.Helper()
	db := database.NewStore(path)
	if err := db.Connect(); err != nil {
		t.Fatal(err)
	}
	var got int
	err := db.DB().QueryRowContext(t.Context(), "SELECT value FROM probe").Scan(&got)
	_ = db.Close()
	if err != nil || got != want {
		t.Fatalf("restored probe = %d, want %d: %v", got, want, err)
	}
}

func TestRecoveryRejectsUnparsedTargetArgumentsBeforeConfiguration(t *testing.T) {
	for _, args := range [][]string{
		{"restore-backup", "-from", "snapshot", "-yes", "true", "-db", "ignored.db"},
		{"restore-database-bundle", "-from", "bundle", "-yes", "extra", "-db", "ignored.db"},
		{"rebuild-default-tenant", "-yes", "--", "-data-path", "ignored"},
		{"import-archives", "-archive-path", "archives", "-yes", "false", "-tenant", "ignored"},
	} {
		t.Run(args[0], func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			root := NewRootCommand(slog.New(slog.DiscardHandler))
			root.SetIn(strings.NewReader(""))
			root.SetOut(&stdout)
			root.SetErr(&stderr)
			prefix := []string{"--config", filepath.Join(t.TempDir(), "missing.yaml"), "recover"}
			err := ExecuteRoot(t.Context(), root, append(prefix, args...))
			if recoveryExitCode(err) != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "unexpected positional argument") {
				t.Fatalf("expected a usage error before loading configuration, got %v, %s", err, stderr.String())
			}
			if strings.Contains(stderr.String(), "ignored") {
				t.Fatal("unexpected argument values must not be echoed")
			}
		})
	}
}

func TestRecoveryRejectsBlankOverridesBeforeConfiguration(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.yaml")
	for _, args := range [][]string{
		{"restore-backup", "-from", "backup", "-yes", "-db", ""},
		{"restore-backup", "-from", "backup", "--data-path="},
		{"restore-backup", "-from", "backup", "-snapshot", ""},
		{"restore-database-bundle", "-from", "bundle", "--db", "  "},
		{"rebuild-default-tenant", "-data-path", "staging", "-data-path="},
		{"import-archives", "-archive-path", ""},
		{"import-archives", "-yes", "--tenant="},
	} {
		var stdout, stderr bytes.Buffer
		root := NewRootCommand(slog.New(slog.DiscardHandler))
		root.SetIn(strings.NewReader(""))
		root.SetOut(&stdout)
		root.SetErr(&stderr)
		err := ExecuteRoot(t.Context(), root, append([]string{"--config", missing, "recover"}, args...))
		if recoveryExitCode(err) != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "cannot be blank") {
			t.Errorf("expected a usage error before loading configuration for %q, got %v, %s", args, err, stderr.String())
		}
	}
}
