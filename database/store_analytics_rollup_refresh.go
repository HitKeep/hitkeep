package database

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/google/uuid"
)

func (s *Store) ensureHourlyRollups(ctx context.Context, siteID uuid.UUID, start time.Time, end time.Time) error {
	return refreshRollup(ctx, siteID, rollupHourly, start, end, s.insertHourlyRollups)
}

func (s *Store) insertHourlyRollups(ctx context.Context, siteID uuid.UUID, start time.Time, end time.Time) error {
	if end.Before(start) {
		return nil
	}
	endExclusive := end.Add(time.Hour)

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO hit_rollups_hourly (site_id, bucket, pageviews, visitors)
		SELECT
			site_id,
			date_trunc('hour', timestamp)::TIMESTAMPTZ as bucket,
			COUNT(*) as pageviews,
			COUNT(DISTINCT session_id) as visitors
		FROM hits
		WHERE site_id = ? AND timestamp >= ? AND timestamp < ?
		GROUP BY site_id, bucket
		ON CONFLICT (site_id, bucket) DO UPDATE SET
			pageviews = EXCLUDED.pageviews,
			visitors = EXCLUDED.visitors
	`, siteID, start, endExclusive)
	if err != nil {
		return fmt.Errorf("failed to insert rollups: %w", err)
	}
	return nil
}

func (s *Store) ensureDailyRollups(ctx context.Context, siteID uuid.UUID, start time.Time, end time.Time) error {
	return refreshRollup(ctx, siteID, rollupDaily, start, end, s.insertDailyRollups)
}

func (s *Store) insertDailyRollups(ctx context.Context, siteID uuid.UUID, start time.Time, end time.Time) error {
	if end.Before(start) {
		return nil
	}
	endExclusive := end.AddDate(0, 0, 1)

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO hit_rollups_daily (site_id, bucket, pageviews, visitors)
		SELECT
			site_id,
			date_trunc('day', timestamp)::DATE as bucket,
			COUNT(*) as pageviews,
			COUNT(DISTINCT session_id) as visitors
		FROM hits
		WHERE site_id = ? AND timestamp >= ? AND timestamp < ?
		GROUP BY site_id, bucket
		ON CONFLICT (site_id, bucket) DO UPDATE SET
			pageviews = EXCLUDED.pageviews,
			visitors = EXCLUDED.visitors
	`, siteID, start, endExclusive)
	if err != nil {
		return fmt.Errorf("failed to insert daily rollups: %w", err)
	}
	return nil
}

func (s *Store) ensureMonthlyRollups(ctx context.Context, siteID uuid.UUID, start time.Time, end time.Time) error {
	return refreshRollup(ctx, siteID, rollupMonthly, start, end, s.insertMonthlyRollups)
}

func (s *Store) ensureGoalRollups(ctx context.Context, kind rollupKind, siteID uuid.UUID, start time.Time, end time.Time) error {
	insert := s.insertDailyGoalRollups
	if kind == rollupHourly {
		insert = s.insertHourlyGoalRollups
	} else if kind == rollupMonthly {
		insert = s.insertMonthlyGoalRollups
	}
	return refreshRollup(ctx, siteID, kind, start, end, insert)
}

func (s *Store) ensureHourlySessionRollups(ctx context.Context, siteID uuid.UUID, start time.Time, end time.Time) error {
	return refreshRollup(ctx, siteID, rollupHourly, start, end, s.insertHourlySessionRollups)
}

func (s *Store) insertHourlySessionRollups(ctx context.Context, siteID uuid.UUID, start time.Time, end time.Time) error {
	if end.Before(start) {
		return nil
	}
	endExclusive := end.Add(time.Hour)

	_, err := s.db.ExecContext(ctx, `
		WITH session_metrics AS (
			SELECT
				site_id,
				session_id,
				date_trunc('hour', timestamp)::TIMESTAMPTZ as bucket,
				COUNT(*) as pvs,
				EXTRACT('epoch' FROM (MAX(timestamp) - MIN(timestamp))) as duration_seconds
			FROM hits
			WHERE site_id = ? AND timestamp >= ? AND timestamp < ?
			GROUP BY site_id, session_id, bucket
		)
		INSERT INTO session_rollups_hourly (site_id, bucket, sessions, bounced_sessions, duration_sum_seconds, pageviews)
		SELECT
			site_id,
			bucket,
			COUNT(*) as sessions,
			SUM(CASE WHEN pvs = 1 THEN 1 ELSE 0 END) as bounced_sessions,
			COALESCE(SUM(duration_seconds), 0) as duration_sum_seconds,
			COALESCE(SUM(pvs), 0) as pageviews
		FROM session_metrics
		GROUP BY site_id, bucket
		ON CONFLICT (site_id, bucket) DO UPDATE SET
			sessions = EXCLUDED.sessions,
			bounced_sessions = EXCLUDED.bounced_sessions,
			duration_sum_seconds = EXCLUDED.duration_sum_seconds,
			pageviews = EXCLUDED.pageviews
	`, siteID, start, endExclusive)
	if err != nil {
		return fmt.Errorf("failed to insert hourly session rollups: %w", err)
	}
	return nil
}

