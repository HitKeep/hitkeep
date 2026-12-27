package database

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"hitkeep/api"
	json "hitkeep/jsonapi"
)

// Two chronologically loaded months give the timestamp zonemaps historical
// row groups to prune. Each month has 64,800 sessions and 259,200 hits.
func benchmarkFunnelTraffic(b *testing.B) (*Store, api.AnalyticsParams, api.Funnel) {
	b.Helper()
	ctx := b.Context()
	store := NewStore(":memory:")
	if err := store.Connect(); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = store.Close() })
	store.db.SetMaxOpenConns(1)
	if err := store.Migrate(ctx); err != nil {
		b.Fatal(err)
	}
	user, err := store.CreateUser(ctx, "bench@example.com", "hash")
	if err != nil {
		b.Fatal(err)
	}
	site, err := store.CreateSite(ctx, user, "bench.example")
	if err != nil {
		b.Fatal(err)
	}
	start := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	params := api.AnalyticsParams{SiteID: site.ID, Start: start, End: start.AddDate(0, 1, 0)}
	if err := store.Exec(ctx, `INSERT INTO hits (site_id, session_id, page_id, timestamp, path, referrer, device_type, utm_source)
		SELECT ?, md5(s::VARCHAR)::UUID, md5(i::VARCHAR)::UUID,
			?::TIMESTAMPTZ + (s * 40 + page * 5) * INTERVAL 1 SECOND,
			CASE WHEN page = 0 AND s % 4 <> 0 THEN '/start'
				WHEN page = 3 AND s % 3 <> 0 THEN '/done' ELSE '/page-' || (s % 60) END,
			CASE WHEN page = 0 THEN [NULL, 'https://chatgpt.com/', 'https://google.com/', 'https://example.org/'][1 + s % 4] END,
			['Mobile', 'Desktop', 'Tablet'][1 + s % 3], CASE WHEN page = 0 AND s % 7 = 0 THEN 'newsletter' END
		FROM (SELECT i, i // 4 AS s, i % 4 AS page FROM range(518400) t(i)) ORDER BY i`, site.ID, start.AddDate(0, 0, -30)); err != nil {
		b.Fatal(err)
	}
	if err := store.Exec(ctx, `INSERT INTO events (site_id, session_id, timestamp, name)
		SELECT site_id, session_id, timestamp + INTERVAL 2 SECOND, 'submit' FROM hits WHERE path = '/start' AND hash(session_id) % 5 <> 0`); err != nil {
		b.Fatal(err)
	}
	if err := store.Exec(ctx, `INSERT INTO page_visible_time SELECT site_id, page_id, hash(page_id) % 30000 FROM hits WHERE hash(page_id) % 3 = 0`); err != nil {
		b.Fatal(err)
	}
	f := api.Funnel{SiteID: site.ID, Name: "Checkout", Steps: []api.FunnelStep{
		{Type: "path", Value: "/start"}, {Type: "event", Value: "submit"}, {Type: "path", Value: "/done"},
	}}
	if err := store.CreateFunnel(ctx, &f); err != nil {
		b.Fatal(err)
	}
	return store, params, f
}

// Profile one extra execution after the timed loop. For funnels the final
// statement is the metrics query. Buffer memory is the engine-wide peak.
func reportDuckDBProfile(b *testing.B, store *Store, run func()) {
	b.Helper()
	cpu, peak := measureDuckDBProfile(b, store, run)
	b.ReportMetric(cpu*1e9, "duckdb-cpu-ns/query")
	b.ReportMetric(peak, "duckdb-peak-B")
}

func measureDuckDBProfile(b testing.TB, store *Store, run func()) (float64, float64) {
	b.Helper()
	path := filepath.Join(b.TempDir(), "profile.json")
	if err := store.Exec(b.Context(), "SET enable_profiling = 'json'"); err != nil {
		b.Fatal(err)
	}
	if err := store.Exec(b.Context(), "SET profiling_output = ?", path); err != nil {
		b.Fatal(err)
	}
	run()
	if err := store.Exec(b.Context(), "PRAGMA disable_profiling"); err != nil {
		b.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		b.Fatal(err)
	}
	var profile struct {
		Query struct {
			CPU float64 `json:"cpu_time"`
		} `json:"query"`
		System struct {
			Peak float64 `json:"peak_buffer_memory"`
		} `json:"system"`
	}
	if err := json.Unmarshal(data, &profile); err != nil || profile.Query.CPU <= 0 || profile.System.Peak <= 0 {
		b.Fatalf("invalid DuckDB profile: %v %.1000s", err, data)
	}
	return profile.Query.CPU, profile.System.Peak
}

func benchmarkFunnelStats(b *testing.B, dimension string) {
	store, params, funnel := benchmarkFunnelTraffic(b)
	run := func() {
		stats, err := store.GetFunnelStats(b.Context(), funnel.ID, params, FunnelStatsOptions{Breakdown: dimension, BreakdownLimit: 10})
		if err != nil || stats.TotalCompletions == 0 {
			b.Fatalf("funnel metrics: %v, %v", stats, err)
		}
	}
	for b.Loop() {
		run()
	}
	reportDuckDBProfile(b, store, run)
}

func BenchmarkFunnelStats_NoBreakdown(b *testing.B)          { benchmarkFunnelStats(b, "") }
func BenchmarkFunnelStats_BreakdownEntrySource(b *testing.B) { benchmarkFunnelStats(b, "entry_source") }
func BenchmarkFunnelStats_BreakdownAISource(b *testing.B)    { benchmarkFunnelStats(b, "ai_source") }
func BenchmarkFunnelStats_BreakdownDevice(b *testing.B)      { benchmarkFunnelStats(b, "device") }

func BenchmarkRawSessionKPIs(b *testing.B) {
	store, params, _ := benchmarkFunnelTraffic(b)
	run := func() {
		stats, err := store.queryRawSessionKpis(b.Context(), params, "", nil)
		if err != nil || stats.TotalPageviews != 259200 {
			b.Fatalf("session KPIs: %+v, %v", stats, err)
		}
	}
	for b.Loop() {
		run()
	}
	reportDuckDBProfile(b, store, run)
}
