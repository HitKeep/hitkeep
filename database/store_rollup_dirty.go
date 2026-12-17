package database

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/hklog"
)

type dirtyRollupType string

const (
	dirtyRollupHit     dirtyRollupType = "hit"
	dirtyRollupSession dirtyRollupType = "session"
)

type dirtyRollupBucket struct {
	SiteID     uuid.UUID
	RollupType dirtyRollupType
	BucketUnit string
	Bucket     time.Time
}

type dirtyMarker struct {
	bucket, updated time.Time
}

func addDirtyHitBuckets(buckets map[dirtyRollupBucket]struct{}, hit *api.Hit) {
	if hit.SiteID == uuid.Nil || hit.Timestamp.IsZero() {
		return
	}

	for _, unit := range []string{"hour", "day", "month"} {
		bucket := truncToUnit(hit.Timestamp.UTC(), unit)
		for _, rollupType := range []dirtyRollupType{dirtyRollupHit, dirtyRollupSession} {
			buckets[dirtyRollupBucket{
				SiteID:     hit.SiteID,
				RollupType: rollupType,
				BucketUnit: unit,
				Bucket:     bucket,
			}] = struct{}{}
		}
	}
}

func markDirtyRollupBucketsExec(ctx context.Context, exec sqlExecContext, buckets map[dirtyRollupBucket]struct{}) error {
	if len(buckets) == 0 {
		return nil
	}

	now := time.Now().UTC()
	args := make([]any, 0, len(buckets)*5)
	for bucket := range buckets {
		args = append(args, bucket.SiteID, string(bucket.RollupType), bucket.BucketUnit, bucket.Bucket.UTC(), now)
	}

	placeholders := strings.Repeat(", (?, ?, ?, ?, ?)", len(args)/5)[2:]
	// #nosec G202 -- placeholders is only repeated "(?, ?, ?, ?, ?)" groups; every value is a bound arg.
	if _, err := exec.ExecContext(ctx, `
		INSERT INTO rollup_dirty_buckets (site_id, rollup_type, bucket_unit, bucket, updated_at)
		VALUES `+placeholders+`
		ON CONFLICT (site_id, rollup_type, bucket_unit, bucket) DO UPDATE SET
			updated_at = EXCLUDED.updated_at
	`, args...); err != nil {
		return fmt.Errorf("mark dirty rollup buckets: %w", err)
	}

	return nil
}

func (s *Store) listDirtyRollupBuckets(ctx context.Context, siteID uuid.UUID, rollupType dirtyRollupType, bucketUnit string, start time.Time, end time.Time) ([]dirtyMarker, error) {
	if siteID == uuid.Nil || bucketUnit == "" || rollupType == "" {
		return nil, nil
	}

	query := `
		SELECT bucket, updated_at
		FROM rollup_dirty_buckets
		WHERE site_id = ? AND rollup_type = ? AND bucket_unit = ?
	`
	args := []any{siteID, string(rollupType), bucketUnit}
	if !start.IsZero() && !end.IsZero() {
		query += " AND bucket >= ? AND bucket <= ?"
		args = append(args, truncToUnit(start.UTC(), bucketUnit), truncToUnit(end.UTC(), bucketUnit))
	}
	query += " ORDER BY bucket ASC"

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list dirty rollup buckets: %w", err)
	}
	defer rows.Close()

	var buckets []dirtyMarker
	for rows.Next() {
		var marker dirtyMarker
		if err := rows.Scan(&marker.bucket, &marker.updated); err != nil {
			return nil, fmt.Errorf("scan dirty rollup bucket: %w", err)
		}
		marker.bucket = marker.bucket.UTC()
		buckets = append(buckets, marker)
	}
	return buckets, rows.Err()
}

// Only clear versions the refresh observed. A concurrent ingest may have
// assigned its timestamp before the scan but committed after it.
func (s *Store) clearDirtyRollupBucketRange(ctx context.Context, siteID uuid.UUID, rollupType dirtyRollupType, unit string, markers []dirtyMarker, cutoff time.Time) error {
	buckets := make([]time.Time, len(markers))
	versions := make([]time.Time, len(markers))
	for i, marker := range markers {
		buckets[i], versions[i] = marker.bucket, marker.updated
	}
	_, err := s.db.ExecContext(ctx, `
		DELETE FROM rollup_dirty_buckets
		WHERE site_id = ? AND rollup_type = ? AND bucket_unit = ? AND updated_at <= ?
			AND (bucket, updated_at) IN (SELECT unnest(?::TIMESTAMPTZ[]), unnest(?::TIMESTAMPTZ[]))
	`, siteID, string(rollupType), unit, cutoff.UTC(), buckets, versions)
	if IsDuckDBTransactionConflict(err) && ctx.Err() == nil {
		// The aggregate was written. The next pass can refresh the pending markers.
		hklog.LoggerFromContextOr(ctx, s.logger).Debug("Deferred dirty rollup cleanup", "kind", rollupType, "unit", unit)
		return nil
	}
	if err != nil {
		return fmt.Errorf("clear dirty rollup buckets: %w", err)
	}
	return nil
}

func (s *Store) refreshDirtyRollupsInRange(ctx context.Context, siteID uuid.UUID, rollupType dirtyRollupType, kind rollupKind, start time.Time, end time.Time) error {
	unit := kindToTruncUnit(kind)
	refreshStartedAt := time.Now().UTC()
	buckets, err := s.listDirtyRollupBuckets(ctx, siteID, rollupType, unit, start, end)
	if err != nil || len(buckets) == 0 {
		return err
	}

	insertFn, err := rollupRefreshInsertFn(s, rollupType, kind)
	if err != nil {
		return err
	}

	for len(buckets) > 0 {
		n := 1
		for n < len(buckets) && buckets[n].bucket.Equal(addUnit(buckets[n-1].bucket, unit, 1)) {
			n++
		}
		if err := refreshRollup(ctx, siteID, kind, buckets[0].bucket, buckets[n-1].bucket, insertFn); err != nil {
			return err
		}
		if err := s.clearDirtyRollupBucketRange(ctx, siteID, rollupType, unit, buckets[:n], refreshStartedAt); err != nil {
			return err
		}
		buckets = buckets[n:]
	}
	return nil
}

func (s *Store) ProcessDirtyRollups(ctx context.Context, siteID uuid.UUID) error {
	for _, rollupType := range []dirtyRollupType{dirtyRollupHit, dirtyRollupSession} {
		for _, kind := range []rollupKind{rollupHourly, rollupDaily, rollupMonthly} {
			if err := s.refreshDirtyRollupsInRange(ctx, siteID, rollupType, kind, time.Time{}, time.Time{}); err != nil {
				return err
			}
		}
	}
	return nil
}

func rollupRefreshInsertFn(s *Store, rollupType dirtyRollupType, kind rollupKind) (func(context.Context, uuid.UUID, time.Time, time.Time) error, error) {
	switch rollupType {
	case dirtyRollupHit:
		switch kind {
		case rollupHourly:
			return s.insertHourlyRollups, nil
		case rollupDaily:
			return s.insertDailyRollups, nil
		case rollupMonthly:
			return s.insertMonthlyRollups, nil
		}
	case dirtyRollupSession:
		switch kind {
		case rollupHourly:
			return s.insertHourlySessionRollups, nil
		case rollupDaily:
			return s.insertDailySessionRollups, nil
		case rollupMonthly:
			return s.insertMonthlySessionRollups, nil
		}
	}

	return nil, fmt.Errorf("unsupported rollup refresh kind %q/%q", rollupType, kind)
}
