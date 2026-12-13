package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// Compare whole publications, including empty cells. The order-independent
// fingerprint distinguishes conflicting copies of a generation on a given day.
// Individual files still have to pass full structural validation before use.
func collectArchivePublications(ctx context.Context, conn *sql.Conn, file string) error {
	_, err := conn.ExecContext(ctx, `
		INSERT INTO archive_gsc_publications
		SELECT site_id, scope, property_uri, mapping_revision, generation, date, published_at,
			bit_xor(hash(dataset, aggregation_type, row_count, truncated, imported_at,
				query, page, country, device, appearance, clicks, impressions, position))
		FROM read_parquet(?) WHERE _source = 'search_console_v2' GROUP BY ALL
	`, file)
	return err
}

func selectArchivePublications(ctx context.Context, conn *sql.Conn) error {
	// Filter to the current grant before ranking. Ambiguous latest publications
	// leave a gap instead of allowing file order to pick a winner.
	_, err := conn.ExecContext(ctx, `
		CREATE TEMP TABLE archive_gsc_selected AS
		WITH current_grant AS (
			SELECT DISTINCT p.* FROM archive_gsc_publications p
			SEMI JOIN archive_gsc_grants USING (site_id, property_uri, mapping_revision)
		), latest AS (
			SELECT * FROM current_grant
			QUALIFY published_at = max(published_at) OVER (PARTITION BY site_id, scope, date)
		)
		SELECT * FROM latest
		QUALIFY count(*) OVER (PARTITION BY site_id, scope, date) = 1
			AND count(DISTINCT (site_id, scope, property_uri, mapping_revision, published_at)) OVER (PARTITION BY generation) = 1
			AND max(date) OVER (PARTITION BY generation) - min(date) OVER (PARTITION BY generation) <= 89
	`)
	return err
}

