package database

import (
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func TestFunnelTimingAndSegmentMedians(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, _, site := setupAppenderStore(t)
	start := time.Now().UTC().Truncate(time.Hour)
	params := api.AnalyticsParams{SiteID: site.ID, Start: start, End: start.Add(time.Hour)}
	funnel := api.Funnel{SiteID: site.ID, Name: "Timing", Steps: []api.FunnelStep{
		{Type: "path", Value: "/start"}, {Type: "event", Value: "submit"}, {Type: "path", Value: "/done"},
	}}
	if err := store.CreateFunnel(ctx, &funnel); err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		country               string
		submit, done, visible int
	}{
		{"DE", 4, 10, -1}, {"DE", 8, 20, -1}, {"US", 900, 1000, -1}, {"CH", -1, -1, 2000}, {"DE", -1, -1, -1},
	} {
		session, page := uuid.New(), uuid.New()
		if err := store.Exec(ctx, `INSERT INTO hits(site_id,session_id,page_id,timestamp,path,country_code) VALUES(?,?,?,?,'/start',?)`, site.ID, session, page, start, tc.country); err != nil {
			t.Fatal(err)
		}
		if tc.visible >= 0 {
			if err := store.Exec(ctx, "INSERT INTO page_visible_time VALUES (?,?,?)", site.ID, page, tc.visible); err != nil {
				t.Fatal(err)
			}
		}
		if tc.submit < 0 {
			continue
		}
		if err := store.CreateEvent(ctx, &api.Event{SiteID: site.ID, SessionID: session, Timestamp: start.Add(time.Duration(tc.submit) * time.Second), Name: "submit"}); err != nil {
			t.Fatal(err)
		}
		h := api.Hit{SiteID: site.ID, SessionID: session, PageID: uuid.New(), Timestamp: start.Add(time.Duration(tc.done) * time.Second), Path: "/done"}
		if err := store.CreateHit(ctx, &h); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if err := store.Exec(ctx, "INSERT INTO page_visible_time VALUES (?,?,0)", site.ID, h.PageID); err != nil {
				t.Fatal(err)
			}
		}
	}
	stats, err := store.GetFunnelStats(ctx, funnel.ID, params, FunnelStatsOptions{Breakdown: "country", BreakdownLimit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Steps[0].MedianSecondsFromPrevious != nil || stats.Steps[1].MedianDwellSeconds != nil {
		t.Fatalf("unexpected timing: %+v", stats.Steps)
	}
	assertSeconds(t, stats.Steps[1].MedianSecondsFromPrevious, 8)
	assertSeconds(t, stats.Steps[2].MedianSecondsFromPrevious, 12)
	assertSeconds(t, stats.OverallMedianSeconds, 20)
	assertSeconds(t, stats.Steps[0].MedianDwellSeconds, 15)
	assertSeconds(t, stats.Steps[2].MedianDwellSeconds, 0)
	if stats.Breakdown.Limit != 1 || len(stats.Breakdown.Segments) != 2 {
		t.Fatalf("unexpected segments: %+v", stats.Breakdown)
	}
	top, other := stats.Breakdown.Segments[0], stats.Breakdown.Segments[1]
	if top.Value != "DE" || top.IsOther || other.Value != "" || !other.IsOther ||
		top.TotalEntries != 3 || top.TotalCompletions != 2 || other.TotalEntries != 2 || other.TotalCompletions != 1 ||
		other.OverallConversionRate != 50 || other.Steps[1].Dropoff != 1 || other.Steps[1].ConversionRate != 50 {
		t.Fatalf("unexpected top and Other: %+v", stats.Breakdown.Segments)
	}
	for i := range stats.Steps {
		if top.Steps[i].Visitors+other.Steps[i].Visitors != stats.Steps[i].Visitors {
			t.Fatalf("step %d counts differ", i)
		}
	}
	assertSeconds(t, top.OverallMedianSeconds, 15)
	assertSeconds(t, other.OverallMedianSeconds, 1000)
	assertSeconds(t, other.Steps[0].MedianDwellSeconds, 501)
	assertSeconds(t, top.Steps[1].MedianSecondsFromPrevious, 6)
	params.Filters = []api.Filter{{Type: "country", Value: "CH"}}
	stats, err = store.GetFunnelStats(ctx, funnel.ID, params)
	if err != nil || stats.Breakdown != nil || stats.TotalEntries != 1 || stats.TotalCompletions != 0 ||
		stats.OverallMedianSeconds != nil || stats.Steps[1].MedianSecondsFromPrevious != nil || stats.Steps[2].MedianDwellSeconds != nil {
		t.Fatalf("filtered stats=%+v, err=%v", stats, err)
	}
}

func TestFunnelFirstTouchAndEventOnlySessions(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, _, site := setupAppenderStore(t)
	start := time.Now().UTC().Truncate(time.Hour)
	params := api.AnalyticsParams{SiteID: site.ID, Start: start, End: start.Add(time.Hour)}
	session := uuid.New()
	if err := store.Exec(ctx, `INSERT INTO hits(site_id,session_id,page_id,timestamp,path,device_type,country_code,browser,utm_source,utm_campaign,referrer)
		VALUES(?,?,uuid(),?,'/landing','Mobile','DE','Safari',' newsletter ',' spring ','https://chatgpt.com/')`, site.ID, session, start.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := store.Exec(ctx, `INSERT INTO hits(site_id,session_id,page_id,timestamp,path,device_type,country_code)
		VALUES(?,?,uuid(),?,'/start','Mobile','DE')`, site.ID, session, start); err != nil {
		t.Fatal(err)
	}
	eventOnly := uuid.New()
	for _, id := range []uuid.UUID{session, eventOnly} {
		if err := store.CreateEvent(ctx, &api.Event{SiteID: site.ID, SessionID: id, Timestamp: start, Name: "start"}); err != nil {
			t.Fatal(err)
		}
	}
	dimensions := map[string][2]string{
		"channel":      {"ai_assistants", "unassigned"},
		"entry_source": {"newsletter", "(Direct)"}, "landing": {"/landing", "(Unknown)"},
		"device": {"Mobile", "(Unknown)"}, "country": {"DE", "(Unknown)"}, "browser": {"Safari", "(Unknown)"},
		"utm_source": {"newsletter", "(Unspecified)"}, "utm_campaign": {"spring", "(Unspecified)"}, "ai_source": {"ChatGPT", "(None)"},
	}
	if len(FunnelBreakdownDimensions()) != len(dimensions) {
		t.Fatalf("dimensions: %v", FunnelBreakdownDimensions())
	}
	for _, first := range []api.FunnelStep{{Type: "event", Value: "start"}, {Type: "path", Value: "/start"}} {
		funnel := api.Funnel{SiteID: site.ID, Name: first.Type, Steps: []api.FunnelStep{first}}
		if err := store.CreateFunnel(ctx, &funnel); err != nil {
			t.Fatal(err)
		}
		for dim, expected := range dimensions {
			t.Run(first.Type+"/"+dim, func(t *testing.T) {
				stats, err := store.GetFunnelStats(ctx, funnel.ID, params, FunnelStatsOptions{Breakdown: dim})
				if err != nil {
					t.Fatal(err)
				}
				want := map[string]int{expected[0]: 1}
				if first.Type == "event" {
					want[expected[1]] = 1
				}
				got := map[string]int{}
				for _, segment := range stats.Breakdown.Segments {
					got[segment.Value] = segment.TotalEntries
					if segment.OverallMedianSeconds != nil || segment.TotalCompletions != segment.TotalEntries {
						t.Fatalf("single-step segment: %+v", segment)
					}
				}
				if !maps.Equal(want, got) || stats.Breakdown.Limit != DefaultFunnelBreakdownLimit || stats.TotalEntries != len(want) || stats.OverallMedianSeconds != nil {
					t.Fatalf("stats=%+v, got=%v want=%v", stats, got, want)
				}
			})
		}
		for _, dim := range []string{"channel", "entry_source", "landing", "device", "country"} {
			p := params
			p.Filters = []api.Filter{{Type: dim, Value: dimensions[dim][0]}}
			stats, err := store.GetFunnelStats(ctx, funnel.ID, p, FunnelStatsOptions{Breakdown: dim, BreakdownLimit: 999})
			if err != nil || stats.TotalEntries != 1 || stats.Breakdown.Limit != MaxFunnelBreakdownLimit || stats.Breakdown.Segments[0].Value != dimensions[dim][0] {
				t.Fatalf("%s filter %s: %+v err=%v", first.Type, dim, stats, err)
			}
		}
	}
	if _, err := store.GetFunnelStats(ctx, uuid.New(), params, FunnelStatsOptions{Breakdown: "invalid"}); !errors.Is(err, ErrInvalidFunnelBreakdown) {
		t.Fatalf("invalid dimension error: %v", err)
	}
}

func TestEventFunnelCohortsKeepEventOnlySessions(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, _, site := setupAppenderStore(t)
	start := time.Now().UTC()
	target := api.Funnel{SiteID: site.ID, Name: "Start", Steps: []api.FunnelStep{{Type: "event", Value: "start"}}}
	cohort := api.Funnel{SiteID: site.ID, Name: "Finish", Steps: []api.FunnelStep{{Type: "event", Value: "finish"}}}
	goal := api.Goal{SiteID: site.ID, Name: "Finish", Type: "event", Value: "finish"}
	if err := store.CreateGoal(ctx, &goal); err != nil {
		t.Fatal(err)
	}
	for _, f := range []*api.Funnel{&target, &cohort} {
		if err := store.CreateFunnel(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	for _, names := range [][]string{{"start", "finish"}, {"start"}} {
		session := uuid.New()
		for _, name := range names {
			if err := store.CreateEvent(ctx, &api.Event{SiteID: site.ID, SessionID: session, Timestamp: start, Name: name}); err != nil {
				t.Fatal(err)
			}
		}
	}
	params := api.AnalyticsParams{SiteID: site.ID, Start: start.Add(-time.Minute), End: start.Add(time.Minute)}
	for _, mode := range []string{"goal", "funnel"} {
		p := params
		if mode == "goal" {
			p.GoalIDs = []uuid.UUID{goal.ID}
		} else {
			p.FunnelIDs = []uuid.UUID{cohort.ID}
		}
		stats, err := store.GetFunnelStats(ctx, target.ID, p, FunnelStatsOptions{Breakdown: "landing"})
		if err != nil || stats.TotalEntries != 1 || len(stats.Breakdown.Segments) != 1 || stats.Breakdown.Segments[0].Value != "(Unknown)" {
			t.Fatalf("%s cohort: %+v, err=%v", mode, stats, err)
		}
	}
}

func TestFunnelDwellUsesEarliestMatchingHit(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, _, site := setupAppenderStore(t)
	start := time.Now().UTC().Truncate(time.Hour)
	session, hitID := uuid.New(), uuid.New()
	pages := []uuid.UUID{
		uuid.MustParse("00000000-0000-0000-0000-000000000001"),
		uuid.MustParse("00000000-0000-0000-0000-000000000002"),
	}
	for _, i := range []int{1, 0, 0} {
		if err := store.Exec(ctx, `INSERT INTO hits(site_id,session_id,id,page_id,timestamp,path,referrer)
			VALUES(?,?,?,?,?,'/entry','https://example.net/news')`, site.ID, session, hitID, pages[i], start); err != nil {
			t.Fatal(err)
		}
	}
	for i, page := range pages {
		if err := store.Exec(ctx, "INSERT INTO page_visible_time VALUES (?,?,?)", site.ID, page, (i+1)*1000); err != nil {
			t.Fatal(err)
		}
	}
	f := api.Funnel{SiteID: site.ID, Name: "Same timestamp", Steps: []api.FunnelStep{{Type: "path", Value: "/entry"}, {Type: "path", Value: "/entry"}}}
	if err := store.CreateFunnel(ctx, &f); err != nil {
		t.Fatal(err)
	}
	p := api.AnalyticsParams{SiteID: site.ID, Start: start, End: start.Add(time.Minute)}
	stats, err := store.GetFunnelStats(ctx, f.ID, p, FunnelStatsOptions{Breakdown: "entry_source"})
	if err != nil || stats.TotalEntries != 1 || len(stats.Breakdown.Segments) != 1 || stats.Breakdown.Segments[0].Value != "example.net" {
		t.Fatalf("duplicate hits: %+v, err=%v", stats, err)
	}
	assertSeconds(t, stats.Steps[0].MedianDwellSeconds, 1)
	assertSeconds(t, stats.Steps[1].MedianDwellSeconds, 1)
}

func TestFunnelLookupErrors(t *testing.T) {
	t.Parallel()
	store, _, site := setupAppenderStore(t)
	params := api.AnalyticsParams{SiteID: site.ID}
	id := uuid.New()
	if _, err := store.GetFunnelStats(t.Context(), id, params); !errors.Is(err, ErrFunnelNotFound) {
		t.Fatalf("missing funnel: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := store.GetFunnelStats(ctx, id, params); !errors.Is(err, context.Canceled) || errors.Is(err, ErrFunnelNotFound) {
		t.Fatalf("canceled lookup: %v", err)
	}
}
