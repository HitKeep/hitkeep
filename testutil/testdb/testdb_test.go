package testdb

import (
	"context"
	"testing"

	"hitkeep/database"
	sharedmigrations "hitkeep/database/migrations"
)

func TestDiskCachedFixtureReusesAcrossCallsAndIsolatesWrites(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	// Reset local fixture cache for this isolated temp dir check.
	var first, second fixture
	build(&first, "shared", sharedmigrations.Fs, func(store *database.Store) error { return store.Migrate(context.Background()) })
	if first.err != nil {
		t.Fatal(first.err)
	}
	// Second build in the same TMPDIR must read the disk cache without migrating again.
	migratedAgain := false
	build(&second, "shared", sharedmigrations.Fs, func(_ *database.Store) error {
		migratedAgain = true
		return nil
	})
	if second.err != nil {
		t.Fatal(second.err)
	}
	if migratedAgain {
		t.Fatal("expected second fixture load to reuse disk-cached fixture")
	}
	if len(first.data) == 0 || len(second.data) != len(first.data) {
		t.Fatalf("cached fixture size mismatch: %d vs %d", len(first.data), len(second.data))
	}

	s1 := clone(t, &first, "shared", "")
	s2 := clone(t, &second, "shared", "")
	if _, err := s1.DB().ExecContext(context.Background(), "CREATE TABLE testdb_isolation (x INTEGER)"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s2.DB().QueryRowContext(context.Background(), "SELECT count(*) FROM information_schema.tables WHERE table_name = 'testdb_isolation'").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("cloned fixtures shared mutable state")
	}
}
