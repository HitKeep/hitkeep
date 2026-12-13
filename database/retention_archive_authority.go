package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
)

type retentionArchive struct {
	index   int
	path    string
	columns []string
	sources []string
}

// Inspect the complete input before writing. Files can overlap after a change
// of retention, a remap, or a successful COPY followed by a failed commit.
// Only small day summaries and GA4 daily counts persist across files.
func planRetentionArchives(ctx context.Context, conn *sql.Conn, control *Store, tenantID uuid.UUID, files []string) ([]retentionArchive, error) {
	if _, err := conn.ExecContext(ctx, `
		CREATE TEMP TABLE archive_gsc_publications (
			site_id UUID, scope VARCHAR, property_uri VARCHAR, mapping_revision UUID,
			generation UUID, date DATE, published_at TIMESTAMPTZ, fingerprint UBIGINT
		);
		CREATE TEMP TABLE archive_gsc_grants (site_id UUID, property_uri VARCHAR, mapping_revision UUID);
		CREATE TEMP TABLE archive_web_days (
			file_index INTEGER, site_id UUID, property_uri VARCHAR, data_state VARCHAR, date DATE,
			mapping_revision UUID, replaced_at TIMESTAMPTZ, web_fact_count BIGINT, fingerprint UBIGINT, valid BOOLEAN
		);
		CREATE TEMP TABLE archive_ga4_rows (file_index INTEGER, site_id UUID, import_id UUID, date DATE, views BIGINT);
		CREATE TEMP TABLE archive_ga4_jobs (
			site_id UUID, import_id UUID, first_day DATE, last_day DATE, finished_at TIMESTAMPTZ, completed BOOLEAN
		)
	`); err != nil {
		return nil, err
	}
	archives := make([]retentionArchive, len(files))
	var hasGA4, hasGSC, hasWeb bool
	for i, file := range files {
		a := retentionArchive{index: i, path: file}
		if err := a.inspect(ctx, conn); err != nil {
			return nil, fmt.Errorf("inspect %s: %w", file, err)
		}
		archives[i] = a
		hasGA4 = hasGA4 || slices.Contains(a.sources, ga4ArchiveSource)
		hasGSC = hasGSC || slices.Contains(a.sources, "search_console_v2")
		hasWeb = hasWeb || slices.Contains(a.sources, webCheckpointSource)
	}
	if control != nil && (hasGSC || hasGA4 || hasWeb) {
		if err := loadArchiveAuthority(ctx, conn, control, tenantID); err != nil {
			return nil, err
		}
	}
	if hasWeb {
		if err := selectArchiveWebDays(ctx, conn); err != nil {
			return nil, fmt.Errorf("select Search Console Web days: %w", err)
		}
	}
	if hasGSC {
		if err := selectArchivePublications(ctx, conn); err != nil {
			return nil, fmt.Errorf("select Search Console publications: %w", err)
		}
	}
	if hasGA4 {
		if err := selectGA4ArchiveDays(ctx, conn); err != nil {
			return nil, fmt.Errorf("select GA4 history: %w", err)
		}
	}
	return archives, nil
}

func (a *retentionArchive) inspect(ctx context.Context, conn *sql.Conn) error {
	var err error
	a.columns, err = describeParquetColumns(ctx, conn, a.path)
	if err != nil {
		return err
	}
	if !slices.Contains(a.columns, "_source") {
		return errors.New("file has no _source column; not a retention archive export")
	}
	a.sources, err = listArchiveSources(ctx, conn, a.path)
	if err != nil {
		return err
	}
	if slices.Contains(a.sources, webCheckpointSource) {
		if err := collectArchiveWebDays(ctx, conn, *a); err != nil {
			return fmt.Errorf("inspect Search Console Web archive: %w", err)
		}
	}
	if slices.Contains(a.sources, "search_console_v2") && slices.Contains(a.columns, "mapping_revision") && slices.Contains(a.columns, "generation") {
		if err := collectArchivePublications(ctx, conn, a.path); err != nil {
			return fmt.Errorf("inspect Search Console archive: %w", err)
		}
	}
	if slices.Contains(a.sources, ga4ArchiveSource) {
		if _, err := conn.ExecContext(ctx, `
			INSERT INTO archive_ga4_rows
			SELECT ?, site_id, import_id, date,
				CASE WHEN typeof(site_id) = 'UUID' AND typeof(import_id) = 'UUID'
					AND typeof(date) = 'DATE' AND typeof(views) = 'BIGINT' THEN views END
			FROM read_parquet(?) WHERE _source = ?
		`, a.index, a.path, ga4ArchiveSource); err != nil {
			return fmt.Errorf("inspect GA4 archive: %w", err)
		}
	}
	return nil
}

// Copy only the authorization fields for sites in both the input and the
// tenant mirror. A stale mirror alone never establishes current ownership.
func loadArchiveAuthority(ctx context.Context, conn *sql.Conn, control *Store, tenantID uuid.UUID) error {
	rows, err := conn.QueryContext(ctx, `
		SELECT site_id, min(ga4_day), max(ga4_day)
		FROM (
			SELECT site_id, NULL::DATE AS ga4_day FROM archive_gsc_publications
			UNION ALL SELECT site_id, NULL::DATE FROM archive_web_days
			UNION ALL SELECT site_id, date FROM archive_ga4_rows
		) candidates SEMI JOIN sites s ON candidates.site_id = s.id
		GROUP BY site_id
	`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type bounds struct{ first, last sql.NullTime }
	sites := make(map[uuid.UUID]bounds)
	for rows.Next() {
		var id uuid.UUID
		var ga4 bounds
		if err := rows.Scan(&id, &ga4.first, &ga4.last); err != nil {
			return err
		}
		sites[id] = ga4
	}
	if err := rows.Err(); err != nil || len(sites) == 0 {
		return err
	}

	tx, err := control.DB().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for siteID, ga4 := range sites {
		var property string
		var revision uuid.UUID
		err := tx.QueryRowContext(ctx, `
			SELECT coalesce(m.property_uri, ''), coalesce(m.revision, ?::UUID)
			FROM site_tenants st JOIN sites s ON s.id = st.site_id
			JOIN tenants t ON t.id = st.tenant_id
			LEFT JOIN google_search_console_site_mappings m ON m.site_id = st.site_id AND m.team_id = st.tenant_id
			WHERE st.site_id = ? AND st.tenant_id = ?
				AND NOT EXISTS (SELECT 1 FROM tenant_archives a WHERE a.tenant_id = st.tenant_id)
		`, uuid.Nil, siteID, tenantID).Scan(&property, &revision)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return fmt.Errorf("check archive site owner: %w", err)
		}
		if property != "" && revision != uuid.Nil {
			if _, err := conn.ExecContext(ctx, "INSERT INTO archive_gsc_grants VALUES (?, ?, ?)", siteID, property, revision); err != nil {
				return err
			}
		}
		if ga4.first.Valid && ga4.last.Valid {
			if err := loadGA4ArchiveJobs(ctx, conn, tx, siteID, ga4.first.Time, ga4.last.Time); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
