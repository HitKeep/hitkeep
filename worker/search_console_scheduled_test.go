package worker

import (
	"errors"
	"testing"
	"time"

	"hitkeep/database"
	"hitkeep/searchconsole"
)

func TestSearchConsoleScheduledWindowResumesAcrossRestarts(t *testing.T) {
	f := newV2Fixture(t)
	ctx := t.Context()
	if err := f.shared.SetSiteRetentionDaysSystem(ctx, f.site.ID, 4, true); err != nil {
		t.Fatal(err)
	}
	w := f.worker()
	w.wait = nil
	if err := w.ImportSiteRevision(ctx, f.site.ID, f.mapping.Revision); err != nil {
		t.Fatal(err)
	}
	key := f.key(database.SearchConsoleScopeOverall)
	run, staged, err := f.tenant.PendingSearchConsoleV2Import(ctx, key)
	if err != nil || run == nil || !run.Scheduled || len(staged) != 8 {
		t.Fatalf("first batch = %+v staged=%d err=%v", run, len(staged), err)
	}
	if !run.EndDate.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("not Pacific final data: %v", run.EndDate)
	}
	status, err := w.SearchConsoleV2Status(ctx, f.mapping, key.Scope)
	if err != nil || !status.Scheduled || status.CompletedCells != 8 {
		t.Fatalf("missing scheduler progress: %+v, %v", status, err)
	}
	if _, err := f.advance(ctx, resumeV2(status)); !errors.Is(err, ErrSearchConsoleV2Pending) || len(f.source.calls) != 8 {
		t.Fatalf("manager took over automatic work: calls=%d, err=%v", len(f.source.calls), err)
	}
	select {
	case <-f.tenantMgr.GoogleSearchConsoleWake():
	default:
		t.Fatal("no scheduled continuation")
	}
	if got, err := f.tenant.SearchConsoleV2Coverage(ctx, key, run.StartDate, run.EndDate); err != nil || len(got) != 0 {
		t.Fatalf("partial generation became visible: cells=%d err=%v", len(got), err)
	}
	w = f.worker()
	w.wait = nil
	summary, err := w.RunDue(ctx, 1)
	if err != nil || summary.Succeeded != 1 || len(f.source.calls) != 16 {
		t.Fatalf("resume: %+v, calls=%d, err=%v", summary, len(f.source.calls), err)
	}
	for i, q := range f.source.calls {
		if q.Scope != database.SearchConsoleScopeOverall || q.DataState != searchconsole.DataStateFinal ||
			!q.StartDate.Equal(run.EndDate.AddDate(0, 0, -i/8)) {
			t.Fatalf("wrong dataset request at %d: %+v", i, q)
		}
	}
	requireSearchConsoleSucceededState(t, f.shared, f.site.ID, "2026-10-31", "2026-11-01")
	select {
	case <-f.tenantMgr.GoogleSearchConsoleWake():
	default:
		t.Fatal("first Web publication did not wake the AI import")
	}
	if summary, err := w.RunDue(ctx, 1); err != nil || summary.Succeeded != 1 || len(f.source.calls) != 22 {
		t.Fatalf("expected three AI datasets per day: %+v, calls=%d, err=%v", summary, len(f.source.calls), err)
	}
	for _, q := range f.source.calls[16:] {
		if q.Scope != database.SearchConsoleScopeGenerativeAI || q.DataState != searchconsole.DataStateFinal {
			t.Fatalf("unexpected AI request: %+v", q)
		}
	}
	if summary, err := w.RunDue(ctx, 2); err != nil || summary.Attempted != 0 {
		t.Fatalf("repeated a fresh import: %+v, %v", summary, err)
	}
}

