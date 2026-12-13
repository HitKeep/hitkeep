package database

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func TestGetDailyPageviewsForPeriodRefreshesStaleDailyRollups(t *testing.T) {
	t.Parallel()
	store, userID := setupComparisonStore(t)
	ctx := context.Background()

	site, err := store.CreateSite(ctx, userID, "report-chart.example.com")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	dayBucket := time.Date(2026, time.March, 30, 0, 0, 0, 0, time.UTC)
	for i := range 4 {
		if err := store.CreateHit(ctx, &api.Hit{
			SiteID:    site.ID,
			SessionID: uuid.New(),
			PageID:    uuid.New(),
			Timestamp: dayBucket.Add(4*time.Hour + time.Duration(i)*time.Minute),
			Path:      "/",
		}); err != nil {
			t.Fatalf("create hit %d: %v", i, err)
		}
	}

	if _, err := store.DB().ExecContext(ctx, `
		INSERT INTO hit_rollups_daily (site_id, bucket, pageviews, visitors) VALUES (?, ?, ?, ?)
	`, site.ID, dayBucket, 1, 1); err != nil {
		t.Fatalf("insert stale daily rollup: %v", err)
	}

	got, err := store.GetDailyPageviewsForPeriod(ctx, site.ID, dayBucket, dayBucket.AddDate(0, 0, 1))
	if err != nil {
		t.Fatalf("GetDailyPageviewsForPeriod: %v", err)
	}

	if len(got) != 1 {
		t.Fatalf("expected 1 daily point, got %d", len(got))
	}
	if !got[0].Time.Equal(dayBucket) || got[0].Pageviews != 4 {
		t.Fatalf("expected refreshed daily pageviews 4, got %+v", got[0])
	}
}

func TestReportDaysPreserveCoverageAndIncludeImports(t *testing.T) {
	t.Parallel()
	store, user := setupComparisonStore(t)
	ctx := context.Background()
	site, err := store.CreateSite(ctx, user, "report-coverage.example")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 9, 22, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 7)
	if err := store.CreateHit(ctx, &api.Hit{
		SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Path: "/", Timestamp: start.Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	for _, day := range []int{0, 2, 7} {
		if err := store.Exec(ctx, `INSERT INTO imported_traffic_daily (site_id, import_id, date, pageviews, source_file)
			VALUES (?, ?, ?, 4, 'traffic.csv')`, site.ID, uuid.New(), start.AddDate(0, 0, day)); err != nil {
			t.Fatal(err)
		}
	}
	days, err := store.GetDailyPageviewsForPeriod(ctx, site.ID, start, end)
	if err != nil {
		t.Fatal(err)
	}
	if len(days) != 2 || !days[0].Time.Equal(start) || days[0].Pageviews != 5 ||
		!days[1].Time.Equal(start.AddDate(0, 0, 2)) || days[1].Pageviews != 4 {
		t.Fatalf("unexpected dated pageviews: %+v", days)
	}
	stats, err := store.GetSiteStatsSections(ctx, api.AnalyticsParams{
		SiteID: site.ID, UserID: user, Start: start, End: end.Add(-time.Nanosecond),
	}, SiteStatsSections{})
	if err != nil || stats.TotalPageviews != days[0].Pageviews+days[1].Pageviews {
		t.Fatalf("report series disagrees with KPIs: %+v, %v", stats, err)
	}
	if days, err := store.GetDailyPageviewsForPeriod(ctx, site.ID, start.Add(-time.Hour), end.Add(-time.Hour)); err != nil || len(days) != 0 {
		t.Fatalf("partial UTC days should have no chart: %+v, %v", days, err)
	}
}
