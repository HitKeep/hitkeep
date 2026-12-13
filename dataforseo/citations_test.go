package dataforseo

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	json "hitkeep/jsonapi"
)

const (
	citationEntity = `{"domain":"docs.example.com","search_filter":"include","search_scope":["sources"],"include_subdomains":false}`
	citationParams = `"target":[` + citationEntity + `],"location_code":2276,"language_code":"de","platform":"google","limit":1`
	citationRow    = `{"location":"2276","language":"de","platform":"google","metrics":{"mentions":12,"ai_search_volume":34}}`
	citationBody   = `{"status_code":20000,"cost":0.101,"tasks_count":1,"tasks_error":0,"tasks":[{
		"status_code":20000,"cost":0.101,"result_count":1,
		"data":{"api":"ai_optimization","function":"target_metrics_lite",` + citationParams + `},
		"result":[{"total_count":1,"offset":0,"items_count":1,"aggregated_metrics":null,"items":[` + citationRow + `]}]
	}]}`
)

func TestCitationsSinglePaidRequest(t *testing.T) {
	t.Parallel()
	credentials, err := NewCredentials("fixture", "test:only")
	if err != nil {
		t.Fatal(err)
	}
	for _, platform := range []string{"google", "chat_gpt"} {
		t.Run(platform, func(t *testing.T) {
			target := CitationTarget{"docs.example.com", 2276, "de", platform}
			calls := 0
			transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != http.MethodPost || r.URL.String() != "https://api.dataforseo.com/v3/ai_optimization/llm_mentions/target_metrics_lite/live" || r.GetBody != nil {
					t.Fatal("unexpected or replayable paid request")
				}
				if _, ok := r.Context().Deadline(); !ok {
					t.Fatal("missing deadline")
				}
				if login, password, ok := r.BasicAuth(); !ok || login != "fixture" || password != "test:only" {
					t.Fatal("wrong Basic credentials")
				}
				if len(r.Header) != 3 || r.Header.Get("Accept") != "application/json" || r.Header.Get("Content-Type") != "application/json" {
					t.Fatal("unexpected headers")
				}
				defer r.Body.Close()
				expected := strings.ReplaceAll("[{"+citationParams+"}]", "google", platform)
				var got, want any
				if json.UnmarshalRead(r.Body, &got) != nil || json.Unmarshal([]byte(expected), &want) != nil || !reflect.DeepEqual(got, want) {
					t.Fatal("request must contain only one exact source domain, market and platform")
				}
				body := strings.ReplaceAll(citationBody, "google", platform)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			got, err := credentials.Citations(t.Context(), transport, target)
			if err != nil || calls != 1 || got != (CitationMetrics{Mentions: 12, AISearchVolume: 34, CostUSD: 0.101}) {
				t.Fatalf("unexpected metrics, error or paid calls: %v, %v, %d", got, err, calls)
			}
		})
	}
}

func TestCitationsRequireValidTargetBeforeSending(t *testing.T) {
	t.Parallel()
	credentials, err := NewCredentials("fixture", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("unexpected paid request")
		return nil, nil
	})
	for _, domain := range []string{"example.com", "my-site.example.co.uk", "docs.github.io", strings.Repeat("a", 59) + ".com"} {
		if !(CitationTarget{domain, 2158, "zh-TW", "google"}).Valid() {
			t.Errorf("rejected valid domain %q", domain)
		}
	}
	targets := []CitationTarget{
		{"example.com", 0, "de", "google"}, {"example.com", -1, "de", "google"},
		{"example.com", 2276, "zz", "google"}, {"example.com", 2276, "de", "all"},
		{"example.com", 2276, "de", ""}, {"example.com", 2276, "", "chat_gpt"},
	}
	for _, domain := range []string{
		"", "localhost", "host.localhost", "site.internal", "host.local", "co.uk", "127.0.0.1", "[::1]",
		"www.example.com", "Example.com", " example.com", "https://example.com", "example.com/path",
		"example.com:8080", "*.example.com", "example.com.", "ex..com", "_bad.com", "-bad.com", "bad-.com",
		strings.Repeat("a", 60) + ".com",
	} {
		targets = append(targets, CitationTarget{domain, 2276, "de", "google"})
	}
	for _, target := range targets {
		if target.Valid() {
			t.Fatalf("accepted invalid target %v", target)
		}
		if _, err := credentials.Citations(t.Context(), transport, target); err != ErrUnavailable {
			t.Fatal("expected invalid target to fail before transport")
		}
	}
	valid := CitationTarget{"example.com", 2276, "de", "google"}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := credentials.Citations(cancelled, transport, valid); err != ErrUnavailable {
		t.Fatal("accepted cancelled request")
	}
	if _, err := (Credentials{}).Citations(t.Context(), transport, valid); err != ErrUnavailable {
		t.Fatal("accepted missing credentials")
	}
	if _, err := credentials.Citations(t.Context(), nil, valid); err != ErrUnavailable {
		t.Fatal("accepted missing transport")
	}
}

