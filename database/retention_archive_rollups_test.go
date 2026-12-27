package database

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func exportMonthlyArchive(t *testing.T, store *Store, projection string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "month.parquet")
	// #nosec G201 -- fixed test projections and escaped temporary path.
	if err := store.Exec(t.Context(), fmt.Sprintf("COPY (%s) TO '%s' (FORMAT PARQUET)", projection, escapeSQLString(path))); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestArchiveMonthlyRollupsRetryAfterFileFailure(t *testing.T) {
	ctx := t.Context()
	dst := newTenantTestFixtureStore(t)
	site, other, session := uuid.New(), uuid.New(), uuid.New()
	if err := dst.Exec(ctx, "INSERT INTO sites (id, domain) VALUES (?, 'a.test'), (?, 'b.test')", site, other); err != nil {
		t.Fatal(err)
	}
	if err := dst.Exec(ctx, `
		INSERT INTO goals (site_id, name, type, value, created_at) VALUES
			(?, 'path', 'path', '/buy', now()), (?, 'event', 'event', 'checkout', now()), (?, 'other', 'path', '/buy', now())
	`, site, site, site); err != nil {
		t.Fatal(err)
	}
	if err := dst.Exec(ctx, "INSERT INTO hits (site_id, session_id, page_id, timestamp, path) VALUES (?, ?, uuid(), '2026-10-01', '/buy')", site, session); err != nil {
		t.Fatal(err)
	}
	if err := dst.Exec(ctx, "INSERT INTO events (site_id, session_id, timestamp, name) VALUES (?, ?, '2026-10-01', 'checkout')", site, session); err != nil {
		t.Fatal(err)
	}
	// Duplicated raw hits must keep their multiplicity. The contradictory
	// goal copies are in one file, including two distinct goal types.
	file := exportMonthlyArchive(t, dst, `
		SELECT 'hits' AS _source, h.* FROM hits h CROSS JOIN range(2)
		UNION ALL BY NAME SELECT 'events' AS _source, * FROM events
		UNION ALL BY NAME SELECT 'hit_rollups_monthly' AS _source, site_id, DATE '2026-10-01' AS bucket,
			8::BIGINT AS pageviews, 5::BIGINT AS visitors FROM hits
		UNION ALL BY NAME SELECT 'goal_rollups_monthly' AS _source, site_id, id AS goal_id, DATE '2026-10-01' AS bucket,
			i AS conversions FROM goals CROSS JOIN range(4, 6) r(i) WHERE name <> 'other'
	`)
	bad := exportMonthlyArchive(t, dst, "SELECT 'search_console_v2_cells' AS _source")
	if err := dst.Exec(ctx, `
		DELETE FROM hits;
		DELETE FROM events;
		INSERT INTO goal_rollups_monthly SELECT site_id, id, DATE '2026-10-01', 77 FROM goals WHERE name = 'other';
		INSERT INTO hit_rollups_monthly SELECT id, DATE '2026-09-01', 99, 91 FROM sites;
		INSERT INTO hit_rollups_monthly SELECT id, DATE '2026-10-01', 88, 82 FROM sites;
		INSERT INTO hits (site_id, session_id, page_id, timestamp, path)
			SELECT id, uuid(), uuid(), d, '/buy' FROM sites CROSS JOIN (VALUES (DATE '2026-09-02'), (DATE '2026-10-02')) v(d);
		INSERT INTO events (site_id, session_id, timestamp, name)
			SELECT id, uuid(), DATE '2026-10-02', 'checkout' FROM sites
	`); err != nil {
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}

	partial, err := ImportRetentionArchives(ctx, dst.path, []string{file, bad})
	if err == nil || !strings.Contains(err.Error(), "internal Search Console") || !strings.Contains(err.Error(), "Retry the full archive set") || partial.Files != 1 ||
		partial.Imported["hits"] != 2 || partial.Imported["events"] != 1 || partial.Imported["goal_rollups_monthly"] != 0 {
		t.Fatalf("unexpected failed batch: %+v %v", partial, err)
	}
	for attempt := range 2 {
		summary, err := ImportRetentionArchives(ctx, dst.path, []string{file})
		if err != nil || summary.Files != 1 || summary.Imported["hits"] != 0 || summary.Skipped["hits"] != 2 ||
			summary.Imported["events"] != 0 || summary.Imported["goal_rollups_monthly"] != int64(2*(1-attempt)) ||
			summary.Skipped["goal_rollups_monthly"] != int64(2+2*attempt) || summary.Imported["hit_rollups_monthly"] != 0 {
			t.Fatalf("retry %d: %+v %v", attempt, summary, err)
		}
	}
	got := NewStore(dst.path)
	if err := got.Connect(); err != nil {
		t.Fatal(err)
	}
	defer got.Close()
	var ok bool
	if err := got.DB().QueryRowContext(ctx, `
		SELECT count(*) = 4
			AND count(*) FILTER (WHERE site_id = ? AND bucket = '2026-10-01' AND pageviews = 3 AND visitors = 2) = 1
			AND count(*) FILTER (WHERE site_id = ? AND bucket = '2026-10-01' AND pageviews = 88 AND visitors = 82) = 1
			AND count(*) FILTER (WHERE bucket = '2026-09-01' AND pageviews = 99 AND visitors = 91) = 2
			AND (SELECT count(*) = 3 AND bool_and(conversions = CASE WHEN g.name = 'other' THEN 77 ELSE 2 END)
				FROM goal_rollups_monthly r JOIN goals g ON g.id = r.goal_id WHERE r.site_id = ? AND r.bucket = '2026-10-01')
			AND NOT EXISTS (SELECT 1 FROM session_rollups_monthly)
		FROM hit_rollups_monthly
	`, site, other, site).Scan(&ok); err != nil || !ok {
		t.Fatalf("retry missed committed facts or changed unrelated metrics: %v", err)
	}
}

