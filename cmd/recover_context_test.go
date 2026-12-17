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

func TestRecoverBackupStagesAllTenantsBeforeReplacingFiles(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	source := filepath.Join(root, "source")
	target := filepath.Join(root, "hitkeep.db")
	const stamp = "2026-03-01T010000Z"
	first, second := uuid.NewString(), uuid.NewString()
	export := func(dir, schema string) {
		t.Helper()
		store := database.NewStore(filepath.Join(t.TempDir(), "source.db"))
		if err := store.Connect(); err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		if err := store.Exec(ctx, schema); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := store.Exec(ctx, "EXPORT DATABASE '"+strings.ReplaceAll(dir, "'", "''")+"' (FORMAT PARQUET)"); err != nil {
			t.Fatal(err)
		}
	}
	export(filepath.Join(source, "shared", stamp), `
		CREATE TABLE tenants(id UUID, is_default BOOLEAN, created_at INTEGER);
		INSERT INTO tenants VALUES ('`+first+`', false, 1), ('`+second+`', false, 2);
		CREATE TABLE tenant_archives(tenant_id UUID)`)
	export(filepath.Join(source, "tenants", first, stamp), "CREATE TABLE probe AS SELECT 42 AS value")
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
	export(secondDir, "CREATE TABLE probe AS SELECT 43 AS value")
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
		db := database.NewStore(filepath.Join(root, "tenants", id, "hitkeep.db"))
		if err := db.Connect(); err != nil {
			t.Fatal(err)
		}
		var got int
		err := db.DB().QueryRowContext(ctx, "SELECT value FROM probe").Scan(&got)
		_ = db.Close()
		if err != nil || got != want {
			t.Fatalf("restored probe = %d, want %d: %v", got, want, err)
		}
	}
}