func TestCredentialsOnlySentToAllowedLLMMentionsOperations(t *testing.T) {
	t.Parallel()
	credentials, err := NewCredentials("fixture", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("unauthorized destination reached transport")
		return nil, nil
	})
	for _, tc := range []struct{ method, endpoint, host string }{
		{http.MethodGet, citationsURL, ""},
		{http.MethodPost, marketsURL, ""},
		{http.MethodGet, marketsURL + "?other=1", ""},
		{http.MethodPost, citationsURL + "/other", ""},
		{http.MethodPost, citationsURL, "example.com"},
		{http.MethodPost, strings.Replace(citationsURL, "https:", "http:", 1), ""},
		{http.MethodPost, "https://api.dataforseo.com/v3/serp/google/organic/live/advanced", ""},
		{http.MethodGet, "https://api.dataforseo.com/v3/appendix/user_data", ""},
	} {
		req, err := http.NewRequestWithContext(t.Context(), tc.method, tc.endpoint, nil)
		if err != nil {
			t.Fatal(err)
		}
		if tc.host != "" {
			req.Host = tc.host
		}
		if _, err := credentials.roundTrip(req, transport); err != ErrUnavailable || req.Header.Get("Authorization") != "" {
			t.Fatal("credentials must remain unavailable outside the scoped operations")
		}
	}
}

func TestCitationsNoRetriesRedirectsOrProviderDetails(t *testing.T) {
	t.Parallel()
	credentials, err := NewCredentials("fixture", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"transport", 0, "", ErrUnavailable},
		{"redirect", 307, citationBody, ErrUnavailable},
		{"rejected", 401, "private provider detail", ErrRejected},
		{"forbidden", 403, "private provider detail", ErrRejected},
		{"rate limit", 429, citationBody, ErrUnavailable},
		{"server error", 503, "private provider detail", ErrUnavailable},
		{"oversized", 200, citationBody + strings.Repeat(" ", maxBody+1-len(citationBody)), ErrUnavailable},
		{"envelope rejection", 200, `{"status_code":40100,"status_message":"private provider detail"}`, ErrRejected},
		{"task rejection", 200, `{"status_code":20000,"tasks":[{"status_code":40100}]}`, ErrRejected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
				calls++
				if tc.status == 0 {
					return nil, errors.New("private transport detail")
				}
				return &http.Response{
					StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body)),
					Header: http.Header{"Location": {"https://api.dataforseo.com/redirect"}},
				}, nil
			})
			got, err := credentials.Citations(t.Context(), transport, CitationTarget{"docs.example.com", 2276, "de", "google"})
			if calls != 1 || got != (CitationMetrics{}) || err != tc.want {
				t.Fatal("unexpected request count, data or error category")
			}
		})
	}
}

func TestDecodeCitationsAcceptsExplicitZeroAndDocumentedIntegerLocation(t *testing.T) {
	t.Parallel()
	body := strings.NewReplacer(
		`"location":"2276"`, `"location":2276`, `"mentions":12`, `"mentions":0`,
		`"ai_search_volume":34`, `"ai_search_volume":0`, `"cost":0.101`, `"cost":0`,
	).Replace(citationBody)
	got, err := decodeCitations([]byte(body), CitationTarget{"docs.example.com", 2276, "de", "google"})
	if err != nil || got != (CitationMetrics{}) {
		t.Fatal("explicit zero metrics must be preserved")
	}
}