func TestArchiveMonthlyRollupsReportPartialRecovery(t *testing.T) {
	ctx := t.Context()
	source := newTenantTestFixtureStore(t)
	site, foreign, funnel := uuid.New(), uuid.New(), uuid.New()
	copyMonth := func(value int) string {
		t.Helper()
		// #nosec G201 -- UUIDs and integer literals generated by this test.
		return exportMonthlyArchive(t, source, fmt.Sprintf(`
			SELECT 'hit_rollups_monthly' AS _source, '%[1]s'::UUID AS site_id, d AS bucket, v::BIGINT AS pageviews, 1::BIGINT AS visitors
			FROM (VALUES (DATE '2026-01-01', %[4]d), (DATE '2026-02-01', 5), (DATE '2026-03-01', %[4]d)) x(d, v)
			UNION ALL BY NAME SELECT 'funnel_rollups_monthly' AS _source, id AS site_id, '%[3]s'::UUID AS funnel_id, d AS bucket,
				v::BIGINT AS entries, 1::BIGINT AS completions
			FROM (VALUES ('%[1]s'::UUID), ('%[2]s'::UUID)) s(id)
			CROSS JOIN (VALUES (DATE '2026-01-01', %[4]d), (DATE '2026-02-01', 9)) x(d, v)
		`, site, foreign, funnel, value))
	}
	a, b := copyMonth(3), copyMonth(7)
	// This source follows the conflicting files and must still commit.
	traffic := exportMonthlyArchive(t, source, fmt.Sprintf(`
		SELECT 'imported_traffic_daily' AS _source, '%s'::UUID AS site_id, uuid() AS import_id,
			DATE '2026-01-02' AS date, 'fixture.csv' AS source_file
	`, site))
	for _, files := range [][]string{{a, b, traffic}, {b, a, traffic}} {
		dst := newTenantTestFixtureStore(t)
		if err := dst.Exec(ctx, "INSERT INTO sites (id, domain) VALUES (?, 'example.test')", site); err != nil {
			t.Fatal(err)
		}
		if err := dst.Exec(ctx, "INSERT INTO hit_rollups_monthly VALUES (?, '2026-03-01', 90, 45)", site); err != nil {
			t.Fatal(err)
		}
		if err := dst.Close(); err != nil {
			t.Fatal(err)
		}
		for attempt := range 2 {
			summary, err := ImportRetentionArchives(ctx, dst.path, files)
			added := int64(1 - attempt)
			if err == nil || !strings.Contains(err.Error(), "partial archive recovery") || !strings.Contains(err.Error(), "retry") ||
				!strings.Contains(err.Error(), "hit_rollups_monthly: 1") || !strings.Contains(err.Error(), "funnel_rollups_monthly: 1") ||
				summary.Files != 3 || summary.Imported["imported_traffic_daily"] != added ||
				summary.Imported["hit_rollups_monthly"] != added || summary.Skipped["hit_rollups_monthly"] != 6-added ||
				summary.Imported["funnel_rollups_monthly"] != added || summary.Skipped["funnel_rollups_monthly"] != 8-added {
				t.Fatalf("partial recovery attempt %d: %+v %v", attempt, summary, err)
			}
		}
		got := NewStore(dst.path)
		if err := got.Connect(); err != nil {
			t.Fatal(err)
		}
		var ok bool
		if err := got.DB().QueryRowContext(ctx, `
			SELECT count(*) = 2 AND count(*) FILTER (WHERE bucket = '2026-02-01' AND pageviews = 5) = 1
				AND count(*) FILTER (WHERE bucket = '2026-03-01' AND pageviews = 90 AND visitors = 45) = 1
				AND (SELECT count(*) = 1 AND bool_and(site_id = ? AND bucket = '2026-02-01' AND entries = 9) FROM funnel_rollups_monthly)
				AND (SELECT count(*) FROM imported_traffic_daily) = 1
			FROM hit_rollups_monthly
		`, site).Scan(&ok); err != nil || !ok {
			t.Fatalf("arbitrary winner or missing recoverable data: %v", err)
		}
		if err := got.Close(); err != nil {
			t.Fatal(err)
		}
		// After reconciling the inputs, a retry fills only the two gaps.
		fixed, err := ImportRetentionArchives(ctx, dst.path, []string{a, traffic})
		if err != nil || fixed.Imported["hit_rollups_monthly"] != 1 || fixed.Imported["funnel_rollups_monthly"] != 1 ||
			fixed.Imported["imported_traffic_daily"] != 0 {
			t.Fatalf("retry with reconciled archive: %+v %v", fixed, err)
		}
	}
}

