package database

import (
	"context"
	"errors"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/importables"
	"hitkeep/importables/ga4"
)

func seedGA4View(t *testing.T, store *Store, siteID uuid.UUID) {
	t.Helper()
	if err := store.Exec(t.Context(), `INSERT INTO imported_ga4_views_daily VALUES (?, uuid(), '2026-04-02', 23)`, siteID); err != nil {
		t.Fatal(err)
	}
}

func TestGA4HistoryAtomicScopeAndRollback(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := newSharedTestStore(t)
	siteID, otherID, importID := uuid.New(), uuid.New(), uuid.New()
	seedGA4View(t, store, siteID)
	days := []ga4.Day{{Date: "2026-04-01", Views: 0}, {Date: "2026-04-02", Views: math.MaxInt64}}
	newSink := func(ctx context.Context, site uuid.UUID) *ImportedDataSink {
		t.Helper()
		sink, err := NewImportedDataSink(ctx, store, site, importID)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(sink.Abort)
		return sink
	}
	// The second date collides. Flushing must not commit the first.
	sink := newSink(ctx, siteID)
	if sink.PutGA4Views(ctx, days) == nil || sink.Flush(ctx) == nil {
		t.Fatal("committed conflicting window")
	}
	assertTableCount(t, ctx, store, "imported_ga4_views_daily", "import_id", importID, 0)
	assertTableCount(t, ctx, store, "imported_ga4_views_daily", "site_id", siteID, 1)

	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	sink = newSink(cancelCtx, otherID)
	if err := sink.PutGA4Views(cancelCtx, days); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := sink.Flush(cancelCtx); err == nil {
		t.Fatal("committed cancelled window")
	}
	assertTableCount(t, ctx, store, "imported_ga4_views_daily", "site_id", otherID, 0)

	sink = newSink(ctx, otherID)
	if err := sink.PutGA4Views(ctx, days); err != nil {
		t.Fatal(err)
	}
	if err := sink.Flush(ctx); err != nil || sink.Rows() != 2 {
		t.Fatalf("flush rows=%d, err=%v", sink.Rows(), err)
	}
	start := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 1)
	job := &api.ImportJob{
		SiteID: otherID, ID: importID, Status: ImportStatusCompleted, Provider: importables.ProviderGA4, RowsImported: 2,
		Manifest: &api.ImportManifest{DateStart: &start, DateEnd: &end, TimeZone: "UTC"},
	}
	for _, wrong := range []struct{ site, id uuid.UUID }{{siteID, importID}, {otherID, uuid.New()}} {
		if n, err := store.DeleteImportedDataForImport(ctx, wrong.site, wrong.id); err != nil || n != 0 {
			t.Fatalf("unrelated delete rows=%d, err=%v", n, err)
		}
	}
	got, err := store.GA4ViewsForImport(ctx, job)
	if err != nil || got == nil || got.TotalViews != math.MaxInt64 || len(got.Days) != 2 || got.Days[0].Views != 0 {
		t.Fatalf("history=%+v, err=%v", got, err)
	}
	if n, err := store.DeleteImportedDataForImport(ctx, otherID, importID); err != nil || n != 2 {
		t.Fatalf("delete rows=%d, err=%v", n, err)
	}
	if got, err := store.GA4ViewsForImport(ctx, job); err != nil || got != nil {
		t.Fatalf("deleted history=%+v, err=%v", got, err)
	}
	assertTableCount(t, ctx, store, "imported_ga4_views_daily", "site_id", siteID, 1)
}