func TestDecodeCitationsRejectsMissingAmbiguousOrMismatchedData(t *testing.T) {
	t.Parallel()
	target := CitationTarget{"docs.example.com", 2276, "de", "google"}
	for _, tc := range []struct{ name, old, replacement string }{
		{"malformed", citationBody, "{"},
		{"trailing value", citationBody, citationBody + "{}"},
		{"envelope error", "20000", "40200"},
		{"missing cost", `"cost":0.101,`, ""},
		{"cost mismatch", `"cost":0.101`, `"cost":0.102`},
		{"negative costs", citationBody, strings.ReplaceAll(citationBody, "0.101", "-1")},
		{"cost overflow", citationBody, strings.ReplaceAll(citationBody, "0.101", "1e999")},
		{"missing error count", `"tasks_error":0,`, ""},
		{"task errors", `"tasks_error":0`, `"tasks_error":1`},
		{"task count", `"tasks_count":1`, `"tasks_count":2`},
		{"extra task", `"tasks":[`, `"tasks":[{},`},
		{"task failed", `"status_code":20000,"cost":0.101,"result_count"`, `"status_code":40200,"cost":0.101,"result_count"`},
		{"null task cost", `"cost":0.101,"result_count"`, `"cost":null,"result_count"`},
		{"wrong function", "target_metrics_lite", "target_metrics"},
		{"missing parameters", citationParams, `"limit":1`},
		{"wrong domain", "docs.example.com", "example.com"},
		{"extra entity", citationEntity, citationEntity + "," + citationEntity},
		{"mixed target", `"domain":`, `"keyword":"other","domain":`},
		{"wrong filter", `"include"`, `"exclude"`},
		{"mixed scope", `"sources"`, `"sources","search_results"`},
		{"subdomains", "false", "true"},
		{"missing subdomain setting", `,"include_subdomains":false`, ""},
		{"wrong request location", `"location_code":2276`, `"location_code":2840`},
		{"wrong request language", `"language_code":"de"`, `"language_code":"en"`},
		{"wrong request platform", `"platform":"google"`, `"platform":"chat_gpt"`},
		{"extra filters", `"limit":1`, `"limit":1,"initial_dataset_filters":[]`},
		{"wrong limit", `"limit":1`, `"limit":2`},
		{"result count", `"result_count":1`, `"result_count":2`},
		{"extra result", `"result":[`, `"result":[{},`},
		{"truncated result", `"total_count":1`, `"total_count":2`},
		{"offset", `"offset":0`, `"offset":1`},
		{"missing offset", `"offset":0,`, ""},
		{"items count", `"items_count":1`, `"items_count":0`},
		{"aggregate", `"aggregated_metrics":null`, `"aggregated_metrics":{}`},
		{"empty", citationRow, ""},
		{"extra row", citationRow, citationRow + "," + citationRow},
		{"wrong location", `"2276"`, "2840"},
		{"noncanonical location", `"2276"`, `"02276"`},
		{"fractional location", `"2276"`, "2276.0"},
		{"wrong language", `"language":"de"`, `"language":"en"`},
		{"wrong platform", citationRow, strings.Replace(citationRow, "google", "chat_gpt", 1)},
		{"missing mentions", `"mentions":12,`, ""},
		{"duplicate mentions", `"mentions":12`, `"mentions":5,"mentions":12`},
		{"negative mentions", `"mentions":12`, `"mentions":-1`},
		{"fractional mentions", `"mentions":12`, `"mentions":0.5`},
		{"unsafe mentions", `"mentions":12`, `"mentions":9007199254740992`},
		{"volume without mentions", `"mentions":12`, `"mentions":0`},
		{"null volume", `"ai_search_volume":34`, `"ai_search_volume":null`},
		{"negative volume", `"ai_search_volume":34`, `"ai_search_volume":-1`},
		{"quoted volume", `"ai_search_volume":34`, `"ai_search_volume":"34"`},
		{"unsafe volume", `"ai_search_volume":34`, `"ai_search_volume":9007199254740992`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.Replace(citationBody, tc.old, tc.replacement, 1)
			if body == citationBody {
				t.Fatal("bad fixture")
			}
			if got, err := decodeCitations([]byte(body), target); err != ErrUnavailable || got != (CitationMetrics{}) {
				t.Fatal("accepted ambiguous results or returned provider detail")
			}
		})
	}
}

func TestCitationPaidEmptyCoverage(t *testing.T) {
	for _, platform := range []string{"google", "chat_gpt"} {
		target := CitationTarget{"docs.example.com", 2276, "de", platform}
		body := strings.NewReplacer("google", platform, "0.101", "0.1", `"total_count":1`, `"total_count":0`, `"items_count":1`, `"items_count":0`, citationRow, "").Replace(citationBody)
		for _, items := range []string{"[]", "null"} {
			got, err := decodeCitations([]byte(strings.Replace(body, "[]", items, 1)), target)
			if err != nil || got != (CitationMetrics{NoData: true, CostUSD: 0.1}) {
				t.Fatalf("%s empty response: %#v, %v", platform, got, err)
			}
		}
		for _, field := range []string{`"total_count":0,`, `"items_count":0,`, `"offset":0,`, `"include_subdomains":false`} {
			if _, err := decodeCitations([]byte(strings.Replace(body, field, "", 1)), target); err == nil {
				t.Fatalf("accepted incomplete %s", field)
			}
		}
	}
}
