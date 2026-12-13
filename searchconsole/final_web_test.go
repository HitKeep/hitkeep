package searchconsole

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"hitkeep/jsonapi"
)

// Decode the actual POST body independently of the SDK. In particular an
// omitted startRow must be distinguishable from an explicit zero.
type webRequest struct {
	StartDate       string   `json:"startDate"`
	EndDate         string   `json:"endDate"`
	Dimensions      []string `json:"dimensions"`
	Type            string   `json:"type"`
	Scope           string   `json:"scope"`
	DataState       string   `json:"dataState"`
	AggregationType string   `json:"aggregationType"`
	RowLimit        int64    `json:"rowLimit"`
	StartRow        *int64   `json:"startRow"`
}

func runWebQuery(t *testing.T, q SearchAnalyticsQuery, reply func(http.ResponseWriter, webRequest)) ([]SearchAnalyticsRow, error) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.EscapedPath() != "/webmasters/v3/sites/sc-domain%3Aexample.com/searchAnalytics/query" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.EscapedPath())
		}
		var req webRequest
		if err := jsonapi.UnmarshalReadStrict(r.Body, &req); err != nil || req.StartRow == nil {
			t.Errorf("invalid scoped request %+v, err %v", req, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		reply(w, req)
	}))
	defer server.Close()
	client := NewGoogleClient(OAuthConfig{ClientID: "id", ClientSecret: "secret", APIBaseURL: server.URL, TokenURL: server.URL})
	return client.QuerySearchAnalytics(t.Context(), Token{AccessToken: "test"}, q)
}

func webQuery(scope string, dimensions ...string) SearchAnalyticsQuery {
	day := time.Date(2026, time.November, 18, 0, 0, 0, 0, time.UTC)
	return SearchAnalyticsQuery{
		SiteURL: "sc-domain:example.com", Scope: scope, Dimensions: dimensions,
		StartDate: day, EndDate: day, Metadata: &SearchAnalyticsMetadata{},
	}
}

func TestFinalWebSDKRequestsAndRows(t *testing.T) {
	const day = "2026-11-18"
	const page = "https://example.com/page"
	for _, tc := range []struct {
		scope, wireScope string
		dims, wireDims   string
		request, reply   string
		keys             []string
		want             SearchAnalyticsRow
	}{
		{"overall", "OVERALL", "date", "DATE", "BY_PROPERTY", "byProperty",
			[]string{day}, SearchAnalyticsRow{AggregationType: "byProperty"}},
		{"overall", "OVERALL", "date,page", "DATE,PAGE", "AUTO", "byPage",
			[]string{day, page}, SearchAnalyticsRow{Page: page, AggregationType: "byPage"}},
		{"generativeAi", "GENERATIVE_AI", "date", "DATE", "BY_PROPERTY", "BY_PROPERTY",
			[]string{day}, SearchAnalyticsRow{AggregationType: "byProperty"}},
		{"generativeAi", "GENERATIVE_AI", "date,page", "DATE,PAGE", "AUTO", "BY_PAGE",
			[]string{day, page}, SearchAnalyticsRow{Page: page, AggregationType: "byPage"}},
		{"overall", "OVERALL", "date,query", "DATE,QUERY", "BY_PROPERTY", "byProperty",
			[]string{day, "orchids"}, SearchAnalyticsRow{Query: "orchids", AggregationType: "byProperty"}},
		{"overall", "OVERALL", "date,country", "DATE,COUNTRY", "BY_PROPERTY", "byProperty",
			[]string{day, "deu"}, SearchAnalyticsRow{Country: "DEU", AggregationType: "byProperty"}},
		{"overall", "OVERALL", "date,device", "DATE,DEVICE", "BY_PROPERTY", "byProperty",
			[]string{day, "desktop"}, SearchAnalyticsRow{Device: "DESKTOP", AggregationType: "byProperty"}},
		{"overall", "OVERALL", "searchAppearance", "SEARCH_APPEARANCE", "AUTO", "byPage",
			[]string{"AMP_BLUE_LINK"}, SearchAnalyticsRow{Appearance: "AMP_BLUE_LINK", AggregationType: "byPage"}},
		{"overall", "OVERALL", "date,country,device", "DATE,COUNTRY,DEVICE", "BY_PROPERTY", "byProperty",
			[]string{day, "usa", "MOBILE"}, SearchAnalyticsRow{Country: "USA", Device: "MOBILE", AggregationType: "byProperty"}},
		{"overall", "OVERALL", "date,query,page,country,device", "DATE,QUERY,PAGE,COUNTRY,DEVICE", "AUTO", "byPage",
			[]string{day, "orchids", page, "USA", "TABLET"}, SearchAnalyticsRow{Query: "orchids", Page: page, Country: "USA", Device: "TABLET", AggregationType: "byPage"}},
	} {
		t.Run(tc.scope+"/"+tc.dims, func(t *testing.T) {
			q := webQuery(tc.scope, strings.Split(tc.dims, ",")...)
			rows, err := runWebQuery(t, q, func(w http.ResponseWriter, req webRequest) {
				if req.StartDate != day || req.EndDate != day || req.Type != "WEB" || req.Scope != tc.wireScope || req.DataState != "FINAL" ||
					!slices.Equal(req.Dimensions, strings.Split(tc.wireDims, ",")) || req.AggregationType != tc.request || req.RowLimit != 25000 || *req.StartRow != 0 {
					t.Errorf("unexpected SDK request %+v", req)
				}
				// Even an unexpected position from Google must be unavailable for AI.
				_ = jsonapi.MarshalWrite(w, map[string]any{
					"responseAggregationType": tc.reply,
					"rows": []map[string]any{{
						"keys": tc.keys, "clicks": 1, "impressions": 4, "ctr": 0.25, "position": 2.5,
					}},
				})
			})
			want := tc.want
			want.Date, want.DataState = q.StartDate, "final"
			want.Clicks, want.Impressions, want.CTR = 1, 4, 0.25
			if tc.scope == "overall" {
				want.PositionAvailable, want.Position = true, 2.5
			}
			if err != nil || len(rows) != 1 || rows[0] != want || q.Metadata.AggregationType != want.AggregationType || q.Metadata.Truncated {
				t.Fatalf("got %+v, metadata %+v, err %v, want %+v", rows, *q.Metadata, err, want)
			}
		})
	}
}