// Never synthesize an import, resume a generation or call the publication path.
func importSearchConsoleV2Archive(ctx context.Context, tx *sql.Tx, file string, columns []string, summary *RetentionArchiveImportSummary) error {
	const source = "search_console_v2"
	if !slices.Contains(columns, "mapping_revision") || !slices.Contains(columns, "generation") {
		// Early projections have no grant identity. Keep the other sources
		// recoverable and surface these rows in the offline command's summary.
		var skipped int64
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM read_parquet(?) WHERE _source = ?", file, source).Scan(&skipped); err != nil {
			return err
		}
		summary.Imported[source] = 0
		summary.Skipped[source] = skipped
		return nil
	}
	if slices.ContainsFunc(columns, func(name string) bool { return strings.EqualFold(name, "retired_at") }) {
		return errors.New("unexpected retirement state in Search Console projection")
	}

	// Materialize only the projection, once. Both inserts must use precisely
	// the rows that passed validation, including NULLs on empty results.
	// #nosec G201 -- only the escaped local archive path is interpolated.
	projection := fmt.Sprintf(`
		CREATE TEMP TABLE archive_gsc_rows AS
		SELECT site_id, scope, property_uri, mapping_revision, generation, date, dataset,
			aggregation_type, row_count, truncated, imported_at, published_at,
			query, page, country, device, appearance, clicks, impressions, position
		FROM read_parquet('%s') WHERE _source = 'search_console_v2'
	`, escapeSQLString(file))
	if _, err := tx.ExecContext(ctx, projection); err != nil {
		return err
	}
	if err := validateSearchConsoleV2Archive(ctx, tx); err != nil {
		return err
	}

	// A publication replaces whole days within a scope. Never fill around a newer
	// publication (including an empty result), reuse pending work, revive
	// retired cells, or attach orphan facts to a restored checkpoint. Other
	// dates of the same publication may already exist after a partial prune.
	if _, err := tx.ExecContext(ctx, `
		CREATE TEMP TABLE archive_gsc_days AS
		SELECT DISTINCT a.site_id, a.scope, a.generation, a.date
		FROM archive_gsc_cells a
		SEMI JOIN archive_gsc_selected USING (site_id, scope, property_uri, mapping_revision, generation, date, published_at)
		ANTI JOIN search_console_v2_imports i ON i.generation = a.generation
		ANTI JOIN search_console_v2_cells m ON m.mapping_revision = a.mapping_revision
			AND (m.site_id <> a.site_id OR m.property_uri <> a.property_uri)
		ANTI JOIN search_console_v2_cells live ON live.site_id = a.site_id AND live.scope = a.scope
			AND live.date = a.date AND live.published_at IS NOT NULL AND live.retired_at IS NULL
		ANTI JOIN search_console_v2_cells c ON c.generation = a.generation
			AND (c.date = a.date OR c.site_id <> a.site_id OR c.scope <> a.scope
				OR c.property_uri <> a.property_uri OR c.mapping_revision <> a.mapping_revision
				OR c.published_at IS DISTINCT FROM a.published_at OR abs(c.date - a.date) > 89)
		ANTI JOIN (
			SELECT site_id, scope, generation, date FROM search_console_v2_facts
			SEMI JOIN archive_gsc_cells USING (site_id, scope, generation, date)
		) f USING (site_id, scope, generation, date)
	`); err != nil {
		return err
	}

	var imported, skipped int64
	if err := tx.QueryRowContext(ctx, `
		SELECT coalesce(sum(archive_rows) FILTER (WHERE d.generation IS NOT NULL), 0)::BIGINT,
			coalesce(sum(archive_rows) FILTER (WHERE d.generation IS NULL), 0)::BIGINT
		FROM archive_gsc_cells LEFT JOIN archive_gsc_days d USING (site_id, scope, generation, date)
	`).Scan(&imported, &skipped); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO search_console_v2_cells BY NAME
		SELECT site_id, scope, property_uri, mapping_revision, generation, date, dataset,
			aggregation_type, row_count, truncated, imported_at, published_at
		FROM archive_gsc_cells SEMI JOIN archive_gsc_days USING (site_id, scope, generation, date)
	`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO search_console_v2_facts BY NAME
		SELECT site_id, scope, generation, date, dataset, query, page, country, device,
			appearance, clicks, impressions, position
		FROM archive_gsc_rows SEMI JOIN archive_gsc_days USING (site_id, scope, generation, date)
		WHERE row_count > 0
	`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DROP TABLE archive_gsc_days; DROP TABLE archive_gsc_cells; DROP TABLE archive_gsc_rows"); err != nil {
		return err
	}
	summary.Imported[source] = imported
	summary.Skipped[source] = skipped
	return nil
}

