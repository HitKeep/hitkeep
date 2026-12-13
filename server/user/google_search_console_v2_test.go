package user

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/api/googleapi"

	"hitkeep/api"
	authcore "hitkeep/auth"
	"hitkeep/database"
	json "hitkeep/jsonapi"
	"hitkeep/searchconsole"
)

type v2RefreshAPI struct {
	h       *handler
	mux     *http.ServeMux
	owner   uuid.UUID
	team    uuid.UUID
	site    uuid.UUID
	path    string
	client  *fakeSearchConsoleClient
	queries int
}

func newV2RefreshAPI(t *testing.T) *v2RefreshAPI {
	t.Helper()
	h, store, user := setupUserSecurityTestEnv(t)
	t.Cleanup(func() {
		_ = h.ctx.TenantStores.Close()
		_ = store.Close()
	})
	const property = "sc-domain:refresh.example.test"
	team, site := seedGoogleSearchConsoleMappableSite(t, store, user, "refresh.example.test", property)
	if err := store.UpsertGoogleSearchConsoleSiteMapping(t.Context(), database.GoogleSearchConsoleSiteMappingInput{
		SiteID: site.ID, TeamID: team, PropertyURI: property, MappedBy: user,
	}); err != nil {
		t.Fatal(err)
	}
	f := &v2RefreshAPI{
		h: h, owner: user, team: team, site: site.ID, client: &fakeSearchConsoleClient{},
		path: "/api/sites/" + site.ID.String() + "/integrations/google-search-console/sync-v2",
	}
	f.client.onQuery = func() { f.queries++ }
	h.ctx.SearchConsole = f.client
	f.mux = googleSearchConsoleUserMux(h)
	return f
}

func (f *v2RefreshAPI) call(t *testing.T, user uuid.UUID, method, query, body string, want int) api.SearchConsoleV2RefreshStatus {
	t.Helper()
	req := httptest.NewRequest(method, f.path+query, strings.NewReader(body))
	if user != uuid.Nil {
		req = withTestUser(req, user)
	}
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, req)
	if w.Code != want || strings.Contains(w.Body.String(), "synthetic-private") || strings.Contains(w.Body.String(), "refresh-token") {
		t.Fatalf("%s %s: got %d, want %d, body %s", method, query, w.Code, want, w.Body)
	}
	var result api.SearchConsoleV2RefreshStatus
	if want == http.StatusOK {
		if err := json.UnmarshalStrict(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.SiteID != f.site || result.MappingRevision == uuid.Nil || result.PropertyURI != "sc-domain:refresh.example.test" ||
			w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("unexpected refresh response: %s", w.Body)
		}
	}
	return result
}

func TestSearchConsoleV2ManagementResumesAndAudits(t *testing.T) {
	f := newV2RefreshAPI(t)
	read := func() api.SearchConsoleV2RefreshStatus {
		return f.call(t, f.owner, http.MethodGet, "?scope=overall", "", http.StatusOK)
	}
	idle := read()
	if idle.State != "idle" || idle.Generation != uuid.Nil || idle.StartDate != nil || idle.Scope != "overall" || idle.MinDate == nil || f.queries != 0 {
		t.Fatalf("initial status: %+v", idle)
	}
	expired := time.Time(*idle.MinDate).AddDate(0, 0, -1).Format(time.DateOnly)
	f.call(t, f.owner, http.MethodPost, "", fmt.Sprintf(`{"scope":"overall","mapping_revision":"%s","start_date":"%s","end_date":"%s"}`,
		idle.MappingRevision, expired, expired), http.StatusBadRequest)
	if f.queries != 0 {
		t.Fatal("an expired date reached Google")
	}
	end := time.Time(idle.MaxDate)
	start := fmt.Sprintf(`{"scope":"overall","mapping_revision":"%s","start_date":"%s","end_date":"%s"}`,
		idle.MappingRevision, end.AddDate(0, 0, -1).Format(time.DateOnly), end.Format(time.DateOnly))
	release, claimed := f.h.ctx.TenantStores.ClaimGoogleSearchConsoleImport(idle.MappingRevision)
	if !claimed {
		t.Fatal("unable to claim mapping")
	}
	f.call(t, f.owner, http.MethodPost, "", start, http.StatusConflict)
	release()
	f.client.onQuery = func() {
		f.queries++
		if f.queries == 2 {
			f.client.queryErr = &googleapi.Error{Code: 400, Message: "synthetic-private-message", Body: "synthetic-private-body"}
		}
	}
	failed := f.call(t, f.owner, http.MethodPost, "", start, http.StatusOK)
	if failed.State != "failed" || failed.ErrorCategory != "invalid_report_request" || failed.NextRetryAt != nil ||
		failed.Generation == uuid.Nil || failed.CompletedCells != 1 || failed.TotalCells != 16 {
		t.Fatalf("failure: %+v", failed)
	}
	if current := read(); current.State != "failed" || current.Generation != failed.Generation || f.queries != 2 {
		t.Fatalf("lost pending failure: %+v", current)
	}
	f.client.queryErr = nil
	resume := fmt.Sprintf(`{"scope":"overall","mapping_revision":"%s","generation":"%s"}`, failed.MappingRevision, failed.Generation)
	f.call(t, f.owner, http.MethodPost, "", start, http.StatusConflict)
	pending := f.call(t, f.owner, http.MethodPost, "", resume, http.StatusOK)
	if pending.State != "pending" || pending.CompletedCells != 9 || pending.Generation != failed.Generation || pending.ErrorCategory != "" {
		t.Fatalf("first resume: %+v", pending)
	}
	done := f.call(t, f.owner, http.MethodPost, "", resume, http.StatusOK)
	if done.State != "succeeded" || done.CompletedCells != 16 || done.Generation != failed.Generation || read().State != "idle" {
		t.Fatalf("publication: %+v", done)
	}
	f.call(t, f.owner, http.MethodPost, "", resume, http.StatusPreconditionFailed)
	if f.queries != 17 {
		t.Fatalf("unexpected provider queries: %d", f.queries)
	}
	for _, action := range []string{"sync_v2_failed", "sync_v2_imported"} {
		audit := requireGoogleSearchConsoleAuditEntries(t, f.h.ctx.Store, f.team, "google_search_console."+action)[0]
		if audit.ActorUserID == nil || *audit.ActorUserID != f.owner || audit.TargetID != f.site.String() ||
			!strings.Contains(audit.Details, "scope=overall") || strings.Contains(audit.Details, "synthetic-private") {
			t.Fatalf("invalid audit: %+v", audit)
		}
	}
}

