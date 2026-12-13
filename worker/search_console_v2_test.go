package worker

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/searchconsole"
)

func TestSearchConsoleV2PacificDates(t *testing.T) {
	for _, tc := range []struct{ instant, latest string }{
		{"2026-03-09T06:59:59Z", "2026-03-05"},
		{"2026-03-09T07:00:00Z", "2026-03-06"},
		{"2026-11-02T07:59:59Z", "2026-10-29"},
		{"2026-11-02T08:00:00Z", "2026-10-30"},
	} {
		now, err := time.Parse(time.RFC3339, tc.instant)
		if err != nil {
			t.Fatal(err)
		}
		earliest, latest, err := searchConsoleV2Dates(now, 0, "overall")
		if err != nil || !earliest.IsZero() || latest.Format(time.DateOnly) != tc.latest || latest.Location() != time.UTC {
			t.Fatalf("bounds at %s: %v, %v, %v", tc.instant, earliest, latest, err)
		}
	}
}

type v2Source struct {
	fakeSearchConsoleSource
	calls []searchconsole.SearchAnalyticsQuery
	query func(searchconsole.SearchAnalyticsQuery) ([]searchconsole.SearchAnalyticsRow, error)
}

func (s *v2Source) QuerySearchAnalytics(_ context.Context, _ searchconsole.Token, q searchconsole.SearchAnalyticsQuery) ([]searchconsole.SearchAnalyticsRow, error) {
	s.calls = append(s.calls, q)
	if s.query == nil {
		return nil, nil
	}
	return s.query(q)
}

type v2Fixture struct {
	searchConsoleWorkerFixture
	mapping database.GoogleSearchConsoleSiteMapping
	tenant  *database.Store
	source  *v2Source
	now     time.Time
}

func newV2Fixture(t *testing.T) *v2Fixture {
	t.Helper()
	f := newSearchConsoleWorkerFixture(t, "v2@example.test", "v2.example.test")
	mapping, err := f.shared.GetGoogleSearchConsoleSiteMapping(t.Context(), f.site.ID)
	if err != nil || mapping == nil {
		t.Fatalf("mapping: %v, %v", mapping, err)
	}
	tenant, _, err := f.tenantMgr.ResolveSiteStore(t.Context(), f.site.ID)
	if err != nil {
		t.Fatal(err)
	}
	return &v2Fixture{
		searchConsoleWorkerFixture: f, mapping: *mapping, tenant: tenant, source: &v2Source{},
		now: time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC),
	}
}

func (f *v2Fixture) worker() *SearchConsoleSyncWorker {
	w := NewSearchConsoleSyncWorker(f.tenantMgr, f.source)
	w.now = func() time.Time { return f.now }
	return w
}

func (f *v2Fixture) key(scope string) database.SearchConsoleV2Key {
	return database.SearchConsoleV2Key{SiteID: f.site.ID, Revision: f.mapping.Revision, PropertyURI: f.propertyURI, Scope: scope}
}

func (f *v2Fixture) start(scope string, days int) api.SearchConsoleV2RefreshRequest {
	end := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	start := end.AddDate(0, 0, 1-days)
	return api.SearchConsoleV2RefreshRequest{
		MappingRevision: f.mapping.Revision, Scope: scope, StartDate: api.NewDateOnlyPtr(&start), EndDate: api.NewDateOnlyPtr(&end),
	}
}

func resumeV2(status api.SearchConsoleV2RefreshStatus) api.SearchConsoleV2RefreshRequest {
	return api.SearchConsoleV2RefreshRequest{MappingRevision: status.MappingRevision, Scope: status.Scope, Generation: &status.Generation}
}

func (f *v2Fixture) advance(ctx context.Context, req api.SearchConsoleV2RefreshRequest) (api.SearchConsoleV2RefreshStatus, error) {
	return f.worker().AdvanceSearchConsoleV2(ctx, f.mapping, req, database.AuditEntryParams{
		TeamID: f.teamID, ActorID: f.site.UserID, Action: "google_search_console.sync_v2_requested",
		TargetType: "site", TargetID: f.site.ID.String(),
	})
}

