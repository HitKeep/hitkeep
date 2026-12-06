package database

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func TestDeviceAndLanguageMacros(t *testing.T) {
	store := NewStore(":memory:")
	if err := store.Connect(); err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer store.Close()

	ctx := t.Context()
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	deviceCases := []struct {
		name string
		ua   any
		vp   any
		want string
	}{
		{name: "server iPhone without viewport", ua: "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1", vp: nil, want: "Mobile"},
		{name: "server Android phone without viewport", ua: "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Mobile Safari/537.36", vp: nil, want: "Mobile"},
		{name: "server iPad without viewport", ua: "Mozilla/5.0 (iPad; CPU OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1", vp: nil, want: "Tablet"},
		{name: "server Android tablet without Mobile token", ua: "Mozilla/5.0 (Linux; Android 14; SM-X710) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36", vp: nil, want: "Tablet"},
		{name: "server Amazon Silk tablet", ua: "Mozilla/5.0 (Linux; Android 11; KFTRWI) AppleWebKit/537.36 (KHTML, like Gecko) Silk/120.2.1 like Chrome/120.0.0.0 Safari/537.36", vp: nil, want: "Tablet"},
		{name: "server Amazon Silk phone", ua: "Mozilla/5.0 (Linux; Android 11; SD4930UR) AppleWebKit/537.36 (KHTML, like Gecko) Silk/120.2.1 Mobile Safari/537.36", vp: nil, want: "Mobile"},
		{name: "narrow desktop window stays Desktop", ua: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36", vp: 500, want: "Desktop"},
		{name: "windows desktop without viewport", ua: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36", vp: nil, want: "Desktop"},
		{name: "missing UA falls back to mobile viewport", ua: nil, vp: 390, want: "Mobile"},
		{name: "missing UA falls back to tablet viewport", ua: nil, vp: 768, want: "Tablet"},
		{name: "generic UA falls back to viewport", ua: "Mozilla/5.0", vp: 420, want: "Mobile"},
		{name: "missing UA and viewport defaults Desktop", ua: nil, vp: nil, want: "Desktop"},
	}

	for _, tc := range deviceCases {
		t.Run("device/"+tc.name, func(t *testing.T) {
			ua, _ := tc.ua.(string)
			var viewport *int
			if w, ok := tc.vp.(int); ok {
				viewport = &w
			}
			if got := ClassifyHitDevice(ua, "", "", viewport); got != tc.want {
				t.Errorf("Go device = %q, want %q", got, tc.want)
			}
			var got string
			if err := store.db.QueryRowContext(ctx, "SELECT hk_device(?, ?)", tc.ua, tc.vp).Scan(&got); err != nil {
				t.Fatalf("hk_device(%v, %v): %v", tc.ua, tc.vp, err)
			}
			if got != tc.want {
				t.Fatalf("hk_device(%v, %v) = %q, want %q", tc.ua, tc.vp, got, tc.want)
			}
		})
	}

	langCases := []struct {
		in   any
		want string
	}{
		{in: "de-DE", want: "de"},
		{in: "de,en-US;q=0.9,en;q=0.8", want: "de"},
		{in: "en_US", want: "en"},
		{in: "fr;q=0.9", want: "fr"},
		{in: "*", want: "(Unspecified)"},
		{in: "   ", want: "(Unspecified)"},
		{in: nil, want: "(Unspecified)"},
	}

	for _, tc := range langCases {
		var got string
		if err := store.db.QueryRowContext(ctx, "SELECT hk_language(?)", tc.in).Scan(&got); err != nil {
			t.Fatalf("hk_language(%v): %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("hk_language(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestClassifyHitAgent(t *testing.T) {
	const desktopUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/124.0.0.0 Safari/537.36"
	const suffix = " IPAD MOBILE SAFARI/"
	for _, tc := range []struct {
		ua, device, browser string
	}{
		{desktopUA, "Desktop", "Chrome"},
		{strings.Repeat("A", 512-len(suffix)) + suffix, "Tablet", "Mobile Safari"},
		{strings.Repeat("A", 513-len(suffix)) + suffix, "Tablet", "Mobile Safari"},
		{"İPAD MOBILE CHROME/ WEBKIT", "Tablet", "Mobile Chrome"},
		{"\u0085\u2028", "Desktop", "(Unknown)"},
		{"MOBILE CHROME/ FIREFOX/ ; WV)", "Mobile", "Chrome WebView"},
		{"MOBILE CHROME/ FIREFOX/", "Mobile", "Mobile Firefox"},
	} {
		device, browser := ClassifyHitAgent(tc.ua, "", "", nil)
		if device != tc.device || browser != tc.browser {
			t.Errorf("ClassifyHitAgent(%q) = (%q, %q), want (%q, %q)", tc.ua, device, browser, tc.device, tc.browser)
		}
	}

	if allocs := testing.AllocsPerRun(100, func() {
		ClassifyHitAgent(desktopUA, "?0", `"macOS"`, nil)
	}); allocs != 0 {
		t.Errorf("ASCII classifier allocated %v times per hit, want 0", allocs)
	}
}

func TestDeviceClientHints(t *testing.T) {
	for _, tc := range []struct{ ua, mobile, platform, want string }{
		{"Android", "?1", "Android", "Mobile"},
		{"Android SM-X710", "?1", "Android", "Tablet"},
		{"Android", "?0", "Linux", "Tablet"},
		{"Silk/1", "?1", "Linux", "Tablet"},
		{"Silk/1 Mobile", "", "", "Mobile"},
		{"iPad", "?0", "macOS", "Tablet"},
		{"Mobile", "?0", `"Chromium OS"`, "Desktop"},
		{"Mobile", "?0", "Android", "Mobile"},
		{"", "?1", "", "Mobile"},
	} {
		if got := ClassifyHitDevice(tc.ua, tc.mobile, tc.platform, nil); got != tc.want {
			t.Errorf("%+v: got %q", tc, got)
		}
	}
}

func TestGetSiteStatsClassifiesServerHitsDeviceFromUserAgent(t *testing.T) {
	store := NewStore(":memory:")
	if err := store.Connect(); err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	userID, err := store.CreateUser(ctx, "device-ua@example.com", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	site, err := store.CreateSite(ctx, userID, "device-ua.example.com")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	now := time.Now().UTC()
	mobileUA := "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148 Safari/604.1"
	tabletUA := "Mozilla/5.0 (iPad; CPU OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148 Safari/604.1"
	desktopUA := "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/124.0.0.0 Safari/537.36"
	rawLang := "de,en-US;q=0.9"
	if err := store.CreateHitsBulk(ctx, []*api.Hit{
		{SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: now, Path: "/", UserAgent: &mobileUA, Language: &rawLang, DeviceType: new("Desktop")},
		{SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: now, Path: "/", UserAgent: &tabletUA},
		{SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: now, Path: "/", UserAgent: &desktopUA},
	}); err != nil {
		t.Fatalf("create hits: %v", err)
	}

	// A replay may omit the derived columns entirely.
	if err := store.Exec(ctx, `INSERT INTO hits(site_id,session_id,page_id,timestamp,path,user_agent)
        VALUES (?,uuid(),uuid(),?,'/legacy',?)`, site.ID, now, mobileUA); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"", "legacy"} {
		rows, err := store.GetHits(ctx, api.HitQueryParams{
			SiteID: site.ID, Start: now.Add(-time.Hour), End: now.Add(time.Hour), Limit: 10, Query: query,
			Filters: []api.Filter{{Type: "device", Value: "Mobile"}, {Type: "browser", Value: "Mobile Safari"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if rows.Total != 1 || len(rows.Data) != 1 || rows.Data[0].Path != "/legacy" || rows.Data[0].DeviceType == nil || *rows.Data[0].DeviceType != "Mobile" || rows.Data[0].Browser == nil || *rows.Data[0].Browser != "Mobile Safari" {
			t.Fatalf("unexpected raw hit result: %+v", rows)
		}
	}
	stats, err := store.GetSiteStats(ctx, api.AnalyticsParams{
		SiteID: site.ID,
		Start:  now.Add(-time.Hour),
		End:    now.Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("GetSiteStats: %v", err)
	}
	gotDevices := map[string]int{}
	for _, item := range stats.TopDevices {
		gotDevices[item.Name] = item.Value
	}
	if gotDevices["Mobile"] != 1 || gotDevices["Tablet"] != 1 || gotDevices["Desktop"] != 2 {
		t.Fatalf("expected Mobile=1 Tablet=1 Desktop=2 for viewport-less server hits, got %+v", stats.TopDevices)
	}
	if len(stats.TopLanguages) == 0 || stats.TopLanguages[0].Name != "de" && (len(stats.TopLanguages) < 2 || stats.TopLanguages[1].Name != "de") {
		t.Fatalf("expected normalized language 'de', got %+v", stats.TopLanguages)
	}
}

func TestWebVitalDeviceBreakdownUsesEarliestHitAtomically(t *testing.T) {
	store := NewStore(":memory:")
	if err := store.Connect(); err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer store.Close()

	ctx := t.Context()
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	userID, err := store.CreateUser(ctx, "vitals-device@example.com", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	site, err := store.CreateSite(ctx, userID, "vitals-device.example.com")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	now := time.Now().UTC()
	sessionID := uuid.New()
	pageID := uuid.New()
	mobileVP := 390
	desktopVP := 1500
	desktopUA := "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/124.0.0.0 Safari/537.36"
	if err := store.CreateHitsBulk(ctx, []*api.Hit{
		{SiteID: site.ID, SessionID: sessionID, PageID: pageID, Timestamp: now, Path: "/page", ViewportWidth: &mobileVP},
		{SiteID: site.ID, SessionID: sessionID, PageID: pageID, Timestamp: now.Add(time.Second), Path: "/page", UserAgent: &desktopUA, ViewportWidth: &desktopVP},
	}); err != nil {
		t.Fatalf("create hits: %v", err)
	}
	if err := store.CreateWebVitalsBulk(ctx, []*api.WebVital{
		{ID: uuid.New(), SiteID: site.ID, SessionID: sessionID, PageID: pageID, Metric: api.WebVitalLCP, Value: 1200, Rating: api.WebVitalRatingGood, Path: "/page", Timestamp: now.Add(2 * time.Second)},
	}); err != nil {
		t.Fatalf("create web vitals: %v", err)
	}

	rows, err := store.GetWebVitalsBreakdown(ctx, api.WebVitalsParams{
		SiteID: site.ID,
		Start:  now.Add(-time.Hour),
		End:    now.Add(time.Hour),
		Metric: api.WebVitalLCP,
		Limit:  10,
	}, api.WebVitalDimensionDevice)
	if err != nil {
		t.Fatalf("GetWebVitalBreakdown: %v", err)
	}
	if len(rows) != 1 || rows[0].Name != "Mobile" {
		t.Fatalf("expected earliest hit (NULL UA + 390px) to classify as Mobile without mixing later Macintosh UA, got %+v", rows)
	}
}
