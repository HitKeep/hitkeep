package database

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func TestRecordHitActivityAndEventActivityIgnoreEmptyBatches(t *testing.T) {
	// An empty batch must succeed even with no database connection.
	store := NewStore("")
	for _, hits := range [][]*api.Hit{nil, {nil, {}}} {
		if err := store.RecordHitActivity(t.Context(), hits); err != nil {
			t.Fatal(err)
		}
	}
	for _, events := range [][]*api.Event{nil, {nil, {}}} {
		if err := store.RecordEventActivity(t.Context(), events); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRecordHitActivityPruneRetriesAfterFailure(t *testing.T) {
	store := setupTenantStore(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := store.maybePruneSiteActivityCounts(ctx); err == nil {
		t.Fatal("expected canceled prune to fail")
	}
	if !store.lastActivityPrune.IsZero() {
		t.Fatal("failed prune advanced the prune timestamp")
	}
	if err := store.maybePruneSiteActivityCounts(t.Context()); err != nil || store.lastActivityPrune.IsZero() {
		t.Fatalf("prune retry timestamp = %v, err = %v", store.lastActivityPrune, err)
	}
}

// The batched activity writer must preserve the per-hit upsert semantics:
// first_hit_at = min, last_hit_at = max, hostname follows the latest hit but
// never regresses to empty, and hourly counts sum across the batch.
func TestRecordHitActivityAggregatesBatchPerSite(t *testing.T) {
	t.Parallel()
	store := setupTenantStore(t)
	ctx := context.Background()

	userID, err := store.CreateUser(ctx, "activity-batch@example.com", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	site, err := store.CreateSite(ctx, userID, "activity-batch.test")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	base := time.Now().UTC().Truncate(time.Hour).Add(-2 * time.Hour)
	hits := []*api.Hit{
		{SiteID: site.ID, Timestamp: base.Add(2 * time.Minute), Hostname: new("late.activity-batch.test"), TrackerVersion: "2.0"},
		{SiteID: site.ID, Timestamp: base, Hostname: new("early.activity-batch.test"), TrackerVersion: "1.0"},
		{SiteID: site.ID, Timestamp: base.Add(50 * time.Minute)}, // latest, no hostname: must keep previous hostname
		{SiteID: site.ID, Timestamp: base.Add(time.Hour)},        // second hourly bucket
		nil,
		{SiteID: uuid.Nil, Timestamp: base},
	}

	if err := store.RecordHitActivity(ctx, hits); err != nil {
		t.Fatalf("record hit activity: %v", err)
	}

	status, err := store.GetSiteTrackingStatus(ctx, site.ID, base.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("get tracking status: %v", err)
	}
	if status == nil {
		t.Fatal("expected tracking status")
	}
	if status.FirstHitAt == nil || !status.FirstHitAt.Equal(base) {
		t.Fatalf("expected first hit at %s, got %v", base, status.FirstHitAt)
	}
	wantLast := base.Add(time.Hour)
	if status.LastHitAt == nil || !status.LastHitAt.Equal(wantLast) {
		t.Fatalf("expected last hit at %s, got %v", wantLast, status.LastHitAt)
	}
	if status.LastHostname != "late.activity-batch.test" {
		t.Fatalf("expected hostname of latest hit that carried one, got %q", status.LastHostname)
	}

	var bucketCount, totalHits int
	rows, err := store.DB().QueryContext(ctx,
		"SELECT hits FROM site_activity_hourly_counts WHERE site_id = ?", site.ID)
	if err != nil {
		t.Fatalf("query hourly counts: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var hitsInBucket int
		if err := rows.Scan(&hitsInBucket); err != nil {
			t.Fatalf("scan hourly count: %v", err)
		}
		bucketCount++
		totalHits += hitsInBucket
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read hourly counts: %v", err)
	}
	if bucketCount != 2 {
		t.Fatalf("expected 2 hourly buckets, got %d", bucketCount)
	}
	if totalHits != 4 {
		t.Fatalf("expected 4 counted hits, got %d", totalHits)
	}
}

func TestRecordEventActivityAggregatesBatchPerSite(t *testing.T) {
	t.Parallel()
	store := setupTenantStore(t)
	ctx := context.Background()

	userID, err := store.CreateUser(ctx, "event-activity-batch@example.com", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	site, err := store.CreateSite(ctx, userID, "event-activity-batch.test")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	base := time.Now().UTC().Truncate(time.Hour).Add(-2 * time.Hour)
	events := []*api.Event{
		{SiteID: site.ID, Timestamp: base.Add(time.Minute), Name: "signup"},
		{SiteID: site.ID, Timestamp: base, Name: "outbound_click"}, // automatic event
		{SiteID: site.ID, Timestamp: base.Add(2 * time.Minute), Name: "purchase"},
	}

	if err := store.RecordEventActivity(ctx, events); err != nil {
		t.Fatalf("record event activity: %v", err)
	}

	status, err := store.GetSiteTrackingStatus(ctx, site.ID, base.Add(time.Hour))
	if err != nil {
		t.Fatalf("get tracking status: %v", err)
	}
	if status == nil {
		t.Fatal("expected tracking status")
	}
	wantLast := base.Add(2 * time.Minute)
	if status.LastEventAt == nil || !status.LastEventAt.Equal(wantLast) {
		t.Fatalf("expected last event at %s, got %v", wantLast, status.LastEventAt)
	}
	if status.LastEventName != "purchase" {
		t.Fatalf("expected last event name purchase, got %q", status.LastEventName)
	}
	if status.LastAutomaticEventAt == nil || !status.LastAutomaticEventAt.Equal(base) {
		t.Fatalf("expected last automatic event at %s, got %v", base, status.LastAutomaticEventAt)
	}
	if status.LastAutomaticEventName != "outbound_click" {
		t.Fatalf("expected automatic event outbound_click, got %q", status.LastAutomaticEventName)
	}

	var totalEvents int
	if err := store.DB().QueryRowContext(ctx,
		"SELECT COALESCE(SUM(events), 0) FROM site_activity_hourly_counts WHERE site_id = ?", site.ID,
	).Scan(&totalEvents); err != nil {
		t.Fatalf("query event counts: %v", err)
	}
	if totalEvents != 3 {
		t.Fatalf("expected 3 counted events, got %d", totalEvents)
	}
}

func TestRecordHitActivityMultiSiteBatchesAccumulateAcrossTransactions(t *testing.T) {
	t.Parallel()
	store := setupTenantStore(t)
	ctx := context.Background()

	userID, err := store.CreateUser(ctx, "activity-multi@example.com", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	siteA, err := store.CreateSite(ctx, userID, "alpha.activity-multi.test")
	if err != nil {
		t.Fatalf("create siteA: %v", err)
	}
	siteB, err := store.CreateSite(ctx, userID, "beta.activity-multi.test")
	if err != nil {
		t.Fatalf("create siteB: %v", err)
	}

	base := time.Now().UTC().Truncate(time.Hour).Add(-2 * time.Hour)
	if err := store.RecordHitActivity(ctx, []*api.Hit{
		{SiteID: siteA.ID, Timestamp: base.Add(10 * time.Minute), Hostname: new("a1.test")},
		{SiteID: siteB.ID, Timestamp: base.Add(5 * time.Minute), Hostname: new("b1.test")},
		{SiteID: siteA.ID, Timestamp: base.Add(20 * time.Minute), Hostname: new("a2.test")},
	}); err != nil {
		t.Fatalf("first multi-site batch: %v", err)
	}
	if err := store.RecordHitActivity(ctx, []*api.Hit{
		{SiteID: siteA.ID, Timestamp: base.Add(2 * time.Minute), Hostname: new("a-older.test")},
		{SiteID: siteB.ID, Timestamp: base.Add(time.Hour), Hostname: new("b2.test")},
	}); err != nil {
		t.Fatalf("second multi-site batch: %v", err)
	}

	statusA, err := store.GetSiteTrackingStatus(ctx, siteA.ID, base.Add(2*time.Hour))
	if err != nil || statusA == nil {
		t.Fatalf("statusA: %+v err=%v", statusA, err)
	}
	if !statusA.FirstHitAt.Equal(base.Add(2*time.Minute)) || !statusA.LastHitAt.Equal(base.Add(20*time.Minute)) {
		t.Fatalf("unexpected siteA timestamps: first=%v last=%v", statusA.FirstHitAt, statusA.LastHitAt)
	}
	if statusA.LastHostname != "a2.test" {
		t.Fatalf("siteA hostname = %q, want a2.test", statusA.LastHostname)
	}

	statusB, err := store.GetSiteTrackingStatus(ctx, siteB.ID, base.Add(2*time.Hour))
	if err != nil || statusB == nil {
		t.Fatalf("statusB: %+v err=%v", statusB, err)
	}
	if !statusB.FirstHitAt.Equal(base.Add(5*time.Minute)) || !statusB.LastHitAt.Equal(base.Add(time.Hour)) {
		t.Fatalf("unexpected siteB timestamps: first=%v last=%v", statusB.FirstHitAt, statusB.LastHitAt)
	}
	if statusB.LastHostname != "b2.test" {
		t.Fatalf("siteB hostname = %q, want b2.test", statusB.LastHostname)
	}

	var hitsA, hitsB int
	if err := store.DB().QueryRowContext(ctx, "SELECT COALESCE(SUM(hits), 0) FROM site_activity_hourly_counts WHERE site_id = ?", siteA.ID).Scan(&hitsA); err != nil {
		t.Fatalf("sum siteA hits: %v", err)
	}
	if err := store.DB().QueryRowContext(ctx, "SELECT COALESCE(SUM(hits), 0) FROM site_activity_hourly_counts WHERE site_id = ?", siteB.ID).Scan(&hitsB); err != nil {
		t.Fatalf("sum siteB hits: %v", err)
	}
	if hitsA != 3 || hitsB != 2 {
		t.Fatalf("unexpected accumulated hourly hits: siteA=%d siteB=%d", hitsA, hitsB)
	}
}
