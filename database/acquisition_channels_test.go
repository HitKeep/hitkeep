package database

import (
	"maps"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func TestDefaultChannelEvidence(t *testing.T) {
	t.Parallel()
	store, _, site := setupAppenderStore(t)
	ctx := t.Context()
	tests := []struct {
		source, medium, ref string
		paid                *bool
		campaign            string
		want                string
	}{
		{"", " E-mail ", "https://chatgpt.com", new(true), "", "email"},
		{"", "affiliates", "", new(true), "", "affiliates"},
		{"facebook", "sem", "", nil, "", "paid_search"},
		{"google", "PAID - Social", "", nil, "", "paid_social"},
		{"bing", "cpm", "", nil, "", "paid_other"},
		{"t.co", "ppc", "https://google.de", nil, "", "paid_social"},
		{"unknown", "cpc", "https://www.Google.co.uk.:443/search", nil, "", "paid_search"},
		{"", "", "", new(true), "", "paid_other"},
		{"", "social media", "", new(true), "", "paid_other"},
		{"", "social media", "", new(false), "", "organic_social"},
		{"", "seo", "https://chatgpt.com/", nil, "", "organic_search"},
		{"claude", "referral", "", nil, "", "referral"},
		{"", "", "https://www.chatgpt.com.:443/share", nil, "", "ai_assistants"},
		{"", "", "https://huggingface.co/chat/123", nil, "", "ai_assistants"},
		{"", "", "https://huggingface.co/models", nil, "", "referral"},
		{" GEMINI ", "", "", nil, "", "ai_assistants"},
		{"chatgpt.com", "", "", nil, "", "ai_assistants"},
		{"chatgpt.com.fake", "", "", nil, "", "unassigned"},
		{"duckduckgo", "organic", "https://m.facebook.com", nil, "", "organic_search"},
		{"", "", "//l.instagram.com:80/post", nil, "", "organic_social"},
		{"", "emial", "https://example.org", nil, "", "unassigned"},
		{"", "organic", "", nil, "", "unassigned"},
		{"", "", "https://google.com.evil.net/", nil, "", "referral"},
		{"", "", "https://google.fr/", nil, "", "referral"},
		{"", "", "https://www." + site.Domain + ".:443/about", nil, "", "direct"},
		{"", "", "https://www.www." + site.Domain, nil, "", "referral"},
		{"", "", "https://blog." + site.Domain, nil, "", "referral"},
		{"", "", " ", nil, "", "direct"},
		{"", "", "", new(false), "", "direct"},
		{"", "", "not a host", nil, "", "unassigned"},
		{"", "", "", nil, "launch", "unassigned"},
	}
	want := map[uuid.UUID]string{}
	for _, tc := range tests {
		id := uuid.New()
		if err := store.Exec(ctx, `INSERT INTO hits(site_id,session_id,page_id,path,timestamp,utm_source,utm_medium,referrer,paid_click,utm_campaign)
			VALUES(?,?,uuid(),'/',now(),?,?,?,?,?)`, site.ID, id, tc.source, tc.medium, tc.ref, tc.paid, tc.campaign); err != nil {
			t.Fatal(err)
		}
		want[id] = tc.want
	}
	qrSession := uuid.New()
	if err := store.Exec(ctx, `INSERT INTO hits(site_id,session_id,page_id,path,timestamp,qr_code_id) VALUES(?,?,uuid(),'/',now(),uuid())`, site.ID, qrSession); err != nil {
		t.Fatal(err)
	}
	want[qrSession] = "unassigned"
	rows, err := store.db.QueryContext(ctx, sessionChannelsSQL("WHERE site_id = ?"), site.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var siteID, session uuid.UUID
		var channel string
		if err := rows.Scan(&siteID, &session, &channel); err != nil {
			t.Fatal(err)
		}
		if channel != want[session] {
			t.Errorf("session %s got %q, want %q", session, channel, want[session])
		}
		delete(want, session)
	}
	if err := rows.Err(); err != nil || len(want) != 0 {
		t.Fatalf("missing %v: %v", want, err)
	}
}

func TestChannelFirstTouchReports(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, user, site := setupAppenderStore(t)
	other, err := store.CreateSite(ctx, user, "other.example")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	p := api.AnalyticsParams{SiteID: site.ID, Start: start, End: start.Add(24*time.Hour - time.Nanosecond)}
	old, blank := uuid.New(), uuid.New()
	first := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	insert := func(siteID, session, page uuid.UUID, at time.Time, path string, medium any, paid any) {
		t.Helper()
		if err := store.Exec(ctx, `INSERT INTO hits(site_id,session_id,page_id,timestamp,path,utm_medium,paid_click) VALUES(?,?,?,?,?,?,?)`, siteID, session, page, at, path, medium, paid); err != nil {
			t.Fatal(err)
		}
	}
	insert(site.ID, old, uuid.New(), start, "/now", nil, nil)
	insert(site.ID, old, first, start.Add(-72*time.Hour), "/old", "email", nil)
	insert(other.ID, blank, first, start.Add(-96*time.Hour), "/other", "email", nil)
	insert(site.ID, blank, uuid.New(), start, "/next", "paid", true)
	insert(site.ID, blank, first, start, "/start", nil, nil)
	for _, day := range []time.Time{start, start.AddDate(0, 0, 1)} {
		if err := store.Exec(ctx, `INSERT INTO imported_traffic_daily(site_id,import_id,date,pageviews,visits,source_file) VALUES(?,uuid(),?,100,50,'test')`, site.ID, day); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := store.GetDimensionBreakdown(ctx, p, "channel", 11)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][2]int{}
	for _, row := range rows {
		got[row.Name] = [2]int{row.Pageviews, row.Visitors}
	}
	if !maps.Equal(got, map[string][2]int{"direct": {2, 1}, "email": {1, 1}}) {
		t.Fatalf("mixed period: %+v", rows)
	}
	imports := p
	imports.Start, imports.End = p.Start.AddDate(0, 0, 1), p.End.AddDate(0, 0, 1)
	rows, err = store.GetDimensionBreakdown(ctx, imports, "channel", 11)
	if err != nil || len(rows) != 0 {
		t.Fatalf("import-only: %+v, %v", rows, err)
	}
	p.Filters = []api.Filter{{Type: "channel", Operator: api.FilterNotEqual, Value: "email"}}
	filtered := p
	filtered.Filters = []api.Filter{{Type: "channel", Value: "direct"}, {Type: "path", Value: "/next"}, {Type: "channel", Value: "direct"}}
	rows, err = store.GetDimensionBreakdown(ctx, filtered, "channel", 11)
	if err != nil || len(rows) != 1 || rows[0].Name != "direct" || rows[0].Pageviews != 1 || rows[0].Visitors != 1 {
		t.Fatalf("filtered breakdown: %+v, %v", rows, err)
	}
	filtered.Filters[2].Value = "email"
	rows, err = store.GetDimensionBreakdown(ctx, filtered, "channel", 11)
	if err != nil || len(rows) != 0 {
		t.Fatalf("conflicting channels: %+v, %v", rows, err)
	}
	stats, err := store.GetSiteStatsSections(ctx, p, SiteStatsSections{Chart: true})
	if err != nil || stats.UniqueSessions != 1 || stats.TotalPageviews != 2 {
		t.Fatalf("stats: %+v, %v", stats, err)
	}
	journeys, err := store.GetEntryJourneys(ctx, p, nil, 10)
	if err != nil || len(journeys.Rows) != 1 || journeys.Rows[0].NextPath == nil || *journeys.Rows[0].NextPath != "/next" {
		t.Fatalf("journeys: %+v, %v", journeys, err)
	}
	// A retried hit can have the same timestamp, page ID and hit ID.
	if err := store.Exec(ctx, `INSERT INTO hits (id, site_id, session_id, page_id, timestamp, path, utm_medium)
		SELECT id, site_id, session_id, page_id, timestamp, '/retry', 'email' FROM hits WHERE site_id = ? AND path = '/start'`, site.ID); err != nil {
		t.Fatal(err)
	}
	journeys, err = store.GetEntryJourneys(ctx, p, nil, 10)
	if err != nil || len(journeys.Rows) != 1 || journeys.Rows[0].LandingPath != "/start" || journeys.Rows[0].NextPath == nil || *journeys.Rows[0].NextPath != "/retry" {
		t.Fatalf("retried entry: %+v, %v", journeys, err)
	}
	rows, err = store.GetDimensionBreakdown(ctx, p, "channel", 11)
	if err != nil || len(rows) != 1 || rows[0].Name != "direct" || rows[0].Pageviews != 3 {
		t.Fatalf("retried first touch: %+v, %v", rows, err)
	}
	funnel := api.Funnel{SiteID: site.ID, Name: "Opened", Steps: []api.FunnelStep{{Type: "event", Value: "open"}}}
	if err := store.CreateFunnel(ctx, &funnel); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{old, uuid.New(), uuid.New()} {
		if err := store.CreateEvent(ctx, &api.Event{SiteID: site.ID, SessionID: id, Timestamp: start, Name: "open"}); err != nil {
			t.Fatal(err)
		}
	}
	p.Filters = nil
	result, err := store.GetFunnelStats(ctx, funnel.ID, p, FunnelStatsOptions{Breakdown: "channel", BreakdownLimit: 1})
	if err != nil {
		t.Fatal(err)
	}
	segments := result.Breakdown.Segments
	if len(segments) != 2 || segments[0].Value != "unassigned" || segments[0].IsOther || segments[0].TotalEntries != 2 || !segments[1].IsOther || segments[1].TotalEntries != 1 {
		t.Fatalf("top and Other: %+v", segments)
	}
	for id, count := range map[string]int{"unassigned": 2, "email": 1, "direct": 0} {
		p.Filters = []api.Filter{{Type: "channel", Value: id}}
		result, err := store.GetFunnelStats(ctx, funnel.ID, p)
		if err != nil || result.TotalEntries != count {
			t.Fatalf("funnel %s: %+v, %v", id, result, err)
		}
	}
}

func TestProviderPartitionsHitsButConversionCohortsCanOverlap(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, _, site := setupAppenderStore(t)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	goal := api.Goal{SiteID: site.ID, Name: "Finish", Type: "event", Value: "finish"}
	if err := store.CreateGoal(ctx, &goal); err != nil {
		t.Fatal(err)
	}
	// A server-supplied session may have pageviews with different metadata.
	mixed, prior, unknown := uuid.New(), uuid.New(), uuid.New()
	for _, hit := range []api.Hit{
		{SessionID: mixed, Timestamp: start, Path: "/first", Provider: new("One %_Net"), UTMSource: new("google")},
		{SessionID: mixed, Timestamp: start.Add(time.Minute), Path: "/next", Provider: new("Another"), UTMMedium: new("email")},
		{SessionID: prior, Timestamp: start.Add(-time.Minute), Path: "/older", UTMSource: new("google")},
		{SessionID: prior, Timestamp: start.Add(time.Minute), Path: "/next", Provider: new("Another")},
		{SessionID: unknown, Timestamp: start, Path: "/unknown", UTMSource: new("bing")},
		{SessionID: uuid.New(), Timestamp: start, Path: "/ad", Provider: new("One %_Net"), UTMSource: new("google"), PaidClick: new(true)},
	} {
		hit.SiteID, hit.PageID = site.ID, uuid.New()
		if err := store.CreateHit(ctx, &hit); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []uuid.UUID{mixed, mixed, prior, unknown} {
		if err := store.CreateEvent(ctx, &api.Event{SiteID: site.ID, SessionID: id, Timestamp: start.Add(2 * time.Minute), Name: goal.Value}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(filter api.Filter, views, converted, entries int) {
		t.Helper()
		p := api.AnalyticsParams{SiteID: site.ID, Start: start, End: start.Add(time.Hour), Filters: []api.Filter{{Type: "channel", Value: "organic_search"}}}
		if filter.Type != "" {
			p.Filters = append(p.Filters, filter)
		}
		stats, err := store.GetSiteStatsSections(ctx, p, SiteStatsSections{Goals: true})
		if err != nil || stats.TotalPageviews != views || stats.UniqueSessions != converted || len(stats.Goals) != 1 || stats.Goals[0].Conversions != converted {
			t.Fatalf("filter %+v: stats=%+v, err=%v", filter, stats, err)
		}
		journeys, err := store.GetEntryJourneys(ctx, p, &goal.ID, 10)
		if err != nil || len(journeys.Rows) != entries {
			t.Fatalf("filter %+v: journeys=%+v, err=%v", filter, journeys, err)
		}
		for _, row := range journeys.Rows {
			if row.Sessions != 1 || row.Completions != 1 || row.LandingPath == "/older" {
				t.Fatalf("filter %+v: unexpected entry %+v", filter, row)
			}
		}
	}
	check(api.Filter{}, 4, 3, 2)
	check(api.Filter{Type: "provider", Value: "One %_Net"}, 1, 1, 1)
	check(api.Filter{Type: "provider", Value: "One %_Net", Operator: api.FilterNotEqual}, 3, 3, 1)
	check(api.Filter{Type: "provider", Value: "%_nE", Operator: api.FilterContains}, 1, 1, 1)
	check(api.Filter{Type: "provider", Value: "%_nE", Operator: api.FilterNotContains}, 3, 3, 1)
}
