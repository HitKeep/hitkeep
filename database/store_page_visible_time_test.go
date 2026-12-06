package database

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func TestPageVisibleTimeRequiresScopedPageviewAndStoresMaximum(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, _, site := setupAppenderStore(t)
	pageID := uuid.New()
	sample := api.PageVisibleTimeSample{SiteID: site.ID, PageID: pageID}
	write := func(want []bool, samples ...api.PageVisibleTimeSample) {
		t.Helper()
		matched, err := store.applyPageVisibleTime(ctx, samples)
		if err != nil || !slices.Equal(matched, want) {
			t.Fatalf("apply page visible time: matched=%v want=%v err=%v", matched, want, err)
		}
	}
	assertCount := func(want int) {
		t.Helper()
		var count int
		if err := store.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM page_visible_time").Scan(&count); err != nil || count != want {
			t.Fatalf("visible time count=%d want=%d err=%v", count, want, err)
		}
	}
	assertMilliseconds := func(want int) {
		t.Helper()
		var ms int
		if err := store.DB().QueryRowContext(ctx, "SELECT visible_ms FROM page_visible_time WHERE site_id = ? AND page_id = ?", site.ID, pageID).Scan(&ms); err != nil || ms != want {
			t.Fatalf("visible ms=%d want=%d err=%v", ms, want, err)
		}
	}

	write([]bool{false}, sample)
	assertCount(0)
	hit := api.Hit{SiteID: site.ID, PageID: pageID, SessionID: uuid.New(), Path: "/", Timestamp: time.Now()}
	if err := store.CreateHit(ctx, &hit); err != nil {
		t.Fatalf("create hit: %v", err)
	}
	for _, invalid := range []api.PageVisibleTimeSample{
		{PageID: pageID}, {SiteID: site.ID},
		{SiteID: site.ID, PageID: pageID, VisibleMS: -1},
		{SiteID: site.ID, PageID: pageID, VisibleMS: api.MaxPageVisibleTimeMS + 1},
	} {
		if _, err := store.applyPageVisibleTime(ctx, []api.PageVisibleTimeSample{sample, invalid}); err == nil {
			t.Fatalf("accepted invalid sample %+v", invalid)
		}
	}
	manager := &TenantStoreManager{shared: store}
	for _, lock := range []*sync.Mutex{&store.lifecycleMu, &store.visibleTimeMu} {
		lock.Lock()
		matched, err := manager.ApplyPageVisibleTime(ctx, store, []api.PageVisibleTimeSample{sample})
		lock.Unlock()
		if err != nil || !slices.Equal(matched, []bool{false}) {
			t.Fatalf("busy store returned %v, %v", matched, err)
		}
	}
	assertCount(0)
	otherSite, err := store.CreateSite(ctx, site.UserID, "other-visible.example")
	if err != nil {
		t.Fatalf("create another site: %v", err)
	}
	otherSiteSample := api.PageVisibleTimeSample{SiteID: otherSite.ID, PageID: pageID, VisibleMS: 1000}
	write([]bool{true, false}, sample, otherSiteSample)
	assertMilliseconds(0)

	later := sample
	later.VisibleMS = api.MaxPageVisibleTimeMS
	write([]bool{true, true, true}, later, sample, later)
	write([]bool{true, true}, sample, later)
	assertCount(1)
	assertMilliseconds(api.MaxPageVisibleTimeMS)

	if _, err := store.ResetSiteStats(ctx, site.ID); err != nil {
		t.Fatalf("reset stats: %v", err)
	}
	write([]bool{false}, later)
	assertCount(0)
}