func TestSearchConsoleV2BoundedOverallRefresh(t *testing.T) {
	ctx := t.Context()
	f := newV2Fixture(t)
	req := f.start("overall", 2)
	dimensions := [][]string{
		{"date"}, {"date", "query"}, {"date", "page"}, {"date", "country"}, {"date", "device"},
		{"searchAppearance"}, {"date", "country", "device"}, {"date", "query", "page", "country", "device"},
	}
	f.source.query = func(q searchconsole.SearchAnalyticsQuery) ([]searchconsole.SearchAnalyticsRow, error) {
		i := len(f.source.calls) - 1
		date := time.Time(*req.EndDate).AddDate(0, 0, -i/8)
		if q.SiteURL != f.propertyURI || q.Scope != "overall" || !q.StartDate.Equal(date) || !q.EndDate.Equal(date) ||
			!slices.Equal(q.Dimensions, dimensions[i%8]) || q.Metadata == nil {
			t.Fatalf("unexpected query %d: %+v", i, q)
		}
		if i >= 8 {
			return nil, nil // Entirely empty day.
		}
		row := searchconsole.SearchAnalyticsRow{
			Date: date, Clicks: 4, Impressions: 8, Position: 2.5, PositionAvailable: true,
			DataState: searchconsole.DataStateFinal, AggregationType: "byProperty",
		}
		for _, dimension := range q.Dimensions {
			switch dimension {
			case "query":
				row.Query = "example"
			case "page":
				row.Page, row.AggregationType = "https://v2.example.test/", "byPage"
			case "country":
				row.Country = "USA"
			case "device":
				row.Device = "DESKTOP"
			case "searchAppearance":
				row.Appearance, row.AggregationType = "VIDEO", "byPage"
			}
		}
		q.Metadata.AggregationType = row.AggregationType
		return []searchconsole.SearchAnalyticsRow{row}, nil
	}
	pending, err := f.advance(ctx, req)
	if err != nil || pending.State != "pending" || pending.Generation == uuid.Nil || pending.CompletedCells != 8 || pending.TotalCells != 16 || len(f.source.calls) != 8 {
		t.Fatalf("first chunk: %+v, %v", pending, err)
	}
	if _, err := f.advance(ctx, req); !errors.Is(err, ErrSearchConsoleV2Pending) {
		t.Fatalf("identical window did not require a generation: %v", err)
	}
	start, end := time.Time(*req.StartDate), time.Time(*req.EndDate)
	if active, err := f.tenant.SearchConsoleV2Coverage(ctx, f.key("overall"), start, end); err != nil || len(active) != 0 {
		t.Fatalf("partial window published: %v, %v", active, err)
	}
	f.now = f.now.AddDate(0, 0, 1)
	resume := resumeV2(pending)
	result, err := f.advance(ctx, resume)
	if err != nil || result.State != "succeeded" || result.Generation != pending.Generation || result.CompletedCells != 16 || len(f.source.calls) != 16 {
		t.Fatalf("resume: %+v, %v", result, err)
	}
	active, err := f.tenant.SearchConsoleV2Coverage(ctx, f.key("overall"), start, end)
	if err != nil || len(active) != 16 {
		t.Fatalf("published: %v, %v", active, err)
	}
	for i, cell := range active {
		if cell.PublishedAt == nil || cell.RowCount != i/8 {
			t.Fatalf("checkpoint %d: %+v", i, cell)
		}
	}
	if _, err := f.advance(ctx, resume); !errors.Is(err, database.ErrSearchConsoleV2Stale) || len(f.source.calls) != 16 {
		t.Fatalf("replayed a consumed generation: %v", err)
	}
	if state, err := f.shared.GetGoogleSearchConsoleSyncState(ctx, f.site.ID); err != nil || state != nil {
		t.Fatalf("legacy sync state changed: %+v, %v", state, err)
	}
}

