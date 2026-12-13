package database

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/importables"
	"hitkeep/importables/ga4"
)

func (f *transferFixture) stageGA4Upload(t *testing.T) (uuid.UUID, importables.SourceFile) {
	t.Helper()
	ctx := t.Context()
	data, err := os.ReadFile(filepath.Join("..", "tests", "fixtures", "imports", "ga4", ga4.ExportName))
	requireTransferOK(t, err)
	file := importables.SourceFile{
		ID: uuid.New(), Name: ga4.ExportName, SizeBytes: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data)),
	}
	relative := filepath.Join("imports", f.site.String(), file.ID.String()+"-"+file.Name)
	file.Path = filepath.Join(f.manager.basePath, relative)
	control := f.manager.shared
	job, err := control.CreateSiteImportUpload(ctx, f.site, f.actor, importables.ProviderGA4, []ImportFileCreate{{
		ID: file.ID, Filename: file.Name, RelativePath: relative, SizeBytes: file.SizeBytes,
	}})
	requireTransferOK(t, err)
	requireTransferOK(t, os.MkdirAll(filepath.Dir(file.Path), 0o700))
	requireTransferOK(t, os.WriteFile(file.Path, data, 0o600))
	requireTransferOK(t, control.UpdateImportFileProgress(ctx, job.ID, file.ID, file.SizeBytes, file.SHA256))
	return job.ID, file
}

// Replay the checked-in offline snapshot through the same provider and sink
// as an upload. The job and its manifest stay in the control catalog.
func (f *transferFixture) importGA4(t *testing.T, domain string) uuid.UUID {
	t.Helper()
	ctx := t.Context()
	control, home := f.manager.shared, f.store(t, f.home)
	id, file := f.stageGA4Upload(t)
	requireTransferOK(t, control.MarkImportValidating(ctx, f.site, id))
	// The upload handler hashes size and digest together for duplicate detection.
	hash := sha256.Sum256(fmt.Appendf(nil, "%d\x00%s\x00", file.SizeBytes, file.SHA256))
	sources := importables.SourceSet{SiteDomain: domain, SourceHash: fmt.Sprintf("%x", hash), Files: []importables.SourceFile{file}}
	provider := importables.NewGA4Provider()
	preview, err := provider.Validate(ctx, sources)
	requireTransferOK(t, err)
	overlap, err := home.AnnotateImportManifestOverlap(ctx, f.site, preview)
	requireTransferOK(t, err)
	requireTransferOK(t, control.MarkImportValidated(ctx, f.site, id, sources.SourceHash, preview))
	requireTransferOK(t, control.MarkImportRunning(ctx, f.site, id))
	sink, err := NewImportedDataSinkWithOptions(ctx, home, f.site, id, ImportedDataSinkOptions{Overlap: overlap})
	requireTransferOK(t, err)
	defer sink.Abort()
	manifest, err := provider.Import(ctx, sources, sink)
	requireTransferOK(t, err)
	overlap.Annotate(manifest)
	requireTransferOK(t, control.MarkImportCompleted(ctx, f.site, id, sink.Rows(), manifest))
	requireTransferOK(t, os.Remove(file.Path))
	requireTransferOK(t, control.MarkImportFilesCleaned(ctx, id, time.Now().UTC()))
	return id
}

func (f *transferFixture) assertGA4History(t *testing.T, owner *Store) {
	t.Helper()
	ctx := t.Context()
	job, release, err := f.manager.shared.SiteImportForMutation(ctx, f.site, f.ga4Job)
	defer release()
	requireTransferOK(t, err)
	if job == nil || job.Status != ImportStatusCompleted || job.FinishedAt == nil || len(job.Files) != 1 ||
		job.Manifest == nil || job.Manifest.Overlap.Policy != "separate_history" || job.Manifest.SourceHash != job.SourceHash {
		t.Fatalf("missing completed GA4 job or manifest: %+v", job)
	}
	duplicate, err := f.manager.shared.CompletedImportExistsForSourceHash(ctx, f.site, importables.ProviderGA4, job.SourceHash, uuid.Nil)
	requireTransferOK(t, err)
	if !duplicate {
		t.Fatal("the current owner could import the same GA4 snapshot again")
	}
	routed, _, err := f.manager.ResolveSiteStore(ctx, f.site)
	requireTransferOK(t, err)
	if routed != owner {
		t.Fatal("GA4 read routed to the wrong tenant")
	}
	assertTableCount(t, ctx, owner, "imported_ga4_views_daily", "site_id", f.site, 7)
	views, err := routed.GA4ViewsForImport(ctx, job)
	requireTransferOK(t, err)
	if views == nil || views.Partial || views.TotalViews != 28 || views.TimeZone != "UTC" || len(views.Days) != 7 {
		t.Fatalf("GA4 history after transfer: %+v", views)
	}
	for i, day := range views.Days {
		if day.Date != fmt.Sprintf("2026-04-%02d", i+1) || day.Views != int64(i+1) {
			t.Fatalf("incorrect GA4 day %d: %+v", i, day)
		}
	}
}

func (f *transferFixture) assertGA4UploadPending(t *testing.T, id uuid.UUID, file importables.SourceFile) {
	t.Helper()
	job, err := f.manager.shared.GetSiteImport(t.Context(), f.site, id)
	requireTransferOK(t, err)
	if job.Status != ImportStatusUploading || len(job.Files) != 1 || job.Files[0].ID != file.ID {
		t.Fatalf("abandoned upload changed during transfer: %+v", job)
	}
	data, err := os.ReadFile(file.Path)
	requireTransferOK(t, err)
	if fmt.Sprintf("%x", sha256.Sum256(data)) != file.SHA256 {
		t.Fatal("staged GA4 snapshot changed during transfer")
	}
}

func (f *transferFixture) assertGA4Deleted(t *testing.T, id uuid.UUID, file importables.SourceFile, store *Store) {
	t.Helper()
	if _, err := os.Stat(file.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("abandoned GA4 snapshot after site deletion: %v", err)
	}
	assertTableCount(t, t.Context(), store, "imported_ga4_views_daily", "site_id", f.site, 0)
	assertTableCount(t, t.Context(), f.manager.shared, "site_imports", "site_id", f.site, 0)
	for _, job := range []uuid.UUID{id, f.ga4Job} {
		assertTableCount(t, t.Context(), f.manager.shared, "site_import_files", "import_id", job, 0)
	}
}
