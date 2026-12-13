package worker

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/importables"
)

func TestRetentionSearchConsoleOfflineRecovery(t *testing.T) {
	ctx := t.Context()
	store := newTestStore(t)
	site := seedSite(t, ctx, store, 7)
	team, err := store.GetSiteTenantID(ctx, site)
	if err != nil {
		t.Fatal(err)
	}
	mapProperty := func(uri string) uuid.UUID {
		t.Helper()
		if err := store.UpsertGoogleSearchConsoleSiteMapping(ctx, database.GoogleSearchConsoleSiteMappingInput{
			SiteID: site, TeamID: team, PropertyURI: uri,
		}); err != nil {
			t.Fatal(err)
		}
		mapping, err := store.GetGoogleSearchConsoleSiteMapping(ctx, site)
		if err != nil || mapping == nil {
			t.Fatalf("fixture mapping: %v", err)
		}
		return mapping.Revision
	}
	previous := mapProperty("sc-domain:example.org")
	mapProperty("https://example.org/")
	first := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 0, 1)
	overall := database.SearchConsoleV2Key{
		SiteID: site, PropertyURI: "sc-domain:example.org", Revision: mapProperty("sc-domain:example.org"),
		Scope: database.SearchConsoleScopeOverall,
	}
	ai := overall
	ai.Scope = database.SearchConsoleScopeGenerativeAI

	// Each scope has two page facts on the first date and no results at
	// all on the second. Include an integer too large for a DOUBLE.
	const clicks = 1<<53 + 1
	publish := func(t *testing.T, target *database.Store, key database.SearchConsoleV2Key, end time.Time, empty bool) uuid.UUID {
		t.Helper()
		run, err := target.BeginSearchConsoleV2Import(ctx, key, first, end)
		if err != nil {
			t.Fatal(err)
		}
		for day := first; !day.After(end); day = day.AddDate(0, 0, 1) {
			for _, dataset := range database.SearchConsoleV2Datasets(key.Scope) {
				cell := database.SearchConsoleV2Cell{Date: day, Dataset: dataset}
				if !empty && day.Equal(first) {
					switch dataset {
					case "property":
						cell.AggregationType = "byProperty"
						cell.Facts = []database.SearchConsoleV2Fact{{Clicks: clicks, Impressions: clicks + 1}}
					case "pages":
						cell.AggregationType = "byPage"
						cell.Facts = []database.SearchConsoleV2Fact{{Page: "/a", Clicks: 1, Impressions: 2}, {Page: "/b", Impressions: 3}}
					case "audience":
						if key.Scope == database.SearchConsoleScopeGenerativeAI {
							cell.AggregationType = "byProperty"
							cell.Facts = []database.SearchConsoleV2Fact{{Country: "DEU", Device: "TABLET", Clicks: 3, Impressions: 5}}
						}
					case "detail":
						cell.AggregationType = "byPage"
						cell.Facts = []database.SearchConsoleV2Fact{{Query: "fixture", Page: "/a", Country: "us", Device: "mobile", Impressions: 4, Position: new(2.25)}}
					}
				}
				if err := target.StageSearchConsoleV2Cell(ctx, run, cell); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := target.PublishSearchConsoleV2Import(ctx, run); err != nil {
			t.Fatal(err)
		}
		return run.Generation
	}

	generations := map[database.SearchConsoleV2Key]uuid.UUID{
		overall: publish(t, store, overall, last, false),
		ai:      publish(t, store, ai, last, false),
	}
	before := make(map[database.SearchConsoleV2Key][]database.SearchConsoleV2Coverage)
	for key := range generations {
		cells, err := store.SearchConsoleV2Coverage(ctx, key, first, last)
		if err != nil || len(cells) != 2*len(database.SearchConsoleV2Datasets(key.Scope)) {
			t.Fatalf("fixture coverage %s: %+v %v", key.Scope, cells, err)
		}
		before[key] = cells
	}
	stageRetentionCell(t, ctx, store, ai, first)
	if err := store.CreateHit(ctx, &api.Hit{
		SiteID: site, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: first, Path: "/archive",
	}); err != nil {
		t.Fatal(err)
	}
	// Identical imported rows must survive COPY and EXCEPT ALL with their
	// original multiplicity, even in a mixed archive.
	if err := store.Exec(ctx, `
		INSERT INTO imported_traffic_daily (site_id, import_id, date, source_file)
		SELECT ?, ?, ?, 'fixture.csv' FROM range(2)
	`, site, uuid.New(), first); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	archive := filepath.Join(dir, "site_fixture.parquet")
	w := NewRetentionWorker(nil, dir, 7, nil)
	if err := w.archiveAndPrune(ctx, store.DB(), site, last.AddDate(0, 0, 1), archive); err != nil {
		t.Fatal(err)
	}

	// 22 cells across both dates and scopes, plus one extra row per pages
	// result on the first date. Only eight rows carry actual facts.
	const projected = 24
	t.Run("no control or wrong owner", func(t *testing.T) {
		path := newRetentionRecoveryTenant(t, site, nil)
		summary, err := database.ImportRetentionArchives(ctx, path, []string{archive})
		if err != nil || summary.Skipped["search_console_v2"] != projected || summary.Imported["hits"] != 1 {
			t.Fatalf("without control: %+v %v", summary, err)
		}
		summary, err = store.ImportTenantRetentionArchives(ctx, uuid.New(), path, []string{archive})
		if err != nil || summary.Skipped["search_console_v2"] != projected {
			t.Fatalf("wrong tenant: %+v %v", summary, err)
		}
	})
	t.Run("fresh tenant and replay", func(t *testing.T) {
		path := newRetentionRecoveryTenant(t, site, nil)
		for i := range 2 {
			summary, err := store.ImportTenantRetentionArchives(ctx, team, path, []string{archive})
			if err != nil || summary.Files != 1 {
				t.Fatalf("attempt %d: %+v %v", i+1, summary, err)
			}
			for source, count := range map[string]int64{"search_console_v2": projected, "hits": 1, "imported_traffic_daily": 2} {
				if summary.Imported[source] != int64(1-i)*count || summary.Skipped[source] != int64(i)*count {
					t.Fatalf("attempt %d: %+v", i+1, summary)
				}
			}
		}
		restored := openRetentionRecoveryTenant(t, path)
		for key, want := range before {
			got, err := restored.SearchConsoleV2Coverage(ctx, key, first, last)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("coverage %s: %+v want %+v, err=%v", key.Scope, got, want, err)
			}
			remapped, otherProperty, otherSite := key, key, key
			remapped.Revision = uuid.New()
			otherProperty.PropertyURI = "https://example.org/"
			otherSite.SiteID = uuid.New()
			for _, wrong := range []database.SearchConsoleV2Key{remapped, otherProperty, otherSite} {
				if leaked, err := restored.SearchConsoleV2Coverage(ctx, wrong, first, last); err != nil || len(leaked) != 0 {
					t.Fatalf("coverage escaped its original mapping: %+v %v", leaked, err)
				}
			}
		}
		var valid bool
		err := restored.DB().QueryRowContext(ctx, `
			SELECT (SELECT count(*) FROM search_console_v2_imports) = 0
				AND (SELECT count(*) FROM search_console_v2_cells) = 22
				AND (SELECT count(*) FROM search_console_v2_facts) = 8
				AND count(*) = 8
				AND count(*) FILTER (WHERE f.scope = 'generativeAi' AND f.dataset = 'audience' AND f.country = 'DEU'
					AND f.device = 'TABLET' AND f.clicks = 3 AND f.impressions = 5 AND f.position IS NULL) = 1
				AND count(*) FILTER (WHERE f.dataset = 'property' AND clicks = ? AND impressions = ?) = 2
				AND count(*) FILTER (WHERE f.dataset = 'pages' AND f.page IN ('/a', '/b') AND f.position IS NULL) = 4
				AND count(*) FILTER (WHERE f.query = 'fixture' AND f.country = 'USA' AND f.device = 'MOBILE' AND f.position = 2.25) = 1
			FROM search_console_v2_cells c
			JOIN search_console_v2_facts f USING (site_id, scope, generation, date, dataset)
			WHERE c.site_id = ? AND c.mapping_revision = ? AND c.property_uri = ? AND c.date = ?
				AND ((c.scope = 'overall' AND c.generation = ?) OR (c.scope = 'generativeAi' AND c.generation = ?))
		`, int64(clicks), int64(clicks+1), site, overall.Revision, overall.PropertyURI, first, generations[overall], generations[ai]).Scan(&valid)
		if err != nil || !valid {
			t.Fatalf("restored incorrect facts or staging: %v", err)
		}
	})

	t.Run("existing publication and pending generation win", func(t *testing.T) {
		var newer uuid.UUID
		path := newRetentionRecoveryTenant(t, site, func(tenant *database.Store) {
			newer = publish(t, tenant, ai, first, true)
			// A tenant backup taken before the archived publication.
			if err := tenant.Exec(ctx, `
				INSERT INTO search_console_v2_imports (site_id, scope, property_uri, mapping_revision, generation, start_date, end_date)
				VALUES (?, ?, ?, ?, ?, ?, ?)
			`, site, overall.Scope, overall.PropertyURI, overall.Revision, generations[overall], first, last); err != nil {
				t.Fatal(err)
			}
		})
		summary, err := store.ImportTenantRetentionArchives(ctx, team, path, []string{archive})
		// Only the empty AI date is safe to insert.
		if err != nil || summary.Imported["search_console_v2"] != 3 || summary.Skipped["search_console_v2"] != projected-3 {
			t.Fatalf("unexpected conflict summary: %+v %v", summary, err)
		}
		restored := openRetentionRecoveryTenant(t, path)
		var valid bool
		err = restored.DB().QueryRowContext(ctx, `
			SELECT count(*) = 6 AND count(*) FILTER (WHERE generation = ?) = 3
				AND count(*) FILTER (WHERE generation = ? AND date = ?) = 3
				AND (SELECT count(*) FROM search_console_v2_facts) = 0
				AND (SELECT count(*) FROM search_console_v2_imports WHERE generation = ?) = 1
			FROM search_console_v2_cells
		`, newer, generations[ai], last, generations[overall]).Scan(&valid)
		if err != nil || !valid {
			t.Fatalf("overwrote active or staged data: %v", err)
		}
	})

	t.Run("foreign site", func(t *testing.T) {
		path := newRetentionRecoveryTenant(t, uuid.New(), nil)
		summary, err := store.ImportTenantRetentionArchives(ctx, team, path, []string{archive})
		if err != nil || summary.Imported["search_console_v2"] != 0 || summary.Skipped["search_console_v2"] != projected {
			t.Fatalf("foreign site: %+v %v", summary, err)
		}
	})

	rewrite := func(t *testing.T, query string) string {
		t.Helper()
		file := filepath.Join(t.TempDir(), "fixture.parquet")
		// #nosec G201 -- fixed test projections and escaped temporary paths.
		sql := fmt.Sprintf("COPY (WITH src AS (SELECT * FROM read_parquet('%s')) %s) TO '%s' (FORMAT PARQUET)",
			strings.ReplaceAll(archive, "'", "''"), query, strings.ReplaceAll(file, "'", "''"))
		if err := store.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
		return file
	}

	t.Run("current grant and newest whole day in either order", func(t *testing.T) {
		// A monthly backfill includes both days, even though the first
		// retention pass archives only one hit. Regeneration after the
		// prune emits a different snapshot for the very same key.
		month := first.AddDate(0, -1, 0)
		session := uuid.New()
		for day := range 2 {
			if err := store.CreateHit(ctx, &api.Hit{
				SiteID: site, SessionID: session, PageID: uuid.New(), Timestamp: month.AddDate(0, 0, day), Path: "/month",
			}); err != nil {
				t.Fatal(err)
			}
		}
		if err := store.BackfillRollups(ctx, site); err != nil {
			t.Fatal(err)
		}
		early := filepath.Join(dir, "early.parquet")
		if err := w.archiveAndPrune(ctx, store.DB(), site, month.AddDate(0, 0, 1), early); err != nil {
			t.Fatal(err)
		}
		if err := store.BackfillRollups(ctx, site); err != nil {
			t.Fatal(err)
		}

		// Even a later timestamp cannot make an old grant current. The new
		// empty publication must win over all four original AI rows.
		stale := rewrite(t, fmt.Sprintf(`
			SELECT * REPLACE ('%s'::UUID AS mapping_revision, '%s'::UUID AS generation,
				published_at + INTERVAL '1 day' AS published_at)
			FROM src WHERE scope = 'generativeAi' AND date = DATE '2026-11-01'
		`, previous, uuid.New()))
		newer := publish(t, store, ai, first, true)
		job, err := store.CreateSiteImportUpload(ctx, site, uuid.Nil, importables.ProviderGA4, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.MarkImportCompleted(ctx, site, job.ID, 1, &api.ImportManifest{
			Provider: importables.ProviderGA4, TimeZone: "UTC", DateStart: &first, DateEnd: &first,
		}); err != nil {
			t.Fatal(err)
		}
		if err := store.Exec(ctx, "INSERT INTO imported_ga4_views_daily VALUES (?, ?, ?, 2)", site, job.ID, first); err != nil {
			t.Fatal(err)
		}
		if err := store.ReplaceSearchConsoleFacts(ctx, database.SearchConsoleFactScope{
			SiteID: site, PropertyURI: ai.PropertyURI, MappingRevision: ai.Revision, StartDate: first, EndDate: first, TotalsComplete: true,
		}, []database.SearchConsoleFactInput{{Date: first}}); err != nil {
			t.Fatal(err)
		}
		mixed := filepath.Join(dir, "mixed.parquet")
		if err := w.archiveAndPrune(ctx, store.DB(), site, last, mixed); err != nil {
			t.Fatal(err)
		}
		for file, want := range map[string]int{early: 2, mixed: 1} {
			var views int
			if err := store.DB().QueryRowContext(ctx, "SELECT pageviews FROM read_parquet(?) WHERE _source = 'hit_rollups_monthly'", file).Scan(&views); err != nil || views != want {
				t.Fatalf("fixture monthly views=%d want=%d err=%v", views, want, err)
			}
		}
		for _, files := range [][]string{{stale, archive, early, mixed}, {mixed, early, archive, stale}} {
			path := newRetentionRecoveryTenant(t, site, func(dst *database.Store) {
				if err := dst.Exec(ctx, "INSERT INTO imported_ga4_views_daily VALUES (?, ?, ?, 99)", site, uuid.New(), first); err != nil {
					t.Fatal(err)
				}
				if err := dst.Exec(ctx, `
					INSERT INTO search_console_facts (site_id, date, property_uri, query)
					SELECT ?, ?, 'sc-domain:other.test', i::VARCHAR FROM range(35000) r(i)
				`, uuid.New(), first); err != nil {
					t.Fatal(err)
				}
			})
			for attempt := range 2 {
				summary, err := store.ImportTenantRetentionArchives(ctx, team, path, files)
				want := int64(1-attempt) * (projected - 4 + 3)
				if err != nil || summary.Files != 4 || summary.Imported["search_console_v2"] != want ||
					summary.Skipped["search_console_v2"] != projected+4+3-want || summary.Skipped["imported_ga4_views_daily"] != 1 ||
					summary.Imported["hit_rollups_monthly"] != int64(1-attempt) || summary.Skipped["hit_rollups_monthly"] != int64(1+attempt) ||
					summary.Imported["session_rollups_monthly"] != int64(1-attempt) || summary.Skipped["session_rollups_monthly"] != int64(1+attempt) ||
					summary.Imported["search_console_facts"] != int64(1-attempt) || summary.Imported["search_console_totals_days"] != int64(1-attempt) {
					t.Fatalf("attempt %d: %+v %v", attempt, summary, err)
				}
			}
			dst := openRetentionRecoveryTenant(t, path)
			var valid bool
			err := dst.DB().QueryRowContext(ctx, `
				SELECT count(*) = 22 AND bool_and(mapping_revision = ?)
					AND count(*) FILTER (WHERE generation = ? AND date = ? AND row_count = 0) = 3
					AND (SELECT count(*) FROM search_console_v2_facts WHERE scope = 'generativeAi') = 0
					AND (SELECT views FROM imported_ga4_views_daily) = 99
					AND (SELECT count(*) = 2 AND sum(pageviews) = 2 FROM hit_rollups_hourly)
					AND (SELECT count(*) = 2 AND sum(pageviews) = 2 FROM hit_rollups_daily)
					AND (SELECT count(*) = 1 AND bool_and(bucket = ? AND pageviews = 2 AND visitors = 1) FROM hit_rollups_monthly)
					AND (SELECT count(*) = 1 AND bool_and(bucket = ? AND pageviews = 2 AND sessions = 1
						AND bounced_sessions = 0 AND duration_sum_seconds = 86400) FROM session_rollups_monthly)
					AND (SELECT count(*) FROM search_console_facts) = 35001
				FROM search_console_v2_cells
			`, ai.Revision, newer, first, month, month).Scan(&valid)
			if err != nil || !valid {
				t.Fatalf("wrong grant, publication or live data: %v", err)
			}
		}
	})

	t.Run("ambiguous latest generation leaves only that day out", func(t *testing.T) {
		tied := rewrite(t, fmt.Sprintf(`
			SELECT * REPLACE ('%s'::UUID AS generation) FROM src
			WHERE scope = 'generativeAi' AND date = DATE '2026-11-01'
		`, uuid.New()))
		path := newRetentionRecoveryTenant(t, site, nil)
		summary, err := store.ImportTenantRetentionArchives(ctx, team, path, []string{tied, archive, archive})
		if err != nil || summary.Imported["search_console_v2"] != projected-4 || summary.Skipped["search_console_v2"] != projected+8 {
			t.Fatalf("ambiguous generation: %+v %v", summary, err)
		}
		dst := openRetentionRecoveryTenant(t, path)
		got, err := dst.SearchConsoleV2Coverage(ctx, ai, first, last)
		if err != nil || len(got) != 3 || !got[0].Date.Equal(last) {
			t.Fatalf("ambiguous day leaked: %+v %v", got, err)
		}
	})

	t.Run("legacy projection without identity", func(t *testing.T) {
		path := newRetentionRecoveryTenant(t, site, nil)
		file := rewrite(t, "SELECT * EXCLUDE (mapping_revision, generation) FROM src")
		summary, err := store.ImportTenantRetentionArchives(ctx, team, path, []string{file})
		if err != nil || summary.Imported["search_console_v2"] != 0 || summary.Skipped["search_console_v2"] != projected || summary.Imported["hits"] != 1 {
			t.Fatalf("legacy projection: %+v %v", summary, err)
		}
	})

	t.Run("invalid files roll back every source", func(t *testing.T) {
		path := newRetentionRecoveryTenant(t, site, nil)
		for _, query := range []string{
			"SELECT * FROM src WHERE scope IS DISTINCT FROM 'generativeAi' OR dataset IS DISTINCT FROM 'audience'",
			"SELECT * REPLACE (CASE WHEN country = 'DEU' THEN 'byPage' ELSE aggregation_type END AS aggregation_type) FROM src",
			"SELECT * REPLACE (CASE WHEN country = 'DEU' THEN 'TV' ELSE device END AS device) FROM src",
			"SELECT * REPLACE (CASE WHEN country = 'DEU' THEN '123' ELSE country END AS country) FROM src",
			"SELECT * REPLACE (CASE WHEN country = 'DEU' THEN 1.0 ELSE position END AS position) FROM src",
			"SELECT * REPLACE (CASE WHEN country = 'DEU' THEN '/a' ELSE page END AS page) FROM src",
			"SELECT * FROM src WHERE dataset IS DISTINCT FROM 'detail'",
			"SELECT * FROM src WHERE page IS DISTINCT FROM '/b'",
			"SELECT * REPLACE (CASE WHEN page = '/b' THEN '/a' ELSE page END AS page) FROM src",
			"SELECT * REPLACE (CASE WHEN dataset = 'pages' THEN uuid() ELSE generation END AS generation) FROM src",
			"SELECT * REPLACE (NULL::UUID AS mapping_revision) FROM src",
			"SELECT * REPLACE (coalesce(clicks, 0) AS clicks) FROM src",
			"SELECT * REPLACE (NULL::TIMESTAMPTZ AS published_at) FROM src",
			"SELECT *, now() AS retired_at FROM src",
			"SELECT * REPLACE ('search_console_v2_imports' AS _source) FROM src",
			"SELECT * REPLACE ('search_console_v2_cells' AS _source) FROM src",
			"SELECT * REPLACE ('search_console_v2_facts' AS _source) FROM src",
		} {
			summary, err := store.ImportTenantRetentionArchives(ctx, team, path, []string{rewrite(t, query)})
			if err == nil || !strings.Contains(err.Error(), "Search Console") || summary.Files != 0 || len(summary.Imported) != 0 {
				t.Fatalf("invalid archive %q: %+v %v", query, summary, err)
			}
		}
		restored := openRetentionRecoveryTenant(t, path)
		var rows int
		err := restored.DB().QueryRowContext(ctx, `
			SELECT (SELECT count(*) FROM hits) + (SELECT count(*) FROM imported_traffic_daily)
				+ (SELECT count(*) FROM search_console_v2_imports) + (SELECT count(*) FROM search_console_v2_cells)
				+ (SELECT count(*) FROM search_console_v2_facts)
		`).Scan(&rows)
		if err != nil || rows != 0 {
			t.Fatalf("partial restore: %d rows, err=%v", rows, err)
		}
	})
}

func newRetentionRecoveryTenant(t *testing.T, site uuid.UUID, seed func(*database.Store)) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "restore.db")
	store := openRetentionRecoveryTenant(t, path)
	if err := store.MigrateTenant(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertSiteMirror(t.Context(), &api.Site{ID: site, Domain: "example.org"}); err != nil {
		t.Fatal(err)
	}
	if seed != nil {
		seed(store)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func openRetentionRecoveryTenant(t *testing.T, path string) *database.Store {
	t.Helper()
	store := database.NewStore(path)
	if err := store.Connect(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}
