package imports

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	authcore "hitkeep/auth"
	"hitkeep/database"
	"hitkeep/importables"
	"hitkeep/importables/ga4"
	json "hitkeep/jsonapi"
	"hitkeep/realtime"
	"hitkeep/server/shared"
)

func TestGA4UploadRequiresSingleBoundedSnapshot(t *testing.T) {
	h, store, site := setupImportHandlerTest(t)
	defer store.Close()
	file := api.ImportUploadFileInput{Filename: ga4.ExportName, SizeBytes: 100}
	for _, tc := range []struct {
		provider string
		files    []api.ImportUploadFileInput
		want     int
	}{
		{"plausible", []api.ImportUploadFileInput{file}, 400},
		{"simpleanalytics", []api.ImportUploadFileInput{file}, 400},
		{"ga4", []api.ImportUploadFileInput{file, file}, 400},
		{"ga4", []api.ImportUploadFileInput{{Filename: "input.zip", SizeBytes: 1}}, 400},
		{"ga4", []api.ImportUploadFileInput{{Filename: "../" + ga4.ExportName, SizeBytes: 1}}, 400},
		{"ga4", []api.ImportUploadFileInput{{Filename: ga4.ExportName, SizeBytes: ga4.MaxSnapshotBytes + 1}}, 413},
	} {
		body, err := json.Marshal(api.ImportUploadCreateRequest{Files: tc.files})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(body)))
		req.SetPathValue("id", site.ID.String())
		req.SetPathValue("provider", tc.provider)
		w := httptest.NewRecorder()
		h.handleCreateUpload().ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Fatalf("%s %+v: status %d, want %d", tc.provider, tc.files, w.Code, tc.want)
		}
	}
}

func ga4Fixture(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("../../tests/fixtures/imports/ga4", ga4.ExportName))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func stageGA4(t *testing.T, h *handler, site *api.Site, data string) uuid.UUID {
	t.Helper()
	upload := createImportUploadForProvider(t, h, site, importables.ProviderGA4, []testUploadFile{{filename: ga4.ExportName, body: data}})
	uploadFileByName(t, h, site, upload, ga4.ExportName, data)
	return upload.ImportID
}