type deadlineSearchConsoleClient struct {
	*fakeSearchConsoleClient
	deadline time.Time
}

func (c *deadlineSearchConsoleClient) QuerySearchAnalytics(ctx context.Context, token searchconsole.Token, q searchconsole.SearchAnalyticsQuery) ([]searchconsole.SearchAnalyticsRow, error) {
	c.deadline, _ = ctx.Deadline()
	return c.fakeSearchConsoleClient.QuerySearchAnalytics(ctx, token, q)
}

func TestSearchConsoleV2FirstCellDeadline(t *testing.T) {
	f := newV2RefreshAPI(t)
	client := &deadlineSearchConsoleClient{fakeSearchConsoleClient: f.client}
	f.h.ctx.SearchConsole = client
	client.queryErr = searchconsole.ClassifiedError(searchconsole.CategoryUnknown, context.DeadlineExceeded)
	idle := f.call(t, f.owner, http.MethodGet, "?scope=overall", "", http.StatusOK)
	day := time.Time(idle.MaxDate).Format(time.DateOnly)
	body := fmt.Sprintf(`{"scope":"overall","mapping_revision":"%s","start_date":"%s","end_date":"%s"}`, idle.MappingRevision, day, day)
	before := time.Now()
	failed := f.call(t, f.owner, http.MethodPost, "", body, http.StatusOK)
	// Observe the deadline through the handler and worker without sleeping.
	if client.deadline.Before(before.Add(45*time.Second)) || client.deadline.After(time.Now().Add(45*time.Second)) {
		t.Fatalf("unexpected fetch deadline %v", client.deadline)
	}
	if failed.State != "failed" || failed.CompletedCells != 0 || failed.NextRetryAt == nil || failed.NextRetryAt.Before(before.Add(59*time.Minute)) {
		t.Fatalf("first-cell timeout: %+v", failed)
	}
	resume := fmt.Sprintf(`{"scope":"overall","mapping_revision":"%s","generation":"%s"}`, failed.MappingRevision, failed.Generation)
	blocked := f.call(t, f.owner, http.MethodPost, "", resume, http.StatusOK)
	if blocked.State != "failed" || f.queries != 1 {
		t.Fatalf("immediate retry after timeout: %+v, %d queries", blocked, f.queries)
	}
}

func TestSearchConsoleV2ManagementGuards(t *testing.T) {
	ctx := t.Context()
	f := newV2RefreshAPI(t)
	store := f.h.ctx.Store
	viewer, err := store.CreateUser(ctx, "refresh-viewer@example.test", "hashed")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddSiteMember(ctx, f.site, viewer, authcore.SiteViewer, f.owner); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		f.call(t, uuid.Nil, method, "?scope=overall", "{}", http.StatusUnauthorized)
		f.call(t, viewer, method, "?scope=overall", "{}", http.StatusForbidden)
	}
	for _, query := range []string{"", "?scope=", "?scope=web", "?scope=overall&scope=generativeAi"} {
		f.call(t, f.owner, http.MethodGet, query, "", http.StatusBadRequest)
	}
	current := f.call(t, f.owner, http.MethodGet, "?scope=generativeAi", "", http.StatusOK)
	start := fmt.Sprintf(`{"scope":"generativeAi","mapping_revision":"%s","start_date":"2026-05-17","end_date":"2026-05-18"}`, current.MappingRevision)
	for _, body := range []string{
		"{}", start, start + "{}", strings.Replace(start, "2026-05-17", "2026-02-30", 1),
		fmt.Sprintf(`{"scope":"overall","mapping_revision":"%s","start_date":"2026-11-01","end_date":"2026-11-01","generation":"%s"}`, current.MappingRevision, uuid.New()),
		strings.Replace(start, "{", `{"extra":true,`, 1), strings.Repeat(" ", 4096) + start,
	} {
		f.call(t, f.owner, http.MethodPost, "", body, http.StatusBadRequest)
	}
	f.call(t, f.owner, http.MethodPost, "", strings.Replace(start, current.MappingRevision.String(), uuid.NewString(), 1), http.StatusPreconditionFailed)
	if err := store.DisconnectGoogleSearchConsoleConnection(ctx, f.team, time.Now()); err != nil {
		t.Fatal(err)
	}
	f.call(t, f.owner, http.MethodGet, "?scope=overall", "", http.StatusPreconditionFailed)
	f.call(t, f.owner, http.MethodPost, "", start, http.StatusPreconditionFailed)
	other, err := store.CreateTenant(ctx, f.owner, "Other", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetActiveTenantID(ctx, f.owner, other.ID); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		f.call(t, f.owner, method, "?scope=overall", start, http.StatusForbidden)
	}
	if f.queries != 0 {
		t.Fatalf("unauthorized or invalid requests queried Google %d times", f.queries)
	}
}
