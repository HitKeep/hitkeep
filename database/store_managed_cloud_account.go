package database

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"time"

	"github.com/google/uuid"
)

var avouchClickIDPattern = regexp.MustCompile(`^[A-Za-z0-9._~-]+$`)

// NormalizeAvouchClickID returns an empty string for unsupported click IDs.
func NormalizeAvouchClickID(value string) string {
	if len(value) > 200 || !avouchClickIDPattern.MatchString(value) {
		return ""
	}
	return value
}

func createManagedBillingAccount(ctx context.Context, tx *sql.Tx, tenantID uuid.UUID, interval, clickID string, now time.Time) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO cloud_billing_accounts (
			tenant_id, plan_code, plan_name, billing_interval, subscription_status, avouch_click_id, created_at, updated_at
		) VALUES (?, 'free', 'Free', ?, 'free', NULLIF(?, ''), ?, ?)
	`, tenantID, normalizeCloudConversionInterval(interval, ""), NormalizeAvouchClickID(clickID), now, now)
	if err != nil {
		return fmt.Errorf("initialize managed cloud billing: %w", err)
	}
	return nil
}
