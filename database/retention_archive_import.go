package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/google/uuid"
)

// RetentionArchiveImportSummary reports what an archive import inserted per
// source and how many rows it skipped. For search_console_v2 one projected
// row represents a fact or a successful empty cell. Monthly snapshots count
// as skipped until reconciliation inserts a new key. The summary includes
// committed work even when unresolved monthly conflicts return an error.
type RetentionArchiveImportSummary struct {
	Files    int
	Imported map[string]int64
	Skipped  map[string]int64
}

// DiscoverLocalRetentionArchives returns the retention parquet exports for
// one tenant under a local archive path. It covers both layouts the
// retention worker has written locally: the flat default-tenant layout at
// the archive root and the nested tenants/<id>/sites/<id> layout.
func DiscoverLocalRetentionArchives(archivePath string, tenantID uuid.UUID, includeFlat bool) ([]string, error) {
	nested, err := filepath.Glob(filepath.Join(archivePath, "tenants", tenantID.String(), "sites", "*", "site_*.parquet"))
	if err != nil {
		return nil, fmt.Errorf("discover nested retention archives: %w", err)
	}
	files := nested
	if includeFlat {
		flat, err := filepath.Glob(filepath.Join(archivePath, "site_*.parquet"))
		if err != nil {
			return nil, fmt.Errorf("discover flat retention archives: %w", err)
		}
		files = append(files, flat...)
	}
	sort.Strings(files)
	return files, nil
}

// ImportRetentionArchives inserts retention archive parquet exports back
// into an existing tenant database file. Imports are idempotent: rows that
// already exist are not duplicated, and rows whose parent row (for example a
// deleted site or goal) no longer exists are skipped instead of violating
// foreign keys. Without control metadata GA4 and Search Console are
// counted as skipped. HitKeep must be stopped during recovery.
func ImportRetentionArchives(ctx context.Context, tenantPath string, files []string, opts ...StoreOption) (RetentionArchiveImportSummary, error) {
	return importRetentionArchives(ctx, nil, uuid.Nil, tenantPath, files, opts...)
}

// ImportTenantRetentionArchives uses the offline control store to authorize
// completed GA4 jobs and current Search Console mappings for one tenant.
func (s *Store) ImportTenantRetentionArchives(ctx context.Context, tenantID uuid.UUID, tenantPath string, files []string, opts ...StoreOption) (RetentionArchiveImportSummary, error) {
	if s == nil || s.DB() == nil || tenantID == uuid.Nil {
		return RetentionArchiveImportSummary{}, errors.New("archive recovery requires a control database and tenant")
	}
	return importRetentionArchives(ctx, s, tenantID, tenantPath, files, opts...)
}

func importRetentionArchives(ctx context.Context, control *Store, tenantID uuid.UUID, tenantPath string, files []string, opts ...StoreOption) (RetentionArchiveImportSummary, error) {
	summary := RetentionArchiveImportSummary{Imported: map[string]int64{}, Skipped: map[string]int64{}}
	if len(files) == 0 {
		return summary, errors.New("no retention archive files to import")
	}
	if _, err := os.Stat(tenantPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return summary, fmt.Errorf("tenant database %s does not exist; restore it or run 'hitkeep recover rebuild-default-tenant' first", tenantPath)
		}
		return summary, fmt.Errorf("stat tenant database %s: %w", tenantPath, err)
	}

	store := NewStore(tenantPath, opts...)
	if err := store.Connect(); err != nil {
		return summary, fmt.Errorf("open tenant database for archive import: %w", err)
	}
	defer store.Close()
	if err := store.migrateTenant(ctx, migrationRunOptions{guarded: true}); err != nil {
		return summary, fmt.Errorf("prepare tenant schema for archive import: %w", err)
	}
	db := store.DB()
	var catalog string
	if err := db.QueryRowContext(ctx, "SELECT current_database()").Scan(&catalog); err != nil {
		return summary, fmt.Errorf("resolve tenant catalog for archive import: %w", err)
	}
	tables, err := listCatalogTables(ctx, db, catalog)
	if err != nil {
		return summary, err
	}
	edges, err := listCatalogFKEdges(ctx, db, catalog)
	if err != nil {
		return summary, err
	}

	// Keep the batch's decisions on one connection, outside the permanent
	// tenant schema. Ordinary sources retain their per-file transactions.
	conn, err := db.Conn(ctx)
	if err != nil {
		return summary, err
	}
	defer conn.Close()
	archives, err := planRetentionArchives(ctx, conn, control, tenantID, files)
	if err != nil {
		return summary, fmt.Errorf("plan retention archive recovery: %w", err)
	}
	for _, archive := range archives {
		if err := importRetentionArchiveFile(ctx, conn, catalog, archive, tables, edges, &summary); err != nil {
			if summary.hasPendingMonths() {
				return summary, fmt.Errorf("earlier archive files committed with monthly rollups pending. Retry the full archive set after fixing %s: %w", archive.path, err)
			}
			return summary, fmt.Errorf("import retention archive %s: %w", archive.path, err)
		}
		summary.Files++
	}
	conflicts, err := restoreArchiveMonths(ctx, conn, &summary)
	if err != nil {
		return summary, fmt.Errorf("archive files committed but monthly rollup recovery failed, retry the full batch: %w", err)
	}
	if _, err := conn.ExecContext(ctx, "CHECKPOINT;"); err != nil {
		return summary, fmt.Errorf("checkpoint tenant database after archive import: %w", err)
	}
	if len(conflicts) > 0 {
		return summary, fmt.Errorf("partial archive recovery committed all recoverable data. Unresolved monthly rollup conflicts left gaps (%s). "+
			"Supply missing facts or reconcile conflicting copies, then safely retry the full archive set", strings.Join(conflicts, ", "))
	}
	return summary, nil
}

