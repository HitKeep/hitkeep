package database

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/importables"
)

func TestReportStatsMatchDashboard(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, user := setupComparisonStore(t)
	site, err := store.CreateSite(ctx, user, "reports.example")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	at := start.Add(time.Hour)
	session := uuid.New()
	if err := store.CreateHitsBulk(ctx, []*api.Hit{
		{SiteID: site.ID, SessionID: session, PageID: uuid.New(), Timestamp: at, Path: "/guide", Referrer: new("https://news.test/a"), UTMSource: new("news")},
		{SiteID: site.ID, SessionID: session, PageID: uuid.New(), Timestamp: at.Add(time.Minute), Path: "/guide", Referrer: new("https://news.test/b")},
		{SiteID: site.ID, SessionID: session, PageID: uuid.New(), Timestamp: at.Add(2 * time.Minute), Path: "/join", Referrer: new("https://www.reports.example/guide")},
		{SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: at, Path: "/guide"},
	}); err != nil {
		t.Fatal(err)
	}
	goal := &api.Goal{SiteID: site.ID, Type: "path", Name: "Join", Value: "/join"}
	if err := store.CreateGoal(ctx, goal); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateGoal(ctx, &api.Goal{SiteID: site.ID, Type: "event", Name: "Sale", Value: "sale"}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateFunnel(ctx, &api.Funnel{SiteID: site.ID, Name: "Guide", Steps: []api.FunnelStep{{Type: "path", Value: "/guide"}}}); err != nil {
		t.Fatal(err)
	}
	sink, err := NewImportedDataSink(ctx, store, site.ID, uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	if err := sink.PutTraffic(ctx, importables.TrafficRow{Date: start, Visits: 3, Pageviews: 8, Bounces: 2, VisitDuration: 350, SourceFile: "traffic.csv"}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct{ dimension, name string }{{"page", "/guide"}, {"source", "news.test"}, {"source", "reports.example"}} {
		if err := sink.PutDimension(ctx, importables.DimensionRow{Date: start, Dimension: row.dimension, Name: row.name, Pageviews: 4, SourceFile: "dimensions.csv"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := sink.PutEvent(ctx, importables.EventRow{Date: start, EventName: "sale", Visitors: 2, Events: 5, SourceFile: "events.csv"}); err != nil {
		t.Fatal(err)
	}
	if err := sink.Flush(ctx); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name    string
		from    time.Time
		filters []api.Filter
		goals   []uuid.UUID
	}{
		{name: "tracked and imported", from: start},
		{name: "partial UTC day", from: at},
		{name: "page filter", from: start, filters: []api.Filter{{Type: "path", Value: "/guide"}}},
		{name: "session cohort", from: start, goals: []uuid.UUID{goal.ID}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params := api.AnalyticsParams{SiteID: site.ID, Start: tc.from, End: start.AddDate(0, 0, 7).Add(-time.Millisecond), Filters: tc.filters, GoalIDs: tc.goals}
			want, err := store.GetSiteStatsSections(ctx, params, SiteStatsSections{TopLists: true, Goals: true})
			if err != nil {
				t.Fatal(err)
			}
			got, err := store.GetReportStats(ctx, params, ReportStatsSections{Rankings: true, Goals: true})
			if err != nil {
				t.Fatal(err)
			}
			if got.TotalPageviews != want.TotalPageviews || got.UniqueSessions != want.UniqueSessions || got.BounceRate != want.BounceRate ||
				got.AvgSessionDuration != want.AvgSessionDuration || !slices.Equal(got.Goals, want.Goals) ||
				!slices.Equal(got.TopPages, want.TopPages) || !slices.Equal(got.TopReferrers, want.TopReferrers) {
				t.Fatalf("report and dashboard disagree: report=%+v dashboard=%+v", got, want)
			}
			if len(got.Funnels) != 0 || len(got.TopDevices) != 0 || got.UTMSourceHits != 0 {
				t.Fatal("report loaded unused dashboard sections")
			}
		})
	}
}

func TestReportRankingsCombineSourcesBeforeLimitingTies(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, user := setupComparisonStore(t)
	site, err := store.CreateSite(ctx, user, "large-report.example")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	if err := store.Exec(ctx, `
		INSERT INTO hits(site_id, session_id, page_id, timestamp, path, referrer)
		SELECT ?, uuid(), uuid(), ?, '/' || label, 'https://' || label || '.test/a'
		FROM (SELECT lpad(i::VARCHAR, 4, '0') AS label FROM range(10000) t(i))
	`, site.ID, start); err != nil {
		t.Fatal(err)
	}
	if err := store.Exec(ctx, `
		INSERT INTO imported_dimension_daily(site_id, import_id, date, dimension, name, pageviews, source_file)
		VALUES (?, uuid(), ?, 'page', '/9999', 2, 'pages.csv'), (?, uuid(), ?, 'source', '9999.test', 2, 'sources.csv')
	`, site.ID, start, site.ID, start); err != nil {
		t.Fatal(err)
	}
	params := api.AnalyticsParams{SiteID: site.ID, Start: start, End: start.AddDate(0, 0, 7)}
	got, err := store.GetReportStats(ctx, params, ReportStatsSections{Rankings: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.TopPages) != 5 || len(got.TopReferrers) != 5 {
		t.Fatalf("unbounded rankings: %d pages, %d referrers", len(got.TopPages), len(got.TopReferrers))
	}
	for i, label := range []string{"9999", "0000", "0001", "0002", "0003"} {
		views := 1
		if i == 0 {
			views = 3
		}
		if got.TopPages[i] != (api.MetricStat{Name: "/" + label, Value: views}) || got.TopReferrers[i] != (api.MetricStat{Name: label + ".test", Value: views}) {
			t.Fatalf("unexpected order: pages=%v referrers=%v", got.TopPages, got.TopReferrers)
		}
	}
}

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
