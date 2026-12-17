package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/duckdb/duckdb-go/v2"
)

// IsDuckDBTransactionConflict recognizes a typed DuckDB write conflict.
func IsDuckDBTransactionConflict(err error) bool {
	e, ok := errors.AsType[*duckdb.Error](err)
	return ok && e.Type == duckdb.ErrorTypeTransaction && strings.Contains(strings.ToLower(e.Msg), "conflict")
}

// Retry only a rolled-back transaction or an idempotent statement, never its caller's side effects.
func retryDuckDBConflict(ctx context.Context, attempt func() error) error {
	err := attempt()
	if err == nil || !IsDuckDBTransactionConflict(err) {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(2 * time.Millisecond):
		return attempt()
	}
}

// WithPinnedConn runs fn on a single physical database/sql connection so
// connection-local DuckDB state stays consistent across related statements.
func WithPinnedConn(ctx context.Context, db *sql.DB, fn func(*sql.Conn) error) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire duckdb connection: %w", err)
	}
	defer conn.Close()

	return fn(conn)
}