func TestGA4HistoryRetainedBoundsAndSum(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := newSharedTestStore(t)
	start := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 30)
	job := &api.ImportJob{
		SiteID: uuid.New(), ID: uuid.New(), Status: ImportStatusCompleted, Provider: importables.ProviderGA4, RowsImported: 31,
		Manifest: &api.ImportManifest{DateStart: &start, DateEnd: &end, TimeZone: "Europe/Berlin"},
	}
	insert := func(day time.Time, views int64) {
		t.Helper()
		if err := store.Exec(ctx, "INSERT INTO imported_ga4_views_daily VALUES (?, ?, ?, ?)", job.SiteID, job.ID, day, views); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := store.GA4ViewsForImport(ctx, job); err != nil || got != nil {
		t.Fatalf("fully expired history=%+v, err=%v", got, err)
	}
	insert(end, 0)
	if got, err := store.GA4ViewsForImport(ctx, job); err != nil || got == nil || !got.Partial || len(got.Days) != 1 ||
		got.Days[0].Date != "2026-05-01" || got.TotalViews != 0 {
		t.Fatalf("last zero day=%+v, err=%v", got, err)
	}
	insert(end.AddDate(0, 0, -1), math.MaxInt64)
	insert(end.AddDate(0, 0, -2), 1)
	if got, err := store.GA4ViewsForImport(ctx, job); err == nil || got != nil {
		t.Fatalf("overflowing total=%+v, err=%v", got, err)
	}
	if err := store.Exec(ctx, "UPDATE imported_ga4_views_daily SET views = 1 WHERE site_id = ? AND import_id = ?", job.SiteID, job.ID); err != nil {
		t.Fatal(err)
	}
	for i := 3; i < 31; i++ {
		insert(end.AddDate(0, 0, -i), 1)
	}
	if got, err := store.GA4ViewsForImport(ctx, job); err != nil || got == nil || got.Partial || len(got.Days) != 31 || got.TotalViews != 31 {
		t.Fatalf("full history=%+v, err=%v", got, err)
	}
	insert(start.AddDate(0, 0, -1), 1)
	if got, err := store.GA4ViewsForImport(ctx, job); err != nil || got != nil {
		t.Fatalf("truncated extra date=%+v, err=%v", got, err)
	}
}

