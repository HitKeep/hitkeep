package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	duckdb "github.com/duckdb/duckdb-go/v2"
	"github.com/google/uuid"
)

// StageSearchConsoleV2Cell replaces one complete provider result, including
// an explicitly successful empty response. Fetch all pages before calling.
// This operation never needs the control store's lifecycle lock.
func (s *Store) StageSearchConsoleV2Cell(ctx context.Context, run SearchConsoleV2Import, cell SearchConsoleV2Cell) error {
	if !validSearchConsoleV2Date(cell.Date) || cell.Date.Before(run.StartDate) || cell.Date.After(run.EndDate) ||
		!slices.Contains(SearchConsoleV2Datasets(run.Key.Scope), cell.Dataset) || len(cell.Facts) > SearchConsoleV2RowLimit {
		return errors.New("invalid Search Console cell date, dataset or size")
	}
	switch strings.ToLower(cell.AggregationType) {
	case "byproperty", "by_property":
		if cell.Dataset == "pages" || cell.Dataset == "detail" {
			return errors.New("page dimensions require page aggregation")
		}
		cell.AggregationType = "byProperty"
	case "bypage", "by_page":
		if cell.Dataset == "property" || (run.Key.Scope == SearchConsoleScopeGenerativeAI && cell.Dataset == "audience") {
			return errors.New("this Search Console dataset requires property aggregation")
		}
		cell.AggregationType = "byPage"
	case "":
		if len(cell.Facts) != 0 {
			return errors.New("missing Search Console aggregation type")
		}
	default:
		return errors.New("invalid Search Console aggregation type")
	}

	return s.WithDuckDBSession(ctx, DuckDBSessionOptions{}, func(conn *sql.Conn) error {
		// Keep the transaction pinned through native appender close, even if
		// the context is canceled during the append. All SQL still uses ctx.
		tx, err := conn.BeginTx(context.WithoutCancel(ctx), nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		writes, err := run.take(ctx, tx)
		if err != nil {
			return err
		}
		if writes == 0 {
			if err := discardInactiveSearchConsoleV2(ctx, tx, run.Key); err != nil {
				return err
			}
		} else if err := deleteSearchConsoleV2Cell(ctx, tx, run, cell); err != nil {
			return err
		}

		if len(cell.Facts) > 0 {
			if err := appendSearchConsoleV2Facts(ctx, conn, run, cell); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO search_console_v2_cells
				(site_id, scope, property_uri, mapping_revision, generation, date, dataset, aggregation_type, row_count, truncated)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			run.Key.SiteID, run.Key.Scope, run.Key.PropertyURI, run.Key.Revision, run.Generation, cell.Date, cell.Dataset,
			cell.AggregationType, len(cell.Facts), len(cell.Facts) == SearchConsoleV2RowLimit); err != nil {
			return fmt.Errorf("record Search Console cell: %w", err)
		}
		run.ErrorCategory = ""
		run.NextRetryAt = nil
		if err := run.save(ctx, tx, writes+1); err != nil {
			return err
		}
		return tx.Commit()
	})
}

// A new cell in an existing import needs no fact scan.
func deleteSearchConsoleV2Cell(ctx context.Context, tx *sql.Tx, run SearchConsoleV2Import, cell SearchConsoleV2Cell) error {
	var count int
	err := tx.QueryRowContext(ctx, `
		DELETE FROM search_console_v2_cells
		WHERE site_id = ? AND scope = ? AND generation = ? AND date = ? AND dataset = ? AND published_at IS NULL
		RETURNING row_count`, run.Key.SiteID, run.Key.Scope, run.Generation, cell.Date, cell.Dataset).Scan(&count)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("replace Search Console cell: %w", err)
	}
	if count == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM search_console_v2_facts
		WHERE site_id = ? AND scope = ? AND generation = ? AND date = ? AND dataset = ?`,
		run.Key.SiteID, run.Key.Scope, run.Generation, cell.Date, cell.Dataset); err != nil {
		return fmt.Errorf("replace Search Console cell facts: %w", err)
	}
	return nil
}

func appendSearchConsoleV2Facts(ctx context.Context, conn *sql.Conn, run SearchConsoleV2Import, cell SearchConsoleV2Cell) error {
	columns := []string{
		"site_id", "scope", "generation", "date", "dataset", "query", "page", "country", "device", "appearance",
		"clicks", "impressions", "position",
	}
	return withAppenderOnConn(conn, "search_console_v2_facts", columns, func(appender rowAppender) error {
		seen := make(map[[5]string]bool, len(cell.Facts))
		for _, fact := range cell.Facts {
			if err := ctx.Err(); err != nil {
				return err
			}
			fact.Country = normalizeSearchConsoleCountry(fact.Country)
			fact.Device = strings.ToUpper(strings.TrimSpace(fact.Device))
			if !fact.matchesDataset(cell.Dataset) || fact.Clicks < 0 || fact.Impressions < 0 {
				return errors.New("invalid Search Console dimensions or counts")
			}
			if run.Key.Scope == SearchConsoleScopeGenerativeAI && cell.Dataset == "audience" &&
				(len(fact.Country) != 3 || !validPerformanceCountry(fact.Country) ||
					(fact.Device != "DESKTOP" && fact.Device != "MOBILE" && fact.Device != "TABLET")) {
				return errors.New("invalid Search Console audience")
			}
			dimensions := [5]string{fact.Query, fact.Page, fact.Country, fact.Device, fact.Appearance}
			if seen[dimensions] {
				return errors.New("duplicate Search Console dimensions")
			}
			seen[dimensions] = true

			var position driver.Value
			if p := fact.Position; p != nil {
				if run.Key.Scope == SearchConsoleScopeGenerativeAI || *p < 0 || math.IsNaN(*p) || math.IsInf(*p, 0) {
					return errors.New("invalid Search Console position")
				}
				position = *p
			}
			if err := appender.AppendRow(
				duckdb.UUID(run.Key.SiteID), run.Key.Scope, duckdb.UUID(run.Generation), cell.Date, cell.Dataset,
				fact.Query, fact.Page, fact.Country, fact.Device, fact.Appearance,
				fact.Clicks, fact.Impressions, position,
			); err != nil {
				return fmt.Errorf("append Search Console cell fact: %w", err)
			}
		}
		return nil
	})
}

func (fact SearchConsoleV2Fact) matchesDataset(dataset string) bool {
	return (fact.Query != "") == (dataset == "queries" || dataset == "detail") &&
		(fact.Page != "") == (dataset == "pages" || dataset == "detail") &&
		(fact.Country != "") == (dataset == "countries" || dataset == "audience" || dataset == "detail") &&
		(fact.Device != "") == (dataset == "devices" || dataset == "audience" || dataset == "detail") &&
		(fact.Appearance != "") == (dataset == "appearance")
}

// The first write of each new import removes abandoned staging and the last
// superseded window. No generation copies and no fact scans during publish.
func discardInactiveSearchConsoleV2(ctx context.Context, tx *sql.Tx, key SearchConsoleV2Key) error {
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM search_console_v2_facts f USING search_console_v2_cells c
		WHERE c.site_id = ? AND c.scope = ? AND (c.published_at IS NULL OR c.retired_at IS NOT NULL)
			AND f.site_id = c.site_id AND f.scope = c.scope AND f.generation = c.generation
			AND f.date = c.date AND f.dataset = c.dataset`, key.SiteID, key.Scope); err != nil {
		return fmt.Errorf("discard inactive Search Console facts: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM search_console_v2_cells
		WHERE site_id = ? AND scope = ? AND (published_at IS NULL OR retired_at IS NOT NULL)`, key.SiteID, key.Scope); err != nil {
		return fmt.Errorf("discard inactive Search Console cells: %w", err)
	}
	return nil
}

// PruneSearchConsoleV2 removes dates before the first retained day, including
// empty checkpoints. Shorten pending windows so old handles become stale
// while the next retry can still resume unexpired work.
func (s *Store) PruneSearchConsoleV2(ctx context.Context, siteID uuid.UUID, cutoff time.Time) error {
	return s.Transact(ctx, func(tx *sql.Tx) error {
		return PruneSearchConsoleV2Tx(ctx, tx, siteID, cutoff)
	})
}

// PruneSearchConsoleV2Tx prunes the snapshot used for the retention archive.
func PruneSearchConsoleV2Tx(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, cutoff time.Time) error {
	if siteID == uuid.Nil || cutoff.IsZero() {
		return errors.New("invalid Search Console retention site or cutoff")
	}
	cutoff = searchConsoleReportDate(cutoff)
	if _, err := tx.ExecContext(ctx, "DELETE FROM search_console_v2_facts WHERE site_id = ? AND date < ?", siteID, cutoff); err != nil {
		return fmt.Errorf("prune Search Console facts: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM search_console_v2_cells WHERE site_id = ? AND date < ?", siteID, cutoff); err != nil {
		return fmt.Errorf("prune Search Console cells: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM search_console_v2_imports WHERE site_id = ? AND end_date < ?", siteID, cutoff); err != nil {
		return fmt.Errorf("prune Search Console imports: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "UPDATE search_console_v2_imports SET start_date = ? WHERE site_id = ? AND start_date < ?", cutoff, siteID, cutoff); err != nil {
		return fmt.Errorf("shorten Search Console imports: %w", err)
	}
	return nil
}
