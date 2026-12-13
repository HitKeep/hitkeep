package user

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/auth"
	"hitkeep/database"
	"hitkeep/dataforseo"
	json "hitkeep/jsonapi"
)

type citationTransport struct {
	fixture    *dataForSEOFixture
	paid       int
	fail       bool
	noData     bool
	onDispatch func()
}

func (tr *citationTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodGet {
		return tr.fixture.RoundTrip(req)
	}
	tr.paid++
	login, password, ok := req.BasicAuth()
	if !ok || login != "test-api-login" || password != "first-marker" || req.Method != http.MethodPost ||
		req.URL.String() != "https://api.dataforseo.com/v3/ai_optimization/llm_mentions/target_metrics_lite/live" {
		tr.fixture.t.Fatal("unexpected paid destination or credentials")
	}
	var tasks []json.RawMessage
	if err := json.UnmarshalRead(req.Body, &tasks); err != nil || len(tasks) != 1 {
		tr.fixture.t.Fatal("expected exactly one source lookup")
	}
	if tr.onDispatch != nil {
		tr.onDispatch()
	}
	if tr.fail {
		return nil, errors.New("private-marker")
	}
	result := `{"total_count":1,"items_count":1,"offset":0,"items":[
            {"platform":"google","location":"2276","language":"de","metrics":{"mentions":4,"ai_search_volume":260}}
        ]}`
	if tr.noData {
		result = `{"total_count":0,"items_count":0,"offset":0,"items":[]}`
	}
	body := `{"status_code":20000,"tasks_count":1,"tasks_error":0,"cost":0.101,"tasks":[{
        "id":"private-marker","status_code":20000,"cost":0.101,"data":` + string(tasks[0]) + `,
        "result_count":1,"result":[` + result + `]}]}`
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func citationSetup(t *testing.T) (*dataForSEOFixture, *citationTransport, citationRequest) {
	t.Helper()
	f := newDataForSEOFixture(t)
	tr := &citationTransport{fixture: f}
	f.mux = http.NewServeMux()
	f.h.registerDataForSEO(f.mux, tr)
	saved := f.decodeStatus(f.request("PUT", "", dataForSEOBody(f.status().Revision, "first-marker"), 200))
	site, err := f.h.ctx.Store.CreateSite(t.Context(), f.actor, "example.com")
	if err != nil {
		t.Fatal(err)
	}
	return f, tr, citationRequest{Revision: saved.Revision, SiteID: site.ID, RequestID: uuid.New(), ConfirmPaid: true,
		Domain: "example.com", LocationCode: 2276, LanguageCode: "de", Platform: "google"}
}

func citationBody(t *testing.T, input citationRequest) string {
	t.Helper()
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestDataForSEOCitationConsent(t *testing.T) {
	t.Parallel()
	f, tr, in := citationSetup(t)
	body := citationBody(t, in)
	before := f.calls
	for _, bad := range []string{
		strings.Replace(body, `"confirm_paid":true`, `"confirm_paid":false`, 1),
		strings.Replace(body, `"confirm_paid":true,`, "", 1),
		strings.Replace(body, "google", "bing", 1),
		strings.Replace(body, in.RequestID.String(), uuid.Nil.String(), 1),
		strings.Replace(body, "example.com", "https://example.com", 1),
		strings.TrimSuffix(body, "}") + `,"search_scope":["any"]}`,
		strings.TrimSuffix(body, "}") + `,"keyword":"private-marker"}`,
	} {
		f.request("POST", "/citations", bad, 400)
	}
	f.request("POST", "/citations", strings.Replace(body, "example.com", "other.com", 1), 409)
	f.request("POST", "/citations", strings.Replace(body, in.SiteID.String(), uuid.NewString(), 1), 403)
	f.request("POST", "/citations", strings.Replace(body, in.Revision.String(), uuid.NewString(), 1), 409)
	if f.calls != before || tr.paid != 0 {
		t.Fatal("unapproved request reached the provider")
	}
	f.request("POST", "/citations", strings.Replace(body, `"de"`, `"en"`, 1), 400)
	if f.calls != before+1 || tr.paid != 0 {
		t.Fatal("unsupported market triggered a paid request")
	}
	got := f.request("POST", "/citations", body, 200)
	var result struct {
		TeamID   uuid.UUID `json:"team_id"`
		Revision uuid.UUID `json:"revision"`
		SiteID   uuid.UUID `json:"site_id"`
		dataforseo.CitationTarget
		dataforseo.CitationMetrics
	}
	if err := json.UnmarshalStrict([]byte(got), &result); err != nil || result.TeamID != f.team || result.Revision != in.Revision || result.SiteID != in.SiteID ||
		result.CitationTarget != in.CitationTarget || result.Mentions != 4 || result.AISearchVolume != 260 || result.CostUSD != 0.101 {
		t.Fatalf("unexpected aggregate result: %v", err)
	}
	if !strings.Contains(f.request("POST", "/citations", body, 409), "duplicate_request") || tr.paid != 1 {
		t.Fatal("confirmation replayed")
	}
	in.RequestID = uuid.New()
	tr.fail = true
	body = citationBody(t, in)
	f.request("POST", "/citations", body, 502)
	f.request("POST", "/citations", body, 409)
	if tr.paid != 2 {
		t.Fatal("retried an ambiguous paid submission")
	}
}

func TestDataForSEOCitationAuthorityChanges(t *testing.T) {
	t.Parallel()
	f, tr, in := citationSetup(t)
	disconnect := func() {
		f.request("DELETE", "?revision="+in.Revision.String(), "", 200)
	}
	f.duringCheck = disconnect
	f.request("POST", "/citations", citationBody(t, in), 409)
	if tr.paid != 0 {
		t.Fatal("a revoked key reached the paid endpoint")
	}
	in.Revision = f.decodeStatus(f.request("PUT", "", dataForSEOBody(f.status().Revision, "first-marker"), 200)).Revision
	tr.onDispatch = disconnect
	result := f.request("POST", "/citations", citationBody(t, in), 409)
	if tr.paid != 1 || strings.Contains(result, "mentions") {
		t.Fatal("returned an obsolete result")
	}
}

func TestDataForSEOCitationReadOnlyHistory(t *testing.T) {
	t.Parallel()
	f, tr, in := citationSetup(t)
	store := f.h.ctx.Store
	_, token, err := store.CreateAPIClient(t.Context(), f.actor, "Citation reader", "", auth.InstanceUser,
		map[uuid.UUID]auth.SiteRole{in.SiteID: auth.SiteViewer}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, unscoped, err := store.CreateAPIClient(t.Context(), f.actor, "No sites", "", auth.InstanceUser, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/sites/" + in.SiteID.String() + "/dataforseo/citations?"
	now := time.Now().UTC()
	query := "from=" + now.Add(-time.Hour).Format(time.RFC3339) + "&to=" + now.Add(time.Hour).Format(time.RFC3339)
	read := func(key, params string, status int) database.DataForSEOCitationReport {
		t.Helper()
		calls, paid := f.calls, tr.paid
		req := httptest.NewRequest(http.MethodGet, path+params, nil)
		if key != "" {
			req.Header.Set("X-Api-Key", key)
		}
		w := httptest.NewRecorder()
		f.mux.ServeHTTP(w, req)
		if w.Code != status || calls != f.calls || paid != tr.paid {
			t.Fatalf("GET returned HTTP %d, want %d, or contacted the provider", w.Code, status)
		}
		f.assertRedacted(w.Body.String() + f.logs.String())
		var report database.DataForSEOCitationReport
		if status == 200 {
			if err := json.UnmarshalStrict(w.Body.Bytes(), &report); err != nil || report.Snapshots == nil || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("unexpected saved aggregate response, err %v", err)
			}
			for _, field := range []string{"cost_usd", "domain", "request_id", "revision", "team_id", "site_id"} {
				if strings.Contains(w.Body.String(), field) {
					t.Fatalf("unexpected field %s", field)
				}
			}
		}
		return report
	}
	read("", query, 401)
	read(unscoped, query, 403)
	for _, bad := range []string{"", query + "&limit=0", query + "&limit=101", query + "&language_code=",
		query + "&location_code=0", query + "&platform=google&platform=chat_gpt", query + "&confirm_paid=true"} {
		read(token, bad, 400)
	}
	if len(read(token, query, 200).Snapshots) != 0 {
		t.Fatal("unexpected snapshot before confirmation")
	}
	f.request("POST", "/citations", citationBody(t, in), 200)
	in.RequestID = uuid.New()
	tr.noData = true
	noData := f.request("POST", "/citations", citationBody(t, in), 200)
	if !strings.Contains(noData, `"no_data":true`) || !strings.Contains(noData, `"mentions":null`) || !strings.Contains(noData, `"ai_search_volume":null`) {
		t.Fatal("unavailable metrics must remain null")
	}
	in.RequestID = uuid.New()
	tr.fail = true
	f.request("POST", "/citations", citationBody(t, in), 502)
	report := read(token, query+"&platform=google&location_code=2276&language_code=de", 200)
	if len(report.Snapshots) != 2 || !report.Snapshots[0].NoData || report.Snapshots[0].Mentions != nil ||
		report.Snapshots[1].Mentions == nil || *report.Snapshots[1].Mentions != 4 ||
		report.Snapshots[1].AISearchVolume == nil || *report.Snapshots[1].AISearchVolume != 260 {
		t.Fatal("expected one empty and one measured result, excluding the failed check")
	}
	if !read(token, query+"&limit=1", 200).Truncated || len(read(token, query+"&platform=chat_gpt", 200).Snapshots) != 0 {
		t.Fatal("expected scoped history and truncation flag")
	}
	f.request("DELETE", "?revision="+in.Revision.String(), "", 200)
	if len(read(token, query, 200).Snapshots) != 0 {
		t.Fatal("history survived disconnect")
	}
}
