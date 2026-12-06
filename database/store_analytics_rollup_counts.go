package database

import (
	"context"
	"fmt"
	"time"

	"github.com/duckdb/duckdb-go/v2"
	"github.com/google/uuid"
)

func (s *Store) queryGoalRollupCounts(ctx context.Context, kind rollupKind, siteID uuid.UUID, start time.Time, end time.Time, goalIDs []uuid.UUID) (map[time.Time]int, error) {
	stmts, err := s.ensureAnalyticsStatements(ctx)
	if err != nil {
		return nil, err
	}
	stmt, filtered := stmts.goalRollupStmts(kind) //nolint:sqlclosecheck // closed by analyticsStatements.close.
	args := []any{siteID, start, end}
	if len(goalIDs) > 0 {
		stmt = filtered
		ids := make([]duckdb.UUID, len(goalIDs))
		for i, id := range goalIDs {
			ids[i] = duckdb.UUID(id)
		}
		args = append(args, ids)
	}
	rows, err := stmt.QueryContext(ctx, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make(map[time.Time]int)
	for rows.Next() {
		var bucket time.Time
		var count int
		if err := rows.Scan(&bucket, &count); err != nil {
			return nil, err
		}
		result[truncToUnit(bucket, kindToTruncUnit(kind))] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read goal rollup count rows: %w", err)
	}

	return result, nil
}
