package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/searchconsole"
)

const (
	SearchConsoleScopeOverall      = searchconsole.ScopeOverall
	SearchConsoleScopeGenerativeAI = searchconsole.ScopeGenerativeAI
	SearchConsoleV2RowLimit        = searchconsole.DailyRowLimit
)

var (
	ErrSearchConsoleV2Incomplete   = errors.New("incomplete Search Console import")
	ErrSearchConsoleV2Stale        = errors.New("stale Search Console import")
	ErrSearchConsoleV2Inconsistent = errors.New("empty Search Console property conflicts with observed data")
)

// SearchConsoleV2Key identifies final Web data in the owning tenant store.
// Even returning to the same property requires the current mapping revision.
type SearchConsoleV2Key struct {
	SiteID      uuid.UUID
	PropertyURI string
	Revision    uuid.UUID
	Scope       string
}

// SearchConsoleV2Import fixes the inclusive window across retries. All dates
// are UTC midnight labels for Pacific calendar days, not event timestamps.
type SearchConsoleV2Import struct {
	Key                SearchConsoleV2Key
	Generation         uuid.UUID
	StartDate, EndDate time.Time
	Scheduled          bool
	ErrorCategory      searchconsole.ErrorCategory
	NextRetryAt        *time.Time
}

type SearchConsoleV2Fact struct {
	Query, Page, Country, Device, Appearance string
	Clicks, Impressions                      int64
	Position                                 *float64
}

type SearchConsoleV2Cell struct {
	Date            time.Time
	Dataset         string
	AggregationType string
	Facts           []SearchConsoleV2Fact
}

type SearchConsoleV2Coverage struct {
	Date            time.Time
	Dataset         string
	AggregationType string
	RowCount        int
	Truncated       bool
	ImportedAt      time.Time
	PublishedAt     *time.Time
}

func SearchConsoleV2Datasets(scope string) []string {
	switch scope {
	case SearchConsoleScopeOverall:
		return []string{"property", "queries", "pages", "countries", "devices", "appearance", "audience", "detail"}
	case SearchConsoleScopeGenerativeAI:
		return []string{"property", "pages", "audience"}
	default:
		return nil
	}
}

func (key SearchConsoleV2Key) valid() bool {
	return key.SiteID != uuid.Nil && key.Revision != uuid.Nil &&
		key.PropertyURI != "" && strings.TrimSpace(key.PropertyURI) == key.PropertyURI &&
		len(SearchConsoleV2Datasets(key.Scope)) != 0
}

func validSearchConsoleV2Date(date time.Time) bool {
	return !date.IsZero() && date.Equal(searchConsoleReportDate(date))
}

// BeginSearchConsoleV2Import resumes the same window or supersedes a pending
// one. Call under WithGoogleSearchConsoleMapping. Bulk cleanup waits for the
// first cell write, outside the control store's lifecycle lock.
func (s *Store) BeginSearchConsoleV2Import(ctx context.Context, key SearchConsoleV2Key, start, end time.Time) (SearchConsoleV2Import, error) {
	return s.beginSearchConsoleV2Import(ctx, key, start, end, false)
}

// BeginScheduledSearchConsoleImport never replaces a manager's unfinished
// refresh. Only final overall Web data is eligible for background work.
func (s *Store) BeginScheduledSearchConsoleImport(ctx context.Context, key SearchConsoleV2Key, start, end time.Time) (SearchConsoleV2Import, error) {
	if key.Scope != SearchConsoleScopeOverall {
		return SearchConsoleV2Import{}, errors.New("only overall Web data can be scheduled")
	}
	return s.beginSearchConsoleV2Import(ctx, key, start, end, true)
}

func (s *Store) beginSearchConsoleV2Import(ctx context.Context, key SearchConsoleV2Key, start, end time.Time, scheduled bool) (SearchConsoleV2Import, error) {
	var run SearchConsoleV2Import
	if !key.valid() || !validSearchConsoleV2Date(start) || !validSearchConsoleV2Date(end) ||
		end.Before(start) || end.After(start.AddDate(0, 0, 89)) {
		return run, errors.New("invalid Search Console import key or window")
	}
	if key.Scope == SearchConsoleScopeGenerativeAI && start.Before(firstPerformanceAIDay) {
		return run, errors.New("no Search Console generative AI data before May 18, 2026")
	}

	err := s.Transact(ctx, func(tx *sql.Tx) error {
		pending, err := pendingSearchConsoleV2Import(ctx, tx, key)
		if err != nil {
			return err
		}
		if pending != nil && scheduled && !pending.Scheduled {
			return ErrSearchConsoleV2Stale
		}
		if pending != nil && pending.StartDate.Equal(start) && pending.EndDate.Equal(end) {
			run = *pending
			return nil
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM search_console_v2_imports WHERE site_id = ? AND scope = ?", key.SiteID, key.Scope); err != nil {
			return fmt.Errorf("replace pending Search Console import: %w", err)
		}
		run = SearchConsoleV2Import{Key: key, Generation: uuid.New(), StartDate: start, EndDate: end, Scheduled: scheduled}
		return run.save(ctx, tx, 0)
	})
	return run, err
}

