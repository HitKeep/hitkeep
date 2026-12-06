package database

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/importables"
)

func benchmarkWriteStore(b *testing.B) (*Store, uuid.UUID) {
	b.Helper()
	store := NewStore(":memory:")
	if err := store.Connect(); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = store.Close() })
	if err := store.MigrateTenant(b.Context()); err != nil {
		b.Fatal(err)
	}
	site := uuid.New()
	if err := store.UpsertSiteMirror(b.Context(), &api.Site{ID: site, Domain: "writes.example"}); err != nil {
		b.Fatal(err)
	}
	return store, site
}

// Sample the resident engine footprint after the first write, outside benchmark timing.
func reportDuckDBMemory(b *testing.B, store *Store) {
	b.Helper()
	var bytes int64
	if err := store.DB().QueryRowContext(b.Context(), "SELECT sum(memory_usage_bytes) FROM duckdb_memory()").Scan(&bytes); err != nil {
		b.Fatal(err)
	}
	b.ReportMetric(float64(bytes), "duckdb-B")
}

func benchmarkMixedPageVisibleTime(b *testing.B) {
	for _, size := range []int{10, 100, 500} {
		b.Run(fmt.Sprintf("batch_%d", size), func(b *testing.B) {
			store, site := benchmarkWriteStore(b)
			ctx := b.Context()
			if err := store.Exec(ctx, `INSERT INTO hits (site_id,page_id,session_id,timestamp,path)
				SELECT ?, uuid(), uuid(), now(), '/pricing' FROM range(100000)`, site); err != nil {
				b.Fatal(err)
			}
			samples := make([]api.PageVisibleTimeSample, size)
			want := make([]bool, size)
			if err := store.Exec(ctx, "CREATE TABLE seed_time AS SELECT * FROM page_visible_time LIMIT 0"); err != nil {
				b.Fatal(err)
			}
			for i := range samples {
				page := uuid.New()
				if i%5 == 3 {
					page = samples[i-1].PageID
				}
				samples[i] = api.PageVisibleTimeSample{SiteID: site, PageID: page, VisibleMS: 15000}
				want[i] = i%5 != 4
				if i%5 < 3 {
					if err := store.CreateHit(ctx, &api.Hit{SiteID: site, SessionID: uuid.New(), PageID: page, Timestamp: time.Now(), Path: "/article"}); err != nil {
						b.Fatal(err)
					}
				}
				if i%5 == 1 || i%5 == 2 {
					previous := 10000 * (i % 5)
					if err := store.Exec(ctx, "INSERT INTO seed_time VALUES (?, ?, ?)", site, page, previous); err != nil {
						b.Fatal(err)
					}
				}
			}
			first := true
			for b.Loop() {
				b.StopTimer()
				if err := store.Exec(ctx, "DELETE FROM page_visible_time; INSERT INTO page_visible_time SELECT * FROM seed_time"); err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
				got, err := store.applyPageVisibleTime(ctx, samples)
				b.StopTimer()
				if err != nil || !slices.Equal(got, want) {
					b.Fatalf("matched=%v want=%v err=%v", got, want, err)
				}
				if first {
					reportDuckDBMemory(b, store)
					first = false
				}
				b.StartTimer()
			}
		})
	}
}

func BenchmarkImportedDataSink(b *testing.B) {
	for _, size := range []int{500, 2000} {
		b.Run(fmt.Sprintf("rows_%d", size), func(b *testing.B) {
			store, site := benchmarkWriteStore(b)
			ctx := b.Context()
			importID := uuid.New()
			dates := make([]time.Time, size/5)
			for i := range dates {
				day := i
				if i%5 == 4 {
					day--
				}
				dates[i] = time.Date(2025, 1, 1+day, 0, 0, 0, 0, time.UTC)
			}
			first := true
			for b.Loop() {
				sink, err := NewImportedDataSink(ctx, store, site, importID)
				if err != nil {
					b.Fatal(err)
				}
				for _, day := range dates {
					if err := sink.PutTraffic(ctx, importables.TrafficRow{Date: day, Visitors: 20, Visits: 22, Pageviews: 35, SourceFile: "visitors.csv"}); err != nil {
						b.Fatal(err)
					}
					if err := sink.PutDimension(ctx, importables.DimensionRow{Date: day, Dimension: "country", Name: "DE", Visitors: 8, Visits: 12, Pageviews: 18, SourceFile: "locations.csv"}); err != nil {
						b.Fatal(err)
					}
					if err := sink.PutEvent(ctx, importables.EventRow{Date: day, EventName: "signup", Path: "/pricing", Visitors: 2, Events: 3, SourceFile: "events.csv"}); err != nil {
						b.Fatal(err)
					}
					if err := sink.PutEventProperty(ctx, importables.EventPropertyRow{Date: day, EventName: "signup", PropertyKey: "plan", PropertyValue: "pro", Visitors: 2, Events: 3, SourceFile: "properties.csv"}); err != nil {
						b.Fatal(err)
					}
					if err := sink.PutEventDimension(ctx, importables.EventDimensionRow{Date: day, EventName: "signup", Dimension: "country", Name: "DE", Visitors: 2, Events: 3, SourceFile: "event_locations.csv"}); err != nil {
						b.Fatal(err)
					}
				}
				if err := sink.Flush(ctx); err != nil {
					b.Fatal(err)
				}
				b.StopTimer()
				if got := sink.Rows(); got != int64(size*4/5) {
					b.Fatalf("inserted %d rows, want %d", got, size*4/5)
				}
				if first {
					reportDuckDBMemory(b, store)
					first = false
				}
				if _, err := store.DeleteImportedDataForImport(ctx, site, importID); err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
			}
		})
	}
}
