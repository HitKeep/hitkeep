package database

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/importables"
	json "hitkeep/jsonapi"
)

const ga4ArchiveSource = "imported_ga4_views_daily"

// Include previously completed jobs even after deletion. Their dates cannot
// fall back to an older snapshot when a replacement is removed or reset.
// Check the same window and row count required by GA4ViewsForImport.
func loadGA4ArchiveJobs(ctx context.Context, conn *sql.Conn, control *sql.Tx, siteID uuid.UUID, first, last time.Time) error {
	rows, err := control.QueryContext(ctx, `
		SELECT id, status, rows_imported, manifest::VARCHAR, finished_at
		FROM site_imports
		WHERE site_id = ? AND provider = ? AND status IN (?, ?)
			AND rows_imported BETWEEN 1 AND 31 AND manifest IS NOT NULL AND finished_at IS NOT NULL
	`, siteID, importables.ProviderGA4, ImportStatusCompleted, ImportStatusDeleted)
	if err != nil {
		return fmt.Errorf("read GA4 recovery jobs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var status, raw string
		var count int
		var finished time.Time
		if err := rows.Scan(&id, &status, &count, &raw, &finished); err != nil {
			return err
		}
		var m api.ImportManifest
		if id == uuid.Nil || json.Unmarshal([]byte(raw), &m) != nil ||
			(m.Provider != "" && m.Provider != importables.ProviderGA4) ||
			m.DateStart == nil || m.DateEnd == nil || strings.TrimSpace(m.TimeZone) == "" ||
			m.DateEnd.Before(first) || m.DateStart.After(last) ||
			!m.DateStart.Equal(m.DateStart.UTC().Truncate(24*time.Hour)) ||
			!m.DateEnd.Equal(m.DateStart.AddDate(0, 0, count-1)) {
			continue
		}
		if _, err := conn.ExecContext(ctx, `
			INSERT INTO archive_ga4_jobs VALUES (?, ?, ?, ?, ?, ?)
		`, siteID, id, *m.DateStart, *m.DateEnd, finished, status == ImportStatusCompleted); err != nil {
			return err
		}
	}
	return rows.Err()
}

func selectGA4ArchiveDays(ctx context.Context, conn *sql.Conn) error {
	// A later completed window supersedes older dates even if its archive
	// is missing. Neither tied jobs nor differing copies of one day win.
	// After preserving all live rows, only a contiguous suffix ending at
	// the manifest's last day is readable. Commit that suffix as a unit
	// in the last file supplying it, so partial failure never leaves a gap.
	_, err := conn.ExecContext(ctx, `
		CREATE TEMP TABLE archive_ga4_selected AS
		WITH latest AS (
			SELECT d.site_id, d.date, j.import_id, j.completed
			FROM (SELECT DISTINCT site_id, date FROM archive_ga4_rows) d
			JOIN archive_ga4_jobs j ON j.site_id = d.site_id AND d.date BETWEEN j.first_day AND j.last_day
			QUALIFY rank() OVER (PARTITION BY d.site_id, d.date ORDER BY j.finished_at DESC) = 1
		), owners AS (
			SELECT site_id, date, first(import_id) AS import_id
			FROM latest GROUP BY site_id, date HAVING count(*) = 1 AND bool_and(completed)
		), candidates AS (
			SELECT site_id, import_id, date, min(views) AS views, max(file_index) AS file_index
			FROM archive_ga4_rows
			SEMI JOIN owners USING (site_id, date, import_id)
			ANTI JOIN (
				SELECT site_id, date FROM imported_ga4_views_daily SEMI JOIN owners USING (site_id, date)
			) live USING (site_id, date)
			GROUP BY site_id, import_id, date
			HAVING count(views) = count(*) AND min(views) >= 0 AND min(views) = max(views)
		), series AS (
			SELECT * FROM candidates
			UNION ALL
			SELECT site_id, import_id, date, views, NULL FROM imported_ga4_views_daily
			SEMI JOIN candidates USING (site_id, import_id)
		), checked AS (
			SELECT s.*, date >= first_day AND last_day - date = row_number() OVER history - 1
				AND sum(views) OVER history <= 9223372036854775807 AS readable
			FROM series s JOIN archive_ga4_jobs USING (site_id, import_id)
			WINDOW history AS (PARTITION BY site_id, import_id ORDER BY date DESC)
		)
		SELECT site_id, import_id, date, views, max(file_index) OVER (PARTITION BY site_id, import_id) AS file_index
		FROM checked ANTI JOIN (
			SELECT site_id, import_id FROM checked WHERE file_index IS NULL AND NOT readable
		) invalid_live USING (site_id, import_id)
		WHERE file_index IS NOT NULL AND readable
	`)
	return err
}

func importGA4Archive(ctx context.Context, tx *sql.Tx, index int, summary *RetentionArchiveImportSummary) error {
	var total int64
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM archive_ga4_rows WHERE file_index = ?", index).Scan(&total); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `
		INSERT INTO imported_ga4_views_daily (site_id, import_id, date, views)
		SELECT site_id, import_id, date, views FROM archive_ga4_selected WHERE file_index = ?
	`, index)
	if err != nil {
		return err
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return err
	}
	// Rows waiting on another file count as skipped until their job commits.
	summary.Imported[ga4ArchiveSource] = inserted
	summary.Skipped[ga4ArchiveSource] = total - inserted
	return nil
}