func (s *Store) ensureDailySessionRollups(ctx context.Context, siteID uuid.UUID, start time.Time, end time.Time) error {
	return refreshRollup(ctx, siteID, rollupDaily, start, end, s.insertDailySessionRollups)
}

func (s *Store) insertDailySessionRollups(ctx context.Context, siteID uuid.UUID, start time.Time, end time.Time) error {
	if end.Before(start) {
		return nil
	}
	endExclusive := end.AddDate(0, 0, 1)

	_, err := s.db.ExecContext(ctx, `
		WITH session_metrics AS (
			SELECT
				site_id,
				session_id,
				date_trunc('day', timestamp)::DATE as bucket,
				COUNT(*) as pvs,
				EXTRACT('epoch' FROM (MAX(timestamp) - MIN(timestamp))) as duration_seconds
			FROM hits
			WHERE site_id = ? AND timestamp >= ? AND timestamp < ?
			GROUP BY site_id, session_id, bucket
		)
		INSERT INTO session_rollups_daily (site_id, bucket, sessions, bounced_sessions, duration_sum_seconds, pageviews)
		SELECT
			site_id,
			bucket,
			COUNT(*) as sessions,
			SUM(CASE WHEN pvs = 1 THEN 1 ELSE 0 END) as bounced_sessions,
			COALESCE(SUM(duration_seconds), 0) as duration_sum_seconds,
			COALESCE(SUM(pvs), 0) as pageviews
		FROM session_metrics
		GROUP BY site_id, bucket
		ON CONFLICT (site_id, bucket) DO UPDATE SET
			sessions = EXCLUDED.sessions,
			bounced_sessions = EXCLUDED.bounced_sessions,
			duration_sum_seconds = EXCLUDED.duration_sum_seconds,
			pageviews = EXCLUDED.pageviews
	`, siteID, start, endExclusive)
	if err != nil {
		return fmt.Errorf("failed to insert daily session rollups: %w", err)
	}
	return nil
}

func (s *Store) ensureMonthlySessionRollups(ctx context.Context, siteID uuid.UUID, start time.Time, end time.Time) error {
	return refreshRollup(ctx, siteID, rollupMonthly, start, end, s.insertMonthlySessionRollups)
}

// The monthly statements share the aggregation and upsert between normal
// backfill ranges and recovery restricted to a set of archived keys. Their
// scope clauses are fixed SQL in both paths.
const monthlySessionRollupSQL = `
		WITH session_metrics AS (
			SELECT
				site_id,
				session_id,
				date_trunc('month', timestamp)::DATE as bucket,
				COUNT(*) as pvs,
				EXTRACT('epoch' FROM (MAX(timestamp) - MIN(timestamp))) as duration_seconds
			FROM hits h
			%s
			GROUP BY site_id, session_id, bucket
		)
		INSERT INTO session_rollups_monthly (site_id, bucket, sessions, bounced_sessions, duration_sum_seconds, pageviews)
		SELECT
			site_id,
			bucket,
			COUNT(*) as sessions,
			SUM(CASE WHEN pvs = 1 THEN 1 ELSE 0 END) as bounced_sessions,
			COALESCE(SUM(duration_seconds), 0) as duration_sum_seconds,
			COALESCE(SUM(pvs), 0) as pageviews
		FROM session_metrics
		GROUP BY site_id, bucket
		ON CONFLICT (site_id, bucket) DO UPDATE SET
			sessions = EXCLUDED.sessions,
			bounced_sessions = EXCLUDED.bounced_sessions,
			duration_sum_seconds = EXCLUDED.duration_sum_seconds,
			pageviews = EXCLUDED.pageviews
	`

