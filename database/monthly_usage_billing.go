//go:build billing

package database

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

// Use the same thresholds in the warning, recipient selection and hit accounting.
const (
	CloudFreePlanMonthlyHitWarning   = CloudFreePlanMonthlyHitLimit * 8 / 10
	CloudFreePlanMonthlyHitPause     = CloudFreePlanMonthlyHitLimit * 12 / 10
	CloudFreePlanMonthlyHitGraceDays = 7
)

type cloudRuntimeState struct {
	quotaGeneration atomic.Uint64
	welcomeOnce     sync.Once
	welcome         chan struct{}
}

func (s *Store) MonthlyQuotaGeneration() uint64 { return s.cloudState.quotaGeneration.Load() }

// CloudLifecycleDeliveryKey scopes recurring quota warnings to their UTC usage month.
func CloudLifecycleDeliveryKey(kind string, now time.Time) string {
	if kind == CloudLifecycleMessageMonthlyHitWarning {
		return kind + "_" + now.UTC().Format("2006-01")
	}
	return kind
}

// MonthlyHitGraceExpired only recognizes a successfully sent, quota-specific warning.
func (s *Store) MonthlyHitGraceExpired(ctx context.Context, teamID uuid.UUID, now time.Time) (bool, error) {
	var expired bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (
        SELECT 1 FROM cloud_lifecycle_messages
        WHERE tenant_id = ? AND kind = ? AND status = ? AND sent_at <= ?
    )`, teamID, CloudLifecycleDeliveryKey(CloudLifecycleMessageMonthlyHitWarning, now), CloudLifecycleMessageStatusSent, now.Add(-CloudFreePlanMonthlyHitGraceDays*24*time.Hour)).Scan(&expired)
	return expired, err
}

func (s *Store) CurrentMonthlyHits(ctx context.Context, teamID uuid.UUID, now time.Time) (int64, error) {
	start := monthStart(now)
	query := `SELECT COALESCE(SUM(hits + events),0) FROM site_activity_hourly_counts WHERE bucket>=? AND bucket<?`
	args := []any{start, start.AddDate(0, 1, 0)}
	if s.tenantID == uuid.Nil {
		// Transfers preserve the activity buckets, including their original tenant_id.
		query += ` AND site_id IN (SELECT site_id FROM site_tenants WHERE tenant_id=?)`
		args = append(args, teamID)
	} else if s.tenantID != teamID {
		return 0, nil
	}
	var count int64
	err := s.db.QueryRowContext(ctx, query, args...).Scan(&count)
	return count, err
}

func monthStart(now time.Time) time.Time {
	now = now.UTC()
	return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
}
