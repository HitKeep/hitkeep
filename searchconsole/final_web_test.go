package searchconsole

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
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
		{"generativeAi", "GENERATIVE_AI", "date,country,device", "DATE,COUNTRY,DEVICE", "BY_PROPERTY", "BY_PROPERTY",
			[]string{day, "deu", "tablet"}, SearchAnalyticsRow{Country: "DEU", Device: "TABLET", AggregationType: "byProperty"}},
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

func TestFinalWebKeepsExactQueryKeys(t *testing.T) {
	for _, dimensions := range [][]string{{"date", "query"}, {"date", "query", "page", "country", "device"}} {
		t.Run(strings.Join(dimensions, ","), func(t *testing.T) {
			for _, offset := range []int{0, 1} {
				q := webQuery(ScopeOverall, dimensions...)
				q.StartDate = q.StartDate.AddDate(0, 0, offset)
				q.EndDate = q.StartDate
				day := q.StartDate.Format(time.DateOnly)
				rows, err := runWebQuery(t, q, func(w http.ResponseWriter, _ webRequest) {
					aggregation := "byProperty"
					var suffix []string
					if len(dimensions) > 2 {
						aggregation = "byPage"
						suffix = []string{"https://example.com/", "USA", "DESKTOP"}
					}
					_ = jsonapi.MarshalWrite(w, map[string]any{
						"responseAggregationType": aggregation,
						"rows": []map[string]any{
							{"keys": append([]string{day, "news"}, suffix...), "impressions": 2},
							{"keys": append([]string{day, " news "}, suffix...), "impressions": 1},
						},
					})
				})
				if err != nil || len(rows) != 2 || rows[0].Query != "news" || rows[1].Query != " news " ||
					!rows[0].Date.Equal(q.StartDate) || !rows[1].Date.Equal(q.StartDate) {
					t.Fatalf("query keys changed on %s: %+v, %v", day, rows, err)
				}
			}
		})
	}
}

