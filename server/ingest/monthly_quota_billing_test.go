//go:build billing

package ingest

import (
	"hitkeep/config"
	"hitkeep/database"
	"hitkeep/server/shared"
	"hitkeep/testutil/testdb"
	"testing"
	"time"
)

func TestMonthlyQuotaAcrossSitesAndPaidUpgrade(t *testing.T) {
	store := testdb.Shared(t)
	owner, err := store.CreateManagedCloudAccount(t.Context(), database.CreateManagedCloudAccountInput{Email: "meter@example.test", HashedPassword: "hash", TeamName: "Usage"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.CreateSite(t.Context(), owner.UserID, "first.example")
	if err != nil {
		t.Fatal(err)
	}
	next, err := store.CreateSite(t.Context(), owner.UserID, "second.example")
	if err != nil {
		t.Fatal(err)
	}
	warnedAt := time.Date(2026, 11, 5, 8, 15, 0, 0, time.UTC)
	expiredAt := warnedAt.Add(7 * 24 * time.Hour)
	if err := store.Exec(t.Context(), `INSERT INTO site_activity_hourly_counts(site_id,tenant_id,bucket,hits,events) VALUES(?,?,?,?,?)`, first.ID, owner.TenantID, warnedAt.Truncate(time.Hour), 10000, 1999); err != nil {
		t.Fatal(err)
	}
	h := &handler{ctx: &shared.Context{Store: store, Config: &config.Config{CloudHosted: true}}}
	message := database.CloudLifecycleMessageUpdate{TenantID: owner.TenantID, UserID: owner.UserID, Kind: database.CloudLifecycleMessageFreeLimitReminder, Now: warnedAt}
	if err := store.MarkCloudLifecycleMessageSent(t.Context(), message); err != nil {
		t.Fatal(err)
	}
	message.Kind = database.CloudLifecycleDeliveryKey(database.CloudLifecycleMessageMonthlyHitWarning, warnedAt)
	if err := store.MarkCloudLifecycleMessageFailed(t.Context(), message); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if h.dropMonthlyHitAt(t.Context(), next.ID, expiredAt) {
			t.Fatal("failed or unrelated mail must never start the grace period")
		}
	}
	if err := store.MarkCloudLifecycleMessageSent(t.Context(), message); err != nil {
		t.Fatal(err)
	}
	// Re-open the handler so enforcement has to recover its grace state from storage.
	h = &handler{ctx: h.ctx}
	for range 3 {
		if h.dropMonthlyHitAt(t.Context(), next.ID, expiredAt.Add(-time.Second)) {
			t.Fatal("keep collecting beyond the buffer throughout the seven days")
		}
	}
	h = &handler{ctx: h.ctx}
	if h.dropMonthlyHitAt(t.Context(), first.ID, expiredAt) || !h.dropMonthlyHitAt(t.Context(), next.ID, expiredAt) {
		t.Fatal("team grace allowance must be shared across sites")
	}
	nextMonth := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if err := store.Exec(t.Context(), `INSERT INTO site_activity_hourly_counts(site_id,tenant_id,bucket,hits,events) VALUES(?,?,?,?,?)`, first.ID, owner.TenantID, nextMonth, 20000, 0); err != nil {
		t.Fatal(err)
	}
	other := &handler{ctx: h.ctx}
	if other.dropMonthlyHitAt(t.Context(), first.ID, nextMonth.Add(15*24*time.Hour)) {
		t.Fatal("previous month's notice must not pause the new month")
	}
	if err := store.Exec(t.Context(), `UPDATE site_activity_hourly_counts SET hits=2000000 WHERE site_id=? AND bucket=?`, first.ID, warnedAt.Truncate(time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, plan := range []string{database.CloudPlanPro, database.CloudPlanBusiness} {
		if err := store.UpsertCloudBillingAccount(t.Context(), database.CloudBillingAccount{TenantID: owner.TenantID, PlanCode: plan, PlanName: plan, SubscriptionStatus: "active"}); err != nil {
			t.Fatal(err)
		}
		if h.dropMonthlyHitAt(t.Context(), next.ID, expiredAt) {
			t.Fatalf("upgrade to %s must lift cached free cap immediately", plan)
		}
	}
}
