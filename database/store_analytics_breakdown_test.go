package database

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func TestSiteStatsSectionsAndAgentBreakdowns(t *testing.T) {
	ctx := context.Background()
	store := NewStore(":memory:")
	if err := store.Connect(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	userID, err := store.CreateUser(ctx, "sections@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, userID, "sections.example")
	if err != nil {
		t.Fatal(err)
	}
	safari := "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Safari/605.1.15"
	gptBot := "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; GPTBot/1.2; +https://openai.com/gptbot)"
	at := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	sharedSession := uuid.New()
	sessions := []uuid.UUID{sharedSession, sharedSession, uuid.New(), uuid.New()}
	for i, agent := range []string{safari, safari + " patch", safari, gptBot} {
		if err := store.CreateHit(ctx, &api.Hit{SiteID: site.ID, SessionID: sessions[i], PageID: uuid.New(), Timestamp: at.Add(time.Duration(i) * time.Minute), Path: "/", UserAgent: &agent}); err != nil {
			t.Fatal(err)
		}
	}
	params := api.AnalyticsParams{SiteID: site.ID, Start: at.Add(-time.Hour), End: at.Add(time.Hour)}

	kpis, err := store.GetSiteStatsSections(ctx, params, SiteStatsSections{})
	if err != nil {
		t.Fatal(err)
	}
	if kpis.TotalPageviews != 4 || len(kpis.TopPages) != 0 || len(kpis.TopLandingPages) != 0 || len(kpis.ChartData) != 0 {
		t.Fatalf("KPI-only stats = %+v", kpis)
	}
	full, err := store.GetSiteStats(ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	if full.TotalPageviews != 4 || len(full.TopPages) != 1 || len(full.TopBrowsers) == 0 || full.AIBotHits != 1 {
		t.Fatalf("full stats = %+v", full)
	}

	bots, err := store.GetDimensionBreakdown(ctx, params, "ai_bot", 10)
	if err != nil {
		t.Fatal(err)
	}
	// Non-agent traffic has no AI agent name and is left out.
	if len(bots) != 1 || bots[0].Pageviews != 1 || bots[0].Name != full.TopAIBots[0].Name {
		t.Fatalf("ai_bot breakdown = %+v, overview top AI bots = %+v", bots, full.TopAIBots)
	}
	browsers, err := store.GetDimensionBreakdown(ctx, params, "browser", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(browsers) != 1 || browsers[0].Pageviews != 3 || browsers[0].Visitors != 2 {
		t.Fatalf("browser breakdown = %+v", browsers)
	}
	// Compare one day with an unrelated week using compatible daily buckets.
	params.Start, params.End = at.Truncate(24*time.Hour), at.Truncate(24*time.Hour).Add(24*time.Hour-time.Millisecond)
	params.CompareStart, params.CompareEnd = params.Start.AddDate(0, -1, 0), params.End.AddDate(0, -1, 6)
	report, err := store.GetSiteStatsSections(ctx, params, SiteStatsSections{Chart: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.TotalPageviews != 4 || len(report.ChartData) != 1 || report.Comparison == nil || len(report.Comparison.ChartData) != 7 {
		t.Fatalf("arbitrary comparison: current=%v, comparison=%+v", report.ChartData, report.Comparison)
	}
}

func TestDimensionBreakdownPage(t *testing.T) {
	ctx := t.Context()
	store := NewStore(":memory:")
	if err := store.Connect(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	user, err := store.CreateUser(ctx, "pages@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, user, "example.com")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Truncate(time.Hour)
	for _, entry := range []string{"/Entry_%A", "/Entry!B", "/Other"} {
		session := uuid.New()
		for i, path := range []string{entry, "/match", "/done"} {
			if err := store.CreateHit(ctx, &api.Hit{SiteID: site.ID, SessionID: session, PageID: uuid.New(), Timestamp: start.Add(time.Duration(i) * time.Hour), Path: path}); err != nil {
				t.Fatal(err)
			}
		}
	}
	params := api.AnalyticsParams{SiteID: site.ID, Start: start.Add(time.Hour), End: start.Add(time.Hour + time.Minute), Filters: []api.Filter{{Type: "path", Value: "/match"}}}
	for _, tc := range []struct {
		dimension, search string
		offset, total     int
		name              string
		views             int
	}{
		{"landing", "entry", 1, 2, "/Entry_%A", 1},
		{"landing", "_%", 0, 1, "/Entry_%A", 1},
		{"landing", "!", 0, 1, "/Entry!B", 1},
		{"landing", "entry", 9, 2, "", 0},
		{"exit", "done", 0, 1, "/done", 3},
		{"page", "", 0, 1, "/match", 3},
	} {
		page, err := store.GetDimensionBreakdownPage(ctx, params, tc.dimension, tc.search, "", "", 1, tc.offset)
		if err != nil {
			t.Fatal(err)
		}
		if page.Total != tc.total || (tc.name == "" && len(page.Items) != 0) || (tc.name != "" && (len(page.Items) != 1 || page.Items[0] != (api.DimensionStat{Name: tc.name, Pageviews: tc.views, Visitors: tc.views}))) {
			t.Fatalf("%+v: got %+v", tc, page)
		}
	}

	sortedDesc, err := store.GetDimensionBreakdownPage(ctx, params, "landing", "", "name", "desc", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(sortedDesc.Items) != 3 || sortedDesc.Items[0].Name != "/Other" || sortedDesc.Items[2].Name != "/Entry!B" {
		t.Fatalf("expected name desc order, got %+v", sortedDesc.Items)
	}
	sortedAsc, err := store.GetDimensionBreakdownPage(ctx, params, "landing", "", "name", "asc", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(sortedAsc.Items) != 3 || sortedAsc.Items[0].Name != "/Entry!B" || sortedAsc.Items[2].Name != "/Other" {
		t.Fatalf("expected name asc order, got %+v", sortedAsc.Items)
	}
}

func TestGetHitsSortByDevice(t *testing.T) {
	ctx := t.Context()
	store := NewStore(":memory:")
	if err := store.Connect(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	user, err := store.CreateUser(ctx, "hitsort@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, user, "hitsort.example")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	for i, vw := range []int{390, 1440, 768} {
		w := vw
		if err := store.CreateHit(ctx, &api.Hit{SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: now.Add(time.Duration(i) * time.Second), Path: "/", ViewportWidth: &w}); err != nil {
			t.Fatal(err)
		}
	}
	asc, err := store.GetHits(ctx, api.HitQueryParams{SiteID: site.ID, Start: now.Add(-time.Minute), End: now.Add(time.Minute), SortField: "device", SortOrder: "asc", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(asc.Data) != 3 || *asc.Data[0].ViewportWidth != 1440 || *asc.Data[1].ViewportWidth != 390 || *asc.Data[2].ViewportWidth != 768 {
		t.Fatalf("expected Desktop, Mobile, Tablet order, got %+v", asc.Data)
	}
}

func TestGetHitsSearchSingleScan(t *testing.T) {
	ctx := t.Context()
	store := NewStore(":memory:")
	if err := store.Connect(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	user, err := store.CreateUser(ctx, "hitsearch@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, user, "hitsearch.example")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	for i, path := range []string{"/docs/alpha", "/docs/beta", "/pricing"} {
		if err := store.CreateHit(ctx, &api.Hit{
			SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(),
			Timestamp: now.Add(time.Duration(i) * time.Second), Path: path,
		}); err != nil {
			t.Fatal(err)
		}
	}

	page, err := store.GetHits(ctx, api.HitQueryParams{
		SiteID: site.ID, Start: now.Add(-time.Minute), End: now.Add(time.Minute),
		Query: "DOCS", SortField: "path", SortOrder: "asc", Limit: 1, Offset: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || len(page.Data) != 1 || page.Data[0].Path != "/docs/alpha" {
		t.Fatalf("expected total=2 first=/docs/alpha, got total=%d data=%+v", page.Total, page.Data)
	}

	pastEnd, err := store.GetHits(ctx, api.HitQueryParams{
		SiteID: site.ID, Start: now.Add(-time.Minute), End: now.Add(time.Minute),
		Query: "docs", Limit: 10, Offset: 50,
	})
	if err != nil {
		t.Fatal(err)
	}
	if pastEnd.Total != 2 || len(pastEnd.Data) != 0 {
		t.Fatalf("expected total=2 empty page past offset, got total=%d len=%d", pastEnd.Total, len(pastEnd.Data))
	}

	empty, err := store.GetHits(ctx, api.HitQueryParams{
		SiteID: site.ID, Start: now.Add(-time.Minute), End: now.Add(time.Minute),
		Query: "no-such-match", Limit: 10, Offset: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if empty.Total != 0 || len(empty.Data) != 0 {
		t.Fatalf("expected total=0 empty data, got total=%d len=%d", empty.Total, len(empty.Data))
	}
}
