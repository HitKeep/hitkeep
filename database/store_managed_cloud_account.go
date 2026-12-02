package database

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"time"

	"github.com/google/uuid"
)

var campaignClickIDPattern = regexp.MustCompile(`^[A-Za-z0-9._~-]+$`)

// NormalizeCampaignClickID returns an empty string for unsupported click IDs.
func NormalizeCampaignClickID(value string) string {
	if len(value) > 200 || !campaignClickIDPattern.MatchString(value) {
		return ""
	}
	return value
}

func createManagedBillingAccount(ctx context.Context, tx *sql.Tx, tenantID uuid.UUID, interval, clickID string, now time.Time) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO cloud_billing_accounts (
			tenant_id, plan_code, plan_name, billing_interval, subscription_status, campaign_click_id, created_at, updated_at
		) VALUES (?, 'free', 'Free', ?, 'free', NULLIF(?, ''), ?, ?)
	`, tenantID, normalizeCloudConversionInterval(interval, ""), NormalizeCampaignClickID(clickID), now, now)
	if err != nil {
		return fmt.Errorf("initialize managed cloud billing: %w", err)
	}
	return nil
}