func (s *Store) insertMonthlySessionRollups(ctx context.Context, siteID uuid.UUID, start time.Time, end time.Time) error {
	if end.Before(start) {
		return nil
	}
	endExclusive := end.AddDate(0, 1, 0)

	query := fmt.Sprintf(monthlySessionRollupSQL, "WHERE site_id = ? AND timestamp >= ? AND timestamp < ?")
	_, err := s.db.ExecContext(ctx, query, siteID, start, endExclusive)
	if err != nil {
		return fmt.Errorf("failed to insert monthly session rollups: %w", err)
	}
	return nil
}

func refreshRollup(ctx context.Context, siteID uuid.UUID, kind rollupKind, start, end time.Time,
	insert func(context.Context, uuid.UUID, time.Time, time.Time) error,
) error {
	unit := kindToTruncUnit(kind)
	start, end = truncToUnit(start, unit), truncToUnit(end, unit)
	if end.Before(start) {
		return nil
	}
	return retryDuckDBConflict(ctx, func() error {
		return insert(ctx, siteID, start, end)
	})
}

func (s *Store) BackfillRollups(ctx context.Context, siteID uuid.UUID) error {
	var minTS sql.NullTime
	var maxTS sql.NullTime
	if err := s.db.QueryRowContext(ctx,
		"SELECT MIN(timestamp), MAX(timestamp) FROM hits WHERE site_id = ?",
		siteID,
	).Scan(&minTS, &maxTS); err != nil {
		return err
	}
	if !minTS.Valid || !maxTS.Valid {
		return nil
	}

	start := minTS.Time
	end := maxTS.Time

	if err := s.ensureHourlyRollups(ctx, siteID, start, end); err != nil {
		return err
	}
	if err := s.ensureDailyRollups(ctx, siteID, start, end); err != nil {
		return err
	}
	if err := s.ensureMonthlyRollups(ctx, siteID, start, end); err != nil {
		return err
	}
	if err := s.ensureHourlySessionRollups(ctx, siteID, start, end); err != nil {
		return err
	}
	if err := s.ensureDailySessionRollups(ctx, siteID, start, end); err != nil {
		return err
	}
	if err := s.ensureMonthlySessionRollups(ctx, siteID, start, end); err != nil {
		return err
	}
	if err := s.ensureGoalRollups(ctx, rollupHourly, siteID, start, end); err != nil {
		return err
	}
	if err := s.ensureGoalRollups(ctx, rollupDaily, siteID, start, end); err != nil {
		return err
	}
	if err := s.ensureGoalRollups(ctx, rollupMonthly, siteID, start, end); err != nil {
		return err
	}

	return nil
}

const monthlyHitInsert = `
		INSERT INTO hit_rollups_monthly (site_id, bucket, pageviews, visitors)
`
const monthlyHitUpdate = `
		ON CONFLICT (site_id, bucket) DO UPDATE SET
			pageviews = EXCLUDED.pageviews,
			visitors = EXCLUDED.visitors
`

const monthlyHitRollupSQL = monthlyHitInsert + `
		SELECT site_id, date_trunc('month', timestamp)::DATE as bucket, COUNT(*), COUNT(DISTINCT session_id)
		FROM hits h
		%s
		GROUP BY site_id, bucket
` + monthlyHitUpdate

// HAVING keeps the grouped query's no-op when the source month has no hits.
const singleMonthHitRollupSQL = monthlyHitInsert + `
		SELECT $1::UUID, $2::TIMESTAMPTZ::DATE, COUNT(*), COUNT(DISTINCT session_id)
		FROM hits
		WHERE site_id = $1 AND timestamp >= $2 AND timestamp < $3
		HAVING COUNT(*) > 0
` + monthlyHitUpdate

func (s *Store) insertMonthlyRollups(ctx context.Context, siteID uuid.UUID, start time.Time, end time.Time) error {
	if end.Before(start) {
		return nil
	}
	endExclusive := end.AddDate(0, 1, 0)

	query := singleMonthHitRollupSQL
	if !start.Equal(end) {
		query = fmt.Sprintf(monthlyHitRollupSQL, "WHERE site_id = ? AND timestamp >= ? AND timestamp < ?")
	}
	_, err := s.db.ExecContext(ctx, query, siteID, start, endExclusive)
	if err != nil {
		return fmt.Errorf("failed to insert monthly rollups: %w", err)
	}
	return nil
}

