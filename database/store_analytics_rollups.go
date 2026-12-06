package database

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/google/uuid"
)

type rollupKind string

const (
	rollupHourly  rollupKind = "hourly"
	rollupDaily   rollupKind = "daily"
	rollupMonthly rollupKind = "monthly"
)

const (
	hitRollupsHourlyQuery = `
		SELECT bucket, SUM(pageviews) as pageviews, SUM(visitors) as visitors
		FROM hit_rollups_hourly
		WHERE site_id = ? AND bucket >= ? AND bucket <= ?
		GROUP BY bucket
		ORDER BY bucket
	`
	hitRollupsDailyQuery = `
		SELECT bucket, SUM(pageviews) as pageviews, SUM(visitors) as visitors
		FROM hit_rollups_daily
		WHERE site_id = ? AND bucket >= ? AND bucket <= ?
		GROUP BY bucket
		ORDER BY bucket
	`
	hitRollupsMonthlyQuery = `
		SELECT bucket, SUM(pageviews) as pageviews, SUM(visitors) as visitors
		FROM hit_rollups_monthly
		WHERE site_id = ? AND bucket >= ? AND bucket <= ?
		GROUP BY bucket
		ORDER BY bucket
	`

	goalRollupSelect        = "SELECT bucket, SUM(conversions) AS conversions FROM "
	goalRollupWindow        = " WHERE site_id = ? AND bucket >= ? AND bucket <= ?" // #nosec G101 -- fixed SQL predicate with bound parameters.
	goalRollupsHourly       = goalRollupSelect + "goal_rollups_hourly" + goalRollupWindow
	goalRollupsDaily        = goalRollupSelect + "goal_rollups_daily" + goalRollupWindow
	goalRollupsMonthly      = goalRollupSelect + "goal_rollups_monthly" + goalRollupWindow
	goalRollupGroup         = " GROUP BY bucket ORDER BY bucket"
	goalRollupFilteredGroup = " AND list_contains(?::UUID[], goal_id)" + goalRollupGroup

	hitSeriesHourlyQuery = `
		SELECT date_trunc('hour', timestamp) AS bucket, COUNT(*) AS pageviews, COUNT(DISTINCT session_id) AS visitors
		FROM hits
		WHERE site_id = ? AND timestamp >= ? AND timestamp <= ?
		GROUP BY bucket
		ORDER BY bucket
	`
	hitSeriesDailyQuery = `
		SELECT date_trunc('day', timestamp) AS bucket, COUNT(*) AS pageviews, COUNT(DISTINCT session_id) AS visitors
		FROM hits
		WHERE site_id = ? AND timestamp >= ? AND timestamp <= ?
		GROUP BY bucket
		ORDER BY bucket
	`
	hitSeriesMonthlyQuery = `
		SELECT date_trunc('month', timestamp) AS bucket, COUNT(*) AS pageviews, COUNT(DISTINCT session_id) AS visitors
		FROM hits
		WHERE site_id = ? AND timestamp >= ? AND timestamp <= ?
		GROUP BY bucket
		ORDER BY bucket
	`
)

type analyticsStatements struct {
	hitRollupsHourly   *sql.Stmt
	hitRollupsDaily    *sql.Stmt
	hitRollupsMonthly  *sql.Stmt
	goalRollupsHourly  *sql.Stmt
	goalRollupsDaily   *sql.Stmt
	goalRollupsMonthly *sql.Stmt

	goalRollupsHourlyFiltered  *sql.Stmt
	goalRollupsDailyFiltered   *sql.Stmt
	goalRollupsMonthlyFiltered *sql.Stmt

	hitSeriesHourly  *sql.Stmt
	hitSeriesDaily   *sql.Stmt
	hitSeriesMonthly *sql.Stmt

	named map[string]*sql.Stmt
}

