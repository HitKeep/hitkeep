package database

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/aianalytics"
	"hitkeep/api"
	"hitkeep/importables"
)

func setupComparisonStore(t *testing.T) (*Store, uuid.UUID) {
	t.Helper()
	store := newSharedTestFixtureStore(t)

	userID, err := store.CreateUser(context.Background(), "cmp@example.com", "hashed")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	return store, userID
}

func TestSiteStatsPaidSignalSessions(t *testing.T) {
	t.Parallel()
	store, userID := setupComparisonStore(t)
	ctx := t.Context()
	site, err := store.CreateSite(ctx, userID, "paid-signal.example.com")
	if err != nil {
		t.Fatal(err)
	}
	otherSite, err := store.CreateSite(ctx, userID, "other-paid-signal.example.com")
	if err != nil {
		t.Fatal(err)
	}
	goal := &api.Goal{ID: uuid.New(), SiteID: site.ID, Name: "Only landing", Type: "path", Value: "/landing"}
	if err := store.CreateGoal(ctx, goal); err != nil {
		t.Fatal(err)
	}

	start := time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)
	current := start.Add(time.Hour)
	previous := start.Add(-2 * time.Hour)
	untagged, tagged, measured := uuid.New(), uuid.New(), uuid.New()
	hits := []*api.Hit{
		{SiteID: site.ID, SessionID: untagged, PageID: uuid.New(), Timestamp: current, Path: "/landing", PaidClick: new(true)},
		{SiteID: site.ID, SessionID: untagged, PageID: uuid.New(), Timestamp: current, Path: "/landing", PaidClick: new(true)},
		{SiteID: site.ID, SessionID: untagged, PageID: uuid.New(), Timestamp: current, Path: "/filtered", PaidClick: new(false)},
		{SiteID: site.ID, SessionID: tagged, PageID: uuid.New(), Timestamp: current, Path: "/filtered", PaidClick: new(true), UTMSource: new("search"), UTMCampaign: new("promotion")},
		{SiteID: site.ID, SessionID: measured, PageID: uuid.New(), Timestamp: current, Path: "/filtered", PaidClick: new(false)},
		{SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: current, Path: "/landing"},
		{SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: previous, Path: "/filtered", UTMSource: new("legacy")},
		{SiteID: otherSite.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: current, Path: "/filtered", PaidClick: new(true)},
	}
	if err := store.CreateHitsBulk(ctx, hits); err != nil {
		t.Fatal(err)
	}
	importDate := start.AddDate(0, 0, -3)
	sink, err := NewImportedDataSink(ctx, store, site.ID, uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	if err := sink.PutTraffic(ctx, importables.TrafficRow{Date: importDate, Visits: 3, Pageviews: 8, SourceFile: "imported_visitors.csv"}); err != nil {
		t.Fatal(err)
	}
	if err := sink.Flush(ctx); err != nil {
		t.Fatal(err)
	}

	params := api.AnalyticsParams{
		SiteID: site.ID, Start: start, End: start.AddDate(0, 0, 7).Add(-time.Second),
		CompareStart: start.AddDate(0, 0, -7), CompareEnd: start.Add(-time.Second),
	}
	for _, tc := range []struct {
		name         string
		filters      []api.Filter
		goalIDs      []uuid.UUID
		wantPaid     int
		wantMeasured int
		wantUTM      int
	}{
		{name: "all matching hits including those without UTM", wantPaid: 2, wantMeasured: 3, wantUTM: 1},
		{name: "path", filters: []api.Filter{{Type: "path", Value: "/filtered"}}, wantPaid: 1, wantMeasured: 3, wantUTM: 1},
		{name: "UTM", filters: []api.Filter{{Type: "utm_source", Value: "search"}}, wantPaid: 1, wantMeasured: 1, wantUTM: 1},
		{name: "goal session cohort", goalIDs: []uuid.UUID{goal.ID}, wantPaid: 1, wantMeasured: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params.Filters, params.GoalIDs = tc.filters, tc.goalIDs
			stats, err := store.GetSiteStatsSections(t.Context(), params, SiteStatsSections{})
			if err != nil {
				t.Fatal(err)
			}
			if stats.PaidSignalSessions != tc.wantPaid || stats.PaidSignalMeasuredSessions != tc.wantMeasured || stats.UTMSourceHits != tc.wantUTM {
				t.Fatalf("paid=%d measured=%d UTM source=%d, want %d, %d, %d", stats.PaidSignalSessions, stats.PaidSignalMeasuredSessions, stats.UTMSourceHits, tc.wantPaid, tc.wantMeasured, tc.wantUTM)
			}
			if len(stats.ChartData) != 0 || len(stats.TopUTMSources) != 0 {
				t.Fatal("KPI-only request returned optional sections")
			}
			comparison := stats.Comparison
			if comparison == nil || comparison.PaidSignalSessions != 0 || comparison.PaidSignalMeasuredSessions != 0 {
				t.Fatalf("expected comparison period with zero coverage, got %+v", comparison)
			}
			if tc.filters == nil && tc.goalIDs == nil && (comparison.TotalPageviews != 9 || comparison.UTMSourceHits != 1) {
				t.Fatalf("comparison should include historical and imported traffic: %+v", comparison)
			}
		})
	}
}

