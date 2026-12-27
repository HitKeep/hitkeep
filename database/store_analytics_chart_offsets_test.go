package database

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func TestSiteStatsAndComparisonKeepChartCountsAcrossOffsets(t *testing.T) {
	t.Parallel()
	store, userID := setupComparisonStore(t)
	ctx := t.Context()
	site, err := store.CreateSite(ctx, userID, "chart-offsets.example.test")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 3, 31, 0, 30, 0, 0, time.UTC)
	prior := start.AddDate(-2, 0, 0)
	for _, from := range []time.Time{start, prior} {
		session := uuid.New()
		for _, delta := range []time.Duration{0, time.Hour, 24 * time.Hour} {
			if err := store.CreateHit(ctx, &api.Hit{SiteID: site.ID, SessionID: session, PageID: uuid.New(), Timestamp: from.Add(delta), Path: "/"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	read := func(days int, location *time.Location) *api.SiteStats {
		t.Helper()
		stats, err := store.GetSiteStatsSections(ctx, api.AnalyticsParams{
			SiteID: site.ID, UserID: userID,
			Start: start.In(location), End: start.AddDate(0, 0, days).In(location),
			CompareStart: prior.In(location), CompareEnd: prior.AddDate(0, 0, days).In(location),
		}, SiteStatsSections{Chart: true})
		if err != nil {
			t.Fatal(err)
		}
		if stats.TotalPageviews != 3 || stats.Comparison == nil || stats.Comparison.TotalPageviews != 3 {
			t.Fatalf("unexpected KPIs for %d days at %v", days, location)
		}
		for _, points := range [][]api.ChartDataPoint{stats.ChartData, stats.Comparison.ChartData} {
			total := 0
			for _, point := range points {
				total += point.Pageviews
			}
			if total != 3 {
				t.Fatalf("chart for %d days at %v has %d views, want 3", days, location, total)
			}
		}
		return stats
	}
	for _, days := range []int{1, 4, 366} {
		want := read(days, time.UTC)
		for _, offset := range []int{0, 5*3600 + 45*60} {
			got := read(days, time.FixedZone("client", offset))
			if !slices.Equal(got.ChartData, want.ChartData) || !slices.Equal(got.Comparison.ChartData, want.Comparison.ChartData) {
				t.Fatalf("chart changed for equivalent %d-day window with offset %d", days, offset)
			}
		}
	}
}

func TestFilteredChartGridsKeepUTCBucketsAcrossOffsets(t *testing.T) {
	t.Parallel()
	store, owner := setupComparisonStore(t)
	ctx := t.Context()
	site, err := store.CreateSite(ctx, owner, "filtered-offsets.example.test")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 3, 31, 0, 30, 0, 0, time.UTC)
	prior := start.AddDate(-2, 0, 0)
	for _, at := range []time.Time{start, prior} {
		for _, path := range []string{"/match", "/other"} {
			if err := store.CreateHit(ctx, &api.Hit{SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: at, Path: path}); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, days := range []int{4, 366} {
		for _, offset := range []int{0, 5*3600 + 45*60, -7 * 3600} {
			zone := time.FixedZone("client", offset)
			params := api.AnalyticsParams{
				SiteID: site.ID, UserID: owner, Filters: []api.Filter{{Type: "path", Value: "/match"}},
				Start: start.In(zone), End: start.AddDate(0, 0, days).In(zone),
				CompareStart: prior.In(zone), CompareEnd: prior.AddDate(0, 0, days).In(zone),
			}
			stats, err := store.GetSiteStatsSections(ctx, params, SiteStatsSections{Chart: true})
			if err != nil || stats.Comparison == nil {
				t.Fatalf("missing filtered comparison: %v", err)
			}
			single, err := store.GetSiteOverviewStats(ctx, params)
			if err != nil {
				t.Fatal(err)
			}
			check := func(from time.Time, total int, points []api.ChartDataPoint) {
				t.Helper()
				want := truncToUnit(from, truncUnitForRange(params.Start, params.End))
				if total != 1 || len(points) == 0 || !points[0].Time.Equal(want) || points[0].Pageviews != 1 || points[0].Visitors != 1 {
					t.Fatalf("%d days at offset %d: expected one matching hit at %s, got %d total and %+v", days, offset, want, total, points)
				}
			}
			check(start, stats.TotalPageviews, stats.ChartData)
			check(prior, stats.Comparison.TotalPageviews, stats.Comparison.ChartData)
			check(start, single.TotalPageviews, single.ChartData)
		}
	}
}