// Keep high-cardinality facts in DuckDB. Group by every metadata field so
// inconsistent copies of a checkpoint cannot be folded into a valid cell.
func validateSearchConsoleV2Archive(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `
		CREATE TEMP TABLE archive_gsc_cells AS
		SELECT site_id, scope, property_uri, mapping_revision, generation, date, dataset,
			aggregation_type, row_count, truncated, imported_at, published_at,
			count(*) AS archive_rows,
			count(DISTINCT (query, page, country, device, appearance)) AS dimension_keys,
			bool_and((CASE WHEN row_count = 0 THEN
				query IS NULL AND page IS NULL AND country IS NULL AND device IS NULL
				AND appearance IS NULL AND clicks IS NULL AND impressions IS NULL AND position IS NULL
			ELSE
				(query <> '') = (dataset IN ('queries', 'detail'))
				AND (page <> '') = (dataset IN ('pages', 'detail'))
				AND (country <> '') = (dataset IN ('countries', 'audience', 'detail'))
				AND (device <> '') = (dataset IN ('devices', 'audience', 'detail'))
				AND (appearance <> '') = (dataset = 'appearance')
				AND (scope <> 'generativeAi' OR dataset <> 'audience' OR
					(regexp_full_match(country, '[A-Z]{3}') AND device IN ('DESKTOP', 'MOBILE', 'TABLET')))
				AND clicks >= 0 AND impressions >= 0
				AND (position IS NULL OR (scope = 'overall' AND isfinite(position) AND position >= 0))
			END) IS TRUE) AS valid_facts
		FROM archive_gsc_rows GROUP BY ALL
	`); err != nil {
		return err
	}

	// Prevent lossy casts (including two textual IDs collapsing to one UUID).
	// All datasets from one publication must travel together on each date.
	// A two-cell development AI archive is indistinguishable from a lost
	// audience checkpoint. Reject both rather than manufacture empty days.
	// A generation may span multiple dates, possibly split across archives.
	var invalid bool
	err := tx.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM archive_gsc_rows WHERE
				typeof(site_id) <> 'UUID' OR typeof(mapping_revision) <> 'UUID' OR typeof(generation) <> 'UUID'
				OR typeof(scope) <> 'VARCHAR' OR typeof(property_uri) <> 'VARCHAR' OR typeof(dataset) <> 'VARCHAR'
				OR typeof(aggregation_type) <> 'VARCHAR' OR typeof(query) <> 'VARCHAR' OR typeof(page) <> 'VARCHAR'
				OR typeof(country) <> 'VARCHAR' OR typeof(device) <> 'VARCHAR' OR typeof(appearance) <> 'VARCHAR'
				OR typeof(date) <> 'DATE' OR typeof(row_count) <> 'INTEGER' OR typeof(truncated) <> 'BOOLEAN'
				OR typeof(clicks) <> 'BIGINT' OR typeof(impressions) <> 'BIGINT' OR typeof(position) <> 'DOUBLE'
				OR typeof(imported_at) <> 'TIMESTAMP WITH TIME ZONE' OR typeof(published_at) <> 'TIMESTAMP WITH TIME ZONE'
		) OR EXISTS (
			SELECT 1 FROM archive_gsc_cells WHERE (
				site_id <> $1 AND mapping_revision <> $1 AND generation <> $1
				AND property_uri <> '' AND trim(property_uri) = property_uri
				AND isfinite(date) AND date > DATE '0001-01-01'
				AND isfinite(imported_at) AND isfinite(published_at)
				AND ((scope = 'overall' AND list_contains($2::VARCHAR[], dataset))
					OR (scope = 'generativeAi' AND date >= DATE '2026-05-18' AND list_contains($3::VARCHAR[], dataset)))
				AND row_count BETWEEN 0 AND $4 AND truncated = (row_count = $4)
				AND ((aggregation_type = '' AND row_count = 0)
					OR (aggregation_type = 'byProperty' AND dataset NOT IN ('pages', 'detail'))
					OR (aggregation_type = 'byPage' AND dataset <> 'property'
						AND (scope <> 'generativeAi' OR dataset = 'pages')))
				AND valid_facts AND archive_rows = greatest(1, row_count)
				AND dimension_keys = archive_rows
			) IS NOT TRUE
		) OR EXISTS (
			SELECT 1 FROM archive_gsc_cells GROUP BY site_id, scope, date
			HAVING count(DISTINCT generation) <> 1 OR count(DISTINCT dataset) <> count(*)
				OR count(*) <> CASE WHEN scope = 'overall' THEN len($2::VARCHAR[]) ELSE len($3::VARCHAR[]) END
		) OR EXISTS (
			SELECT 1 FROM archive_gsc_cells GROUP BY generation
			HAVING count(DISTINCT (site_id, scope, property_uri, mapping_revision, published_at)) <> 1
				OR max(date) - min(date) > 89
		) OR EXISTS (
			SELECT 1 FROM archive_gsc_cells GROUP BY mapping_revision
			HAVING count(DISTINCT (site_id, property_uri)) <> 1
		)
	`, uuid.Nil, SearchConsoleV2Datasets(SearchConsoleScopeOverall), SearchConsoleV2Datasets(SearchConsoleScopeGenerativeAI), SearchConsoleV2RowLimit).Scan(&invalid)
	if err != nil {
		return err
	}
	if invalid {
		return errors.New("invalid or incomplete Search Console publication")
	}
	return nil
}
