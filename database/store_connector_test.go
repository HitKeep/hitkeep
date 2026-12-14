package database

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestStoreConnectInitializesConnectionSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := NewStore(filepath.Join(t.TempDir(), "session.db"), WithThreads(2))
	if err := store.Connect(); err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	if got, want := store.DB().Stats().MaxOpenConnections, cap(store.connectionGate.sem); got != want {
		t.Fatalf("pool limit = %d, native connection limit = %d", got, want)
	}
	// Pin the first connection so the next lookup opens another session.
	// It must not reset instance settings while work is in progress.
	first, err := store.DB().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if _, err := first.ExecContext(ctx, "SET threads = 1"); err != nil {
		t.Fatal(err)
	}

	if err := WithPinnedConn(ctx, store.DB(), func(conn *sql.Conn) error {
		var threads int
		if err := conn.QueryRowContext(ctx, "SELECT current_setting('threads')").Scan(&threads); err != nil {
			return err
		}
		if threads != 1 {
			t.Fatalf("new session reset the instance thread count to %d", threads)
		}
		var timezone string
		if err := conn.QueryRowContext(ctx, "SELECT current_setting('TimeZone')").Scan(&timezone); err != nil {
			return err
		}
		if timezone != "UTC" {
			t.Fatalf("expected timezone UTC, got %q", timezone)
		}

		var walCheckpoint string
		if err := conn.QueryRowContext(ctx, "SELECT current_setting('wal_autocheckpoint')").Scan(&walCheckpoint); err != nil {
			return err
		}
		if walCheckpoint == "" || walCheckpoint == "0 bytes" {
			t.Fatalf("expected wal_autocheckpoint to be configured, got %q", walCheckpoint)
		}

		return nil
	}); err != nil {
		t.Fatalf("check connection session: %v", err)
	}
}
