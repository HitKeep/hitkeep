package database

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func TestJourneyFirstTouchAndChronology(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, _, site := setupAppenderStore(t)
	start := time.Now().UTC().Truncate(time.Hour)
	hit := func(session uuid.UUID, minute int, path, ref string) {
		t.Helper()
		if err := store.Exec(ctx, `INSERT INTO hits(site_id,session_id,page_id,timestamp,path,referrer) VALUES(?,?,uuid(),?,?,?)`, site.ID, session, start.Add(time.Duration(minute)*time.Minute), path, ref); err != nil {
			t.Fatal(err)
		}
	}
	event := func(session uuid.UUID, minute int) {
		t.Helper()
		if err := store.Exec(ctx, `INSERT INTO events(site_id,session_id,timestamp,name) VALUES(?,?,?,'signup')`, site.ID, session, start.Add(time.Duration(minute)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	hit(a, 5, "/a", "https://example.net")
	hit(a, 7, "/thanks", "https://later.example")
	event(a, 8)
	event(a, 9)
	hit(b, 5, "/b", "")
	event(b, 2)
	hit(c, -1, "/prior", "")
	hit(c, 4, "/a", "")
	p := api.AnalyticsParams{SiteID: site.ID, Start: start, End: start.Add(time.Hour)}
	for _, kind := range []string{"path", "event"} {
		value := "/thanks"
		if kind == "event" {
			value = "signup"
		}
		goal := api.Goal{SiteID: site.ID, Name: kind, Type: kind, Value: value}
		if err := store.CreateGoal(ctx, &goal); err != nil {
			t.Fatal(err)
		}
		report, err := store.GetEntryJourneys(ctx, p, &goal.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(report.Rows) != 2 {
			t.Fatalf("%+v", report)
		}
		for _, r := range report.Rows {
			switch r.LandingPath {
			case "/a":
				assertSeconds(t, r.MedianDurationSeconds, 120)
				if r.EntrySource != "example.net" || r.Completions != 1 || r.Sessions != 1 || r.Rate != 100 {
					t.Fatal(r)
				}
			case "/b":
				if r.MedianDurationSeconds != nil {
					t.Fatalf("unmeasured exit has a duration: %v", *r.MedianDurationSeconds)
				}
				if r.Completions != 0 || r.Sessions != 1 || r.Rate != 0 {
					t.Fatal(r)
				}
			default:
				t.Fatal(r)
			}
		}
	}
	report, err := store.GetEntryJourneys(ctx, p, nil, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Rows) != 2 || report.Rows[0].NextPath != nil || report.Rows[1].NextPath == nil || *report.Rows[1].NextPath != "/thanks" {
		t.Fatal(report)
	}
	if err := store.Exec(ctx, `INSERT INTO page_visible_time
		SELECT site_id, page_id, 5500 FROM hits WHERE site_id = ? AND session_id IN (?, ?) AND path IN ('/a','/b')`, site.ID, a, b); err != nil {
		t.Fatal(err)
	}
	report, err = store.GetEntryJourneys(ctx, p, nil, 20)
	if err != nil || len(report.Rows) != 2 {
		t.Fatalf("measured landing pages: %+v, err=%v", report, err)
	}
	for _, row := range report.Rows {
		assertSeconds(t, row.MedianDurationSeconds, 5.5)
	}
	utmSession := uuid.New()
	if err := store.Exec(ctx, `INSERT INTO hits(site_id,session_id,page_id,timestamp,path,utm_source) VALUES(?,?,uuid(),?,'/a',' example.net ')`, site.ID, utmSession, start); err != nil {
		t.Fatal(err)
	}
	hit(utmSession, 7, "/thanks", "")
	p.Filters = []api.Filter{{Type: "entry_source", Value: "example.net"}}
	report, err = store.GetEntryJourneys(ctx, p, nil, 20)
	if err != nil || len(report.Rows) != 1 || report.Rows[0].Sessions != 2 {
		t.Fatalf("combined source: %+v, err=%v", report, err)
	}
	assertSeconds(t, report.Rows[0].MedianDurationSeconds, (5.5+420)/2)
	clause, args := buildHitFilters(p.Filters, "h")
	var hits int
	if err := store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM hits h WHERE h.site_id=?"+clause, append([]any{site.ID}, args...)...).Scan(&hits); err != nil || hits != 4 {
		t.Fatalf("filtered hits=%d, err=%v", hits, err)
	}

}