func TestFinalWebEmptyAutomaticAggregation(t *testing.T) {
	for _, scope := range []string{ScopeOverall, ScopeGenerativeAI} {
		q := webQuery(scope, "date", "page")
		*q.Metadata = SearchAnalyticsMetadata{AggregationType: "byPage", Truncated: true}
		rows, err := runWebQuery(t, q, func(w http.ResponseWriter, req webRequest) {
			if req.AggregationType != "AUTO" {
				t.Errorf("aggregation %s, want AUTO", req.AggregationType)
			}
			_, _ = io.WriteString(w, `{"responseAggregationType":"auto","rows":[]}`)
		})
		if err != nil || len(rows) != 0 || *q.Metadata != (SearchAnalyticsMetadata{}) {
			t.Fatalf("%s empty result: %d rows, metadata %+v, err %v", scope, len(rows), *q.Metadata, err)
		}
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
	for _, dims := range [][]string{
		{"date", "query"}, {"date", "device"}, {"date", "country"}, {"searchAppearance"}, {"date", "device", "country"},
		{"date", "page", "country", "device"}, {"date", "query", "country", "device"}, {"date", "query", "page", "country", "device"},
	} {
		t.Run("AI/"+strings.Join(dims, ","), func(t *testing.T) {
			assertRejectedQuery(t, webQuery(ScopeGenerativeAI, dims...))
		})
	}
	q := webQuery(ScopeGenerativeAI, "date", "country", "device")
	q.EndDate = q.StartDate.AddDate(0, 0, 1)
	assertRejectedQuery(t, q)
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
		{"unresolved nonempty page", "date,page", `{"responseAggregationType":"auto","rows":[{"keys":["2026-11-18","https://example.com/"],"impressions":1}]}`},
		{"incomplete auto", "date,page", `{"responseAggregationType":"auto","metadata":{"firstIncompleteDate":"2026-11-18"}}`},
		{"wrong property aggregation", "date", `{"responseAggregationType":"byPage","rows":[]}`},
		{"wrong page aggregation", "date,page", `{"responseAggregationType":"byProperty","rows":[]}`},
		{"wrong appearance aggregation", "searchAppearance", `{"responseAggregationType":"byProperty","rows":[]}`},
		{"incomplete", "date", `{"metadata":{"firstIncompleteDate":"2026-11-18"}}`},
		{"short keys", "date,query", `{"responseAggregationType":"byProperty","rows":[{"keys":["2026-11-18"]}]}`},
		{"extra key", "date", `{"responseAggregationType":"byProperty","rows":[{"keys":["2026-11-18","extra"]}]}`},
		{"blank key", "searchAppearance", `{"responseAggregationType":"byPage","rows":[{"keys":[" "]}]}`},
		{"blank query", "date,query", `{"responseAggregationType":"byProperty","rows":[{"keys":["2026-11-18"," "]}]}`},
		{"query control", "date,query", `{"responseAggregationType":"byProperty","rows":[{"keys":["2026-11-18","news\n"]}]}`},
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
		{"automatic empty last page", 200, `{"responseAggregationType":"AUTO","rows":[]}`, ErrorDiagnostic{}, 2},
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
			if extra {
				q.RowLimit = 20000 // Last page can contain at most 10,000 more.
			}
			rows, err := runWebQuery(t, q, func(w http.ResponseWriter, req webRequest) {
				offset := *req.StartRow
				count := req.RowLimit
				if extra {
					switch offset {
					case 0, 20000:
					case 40000:
						if count != 10000 {
							t.Errorf("last page limit %d, want 10000", count)
						}
						count++ // Malformed response exceeds the remaining allowance.
					default:
						t.Errorf("unexpected startRow %d", offset)
						return
					}
				} else if (offset != 0 && offset != 25000) || count != 25000 {
					t.Errorf("unexpected page offset %d, limit %d", offset, count)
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

type webTransport func(*http.Request) (*http.Response, error)

func (f webTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestFinalWebPagesShareDeadline(t *testing.T) {
	for _, tc := range []struct {
		name          string
		first, second time.Duration
		expired       bool
	}{
		{"slow first", 32 * time.Second, 8 * time.Second, false},
		{"slow second", 8 * time.Second, 32 * time.Second, false},
		{"over budget", 20 * time.Second, 26 * time.Second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
				defer cancel()
				calls := 0
				transport := webTransport(func(r *http.Request) (*http.Response, error) {
					defer r.Body.Close()
					calls++
					delay := tc.first
					body := `{"responseAggregationType":"byProperty","rows":[
						{"keys":["2026-11-18","news"],"impressions":3},
						{"keys":["2026-11-18","sports"],"impressions":2}]}`
					if calls == 2 {
						delay = tc.second
						body = `{"responseAggregationType":"byProperty","rows":[{"keys":["2026-11-18","weather"],"impressions":1}]}`
					}
					if calls > 2 {
						t.Fatal("unexpected retry")
					}
					select {
					case <-r.Context().Done():
						return nil, r.Context().Err()
					case <-time.After(delay):
						return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
					}
				})
				service, err := NewOfficialService(ctx, &http.Client{Transport: transport}, "https://example.test")
				if err != nil {
					t.Fatal(err)
				}
				q := webQuery(ScopeOverall, "date", "query")
				q.RowLimit = 2
				rows, err := queryFinalWeb(ctx, service, q)
				if calls != 2 {
					t.Fatalf("got %d page requests, want 2", calls)
				}
				if tc.expired {
					if !errors.Is(err, context.DeadlineExceeded) || rows != nil || *q.Metadata != (SearchAnalyticsMetadata{}) {
						t.Fatalf("partial result after deadline: %d rows, %+v, %v", len(rows), *q.Metadata, err)
					}
				} else if err != nil || len(rows) != 3 || q.Metadata.Truncated || q.Metadata.AggregationType != "byProperty" {
					t.Fatalf("unexpected result: %d rows, %+v, %v", len(rows), *q.Metadata, err)
				}
			})
		})
	}
}