func TestGetSiteStatsComparison(t *testing.T) {
	t.Parallel()
	store, userID := setupComparisonStore(t)
	ctx := context.Background()

	site, err := store.CreateSite(ctx, userID, "comparison.example.com")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	now := time.Now().UTC()
	currentStart := now.AddDate(0, 0, -7)
	currentEnd := now
	previousStart := now.AddDate(0, 0, -14)
	previousEnd := now.AddDate(0, 0, -7)

	sessionCurrent := uuid.New()
	sessionPrevious := uuid.New()

	if err := store.CreateHit(ctx, &api.Hit{
		SiteID:    site.ID,
		SessionID: sessionCurrent,
		PageID:    uuid.New(),
		Timestamp: now.AddDate(0, 0, -3),
		Path:      "/current",
		PaidClick: new(false),
	}); err != nil {
		t.Fatalf("create current hit: %v", err)
	}

	if err := store.CreateHit(ctx, &api.Hit{
		SiteID:    site.ID,
		SessionID: sessionPrevious,
		PageID:    uuid.New(),
		Timestamp: now.AddDate(0, 0, -10),
		Path:      "/previous",
		PaidClick: new(true),
	}); err != nil {
		t.Fatalf("create previous hit: %v", err)
	}

	params := api.AnalyticsParams{
		SiteID:       site.ID,
		UserID:       userID,
		Start:        currentStart,
		End:          currentEnd,
		CompareStart: previousStart,
		CompareEnd:   previousEnd,
	}

	result, err := store.GetSiteStats(ctx, params)
	if err != nil {
		t.Fatalf("GetSiteStats: %v", err)
	}

	if result.Comparison == nil {
		t.Fatal("expected comparison stats, got nil")
	}
	if result.TotalPageviews != 1 {
		t.Errorf("expected 1 current pageview, got %d", result.TotalPageviews)
	}
	if result.Comparison.TotalPageviews != 1 {
		t.Errorf("expected 1 comparison pageview, got %d", result.Comparison.TotalPageviews)
	}
	if result.PaidSignalSessions != 0 || result.PaidSignalMeasuredSessions != 1 ||
		result.Comparison.PaidSignalSessions != 1 || result.Comparison.PaidSignalMeasuredSessions != 1 {
		t.Errorf("unexpected paid signal counts in current or comparison window: %+v", result)
	}
}

func TestGetSiteStatsNoComparison(t *testing.T) {
	t.Parallel()
	store, userID := setupComparisonStore(t)
	ctx := context.Background()

	site, err := store.CreateSite(ctx, userID, "nocompare.example.com")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	now := time.Now().UTC()
	params := api.AnalyticsParams{
		SiteID: site.ID,
		UserID: userID,
		Start:  now.AddDate(0, 0, -7),
		End:    now,
	}

	result, err := store.GetSiteStats(ctx, params)
	if err != nil {
		t.Fatalf("GetSiteStats: %v", err)
	}
	if result.Comparison != nil {
		t.Error("expected nil comparison when CompareStart is zero")
	}
}