func (s *Store) insertHourlyGoalRollups(ctx context.Context, siteID uuid.UUID, start time.Time, end time.Time) error {
	if end.Before(start) {
		return nil
	}
	endExclusive := end.Add(time.Hour)

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO goal_rollups_hourly (site_id, goal_id, bucket, conversions)
		SELECT
			g.site_id,
			g.id,
			date_trunc('hour', h.timestamp)::TIMESTAMPTZ as bucket,
			COUNT(DISTINCT h.session_id) as conversions
		FROM goals g
		JOIN hits h ON h.site_id = g.site_id AND g.type = 'path' AND h.path = g.value
		WHERE g.site_id = ? AND h.timestamp >= ? AND h.timestamp < ?
		GROUP BY g.site_id, g.id, bucket
		UNION ALL
		SELECT
			g.site_id,
			g.id,
			date_trunc('hour', e.timestamp)::TIMESTAMPTZ as bucket,
			COUNT(DISTINCT e.session_id) as conversions
		FROM goals g
		JOIN events e ON e.site_id = g.site_id AND g.type = 'event' AND e.name = g.value
		WHERE g.site_id = ? AND e.timestamp >= ? AND e.timestamp < ?
		GROUP BY g.site_id, g.id, bucket
		ON CONFLICT (site_id, goal_id, bucket) DO UPDATE SET
			conversions = EXCLUDED.conversions
	`, siteID, start, endExclusive, siteID, start, endExclusive)
	if err != nil {
		return fmt.Errorf("failed to insert hourly goal rollups: %w", err)
	}
	return nil
}

func (s *Store) insertDailyGoalRollups(ctx context.Context, siteID uuid.UUID, start time.Time, end time.Time) error {
	if end.Before(start) {
		return nil
	}
	endExclusive := end.AddDate(0, 0, 1)

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO goal_rollups_daily (site_id, goal_id, bucket, conversions)
		SELECT
			g.site_id,
			g.id,
			date_trunc('day', h.timestamp)::DATE as bucket,
			COUNT(DISTINCT h.session_id) as conversions
		FROM goals g
		JOIN hits h ON h.site_id = g.site_id AND g.type = 'path' AND h.path = g.value
		WHERE g.site_id = ? AND h.timestamp >= ? AND h.timestamp < ?
		GROUP BY g.site_id, g.id, bucket
		UNION ALL
		SELECT
			g.site_id,
			g.id,
			date_trunc('day', e.timestamp)::DATE as bucket,
			COUNT(DISTINCT e.session_id) as conversions
		FROM goals g
		JOIN events e ON e.site_id = g.site_id AND g.type = 'event' AND e.name = g.value
		WHERE g.site_id = ? AND e.timestamp >= ? AND e.timestamp < ?
		GROUP BY g.site_id, g.id, bucket
		ON CONFLICT (site_id, goal_id, bucket) DO UPDATE SET
			conversions = EXCLUDED.conversions
	`, siteID, start, endExclusive, siteID, start, endExclusive)
	if err != nil {
		return fmt.Errorf("failed to insert daily goal rollups: %w", err)
	}
	return nil
}

const monthlyGoalRollupSQL = `
		INSERT INTO goal_rollups_monthly (site_id, goal_id, bucket, conversions)
		SELECT
			g.site_id,
			g.id,
			date_trunc('month', h.timestamp)::DATE as bucket,
			COUNT(DISTINCT h.session_id) as conversions
		FROM goals g
		JOIN hits h ON h.site_id = g.site_id AND g.type = 'path' AND h.path = g.value
		%s
		GROUP BY g.site_id, g.id, bucket
		UNION ALL
		SELECT
			g.site_id,
			g.id,
			date_trunc('month', e.timestamp)::DATE as bucket,
			COUNT(DISTINCT e.session_id) as conversions
		FROM goals g
		JOIN events e ON e.site_id = g.site_id AND g.type = 'event' AND e.name = g.value
		%s
		GROUP BY g.site_id, g.id, bucket
		ON CONFLICT (site_id, goal_id, bucket) DO UPDATE SET
			conversions = EXCLUDED.conversions
	`

func (s *Store) insertMonthlyGoalRollups(ctx context.Context, siteID uuid.UUID, start time.Time, end time.Time) error {
	if end.Before(start) {
		return nil
	}
	endExclusive := end.AddDate(0, 1, 0)

	query := fmt.Sprintf(monthlyGoalRollupSQL,
		"WHERE g.site_id = ? AND h.timestamp >= ? AND h.timestamp < ?",
		"WHERE g.site_id = ? AND e.timestamp >= ? AND e.timestamp < ?",
	)
	_, err := s.db.ExecContext(ctx, query, siteID, start, endExclusive, siteID, start, endExclusive)
	if err != nil {
		return fmt.Errorf("failed to insert monthly goal rollups: %w", err)
	}
	return nil
}