func TestGoalSeriesUsesCurrentSiteGoalsAfterArchiveImport(t *testing.T) {
	ctx := t.Context()
	store := newTenantTestFixtureStore(t)
	site, other := uuid.New(), uuid.New()
	active, deleted, foreign := uuid.New(), uuid.New(), uuid.New()
	if err := store.Exec(ctx, "INSERT INTO sites (id, domain) VALUES (?, 'one.test'), (?, 'two.test')", site, other); err != nil {
		t.Fatal(err)
	}
	if err := store.Exec(ctx, `
		INSERT INTO goals (id, site_id, name, type, value, created_at)
		VALUES (?, ?, 'Current', 'path', '/active', now()), (?, ?, 'Other', 'path', '/other', now())
	`, active, site, foreign, other); err != nil {
		t.Fatal(err)
	}
	// Historical rollups can outlive their definitions. Keep the active
	// summary readable even when there are no remaining raw hits.
	// #nosec G201 -- UUIDs generated by the test.
	file := exportMonthlyArchive(t, store, fmt.Sprintf(`
		SELECT s._source, '%s'::UUID AS site_id, t.goal_id, DATE '2026-03-01' AS bucket, t.conversions
		FROM (VALUES ('goal_rollups_hourly'), ('goal_rollups_daily'), ('goal_rollups_monthly')) s(_source)
		CROSS JOIN (VALUES ('%s'::UUID, 2), ('%s'::UUID, 3), ('%s'::UUID, 7)) t(goal_id, conversions)
	`, site, active, deleted, foreign))
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportRetentionArchives(ctx, store.path, []string{file}); err != nil {
		t.Fatal(err)
	}
	got := NewStore(store.path)
	if err := got.Connect(); err != nil {
		t.Fatal(err)
	}
	defer got.Close()
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	for _, days := range []int{1, 7, 366} {
		params := api.AnalyticsParams{SiteID: site, Start: start, End: start.AddDate(0, 0, days)}
		for _, ids := range [][]uuid.UUID{nil, {active}, {active, deleted}, {active, deleted, foreign}} {
			points, err := got.GetGoalTimeseries(ctx, params, ids)
			if err != nil || len(points) == 0 || points[0].Conversions != 2 {
				t.Fatalf("%d days with %d IDs: want only the two current conversions, got %v, %v", days, len(ids), points, err)
			}
		}
	}
}