func (run SearchConsoleV2Import) save(ctx context.Context, tx *sql.Tx, writes int64) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO search_console_v2_imports
			(site_id, scope, property_uri, mapping_revision, generation, start_date, end_date, writes, error_category, next_retry_at, scheduled)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		run.Key.SiteID, run.Key.Scope, run.Key.PropertyURI, run.Key.Revision, run.Generation, run.StartDate, run.EndDate, writes,
		string(run.ErrorCategory), nullableTimePtr(run.NextRetryAt), run.Scheduled)
	if err != nil {
		return fmt.Errorf("save pending Search Console import: %w", err)
	}
	return nil
}

// RecordSearchConsoleV2Failure preserves completed cells and the write count.
// Late failures cannot recreate a consumed or replaced pending generation.
func (s *Store) RecordSearchConsoleV2Failure(ctx context.Context, run SearchConsoleV2Import, category searchconsole.ErrorCategory, retry *time.Time) error {
	return s.Transact(ctx, func(tx *sql.Tx) error {
		writes, err := run.take(ctx, tx)
		if err != nil {
			return err
		}
		run.ErrorCategory = searchconsole.SafeCategory(category)
		run.NextRetryAt = retry
		return run.save(ctx, tx, writes)
	})
}

// take makes all writers, including reset, transfer and deletion, contend on
// the same row. Staging restores it in the same transaction. Publication
// consumes it. A stale response can never recreate a missing import.
func (run SearchConsoleV2Import) take(ctx context.Context, tx *sql.Tx) (int64, error) {
	var writes int64
	err := tx.QueryRowContext(ctx, `
		DELETE FROM search_console_v2_imports
		WHERE site_id = ? AND scope = ? AND property_uri = ? AND mapping_revision = ?
			AND generation = ? AND start_date = ? AND end_date = ? AND scheduled = ?
		RETURNING writes`,
		run.Key.SiteID, run.Key.Scope, run.Key.PropertyURI, run.Key.Revision, run.Generation, run.StartDate, run.EndDate, run.Scheduled).Scan(&writes)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrSearchConsoleV2Stale
	}
	if err != nil {
		return 0, fmt.Errorf("claim pending Search Console import: %w", err)
	}
	return writes, nil
}

func pendingSearchConsoleV2Import(ctx context.Context, tx *sql.Tx, key SearchConsoleV2Key) (*SearchConsoleV2Import, error) {
	run := SearchConsoleV2Import{Key: key}
	var category string
	var retry sql.NullTime
	err := tx.QueryRowContext(ctx, `
		SELECT generation, start_date, end_date, coalesce(error_category, ''), next_retry_at, scheduled FROM search_console_v2_imports
		WHERE site_id = ? AND scope = ? AND property_uri = ? AND mapping_revision = ?`,
		key.SiteID, key.Scope, key.PropertyURI, key.Revision).Scan(&run.Generation, &run.StartDate, &run.EndDate, &category, &retry, &run.Scheduled)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read pending Search Console import: %w", err)
	}
	if category != "" {
		run.ErrorCategory = searchconsole.SafeCategory(searchconsole.ErrorCategory(category))
		run.NextRetryAt = nullableTimeValue(retry)
	}
	return &run, nil
}

// PendingSearchConsoleV2Import returns nil for a new mapping or after
// publication. The pending window and its checkpoints share one snapshot.
func (s *Store) PendingSearchConsoleV2Import(ctx context.Context, key SearchConsoleV2Key) (*SearchConsoleV2Import, []SearchConsoleV2Coverage, error) {
	if !key.valid() {
		return nil, nil, errors.New("invalid Search Console import key")
	}
	var run *SearchConsoleV2Import
	var cells []SearchConsoleV2Coverage
	err := s.Transact(ctx, func(tx *sql.Tx) error {
		var err error
		run, err = pendingSearchConsoleV2Import(ctx, tx, key)
		if err != nil || run == nil {
			return err
		}
		cells, err = searchConsoleV2Coverage(ctx, tx, key, run.StartDate, run.EndDate, run.Generation)
		if err != nil || !run.Scheduled || run.StartDate.After(run.EndDate.AddDate(0, 0, -7)) {
			return err
		}
		// Recheck the newest seven final days. Older dates need only
		// missing v2 data. A v1 checkpoint never satisfies a v2 cell.
		saved, err := searchConsoleV2Coverage(ctx, tx, key, run.StartDate, run.EndDate.AddDate(0, 0, -7), uuid.Nil)
		cells = append(cells, saved...)
		return err
	})
	return run, cells, err
}