func TestFinalWebSparseDatesAndEmptyDays(t *testing.T) {
	for _, scope := range []string{ScopeOverall, ScopeGenerativeAI} {
		t.Run(scope, func(t *testing.T) {
			q := webQuery(scope, "date")
			q.StartDate = time.Date(2026, time.May, 18, 0, 0, 0, 0, time.UTC)
			q.EndDate = q.StartDate.AddDate(0, 0, 2)
			q.AggregationType, q.DataState = "byProperty", DataStateFinal
			rows, err := runWebQuery(t, q, func(w http.ResponseWriter, req webRequest) {
				if req.StartDate != "2026-05-18" || req.EndDate != "2026-05-20" {
					t.Errorf("wrong date labels %+v", req)
				}
				_, _ = io.WriteString(w, `{"responseAggregationType":"byProperty","rows":[
					{"keys":["2026-05-18"],"clicks":0,"impressions":3},
					{"keys":["2026-05-20"],"clicks":1,"impressions":5}]}`)
			})
			if err != nil || len(rows) != 2 || !rows[0].Date.Equal(q.StartDate) || !rows[1].Date.Equal(q.EndDate) || rows[0].PositionAvailable || rows[1].PositionAvailable {
				t.Fatalf("unexpected sparse dates %+v, err %v", rows, err)
			}
			q.EndDate = q.StartDate
			for _, tc := range []struct{ body, aggregation string }{
				{`{"responseAggregationType":"byProperty","rows":[]}`, "byProperty"},
				{`{}`, ""},
			} {
				rows, err = runWebQuery(t, q, func(w http.ResponseWriter, _ webRequest) {
					_, _ = io.WriteString(w, tc.body)
				})
				if err != nil || len(rows) != 0 || q.Metadata.AggregationType != tc.aggregation || q.Metadata.Truncated {
					t.Fatalf("unexpected empty day %+v, metadata %+v, err %v", rows, *q.Metadata, err)
				}
			}
		})
	}
}

func TestFinalWebMetadataIsOptional(t *testing.T) {
	q := webQuery(ScopeOverall, "date")
	q.Metadata = nil
	rows, err := runWebQuery(t, q, func(w http.ResponseWriter, _ webRequest) {
		_, _ = io.WriteString(w, `{"responseAggregationType":"byProperty","rows":[{"keys":["2026-11-18"],"impressions":5}]}`)
	})
	if err != nil || len(rows) != 1 || rows[0].AggregationType != "byProperty" {
		t.Fatalf("got %+v, err %v", rows, err)
	}
}

