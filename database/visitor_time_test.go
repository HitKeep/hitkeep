package database

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func TestSessionKpiTriangulatesEachPage(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, _, site := setupAppenderStore(t)
	start := time.Now().UTC().Truncate(time.Hour)
	for i, tc := range []struct {
		name    string
		samples []int // -1 means unmeasured
		want    float64
	}{
		{"all measured", []int{3000, 5000}, 8},
		{"all unmeasured", []int{-1, -1, -1}, 80},
		{"partially measured", []int{-1, 5000}, 45},
		{"measured bounce", []int{5000}, 5},
		{"unmeasured bounce", []int{-1}, 0},
		{"measured zero", []int{0, -1}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := start.Add(time.Duration(i) * time.Hour)
			session := uuid.New()
			for j, ms := range tc.samples {
				page := uuid.New()
				if err := store.Exec(ctx, `INSERT INTO hits (site_id,session_id,page_id,timestamp,path) VALUES (?,?,?,?,'/')`, site.ID, session, page, at.Add(time.Duration(j)*40*time.Second)); err != nil {
					t.Fatal(err)
				}
				if ms >= 0 {
					if err := store.Exec(ctx, "INSERT INTO page_visible_time VALUES (?,?,?)", site.ID, page, ms); err != nil {
						t.Fatal(err)
					}
				}
			}
			totals, err := store.queryRawSessionKpis(ctx, api.AnalyticsParams{SiteID: site.ID, Start: at, End: at.Add(5 * time.Minute)}, "", nil)
			if err != nil || totals.DurationSumSeconds != tc.want || totals.TotalPageviews != len(tc.samples) || totals.UniqueSessions != 1 {
				t.Fatalf("totals=%+v, want duration %v, err=%v", totals, tc.want, err)
			}
		})
	}
}

func TestSessionKpiUnmeasuredExitUsesItsOwnLastHit(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, _, site := setupAppenderStore(t)
	start := time.Now().UTC()
	session, first, exit := uuid.New(), uuid.New(), uuid.New()
	// A late repeat of the first page must not extend the exit page's duration.
	for i, page := range []uuid.UUID{first, exit, exit, first} {
		if err := store.Exec(ctx, `INSERT INTO hits (site_id, session_id, page_id, timestamp, path) VALUES (?,?,?,?, '/')`,
			site.ID, session, page, start.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	totals, err := store.queryRawSessionKpis(ctx, api.AnalyticsParams{SiteID: site.ID, Start: start.Add(-time.Second), End: start.Add(time.Minute)}, "", nil)
	if err != nil || totals.DurationSumSeconds != 2 || totals.TotalPageviews != 4 {
		t.Fatalf("unexpected session KPIs: %+v, %v", totals, err)
	}
}

func TestPageDurationBoundsAndMissingEvidence(t *testing.T) {
	t.Parallel()
	store, _, _ := setupAppenderStore(t)
	expr := triangulatedPageDurationSQL("ms", "start_ts", "next_ts")
	query := "SELECT " + expr + " FROM (SELECT ?::INTEGER AS ms, ?::TIMESTAMP AS start_ts, ?::TIMESTAMP AS next_ts)"
	start := time.Now().UTC().Truncate(time.Second)
	for _, tc := range []struct {
		ms, next any
		want     float64
	}{
		{nil, start.Add(-time.Second), 0}, {nil, start.Add(48 * time.Hour), api.MaxPageVisibleTimeMS / 1000},
		{api.MaxPageVisibleTimeMS + 1, nil, api.MaxPageVisibleTimeMS / 1000}, {nil, nil, -1},
	} {
		var got *float64
		if err := store.db.QueryRowContext(t.Context(), query, tc.ms, start, tc.next).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if tc.want >= 0 {
			assertSeconds(t, got, tc.want)
		} else if got != nil {
			t.Fatalf("unmeasured exit returned %v seconds", *got)
		}
	}
}

func assertSeconds(t *testing.T, got *float64, want float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("missing duration, want %v seconds", want)
	}
	if *got != want {
		t.Fatalf("got %v seconds, want %v", *got, want)
	}
}
