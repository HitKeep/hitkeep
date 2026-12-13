package worker

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
)

func TestRetentionCutoffUsesUTCDaysAcrossDST(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		now, cutoff, settled string
	}{
		{"2026-04-10T23:30:00Z", "2026-03-11T23:30:00Z", "2026-04-07"},
		{"2026-11-05T00:30:00Z", "2026-10-06T00:30:00Z", "2026-11-01"},
	} {
		now, err := time.Parse(time.RFC3339, tc.now)
		if err != nil {
			t.Fatal(err)
		}
		now = now.In(berlin)
		cutoff := database.RetentionCutoff(now, 30)
		if cutoff.Format(time.RFC3339) != tc.cutoff || !database.RetentionCutoff(now, 0).IsZero() {
			t.Fatalf("retention at %v: %v", now, cutoff)
		}
		first, last, err := searchConsoleV2Dates(now, 30, database.SearchConsoleScopeOverall)
		if err != nil || first.Format(time.DateOnly) != retentionCutoffDate(cutoff) || last.Format(time.DateOnly) != tc.settled {
			t.Fatalf("UTC retention and Pacific settlement at %v: %v to %v, %v", now, first, last, err)
		}
	}
}

func TestRetentionDailyCutoffMatchesExportAndPrune(t *testing.T) {
	ctx := t.Context()
	store := newTestStore(t)
	site := seedSite(t, ctx, store, 30)
	// Local August 3 is still August 2 in UTC. A timestamp comparison
	// would incorrectly include the entire UTC cutoff day.
	cutoff := time.Date(2026, 8, 3, 1, 30, 0, 0, time.FixedZone("east", 10*60*60))
	const expired = "2026-08-01"
	const retained = "2026-08-02"
	seeds := map[string]string{
		"imported_traffic_daily":          "INSERT INTO imported_traffic_daily (site_id, date, import_id, source_file) VALUES (?, ?, uuid(), 'traffic.csv')",
		"imported_ga4_views_daily":        "INSERT INTO imported_ga4_views_daily (site_id, date, import_id, views) VALUES (?, ?, uuid(), 12)",
		"imported_dimension_daily":        "INSERT INTO imported_dimension_daily (site_id, date, import_id, source_file, dimension, name) VALUES (?, ?, uuid(), 'traffic.csv', 'city', 'Bonn')",
		"imported_event_daily":            "INSERT INTO imported_event_daily (site_id, date, import_id, source_file, event_name) VALUES (?, ?, uuid(), 'events.csv', 'signup')",
		"imported_event_dimensions_daily": "INSERT INTO imported_event_dimensions_daily (site_id, date, import_id, source_file, event_name, dimension, name) VALUES (?, ?, uuid(), 'events.csv', 'signup', 'city', 'Bonn')",
		"imported_event_properties_daily": "INSERT INTO imported_event_properties_daily (site_id, date, import_id, source_file, event_name, property_key, property_value) VALUES (?, ?, uuid(), 'events.csv', 'signup', 'plan', 'test')",
		"search_console_facts":            "INSERT INTO search_console_facts (site_id, date, property_uri) VALUES (?, ?, 'sc-domain:fixture.test')",
		"search_console_totals_days":      "INSERT INTO search_console_totals_days (site_id, date, property_uri, data_state) VALUES (?, ?, 'sc-domain:fixture.test', 'final')",
	}
	for _, query := range seeds {
		for _, day := range []string{expired, retained} {
			if err := store.Exec(ctx, query, site, day); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, day := range []string{expired, retained} {
		if err := store.Exec(ctx, "INSERT INTO hit_rollups_daily (site_id, bucket, visitors, pageviews) VALUES (?, ?, 1, 1)", site, day); err != nil {
			t.Fatal(err)
		}
	}
	key := database.SearchConsoleV2Key{
		SiteID: site, PropertyURI: "sc-domain:fixture.test", Revision: uuid.New(),
		Scope: database.SearchConsoleScopeGenerativeAI,
	}
	last := cutoff.UTC().Truncate(24 * time.Hour)
	first := last.AddDate(0, 0, -1)
	run, err := store.BeginSearchConsoleV2Import(ctx, key, first, last)
	if err != nil {
		t.Fatal(err)
	}
	for _, day := range []time.Time{first, last} {
		for _, dataset := range database.SearchConsoleV2Datasets(key.Scope) {
			if err := store.StageSearchConsoleV2Cell(ctx, run, database.SearchConsoleV2Cell{Date: day, Dataset: dataset}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := store.PublishSearchConsoleV2Import(ctx, run); err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Time{cutoff.Add(-time.Second), cutoff} {
		if err := store.CreateHit(ctx, &api.Hit{
			SiteID: site, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: at, Path: "/cutoff",
		}); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := store.DB().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	counts, err := countRetainedRows(ctx, tx, site, cutoff)
	if rollbackErr := tx.Rollback(); rollbackErr != nil {
		t.Fatal(rollbackErr)
	}
	if err != nil || counts.Hits != 1 || counts.ImportedTraffic != 1 || counts.ImportedDimensions != 1 ||
		counts.ImportedEvents != 1 || counts.ImportedEventDimensions != 1 || counts.ImportedEventProperties != 1 ||
		counts.SearchConsoleFacts != 1 || counts.SearchConsoleTotalsDays != 1 || counts.ImportedGA4Views != 1 ||
		!counts.SearchConsoleV2Due || counts.Rollups != 1 {
		t.Fatalf("expired counts=%+v, err=%v", counts, err)
	}
	archive := filepath.Join(t.TempDir(), "cutoff.parquet")
	w := NewRetentionWorker(newTestTenantMgr(t, store), filepath.Dir(archive), 365, nil)
	if err := w.archiveAndPrune(ctx, store.DB(), site, cutoff, archive); err != nil {
		t.Fatal(err)
	}
	var valid bool
	err = store.DB().QueryRowContext(ctx, `
		SELECT count(*) FILTER (WHERE _source = 'search_console_v2') = 3
			AND bool_and(date = ? AND generation = ?) FILTER (WHERE _source = 'search_console_v2')
			AND (SELECT count(*) = 3 AND bool_and(date = ?) FROM search_console_v2_cells WHERE site_id = ?)
			AND count(*) FILTER (WHERE _source = 'hit_rollups_daily') = 1
			AND bool_and(bucket::DATE = ?) FILTER (WHERE _source = 'hit_rollups_daily')
			AND (SELECT count(*) = 1 AND bool_and(bucket = ?) FROM hit_rollups_daily WHERE site_id = ?)
		FROM read_parquet(?)
	`, expired, run.Generation, retained, site, expired, retained, site, archive).Scan(&valid)
	if err != nil || !valid {
		t.Fatalf("wrong archive or retention boundary for empty cells and daily buckets: %v", err)
	}
	for table := range seeds {
		var cold, hot string
		if err := store.DB().QueryRowContext(ctx, `
			SELECT string_agg(date::VARCHAR, ',') FROM read_parquet(?) WHERE site_id = ? AND _source = ?
		`, archive, site, table).Scan(&cold); err != nil {
			t.Fatalf("read archived %s: %v", table, err)
		}
		if err := store.DB().QueryRowContext(ctx, "SELECT string_agg(date::VARCHAR, ',') FROM "+table+" WHERE site_id = ?", site).Scan(&hot); err != nil {
			t.Fatalf("read retained %s: %v", table, err)
		}
		if cold != expired || hot != retained {
			t.Fatalf("%s archived=%s retained=%s", table, cold, hot)
		}
	}
	var coldHits, hotHits int
	if err := store.DB().QueryRowContext(ctx, `
		SELECT (SELECT count(*) FROM read_parquet(?) WHERE _source = 'hits' AND timestamp = ?),
		       (SELECT count(*) FROM hits WHERE site_id = ? AND timestamp = ?)
	`, archive, cutoff.Add(-time.Second), site, cutoff).Scan(&coldHits, &hotHits); err != nil || coldHits != 1 || hotHits != 1 {
		t.Fatalf("native timestamp boundary archived=%d retained=%d err=%v", coldHits, hotHits, err)
	}
}
