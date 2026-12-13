package worker

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/database"
)

func TestRetentionWebSnapshotRecovery(t *testing.T) {
	ctx := t.Context()
	store := newTestStore(t)
	site := seedSite(t, ctx, store, 7)
	team, err := store.GetSiteTenantID(ctx, site)
	if err != nil {
		t.Fatal(err)
	}
	const property = "sc-domain:example.org"
	mapProperty := func(t *testing.T, uri string) uuid.UUID {
		t.Helper()
		if err := store.UpsertGoogleSearchConsoleSiteMapping(ctx, database.GoogleSearchConsoleSiteMappingInput{
			SiteID: site, TeamID: team, PropertyURI: uri,
		}); err != nil {
			t.Fatal(err)
		}
		mapping, err := store.GetGoogleSearchConsoleSiteMapping(ctx, site)
		if err != nil || mapping == nil {
			t.Fatalf("read mapping: %v", err)
		}
		return mapping.Revision
	}
	first := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	second := first.AddDate(0, 0, 1)
	cutoff := second.AddDate(0, 0, 1)
	scope := database.SearchConsoleFactScope{
		SiteID: site, PropertyURI: property, MappingRevision: mapProperty(t, property),
		StartDate: first, EndDate: second, TotalsComplete: true,
	}
	if err := store.ReplaceSearchConsoleFacts(ctx, scope, []database.SearchConsoleFactInput{
		{Date: first, Clicks: 4}, {Date: second, Clicks: 4},
		{Date: second, Query: "obsolete", Clicks: 1},
	}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	w := NewRetentionWorker(nil, dir, 7, nil)
	archive := func(name string) string {
		t.Helper()
		file := filepath.Join(dir, name+".parquet")
		if err := w.archiveAndPrune(ctx, store.DB(), site, cutoff, file); err != nil {
			t.Fatal(err)
		}
		return file
	}

	// A directory cannot be the COPY file. Next interrupt the transaction
	// after a successful external COPY and both tentative deletes.
	if err := w.archiveAndPrune(ctx, store.DB(), site, cutoff, dir); err == nil {
		t.Fatal("expected COPY failure")
	}
	interrupted := filepath.Join(dir, "interrupted.parquet")
	stop := errors.New("interrupt prune")
	err = w.archiveRetentionSnapshot(ctx, store.DB(), site, cutoff, interrupted, func(tx *sql.Tx) error {
		var empty bool
		if err := tx.QueryRowContext(ctx, `
			SELECT NOT EXISTS (SELECT 1 FROM search_console_facts)
				AND NOT EXISTS (SELECT 1 FROM search_console_totals_days)
		`).Scan(&empty); err != nil || !empty {
			t.Fatalf("expected tentative prune: %v", err)
		}
		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatalf("interrupt after COPY: %v", err)
	}
	var intact bool
	if err := store.DB().QueryRowContext(ctx, `
		SELECT count(*) = 2 AND sum(web_fact_count) = 3 AND (SELECT count(*) FROM search_console_facts) = 3
		FROM search_console_totals_days
	`).Scan(&intact); err != nil || !intact {
		t.Fatalf("failed retention lost a day: %v", err)
	}
	retry := archive("retry")
	scope.EndDate = first
	if err := store.ReplaceSearchConsoleFacts(ctx, scope, nil); err != nil {
		t.Fatal(err)
	}
	empty := archive("empty")
	scope.StartDate, scope.EndDate = second, second
	if err := store.ReplaceSearchConsoleFacts(ctx, scope, []database.SearchConsoleFactInput{
		{Date: second, Clicks: 5}, {Date: second, Clicks: 6, ImportedAt: first},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Exec(ctx, `
		INSERT INTO imported_traffic_daily (site_id, import_id, date, source_file) VALUES (?, ?, ?, 'fixture.csv')
	`, site, uuid.New(), second); err != nil {
		t.Fatal(err)
	}
	replacement := archive("replacement")

	t.Run("interrupted and retried copies agree", func(t *testing.T) {
		for _, files := range [][]string{{interrupted, retry}, {retry, interrupted}} {
			path := newRetentionRecoveryTenant(t, site, nil)
			summary, err := store.ImportTenantRetentionArchives(ctx, team, path, files)
			if err != nil || summary.Imported["search_console_facts"] != 3 || summary.Skipped["search_console_facts"] != 3 ||
				summary.Imported["search_console_totals_days"] != 2 || summary.Skipped["search_console_totals_days"] != 2 {
				t.Fatalf("duplicate complete copies: %+v err=%v", summary, err)
			}
		}
	})

	t.Run("whole replacements in either order", func(t *testing.T) {
		for _, files := range [][]string{{interrupted, retry, empty, replacement}, {replacement, empty, retry, interrupted}} {
			path := newRetentionRecoveryTenant(t, site, nil)
			for attempt := range 2 {
				summary, err := store.ImportTenantRetentionArchives(ctx, team, path, files)
				want := int64(1 - attempt)
				if err != nil || summary.Files != 4 || summary.Imported["search_console_facts"] != want ||
					summary.Skipped["search_console_facts"] != 7-want || summary.Imported["imported_traffic_daily"] != want ||
					summary.Imported["search_console_totals_days"] != 2*want || summary.Skipped["search_console_totals_days"] != 6-2*want {
					t.Fatalf("attempt %d: %+v err=%v", attempt, summary, err)
				}
			}
			dst := openRetentionRecoveryTenant(t, path)
			var valid bool
			if err := dst.DB().QueryRowContext(ctx, `
				SELECT count(*) = 2 AND bool_and(mapping_revision = ? AND replaced_at IS NOT NULL)
					AND count(*) FILTER (WHERE date = ? AND web_fact_count = 0) = 1
					AND count(*) FILTER (WHERE date = ? AND web_fact_count = 1) = 1
					AND (SELECT count(*) = 1 AND bool_and(date = ? AND clicks = 6 AND imported_at = ?) FROM search_console_facts)
				FROM search_console_totals_days
			`, scope.MappingRevision, first, second, second, first).Scan(&valid); err != nil || !valid {
				t.Fatalf("lost empty day or merged replacements: %v", err)
			}
		}
	})

	t.Run("live fact and live empty checkpoint both win", func(t *testing.T) {
		path := newRetentionRecoveryTenant(t, site, func(dst *database.Store) {
			if err := dst.Exec(ctx, "INSERT INTO search_console_facts (site_id, date, property_uri, clicks) VALUES (?, ?, ?, 6)", site, first, property); err != nil {
				t.Fatal(err)
			}
			if err := dst.ReplaceSearchConsoleFacts(ctx, scope, nil); err != nil {
				t.Fatal(err)
			}
		})
		summary, err := store.ImportTenantRetentionArchives(ctx, team, path, []string{retry})
		if err != nil || summary.Skipped["search_console_facts"] != 3 || summary.Skipped["search_console_totals_days"] != 2 {
			t.Fatalf("live days: %+v %v", summary, err)
		}
		dst := openRetentionRecoveryTenant(t, path)
		var valid bool
		if err := dst.DB().QueryRowContext(ctx, `
			SELECT count(*) = 1 AND sum(clicks) = 6 AND (SELECT count(*) = 1 AND bool_and(date = ? AND web_fact_count = 0)
				FROM search_console_totals_days) FROM search_console_facts
		`, second).Scan(&valid); err != nil || !valid {
			t.Fatalf("replaced live data: %v", err)
		}
	})

	rewrite := func(t *testing.T, query string) string {
		t.Helper()
		file := filepath.Join(t.TempDir(), "fixture.parquet")
		// #nosec G201 -- fixed test projections and escaped temporary paths.
		if err := store.Exec(ctx, fmt.Sprintf("COPY (WITH src AS (SELECT * FROM read_parquet('%s')) %s) TO '%s' (FORMAT PARQUET)",
			strings.ReplaceAll(replacement, "'", "''"), query, strings.ReplaceAll(file, "'", "''"))); err != nil {
			t.Fatal(err)
		}
		return file
	}
	t.Run("ambiguous or incomplete newest day never falls back", func(t *testing.T) {
		conflict := rewrite(t, "SELECT * REPLACE (clicks + 1 AS clicks) FROM src")
		missing := rewrite(t, "SELECT * FROM src WHERE _source = 'search_console_totals_days'")
		for _, files := range [][]string{{retry, replacement, conflict}, {missing, retry}} {
			path := newRetentionRecoveryTenant(t, site, nil)
			summary, err := store.ImportTenantRetentionArchives(ctx, team, path, files)
			if err != nil || summary.Imported["search_console_facts"] != 1 || summary.Imported["search_console_totals_days"] != 1 {
				t.Fatalf("ambiguous or incomplete replacement: %+v %v", summary, err)
			}
			dst := openRetentionRecoveryTenant(t, path)
			var valid bool
			if err := dst.DB().QueryRowContext(ctx, "SELECT count(*) = 1 AND bool_and(date = ? AND clicks = 4) FROM search_console_facts", first).Scan(&valid); err != nil || !valid {
				t.Fatalf("expected only the unaffected day: %v", err)
			}
		}
	})

	t.Run("legacy and unauthorized files", func(t *testing.T) {
		legacy := rewrite(t, "SELECT * EXCLUDE (mapping_revision, replaced_at, web_fact_count) FROM src WHERE _source <> 'search_console_totals_days'")
		path := newRetentionRecoveryTenant(t, site, nil)
		summary, err := store.ImportTenantRetentionArchives(ctx, team, path, []string{legacy})
		if err != nil || summary.Skipped["search_console_facts"] != 1 || summary.Imported["imported_traffic_daily"] != 1 {
			t.Fatalf("unbound facts: %+v %v", summary, err)
		}
		files := []string{replacement, empty}
		summary, err = database.ImportRetentionArchives(ctx, path, files)
		if err != nil || summary.Skipped["search_console_facts"] != 1 || summary.Skipped["search_console_totals_days"] != 2 {
			t.Fatalf("missing control: %+v %v", summary, err)
		}
		summary, err = store.ImportTenantRetentionArchives(ctx, uuid.New(), path, files)
		if err != nil || summary.Skipped["search_console_totals_days"] != 2 || summary.Skipped["search_console_facts"] != 1 {
			t.Fatalf("wrong owner: %+v %v", summary, err)
		}
		mapProperty(t, "https://example.org/")
		if mapProperty(t, property) == scope.MappingRevision {
			t.Fatal("expected new revision")
		}
		summary, err = store.ImportTenantRetentionArchives(ctx, team, path, files)
		if err != nil || summary.Skipped["search_console_facts"] != 1 || summary.Skipped["search_console_totals_days"] != 2 {
			t.Fatalf("same URI after remap: %+v %v", summary, err)
		}
	})
}
