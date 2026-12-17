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
}

func TestSearchConsoleScheduleLeavesExplicitWebAndAIRefreshesAlone(t *testing.T) {
	ctx := t.Context()
	f := newV2Fixture(t)
	for _, scope := range []string{database.SearchConsoleScopeOverall, database.SearchConsoleScopeGenerativeAI} {
		window := f.start(scope, 3)
		if _, err := f.tenant.BeginSearchConsoleV2Import(ctx, f.key(scope), time.Time(*window.StartDate), time.Time(*window.EndDate)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.worker().RunDue(ctx, 1); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{database.SearchConsoleScopeOverall, database.SearchConsoleScopeGenerativeAI} {
		run, staged, err := f.tenant.PendingSearchConsoleV2Import(ctx, f.key(scope))
		if err != nil || run == nil || run.Scheduled || len(staged) > 0 || len(f.source.calls) != 0 {
			t.Fatalf("scheduler took over %s: run=%+v staged=%d calls=%d err=%v", scope, run, len(staged), len(f.source.calls), err)
		}
	}
}
