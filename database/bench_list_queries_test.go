package database

import (
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func listQueryTestStore(b testing.TB) *Store {
	b.Helper()
	s := NewStore(":memory:")
	if err := s.Connect(); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = s.Close() })
	if err := s.Migrate(b.Context()); err != nil {
		b.Fatal(err)
	}
	return s
}

// measureQueryLog returns DuckDB query IDs, including prepare and execution.
// Run on an isolated store so unrelated work cannot enter the sample.
func measureQueryLog(t *testing.T, store *Store, read func()) (int, time.Duration) {
	t.Helper()
	if err := store.Exec(t.Context(), "CALL truncate_duckdb_logs()"); err != nil {
		t.Fatal(err)
	}
	if err := store.Exec(t.Context(), "CALL enable_logging('QueryLog')"); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	read()
	elapsed := time.Since(start)
	if err := store.Exec(t.Context(), "CALL disable_logging()"); err != nil {
		t.Fatal(err)
	}
	var entries int
	if err := store.DB().QueryRowContext(t.Context(), `
		SELECT COUNT(DISTINCT query_id) FROM duckdb_logs
		WHERE type = 'QueryLog' AND message NOT LIKE '%disable_logging%'`).Scan(&entries); err != nil {
		t.Fatal(err)
	}
	return entries, elapsed
}

func listBenchmarkExec(b *testing.B, store *Store, query string, args ...any) {
	b.Helper()
	if _, err := store.db.ExecContext(b.Context(), query, args...); err != nil {
		b.Fatal(err)
	}
}

func BenchmarkFilterNewIngestRows(b *testing.B) {
	s := listQueryTestStore(b)
	listBenchmarkExec(b, s, `
		INSERT INTO hits (id, site_id, session_id, page_id, timestamp, path)
		SELECT md5(i::VARCHAR)::UUID, md5((i%4)::VARCHAR)::UUID, uuid(), uuid(),
			TIMESTAMPTZ '2025-01-01' + i * INTERVAL '1 second', '/page/' || (i%32)
		FROM range(50000) t(i)`)
	// Spread the existing half of the batch across all sites and the full time window.
	rows, err := s.db.QueryContext(b.Context(), `
		SELECT id, site_id, timestamp FROM hits
		WHERE date_diff('second', TIMESTAMPTZ '2025-01-01', timestamp) % 49 = 0
		ORDER BY timestamp LIMIT 1000`)
	if err != nil {
		b.Fatal(err)
	}
	defer rows.Close()
	var hits []*api.Hit
	for rows.Next() {
		var hit api.Hit
		if err := rows.Scan(&hit.ID, &hit.SiteID, &hit.Timestamp); err != nil {
			b.Fatal(err)
		}
		hits = append(hits, &hit, &api.Hit{ID: uuid.New(), SiteID: hit.SiteID, Timestamp: hit.Timestamp})
	}
	if err := rows.Err(); err != nil {
		b.Fatal(err)
	}
	fields := func(h *api.Hit) (*uuid.UUID, *time.Time, uuid.UUID) { return &h.ID, &h.Timestamp, h.SiteID }
	for _, n := range []int{50, 500, 2000} {
		b.Run(fmt.Sprintf("batch_%d", n), func(b *testing.B) {
			for b.Loop() {
				missing, err := filterMissingIngestRows(b.Context(), s, "hits", hits[:n], true, fields)
				if err != nil || len(missing) != n/2 {
					b.Fatalf("got %d missing hits, want %d: %v", len(missing), n/2, err)
				}
			}
		})
	}
}

func TestGoalRollupFilteredStatements(t *testing.T) {
	t.Parallel()
	store := listQueryTestStore(t)
	site, goal := uuid.New(), uuid.New()
	bucket := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	for i, kind := range []rollupKind{rollupHourly, rollupDaily, rollupMonthly} {
		//nolint:gosec // kind comes from the fixed rollup table list above.
		_, err := store.db.ExecContext(t.Context(), "INSERT INTO goal_rollups_"+string(kind)+
			" (site_id, goal_id, bucket, conversions) VALUES (?, ?, ?, ?), (?, ?, ?, 10), (?, ?, ?, 100)",
			site, goal, bucket, i+1, site, uuid.New(), bucket, uuid.New(), goal, bucket)
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			ids  []uuid.UUID
			want int
		}{
			{[]uuid.UUID{goal, goal}, i + 1},
			{nil, i + 11},
			{[]uuid.UUID{uuid.New()}, 0},
		} {
			counts, err := store.queryGoalRollupCounts(t.Context(), kind, site, bucket, bucket, tc.ids)
			if err != nil || counts[bucket] != tc.want {
				t.Fatalf("%s goals %v: got %v, want %d: %v", kind, tc.ids, counts, tc.want, err)
			}
		}
	}
}