func TestSearchConsoleV2QuotaIsDurableAndScoped(t *testing.T) {
	ctx := t.Context()
	f := newV2Fixture(t)
	start := f.start("generativeAi", 1)
	f.source.query = func(q searchconsole.SearchAnalyticsQuery) ([]searchconsole.SearchAnalyticsRow, error) {
		if q.Scope != "generativeAi" || q.Metadata == nil {
			t.Fatalf("unexpected scope: %+v", q)
		}
		if slices.Equal(q.Dimensions, []string{"date"}) {
			return nil, nil
		}
		if !slices.Equal(q.Dimensions, []string{"date", "page"}) {
			t.Fatalf("unexpected dimensions: %v", q.Dimensions)
		}
		return []searchconsole.SearchAnalyticsRow{{}}, errors.New("quota limit private upstream message")
	}
	failed, err := f.advance(ctx, start)
	if err != nil || failed.State != "failed" || failed.ErrorCategory != "quota_limited" || failed.NextRetryAt == nil ||
		!failed.NextRetryAt.Equal(f.now.Add(6*time.Hour)) || failed.CompletedCells != 1 || failed.TotalCells != 2 {
		t.Fatalf("quota failure: %+v, %v", failed, err)
	}
	entries, total, err := f.shared.ListTeamAuditEntries(ctx, f.teamID, "google_search_console.sync_v2_failed", 10, 0)
	if err != nil || total != 1 || !strings.Contains(entries[0].Details, "category=quota_limited") || strings.Contains(entries[0].Details, "private") {
		t.Fatalf("unsafe failure audit: %+v, %v", entries, err)
	}
	// Every call builds a fresh worker as the HTTP handler does.
	reloaded, err := f.worker().SearchConsoleV2Status(ctx, f.mapping, "generativeAi")
	if err != nil || reloaded.Generation != failed.Generation || reloaded.State != "failed" || reloaded.NextRetryAt == nil {
		t.Fatalf("lost progress: %+v, %v", reloaded, err)
	}
	resume := resumeV2(failed)
	for _, req := range []api.SearchConsoleV2RefreshRequest{resume, f.start("generativeAi", 2)} {
		if status, err := f.advance(ctx, req); err != nil || status.State != "failed" || status.Generation != failed.Generation || len(f.source.calls) != 2 {
			t.Fatalf("backoff bypassed: %+v, %v", status, err)
		}
	}
	f.source.query = nil
	if overall, err := f.advance(ctx, f.start("overall", 1)); err != nil || overall.State != "succeeded" {
		t.Fatalf("AI blocked overall: %+v, %v", overall, err)
	}
	f.now = *failed.NextRetryAt
	f.source.query = func(q searchconsole.SearchAnalyticsQuery) ([]searchconsole.SearchAnalyticsRow, error) {
		if !slices.Equal(q.Dimensions, []string{"date", "page"}) {
			t.Fatalf("refetched empty property: %+v", q)
		}
		q.Metadata.AggregationType = "byPage"
		return []searchconsole.SearchAnalyticsRow{{
			Date: q.StartDate, Page: "https://v2.example.test/", Clicks: 2, Impressions: 6, PositionAvailable: true, Position: 3,
			DataState: searchconsole.DataStateFinal, AggregationType: "byPage",
		}}, nil
	}
	ok, err := f.advance(ctx, resume)
	if err != nil || ok.State != "succeeded" || ok.ErrorCategory != "" || ok.NextRetryAt != nil || len(f.source.calls) != 11 {
		t.Fatalf("retry: %+v, %v", ok, err)
	}
}