func TestGA4HistoryOverlapUsesPropertyDays(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, userID := setupEventBreakdownStore(t)
	site, err := store.CreateSite(ctx, userID, "property.example.org")
	if err != nil {
		t.Fatal(err)
	}
	// Berlin's March 29 lasts 23 hours. Both inner hits are in one
	// property day, even though they are on different UTC days.
	day := time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC)
	for _, at := range []time.Time{day.Add(-time.Hour), day.Add(22*time.Hour - time.Second), day.Add(22 * time.Hour)} {
		if err := store.CreateHit(ctx, &api.Hit{
			SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: at, Path: "/native",
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Exec(ctx, `INSERT INTO imported_traffic_daily (site_id, import_id, date, source_file)
		VALUES (?, uuid(), '2026-03-28', 'traffic.csv')`, site.ID); err != nil {
		t.Fatal(err)
	}
	first := day.AddDate(0, 0, -1)
	m := &api.ImportManifest{Provider: importables.ProviderGA4, TimeZone: "Europe/Berlin", DateStart: &first, DateEnd: &day}
	plan, err := store.AnnotateImportManifestOverlap(ctx, site.ID, m)
	if err != nil {
		t.Fatal(err)
	}
	want := api.ImportOverlapSummary{Policy: "separate_history", NativeTrafficDays: 1, ImportedTrafficDays: 2}
	if m.Overlap != want || plan.SkipTrafficDate(day) {
		t.Fatalf("unexpected overlap: %+v", m.Overlap)
	}
	var completed api.ImportManifest
	plan.Annotate(&completed)
	if completed.Overlap != want {
		t.Fatalf("unexpected completion overlap: %+v", completed.Overlap)
	}
	existing := uuid.New()
	if err := store.Exec(ctx, `INSERT INTO imported_ga4_views_daily VALUES (?, ?, ?, 0)`, site.ID, existing, day); err != nil {
		t.Fatal(err)
	}
	_, err = store.AnnotateImportManifestOverlap(ctx, site.ID, m)
	conflict, ok := errors.AsType[*GA4DateConflictError](err)
	if !errors.Is(err, ErrGA4DateConflict) || !ok || conflict.ImportID != existing || !conflict.Date.Equal(day) {
		t.Fatalf("expected one overlapping day from %s, got %+v", existing, err)
	}
}

func TestGA4HistoryNeverChangesDashboardOrReports(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, userID := setupEventBreakdownStore(t)
	site, err := store.CreateSite(ctx, userID, "history.example.org")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	params := api.AnalyticsParams{SiteID: site.ID, UserID: userID, Start: start, End: start.AddDate(0, 0, 7).Add(-time.Millisecond)}
	if err := store.Exec(ctx, `INSERT INTO imported_traffic_daily (site_id, import_id, date, visitors, visits, pageviews, bounces, visit_duration, source_file)
		VALUES (?, uuid(), '2026-04-02', 2, 4, 9, 1, 180, 'traffic.csv')`, site.ID); err != nil {
		t.Fatal(err)
	}
	readStats := func() [2]*api.SiteStats {
		t.Helper()
		dashboard, err := store.GetSiteStatsSections(ctx, params, SiteStatsSections{Chart: true})
		if err != nil {
			t.Fatal(err)
		}
		report, err := store.GetReportStats(ctx, params, ReportStatsSections{})
		if err != nil {
			t.Fatal(err)
		}
		return [2]*api.SiteStats{dashboard, report}
	}
	before := readStats()
	id := uuid.New()
	if err := store.Exec(ctx, `INSERT INTO imported_ga4_views_daily VALUES (?, ?, '2026-04-02', 999)`, site.ID, id); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(readStats(), before) {
		t.Fatal("GA4 history affected dashboard or report")
	}
	if err := store.CreateHit(ctx, &api.Hit{
		SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: start.Add(36 * time.Hour), Path: "/late",
	}); err != nil {
		t.Fatal(err)
	}
	late := readStats()
	for _, stats := range late {
		if stats.TotalPageviews != 10 || stats.UniqueSessions != 5 || stats.PagesPerSession != 2 || stats.BounceRate != 40 {
			t.Fatalf("unexpected KPIs after late hit: %+v", stats)
		}
	}
	if totalChartPageviews(late[0].ChartData) != 10 {
		t.Fatalf("unexpected chart: %+v", late[0].ChartData)
	}
	if n, err := store.DeleteImportedDataForImport(ctx, site.ID, id); err != nil || n != 1 {
		t.Fatalf("delete rows=%d, err=%v", n, err)
	}
	if !reflect.DeepEqual(readStats(), late) {
		t.Fatal("GA4 deletion changed native or other provider analytics")
	}
}

func TestImportedGA4ReportBoundsAndIsolation(t *testing.T) {
	f := newTransferFixture(t, true)
	control, tenant := f.manager.shared, f.store(t, f.home)
	from := time.Date(2026, 4, 6, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 0, 2)
	history, err := control.ReadGA4History(t.Context(), tenant, f.site, from, to)
	if err != nil || len(history.Days) != 2 || history.Days[0].Views != "6" || history.Days[1].TimeZone != "UTC" || history.MissingDays != 1 {
		t.Fatalf("history=%+v, err=%v", history, err)
	}
	if err := tenant.Exec(t.Context(), `UPDATE imported_ga4_views_daily SET views = 9007199254740993 WHERE site_id=? AND date='2026-04-06'`, f.site); err != nil {
		t.Fatal(err)
	}
	history, err = control.ReadGA4History(t.Context(), tenant, f.site, from, from)
	if err != nil || len(history.Days) != 1 || history.Days[0].Views != "9007199254740993" {
		t.Fatalf("lost precision: %+v, %v", history, err)
	}
	other, err := control.ReadGA4History(t.Context(), tenant, uuid.New(), from, to)
	if err != nil || len(other.Days) != 0 || other.MissingDays != 3 {
		t.Fatalf("wrong site: %+v, %v", other, err)
	}
	if _, err := control.ReadGA4History(t.Context(), tenant, f.site, from, from.AddDate(0, 0, 90)); err == nil {
		t.Fatal("accepted 91 dates")
	}
	if err := tenant.Exec(t.Context(), `DELETE FROM imported_ga4_views_daily WHERE import_id=? AND date < '2026-04-06'`, f.ga4Job); err != nil {
		t.Fatal(err)
	}
	history, err = control.ReadGA4History(t.Context(), tenant, f.site, from.AddDate(0, 0, -1), to)
	if err != nil || len(history.Days) != 2 || history.MissingDays != 2 || !history.Days[0].PartialImport || !history.Days[1].PartialImport {
		t.Fatalf("retained import history=%+v, err=%v", history, err)
	}
	if err := control.Exec(t.Context(), `UPDATE site_imports SET status=? WHERE id=?`, ImportStatusDeleted, f.ga4Job); err != nil {
		t.Fatal(err)
	}
	history, err = control.ReadGA4History(t.Context(), tenant, f.site, from, to)
	if err != nil || len(history.Days) != 0 {
		t.Fatalf("exposed deleted import: %+v, %v", history, err)
	}
}