func TestGetSiteStatsFiltersGoalConversionsToMatchingSessionCohort(t *testing.T) {
	t.Parallel()
	store, userID := setupComparisonStore(t)
	ctx := context.Background()

	site, err := store.CreateSite(ctx, userID, "filtered-goals.example.com")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	if err := store.CreateGoal(ctx, &api.Goal{
		SiteID: site.ID,
		Name:   "Reached signup",
		Type:   "path",
		Value:  "/signup",
	}); err != nil {
		t.Fatalf("create goal: %v", err)
	}

	now := time.Now().UTC()
	matchingSession := uuid.New()
	unmatchedSession := uuid.New()
	for _, hit := range []api.Hit{
		{SiteID: site.ID, SessionID: matchingSession, PageID: uuid.New(), Timestamp: now.Add(-4 * time.Hour), Path: "/pricing"},
		{SiteID: site.ID, SessionID: matchingSession, PageID: uuid.New(), Timestamp: now.Add(-3 * time.Hour), Path: "/signup"},
		{SiteID: site.ID, SessionID: unmatchedSession, PageID: uuid.New(), Timestamp: now.Add(-2 * time.Hour), Path: "/blog"},
		{SiteID: site.ID, SessionID: unmatchedSession, PageID: uuid.New(), Timestamp: now.Add(-time.Hour), Path: "/signup"},
	} {
		if err := store.CreateHit(ctx, &hit); err != nil {
			t.Fatalf("create hit %s: %v", hit.Path, err)
		}
	}

	stats, err := store.GetSiteStats(ctx, api.AnalyticsParams{
		SiteID: site.ID,
		UserID: userID,
		Start:  now.Add(-24 * time.Hour),
		End:    now,
		Filters: []api.Filter{
			{Type: "path", Value: "/pricing"},
		},
	})
	if err != nil {
		t.Fatalf("GetSiteStats: %v", err)
	}
	if stats.UniqueSessions != 1 {
		t.Fatalf("expected one session in the filtered cohort, got %d", stats.UniqueSessions)
	}
	if len(stats.Goals) != 1 {
		t.Fatalf("expected one goal, got %+v", stats.Goals)
	}
	if stats.Goals[0].Conversions != 1 {
		t.Fatalf("expected one conversion from the filtered session cohort, got %+v", stats.Goals[0])
	}
	if stats.Goals[0].ConversionRate != 100 {
		t.Fatalf("expected a 100%% conversion rate, got %+v", stats.Goals[0])
	}
}

func TestGetSiteStatsComparisonCurrentPeriodEmpty(t *testing.T) {
	t.Parallel()
	store, userID := setupComparisonStore(t)
	ctx := context.Background()

	site, err := store.CreateSite(ctx, userID, "cmp-empty.example.com")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	now := time.Now().UTC()
	currentStart := now.AddDate(0, 0, -7)
	currentEnd := now
	previousStart := now.AddDate(0, 0, -14)
	previousEnd := now.AddDate(0, 0, -7)

	// Only a hit in the previous window; current period should show zero pageviews.
	if err := store.CreateHit(ctx, &api.Hit{
		SiteID:    site.ID,
		SessionID: uuid.New(),
		PageID:    uuid.New(),
		Timestamp: now.AddDate(0, 0, -10),
		Path:      "/old-page",
	}); err != nil {
		t.Fatalf("create previous hit: %v", err)
	}

	params := api.AnalyticsParams{
		SiteID:       site.ID,
		UserID:       userID,
		Start:        currentStart,
		End:          currentEnd,
		CompareStart: previousStart,
		CompareEnd:   previousEnd,
	}

	result, err := store.GetSiteStats(ctx, params)
	if err != nil {
		t.Fatalf("GetSiteStats: %v", err)
	}

	if result.Comparison == nil {
		t.Fatal("expected comparison stats even when current period is empty")
	}
	if result.TotalPageviews != 0 {
		t.Errorf("expected 0 current pageviews, got %d", result.TotalPageviews)
	}
	if result.Comparison.TotalPageviews != 1 {
		t.Errorf("expected 1 comparison pageview, got %d", result.Comparison.TotalPageviews)
	}
}

