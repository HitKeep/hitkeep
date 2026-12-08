// Package testdb provides isolated, already-migrated DuckDB fixtures for tests
// outside the database package. Tests that exercise migrations themselves must
// continue to create a fresh Store explicitly.
package testdb

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"testing"

	"hitkeep/database"
	sharedmigrations "hitkeep/database/migrations"
	tenantmigrations "hitkeep/database/migrations/tenant"
)

type fixture struct {
	once sync.Once
	data []byte
	err  error
}

var (
	shared fixture
	tenant fixture
)

func build(f *fixture, kind string, migrationFS fs.FS, migrate func(*database.Store) error) {
	f.once.Do(func() {
		data, err := loadOrCreateDiskFixture(kind, migrationFS, migrate)
		if err != nil {
			f.err = err
			return
		}
		f.data = data
	})
}

func loadOrCreateDiskFixture(kind string, migrationFS fs.FS, migrate func(*database.Store) error) ([]byte, error) {
	key, err := migrationsFingerprint(migrationFS)
	if err != nil {
		return nil, err
	}
	// The fixture includes the post-migration acquisition channel macro.
	cacheDir := filepath.Join(os.TempDir(), "hitkeep-testdb-v2")
	cachePath := filepath.Join(cacheDir, kind+"-"+key+".db")
	if data, readErr := os.ReadFile(cachePath); readErr == nil && len(data) > 0 {
		return data, nil
	}
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return buildFixtureInTempDir(migrate)
	}
	lockFile, err := os.OpenFile(cachePath+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return buildFixtureInTempDir(migrate)
	}
	defer lockFile.Close()
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX); err != nil {
		return buildFixtureInTempDir(migrate)
	}
	defer func() { _ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN) }()

	if data, readErr := os.ReadFile(cachePath); readErr == nil && len(data) > 0 {
		return data, nil
	}
	data, err := buildFixtureInTempDir(migrate)
	if err != nil {
		return nil, err
	}
	tmp, tmpErr := os.CreateTemp(cacheDir, ".fixture-*.db")
	if tmpErr == nil {
		tmpName := tmp.Name()
		if _, writeErr := tmp.Write(data); writeErr == nil && tmp.Close() == nil {
			_ = os.Rename(tmpName, cachePath)
		} else {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}
	return data, nil
}

func buildFixtureInTempDir(migrate func(*database.Store) error) ([]byte, error) {
	dir, err := os.MkdirTemp("", "hitkeep-testdb-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "fixture.db")
	store := database.NewStore(path, database.WithThreads(1), database.WithCheckpointInterval(0))
	if err := store.Connect(); err != nil {
		return nil, err
	}
	if err := migrate(store); err != nil {
		_ = store.Close()
		return nil, err
	}
	if err := store.Close(); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

func migrationsFingerprint(migrationFS fs.FS) (string, error) {
	entries, err := fs.ReadDir(migrationFS, ".")
	if err != nil {
		return "", err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	slices.Sort(names)
	hasher := sha256.New()
	for _, name := range names {
		raw, err := fs.ReadFile(migrationFS, name)
		if err != nil {
			return "", err
		}
		_, _ = hasher.Write([]byte(name))
		_, _ = hasher.Write([]byte{0})
		_, _ = hasher.Write(raw)
		_, _ = hasher.Write([]byte{0})
	}
	return hex.EncodeToString(hasher.Sum(nil))[:16], nil
}

func clone(t testing.TB, f *fixture, name, path string, opts ...database.StoreOption) *database.Store {
	t.Helper()
	if f.err != nil {
		t.Fatalf("build %s test database fixture: %v", name, f.err)
	}
	if path == "" {
		path = filepath.Join(t.TempDir(), name+".db")
	} else if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("create %s test database directory: %v", name, err)
	}
	if err := os.WriteFile(path, f.data, 0o600); err != nil {
		t.Fatalf("clone %s test database fixture: %v", name, err)
	}
	storeOptions := append([]database.StoreOption{
		database.WithThreads(1),
		database.WithCheckpointInterval(0),
		database.WithSkipCheckpointOnClose(),
	}, opts...)
	store := database.NewStore(path, storeOptions...)
	if err := store.Connect(); err != nil {
		t.Fatalf("connect cloned %s test database fixture: %v", name, err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

// Shared returns an isolated shared/control database with all shared migrations applied.
func Shared(t testing.TB) *database.Store {
	build(&shared, "shared", sharedmigrations.Fs, func(store *database.Store) error { return store.Migrate(context.Background()) })
	return clone(t, &shared, "shared", "")
}

// SharedWithOptions clones the shared fixture with explicit Store options for
// tests that assert configurable runtime settings.
func SharedWithOptions(t testing.TB, opts ...database.StoreOption) *database.Store {
	build(&shared, "shared", sharedmigrations.Fs, func(store *database.Store) error { return store.Migrate(context.Background()) })
	return clone(t, &shared, "shared", "", opts...)
}

// SharedAt clones the shared fixture at an explicit path for tests that inspect
// the configured database path as part of their contract.
func SharedAt(t testing.TB, path string) *database.Store {
	build(&shared, "shared", sharedmigrations.Fs, func(store *database.Store) error { return store.Migrate(context.Background()) })
	return clone(t, &shared, "shared", path)
}

// SharedAtWithOptions clones the shared fixture at an explicit path with
// explicit Store options.
func SharedAtWithOptions(t testing.TB, path string, opts ...database.StoreOption) *database.Store {
	build(&shared, "shared", sharedmigrations.Fs, func(store *database.Store) error { return store.Migrate(context.Background()) })
	return clone(t, &shared, "shared", path, opts...)
}

// Tenant returns an isolated tenant analytics database with all tenant migrations applied.
func Tenant(t testing.TB) *database.Store {
	build(&tenant, "tenant", tenantmigrations.Fs, func(store *database.Store) error { return store.MigrateTenant(context.Background()) })
	return clone(t, &tenant, "tenant", "")
}