func TestSearchConsoleV2CancellationAndReplacement(t *testing.T) {
	ctx := t.Context()
	f := newV2Fixture(t)
	req := f.start("generativeAi", 1)
	chunk, cancel := context.WithCancel(ctx)
	defer cancel()
	f.source.query = func(q searchconsole.SearchAnalyticsQuery) ([]searchconsole.SearchAnalyticsRow, error) {
		if len(f.source.calls) == 2 {
			cancel()
			return nil, context.Canceled
		}
		if err := f.worker().ImportSite(ctx, f.site.ID); !errors.Is(err, ErrSearchConsoleSyncInProgress) {
			t.Fatalf("legacy sync bypassed V2 claim: %v", err)
		}
		return nil, nil
	}
	if _, err := f.advance(chunk, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
	pending, err := f.worker().SearchConsoleV2Status(ctx, f.mapping, req.Scope)
	if err != nil || pending.State != "pending" || pending.CompletedCells != 1 || pending.ErrorCategory != "" {
		t.Fatalf("canceled run: %+v, %v", pending, err)
	}
	f.source.query = nil
	replacement, err := f.advance(ctx, f.start("generativeAi", 5))
	if err != nil || replacement.State != "pending" || pending.Generation == replacement.Generation || replacement.CompletedCells != 8 {
		t.Fatalf("replacement: %+v, %v", replacement, err)
	}
	if _, err := f.advance(ctx, resumeV2(pending)); !errors.Is(err, database.ErrSearchConsoleV2Stale) || len(f.source.calls) != 10 {
		t.Fatalf("stale resume: %v", err)
	}
	f.source.query = func(searchconsole.SearchAnalyticsQuery) ([]searchconsole.SearchAnalyticsRow, error) {
		return nil, searchconsole.ClassifiedError(searchconsole.CategoryInvalidReportRequest, nil)
	}
	failed, err := f.advance(ctx, resumeV2(replacement))
	if err != nil || failed.State != "failed" || failed.CompletedCells != 8 || len(f.source.calls) != 11 {
		t.Fatalf("failure on oldest day: %+v, %v", failed, err)
	}
	if err := f.shared.SetSiteRetentionDaysSystem(ctx, f.site.ID, 4, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.advance(ctx, resumeV2(replacement)); !errors.Is(err, database.ErrSearchConsoleV2Stale) || len(f.source.calls) != 11 {
		t.Fatalf("continued beyond retention: %v", err)
	}
	cutoff := f.now.Truncate(24*time.Hour).AddDate(0, 0, -4)
	if err := f.tenant.PruneSearchConsoleV2(ctx, f.site.ID, cutoff); err != nil {
		t.Fatal(err)
	}
	short, err := f.advance(ctx, resumeV2(replacement))
	if err != nil || short.State != "succeeded" || short.ErrorCategory != "" || short.TotalCells != 4 || short.CompletedCells != 4 || len(f.source.calls) != 11 {
		t.Fatalf("did not publish retained staged days: %+v, %v", short, err)
	}
}

func TestSearchConsoleV2RejectsLateResults(t *testing.T) {
	for _, change := range []string{"remap", "disconnect", "regrant", "transfer", "reset", "retention"} {
		t.Run(change, func(t *testing.T) {
			ctx := t.Context()
			f := newV2Fixture(t)
			req := f.start("generativeAi", 1)
			expected := database.ErrGoogleSearchConsoleMappingChanged
			f.source.query = func(q searchconsole.SearchAnalyticsQuery) ([]searchconsole.SearchAnalyticsRow, error) {
				if len(f.source.calls) == 1 {
					return nil, nil
				}
				var err error
				switch change {
				case "remap":
					err = f.shared.UpsertGoogleSearchConsoleSiteMapping(ctx, database.GoogleSearchConsoleSiteMappingInput{
						SiteID: f.site.ID, TeamID: f.teamID, PropertyURI: "https://v2.example.test/",
					})
				case "disconnect":
					err = f.shared.DisconnectGoogleSearchConsoleConnection(ctx, f.teamID, f.now)
				case "regrant":
					err = f.shared.UpsertGoogleSearchConsoleConnection(ctx, database.GoogleSearchConsoleConnectionInput{TeamID: f.teamID})
				case "transfer":
					other, createErr := f.shared.CreateTenant(ctx, f.site.UserID, "Other", "")
					if createErr != nil {
						t.Fatal(createErr)
					}
					err = f.shared.UpdateSiteTenant(ctx, f.site.ID, other.ID)
				case "reset":
					expected = database.ErrSearchConsoleV2Stale
					_, err = f.tenantMgr.ResetSiteStats(ctx, f.site.ID)
				case "retention":
					expected = database.ErrSearchConsoleV2Stale
					err = f.shared.SetSiteRetentionDaysSystem(ctx, f.site.ID, 1, false)
				}
				if err != nil {
					t.Fatal(err)
				}
				if change == "regrant" {
					return nil, errors.New("quota limit")
				}
				return nil, nil
			}
			_, err := f.advance(ctx, req)
			if !errors.Is(err, expected) || len(f.source.calls) != 2 {
				t.Fatalf("late response: %v, expected %v", err, expected)
			}
			day := time.Time(*req.EndDate)
			active, err := f.tenant.SearchConsoleV2Coverage(ctx, f.key(req.Scope), day, day)
			if err != nil || len(active) != 0 {
				t.Fatalf("late publication: %v, %v", active, err)
			}
			if expected == database.ErrGoogleSearchConsoleMappingChanged {
				if _, err := f.worker().SearchConsoleV2Status(ctx, f.mapping, req.Scope); !errors.Is(err, expected) {
					t.Fatalf("stale status: %v", err)
				}
				if _, err := f.advance(ctx, req); !errors.Is(err, expected) || len(f.source.calls) != 2 {
					t.Fatalf("stale start: %v", err)
				}
			}
		})
	}
}

func TestSearchConsoleV2RejectsInvalidWindows(t *testing.T) {
	ctx := t.Context()
	f := newV2Fixture(t)
	ai := f.start("generativeAi", 1)
	beforeAI := time.Date(2026, 5, 17, 0, 0, 0, 0, time.UTC)
	ai.StartDate, ai.EndDate = api.NewDateOnlyPtr(&beforeAI), api.NewDateOnlyPtr(&beforeAI)
	future := f.start("overall", 1)
	tomorrow := time.Time(*future.EndDate).AddDate(0, 0, 1)
	future.EndDate = api.NewDateOnlyPtr(&tomorrow)
	for _, req := range []api.SearchConsoleV2RefreshRequest{ai, future, f.start("overall", 91), f.start("overall", 0), f.start("web", 1)} {
		if _, err := f.advance(ctx, req); !errors.Is(err, ErrSearchConsoleV2Request) {
			t.Fatalf("invalid request: %+v, %v", req, err)
		}
	}
	if err := f.shared.SetSiteRetentionDaysSystem(ctx, f.site.ID, 6, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.advance(ctx, f.start("overall", 5)); !errors.Is(err, ErrSearchConsoleV2Request) || len(f.source.calls) != 0 {
		t.Fatalf("retention bypassed: %v", err)
	}
}