func BenchmarkQueryGoalRollupCounts(b *testing.B) {
	s := listQueryTestStore(b)
	site := uuid.New()
	start := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 364)
	var goals []uuid.UUID
	for range 50 {
		id := uuid.New()
		goals = append(goals, id)
		listBenchmarkExec(b, s, `
			INSERT INTO goal_rollups_daily (site_id, goal_id, bucket, conversions)
			SELECT ?, ?, DATE '2025-01-01' + i::INT, 1 FROM range(365) t(i)`, site, id)
	}
	for _, n := range []int{1, 10, 50} {
		b.Run(fmt.Sprintf("goals_%d", n), func(b *testing.B) {
			for b.Loop() {
				counts, err := s.queryGoalRollupCounts(b.Context(), rollupDaily, site, start, end, goals[:n])
				if err != nil || len(counts) != 365 || counts[start] != n {
					b.Fatalf("got %d days and %d first-day conversions, want 365 and %d: %v", len(counts), counts[start], n, err)
				}
			}
		})
	}
}

func BenchmarkListAnalyticsImportedGoals(b *testing.B) {
	s := listQueryTestStore(b)
	start := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	params := api.AnalyticsParams{SiteID: uuid.New(), Start: start, End: start.AddDate(1, 0, 0).Add(-time.Millisecond)}
	listBenchmarkExec(b, s, `
		INSERT INTO imported_event_daily (site_id, import_id, date, event_name, visitors, events, source_file)
		SELECT ?, ?, DATE '2025-01-01' + d::INT, 'event-' || i, 1, 2, 'benchmark'
		FROM range(365) days(d), range(50) events(i)`, params.SiteID, uuid.New())
	for _, n := range []int{1, 10, 50} {
		counts := make(map[string]int, n)
		for i := range n {
			counts[fmt.Sprintf("event-%d", i)] = 0
		}
		names := slices.Sorted(maps.Keys(counts))
		b.Run(fmt.Sprintf("conversions_%d", n), func(b *testing.B) {
			for b.Loop() {
				counts[names[0]] = 0
				if err := s.queryImportedEventGoalConversions(b.Context(), params, counts); err != nil || counts[names[0]] != 365 {
					b.Fatalf("got %d conversions, want 365: %v", counts[names[0]], err)
				}
			}
		})
		b.Run(fmt.Sprintf("series_%d", n), func(b *testing.B) {
			for b.Loop() {
				counts, err := s.queryImportedEventGoalSeries(b.Context(), params, "day", names)
				if err != nil || len(counts) != 365 || counts[start] != n {
					b.Fatalf("got %d days and %d first-day conversions, want 365 and %d: %v", len(counts), counts[start], n, err)
				}
			}
		})
	}
}

func BenchmarkListSiteSetupState(b *testing.B) {
	s := listQueryTestStore(b)
	site := uuid.New()
	listBenchmarkExec(b, s, `
		INSERT INTO events (site_id, session_id, name, timestamp)
		SELECT ?, uuid(), CASE WHEN i = 49999 THEN 'Purchase' ELSE 'page' END, now()
		FROM range(50000) t(i)`, site)
	for b.Loop() {
		state, err := s.GetSiteSetupState(b.Context(), site)
		if err != nil || !state.HasEcommerceEvents {
			b.Fatalf("expected ecommerce setup signal: %v", err)
		}
	}
}

func BenchmarkListWebhookJobs(b *testing.B) {
	s := listQueryTestStore(b)
	listBenchmarkExec(b, s, `
		INSERT INTO webhook_events (id, event_type, api_version, payload_json, occurred_at, created_at)
		SELECT md5(i::VARCHAR)::UUID, 'test', 'v1', '{}', now(), now() FROM range(10000) t(i)`)
	listBenchmarkExec(b, s, `
		INSERT INTO webhook_deliveries (event_id, webhook_id, event_type, webhook_name, destination_url,
			signing_secret, payload_json, status, created_at, updated_at)
		SELECT id, uuid(), event_type, 'fixture', '', '', '{}', 'pending', now(), now() FROM webhook_events`)
	rows, err := s.db.QueryContext(b.Context(), "SELECT id FROM webhook_events LIMIT 500")
	if err != nil {
		b.Fatal(err)
	}
	defer rows.Close()
	var inputs []WebhookEventInput
	for rows.Next() {
		input := WebhookEventInput{Deduplicate: true}
		if err := rows.Scan(&input.ID); err != nil {
			b.Fatal(err)
		}
		inputs = append(inputs, input)
	}
	if err := rows.Err(); err != nil {
		b.Fatal(err)
	}
	for _, n := range []int{1, 50, 500} {
		b.Run(fmt.Sprintf("events_%d", n), func(b *testing.B) {
			for b.Loop() {
				jobs, err := s.existingWebhookDeliveryJobs(b.Context(), inputs[:n])
				if err != nil || len(jobs) != n {
					b.Fatalf("got %d webhook events, want %d: %v", len(jobs), n, err)
				}
			}
		})
	}
}
