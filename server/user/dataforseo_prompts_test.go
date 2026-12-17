package user

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"hitkeep/auth"
	json "hitkeep/jsonapi"
)

type promptsAndKeywordTransport struct {
	fixture      *dataForSEOFixture
	promptCalls  int
	keywordCalls int
}

func (tr *promptsAndKeywordTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodGet {
		return tr.fixture.RoundTrip(req)
	}
	switch req.URL.String() {
	case "https://api.dataforseo.com/v3/ai_optimization/llm_mentions/search_mentions/live":
		tr.promptCalls++
		body := `{"status_code":20000,"cost":0.105,"tasks_count":1,"tasks_error":0,"tasks":[{
			"status_code":20000,"cost":0.105,
			"data":{"api":"ai_optimization","function":"search_mentions","location_code":2276,"language_code":"de","platform":"google",
				"target":[{"domain":"example.com","search_filter":"include","search_scope":["sources"],"include_subdomains":false}]},
			"result_count":1,"result":[{"total_count":3,"items_count":1,"items":[{
				"question":"Beste DSGVO Webanalyse?",
				"answer":"RAW_TEXT_DISCARDED",
				"ai_search_volume":1100,
				"sources":[{"title":"DSGVO Guide","domain":"example.com","url":"https://example.com/de/dsgvo"}]
			}]}]
		}]}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	case "https://api.dataforseo.com/v3/ai_optimization/ai_keyword_data/keywords_search_volume/live":
		tr.keywordCalls++
		body := `{"status_code":20000,"cost":0.0202,"tasks_count":1,"tasks_error":0,"tasks":[{
			"status_code":20000,"cost":0.0202,
			"data":{"api":"ai_optimization","function":"keywords_search_volume","location_code":2276,"language_code":"de"},
			"result_count":1,"result":[{"location_code":2276,"language_code":"de","items":[{
				"keyword":"webanalyse",
				"ai_search_volume":640,
				"ai_monthly_searches":[{"year":2026,"month":11,"ai_search_volume":640},{"year":2026,"month":10,"ai_search_volume":510}]
			}]}]
		}]}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	default:
		tr.fixture.t.Fatalf("unexpected URL: %s", req.URL.String())
		return nil, nil
	}
}

func TestDataForSEOPromptsAndKeywordVolumeHandlers(t *testing.T) {
	t.Parallel()
	f := newDataForSEOFixture(t)
	tr := &promptsAndKeywordTransport{fixture: f}
	f.mux = http.NewServeMux()
	f.h.registerDataForSEO(f.mux, tr)
	saved := f.decodeStatus(f.request("PUT", "", dataForSEOBody(f.status().Revision, "first-marker"), 200))
	site, err := f.h.ctx.Store.CreateSite(t.Context(), f.actor, "example.com")
	if err != nil {
		t.Fatal(err)
	}

	_, viewerToken, err := f.h.ctx.Store.CreateAPIClient(t.Context(), f.actor, "Reader", "", auth.InstanceUser,
		map[uuid.UUID]auth.SiteRole{site.ID: auth.SiteViewer}, nil)
	if err != nil {
		t.Fatal(err)
	}

	promptPayload, _ := json.Marshal(map[string]any{
		"revision": saved.Revision, "site_id": site.ID, "request_id": uuid.New(), "confirm_paid": true,
		"domain": "example.com", "location_code": 2276, "language_code": "de", "platform": "google", "limit": 10,
	})
	promptBody := f.request("POST", "/prompts", string(promptPayload), 200)
	if strings.Contains(promptBody, "RAW_TEXT_DISCARDED") || !strings.Contains(promptBody, "Beste DSGVO Webanalyse?") {
		t.Fatalf("unexpected prompts response: %s", promptBody)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/sites/"+site.ID.String()+"/dataforseo/prompts", nil)
	req.Header.Set("X-Api-Key", viewerToken)
	readRec := httptest.NewRecorder()
	f.mux.ServeHTTP(readRec, req)
	if readRec.Code != 200 || !strings.Contains(readRec.Body.String(), "Beste DSGVO Webanalyse?") || strings.Contains(readRec.Body.String(), "cost_usd") {
		t.Fatalf("unexpected prompts read response (%d): %s", readRec.Code, readRec.Body.String())
	}

	kwPayload, _ := json.Marshal(map[string]any{
		"revision": saved.Revision, "site_id": site.ID, "request_id": uuid.New(), "confirm_paid": true,
		"domain": "example.com", "location_code": 2276, "language_code": "de", "keywords": []string{"webanalyse"},
	})
	kwBody := f.request("POST", "/keyword-volume", string(kwPayload), 200)
	if !strings.Contains(kwBody, `"ai_search_volume":640`) {
		t.Fatalf("unexpected keyword volume response: %s", kwBody)
	}

	kwReadReq := httptest.NewRequest(http.MethodGet, "/api/sites/"+site.ID.String()+"/dataforseo/keyword-volume", nil)
	kwReadReq.Header.Set("X-Api-Key", viewerToken)
	kwReadRec := httptest.NewRecorder()
	f.mux.ServeHTTP(kwReadRec, kwReadReq)
	if kwReadRec.Code != 200 || !strings.Contains(kwReadRec.Body.String(), `"keyword":"webanalyse"`) || strings.Contains(kwReadRec.Body.String(), "cost_usd") {
		t.Fatalf("unexpected keyword volume read response (%d): %s", kwReadRec.Code, kwReadRec.Body.String())
	}
	if tr.promptCalls != 1 || tr.keywordCalls != 1 {
		t.Fatalf("expected 1 prompt call and 1 keyword call, got %d and %d", tr.promptCalls, tr.keywordCalls)
	}
}
