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
	for _, tc := range []struct{ instant, earliest, latest string }{
		{"2026-03-09T06:59:59Z", "2024-11-08", "2026-03-05"},
		{"2026-03-09T07:00:00Z", "2024-11-09", "2026-03-06"},
		{"2026-11-02T07:59:59Z", "2025-07-01", "2026-10-29"},
		{"2026-11-02T08:00:00Z", "2025-07-02", "2026-10-30"},
		{"2026-06-30T12:00:00Z", "2025-02-28", "2026-06-27"},
		{"2029-06-30T12:00:00Z", "2028-02-29", "2029-06-27"},
		{"2026-11-01T06:59:59Z", "2025-06-30", "2026-10-28"},
	} {
		now, err := time.Parse(time.RFC3339, tc.instant)
		if err != nil {
			t.Fatal(err)
		}
		earliest, latest, err := searchConsoleV2Dates(now, 0, "overall")
		if err != nil || earliest.Format(time.DateOnly) != tc.earliest || latest.Format(time.DateOnly) != tc.latest ||
			earliest.Location() != time.UTC || latest.Location() != time.UTC {
			t.Fatalf("bounds at %s: %v, %v, %v", tc.instant, earliest, latest, err)
		}
	}
}

func TestSearchConsoleV2FetchFloor(t *testing.T) {
	now := time.Date(2026, 12, 14, 4, 0, 0, 0, time.UTC) // Dec 13 in Pacific time.
	for _, tc := range []struct {
		scope     string
		retention int
		want      string
	}{
		{"overall", 0, "2025-08-13"},
		{"overall", 730, "2025-08-13"},
		{"overall", 7, "2026-12-07"},
		{"generativeAi", 0, "2026-05-18"},
		{"generativeAi", 7, "2026-12-07"},
	} {
		minDate, _, err := searchConsoleV2Dates(now, tc.retention, tc.scope)
		if err != nil || minDate.Format(time.DateOnly) != tc.want {
			t.Fatalf("minimum for %+v: %v, %v", tc, minDate, err)
		}
	}
	minDate, _, err := searchConsoleV2Dates(now.AddDate(2, 0, 0), 0, "generativeAi")
	if err != nil || minDate.Format(time.DateOnly) != "2027-08-13" {
		t.Fatalf("AI floor stopped moving: %v, %v", minDate, err)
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

func TestSearchConsoleV2ShortBudgetDefersNextCell(t *testing.T) {
	f := newV2Fixture(t)
	req := f.start("generativeAi", 1)
	// Model a shortened parent deadline. Stage the completed property and
	// leave pages for a fresh request, without recording a provider failure.
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	pending, err := f.advance(ctx, req)
	if err != nil || pending.State != "pending" || pending.CompletedCells != 1 || pending.NextRetryAt != nil || len(f.source.calls) != 1 {
		t.Fatalf("short refresh: %+v, %v", pending, err)
	}
	day := time.Time(*req.EndDate)
	if active, err := f.tenant.SearchConsoleV2Coverage(t.Context(), f.key(req.Scope), day, day); err != nil || len(active) != 0 {
		t.Fatalf("partial publication: %+v, %v", active, err)
	}
	done, err := f.advance(t.Context(), resumeV2(pending))
	if err != nil || done.State != "succeeded" || len(f.source.calls) != 3 || !slices.Equal(f.source.calls[1].Dimensions, []string{"date", "page"}) {
		t.Fatalf("resume: %+v, %v", done, err)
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
			q.Metadata.AggregationType = "byProperty"
			return []searchconsole.SearchAnalyticsRow{{
				Date: q.StartDate, Clicks: 2, Impressions: 6, DataState: searchconsole.DataStateFinal, AggregationType: "byProperty",
			}}, nil
		}
		if slices.Equal(q.Dimensions, []string{"date", "page"}) {
			q.Metadata.AggregationType = "byPage"
			return []searchconsole.SearchAnalyticsRow{{
				Date: q.StartDate, Page: "https://v2.example.test/", Clicks: 2, Impressions: 6, PositionAvailable: true, Position: 3,
				DataState: searchconsole.DataStateFinal, AggregationType: "byPage",
			}}, nil
		}
		if !slices.Equal(q.Dimensions, []string{"date", "country", "device"}) {
			t.Fatalf("unexpected dimensions: %v", q.Dimensions)
		}
		return []searchconsole.SearchAnalyticsRow{{}}, errors.New("quota limit private upstream message")
	}
	failed, err := f.advance(ctx, start)
	if err != nil || failed.State != "failed" || failed.ErrorCategory != "quota_limited" || failed.NextRetryAt == nil ||
		!failed.NextRetryAt.Equal(f.now.Add(6*time.Hour)) || failed.CompletedCells != 2 || failed.TotalCells != 3 {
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
	replacement := f.start("generativeAi", 2)
	replacement.ReplaceGeneration = &failed.Generation
	for _, req := range []api.SearchConsoleV2RefreshRequest{resume, replacement} {
		if status, err := f.advance(ctx, req); err != nil || status.State != "failed" || status.Generation != failed.Generation || len(f.source.calls) != 3 {
			t.Fatalf("backoff bypassed: %+v, %v", status, err)
		}
	}
	f.source.query = nil
	if overall, err := f.advance(ctx, f.start("overall", 1)); err != nil || overall.State != "succeeded" {
		t.Fatalf("AI blocked overall: %+v, %v", overall, err)
	}
	f.now = *failed.NextRetryAt
	f.source.query = func(q searchconsole.SearchAnalyticsQuery) ([]searchconsole.SearchAnalyticsRow, error) {
		if !slices.Equal(q.Dimensions, []string{"date", "country", "device"}) {
			t.Fatalf("refetched completed cell: %+v", q)
		}
		q.Metadata.AggregationType = "byProperty"
		return []searchconsole.SearchAnalyticsRow{{
			Date: q.StartDate, Country: "DEU", Device: "TABLET", Clicks: 2, Impressions: 6, PositionAvailable: true, Position: 3,
			DataState: searchconsole.DataStateFinal, AggregationType: "byProperty",
		}}, nil
	}
	ok, err := f.advance(ctx, resume)
	if err != nil || ok.State != "succeeded" || ok.ErrorCategory != "" || ok.NextRetryAt != nil || len(f.source.calls) != 12 || ok.CompletedCells != 3 {
		t.Fatalf("retry: %+v, %v", ok, err)
	}
}

func TestSearchConsoleV2ConflictRecovery(t *testing.T) {
	ctx := t.Context()
	f := newV2Fixture(t)
	start := f.start("generativeAi", 1)
	day := time.Time(*start.StartDate)
	key := f.key(start.Scope)
	// Simulate a pause after an empty DATE response. Rows are available
	// when the next request resumes at the first breakdown.
	run, err := f.tenant.BeginSearchConsoleV2Import(ctx, key, day, day)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.tenant.StageSearchConsoleV2Cell(ctx, run, database.SearchConsoleV2Cell{Date: day, Dataset: "property"}); err != nil {
		t.Fatal(err)
	}
	f.source.query = func(q searchconsole.SearchAnalyticsQuery) ([]searchconsole.SearchAnalyticsRow, error) {
		row := searchconsole.SearchAnalyticsRow{
			Date: q.StartDate, Clicks: 2, Impressions: 6, DataState: searchconsole.DataStateFinal, AggregationType: "byProperty",
		}
		switch {
		case slices.Equal(q.Dimensions, []string{"date", "page"}):
			row.AggregationType, row.Page = "byPage", "https://v2.example.test/"
		case !slices.Equal(q.Dimensions, []string{"date"}):
			return nil, nil
		}
		q.Metadata.AggregationType = row.AggregationType
		return []searchconsole.SearchAnalyticsRow{row}, nil
	}
	resume := api.SearchConsoleV2RefreshRequest{MappingRevision: key.Revision, Scope: key.Scope, Generation: &run.Generation}
	conflict, err := f.advance(ctx, resume)
	if err != nil || conflict.State != "failed" || conflict.ErrorCategory != "google_unavailable" || conflict.NextRetryAt == nil ||
		!conflict.NextRetryAt.Equal(f.now.Add(time.Hour)) || conflict.CompletedCells != 0 || conflict.Generation != run.Generation {
		t.Fatalf("empty property and active page published: %+v, %v", conflict, err)
	}
	if active, err := f.tenant.SearchConsoleV2Coverage(ctx, key, day, day); err != nil || len(active) != 0 {
		t.Fatalf("conflict leaked into reports: %+v, %v", active, err)
	}
	entries, total, err := f.shared.ListTeamAuditEntries(ctx, f.teamID, "google_search_console.sync_v2_failed", 10, 0)
	if err != nil || total != 1 || !strings.Contains(entries[0].Details, "reason=inconsistent_property;category=google_unavailable") {
		t.Fatalf("missing safe recovery audit: %+v, %v", entries, err)
	}
	before := len(f.source.calls)
	if status, err := f.advance(ctx, resume); err != nil || status.State != "failed" || len(f.source.calls) != before {
		t.Fatalf("bypassed conflict backoff: %+v, %v", status, err)
	}
	f.now = *conflict.NextRetryAt
	ok, err := f.advance(ctx, resume)
	if err != nil || ok.State != "succeeded" || ok.ErrorCategory != "" || ok.NextRetryAt != nil ||
		len(f.source.calls)-before != len(database.SearchConsoleV2Datasets(start.Scope)) {
		t.Fatalf("conflict retry: %+v, %v", ok, err)
	}
	report, err := f.tenant.GetSearchConsolePerformance(ctx, key, database.SearchConsolePerformanceParams{
		From: day, To: day, Table: "pages", Sort: "clicks", Direction: "desc", Limit: 25,
	})
	if err != nil || report.Overview == nil || report.Overview.Clicks != 2 || len(report.Table.Rows) != 1 || report.Table.Rows[0].Clicks != 2 {
		t.Fatalf("retry leaked old facts or lost measurements: %+v, %v", report, err)
	}
}

func TestSearchConsoleV2ReplacementRequiresObservedGeneration(t *testing.T) {
	ctx := t.Context()
	f := newV2Fixture(t)
	original, err := f.advance(ctx, f.start("overall", 3))
	if err != nil || original.State != "pending" {
		t.Fatalf("first start: %+v, %v", original, err)
	}
	next := f.start("overall", 2)
	if _, err := f.advance(ctx, next); !errors.Is(err, ErrSearchConsoleV2Pending) {
		t.Fatalf("delayed start: %v", err)
	}
	stale := uuid.New()
	next.ReplaceGeneration = &stale
	if _, err := f.advance(ctx, next); !errors.Is(err, database.ErrSearchConsoleV2Stale) {
		t.Fatalf("stale replacement: %v", err)
	}
	resume := resumeV2(original)
	resume.ReplaceGeneration = &original.Generation
	if _, err := f.advance(ctx, resume); !errors.Is(err, ErrSearchConsoleV2Request) {
		t.Fatalf("resume cannot replace: %v", err)
	}
	got, err := f.worker().SearchConsoleV2Status(ctx, f.mapping, original.Scope)
	if err != nil || got.Generation != original.Generation || got.CompletedCells != 8 || len(f.source.calls) != 8 {
		t.Fatalf("lost staged cells: %+v, %v", got, err)
	}
	next.ReplaceGeneration = &original.Generation
	replaced, err := f.advance(ctx, next)
	if err != nil || replaced.Generation == original.Generation || replaced.State != "pending" {
		t.Fatalf("explicit replacement: %+v, %v", replaced, err)
	}
	if _, err := f.advance(ctx, next); !errors.Is(err, database.ErrSearchConsoleV2Stale) || len(f.source.calls) != 16 {
		t.Fatalf("replayed replacement: %v", err)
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
	next := f.start("generativeAi", 90)
	next.ReplaceGeneration = &pending.Generation
	replacement, err := f.advance(ctx, next)
	if err != nil || replacement.State != "pending" || pending.Generation == replacement.Generation || replacement.CompletedCells != 8 || replacement.TotalCells != 270 {
		t.Fatalf("replacement: %+v, %v", replacement, err)
	}
	if _, err := f.advance(ctx, resumeV2(pending)); !errors.Is(err, database.ErrSearchConsoleV2Stale) || len(f.source.calls) != 10 {
		t.Fatalf("stale resume: %v", err)
	}
	f.source.query = func(q searchconsole.SearchAnalyticsQuery) ([]searchconsole.SearchAnalyticsRow, error) {
		if !slices.Equal(q.Dimensions, []string{"date", "country", "device"}) || !q.StartDate.Equal(time.Time(*req.EndDate).AddDate(0, 0, -2)) {
			t.Fatalf("did not resume at third day audience: %+v", q)
		}
		return nil, searchconsole.ClassifiedError(searchconsole.CategoryInvalidReportRequest, nil)
	}
	failed, err := f.advance(ctx, resumeV2(replacement))
	if err != nil || failed.State != "failed" || failed.CompletedCells != 8 || len(f.source.calls) != 11 {
		t.Fatalf("failure on third day: %+v, %v", failed, err)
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
	if err != nil || short.State != "succeeded" || short.ErrorCategory != "" || short.TotalCells != 6 || short.CompletedCells != 6 || len(f.source.calls) != 11 {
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
				if len(f.source.calls) < 3 {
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
			if !errors.Is(err, expected) || len(f.source.calls) != 3 {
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
				if _, err := f.advance(ctx, req); !errors.Is(err, expected) || len(f.source.calls) != 3 {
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