func TestGA4TenantReplayAndRemoval(t *testing.T) {
	h, store, original := setupImportHandlerTest(t)
	defer store.Close()
	ctx := t.Context()
	owner := original.UserID
	team, err := store.CreateTenant(ctx, owner, "History", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetActiveTenantID(ctx, owner, team.ID); err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, owner, "example.org")
	if err != nil {
		t.Fatal(err)
	}
	tenant, err := h.ctx.AnalyticsStore(ctx, site.ID)
	if err != nil || tenant == store {
		t.Fatalf("expected separate analytics store: %v", err)
	}
	viewer, err := store.CreateUser(ctx, "ga4-viewer@example.org", "hash")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddTeamMember(ctx, team.ID, viewer, database.TenantRoleMember, owner); err != nil {
		t.Fatal(err)
	}
	if err := store.SetActiveTenantID(ctx, viewer, team.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.AddSiteMember(ctx, site.ID, viewer, authcore.SiteViewer, owner); err != nil {
		t.Fatal(err)
	}
	data := ga4Fixture(t)
	id := stageGA4(t, h, site, data)
	gate := h.ctx.RequireSiteOrInstancePermission(authcore.PermSiteManageData, authcore.PermInstanceManageImports)
	read := func(user, siteID uuid.UUID, want int) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/sites/"+siteID.String()+"/imports/"+id.String()+"/ga4-views", nil)
		req.SetPathValue("id", siteID.String())
		req.SetPathValue("importID", id.String())
		req = req.WithContext(context.WithValue(req.Context(), shared.UserIDKey, user))
		w := httptest.NewRecorder()
		gate(h.handleGA4Views()).ServeHTTP(w, req)
		if w.Code != want || (want == 200 && !strings.Contains(w.Header().Get("Cache-Control"), "no-store")) {
			t.Fatalf("GA4 read status %d, want %d: %s", w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	count := func(db *database.Store, want int) {
		t.Helper()
		var n int
		err := db.DB().QueryRowContext(ctx, "SELECT count(*) FROM imported_ga4_views_daily WHERE site_id = ?", site.ID).Scan(&n)
		if err != nil || n != want {
			t.Fatalf("stored %d days, want %d: %v", n, want, err)
		}
	}
	validate := func(importID uuid.UUID, want int) *api.ImportJob {
		t.Helper()
		w, job := validateImportUpload(t, h, site, importID)
		if w.Code != want {
			t.Fatalf("validate status %d, want %d: %s", w.Code, want, w.Body.String())
		}
		return job
	}
	job := validate(id, 200)
	if job.Manifest == nil || job.Manifest.TimeZone != "UTC" || job.Manifest.Overlap.Policy != "separate_history" || job.Manifest.RowsAccepted != 7 {
		t.Fatalf("unexpected preview: %+v", job.Manifest)
	}
	count(tenant, 0)
	read(owner, site.ID, 404)
	otherData := strings.Replace(data, `"time_zone": "UTC"`, `"time_zone": "Europe/Berlin"`, 1)
	racing := stageGA4(t, h, site, otherData)
	validate(racing, 200)

	// Recover a running job after a tenant commit but before status was saved.
	if err := store.MarkImportRunning(ctx, site.ID, id); err != nil {
		t.Fatal(err)
	}
	if err := tenant.Exec(ctx, `INSERT INTO imported_ga4_views_daily VALUES (?, ?, '2026-04-01', 999)`, site.ID, id); err != nil {
		t.Fatal(err)
	}
	read(owner, site.ID, 404)
	h.ctx.Realtime = realtime.NewBroker()
	sub, _, _ := h.ctx.Realtime.Subscribe(site.ID, "")
	defer sub.Close()
	h.runImportContext(ctx, site.ID, id)
	select {
	case event := <-sub.Events():
		if len(event.Kinds) != 1 || event.Kinds[0] != realtime.KindImports || len(event.Counts) != 1 {
			t.Fatalf("reported GA4 as native changes: %+v", event)
		}
	default:
		t.Fatal("missing import notification")
	}
	count(tenant, 7)
	count(store, 0)
	completed, err := store.GetSiteImport(ctx, site.ID, id)
	if err != nil || completed.Status != database.ImportStatusCompleted || completed.RowsImported != 7 ||
		completed.Manifest == nil || completed.Manifest.Overlap.Policy != "separate_history" {
		t.Fatalf("completed job: %+v, %v", completed, err)
	}
	manifest, err := json.Marshal(completed.Manifest)
	if err != nil || strings.Contains(string(manifest), `"days"`) || strings.Contains(string(manifest), `"total_views"`) ||
		strings.Contains(string(manifest), `"source_sha256"`) || strings.Contains(string(manifest), `"pageviews":28`) {
		t.Fatalf("unexpected control-plane manifest: %s, %v", manifest, err)
	}
	read(viewer, site.ID, 403)
	otherSite, err := store.CreateSite(ctx, owner, "unrelated.example.org")
	if err != nil {
		t.Fatal(err)
	}
	read(owner, otherSite.ID, 404)
	manager := h.ctx.TenantStores
	h.ctx.TenantStores = nil
	read(owner, site.ID, 503)
	h.ctx.TenantStores = manager
	series := read(owner, site.ID, 200)
	var views api.GA4Views
	if err := json.Unmarshal([]byte(series), &views); err != nil || views.TimeZone != "UTC" ||
		views.TotalViews != 28 || len(views.Days) != 7 || views.Days[3].Date != "2026-04-04" || views.Days[3].Views != 4 ||
		!strings.Contains(series, `"total_views":"28"`) || !strings.Contains(series, `"views":"4"`) || strings.Contains(series, `"partial"`) {
		t.Fatalf("unexpected GA4 history %s, %v", series, err)
	}
	if err := tenant.CreateHit(ctx, &api.Hit{
		SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(),
		Timestamp: time.Date(2026, 4, 4, 12, 0, 0, 0, time.UTC), Path: "/late",
	}); err != nil {
		t.Fatal(err)
	}
	h.runImportContext(ctx, site.ID, racing)
	failed, err := store.GetSiteImport(ctx, site.ID, racing)
	if err != nil || failed.Status != database.ImportStatusFailed || failed.Error != database.ErrGA4DateConflict.Error() {
		t.Fatalf("overlap at execution: %+v, %v", failed, err)
	}
	stateW, _ := validateImportUpload(t, h, site, id)
	assertImportConflict(t, stateW, "import_state_conflict", uuid.Nil, "")
	conflicts := func(firstDay string) {
		t.Helper()
		duplicate, _ := validateImportUpload(t, h, site, stageGA4(t, h, site, data))
		assertImportConflict(t, duplicate, "import_duplicate_source", id, "")
		overlap, _ := validateImportUpload(t, h, site, stageGA4(t, h, site, otherData))
		assertImportConflict(t, overlap, "ga4_date_conflict", id, firstDay)
	}
	conflicts("2026-04-01")
	if read(owner, site.ID, 200) != series {
		t.Fatal("late native hit or conflicting import changed GA4 days")
	}
	// Retention has archived the first two days. Only the returned dates
	// contribute to the total. The original job and conflict rules survive.
	if err := tenant.Exec(ctx, `DELETE FROM imported_ga4_views_daily WHERE site_id = ? AND import_id = ? AND date < '2026-04-03'`, site.ID, id); err != nil {
		t.Fatal(err)
	}
	partial := read(owner, site.ID, 200)
	var retained api.GA4Views
	if err := json.Unmarshal([]byte(partial), &retained); err != nil || !retained.Partial || retained.TimeZone != "UTC" ||
		!strings.Contains(partial, `"total_views":"25"`) || !reflect.DeepEqual(retained.Days, views.Days[2:]) {
		t.Fatalf("unexpected retained history %s, %v", partial, err)
	}
	after, err := store.GetSiteImport(ctx, site.ID, id)
	if err != nil || after == nil || after.RowsImported != 7 || !reflect.DeepEqual(after.Manifest, completed.Manifest) {
		t.Fatalf("original job changed: %+v, %v", after, err)
	}
	conflicts("2026-04-03")
	req := httptest.NewRequest(http.MethodDelete, "/", nil)
	req.SetPathValue("id", site.ID.String())
	req.SetPathValue("importID", id.String())
	w := httptest.NewRecorder()
	h.handleDeleteImport().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	count(tenant, 0)
	read(owner, site.ID, 404)
	id = stageGA4(t, h, site, data)
	next := validate(id, 200)
	if next.Manifest.Overlap.NativeTrafficDays != 1 || next.Manifest.Overlap.EstimatedSkippedRows != 0 {
		t.Fatalf("unexpected overlap: %+v", next.Manifest.Overlap)
	}
	h.runImportContext(ctx, site.ID, id)
	if read(owner, site.ID, 200) != series {
		t.Fatal("replay skipped native days")
	}
	// Missing middle and trailing dates cannot be explained by retention.
	if err := tenant.Exec(ctx, `DELETE FROM imported_ga4_views_daily WHERE site_id = ? AND import_id = ? AND date = '2026-04-06'`, site.ID, id); err != nil {
		t.Fatal(err)
	}
	read(owner, site.ID, 404)
	if err := tenant.Exec(ctx, `DELETE FROM imported_ga4_views_daily WHERE site_id = ? AND import_id = ? AND date = '2026-04-07'`, site.ID, id); err != nil {
		t.Fatal(err)
	}
	read(owner, site.ID, 404)
	if _, err := h.ctx.TenantStores.ResetSiteStats(ctx, site.ID); err != nil {
		t.Fatal(err)
	}
	count(tenant, 0)
	read(owner, site.ID, 404)
}

func TestGA4HistoryDistinguishesMissingDataFromControlStoreFailure(t *testing.T) {
	h, store, site := setupImportHandlerTest(t)
	defer store.Close()
	ctx := t.Context()
	id := stageGA4(t, h, site, ga4Fixture(t))
	day := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	manifest := &api.ImportManifest{TimeZone: "UTC", DateStart: &day, DateEnd: &day}
	if err := store.MarkImportCompleted(ctx, site.ID, id, 1, manifest); err != nil {
		t.Fatal(err)
	}
	read := func(importID uuid.UUID, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.SetPathValue("id", site.ID.String())
		req.SetPathValue("importID", importID.String())
		w := httptest.NewRecorder()
		h.handleGA4Views().ServeHTTP(w, req)
		if w.Code != want || (want == 500 && strings.TrimSpace(w.Body.String()) != "Internal server error") {
			t.Fatalf("history response %d %q, want %d", w.Code, w.Body.String(), want)
		}
	}
	read(uuid.New(), 404)
	read(id, 404)
	// The completed job still exists but its control-plane file lookup fails.
	if err := store.Exec(ctx, "DROP TABLE site_import_files"); err != nil {
		t.Fatal(err)
	}
	read(id, 500)
}

func TestSiteRemovalCleansOnlyItsStagedGA4Snapshots(t *testing.T) {
	h, store, site := setupImportHandlerTest(t)
	defer store.Close()
	other, err := store.CreateSite(t.Context(), site.UserID, "example.org")
	if err != nil {
		t.Fatal(err)
	}
	stagePath := func(s *api.Site) string {
		t.Helper()
		id := stageGA4(t, h, s, ga4Fixture(t))
		files, err := store.ListImportFiles(t.Context(), id)
		if err != nil || len(files) != 1 {
			t.Fatalf("files: %+v, %v", files, err)
		}
		return h.stagedPath(files[0].RelativePath)
	}
	keep, remove := stagePath(site), stagePath(other)
	if err := h.ctx.TenantStores.DeleteSite(t.Context(), other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(remove); !os.IsNotExist(err) {
		t.Fatalf("deleted site retained upload: %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("other upload: %v", err)
	}
}

func TestGA4RejectsUnsafeAndChangedUploads(t *testing.T) {
	h, store, site := setupImportHandlerTest(t)
	defer store.Close()
	ctx := t.Context()
	fixture := ga4Fixture(t)
	for _, data := range []string{fixture, `{"private_key":"never-echo-this"}`} {
		id := stageGA4(t, h, site, data)
		w, _ := validateImportUpload(t, h, site, id)
		if w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), "never-echo-this") {
			t.Fatalf("unsafe validation: %d %s", w.Code, w.Body.String())
		}
		files, err := store.ListImportFiles(ctx, id)
		if err != nil || len(files) != 1 {
			t.Fatalf("files: %+v, %v", files, err)
		}
		if _, err := os.Stat(h.stagedPath(files[0].RelativePath)); !os.IsNotExist(err) {
			t.Fatal("invalid snapshot remained staged")
		}
	}
	matching, err := store.CreateSite(ctx, site.UserID, "example.org")
	if err != nil {
		t.Fatal(err)
	}
	id := stageGA4(t, h, matching, fixture)
	if w, _ := validateImportUpload(t, h, matching, id); w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	files, err := store.ListImportFiles(ctx, id)
	if err != nil || len(files) != 1 {
		t.Fatalf("files: %+v, %v", files, err)
	}
	changed := strings.Replace(fixture, `"total_views": 28`, `"total_views": 29`, 1)
	changed = strings.Replace(changed, `"views": 1`, `"views": 2`, 1)
	if err := os.WriteFile(h.stagedPath(files[0].RelativePath), []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	h.runImportContext(ctx, matching.ID, id)
	job, err := store.GetSiteImport(ctx, matching.ID, id)
	if err != nil || job.Status != database.ImportStatusFailed || !strings.Contains(job.Error, "checksum mismatch") {
		t.Fatalf("changed bytes: %+v, %v", job, err)
	}
}
