package database

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/jsonapi"
)

func reportListFixture(t testing.TB, count int) (*Store, func(), func()) {
	t.Helper()
	store := listQueryTestStore(t)
	ctx := t.Context()
	owner, err := store.CreateUser(ctx, "owner@lists.example", "hash")
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, owner, "lists.example")
	if err != nil {
		t.Fatal(err)
	}
	team, err := store.GetSiteTenantID(ctx, site.ID)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if err := store.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`
		INSERT INTO report_definitions (tenant_id, owner_user_id, created_by, name, scope, preset,
			frequency, timezone, local_time, created_at, updated_at)
		SELECT IF(i%2=0, NULL, $1::UUID), IF(i%2=0, $2::UUID, NULL), $2, 'report-' || i,
		       IF(i%2=0, 'personal', 'team'), 'site_summary', 'daily', 'UTC', '08:00',
		       TIMESTAMPTZ '2026-01-01' + i * INTERVAL '1 day', now()
		FROM range($3) t(i)`, team, owner, count)
	exec(`INSERT INTO report_definition_sites (report_id, site_id, tenant_id, created_at)
		SELECT id, ?, ?, now() FROM report_definitions`, site.ID, team)
	exec(`INSERT INTO report_recipients (report_id, tenant_id, user_id, created_at, updated_at)
		SELECT id, tenant_id, ?, now(), now() FROM report_definitions`, owner)
	exec(`INSERT INTO report_recipients (report_id, tenant_id, external_email, created_at, updated_at)
		SELECT id, tenant_id, 'external@lists.example', now(), now() FROM report_definitions WHERE scope = 'team'`)
	var id uuid.UUID
	if err := store.DB().QueryRowContext(ctx, "SELECT id FROM report_definitions WHERE name = 'report-0'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO report_runs (report_id, scheduled_for, period_start, period_end, status, completed_at, created_at, updated_at)
		SELECT ?, scheduled, scheduled - INTERVAL '1 day', scheduled, 'completed', scheduled, scheduled, scheduled
		FROM range(TIMESTAMPTZ '2026-01-01', TIMESTAMPTZ '2026-01-26', INTERVAL '1 day') t(scheduled)`, id)
	exec(`INSERT INTO report_deliveries (report_id, run_id, recipient_id, recipient_kind, status, message_id, created_at, updated_at)
		SELECT r.report_id, r.id, rr.id, 'member', 'accepted', r.id::VARCHAR, r.created_at, r.updated_at
		FROM report_runs r JOIN report_recipients rr ON rr.report_id = r.report_id`)

	definitions := func() {
		reports, err := store.ListReportDefinitions(ctx, owner)
		if err != nil || len(reports) != count || reports[count-1].ID != id || reports[count-1].LastOutcome == nil {
			t.Fatalf("got %d reports, want %d with newest first, err=%v", len(reports), count, err)
		}
	}
	history := func() {
		runs, err := store.ListReportRuns(ctx, id, 25)
		if err != nil || len(runs) != 25 || len(runs[0].Deliveries) != 1 || runs[0].ScheduledFor.Day() != 25 {
			t.Fatalf("got %d runs, want 25 with deliveries, err=%v", len(runs), err)
		}
	}
	return store, definitions, history
}

func TestReportListQueryCount(t *testing.T) {
	for _, count := range []int{1, 100} {
		store, definitions, history := reportListFixture(t, count)
		// All report reads are parameterized and use uncached statements.
		perRead, _ := measureQueryLog(t, store, func() {
			var one int
			if err := store.DB().QueryRowContext(t.Context(), "SELECT ?::INTEGER", 1).Scan(&one); err != nil || one != 1 {
				t.Fatalf("query log calibration: %d %v", one, err)
			}
		})
		measure := func(label string, read func(), limit int) {
			t.Helper()
			read()
			entries, elapsed := measureQueryLog(t, store, read)
			if perRead == 0 || entries == 0 || entries%perRead != 0 || entries > limit*perRead {
				t.Fatalf("%s logged %d IDs at %d per read, want at most %d reads", label, entries, perRead, limit)
			}
			t.Logf("REPORT_LIST_MEASURE %s reads=%d query_ids=%d elapsed=%v", label, entries/perRead, entries, elapsed)
		}
		measure(fmt.Sprintf("definitions_%d", count), definitions, 4)
		if count == 100 {
			measure("history_25", history, 2)
		}
	}
}

func TestReportListsLimitRelationsToVisibleReports(t *testing.T) {
	store, _, _ := reportListFixture(t, 4)
	ctx := t.Context()
	var owner, team uuid.UUID
	if err := store.DB().QueryRowContext(ctx, "SELECT created_by, tenant_id FROM report_definitions WHERE name = 'report-1'").Scan(&owner, &team); err != nil {
		t.Fatal(err)
	}
	reports, err := store.ListReportDefinitions(ctx, owner)
	if err != nil || len(reports) != 4 {
		t.Fatalf("reports = %d, err=%v", len(reports), err)
	}
	for i, report := range reports {
		if report.Name != fmt.Sprintf("report-%d", 3-i) {
			t.Fatalf("unexpected report order at %d", i)
		}
		single, err := store.GetReportDefinition(ctx, report.ID)
		if err != nil {
			t.Fatal(err)
		}
		got, err := jsonapi.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		want, err := jsonapi.Marshal(single)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("report %d differs from single read: %v", i, err)
		}
	}
	if runs, err := store.ListReportRuns(ctx, reports[0].ID, 25); err != nil || runs == nil || len(runs) != 0 {
		t.Fatalf("expected empty history, got %v %v", runs, err)
	}
	blocked := context.WithValue(ctx, dashboardSSOKey{}, dashboardSSO{team: time.Now().Add(-time.Hour)})
	if results, err := store.ListReportDefinitions(blocked, owner); err != nil || len(results) != 0 {
		t.Fatalf("blocked team or personal reports visible: %d, err=%v", len(results), err)
	}
	viewer, err := store.CreateUser(ctx, "viewer@lists.example", "hash")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Exec(ctx, "UPDATE report_definitions SET owner_user_id=? WHERE name='report-2'", viewer); err != nil {
		t.Fatal(err)
	}
	if err := store.Exec(ctx, `
		INSERT INTO report_recipients (report_id, tenant_id, user_id, created_at, updated_at)
		SELECT id, tenant_id, ?, now(), now() FROM report_definitions WHERE name = 'report-1'`, viewer); err != nil {
		t.Fatal(err)
	}
	visible, err := store.ListReportDefinitions(ctx, viewer)
	if err != nil || len(visible) != 2 || visible[0].ID != reports[1].ID || visible[1].ID != reports[2].ID {
		t.Fatalf("wrong managed and subscribed reports: count=%d err=%v", len(visible), err)
	}
	if len(visible[0].Recipients) != 1 || *visible[0].Recipients[0].UserID != owner ||
		len(visible[1].Recipients) != 1 || *visible[1].Recipients[0].UserID != viewer {
		t.Fatal("recipient visibility was not scoped to each report")
	}
	if err := store.Exec(ctx, "DROP TABLE tenant_members"); err != nil {
		t.Fatal(err)
	}
	if exposed, err := store.ListReportDefinitions(ctx, viewer); err == nil || len(exposed) != 0 {
		t.Fatal("failed authority lookup should expose no reports")
	}
}

func BenchmarkReportLists(b *testing.B) {
	for _, count := range []int{1, 100} {
		b.Run(fmt.Sprintf("definitions_%d", count), func(b *testing.B) {
			_, definitions, _ := reportListFixture(b, count)
			b.ReportAllocs()
			for b.Loop() {
				definitions()
			}
		})
	}
	b.Run("history_25", func(b *testing.B) {
		_, _, history := reportListFixture(b, 100)
		b.ReportAllocs()
		for b.Loop() {
			history()
		}
	})
}
