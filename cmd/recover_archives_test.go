package hitkeepcmd

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/afero"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/importables"
	"hitkeep/testutil/testdb"
)

func TestRecoverArchivesExplainsMissingTeamLayout(t *testing.T) {
	ctx := t.Context()
	controlPath := filepath.Join(t.TempDir(), "hitkeep.db")
	control := testdb.SharedAt(t, controlPath)
	if err := control.Close(); err != nil {
		t.Fatal(err)
	}
	team := uuid.NewString()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "site_flat.parquet"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	err := Recover(ctx, afero.NewOsFs(), []string{
		"import-archives", "-db", controlPath, "-data-path", t.TempDir(), "-archive-path", root, "-tenant", team,
	}, strings.NewReader(""), &stdout, &stderr, slog.New(slog.NewTextHandler(io.Discard, nil)), "")
	if err != nil || !strings.Contains(stdout.String(), "tenants/"+team+"/sites/<site-id>/site_*.parquet") || !strings.Contains(stdout.String(), "Only the default tenant") {
		t.Fatalf("missing team layout: %v stdout=%q stderr=%q", err, stdout.String(), stderr.String())
	}
}

func TestRecoverArchivesUsesCurrentGA4Jobs(t *testing.T) {
	ctx := t.Context()
	controlPath := filepath.Join(t.TempDir(), "hitkeep.db")
	control := testdb.SharedAt(t, controlPath)
	team, err := control.GetDefaultTenantID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	user, err := control.CreateUser(ctx, "archive@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	first, err := control.CreateSite(ctx, user, "first.example.test")
	if err != nil {
		t.Fatal(err)
	}
	second, err := control.CreateSite(ctx, user, "second.example.test")
	if err != nil {
		t.Fatal(err)
	}
	day := func(n int) time.Time { return time.Date(2026, 6, n, 0, 0, 0, 0, time.UTC) }
	complete := func(site uuid.UUID, start, end int) uuid.UUID {
		t.Helper()
		job, err := control.CreateSiteImportUpload(ctx, site, user, importables.ProviderGA4, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := control.MarkImportCompleted(ctx, site, job.ID, int64(end-start+1), &api.ImportManifest{
			Provider: importables.ProviderGA4, TimeZone: "Europe/Berlin", DateStart: new(day(start)), DateEnd: new(day(end)),
		}); err != nil {
			t.Fatal(err)
		}
		return job.ID
	}
	old := complete(first.ID, 1, 6)
	replacement := complete(first.ID, 2, 3)
	deleted := complete(first.ID, 7, 7)
	if err := control.MarkImportDeleted(ctx, first.ID, deleted); err != nil {
		t.Fatal(err)
	}
	gapped := complete(first.ID, 8, 10)
	reset := complete(second.ID, 1, 1)
	if _, err := control.ResetSiteStats(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	current := complete(second.ID, 2, 2)

	// A job may span multiple files. The old day before the replacement
	// cannot be joined to its remaining tail. The second site has a reset
	// followed by a new import, and stale or unowned records must stay gone.
	row := func(site, id uuid.UUID, d, views int) string {
		return fmt.Sprintf("('%s'::UUID, '%s'::UUID, DATE '%s', %d::BIGINT)", site, id, day(d).Format(time.DateOnly), views)
	}
	a := []string{
		row(first.ID, old, 1, 1), row(first.ID, old, 2, 2), row(first.ID, old, 3, 3),
		row(first.ID, old, 4, 4), row(first.ID, old, 5, 5),
		row(first.ID, deleted, 7, 7), row(first.ID, gapped, 8, 8), row(first.ID, gapped, 10, 10),
		row(first.ID, old, 11, 11), row(first.ID, uuid.New(), 12, 12),
	}
	// Split the old job across files with a duplicate of day five.
	b := []string{
		row(first.ID, replacement, 2, 20), row(first.ID, replacement, 3, 30),
		row(first.ID, old, 5, 5), row(first.ID, old, 6, 6),
	}
	c := []string{row(second.ID, reset, 1, 1), row(second.ID, current, 2, 22), row(second.ID, old, 3, 3)}
	roots := []string{t.TempDir(), t.TempDir()}
	for i, order := range [][][]string{{a, b, c}, {c, b, a}} {
		for index, records := range order {
			path := filepath.Join(roots[i], fmt.Sprintf("site_fixture_%d.parquet", index))
			// #nosec G201 -- typed fixture literals and escaped temporary path.
			query := fmt.Sprintf(`COPY (SELECT 'imported_ga4_views_daily' AS _source, *
				FROM (VALUES %s) AS src(site_id, import_id, date, views)) TO '%s' (FORMAT PARQUET)`,
				strings.Join(records, ", "), strings.ReplaceAll(path, "'", "''"))
			if err := control.Exec(ctx, query); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := control.Close(); err != nil {
		t.Fatal(err)
	}

	for _, root := range roots {
		data := t.TempDir()
		path := filepath.Join(data, "tenants", team.String(), "hitkeep.db")
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		dst := database.NewStore(path)
		if err := dst.Connect(); err != nil {
			t.Fatal(err)
		}
		if err := dst.MigrateTenant(ctx); err != nil {
			t.Fatal(err)
		}
		for _, site := range []*api.Site{first, second} {
			if err := dst.UpsertSiteMirror(ctx, site); err != nil {
				t.Fatal(err)
			}
		}
		if err := dst.Exec(ctx, "INSERT INTO imported_ga4_views_daily VALUES (?, ?, ?, 99)", first.ID, old, day(6)); err != nil {
			t.Fatal(err)
		}
		if err := dst.Close(); err != nil {
			t.Fatal(err)
		}
		for _, want := range []int{6, 0} {
			var stdout, stderr bytes.Buffer
			err := Recover(ctx, afero.NewOsFs(), []string{
				"import-archives", "-db", controlPath, "-data-path", data, "-archive-path", root, "-tenant", team.String(), "-yes",
			}, strings.NewReader(""), &stdout, &stderr, slog.New(slog.NewTextHandler(io.Discard, nil)), "")
			line := fmt.Sprintf("%-32s %8d imported %8d skipped", "imported_ga4_views_daily", want, len(a)+len(b)+len(c)-want)
			if err != nil || !strings.Contains(stdout.String(), line) {
				t.Fatalf("restore: %v stdout=%q stderr=%q", err, stdout.String(), stderr.String())
			}
		}

		shared := database.NewStore(controlPath)
		if err := shared.Connect(); err != nil {
			t.Fatal(err)
		}
		tenant := database.NewStore(path)
		if err := tenant.Connect(); err != nil {
			t.Fatal(err)
		}
		var count int
		if err := tenant.DB().QueryRowContext(ctx, "SELECT count(*) FROM imported_ga4_views_daily").Scan(&count); err != nil || count != 7 {
			t.Fatalf("unexpected history count %d: %v", count, err)
		}
		for _, tc := range []struct {
			site, job uuid.UUID
			days      int
			total     int64
			partial   bool
		}{
			{first.ID, old, 3, 108, true},
			{first.ID, replacement, 2, 50, false},
			{first.ID, gapped, 1, 10, true},
			{second.ID, current, 1, 22, false},
		} {
			job, err := shared.GetSiteImport(ctx, tc.site, tc.job)
			if err != nil {
				t.Fatal(err)
			}
			series, err := tenant.GA4ViewsForImport(ctx, job)
			if err != nil || series == nil || len(series.Days) != tc.days || series.TotalViews != tc.total || series.Partial != tc.partial {
				t.Fatalf("unreadable or incorrect history: %+v %v", series, err)
			}
		}
		if err := tenant.Close(); err != nil {
			t.Fatal(err)
		}
		if err := shared.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRecoverArchivesRequiresAnExistingControlAndNoPendingRecovery(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	controlPath := filepath.Join(root, "control.db")
	data := filepath.Join(root, "data")
	custom := filepath.Join(root, "custom")
	t.Setenv("HITKEEP_DB_RECOVERY_PATH", custom)
	run := func(want string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		err := Recover(ctx, afero.NewOsFs(), []string{
			"import-archives", "-db", controlPath, "-data-path", data, "-archive-path", root,
		}, strings.NewReader("no"), &stdout, &stderr, slog.New(slog.DiscardHandler), "")
		if recoveryExitCode(err) != 1 || !strings.Contains(stderr.String(), want) || stdout.Len() != 0 {
			t.Fatalf("expected refusal before confirmation: err=%v stdout=%q stderr=%q", err, stdout.String(), stderr.String())
		}
	}

	run("existing control database")
	if _, err := os.Lstat(controlPath); !os.IsNotExist(err) {
		t.Fatalf("opened a missing control database: %v", err)
	}

	control := testdb.SharedAt(t, controlPath)
	team, err := control.GetDefaultTenantID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := control.Close(); err != nil {
		t.Fatal(err)
	}
	tenantPath := filepath.Join(data, "tenants", team.String(), "hitkeep.db")
	writeRestoreTestFile(t, tenantPath, "untouched")
	writeRestoreTestFile(t, filepath.Join(root, "site_sample.parquet"), "discovery only")
	for _, target := range []string{controlPath, tenantPath} {
		marker := filepath.Join(custom, restoreTestDatabaseID(t, target)+".recovery.json")
		writeRestoreTestFile(t, marker, "pending")
		run("pending recovery")
		assertRestoreTestFile(t, marker, "pending")
		assertRestoreTestFile(t, tenantPath, "untouched")
		if err := os.Remove(marker); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRecoverArchivesReportsCommittedFilesOnConflict(t *testing.T) {
	ctx := t.Context()
	controlPath := filepath.Join(t.TempDir(), "hitkeep.db")
	control := testdb.SharedAt(t, controlPath)
	user, err := control.CreateUser(ctx, "archive@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	site, err := control.CreateSite(ctx, user, "archive.example.test")
	if err != nil {
		t.Fatal(err)
	}
	root, data := t.TempDir(), t.TempDir()
	for _, views := range []int{1, 2} {
		path := filepath.Join(root, fmt.Sprintf("site_test_%d.parquet", views))
		// #nosec G201 -- typed fixtures and an escaped temporary path.
		query := fmt.Sprintf(`COPY (SELECT 'hit_rollups_daily' AS _source, '%s'::UUID AS site_id,
			DATE '2026-03-15' AS bucket, %d::BIGINT AS pageviews, 1::BIGINT AS visitors)
			TO '%s' (FORMAT PARQUET)`, site.ID, views, strings.ReplaceAll(path, "'", "''"))
		if err := control.Exec(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	team, err := control.GetDefaultTenantID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := control.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(data, "tenants", team.String(), "hitkeep.db")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	dst := database.NewStore(path)
	if err := dst.Connect(); err != nil {
		t.Fatal(err)
	}
	if err := dst.MigrateTenant(ctx); err != nil {
		t.Fatal(err)
	}
	if err := dst.UpsertSiteMirror(ctx, site); err != nil {
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	err = Recover(ctx, afero.NewOsFs(), []string{
		"import-archives", "-db", controlPath, "-data-path", data, "-archive-path", root,
	}, strings.NewReader("yes\n"), &stdout, &stderr, slog.New(slog.DiscardHandler), "")
	if recoveryExitCode(err) != 1 || !strings.Contains(stdout.String(), "Files commit separately") ||
		!strings.Contains(stdout.String(), "Monthly totals can change") || strings.Contains(stdout.String(), "✓ Imported") ||
		!strings.Contains(stderr.String(), "Confirmed commits for 1 of 2 archive files") ||
		!strings.Contains(stderr.String(), "fresh copy") || !strings.Contains(stderr.String(), "hit_rollups_daily") {
		t.Fatalf("partial archive import: %v stdout=%q stderr=%q", err, stdout.String(), stderr.String())
	}
	saved := database.NewStore(path)
	if err := saved.Connect(); err != nil {
		t.Fatal(err)
	}
	defer saved.Close()
	var views int
	if err := saved.DB().QueryRowContext(ctx, "SELECT pageviews FROM hit_rollups_daily WHERE site_id = ?", site.ID).Scan(&views); err != nil || views != 1 {
		t.Fatalf("committed views = %d, want 1: %v", views, err)
	}
}
