package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// ExportSiteAnalysis creates a fresh catalog in an application-owned private
// staging directory. Only the site-scoped, typed analytics projection crosses
// into the new database. The caller must authorize site data management.
func (s *Store) ExportSiteAnalysis(ctx context.Context, siteID uuid.UUID, path string) error {
	columns := PortableAnalyticsColumns()
	tables := slices.Sorted(maps.Keys(columns))
	// ATTACH is visible across connections. Never reuse a catalog name.
	catalog := "analysis_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	err := WithPinnedConn(ctx, s.db, func(conn *sql.Conn) (err error) {
		if _, err = conn.ExecContext(ctx, "ATTACH '"+escapeSQLString(path)+"' AS "+catalog); err != nil {
			return err
		}
		defer func() {
			_, detachErr := conn.ExecContext(context.WithoutCancel(ctx), "DETACH "+catalog)
			err = errors.Join(err, detachErr)
		}()
		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		if _, err := tx.ExecContext(ctx, "CREATE TABLE "+catalog+`.data_dictionary (
			dataset VARCHAR, schema_version INTEGER, exported_at TIMESTAMPTZ, row_count BIGINT,
			first_date DATE, last_date DATE, time_zone VARCHAR, units VARCHAR)`); err != nil {
			return err
		}
		for _, table := range tables {
			//nolint:gosec // Generated catalog and compiled projection. The site ID is bound.
			query := fmt.Sprintf("CREATE TABLE %s.%s AS SELECT site_id, %s FROM %s WHERE site_id = ?", catalog, table, columns[table], table)
			if _, err := tx.ExecContext(ctx, query, siteID); err != nil {
				return fmt.Errorf("export %s: %w", table, err)
			}
			if err := describeAnalysisTable(ctx, tx, catalog, table); err != nil {
				return err
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		_, err = conn.ExecContext(ctx, "CHECKPOINT "+catalog)
		return err
	})
	if err != nil {
		return err
	}
	return verifyAnalysisFile(ctx, path, tables)
}

func describeAnalysisTable(ctx context.Context, tx *sql.Tx, catalog, table string) error {
	day := portableDate(table)
	zone, units := "UTC", "rows"
	switch table {
	case "goals", "funnels":
		day = "created_at"
	case "web_vitals":
		units = "milliseconds except CLS (unitless)"
	case "page_visible_time":
		units = "visible_ms in milliseconds"
	case "ai_fetches":
		units = "response_ms in milliseconds, bytes_served in bytes"
	case "hits":
		units = "screen and viewport dimensions in pixels"
	case "imported_ga4_views_daily":
		zone, units = "GA4 property local date", "views"
	case "imported_traffic_daily", "imported_dimension_daily":
		units = "counts, visit_duration in seconds"
	}
	if day == "" {
		day = "NULL"
	}
	//nolint:gosec // Identifiers and date expressions come from compiled dataset definitions.
	query := fmt.Sprintf(`INSERT INTO %[1]s.data_dictionary
		SELECT ?, 1, current_timestamp, count(*), min(%[3]s)::DATE, max(%[3]s)::DATE, ?, ?
		FROM %[1]s.%[2]s`, catalog, table, day)
	_, err := tx.ExecContext(ctx, query, table, zone, units)
	return err
}

func verifyAnalysisFile(ctx context.Context, path string, tables []string) error {
	if _, err := os.Stat(path + ".wal"); !errors.Is(err, os.ErrNotExist) {
		return errors.New("offline export requires a write-ahead log")
	}
	// Open through a separate reader so no live catalog or WAL can supply rows.
	reader, err := sql.Open("duckdb", path+"?access_mode=read_only")
	if err != nil {
		return err
	}
	defer reader.Close()
	for _, table := range tables {
		var ok bool
		//nolint:gosec // Table names come exclusively from PortableAnalyticsColumns.
		query := "SELECT row_count = (SELECT count(*) FROM " + table + ") FROM data_dictionary WHERE dataset = ?"
		if err := reader.QueryRowContext(ctx, query, table).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("offline row count mismatch for %s", table)
		}
	}
	return nil
}
