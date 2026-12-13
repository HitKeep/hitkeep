package database

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
)

type archiveMonthlyRollup struct {
	table   string
	keys    string
	refresh string
}

// A monthly snapshot can include retained days that travel in a later
// archive. Reuse backfill over the tenant's final facts, restricting both
// sides of each goal calculation to the exact archived keys. A semi join
// avoids multiplying facts by the number of copies of a snapshot.
var archiveMonthlyRollups = []archiveMonthlyRollup{
	{"hit_rollups_monthly", "site_id, bucket", fmt.Sprintf(monthlyHitRollupSQL,
		"SEMI JOIN archive_hit_rollups_monthly k ON h.site_id = k.site_id AND date_trunc('month', h.timestamp)::DATE = k.bucket")},
	{"session_rollups_monthly", "site_id, bucket", fmt.Sprintf(monthlySessionRollupSQL,
		"SEMI JOIN archive_session_rollups_monthly k ON h.site_id = k.site_id AND date_trunc('month', h.timestamp)::DATE = k.bucket")},
	{"goal_rollups_monthly", "site_id, goal_id, bucket", fmt.Sprintf(monthlyGoalRollupSQL,
		"SEMI JOIN archive_goal_rollups_monthly k ON g.site_id = k.site_id AND g.id = k.goal_id AND date_trunc('month', h.timestamp)::DATE = k.bucket",
		"SEMI JOIN archive_goal_rollups_monthly k ON g.site_id = k.site_id AND g.id = k.goal_id AND date_trunc('month', e.timestamp)::DATE = k.bucket")},
	// Backfill has no monthly funnel computation.
	{"funnel_rollups_monthly", "site_id, funnel_id, bucket", ""},
}

func isArchiveMonthlyRollup(table string) bool {
	return slices.ContainsFunc(archiveMonthlyRollups, func(r archiveMonthlyRollup) bool { return r.table == table })
}

func (summary RetentionArchiveImportSummary) hasPendingMonths() bool {
	return slices.ContainsFunc(archiveMonthlyRollups, func(r archiveMonthlyRollup) bool { return summary.Skipped[r.table] > 0 })
}

// Keep all monthly writes in one final transaction. A retry stages the same
// archive keys even when an earlier attempt already committed every raw row.
func restoreArchiveMonths(ctx context.Context, conn *sql.Conn, summary *RetentionArchiveImportSummary) ([]string, error) {
	if !summary.hasPendingMonths() {
		return nil, nil
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var conflicts []string
	inserted := make(map[string]int64)
	for _, r := range archiveMonthlyRollups {
		if summary.Skipped[r.table] == 0 {
			continue
		}
		added, missing, err := r.restore(ctx, tx)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", r.table, err)
		}
		inserted[r.table] = added
		if missing > 0 {
			conflicts = append(conflicts, fmt.Sprintf("%s: %d", r.table, missing))
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	// Count one insertion per new key. Refreshing an existing key never
	// counts as a new row, including on repeated recovery.
	for table, count := range inserted {
		summary.Imported[table] += count
		summary.Skipped[table] -= count
	}
	return conflicts, nil
}

func (r archiveMonthlyRollup) restore(ctx context.Context, tx *sql.Tx) (int64, int64, error) {
	// #nosec G201 -- table and key lists come only from archiveMonthlyRollups.
	missing := fmt.Sprintf(`
		FROM archive_%[1]s a ANTI JOIN (
			SELECT %[2]s FROM %[1]s SEMI JOIN archive_%[1]s USING (%[2]s)
		) live USING (%[2]s)
	`, r.table, r.keys)
	// #nosec G202 -- fixed monthly key lists and the scoped query above.
	countMissing := "SELECT count(DISTINCT (" + r.keys + ")) " + missing
	var before, after int64
	if err := tx.QueryRowContext(ctx, countMissing).Scan(&before); err != nil {
		return 0, 0, err
	}
	if r.refresh != "" {
		if _, err := tx.ExecContext(ctx, r.refresh); err != nil {
			return 0, 0, err
		}
	}

	// Without matching facts, preserve live values. Only a unanimous
	// snapshot can fill an absent key. Report every unresolved key after
	// committing all recoverable sources.
	// #nosec G201 -- closed monthly registry and scoped query above.
	fill := fmt.Sprintf(`
		INSERT INTO %s BY NAME
		SELECT * FROM (SELECT DISTINCT a.* %s)
		QUALIFY count(*) OVER (PARTITION BY %s) = 1
	`, r.table, missing, r.keys)
	if _, err := tx.ExecContext(ctx, fill); err != nil {
		return 0, 0, err
	}
	if err := tx.QueryRowContext(ctx, countMissing).Scan(&after); err != nil {
		return 0, 0, err
	}
	return before - after, after, nil
}