func TestGetSiteStatsComparisonBothPeriodsPopulated(t *testing.T) {
	t.Parallel()
	store, userID := setupComparisonStore(t)
	ctx := context.Background()

	site, err := store.CreateSite(ctx, userID, "cmp-both.example.com")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	now := time.Now().UTC()
	currentStart := now.AddDate(0, 0, -7)
	currentEnd := now
	previousStart := now.AddDate(0, 0, -14)
	previousEnd := now.AddDate(0, 0, -7)

	sessionA := uuid.New()
	sessionB := uuid.New()

	// Two hits in the current period across the same session.
	for _, path := range []string{"/home", "/about"} {
		if err := store.CreateHit(ctx, &api.Hit{
			SiteID:    site.ID,
			SessionID: sessionA,
			PageID:    uuid.New(),
			Timestamp: now.AddDate(0, 0, -2),
			Path:      path,
		}); err != nil {
			t.Fatalf("create current hit %s: %v", path, err)
		}
	}

	// One hit in the previous period on a different session.
	if err := store.CreateHit(ctx, &api.Hit{
		SiteID:    site.ID,
		SessionID: sessionB,
		PageID:    uuid.New(),
		Timestamp: now.AddDate(0, 0, -9),
		Path:      "/landing",
	}); err != nil {
		t.Fatalf("create previous hit: %v", err)
	}

	params := api.AnalyticsParams{
		SiteID:       site.ID,
		UserID:       userID,
		Start:        currentStart,
		End:          currentEnd,
		CompareStart: previousStart,
		CompareEnd:   previousEnd,
	}

	result, err := store.GetSiteStats(ctx, params)
	if err != nil {
		t.Fatalf("GetSiteStats: %v", err)
	}

	if result.Comparison == nil {
		t.Fatal("expected comparison stats, got nil")
	}
	if result.TotalPageviews != 2 {
		t.Errorf("expected 2 current pageviews, got %d", result.TotalPageviews)
	}
	if result.Comparison.TotalPageviews != 1 {
		t.Errorf("expected 1 comparison pageview, got %d", result.Comparison.TotalPageviews)
	}
}

func TestGetSiteStatsIncludesLandingAndExitPages(t *testing.T) {
	t.Parallel()
	store, userID := setupComparisonStore(t)
	ctx := context.Background()

	site, err := store.CreateSite(ctx, userID, "pages.example.com")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	base := time.Date(2026, 3, 14, 12, 0, 0, 0, time.UTC)
	sessionA := uuid.New()
	sessionB := uuid.New()
	sessionC := uuid.New()

	for _, hit := range []struct {
		sessionID uuid.UUID
		path      string
		timestamp time.Time
		language  string
	}{
		{sessionID: sessionA, path: "/home", timestamp: base.Add(-6 * time.Hour), language: "de-DE"},
		{sessionID: sessionA, path: "/pricing", timestamp: base.Add(-5 * time.Hour), language: "de-DE"},
		{sessionID: sessionA, path: "/signup", timestamp: base.Add(-4 * time.Hour), language: "de-DE"},
		{sessionID: sessionB, path: "/blog", timestamp: base.Add(-3 * time.Hour), language: "en-US"},
		{sessionID: sessionB, path: "/pricing", timestamp: base.Add(-2 * time.Hour), language: "en-US"},
		{sessionID: sessionC, path: "/home", timestamp: base.Add(-90 * time.Minute), language: "de-AT"},
	} {
		language := hit.language
		if err := store.CreateHit(ctx, &api.Hit{
			SiteID:    site.ID,
			SessionID: hit.sessionID,
			PageID:    uuid.New(),
			Timestamp: hit.timestamp,
			Path:      hit.path,
			Language:  &language,
		}); err != nil {
			t.Fatalf("create hit %s: %v", hit.path, err)
		}
	}

	result, err := store.GetSiteStats(ctx, api.AnalyticsParams{
		SiteID: site.ID,
		UserID: userID,
		Start:  base.Add(-24 * time.Hour),
		End:    base,
	})
	if err != nil {
		t.Fatalf("GetSiteStats: %v", err)
	}

	if len(result.TopPages) < 2 {
		t.Fatalf("expected top pages, got %v", result.TopPages)
	}
	if !containsMetric(result.TopPages, "/home", 2) {
		t.Fatalf("expected /home with 2 pageviews in top pages, got %+v", result.TopPages)
	}
	if !containsMetric(result.TopPages, "/pricing", 2) {
		t.Fatalf("expected /pricing with 2 pageviews in top pages, got %+v", result.TopPages)
	}
	if result.TopLandingPages[0].Name != "/home" || result.TopLandingPages[0].Value != 2 {
		t.Fatalf("expected /home as top landing page with 2 sessions, got %+v", result.TopLandingPages[0])
	}
	if result.TopLandingPages[1].Name != "/blog" || result.TopLandingPages[1].Value != 1 {
		t.Fatalf("expected /blog as second landing page, got %+v", result.TopLandingPages[1])
	}
	if result.TopExitPages[0].Name != "/home" || result.TopExitPages[0].Value != 1 {
		t.Fatalf("expected /home as first exit page by alphabetical tiebreak, got %+v", result.TopExitPages[0])
	}
	if result.TopExitPages[1].Name != "/pricing" || result.TopExitPages[1].Value != 1 {
		t.Fatalf("expected /pricing as second exit page, got %+v", result.TopExitPages[1])
	}
	if result.TopExitPages[2].Name != "/signup" || result.TopExitPages[2].Value != 1 {
		t.Fatalf("expected /signup as third exit page, got %+v", result.TopExitPages[2])
	}
	if len(result.TopLanguages) < 2 {
		t.Fatalf("expected top languages, got %+v", result.TopLanguages)
	}
	if result.TopLanguages[0].Name != "de" || result.TopLanguages[0].Value != 4 {
		t.Fatalf("expected top language de with 4 hits, got %+v", result.TopLanguages[0])
	}
	if result.TopLanguages[1].Name != "en" || result.TopLanguages[1].Value != 2 {
		t.Fatalf("expected second language en with 2 hits, got %+v", result.TopLanguages[1])
	}
}