// SearchConsoleV2Coverage returns active checkpoints only. A missing
// checkpoint is a gap, while a checkpoint with zero rows is a covered day.
func (s *Store) SearchConsoleV2Coverage(ctx context.Context, key SearchConsoleV2Key, start, end time.Time) ([]SearchConsoleV2Coverage, error) {
	if !key.valid() || !validSearchConsoleV2Date(start) || !validSearchConsoleV2Date(end) || end.Before(start) {
		return nil, errors.New("invalid Search Console coverage key or window")
	}
	return searchConsoleV2Coverage(ctx, s.db, key, start, end, uuid.Nil)
}

func searchConsoleV2Coverage(ctx context.Context, db sqlQueryContext, key SearchConsoleV2Key, start, end time.Time, pending uuid.UUID) ([]SearchConsoleV2Coverage, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT date, dataset, aggregation_type, row_count, truncated, imported_at, published_at
		FROM search_console_v2_cells
		WHERE site_id = ? AND scope = ? AND property_uri = ? AND mapping_revision = ?
			AND date BETWEEN ? AND ? AND retired_at IS NULL
			AND CASE WHEN ? THEN published_at IS NOT NULL ELSE published_at IS NULL AND generation = ? END
		ORDER BY date, dataset`,
		key.SiteID, key.Scope, key.PropertyURI, key.Revision, start, end, pending == uuid.Nil, pending)
	if err != nil {
		return nil, fmt.Errorf("read Search Console coverage: %w", err)
	}
	defer rows.Close()

	var cells []SearchConsoleV2Coverage
	for rows.Next() {
		var c SearchConsoleV2Coverage
		if err := rows.Scan(&c.Date, &c.Dataset, &c.AggregationType, &c.RowCount, &c.Truncated, &c.ImportedAt, &c.PublishedAt); err != nil {
			return nil, fmt.Errorf("scan Search Console coverage: %w", err)
		}
		cells = append(cells, c)
	}
	return cells, rows.Err()
}

// PublishSearchConsoleV2Import must run under WithGoogleSearchConsoleMapping.
// Flip only cell metadata. A refreshed window keeps the rest of the same
// mapping's history, while a new mapping starts with no inherited dates.
// On ErrSearchConsoleV2Inconsistent the generation remains resumable, with
// only the conflicting dates invalidated and all published data intact.
func (s *Store) PublishSearchConsoleV2Import(ctx context.Context, run SearchConsoleV2Import) error {
	var retry bool
	err := s.Transact(ctx, func(tx *sql.Tx) error {
		writes, err := run.take(ctx, tx)
		if err != nil {
			return err
		}
		retry, err = run.invalidateConflictingDays(ctx, tx)
		if err != nil {
			return err
		}
		if retry {
			return run.save(ctx, tx, writes)
		}
		key := run.Key
		if _, err := tx.ExecContext(ctx, `
			UPDATE search_console_v2_cells SET retired_at = now()
			WHERE site_id = ? AND scope = ? AND published_at IS NOT NULL AND retired_at IS NULL
				AND (property_uri <> ? OR mapping_revision <> ? OR date BETWEEN ? AND ?)`,
			key.SiteID, key.Scope, key.PropertyURI, key.Revision, run.refreshStart(), run.EndDate); err != nil {
			return fmt.Errorf("retire Search Console coverage: %w", err)
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE search_console_v2_cells SET published_at = now()
			WHERE site_id = ? AND scope = ? AND property_uri = ? AND mapping_revision = ?
				AND generation = ? AND published_at IS NULL AND retired_at IS NULL`,
			key.SiteID, key.Scope, key.PropertyURI, key.Revision, run.Generation); err != nil {
			return fmt.Errorf("publish Search Console coverage: %w", err)
		}
		rows, err := tx.QueryContext(ctx, `
			SELECT date, dataset FROM search_console_v2_cells
			WHERE site_id = ? AND scope = ? AND property_uri = ? AND mapping_revision = ?
				AND published_at IS NOT NULL AND retired_at IS NULL
				AND (generation = ? OR date BETWEEN ? AND ?)`,
			key.SiteID, key.Scope, key.PropertyURI, key.Revision, run.Generation, run.StartDate, run.EndDate)
		if err != nil {
			return fmt.Errorf("validate Search Console coverage: %w", err)
		}
		defer rows.Close()

		// Check the exact Cartesian product, not just a count. Any duplicate,
		// unexpected or missing checkpoint rolls back both changes.
		datasets := SearchConsoleV2Datasets(key.Scope)
		type checkpoint struct {
			date    time.Time
			dataset string
		}
		seen := make(map[checkpoint]bool)
		for rows.Next() {
			var cell checkpoint
			if err := rows.Scan(&cell.date, &cell.dataset); err != nil {
				return err
			}
			if cell.date.Before(run.StartDate) || cell.date.After(run.EndDate) || !slices.Contains(datasets, cell.dataset) || seen[cell] {
				return ErrSearchConsoleV2Incomplete
			}
			seen[cell] = true
		}
		if err := rows.Err(); err != nil {
			return err
		}
		days := int(run.EndDate.Sub(run.StartDate)/(24*time.Hour)) + 1
		if len(seen) != days*len(datasets) {
			return ErrSearchConsoleV2Incomplete
		}
		if run.Scheduled {
			return run.retireLegacy(ctx, tx)
		}
		return nil
	})
	if err == nil && retry {
		return ErrSearchConsoleV2Inconsistent
	}
	return err
}