func (a *analyticsStatements) close() error {
	var firstErr error
	for _, stmt := range []*sql.Stmt{
		a.hitRollupsHourly,
		a.hitRollupsDaily,
		a.hitRollupsMonthly,
		a.goalRollupsHourly,
		a.goalRollupsHourlyFiltered,
		a.goalRollupsDaily,
		a.goalRollupsDailyFiltered,
		a.goalRollupsMonthly,
		a.goalRollupsMonthlyFiltered,

		a.hitSeriesHourly,
		a.hitSeriesDaily,
		a.hitSeriesMonthly,
	} {
		if stmt == nil {
			continue
		}
		if err := stmt.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for _, stmt := range a.named {
		if stmt == nil {
			continue
		}
		if err := stmt.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (a *analyticsStatements) hitRollupStmt(kind rollupKind) *sql.Stmt {
	switch kind {
	case rollupHourly:
		return a.hitRollupsHourly
	case rollupDaily:
		return a.hitRollupsDaily
	case rollupMonthly:
		return a.hitRollupsMonthly
	}
	return a.hitRollupsHourly
}

func (a *analyticsStatements) goalRollupStmts(kind rollupKind) (all, filtered *sql.Stmt) {
	switch kind {
	case rollupHourly:
		return a.goalRollupsHourly, a.goalRollupsHourlyFiltered
	case rollupDaily:
		return a.goalRollupsDaily, a.goalRollupsDailyFiltered
	case rollupMonthly:
		return a.goalRollupsMonthly, a.goalRollupsMonthlyFiltered
	}
	return a.goalRollupsHourly, a.goalRollupsHourlyFiltered
}

func (a *analyticsStatements) hitSeriesStmt(truncUnit string) *sql.Stmt {
	switch truncUnit {
	case "hour":
		return a.hitSeriesHourly
	case "month":
		return a.hitSeriesMonthly
	default:
		return a.hitSeriesDaily
	}
}

func prepareAnalyticsStatements(ctx context.Context, db *sql.DB) (*analyticsStatements, error) {
	stmts := &analyticsStatements{}
	for _, spec := range []struct {
		dest  **sql.Stmt
		query string
	}{
		{&stmts.hitRollupsHourly, hitRollupsHourlyQuery},
		{&stmts.hitRollupsDaily, hitRollupsDailyQuery},
		{&stmts.hitRollupsMonthly, hitRollupsMonthlyQuery},
		{&stmts.goalRollupsHourly, goalRollupsHourly + goalRollupGroup},
		{&stmts.goalRollupsHourlyFiltered, goalRollupsHourly + goalRollupFilteredGroup},
		{&stmts.goalRollupsDaily, goalRollupsDaily + goalRollupGroup},
		{&stmts.goalRollupsDailyFiltered, goalRollupsDaily + goalRollupFilteredGroup},
		{&stmts.goalRollupsMonthly, goalRollupsMonthly + goalRollupGroup},
		{&stmts.goalRollupsMonthlyFiltered, goalRollupsMonthly + goalRollupFilteredGroup},
		{&stmts.hitSeriesHourly, hitSeriesHourlyQuery},
		{&stmts.hitSeriesDaily, hitSeriesDailyQuery},
		{&stmts.hitSeriesMonthly, hitSeriesMonthlyQuery},
	} {
		stmt, err := db.PrepareContext(ctx, spec.query) //nolint:sqlclosecheck // closed by analyticsStatements.close.
		if err != nil {
			_ = stmts.close()
			return nil, err
		}
		*spec.dest = stmt
	}

	return stmts, nil
}

func (s *Store) ensureAnalyticsStatements(ctx context.Context) (*analyticsStatements, error) {
	s.analyticsMu.Lock()
	defer s.analyticsMu.Unlock()
	if s.analyticsStatements != nil && s.analyticsStatements.hitRollupsHourly != nil {
		return s.analyticsStatements, nil
	}

	stmts, err := prepareAnalyticsStatements(ctx, s.db)
	if err != nil {
		return nil, err
	}
	if s.analyticsStatements != nil {
		stmts.named = s.analyticsStatements.named
	}
	s.analyticsStatements = stmts
	return stmts, nil
}

// cachedAnalyticsStmt lazily prepares and caches a fixed-shape analytics
// statement on the Store so steady-state dashboard reads skip DuckDB parsing,
// macro expansion, and query planning. Cached statements are closed by
// Store.Close via analyticsStatements.close.
func (s *Store) cachedAnalyticsStmt(ctx context.Context, key, query string) (*sql.Stmt, error) {
	s.analyticsMu.Lock()
	defer s.analyticsMu.Unlock()
	if s.analyticsStatements != nil {
		if stmt := s.analyticsStatements.named[key]; stmt != nil {
			return stmt, nil
		}
	}

	stmt, err := s.db.PrepareContext(ctx, query) //nolint:sqlclosecheck // cached statement is closed by analyticsStatements.close.
	if err != nil {
		return nil, err
	}
	if s.analyticsStatements == nil {
		s.analyticsStatements = &analyticsStatements{}
	}
	if s.analyticsStatements.named == nil {
		s.analyticsStatements.named = make(map[string]*sql.Stmt)
	}
	s.analyticsStatements.named[key] = stmt
	return stmt, nil
}

func (s *Store) queryAnalyticsRows(ctx context.Context, cacheKey, query string, args ...any) (*sql.Rows, error) {
	if cacheKey != "" {
		stmt, err := s.cachedAnalyticsStmt(ctx, cacheKey, query) //nolint:sqlclosecheck // closed by analyticsStatements.close.
		if err != nil {
			return nil, err
		}
		return stmt.QueryContext(ctx, args...)
	}
	return s.db.QueryContext(ctx, query, args...)
}

func (s *Store) queryAnalyticsRow(ctx context.Context, cacheKey, query string, args []any, dest ...any) error {
	if cacheKey != "" {
		stmt, err := s.cachedAnalyticsStmt(ctx, cacheKey, query) //nolint:sqlclosecheck // closed by analyticsStatements.close.
		if err != nil {
			return err
		}
		return stmt.QueryRowContext(ctx, args...).Scan(dest...)
	}
	return s.db.QueryRowContext(ctx, query, args...).Scan(dest...)
}

func rollupKindFromTruncUnit(truncUnit string) rollupKind {
	switch truncUnit {
	case "hour":
		return rollupHourly
	case "month":
		return rollupMonthly
	default:
		return rollupDaily
	}
}

func (s *Store) queryRollupChart(
	ctx context.Context,
	siteID uuid.UUID,
	gridStart time.Time,
	gridEnd time.Time,
	truncUnit string,
	kind rollupKind,
) (*sql.Rows, error) {
	var table string
	switch kind {
	case rollupHourly:
		table = "hit_rollups_hourly"
	case rollupDaily:
		table = "hit_rollups_daily"
	case rollupMonthly:
		table = "hit_rollups_monthly"
	default:
		table = "hit_rollups_hourly"
	}

	interval := bucketIntervalSQL(truncUnit)

	//nolint:gosec // interval/truncUnit are derived from fixed allowlists
	chartQuery := fmt.Sprintf(`
	WITH time_range AS (
		SELECT unnest(generate_series(?::TIMESTAMP, ?::TIMESTAMP, %s)) as bucket
	),
	rollup_hits AS (
		SELECT 
			date_trunc('%s', bucket)::TIMESTAMP as bucket,
			SUM(pageviews) as pageviews,
			SUM(visitors) as visitors
		FROM %s
		WHERE site_id = ? AND bucket >= ? AND bucket <= ?
		GROUP BY bucket
	)
	SELECT 
		tr.bucket,
		COALESCE(rh.pageviews, 0),
		COALESCE(rh.visitors, 0)
	FROM time_range tr
	LEFT JOIN rollup_hits rh ON tr.bucket = rh.bucket
	ORDER BY tr.bucket ASC;
	`, interval, truncUnit, table)

	return s.db.QueryContext(ctx, chartQuery, gridStart, gridEnd, siteID, gridStart, gridEnd)
}