func BenchmarkApplyPageVisibleTime(b *testing.B) {
	benchmarkMixedPageVisibleTime(b)
	store := NewStore(":memory:")
	if err := store.Connect(); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = store.Close() })
	ctx := b.Context()
	if err := store.MigrateTenant(ctx); err != nil {
		b.Fatal(err)
	}
	siteID := uuid.New()
	if err := store.UpsertSiteMirror(ctx, &api.Site{ID: siteID, Domain: "benchmark.test"}); err != nil {
		b.Fatal(err)
	}
	if err := store.Exec(ctx, `
		INSERT INTO hits (site_id, page_id, session_id, timestamp, path)
		SELECT ?, uuid(), uuid(), now(), '/' FROM range(100000)
	`, siteID); err != nil {
		b.Fatal(err)
	}
	rows, err := store.DB().QueryContext(ctx, "SELECT page_id FROM hits LIMIT 64")
	if err != nil {
		b.Fatal(err)
	}
	defer rows.Close()
	var samples []api.PageVisibleTimeSample
	for rows.Next() {
		sample := api.PageVisibleTimeSample{SiteID: siteID}
		if err := rows.Scan(&sample.PageID); err != nil {
			b.Fatal(err)
		}
		samples = append(samples, sample)
	}
	if err := rows.Err(); err != nil {
		b.Fatal(err)
	}
	if len(samples) != 64 {
		b.Fatalf("expected 64 benchmark samples, got %d", len(samples))
	}

	b.Run("updates_64", func(b *testing.B) {
		for b.Loop() {
			for i := range samples {
				samples[i].VisibleMS++
			}
			if _, err := store.applyPageVisibleTime(ctx, samples); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("duplicates_64", func(b *testing.B) {
		for b.Loop() {
			if _, err := store.applyPageVisibleTime(ctx, samples); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func TestSessionKpiUsesVisibleTimeWithLegacyFallback(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, _, site := setupAppenderStore(t)
	start := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	hit := api.Hit{SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Path: "/", Timestamp: start}
	if err := store.CreateHit(ctx, &hit); err != nil {
		t.Fatal(err)
	}
	if _, err := store.applyPageVisibleTime(ctx, []api.PageVisibleTimeSample{{SiteID: site.ID, PageID: hit.PageID, VisibleMS: 45000}}); err != nil {
		t.Fatal(err)
	}
	params := api.AnalyticsParams{SiteID: site.ID, Start: start, End: start.Add(time.Hour), CompareStart: start, CompareEnd: start.Add(time.Hour)}
	check := func(want float64, n int) {
		t.Helper()
		stats, err := store.GetSiteStats(ctx, params)
		if err != nil {
			t.Fatal(err)
		}
		previous, err := store.GetComparisonStats(ctx, params)
		if err != nil {
			t.Fatal(err)
		}
		if stats.TotalPageviews != n || stats.AvgSessionDuration != want || previous.AvgSessionDuration != want {
			t.Fatalf("pageviews=%d current=%v comparison=%v", stats.TotalPageviews, stats.AvgSessionDuration, previous.AvgSessionDuration)
		}
	}
	check(45, 1)
	hit.ID = uuid.Nil
	hit.Timestamp = start.Add(time.Minute)
	if err := store.CreateHit(ctx, &hit); err != nil {
		t.Fatal(err)
	}
	check(45, 2)
	hit.SessionID = uuid.New()
	hit.PageID = uuid.New()
	for _, at := range []time.Time{start, start.Add(15 * time.Second)} {
		hit.ID = uuid.Nil
		hit.Timestamp = at
		if err := store.CreateHit(ctx, &hit); err != nil {
			t.Fatal(err)
		}
	}
	check(30, 4)
}

func TestVisibleTimeMediansUseIndividualFilteredViews(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, _, site := setupAppenderStore(t)
	now := time.Now().UTC().Truncate(time.Second)
	session := uuid.New()
	add := func(path string, age time.Duration, ms int) {
		t.Helper()
		hit := api.Hit{SiteID: site.ID, PageID: uuid.New(), SessionID: session, Path: path, Timestamp: now.Add(-age)}
		if err := store.CreateHit(ctx, &hit); err != nil {
			t.Fatal(err)
		}
		if _, err := store.applyPageVisibleTime(ctx, []api.PageVisibleTimeSample{{SiteID: site.ID, PageID: hit.PageID, VisibleMS: ms}}); err != nil {
			t.Fatal(err)
		}
	}
	add("/article", time.Minute, 0)
	add("/article", time.Minute, 42_000)
	add("/article", time.Minute, 43_000)
	session = uuid.New()
	add("/other", time.Minute, 72_000)
	add("/article", 6*time.Minute, 999_000)
	params := api.AnalyticsParams{SiteID: site.ID, Start: now.Add(-5 * time.Minute), End: now}
	stats, err := store.GetSiteStats(ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	if stats.MedianVisibleMS == nil || *stats.MedianVisibleMS != 42_500 || len(stats.TopVisibleTimePages) != 2 ||
		stats.TopVisibleTimePages[0].Path != "/other" || *stats.TopVisibleTimePages[1].MedianVisibleMS != 42_000 {
		t.Fatalf("unexpected five-minute medians: %v %+v", stats.MedianVisibleMS, stats.TopVisibleTimePages)
	}
	params.Filters = []api.Filter{{Type: "path", Value: "/article"}}
	stats, err = store.GetSiteStats(ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	if stats.MedianVisibleMS == nil || *stats.MedianVisibleMS != 42_000 || len(stats.TopVisibleTimePages) != 1 {
		t.Fatalf("unexpected path-filtered medians: %v %+v", stats.MedianVisibleMS, stats.TopVisibleTimePages)
	}

	goal := api.Goal{SiteID: site.ID, Name: "Read article", Type: "path", Value: "/article"}
	funnel := api.Funnel{SiteID: site.ID, Name: "Article journey", Steps: []api.FunnelStep{{Type: "path", Value: "/article"}, {Type: "path", Value: "/end"}}}
	if err := store.CreateGoal(ctx, &goal); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateFunnel(ctx, &funnel); err != nil {
		t.Fatal(err)
	}
	params.Filters = nil
	for _, cohort := range []struct{ goals, funnels []uuid.UUID }{{goals: []uuid.UUID{goal.ID}}, {funnels: []uuid.UUID{funnel.ID}}} {
		params.GoalIDs, params.FunnelIDs = cohort.goals, cohort.funnels
		stats, err := store.GetSiteStats(ctx, params)
		if err != nil {
			t.Fatal(err)
		}
		if stats.MedianVisibleMS == nil || *stats.MedianVisibleMS != 42_000 || len(stats.TopVisibleTimePages) != 1 {
			t.Fatalf("unexpected cohort medians for %+v: %v %+v", cohort, stats.MedianVisibleMS, stats.TopVisibleTimePages)
		}
	}
}
