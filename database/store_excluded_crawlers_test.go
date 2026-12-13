package database

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestExcludedCrawlersConcurrentWritesAndSiteLifecycle(t *testing.T) {
	t.Parallel()
	s := newSharedTestFixtureStore(t)
	ctx := t.Context()
	owner, err := s.CreateUser(ctx, "owner@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	site, err := s.CreateSite(ctx, owner, "crawler.example")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateSite(ctx, owner, "other.example")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC()
	for _, p := range []string{"", "GPTBot/1.0", "ChatGPT-User", "unknown", "Mozilla/5.0; OAI-SearchBot/1.4"} {
		if err := s.RecordExcludedCrawler(ctx, site.ID, p, ExcludedPageview); err == nil {
			t.Errorf("accepted out-of-catalog product %q", p)
		}
	}
	if err := s.RecordExcludedCrawler(ctx, site.ID, "GPTBot", excludedSignalCount); err == nil {
		t.Fatal("accepted invalid signal")
	}

	var wg sync.WaitGroup
	for i := range 64 {
		wg.Go(func() {
			signal := ExcludedCrawlerSignal(i % 4)
			if err := s.RecordExcludedCrawler(ctx, site.ID, "GPTBot", signal); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if err := s.RecordExcludedCrawler(ctx, other.ID, "OAI-SearchBot", ExcludedPageview); err != nil {
		t.Fatal(err)
	}
	report, err := s.GetExcludedCrawlers(ctx, site.ID, start, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var totals crawlerCounts
	for _, r := range report.Rows {
		if r.Product != "GPTBot" {
			t.Fatalf("unexpected product %q", r.Product)
		}
		totals[ExcludedPageview] += r.Pageviews
		totals[ExcludedEvent] += r.Events
		totals[ExcludedWebVitals] += r.WebVitals
		totals[ExcludedVisibleTime] += r.VisibleTime
	}
	if totals != (crawlerCounts{16, 16, 16, 16}) {
		t.Fatalf("unexpected concurrent counts: %v", totals)
	}
	assertTableCount(t, ctx, s, "hits", "site_id", site.ID, 0)
	assertTableCount(t, ctx, s, "events", "site_id", site.ID, 0)
	assertTableCount(t, ctx, s, "site_activity_summary", "site_id", site.ID, 0)

	reset, err := s.ResetSiteStats(ctx, site.ID)
	if err != nil || !slices.Contains(reset.FamiliesCleared, "ai") {
		t.Fatalf("reset: %+v, %v", reset, err)
	}
	assertTableCount(t, ctx, s, "excluded_crawlers", "site_id", site.ID, 0)
	assertTableCount(t, ctx, s, "excluded_crawlers", "site_id", other.ID, 1)
	if err := s.DeleteSite(ctx, other.ID); err != nil {
		t.Fatal(err)
	}
	// A delayed counter reaching the writer after deletion cannot recreate data.
	if err := s.RecordExcludedCrawler(ctx, other.ID, "OAI-SearchBot", ExcludedPageview); err != nil {
		t.Fatal(err)
	}
	assertTableCount(t, ctx, s, "excluded_crawlers", "site_id", other.ID, 0)
}

func TestExcludedCrawlersUTCRangeAndRetention(t *testing.T) {
	t.Parallel()
	s := newSharedTestFixtureStore(t)
	ctx := t.Context()
	siteID, _, _ := seedSiteData(t, ctx, s)
	now := time.Now().UTC().Truncate(24 * time.Hour)
	day := func(daysAgo int) string { return now.AddDate(0, 0, -daysAgo).Format(time.DateOnly) }
	if err := s.Exec(ctx, "UPDATE sites SET data_retention_days = 0 WHERE id = ?", siteID); err != nil {
		t.Fatal(err)
	}
	batch := map[crawlerKey]crawlerCounts{
		{siteID, day(90), "GPTBot"}:       {100, 0, 0, 0},
		{siteID, day(89), "GPTBot"}:       {1, 0, 0, 0},
		{siteID, day(2), "OAI-SearchBot"}: {2, 3, 4, 5},
		{siteID, day(2), "GPTBot"}:        {3, 0, 0, 0},
		{siteID, day(0), "GPTBot"}:        {4, 0, 0, 0},
	}
	if err := s.writeExcludedCrawlers(ctx, batch); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetExcludedCrawlers(ctx, siteID, now.AddDate(0, 0, -90), now); !errors.Is(err, ErrExcludedCrawlerRange) {
		t.Fatalf("91-day interval error: %v", err)
	}
	check := func(from, to time.Time, want ...ExcludedCrawlerDay) {
		t.Helper()
		got, err := s.GetExcludedCrawlers(ctx, siteID, from, to)
		if err != nil || got.Rows == nil || !slices.Equal(got.Rows, want) {
			t.Fatalf("got %+v, %v, want %v", got, err, want)
		}
	}
	start := now.AddDate(0, 0, -89)
	check(start.AddDate(0, 0, -1), start.AddDate(0, 0, -1))
	check(start, now,
		ExcludedCrawlerDay{day(89), "GPTBot", 1, 0, 0, 0},
		ExcludedCrawlerDay{day(2), "GPTBot", 3, 0, 0, 0},
		ExcludedCrawlerDay{day(2), "OAI-SearchBot", 2, 3, 4, 5},
		ExcludedCrawlerDay{day(0), "GPTBot", 4, 0, 0, 0})
	if err := s.pruneExcludedCrawlers(ctx, now); err != nil {
		t.Fatal(err)
	}
	assertTableCount(t, ctx, s, "excluded_crawlers", "site_id", siteID, 4)
	if err := s.Exec(ctx, "UPDATE sites SET data_retention_days = 1 WHERE id = ?", siteID); err != nil {
		t.Fatal(err)
	}
	// A shorter policy applies immediately, even before physical cleanup.
	check(start, now.In(time.FixedZone("west", -8*60*60)), ExcludedCrawlerDay{day(0), "GPTBot", 4, 0, 0, 0})
	if err := s.pruneExcludedCrawlers(ctx, now); err != nil {
		t.Fatal(err)
	}
	assertTableCount(t, ctx, s, "excluded_crawlers", "site_id", siteID, 1)
}

func TestExcludedCrawlerPendingResetScopeAndBound(t *testing.T) {
	s := NewStore("")
	site := uuid.New()
	pending := &crawlerBatch{counts: make(map[crawlerKey]crawlerCounts)}
	for range maxPendingCrawlerKeys - 1 {
		pending.counts[crawlerKey{uuid.New(), "2026-11-01", "GPTBot"}] = crawlerCounts{1}
	}
	pending.counts[crawlerKey{site, "2026-11-01", "GPTBot"}] = crawlerCounts{1}
	s.excludedCrawlers.pending = pending
	if err := s.RecordExcludedCrawler(t.Context(), uuid.New(), "GPTBot", ExcludedEvent); err == nil {
		t.Fatal("accepted new key on saturated batch")
	}
	s.excludedCrawlers.forgetPending(site)
	if len(pending.counts) != maxPendingCrawlerKeys-1 {
		t.Fatalf("pending keys after scoped reset: %d", len(pending.counts))
	}
}
