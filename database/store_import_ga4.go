package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/importables"
	"hitkeep/importables/ga4"
)

var ErrGA4DateConflict = errors.New("another GA4 import already covers dates in this range")

// GA4DateConflictError identifies the first overlapping property day for this site.
type GA4DateConflictError struct {
	ImportID uuid.UUID
	Date     time.Time
}

func (e *GA4DateConflictError) Error() string { return ErrGA4DateConflict.Error() }
func (e *GA4DateConflictError) Unwrap() error { return ErrGA4DateConflict }

// SiteImportForMutation serializes small, offline GA4 windows with site
// transfer, rename, reset and deletion. Re-read after acquiring the lock so
// a stale start or delete cannot undo a concurrent status change. Long-lived
// CSV imports retain their existing behavior. Always defer the release.
func (s *Store) SiteImportForMutation(ctx context.Context, siteID, importID uuid.UUID) (*api.ImportJob, func(), error) {
	job, err := s.GetSiteImport(ctx, siteID, importID)
	if err != nil || job == nil || job.Provider != importables.ProviderGA4 {
		return job, func() {}, err
	}
	s.lifecycleMu.Lock()
	job, err = s.GetSiteImport(ctx, siteID, importID)
	return job, s.lifecycleMu.Unlock, err
}

// BeginGA4OAuthImport takes the same lifecycle lock as file imports, after
// the Google request has finished. An OAuth job has no staged upload to replay.
func (s *Store) BeginGA4OAuthImport(ctx context.Context, siteID, teamID, actorID uuid.UUID, hash string) (*api.ImportJob, func(), error) {
	s.lifecycleMu.Lock()
	release := s.lifecycleMu.Unlock
	_, current, err := s.GetLiveSite(ctx, siteID)
	if err != nil {
		return nil, release, err
	}
	if current != teamID {
		return nil, release, ErrSiteAccessDenied
	}
	id, err := s.CompletedImportForSourceHash(ctx, siteID, importables.ProviderGA4, hash, uuid.Nil)
	if err != nil {
		return nil, release, err
	}
	if id != uuid.Nil {
		job, err := s.GetSiteImport(ctx, siteID, id)
		return job, release, err
	}
	now := time.Now().UTC()
	job := &api.ImportJob{ID: uuid.New(), SiteID: siteID, Provider: importables.ProviderGA4, SourceHash: hash,
		Status: ImportStatusRunning, CreatedBy: &actorID, CreatedAt: now, UpdatedAt: now, StartedAt: &now}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO site_imports (id, site_id, provider, status, source_hash, bytes_total, bytes_received,
			rows_scanned, rows_imported, created_by, created_at, updated_at, started_at)
		VALUES (?, ?, ?, ?, ?, 0, 0, 0, 0, ?, ?, ?, ?)
	`, job.ID, siteID, job.Provider, job.Status, hash, actorID, now, now, now)
	return job, release, err
}

// removeGA4Uploads runs under the site lifecycle lock before deletion drops
// the upload records that the regular stage cleaner needs. Reconstruct the
// fixed path from typed IDs instead of trusting a stored relative path.
func (m *TenantStoreManager) removeGA4Uploads(ctx context.Context, siteID uuid.UUID) error {
	rows, err := m.shared.db.QueryContext(ctx, `
		SELECT f.file_id FROM site_import_files f JOIN site_imports i ON i.id = f.import_id
		WHERE i.site_id = ? AND i.provider = ? AND f.cleaned_at IS NULL
	`, siteID, importables.ProviderGA4)
	if err != nil {
		return fmt.Errorf("list staged GA4 uploads: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var fileID uuid.UUID
		if err := rows.Scan(&fileID); err != nil {
			return err
		}
		root, err := os.OpenRoot(m.basePath)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("open upload storage: %w", err)
		}
		err = root.Remove(filepath.Join("imports", siteID.String(), fileID.String()+"-"+ga4.ExportName))
		_ = root.Close()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove staged GA4 upload: %w", err)
		}
	}
	return rows.Err()
}

// ga4Overlap counts property days for information only. Construct the two
// local midnights independently so short and long days retain their bounds.
// Other providers' traffic dates are full UTC days. No metrics are merged.
func (s *Store) ga4Overlap(ctx context.Context, siteID uuid.UUID, m *api.ImportManifest) (*ImportOverlapPlan, error) {
	if m.DateStart == nil || m.DateEnd == nil || m.TimeZone == "" ||
		m.DateEnd.Before(*m.DateStart) || m.DateEnd.After(m.DateStart.AddDate(0, 0, 30)) {
		return nil, errors.New("invalid GA4 history window")
	}
	var conflict uuid.NullUUID
	var firstDay sql.NullTime
	summary := api.ImportOverlapSummary{Policy: "separate_history"}
	err := s.db.QueryRowContext(ctx, `
		WITH days AS (
			SELECT timezone(?, d) AS lo, timezone(?, d + INTERVAL '1 day') AS hi
			FROM generate_series(?::TIMESTAMP, ?::TIMESTAMP, INTERVAL '1 day') AS dates(d)
		)
		SELECT
			arg_min(import_id, date), min(date),
			(SELECT count(*) FROM days SEMI JOIN hits h
			 ON h.site_id = ? AND h.timestamp >= ? AND h.timestamp < ?
			 AND h.timestamp >= lo AND h.timestamp < hi),
			(SELECT count(*) FROM days SEMI JOIN imported_traffic_daily t
			 ON t.site_id = ? AND t.date::TIMESTAMPTZ < hi AND (t.date + 1)::TIMESTAMPTZ > lo)
		FROM imported_ga4_views_daily
		WHERE site_id = ? AND date BETWEEN ?::DATE AND ?::DATE
	`, m.TimeZone, m.TimeZone, *m.DateStart, *m.DateEnd,
		siteID, m.DateStart.AddDate(0, 0, -1), m.DateEnd.AddDate(0, 0, 2), siteID,
		siteID, *m.DateStart, *m.DateEnd).Scan(&conflict, &firstDay, &summary.NativeTrafficDays, &summary.ImportedTrafficDays)
	if err != nil {
		return nil, fmt.Errorf("check GA4 history overlap: %w", err)
	}
	if conflict.Valid {
		return nil, &GA4DateConflictError{ImportID: conflict.UUID, Date: firstDay.Time}
	}
	m.Overlap = summary
	return &ImportOverlapPlan{separateHistory: &summary}, nil
}

// PutGA4Views uses the sink's open transaction until Flush. A unique key
// collision must fail the entire window, even after a clean preview.
func (s *ImportedDataSink) PutGA4Views(ctx context.Context, days []ga4.Day) error {
	if s.tx == nil {
		return sql.ErrTxDone
	}
	if s.err != nil {
		return s.err
	}
	if len(days) == 0 || len(days) > 31 || s.rows != 0 || s.buffered != 0 {
		s.err = errors.New("expected a single bounded GA4 window")
		return s.err
	}
	for _, d := range days {
		_, s.err = s.tx.ExecContext(ctx, `
			INSERT INTO imported_ga4_views_daily (site_id, import_id, date, views)
			VALUES (?, ?, ?::DATE, ?)
		`, uuid.UUID(s.siteID), uuid.UUID(s.importID), d.Date, d.Views)
		if s.err != nil {
			return s.err
		}
	}
	s.rows = int64(len(days))
	return nil
}

// GA4ViewsForImport reads only the tenant data matching an authorized job.
// Retention removes the earliest dates. Check backwards from the original
// end so a missing last day, a gap or an extra row invalidates the series.
func (s *Store) GA4ViewsForImport(ctx context.Context, job *api.ImportJob) (*api.GA4Views, error) {
	if job == nil || job.Provider != importables.ProviderGA4 || job.Status != ImportStatusCompleted ||
		job.RowsImported < 1 || job.RowsImported > 31 || job.Manifest == nil {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT date, views FROM imported_ga4_views_daily
		WHERE site_id = ? AND import_id = ?
		ORDER BY date DESC LIMIT 32
	`, job.SiteID, job.ID)
	if err != nil {
		return nil, fmt.Errorf("read GA4 history: %w", err)
	}
	defer rows.Close()
	var days []api.GA4ViewDay
	for rows.Next() {
		var date time.Time
		var views int64
		if err := rows.Scan(&date, &views); err != nil {
			return nil, err
		}
		days = append(days, api.GA4ViewDay{Date: date.Format(time.DateOnly), Views: views})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return validatedGA4Views(job.Manifest, job.RowsImported, days)
}

// Both the import screen and the cross-import report require the retained
// tail to be contiguous. Days are ordered newest first and owned by the caller.
func validatedGA4Views(m *api.ImportManifest, rowsImported int64, days []api.GA4ViewDay) (*api.GA4Views, error) {
	if m == nil || rowsImported < 1 || rowsImported > 31 || m.DateStart == nil || m.DateEnd == nil || m.TimeZone == "" ||
		!m.DateEnd.Equal(m.DateStart.AddDate(0, 0, int(rowsImported)-1)) || len(days) == 0 || int64(len(days)) > rowsImported {
		return nil, nil
	}
	result := &api.GA4Views{TimeZone: m.TimeZone, Days: days, Partial: int64(len(days)) < rowsImported}
	for i, day := range days {
		if day.Date != m.DateEnd.AddDate(0, 0, -i).Format(time.DateOnly) {
			return nil, nil
		}
		if day.Views < 0 || day.Views > math.MaxInt64-result.TotalViews {
			return nil, errors.New("inconsistent GA4 history")
		}
		result.TotalViews += day.Views
	}
	slices.Reverse(result.Days)
	return result, nil
}
