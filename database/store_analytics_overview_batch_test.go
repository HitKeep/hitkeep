package database

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func TestOverviewBatchMatchesIndependentSites(t *testing.T) {
	store := listQueryTestStore(t)
	ctx := t.Context()
	start := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	a, b, empty, hidden, session := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, row := range []struct {
		site uuid.UUID
		at   time.Time
	}{
		{a, start.Add(-time.Second)}, {a, start}, {a, start.Add(time.Hour)}, {a, start.AddDate(0, 0, 1)},
		{a, start.AddDate(0, 0, 4)}, {b, start}, {hidden, start},
	} {
		if err := store.CreateHit(ctx, &api.Hit{SiteID: row.site, SessionID: session, PageID: uuid.New(), Timestamp: row.at, Path: "/"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Exec(ctx, `
		INSERT INTO imported_traffic_daily (site_id, date, import_id, source_file, pageviews, visits, visitors, bounces)
		VALUES ($1, '2026-03-01', uuid(), 'partial.csv', 200, 100, 30, 80),
		       ($1, '2026-03-02', uuid(), 'full.csv', 10, 6, 4, 3),
		       ($2, '2026-03-03', uuid(), 'other.csv', 7, 3, 2, 2),
		       ($3, '2026-03-02', uuid(), 'unauthorized.csv', 90, 10, 4, 1)`, a, b, hidden); err != nil {
		t.Fatal(err)
	}
	ids := []uuid.UUID{empty, b, a}
	for _, end := range []time.Time{start.Add(5 * time.Minute), start.Add(time.Hour), start.Add(6 * time.Hour),
		start.Add(24 * time.Hour), start.AddDate(0, 0, 4), start.AddDate(1, 0, 0)} {
		batch, err := store.GetSitesOverviewStats(ctx, ids, start, end)
		if err != nil || len(batch) != len(ids) {
			t.Fatalf("overview for %s: len=%d err=%v", end, len(batch), err)
		}
		for _, id := range ids {
			single, err := store.GetSiteOverviewStats(ctx, api.AnalyticsParams{SiteID: id, Start: start, End: end})
			if err != nil || !reflect.DeepEqual(batch[id], single) {
				t.Fatalf("range ending %s: batch %+v, independent %+v, err=%v", end, batch[id], single, err)
			}
		}
	}
}

func TestOverviewBatchMatchesRetainedRollups(t *testing.T) {
	store := listQueryTestStore(t)
	ctx := t.Context()
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	archived, late := uuid.New(), uuid.New()
	ids := []uuid.UUID{archived, late}
	hit := func(id uuid.UUID, at time.Time) {
		t.Helper()
		if err := store.CreateHit(ctx, &api.Hit{SiteID: id, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: at, Path: "/"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range ids {
		hit(id, start.Add(-time.Minute))
		hit(id, start)
		if err := store.ProcessDirtyRollups(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Exec(ctx, "DELETE FROM hits WHERE site_id = ?", archived); err != nil {
		t.Fatal(err)
	}
	// A retention cutoff on the first of the month can leave the
	// refreshed snapshot and pending month marker, but no raw hits.
	if err := store.Exec(ctx, `
		INSERT INTO rollup_dirty_buckets (site_id, rollup_type, bucket_unit, bucket, updated_at)
		VALUES (?, 'hit', 'month', ?, now())`, archived, start); err != nil {
		t.Fatal(err)
	}
	hit(late, start.Add(time.Minute))
	from := start.Add(-30 * time.Minute)
	for _, end := range []time.Time{start.Add(12 * time.Hour), start.AddDate(0, 0, 7), start.AddDate(1, 0, 0)} {
		batch, err := store.GetSitesOverviewStats(ctx, ids, from, end)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range ids {
			single, err := store.GetSiteOverviewStats(ctx, api.AnalyticsParams{SiteID: id, Start: from, End: end})
			if err != nil || !reflect.DeepEqual(batch[id], single) {
				t.Fatalf("range ending %s: batch %+v, independent %+v, err=%v", end, batch[id], single, err)
			}
		}
		if a := batch[archived]; a.TotalPageviews != 0 || a.ChartData[0].Pageviews != 0 || a.ChartData[1].Pageviews != 1 || batch[late].ChartData[1].Pageviews != 2 {
			t.Fatalf("range ending %s: archived %+v, late %+v", end, a, batch[late])
		}
	}
}

// Compare the full session query, the compact overview projection and
// bounded tenant reads. The first site is much larger than the rest.
func TestOverviewTenantWork(t *testing.T) {
	ctx := t.Context()
	store := listQueryTestStore(t)
	store.DB().SetMaxOpenConns(1)
	if err := store.Exec(ctx, "SET threads=1"); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 7)
	ids := make([]uuid.UUID, 100)
	for i := range ids {
		ids[i] = uuid.New()
	}
	if err := store.Exec(ctx, `
		INSERT INTO hits (site_id, session_id, page_id, timestamp, path)
		SELECT site, md5((i//3)::VARCHAR)::UUID, uuid(), ?::TIMESTAMPTZ + i * INTERVAL '3 seconds', '/'
		FROM unnest(?::UUID[]) WITH ORDINALITY AS sites(site, n),
		     LATERAL range(IF(n=1, 20000, 100+n)) AS hits(i)`, start, duckDBUUIDs(ids)); err != nil {
		t.Fatal(err)
	}
	if err := store.Exec(ctx, `
		INSERT INTO hit_rollups_daily (site_id, bucket, pageviews, visitors)
		SELECT site_id, date_trunc('day', timestamp), count(*), count(DISTINCT session_id)
		FROM hits GROUP BY site_id, date_trunc('day', timestamp)`); err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{1, 10, 100} {
		for _, mode := range []string{"full", "compact", "batch"} {
			run := func() {
				if mode == "batch" {
					for group := range slices.Chunk(ids[:n], OverviewBatchSize) {
						stats, err := store.GetSitesOverviewStats(ctx, group, start, end)
						if err != nil || len(stats) != len(group) {
							t.Fatalf("overview batch: count=%d err=%v", len(stats), err)
						}
					}
					return
				}
				for _, site := range ids[:n] {
					params := api.AnalyticsParams{SiteID: site, Start: start, End: end}
					var stats api.SiteOverviewStats
					if mode == "full" {
						var avg, pages float64
						if err := store.queryKpis(ctx, params, "", nil, &stats.TotalPageviews, &stats.UniqueSessions, &stats.BounceRate, &avg, &pages); err != nil {
							t.Fatal(err)
						}
					} else if err := store.queryOverviewKpis(ctx, params, "", nil, &stats); err != nil {
						t.Fatal(err)
					}
					var err error
					stats.ChartData, err = store.queryHybridChartData(ctx, params, "day", rollupDaily)
					if err != nil {
						t.Fatal(err)
					}
					if err := store.augmentImportedSiteOverviewStats(ctx, params, "day", &stats); err != nil {
						t.Fatal(err)
					}
				}
			}
			run()
			entries, elapsed := measureQueryLog(t, store, run)
			if mode == "batch" && (entries == 0 || entries > 4*((n+OverviewBatchSize-1)/OverviewBatchSize)) {
				t.Fatalf("batch read for %d sites used %d query IDs", n, entries)
			}
			// Use a 24h native-only range containing every hit in the busiest
			// chunk so the profile captures grouping, not the final imports query.
			cpu, peak := measureDuckDBProfile(t, store, func() {
				params := api.AnalyticsParams{SiteID: ids[0], Start: start, End: start.Add(24 * time.Hour)}
				var err error
				switch mode {
				case "full":
					_, err = store.queryRawSessionKpis(ctx, params, "", nil)
				case "compact":
					err = store.queryOverviewKpis(ctx, params, "", nil, &api.SiteOverviewStats{})
				case "batch":
					_, err = store.GetSitesOverviewStats(ctx, ids[:min(n, OverviewBatchSize)], params.Start, params.End)
				}
				if err != nil {
					t.Fatal(err)
				}
			})
			t.Logf("OVERVIEW_MEASURE sites=%d mode=%s query_ids=%d elapsed=%v native_cpu_s=%.6f native_peak_bytes=%.0f", n, mode, entries, elapsed, cpu, peak)
		}
	}
}
