package worker

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/importables"
)

func TestRetentionGA4ArchiveFailureRetryAndRestore(t *testing.T) {
	ctx := t.Context()
	shared := newTestStore(t)
	site := seedSite(t, ctx, shared, 30)
	team := uuid.New()
	if err := shared.Exec(ctx, "INSERT INTO tenants (id, name, created_at) VALUES (?, 'History', now())", team); err != nil {
		t.Fatal(err)
	}
	if err := shared.Exec(ctx, "UPDATE site_tenants SET tenant_id = ? WHERE site_id = ?", team, site); err != nil {
		t.Fatal(err)
	}
	mgr := newTestTenantMgr(t, shared)
	tenant, err := mgr.ForTenant(ctx, team)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	w := NewRetentionWorker(mgr, root, 365, nil)
	run := func(want int) []string {
		t.Helper()
		if err := w.Run(ctx); err != nil {
			t.Fatal(err)
		}
		files, err := findParquetFiles(root)
		if err != nil || len(files) != want {
			t.Fatalf("archives=%v, want %d, err=%v", files, want, err)
		}
		return files
	}
	run(0)

	start := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -60)
	end := start.AddDate(0, 0, 1)
	upload, err := shared.CreateSiteImportUpload(ctx, site, uuid.Nil, importables.ProviderGA4, nil)
	if err != nil {
		t.Fatal(err)
	}
	manifest := &api.ImportManifest{Provider: importables.ProviderGA4, DateStart: &start, DateEnd: &end, TimeZone: "UTC"}
	if err := shared.MarkImportCompleted(ctx, site, upload.ID, 2, manifest); err != nil {
		t.Fatal(err)
	}
	job, err := shared.GetSiteImport(ctx, site, upload.ID)
	if err != nil {
		t.Fatal(err)
	}
	const insert = "INSERT INTO imported_ga4_views_daily VALUES (?, ?, ?, ?)"
	for _, store := range []*database.Store{shared, tenant} {
		if err := store.Exec(ctx, insert, site, job.ID, start, int64(math.MaxInt64)); err != nil {
			t.Fatal(err)
		}
		if err := store.Exec(ctx, insert, site, job.ID, end, 0); err != nil {
			t.Fatal(err)
		}
	}
	assertFull := func(store *database.Store) {
		t.Helper()
		got, err := store.GA4ViewsForImport(ctx, job)
		if err != nil || got == nil || got.Partial || got.TotalViews != math.MaxInt64 || len(got.Days) != 2 || got.Days[1].Views != 0 {
			t.Fatalf("history=%+v, err=%v", got, err)
		}
	}
	cutoff := start.AddDate(0, 0, 30)
	tx, err := tenant.DB().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	counts, err := countRetainedRows(ctx, tx, site, cutoff)
	if rollbackErr := tx.Rollback(); rollbackErr != nil {
		t.Fatal(rollbackErr)
	}
	if err != nil || !counts.hasColdData() || counts.ImportedGA4Views != 2 {
		t.Fatalf("GA4-only counts=%+v, err=%v", counts, err)
	}
	// A missing parent is created automatically. An existing, nonempty
	// directory at the output path cannot be replaced by a Parquet file.
	invalid := t.TempDir()
	if err := os.Mkdir(filepath.Join(invalid, "child"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := w.archiveAndPrune(ctx, tenant.DB(), site, cutoff, invalid); err == nil {
		t.Fatal("archive replaced a nonempty directory")
	}
	assertFull(tenant)
	files := run(1)
	if filepath.Dir(files[0]) != filepath.Join(root, "tenants", team.String(), "sites", site.String()) {
		t.Fatalf("wrong tenant archive path %s", files[0])
	}
	assertFull(shared)
	if n, err := tenant.DeleteImportedDataForImport(ctx, site, job.ID); err != nil || n != 0 {
		t.Fatalf("rows left after archive=%d, err=%v", n, err)
	}
	run(1)

	// Offline restore loads just the two analytics rows and is idempotent.
	path := filepath.Join(t.TempDir(), "restored.db")
	dst := database.NewStore(path)
	if err := dst.Connect(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dst.Close() })
	if err := dst.MigrateTenant(ctx); err != nil {
		t.Fatal(err)
	}
	if err := dst.UpsertSiteMirror(ctx, &api.Site{ID: site, Domain: "test.example.com"}); err != nil {
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	if summary, err := database.ImportRetentionArchives(ctx, path, files); err != nil || summary.Skipped["imported_ga4_views_daily"] != 2 {
		t.Fatalf("recovery without job authority: %+v %v", summary, err)
	}
	for _, want := range []int64{2, 0} {
		summary, err := shared.ImportTenantRetentionArchives(ctx, team, path, files)
		if err != nil || len(summary.Imported) != 1 || summary.Imported["imported_ga4_views_daily"] != want {
			t.Fatalf("restored=%+v, want %d rows, err=%v", summary, want, err)
		}
	}
	restored := database.NewStore(path)
	if err := restored.Connect(); err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	assertFull(restored)
}