func importRetentionArchiveFile(ctx context.Context, conn *sql.Conn, catalog string, archive retentionArchive, catalogTables []string, edges []fkEdge, summary *RetentionArchiveImportSummary) error {
	file, parquetColumns, sources := archive.path, archive.columns, archive.sources
	members := make(map[string]struct{}, len(sources))
	for _, source := range sources {
		// Physical tables can contain unpublished imports or detached facts.
		// Only the joined recovery projection may restore Search Console v2.
		if strings.HasPrefix(source, "search_console_v2_") {
			return errors.New("unexpected internal Search Console archive source")
		}
		if source == "search_console_v2" || source == ga4ArchiveSource || source == webFactSource || source == webCheckpointSource {
			continue
		}
		if slices.Contains(catalogTables, source) {
			members[source] = struct{}{}
		}
	}
	// Visible time depends on the site's archived pageview, whose page ID
	// is not a physical foreign key.
	ordered, err := orderChildrenFirst(members, append(slices.Clone(edges), fkEdge{
		table: "page_visible_time", referencedTable: "hits",
	}))
	if err != nil {
		return err
	}
	// orderChildrenFirst returns children before parents; import parents first.
	slices.Reverse(ordered)

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	pending := RetentionArchiveImportSummary{Imported: map[string]int64{}, Skipped: map[string]int64{}}
	for _, table := range ordered {
		columns, err := listCatalogColumnTypes(ctx, tx, catalog, table)
		if err != nil {
			return err
		}
		if err := importArchiveTable(ctx, tx, file, table, columns, parquetColumns, edges, &pending); err != nil {
			return fmt.Errorf("import table %s: %w", table, err)
		}
	}
	if slices.Contains(sources, webFactSource) || slices.Contains(sources, webCheckpointSource) {
		if err := importArchiveWebDays(ctx, tx, archive, &pending); err != nil {
			return fmt.Errorf("import Search Console Web archive: %w", err)
		}
	}
	if slices.Contains(sources, "search_console_v2") {
		if err := importSearchConsoleV2Archive(ctx, tx, file, parquetColumns, &pending); err != nil {
			return fmt.Errorf("import Search Console archive: %w", err)
		}
	}
	if slices.Contains(sources, ga4ArchiveSource) {
		if err := importGA4Archive(ctx, tx, archive.index, &pending); err != nil {
			return fmt.Errorf("import GA4 archive: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for source, imported := range pending.Imported {
		summary.Imported[source] += imported
		summary.Skipped[source] += pending.Skipped[source]
	}
	return nil
}

func importArchiveTable(ctx context.Context, tx *sql.Tx, file, table string, columns []catalogColumnType, parquetColumns []string, edges []fkEdge, summary *RetentionArchiveImportSummary) error {
	types := make(map[string]string, len(columns))
	copyColumns := make([]catalogColumnType, 0, len(columns))
	for _, column := range columns {
		types[column.Name] = column.DataType
		if slices.Contains(parquetColumns, column.Name) {
			copyColumns = append(copyColumns, column)
		}
	}
	if len(copyColumns) == 0 || types["site_id"] == "" || !slices.Contains(parquetColumns, "site_id") {
		return errors.New("archive and tenant schema share no site-scoped columns")
	}

	targetSelects := make([]string, len(copyColumns))
	names := make([]string, len(copyColumns))
	selects := make([]string, len(copyColumns))
	for i, column := range copyColumns {
		quoted := quoteDuckDBIdentifier(column.Name)
		names[i] = quoted
		targetSelects[i] = quoted
		selects[i] = fmt.Sprintf("CAST(src.%s AS %s) AS %s", quoted, column.DataType, quoted)
		// Compare nullable derived fields in their restored form on both sides of EXCEPT ALL.
		if table == "hits" && (column.Name == "device_type" || column.Name == "browser") {
			input := func(name string) string {
				if slices.Contains(parquetColumns, name) {
					return "src." + name
				}
				return "NULL"
			}
			fallback := "hk_browser(" + input("user_agent") + ")"
			target := "hk_browser(user_agent)"
			if column.Name == "device_type" {
				fallback = "hk_device(" + input("user_agent") + ", " + input("viewport_width") + ")"
				target = "hk_device(user_agent, viewport_width)"
			}
			selects[i] = "COALESCE(CAST(src." + quoted + " AS VARCHAR), " + fallback + ")"
			targetSelects[i] = "COALESCE(" + quoted + ", " + target + ")"
		}
	}

	// Guard every foreign key whose column travels with the archive so rows
	// pointing at deleted parents are skipped instead of failing the import.
	guards := []string{fmt.Sprintf("src._source = '%s'", table)}
	for _, edge := range edges {
		if edge.table != table || edge.referencedTable == table {
			continue
		}
		columnType, ok := types[edge.column]
		if !ok || !slices.Contains(parquetColumns, edge.column) {
			continue
		}
		// #nosec G201 -- identifiers come from validated catalog metadata.
		guards = append(guards, fmt.Sprintf(
			"(src.%s IS NULL OR EXISTS (SELECT 1 FROM %s parent WHERE parent.%s = CAST(src.%s AS %s)))",
			quoteDuckDBIdentifier(edge.column),
			quoteDuckDBIdentifier(edge.referencedTable),
			quoteDuckDBIdentifier(edge.referencedColumn),
			quoteDuckDBIdentifier(edge.column),
			columnType,
		))
	}
	// Rows for sites this tenant no longer owns are always out of scope,
	// with or without a declared foreign key.
	guards = append(guards, fmt.Sprintf(
		"EXISTS (SELECT 1 FROM sites scope WHERE scope.id = CAST(src.site_id AS %s))", types["site_id"],
	))

	var total int64
	// #nosec G201 -- the table literal comes from the tenant catalog and the path is escaped.
	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM read_parquet('%s') src WHERE src._source = '%s'", escapeSQLString(file), table)
	if err := tx.QueryRowContext(ctx, countQuery).Scan(&total); err != nil {
		return err
	}
	if total == 0 {
		return nil
	}

	if isArchiveMonthlyRollup(table) {
		// A later file can contain different totals for the same key. Keep
		// all scoped candidates until the raw inputs have finished importing.
		// #nosec G201 -- fixed monthly tables, validated columns and escaped file path.
		stage := fmt.Sprintf(`
			CREATE TEMP TABLE IF NOT EXISTS archive_%[1]s AS SELECT * FROM %[1]s LIMIT 0;
			INSERT INTO archive_%[1]s (%[2]s)
			SELECT %[3]s FROM read_parquet('%[4]s') src WHERE %[5]s
		`, table, strings.Join(names, ", "), strings.Join(selects, ", "), escapeSQLString(file), strings.Join(guards, " AND "))
		if _, err := tx.ExecContext(ctx, stage); err != nil {
			return err
		}
		summary.Imported[table] = 0
		summary.Skipped[table] = total
		return nil
	}

	var conflictClause string
	if table == "page_visible_time" {
		guards = append(guards, "EXISTS (SELECT 1 FROM hits h WHERE h.site_id = CAST(src.site_id AS UUID) AND h.page_id = CAST(src.page_id AS UUID))")
		conflictClause = `
			ON CONFLICT (site_id, page_id) DO UPDATE SET visible_ms = excluded.visible_ms
			WHERE excluded.visible_ms > page_visible_time.visible_ms
		`
	}
	columnList := strings.Join(names, ", ")
	// Bound the right side of EXCEPT ALL to keys present in this source.
	// A semi join keeps duplicate keys from multiplying target rows.
	keys, match := archiveComparisonKeys(types, parquetColumns)
	// #nosec G201 -- the table and types come from the catalog and the path is escaped.
	targetScope := fmt.Sprintf("(SELECT DISTINCT %s FROM read_parquet('%s') WHERE _source = '%s') k", keys, escapeSQLString(file), table)
	// EXCEPT ALL keeps the import idempotent without assuming primary keys.
	// #nosec G201 -- identifiers come from validated catalog metadata and the path is escaped.
	insertQuery := fmt.Sprintf(`
		INSERT INTO %s (%s)
		SELECT * FROM (
			SELECT %s FROM read_parquet('%s') src WHERE %s
			EXCEPT ALL
			SELECT %s FROM %s dst SEMI JOIN %s ON %s
		) %s`,
		quoteDuckDBIdentifier(table), columnList,
		strings.Join(selects, ", "), escapeSQLString(file), strings.Join(guards, " AND "),
		strings.Join(targetSelects, ", "), quoteDuckDBIdentifier(table), targetScope, match, conflictClause,
	)
	result, err := tx.ExecContext(ctx, insertQuery)
	if err != nil {
		return err
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if table == "hits" {
		// #nosec G201 -- same catalog-validated keys as the insert.
		classify := fmt.Sprintf(`UPDATE hits AS dst SET
            device_type = COALESCE(device_type, hk_device(user_agent, viewport_width)),
            browser = COALESCE(browser, hk_browser(user_agent))
            FROM %s WHERE (device_type IS NULL OR browser IS NULL) AND %s`, targetScope, match)
		if _, err := tx.ExecContext(ctx, classify); err != nil {
			return err
		}
	}
	summary.Imported[table] += inserted
	summary.Skipped[table] += total - inserted
	return nil
}

type catalogColumnType struct {
	Name     string
	DataType string
}

// Match a site's archived slice on one additional key when both versions
// of the table have it. Older files may only share the site identifier.
func archiveComparisonKeys(types map[string]string, parquetColumns []string) (string, string) {
	const site = "CAST(site_id AS UUID) AS site_id"
	const match = "dst.site_id = k.site_id"
	for _, key := range []string{"date", "bucket", "timestamp", "page_id"} {
		if types[key] != "" && slices.Contains(parquetColumns, key) {
			return site + ", CAST(" + key + " AS " + types[key] + ") AS value_key",
				match + " AND dst." + key + " IS NOT DISTINCT FROM k.value_key"
		}
	}
	return site, match
}

func listCatalogColumnTypes(ctx context.Context, db sqlQueryContext, catalog, table string) ([]catalogColumnType, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT column_name, data_type FROM duckdb_columns()
		WHERE database_name = ? AND table_name = ?
		ORDER BY column_index
	`, catalog, table)
	if err != nil {
		return nil, fmt.Errorf("list column types of %s.%s: %w", catalog, table, err)
	}
	defer rows.Close()
	var columns []catalogColumnType
	for rows.Next() {
		var column catalogColumnType
		if err := rows.Scan(&column.Name, &column.DataType); err != nil {
			return nil, fmt.Errorf("scan column type of %s.%s: %w", catalog, table, err)
		}
		if !isSafeIdentifier(column.Name) {
			return nil, fmt.Errorf("unsafe column name %q in %s.%s", column.Name, catalog, table)
		}
		columns = append(columns, column)
	}
	return columns, rows.Err()
}

func describeParquetColumns(ctx context.Context, db sqlQueryContext, file string) ([]string, error) {
	rows, err := db.QueryContext(ctx, fmt.Sprintf("SELECT column_name FROM (DESCRIBE SELECT * FROM read_parquet('%s'))", escapeSQLString(file)))
	if err != nil {
		return nil, fmt.Errorf("describe archive columns: %w", err)
	}
	defer rows.Close()
	var columns []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		columns = append(columns, name)
	}
	return columns, rows.Err()
}

func listArchiveSources(ctx context.Context, db sqlQueryContext, file string) ([]string, error) {
	rows, err := db.QueryContext(ctx, fmt.Sprintf("SELECT DISTINCT _source FROM read_parquet('%s') ORDER BY _source", escapeSQLString(file)))
	if err != nil {
		return nil, fmt.Errorf("list archive source tables: %w", err)
	}
	defer rows.Close()
	var sources []string
	for rows.Next() {
		var source string
		if err := rows.Scan(&source); err != nil {
			return nil, err
		}
		sources = append(sources, source)
	}
	return sources, rows.Err()
}