func TestGetSiteStatsIncludesConfiguredFunnels(t *testing.T) {
	t.Parallel()
	store, userID := setupComparisonStore(t)
	ctx := context.Background()

	site, err := store.CreateSite(ctx, userID, "funnels.example.com")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	if err := store.CreateFunnel(ctx, &api.Funnel{
		SiteID: site.ID,
		Name:   "Signup funnel",
		Steps: []api.FunnelStep{
			{Type: "path", Value: "/pricing"},
			{Type: "event", Value: "signup_completed"},
		},
	}); err != nil {
		t.Fatalf("create funnel: %v", err)
	}

	base := time.Date(2026, 3, 14, 12, 0, 0, 0, time.UTC)
	stats, err := store.GetSiteStats(ctx, api.AnalyticsParams{
		SiteID: site.ID,
		UserID: userID,
		Start:  base.Add(-24 * time.Hour),
		End:    base.Add(24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("GetSiteStats: %v", err)
	}

	if len(stats.Funnels) != 1 {
		t.Fatalf("expected configured funnel in site stats, got %+v", stats.Funnels)
	}
	if stats.Funnels[0].Name != "Signup funnel" {
		t.Fatalf("expected Signup funnel in site stats, got %+v", stats.Funnels[0])
	}
	if len(stats.Funnels[0].Steps) != 2 {
		t.Fatalf("expected funnel steps in site stats, got %+v", stats.Funnels[0].Steps)
	}
}

func TestGetSiteStatsLandingAndExitUseFullSessionBoundaries(t *testing.T) {
	t.Parallel()
	store, userID := setupComparisonStore(t)
	ctx := context.Background()

	site, err := store.CreateSite(ctx, userID, "session-boundaries.example.com")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	base := time.Date(2026, 3, 14, 12, 0, 0, 0, time.UTC)
	sessionID := uuid.New()

	for _, hit := range []struct {
		path      string
		timestamp time.Time
	}{
		{path: "/campaign", timestamp: base.Add(-49 * time.Hour)},
		{path: "/pricing", timestamp: base.Add(-2 * time.Hour)},
		{path: "/checkout", timestamp: base.Add(2 * time.Hour)},
	} {
		if err := store.CreateHit(ctx, &api.Hit{
			SiteID:    site.ID,
			SessionID: sessionID,
			PageID:    uuid.New(),
			Timestamp: hit.timestamp,
			Path:      hit.path,
		}); err != nil {
			t.Fatalf("create hit %s: %v", hit.path, err)
		}
	}

	result, err := store.GetSiteStats(ctx, api.AnalyticsParams{
		SiteID: site.ID,
		UserID: userID,
		Start:  base.Add(-24 * time.Hour),
		End:    base,
	})
	if err != nil {
		t.Fatalf("GetSiteStats: %v", err)
	}

	if len(result.TopPages) != 1 || result.TopPages[0].Name != "/pricing" {
		t.Fatalf("expected only in-range top page /pricing, got %+v", result.TopPages)
	}
	if len(result.TopLandingPages) != 1 || result.TopLandingPages[0].Name != "/campaign" {
		t.Fatalf("expected landing page from full session boundary, got %+v", result.TopLandingPages)
	}
	if len(result.TopExitPages) != 1 || result.TopExitPages[0].Name != "/checkout" {
		t.Fatalf("expected exit page from full session boundary, got %+v", result.TopExitPages)
	}
}

func TestGetSiteStatsIncludesAIDimensions(t *testing.T) {
	t.Parallel()
	store, userID := setupComparisonStore(t)
	ctx := context.Background()

	site, err := store.CreateSite(ctx, userID, "ai-dimensions.example.com")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	base := time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC)
	sessionA := uuid.New()
	sessionB := uuid.New()
	sessionC := uuid.New()
	sessionD := uuid.New()
	sessionE := uuid.New()
	previousBotSession := uuid.New()
	previousSourceSession := uuid.New()

	chatGPTRef := "https://chatgpt.com/share/abc"
	perplexityRef := "https://www.perplexity.ai/page/example"
	falsePositiveYouRef := "https://thankyou.com/pricing"
	falsePositiveArcRef := "https://sparc.net/docs"
	gptBotUA := "Mozilla/5.0 (compatible; GPTBot/1.0; +https://openai.com/gptbot)"
	claudeBotUA := "Mozilla/5.0 (compatible; ClaudeBot/1.0; +https://www.anthropic.com/claudebot)"
	falsePositiveDeepSeekUA := "Mozilla/5.0 (compatible; DeepSeekBrowser/1.0; +https://example.com/bot)"
	chromeUA := "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/136.0.0.0 Safari/537.36"

	for _, hit := range []api.Hit{
		{
			SiteID:    site.ID,
			SessionID: sessionA,
			PageID:    uuid.New(),
			Timestamp: base.Add(-6 * time.Hour),
			Path:      "/docs/ai",
			UserAgent: &gptBotUA,
		},
		{
			SiteID:    site.ID,
			SessionID: sessionA,
			PageID:    uuid.New(),
			Timestamp: base.Add(-5 * time.Hour),
			Path:      "/docs/ai/setup",
			UserAgent: &gptBotUA,
		},
		{
			SiteID:    site.ID,
			SessionID: sessionB,
			PageID:    uuid.New(),
			Timestamp: base.Add(-4 * time.Hour),
			Path:      "/pricing",
			UserAgent: &claudeBotUA,
		},
		{
			SiteID:    site.ID,
			SessionID: sessionC,
			PageID:    uuid.New(),
			Timestamp: base.Add(-3 * time.Hour),
			Path:      "/blog/hitkeep-ai",
			Referrer:  &chatGPTRef,
			UserAgent: &chromeUA,
		},
		{
			SiteID:    site.ID,
			SessionID: sessionC,
			PageID:    uuid.New(),
			Timestamp: base.Add(-2 * time.Hour),
			Path:      "/docs/case-study",
			Referrer:  &chatGPTRef,
			UserAgent: &chromeUA,
		},
		{
			SiteID:    site.ID,
			SessionID: uuid.New(),
			PageID:    uuid.New(),
			Timestamp: base.Add(-90 * time.Minute),
			Path:      "/compare",
			Referrer:  &perplexityRef,
			UserAgent: &chromeUA,
		},
		{
			SiteID:    site.ID,
			SessionID: sessionD,
			PageID:    uuid.New(),
			Timestamp: base.Add(-70 * time.Minute),
			Path:      "/thank-you",
			Referrer:  &falsePositiveYouRef,
			UserAgent: &chromeUA,
		},
		{
			SiteID:    site.ID,
			SessionID: sessionD,
			PageID:    uuid.New(),
			Timestamp: base.Add(-65 * time.Minute),
			Path:      "/thank-you/details",
			Referrer:  &falsePositiveArcRef,
			UserAgent: &chromeUA,
		},
		{
			SiteID:    site.ID,
			SessionID: sessionE,
			PageID:    uuid.New(),
			Timestamp: base.Add(-50 * time.Minute),
			Path:      "/deepseek-browser",
			UserAgent: &falsePositiveDeepSeekUA,
		},
		// Comparison window: one AI bot hit and one AI-referred session.
		{
			SiteID:    site.ID,
			SessionID: previousBotSession,
			PageID:    uuid.New(),
			Timestamp: base.Add(-30 * time.Hour),
			Path:      "/docs/ai",
			UserAgent: &gptBotUA,
		},
		{
			SiteID:    site.ID,
			SessionID: previousSourceSession,
			PageID:    uuid.New(),
			Timestamp: base.Add(-29 * time.Hour),
			Path:      "/blog/hitkeep-ai",
			Referrer:  &chatGPTRef,
			UserAgent: &chromeUA,
		},
	} {
		if err := store.CreateHit(ctx, &hit); err != nil {
			t.Fatalf("create hit %s: %v", hit.Path, err)
		}
	}

	result, err := store.GetSiteStats(ctx, api.AnalyticsParams{
		SiteID:       site.ID,
		UserID:       userID,
		Start:        base.Add(-24 * time.Hour),
		End:          base,
		CompareStart: base.Add(-48 * time.Hour),
		CompareEnd:   base.Add(-24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("GetSiteStats: %v", err)
	}

	if result.AIBotHits != 3 {
		t.Fatalf("expected 3 AI bot hits, got %d", result.AIBotHits)
	}
	if result.AISourceVisits != 2 {
		t.Fatalf("expected 2 AI source visits, got %d", result.AISourceVisits)
	}
	if !containsMetric(result.TopAIBots, "GPTBot", 2) {
		t.Fatalf("expected GPTBot with 2 hits, got %+v", result.TopAIBots)
	}
	if !containsMetric(result.TopAIBots, "ClaudeBot", 1) {
		t.Fatalf("expected ClaudeBot with 1 hit, got %+v", result.TopAIBots)
	}
	if !containsMetric(result.TopAISources, "ChatGPT", 1) {
		t.Fatalf("expected ChatGPT with 1 session, got %+v", result.TopAISources)
	}
	if !containsMetric(result.TopAISources, "Perplexity", 1) {
		t.Fatalf("expected Perplexity with 1 session, got %+v", result.TopAISources)
	}
	// GPTBot and ClaudeBot are both training crawlers in the master list.
	if !containsMetric(result.TopAIBotCategories, aianalytics.CategoryTrainingCrawler, 3) {
		t.Fatalf("expected %s with 3 hits, got %+v", aianalytics.CategoryTrainingCrawler, result.TopAIBotCategories)
	}
	trainingBots := result.TopAIBotsByCategory[aianalytics.CategoryTrainingCrawler]
	if !containsMetric(trainingBots, "GPTBot", 2) || !containsMetric(trainingBots, "ClaudeBot", 1) {
		t.Fatalf("expected GPTBot(2) and ClaudeBot(1) in %s breakdown, got %+v", aianalytics.CategoryTrainingCrawler, trainingBots)
	}
	if len(result.TopAIBotsByCategory[aianalytics.CategoryAssistant]) != 0 {
		t.Fatalf("expected no assistants in breakdown, got %+v", result.TopAIBotsByCategory[aianalytics.CategoryAssistant])
	}

	// The comparison window carries the same AI aggregates so the dashboard can
	// render AI deltas without a second full stats query.
	if result.Comparison == nil {
		t.Fatal("expected comparison stats, got nil")
	}
	if result.Comparison.AIBotHits != 1 {
		t.Fatalf("expected 1 comparison AI bot hit, got %d", result.Comparison.AIBotHits)
	}
	if result.Comparison.AISourceVisits != 1 {
		t.Fatalf("expected 1 comparison AI source visit, got %d", result.Comparison.AISourceVisits)
	}
}

func TestGetSiteStatsIncludesGeoNetworkDimensions(t *testing.T) {
	t.Parallel()
	store, userID := setupComparisonStore(t)
	ctx := context.Background()

	site, err := store.CreateSite(ctx, userID, "geo-network.example.com")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	base := time.Date(2026, 3, 18, 12, 0, 0, 0, time.UTC)
	region := "California"
	city := "Mountain View"
	provider := "Google LLC"
	asnOrg := "Google LLC"
	asn := 15169
	otherCity := "Berlin"
	otherProvider := "Deutsche Telekom AG"
	otherASNOrg := "Deutsche Telekom AG"
	otherASN := 3320

	for _, hit := range []api.Hit{
		{SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: base.Add(-2 * time.Hour), Path: "/a", Region: &region, City: &city, Provider: &provider, ASN: &asn, ASNOrg: &asnOrg},
		{SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: base.Add(-time.Hour), Path: "/b", Region: &region, City: &city, Provider: &provider, ASN: &asn, ASNOrg: &asnOrg},
		{SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: base.Add(-30 * time.Minute), Path: "/c", City: &otherCity, Provider: &otherProvider, ASN: &otherASN, ASNOrg: &otherASNOrg},
	} {
		if err := store.CreateHit(ctx, &hit); err != nil {
			t.Fatalf("create hit %s: %v", hit.Path, err)
		}
	}

	result, err := store.GetSiteStats(ctx, api.AnalyticsParams{
		SiteID: site.ID,
		UserID: userID,
		Start:  base.Add(-24 * time.Hour),
		End:    base,
	})
	if err != nil {
		t.Fatalf("GetSiteStats: %v", err)
	}

	if !containsMetric(result.TopCities, "Mountain View", 2) {
		t.Fatalf("expected Mountain View with 2 hits, got %+v", result.TopCities)
	}
	if !containsMetric(result.TopProviders, "Google LLC", 2) {
		t.Fatalf("expected Google LLC with 2 hits, got %+v", result.TopProviders)
	}
	if !containsMetric(result.TopASNs, "AS15169 Google LLC", 2) {
		t.Fatalf("expected AS15169 Google LLC with 2 hits, got %+v", result.TopASNs)
	}

	filtered, err := store.GetSiteStats(ctx, api.AnalyticsParams{
		SiteID:  site.ID,
		UserID:  userID,
		Start:   base.Add(-24 * time.Hour),
		End:     base,
		Filters: []api.Filter{{Type: "provider", Value: "Google LLC"}},
	})
	if err != nil {
		t.Fatalf("GetSiteStats with provider filter: %v", err)
	}
	if filtered.TotalPageviews != 2 {
		t.Fatalf("expected provider filter to return 2 pageviews, got %d", filtered.TotalPageviews)
	}
}

func containsMetric(metrics []api.MetricStat, name string, value int) bool {
	for _, metric := range metrics {
		if metric.Name == name && metric.Value == value {
			return true
		}
	}
	return false
}

func TestFilteredGoalSeriesKeepsUTCGrid(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, _, site := setupAppenderStore(t)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	goal := api.Goal{SiteID: site.ID, Name: "Land", Type: "path", Value: "/start"}
	if err := store.CreateGoal(ctx, &goal); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateHit(ctx, &api.Hit{
		SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Path: goal.Value,
		Timestamp: start.Add(time.Minute), Provider: new("Example Network"),
	}); err != nil {
		t.Fatal(err)
	}
	for _, offset := range []int{0, 5*3600 + 45*60, -7 * 3600} {
		zone := time.FixedZone("client", offset)
		for _, days := range []int{4, 366} {
			p := api.AnalyticsParams{
				SiteID: site.ID, Start: start.In(zone), End: start.AddDate(0, 0, days).In(zone),
				Filters: []api.Filter{{Type: "provider", Value: "Example Network"}},
			}
			points, err := store.GetGoalTimeseries(ctx, p, []uuid.UUID{goal.ID})
			if err != nil || len(points) == 0 || !points[0].Time.Equal(start) || points[0].Conversions != 1 {
				t.Fatalf("offset %d over %d days: want 1 conversion at %s, got %+v, err=%v", offset, days, start, points, err)
			}
		}
	}
}