func TestFinalWebRejectsUnsupportedRequestsBeforeSending(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*SearchAnalyticsQuery)
	}{
		{"unknown scope", func(q *SearchAnalyticsQuery) { q.Scope = "generativeAI" }},
		{"blank scope", func(q *SearchAnalyticsQuery) { q.Scope = " " }},
		{"blank site", func(q *SearchAnalyticsQuery) { q.SiteURL = " " }},
		{"creator", func(q *SearchAnalyticsQuery) { q.SiteURL = "sc-creator-profile:example.com/user" }},
		{"partial data", func(q *SearchAnalyticsQuery) { q.DataState = "all" }},
		{"missing date", func(q *SearchAnalyticsQuery) { q.StartDate = time.Time{} }},
		{"not midnight", func(q *SearchAnalyticsQuery) { q.EndDate = q.StartDate.Add(time.Hour) }},
		{"reversed dates", func(q *SearchAnalyticsQuery) { q.EndDate = q.StartDate.AddDate(0, 0, -1) }},
		{"before AI", func(q *SearchAnalyticsQuery) {
			q.Scope = ScopeGenerativeAI
			q.StartDate = time.Date(2026, time.May, 17, 0, 0, 0, 0, time.UTC)
		}},
		{"page range", func(q *SearchAnalyticsQuery) {
			q.Dimensions = []string{"date", "page"}
			q.EndDate = q.StartDate.AddDate(0, 0, 1)
		}},
		{"appearance range", func(q *SearchAnalyticsQuery) {
			q.Dimensions = []string{"searchAppearance"}
			q.EndDate = q.StartDate.AddDate(0, 0, 1)
		}},
		{"combined appearance", func(q *SearchAnalyticsQuery) { q.Dimensions = []string{"date", "searchAppearance"} }},
		{"no dimensions", func(q *SearchAnalyticsQuery) { q.Dimensions = nil }},
		{"repeated date", func(q *SearchAnalyticsQuery) { q.Dimensions = []string{"date", "date"} }},
		{"invalid order", func(q *SearchAnalyticsQuery) { q.Dimensions = []string{"page", "date"} }},
		{"invalid aggregation", func(q *SearchAnalyticsQuery) { q.AggregationType = "byPage" }},
		{"property with page", func(q *SearchAnalyticsQuery) {
			q.AggregationType = "byProperty"
			q.Dimensions = []string{"date", "page"}
		}},
		{"negative limit", func(q *SearchAnalyticsQuery) { q.RowLimit = -1 }},
		{"oversized limit", func(q *SearchAnalyticsQuery) { q.RowLimit = 25001 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := webQuery(ScopeOverall, "date")
			tc.edit(&q)
			assertRejectedQuery(t, q)
		})
	}
	for _, dims := range [][]string{{"date", "query"}, {"date", "device"}, {"date", "country"}, {"searchAppearance"}, {"date", "country", "device"}, {"date", "query", "page", "country", "device"}} {
		t.Run("AI/"+strings.Join(dims, ","), func(t *testing.T) {
			assertRejectedQuery(t, webQuery(ScopeGenerativeAI, dims...))
		})
	}
}

func assertRejectedQuery(t *testing.T, q SearchAnalyticsQuery) {
	t.Helper()
	rows, err := runWebQuery(t, q, func(http.ResponseWriter, webRequest) {
		t.Error("sent invalid request")
	})
	if ClassifyError(err) != CategoryInvalidReportRequest || rows != nil || *q.Metadata != (SearchAnalyticsMetadata{}) {
		t.Fatalf("unexpected rows %+v, metadata %+v, err %v", rows, *q.Metadata, err)
	}
}