func (run SearchConsoleV2Import) refreshStart() time.Time {
	if day := run.EndDate.AddDate(0, 0, -6); run.Scheduled && day.After(run.StartDate) {
		return day
	}
	return run.StartDate
}

// Only a validated scheduled publication retires v1. Keep older dates,
// other properties, other sites and non-final imports intact.
func (run SearchConsoleV2Import) retireLegacy(ctx context.Context, tx *sql.Tx) error {
	// A previously published manual window can predate the legacy conflict
	// check. Preserve its v1 measurements if Google returned no property row.
	const scope = ` WHERE site_id = $1 AND property_uri = $2 AND data_state = 'final' AND date BETWEEN $3 AND $4
		AND date NOT IN (
			SELECT date FROM search_console_v2_cells
			WHERE site_id = $1 AND property_uri = $2 AND mapping_revision = $5 AND scope = $6
				AND published_at IS NOT NULL AND retired_at IS NULL AND dataset = 'property'
				AND row_count = 0 AND generation <> $7 AND date BETWEEN $3 AND $4
		)`
	for _, statement := range []string{"DELETE FROM search_console_facts" + scope, "DELETE FROM search_console_totals_days" + scope} {
		if _, err := tx.ExecContext(ctx, statement, run.Key.SiteID, run.Key.PropertyURI, run.StartDate, run.EndDate, run.Key.Revision, run.Key.Scope, run.Generation); err != nil {
			return fmt.Errorf("retire replaced Search Console data: %w", err)
		}
	}
	return nil
}

// A missing DATE row cannot disprove observations from another dataset or
// erase a published measurement. Invalidate the entire staged day, including
// any sibling fetched before a pause. Re-staging deletes its old facts outside
// the lifecycle lock. Until then retired cells are invisible to resume.
func (run SearchConsoleV2Import) invalidateConflictingDays(ctx context.Context, tx *sql.Tx) (bool, error) {
	key := run.Key
	result, err := tx.ExecContext(ctx, `
		UPDATE search_console_v2_cells SET retired_at = now()
		WHERE site_id = $1 AND scope = $2 AND property_uri = $3 AND mapping_revision = $4
			AND generation = $5 AND published_at IS NULL AND retired_at IS NULL
			AND date IN (
				SELECT date FROM search_console_v2_cells
				WHERE site_id = $1 AND scope = $2 AND property_uri = $3 AND mapping_revision = $4
					AND date BETWEEN $6 AND $7 AND retired_at IS NULL
					AND (generation = $5 OR published_at IS NOT NULL)
				GROUP BY date
				HAVING bool_or(generation = $5 AND dataset = 'property' AND row_count = 0)
					AND (max(row_count) > 0 OR ($8 AND date IN (
						SELECT date FROM search_console_facts
						WHERE site_id = $1 AND property_uri = $3 AND data_state = 'final' AND date BETWEEN $6 AND $7
					)))
			)`, key.SiteID, key.Scope, key.PropertyURI, key.Revision, run.Generation, run.StartDate, run.EndDate, run.Scheduled)
	if err != nil {
		return false, fmt.Errorf("check Search Console property coverage: %w", err)
	}
	count, err := result.RowsAffected()
	return count > 0, err
}
