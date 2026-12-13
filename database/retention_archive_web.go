package database

import (
	"context"
	"database/sql"
	"errors"
	"slices"
)

const (
	webFactSource       = "search_console_facts"
	webCheckpointSource = "search_console_totals_days"
)

// A Web replacement is one checkpoint and all matching facts in the same
// file. Keep the expected count even for incomplete copies so a damaged
// newer replacement cannot silently fall back to an older day.
func collectArchiveWebDays(ctx context.Context, conn *sql.Conn, archive retentionArchive) error {
	for _, name := range []string{"mapping_revision", "replaced_at", "web_fact_count"} {
		if !slices.Contains(archive.columns, name) {
			return nil
		}
	}
	_, err := conn.ExecContext(ctx, `
		INSERT INTO archive_web_days
		WITH checkpoints AS (
			SELECT site_id, property_uri, data_state, date, mapping_revision, replaced_at, web_fact_count,
				count(*) OVER (PARTITION BY site_id, property_uri, data_state, date) AS copies
			FROM read_parquet(?) WHERE _source = 'search_console_totals_days'
			QUALIFY mapping_revision IS NOT NULL
		), facts AS (
			SELECT site_id, property_uri, data_state, date, count(*) AS n,
				bit_xor(hash(query, page, country, device, aggregation_type, clicks, impressions, ctr, position, imported_at)) AS fingerprint,
				count(DISTINCT (query, page, country, device, aggregation_type)) = count(*)
					AND bool_and((typeof(query) = 'VARCHAR' AND typeof(page) = 'VARCHAR' AND typeof(country) = 'VARCHAR'
						AND typeof(device) = 'VARCHAR' AND typeof(aggregation_type) = 'VARCHAR'
						AND typeof(clicks) = 'BIGINT' AND typeof(impressions) = 'BIGINT'
						AND typeof(ctr) = 'DOUBLE' AND typeof(position) = 'DOUBLE'
						AND typeof(imported_at) = 'TIMESTAMP WITH TIME ZONE'
						AND query IS NOT NULL AND page IS NOT NULL AND country IS NOT NULL AND device IS NOT NULL
						AND aggregation_type IS NOT NULL AND clicks >= 0 AND impressions >= 0
						AND isfinite(ctr) AND isfinite(position) AND isfinite(imported_at)) IS TRUE) AS valid
			FROM read_parquet(?) SEMI JOIN checkpoints USING (site_id, property_uri, data_state, date)
			WHERE _source = 'search_console_facts'
			GROUP BY ALL
		)
		SELECT ?, c.site_id, c.property_uri, c.data_state, c.date, c.mapping_revision, c.replaced_at, c.web_fact_count,
			f.fingerprint, (c.copies = 1 AND c.web_fact_count = coalesce(f.n, 0) AND (f.n IS NULL OR f.valid)
				AND typeof(c.site_id) = 'UUID' AND typeof(c.mapping_revision) = 'UUID' AND typeof(c.date) = 'DATE'
				AND typeof(c.property_uri) = 'VARCHAR' AND typeof(c.data_state) = 'VARCHAR'
				AND typeof(c.replaced_at) = 'TIMESTAMP WITH TIME ZONE' AND typeof(c.web_fact_count) = 'BIGINT'
				AND isfinite(c.date) AND isfinite(c.replaced_at)
				AND c.data_state <> '' AND c.data_state = lower(trim(c.data_state))) IS TRUE
		FROM checkpoints c LEFT JOIN facts f USING (site_id, property_uri, data_state, date)
	`, archive.path, archive.path, archive.index)
	return err
}

// Rank within the original grant. Repeated copies of an identical day are
// interchangeable. A missing replacement time ranks first and fails the
// validity check, since the day cannot be ordered. Either live table wins.
func selectArchiveWebDays(ctx context.Context, conn *sql.Conn) error {
	_, err := conn.ExecContext(ctx, `
		CREATE TEMP TABLE archive_web_selected AS
		WITH latest AS (
			SELECT d.* FROM archive_web_days d
			SEMI JOIN archive_gsc_grants USING (site_id, property_uri, mapping_revision)
			QUALIFY rank() OVER (PARTITION BY site_id, property_uri, data_state, date ORDER BY replaced_at DESC NULLS FIRST) = 1
		), candidates AS (
			SELECT min(file_index) AS file_index, site_id, property_uri, data_state, date,
				mapping_revision, replaced_at, min(web_fact_count) AS web_fact_count
			FROM latest GROUP BY site_id, property_uri, data_state, date, mapping_revision, replaced_at
			HAVING bool_and(valid) AND count(DISTINCT (web_fact_count, fingerprint)) = 1
		)
		SELECT c.* FROM candidates c
		ANTI JOIN (
			SELECT site_id, property_uri, data_state, date FROM search_console_totals_days
			SEMI JOIN candidates USING (site_id, property_uri, data_state, date)
			UNION
			SELECT site_id, property_uri, data_state, date FROM search_console_facts
			SEMI JOIN candidates USING (site_id, property_uri, data_state, date)
		) live USING (site_id, property_uri, data_state, date)
	`)
	return err
}

func importArchiveWebDays(ctx context.Context, tx *sql.Tx, archive retentionArchive, summary *RetentionArchiveImportSummary) error {
	var facts, days int64
	if err := tx.QueryRowContext(ctx, `
		SELECT count(*) FILTER (WHERE _source = 'search_console_facts'),
			count(*) FILTER (WHERE _source = 'search_console_totals_days')
		FROM read_parquet(?) WHERE _source IN ('search_console_facts', 'search_console_totals_days')
	`, archive.path).Scan(&facts, &days); err != nil {
		return err
	}
	if facts > 0 {
		summary.Imported[webFactSource] = 0
		summary.Skipped[webFactSource] = facts
	}
	if days == 0 {
		// Legacy facts have neither a grant nor evidence of completeness.
		return nil
	}
	var selected, expected int64
	if err := tx.QueryRowContext(ctx, `
		SELECT count(*), coalesce(sum(web_fact_count), 0)::BIGINT FROM archive_web_selected WHERE file_index = ?
	`, archive.index).Scan(&selected, &expected); err != nil {
		return err
	}
	summary.Imported[webCheckpointSource] = selected
	summary.Skipped[webCheckpointSource] = days - selected
	if selected == 0 {
		return nil
	}
	if expected > 0 {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO search_console_facts BY NAME
			SELECT site_id, property_uri, date, query, page, country, device, clicks, impressions,
				ctr, position, aggregation_type, data_state, imported_at
			FROM read_parquet(?) SEMI JOIN (SELECT * FROM archive_web_selected WHERE file_index = ?)
				USING (site_id, property_uri, data_state, date)
			WHERE _source = 'search_console_facts'
		`, archive.path, archive.index)
		if err != nil {
			return err
		}
		inserted, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if inserted != expected {
			return errors.New("the Search Console Web archive changed during recovery")
		}
		summary.Imported[webFactSource] = inserted
		summary.Skipped[webFactSource] -= inserted
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO search_console_totals_days BY NAME
		SELECT site_id, property_uri, data_state, date, mapping_revision, replaced_at, web_fact_count
		FROM archive_web_selected WHERE file_index = ?
	`, archive.index)
	return err
}