func TestFinalWebRejectsMalformedPages(t *testing.T) {
	for _, tc := range []struct{ name, dims, body string }{
		{"null response", "date", `null`},
		{"nil row", "date", `{"responseAggregationType":"byProperty","rows":[null]}`},
		{"missing aggregation", "date", `{"rows":[{"keys":["2026-11-18"],"impressions":1}]}`},
		{"unresolved aggregation", "date", `{"responseAggregationType":"AUTO","rows":[]}`},
		{"wrong property aggregation", "date", `{"responseAggregationType":"byPage","rows":[]}`},
		{"wrong page aggregation", "date,page", `{"responseAggregationType":"byProperty","rows":[]}`},
		{"wrong appearance aggregation", "searchAppearance", `{"responseAggregationType":"byProperty","rows":[]}`},
		{"incomplete", "date", `{"metadata":{"firstIncompleteDate":"2026-11-18"}}`},
		{"short keys", "date,query", `{"responseAggregationType":"byProperty","rows":[{"keys":["2026-11-18"]}]}`},
		{"extra key", "date", `{"responseAggregationType":"byProperty","rows":[{"keys":["2026-11-18","extra"]}]}`},
		{"blank key", "searchAppearance", `{"responseAggregationType":"byPage","rows":[{"keys":[" "]}]}`},
		{"wrong day", "date", `{"responseAggregationType":"byProperty","rows":[{"keys":["2026-11-19"]}]}`},
		{"invalid date", "date", `{"responseAggregationType":"byProperty","rows":[{"keys":["2026-11-31"]}]}`},
		{"swapped keys", "date,country,device", `{"responseAggregationType":"byProperty","rows":[{"keys":["2026-11-18","MOBILE","USA"]}]}`},
		{"invalid country", "date,country", `{"responseAggregationType":"byProperty","rows":[{"keys":["2026-11-18","U1S"]}]}`},
		{"invalid device", "date,device", `{"responseAggregationType":"byProperty","rows":[{"keys":["2026-11-18","UNKNOWN"]}]}`},
		{"invalid page", "date,page", `{"responseAggregationType":"byPage","rows":[{"keys":["2026-11-18","no page"]}]}`},
		{"duplicate", "date,country", `{"responseAggregationType":"byProperty","rows":[{"keys":["2026-11-18","USA"],"impressions":3},{"keys":["2026-11-18","usa"],"impressions":5}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := webQuery(ScopeOverall, strings.Split(tc.dims, ",")...)
			assertInvalidPage(t, q, tc.body)
		})
	}
	for _, metric := range []string{
		`"clicks":-1`, `"clicks":0.5`, `"clicks":"NaN"`, `"impressions":-1`, `"impressions":3.1`,
		`"impressions":"Infinity"`, `"clicks":1e30`, `"position":"-Infinity"`, `"position":-1`, `"position":0.5`, `"ctr":"NaN"`,
	} {
		t.Run(metric, func(t *testing.T) {
			assertInvalidPage(t, webQuery(ScopeOverall, "date"),
				`{"responseAggregationType":"byProperty","rows":[{"keys":["2026-11-18"],`+metric+`}]}`)
		})
	}
}

func assertInvalidPage(t *testing.T, q SearchAnalyticsQuery, body string) {
	t.Helper()
	rows, err := runWebQuery(t, q, func(w http.ResponseWriter, req webRequest) {
		if *req.StartRow != 0 {
			t.Errorf("unexpected additional page at offset %d", *req.StartRow)
		}
		_, _ = io.WriteString(w, body)
	})
	if ClassifyError(err) != CategoryGoogleUnavailable || rows != nil || *q.Metadata != (SearchAnalyticsMetadata{}) {
		t.Fatalf("unexpected rows %+v, metadata %+v, err %v", rows, *q.Metadata, err)
	}
}

func TestFinalWebPaginationIsAtomic(t *testing.T) {
	const first = `{"responseAggregationType":"byPage","rows":[
		{"keys":["2026-11-18","https://example.com/a"],"impressions":2},
		{"keys":["2026-11-18","https://example.com/b"],"impressions":1}]}`
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   ErrorDiagnostic
		count  int
	}{
		{"short last page", 200, `{"responseAggregationType":"BY_PAGE","rows":[{"keys":["2026-11-18","https://example.com/c"],"impressions":1}]}`, ErrorDiagnostic{}, 3},
		{"empty last page", 200, `{}`, ErrorDiagnostic{}, 2},
		{"stalled", 200, first, ErrorDiagnostic{Category: CategoryGoogleUnavailable}, 0},
		{"overlap", 200, `{"responseAggregationType":"byPage","rows":[{"keys":["2026-11-18","https://example.com/b"],"impressions":7}]}`, ErrorDiagnostic{Category: CategoryGoogleUnavailable}, 0},
		{"aggregation changed", 200, `{"responseAggregationType":"byProperty"}`, ErrorDiagnostic{Category: CategoryGoogleUnavailable}, 0},
		{"partial response", 206, `{}`, ErrorDiagnostic{Category: CategoryGoogleUnavailable}, 0},
		{"malformed JSON", 200, `{"private-provider-text":`, ErrorDiagnostic{Category: CategoryUnknown}, 0},
		{"quota", 429, `{"error":{"message":"private-provider-text"}}`, ErrorDiagnostic{Category: CategoryQuotaLimited, HTTPStatus: 429}, 0},
		{"permission", 403, `{"error":{"message":"private-provider-text"}}`, ErrorDiagnostic{Category: CategoryPropertyAccessLost, HTTPStatus: 403}, 0},
		{"unsupported", 400, `{"error":{"message":"private-provider-text"}}`, ErrorDiagnostic{Category: CategoryInvalidReportRequest, HTTPStatus: 400}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := webQuery(ScopeGenerativeAI, "date", "page")
			q.RowLimit = 2
			q.AggregationType = "auto"
			*q.Metadata = SearchAnalyticsMetadata{AggregationType: "byProperty", Truncated: true}
			rows, err := runWebQuery(t, q, func(w http.ResponseWriter, req webRequest) {
				if req.Scope != "GENERATIVE_AI" || req.AggregationType != "AUTO" || req.RowLimit != 2 {
					t.Errorf("unexpected paged request %+v", req)
				}
				switch *req.StartRow {
				case 0:
					_, _ = io.WriteString(w, first)
				case 2:
					w.WriteHeader(tc.status)
					_, _ = io.WriteString(w, tc.body)
				default:
					t.Errorf("unexpected offset %d", *req.StartRow)
				}
			})
			if got := DiagnoseError(err); got != tc.want || len(rows) != tc.count {
				t.Fatalf("got %+v and %d rows, want %+v and %d", got, len(rows), tc.want, tc.count)
			}
			if err == nil {
				if q.Metadata.AggregationType != "byPage" || q.Metadata.Truncated {
					t.Fatalf("wrong metadata %+v", *q.Metadata)
				}
			} else if rows != nil || *q.Metadata != (SearchAnalyticsMetadata{}) || errors.Unwrap(err) != nil || strings.Contains(fmt.Sprintf("%#v", err), "private-provider-text") {
				t.Fatal("failed query retained partial data or provider text")
			}
		})
	}

	t.Run("oversized response", func(t *testing.T) {
		q := webQuery(ScopeOverall, "date", "page")
		q.RowLimit = 1
		assertInvalidPage(t, q, first)
	})
	t.Run("page ceiling", func(t *testing.T) {
		old := maxSearchAnalyticsPages
		maxSearchAnalyticsPages = 1
		t.Cleanup(func() { maxSearchAnalyticsPages = old })
		q := webQuery(ScopeOverall, "date", "page")
		q.RowLimit = 2
		assertInvalidPage(t, q, first)
	})
}

func TestFinalWebDailyLimit(t *testing.T) {
	for _, extra := range []bool{false, true} {
		t.Run(fmt.Sprintf("extra=%t", extra), func(t *testing.T) {
			q := webQuery(ScopeOverall, "date", "query")
			rows, err := runWebQuery(t, q, func(w http.ResponseWriter, req webRequest) {
				offset := *req.StartRow
				count := req.RowLimit
				switch offset {
				case 0, 25000:
				case 50000:
					count = 0
					if extra {
						count = 1
					}
				default:
					t.Errorf("unexpected startRow %d", offset)
					return
				}
				_, _ = io.WriteString(w, `{"responseAggregationType":"byProperty","rows":[`)
				for i := range count {
					if i > 0 {
						_, _ = io.WriteString(w, ",")
					}
					_, _ = fmt.Fprintf(w, `{"keys":["2026-11-18","term%d"],"impressions":1}`, offset+i)
				}
				_, _ = io.WriteString(w, `]}`)
			})
			if extra {
				if rows != nil || ClassifyError(err) != CategoryGoogleUnavailable || *q.Metadata != (SearchAnalyticsMetadata{}) {
					t.Fatalf("unbounded result with %d rows and err %v", len(rows), err)
				}
			} else if err != nil || len(rows) != 50000 || !q.Metadata.Truncated || q.Metadata.AggregationType != "byProperty" {
				t.Fatalf("got %d rows, metadata %+v, err %v", len(rows), *q.Metadata, err)
			}
		})
	}
}