func TestSearchConsoleScheduleLeavesExplicitWebAndAIRefreshesAlone(t *testing.T) {
	ctx := t.Context()
	f := newV2Fixture(t)
	if err := f.shared.UpsertGoogleSearchConsoleSyncState(ctx, database.GoogleSearchConsoleSyncStateInput{
		SiteID: f.site.ID, TeamID: f.teamID, State: "succeeded", LastSuccessAt: new(f.now.Add(-25 * time.Hour)),
	}); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{database.SearchConsoleScopeOverall, database.SearchConsoleScopeGenerativeAI} {
		window := f.start(scope, 3)
		if _, err := f.tenant.BeginSearchConsoleV2Import(ctx, f.key(scope), time.Time(*window.StartDate), time.Time(*window.EndDate)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.worker().RunDue(ctx, 2); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{database.SearchConsoleScopeOverall, database.SearchConsoleScopeGenerativeAI} {
		run, staged, err := f.tenant.PendingSearchConsoleV2Import(ctx, f.key(scope))
		if err != nil || run == nil || run.Scheduled || len(staged) > 0 || len(f.source.calls) != 0 {
			t.Fatalf("scheduler took over %s: run=%+v staged=%d calls=%d err=%v", scope, run, len(staged), len(f.source.calls), err)
		}
	}
}

func TestSearchConsoleScheduledAIResumesWithoutRetiringWeb(t *testing.T) {
	ctx := t.Context()
	f := newV2Fixture(t)
	if err := f.shared.SetSiteRetentionDaysSystem(ctx, f.site.ID, 5, true); err != nil {
		t.Fatal(err)
	}
	last := f.now.Add(-time.Hour)
	if err := f.shared.UpsertGoogleSearchConsoleSyncState(ctx, database.GoogleSearchConsoleSyncStateInput{
		SiteID: f.site.ID, TeamID: f.teamID, State: "succeeded", LastSuccessAt: &last,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.tenant.DB().ExecContext(ctx, `INSERT INTO search_console_facts (site_id, date, property_uri, clicks, data_state)
		VALUES (?, '2026-11-01', ?, 12, 'final')`, f.site.ID, f.propertyURI); err != nil {
		t.Fatal(err)
	}
	w := f.worker()
	w.wait = nil
	if summary, err := w.RunDue(ctx, 1); err != nil || summary.Attempted != 1 || summary.Succeeded != 0 {
		t.Fatalf("missing initial AI batch: %+v, %v", summary, err)
	}
	key := f.key(database.SearchConsoleScopeGenerativeAI)
	status, err := w.SearchConsoleV2Status(ctx, f.mapping, key.Scope)
	if err != nil || !status.Scheduled || status.CompletedCells != 8 || status.TotalCells != 9 {
		t.Fatalf("invalid scheduled AI progress: %+v, %v", status, err)
	}
	w = f.worker()
	w.wait = nil
	if summary, err := w.RunDue(ctx, 1); err != nil || summary.Succeeded != 1 || len(f.source.calls) != 9 {
		t.Fatalf("failed to resume AI import: %+v, calls=%d, err=%v", summary, len(f.source.calls), err)
	}
	cells, err := f.tenant.SearchConsoleV2Coverage(ctx, key, time.Time(*status.StartDate), time.Time(*status.EndDate))
	if err != nil || len(cells) != 9 {
		t.Fatalf("empty AI coverage: %+v, %v", cells, err)
	}
	var clicks int
	if err := f.tenant.DB().QueryRowContext(ctx, "SELECT sum(clicks) FROM search_console_facts WHERE site_id = ?", f.site.ID).Scan(&clicks); err != nil || clicks != 12 {
		t.Fatalf("AI publication retired Web history: clicks=%d err=%v", clicks, err)
	}
	web, err := f.shared.GetGoogleSearchConsoleSyncState(ctx, f.site.ID)
	if err != nil || web == nil || web.LastSuccessAt == nil || !web.LastSuccessAt.Equal(last) {
		t.Fatalf("AI publication updated Web progress: %+v, %v", web, err)
	}
}

func TestSearchConsoleScheduledAIBackoffDoesNotDelayWeb(t *testing.T) {
	ctx := t.Context()
	f := newV2Fixture(t)
	if err := f.shared.SetSiteRetentionDaysSystem(ctx, f.site.ID, 3, true); err != nil {
		t.Fatal(err)
	}
	if err := f.shared.UpsertGoogleSearchConsoleSyncState(ctx, database.GoogleSearchConsoleSyncStateInput{
		SiteID: f.site.ID, TeamID: f.teamID, State: "succeeded", LastSuccessAt: new(f.now.Add(-23 * time.Hour)),
	}); err != nil {
		t.Fatal(err)
	}
	w := f.worker()
	w.wait = nil
	f.source.query = func(q searchconsole.SearchAnalyticsQuery) ([]searchconsole.SearchAnalyticsRow, error) {
		return nil, searchconsole.ClassifiedError(searchconsole.CategoryQuotaLimited, errors.New("quota"))
	}
	if summary, err := w.RunDue(ctx, 2); err != nil || summary.Failed != 1 {
		t.Fatalf("expected AI quota failure: %+v, %v", summary, err)
	}
	status, err := w.SearchConsoleV2Status(ctx, f.mapping, database.SearchConsoleScopeGenerativeAI)
	if err != nil || !status.Scheduled || status.State != "failed" || status.NextRetryAt == nil || !status.NextRetryAt.Equal(f.now.Add(6*time.Hour)) {
		t.Fatalf("AI retry: %+v, %v", status, err)
	}
	f.source.query = nil
	f.now = f.now.Add(time.Hour)
	if summary, err := w.RunDue(ctx, 2); err != nil || summary.Attempted != 1 || summary.Succeeded != 1 || len(f.source.calls) != 9 || f.source.calls[1].Scope != database.SearchConsoleScopeOverall {
		t.Fatalf("Web did not run during AI backoff: %+v, %v", summary, err)
	}
	f.now = *status.NextRetryAt
	if summary, err := w.RunDue(ctx, 2); err != nil || summary.Succeeded != 1 || len(f.source.calls) != 12 || f.source.calls[9].Scope != database.SearchConsoleScopeGenerativeAI {
		t.Fatalf("AI did not retry: %+v, %v", summary, err)
	}
}

func TestSearchConsoleParkedAIDoesNotBlockDueWeb(t *testing.T) {
	ctx := t.Context()
	f := newV2Fixture(t)
	if err := f.shared.UpsertGoogleSearchConsoleSyncState(ctx, database.GoogleSearchConsoleSyncStateInput{
		SiteID: f.site.ID, TeamID: f.teamID, State: "succeeded", LastSuccessAt: new(f.now.Add(-25 * time.Hour)),
	}); err != nil {
		t.Fatal(err)
	}
	key := f.key(database.SearchConsoleScopeGenerativeAI)
	req := f.start(key.Scope, 3)
	if _, err := f.tenant.BeginSearchConsoleV2Import(ctx, key, time.Time(*req.StartDate), time.Time(*req.EndDate)); err != nil {
		t.Fatal(err)
	}
	w := f.worker()
	w.wait = nil
	if got, err := w.RunDue(ctx, 1); err != nil || got.Attempted != 1 || len(f.source.calls) != 8 || f.source.calls[0].Scope != database.SearchConsoleScopeOverall {
		t.Fatalf("paused AI refresh blocked Web: %+v, calls=%d, err=%v", got, len(f.source.calls), err)
	}
}

func TestSearchConsoleManagerCanRetryStoppedAIWithoutBypassingWebBackoff(t *testing.T) {
	ctx := t.Context()
	f := newV2Fixture(t)
	if err := f.shared.SetSiteRetentionDaysSystem(ctx, f.site.ID, 3, true); err != nil {
		t.Fatal(err)
	}
	retry := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := f.shared.UpsertGoogleSearchConsoleSyncState(ctx, database.GoogleSearchConsoleSyncStateInput{
		SiteID: f.site.ID, TeamID: f.teamID, State: "failed", LastSuccessAt: &f.now, NextRetryAt: &retry,
		LastErrorCategory: string(searchconsole.CategoryQuotaLimited),
	}); err != nil {
		t.Fatal(err)
	}
	w := f.worker()
	w.wait = nil
	f.source.query = func(q searchconsole.SearchAnalyticsQuery) ([]searchconsole.SearchAnalyticsRow, error) {
		if len(f.source.calls) == 2 {
			return nil, searchconsole.ClassifiedError(searchconsole.CategoryInvalidReportRequest, nil)
		}
		return nil, nil
	}
	if got, err := w.RunDue(ctx, 2); err != nil || got.Failed != 1 {
		t.Fatalf("expected AI failure: %+v, %v", got, err)
	}
	if got, err := w.RunDue(ctx, 2); err != nil || got.Attempted != 0 {
		t.Fatalf("terminal error retried automatically: %+v, %v", got, err)
	}
	audit := database.AuditEntryParams{TeamID: f.teamID, ActorID: f.site.UserID, Action: "google_search_console.sync_requested"}
	if err := f.shared.RequestGoogleSearchConsoleSync(ctx, f.mapping, audit); err != nil {
		t.Fatal(err)
	}
	if got, err := w.RunDue(ctx, 2); err != nil || got.Succeeded != 1 || len(f.source.calls) != 4 || f.source.calls[3].Scope != database.SearchConsoleScopeGenerativeAI {
		t.Fatalf("expected only two remaining AI datasets: %+v, calls=%d, err=%v", got, len(f.source.calls), err)
	}
}
