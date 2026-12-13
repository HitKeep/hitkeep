package imports

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/importables"
	"hitkeep/importables/ga4"
)

type validationHook struct {
	importables.Provider
	validate func() (*api.ImportManifest, error)
}

func (p validationHook) Validate(context.Context, importables.SourceSet) (*api.ImportManifest, error) {
	return p.validate()
}

func stageValidationTestFile(t *testing.T, h *handler, site *api.Site, provider string) (uuid.UUID, string) {
	t.Helper()
	name, body := "traffic.csv", "date,pageviews\n2026-04-01,7\n"
	if provider == importables.ProviderGA4 {
		name, body = ga4.ExportName, ga4Fixture(t)
	}
	upload := createImportUploadForProvider(t, h, site, provider, []testUploadFile{{filename: name, body: body}})
	uploadFileByName(t, h, site, upload, name, body)
	files, err := h.ctx.Store.ListImportFiles(t.Context(), upload.ImportID)
	if err != nil || len(files) != 1 {
		t.Fatalf("staged files=%d, err=%v", len(files), err)
	}
	return upload.ImportID, h.stagedPath(files[0].RelativePath)
}

func assertValidationInterrupted(t *testing.T, store *database.Store, siteID, id uuid.UUID, path string) {
	t.Helper()
	job, err := store.GetSiteImport(t.Context(), siteID, id)
	if err != nil || job.Status != database.ImportStatusFailed || job.Error != database.ImportValidationInterruptedMessage || job.FinishedAt == nil {
		t.Fatalf("interrupted validation=%+v err=%v", job, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("interrupted validation left a stage: %v", err)
	}
	var cleaned bool
	if err := store.DB().QueryRowContext(t.Context(), "SELECT cleaned_at IS NOT NULL FROM site_import_files WHERE import_id = ?", id).Scan(&cleaned); err != nil || !cleaned {
		t.Fatalf("stage cleanup recorded=%v err=%v", cleaned, err)
	}
}

func TestValidationDisconnectReleasesStageAcrossProviders(t *testing.T) {
	for _, key := range []string{importables.ProviderGA4, importables.ProviderPlausible, importables.ProviderSimpleAnalytics} {
		t.Run(key, func(t *testing.T) {
			h, store, site := setupImportHandlerTest(t)
			id, path := stageValidationTestFile(t, h, site, key)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			provider, _ := h.registry.Provider(key)
			h.registry = importables.NewRegistry(validationHook{provider, func() (*api.ImportManifest, error) {
				if key == importables.ProviderPlausible {
					// Simulate the startup query seeing a new, live validation.
					newImportRunner(h).recoverRunnable(t.Context())
					w, _ := validateImportUpload(t, h, site, id)
					assertImportConflict(t, w, "import_state_conflict", uuid.Nil, "")
				}
				job, err := store.GetSiteImport(t.Context(), site.ID, id)
				if err != nil || job.Status != database.ImportStatusValidating {
					t.Fatalf("live validation=%+v err=%v", job, err)
				}
				if _, err := os.Stat(path); err != nil {
					t.Fatalf("live stage missing: %v", err)
				}
				cancel()
				return nil, ctx.Err()
			}})
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/", nil)
			req.SetPathValue("id", site.ID.String())
			req.SetPathValue("importID", id.String())
			h.handleValidateUpload().ServeHTTP(httptest.NewRecorder(), req)
			assertValidationInterrupted(t, store, site.ID, id, path)

			remove := httptest.NewRequest(http.MethodDelete, "/", nil)
			remove.SetPathValue("id", site.ID.String())
			remove.SetPathValue("importID", id.String())
			w := httptest.NewRecorder()
			h.handleDeleteImport().ServeHTTP(w, remove)
			if w.Code != http.StatusOK {
				t.Fatalf("delete after disconnect returned %d", w.Code)
			}
		})
	}
}

func TestValidationSaveFailureDiscardsUnusableStage(t *testing.T) {
	h, store, site := setupImportHandlerTest(t)
	id, path := stageValidationTestFile(t, h, site, importables.ProviderPlausible)
	provider, _ := h.registry.Provider(importables.ProviderPlausible)
	h.registry = importables.NewRegistry(validationHook{provider, func() (*api.ImportManifest, error) {
		// A time outside RFC 3339 cannot be saved in the manifest.
		badDate := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
		return &api.ImportManifest{DateStart: &badDate}, nil
	}})
	w, _ := validateImportUpload(t, h, site, id)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("save failure returned %d", w.Code)
	}
	assertValidationInterrupted(t, store, site.ID, id, path)
}

func TestValidationRecoveryOnlyDiscardsAbandonedStages(t *testing.T) {
	h, store, site := setupImportHandlerTest(t)
	ctx := t.Context()
	id, path := stageValidationTestFile(t, h, site, importables.ProviderGA4)
	if err := store.MarkImportValidating(ctx, site.ID, id); err != nil {
		t.Fatal(err)
	}
	other, keep := stageValidationTestFile(t, h, site, importables.ProviderSimpleAnalytics)
	runner := newImportRunner(h)
	runner.recoverRunnable(ctx)
	assertValidationInterrupted(t, store, site.ID, id, path)
	runner.recoverRunnable(ctx)

	if err := store.MarkImportValidating(ctx, site.ID, other); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkImportValidating(ctx, site.ID, other); !errors.Is(err, database.ErrImportValidationState) {
		t.Fatalf("second validation claim: %v", err)
	}
	// A stale failure callback must not remove a stage after success.
	job, err := store.GetSiteImport(ctx, site.ID, other)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MarkImportValidated(ctx, site.ID, other, "digest", &api.ImportManifest{}); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{database.ImportStatusValidated, database.ImportStatusQueued, database.ImportStatusRunning} {
		if err := store.Exec(ctx, "UPDATE site_imports SET status = ? WHERE id = ?", status, other); err != nil {
			t.Fatal(err)
		}
		h.recoverValidation(ctx, site.ID, other)
		h.failValidation(ctx, nil, job, "", true)
		if err := store.MarkImportValidationFailed(ctx, site.ID, other, "late failure"); !errors.Is(err, database.ErrImportValidationState) {
			t.Fatalf("stale failure during %s: %v", status, err)
		}
		if err := store.MarkImportValidated(ctx, site.ID, other, "stale", &api.ImportManifest{}); !errors.Is(err, database.ErrImportValidationState) {
			t.Fatalf("stale save during %s: %v", status, err)
		}
		got, err := store.GetSiteImport(ctx, site.ID, other)
		if err != nil || got.Status != status || got.SourceHash != "digest" {
			t.Fatalf("stale recovery overwrote %s: %+v, %v", status, got, err)
		}
		if _, err := os.Stat(keep); err != nil {
			t.Fatalf("stage missing during %s: %v", status, err)
		}
	}
}
