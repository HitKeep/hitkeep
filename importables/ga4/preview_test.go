package ga4

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	json "hitkeep/jsonapi"
)

func week() Query {
	return Query{
		PropertyID: "987654", StreamID: "123456", Host: "example.org",
		From: "2026-04-01", To: "2026-04-07", TimeZone: "UTC",
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func reply(code int, body string) *http.Response {
	return &http.Response{
		StatusCode: code, Header: make(http.Header),
		Body: io.NopCloser(strings.NewReader(body)),
	}
}

type fixture struct {
	Compatibility json.RawMessage `json:"compatibility"`
	Views         page            `json:"views"`
	Events        page            `json:"events"`
	Total         page            `json:"total"`
}

func loadWeek(t *testing.T) fixture {
	t.Helper()
	data, err := os.ReadFile("../../tests/fixtures/imports/ga4/week.json")
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.UnmarshalStrict(data, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func encode(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// Return short pages even though the request permits a larger page. Check
// the exact source filters on every request, including compatibility checks.
func (f fixture) preview(t *testing.T, q Query, pageSize int, change func(int, *page)) (*Result, error) {
	t.Helper()
	var offsets []int
	calls := 0
	result, err := q.Preview(t.Context(), transportFunc(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		calls++
		method := "runReport"
		if calls <= 3 {
			method = "checkCompatibility"
		}
		if req.Method != "POST" || req.URL.String() != "https://analyticsdata.googleapis.com/v1beta/properties/987654:"+method {
			t.Fatalf("unexpected request %s %v", req.Method, req.URL)
		}
		var body map[string]json.RawMessage
		if err := json.UnmarshalRead(req.Body, &body); err != nil {
			t.Fatal(err)
		}
		daily := string(body["dimensions"]) == `[{"name":"date"}]`
		events := string(body["metrics"]) == `[{"name":"eventCount"}]`
		if !daily && string(body["dimensions"]) != "[]" ||
			!events && string(body["metrics"]) != `[{"name":"screenPageViews"}]` {
			t.Fatalf("unexpected fields %s", body)
		}
		wantFilters := []string{
			`{"filter":{"fieldName":"platform","stringFilter":{"caseSensitive":false,"matchType":"EXACT","value":"web"}}}`,
			`{"filter":{"fieldName":"streamId","stringFilter":{"caseSensitive":false,"matchType":"EXACT","value":"123456"}}}`,
			`{"filter":{"fieldName":"hostName","stringFilter":{"caseSensitive":false,"matchType":"EXACT","value":"example.org"}}}`,
		}
		if events {
			wantFilters = append(wantFilters, `{"filter":{"fieldName":"eventName","stringFilter":{"caseSensitive":true,"matchType":"EXACT","value":"page_view"}}}`)
		}
		if string(body["dimensionFilter"]) != `{"andGroup":{"expressions":[`+strings.Join(wantFilters, ",")+`]}}` {
			t.Fatalf("unexpected filters %s", body["dimensionFilter"])
		}
		if calls <= 3 {
			if len(body) != 3 || daily != (calls != 3) || events != (calls == 2) {
				t.Fatalf("incorrect compatibility request %d", calls)
			}
			return reply(200, string(f.Compatibility)), nil
		}

		if string(body["dateRanges"]) != fmt.Sprintf(`[{"endDate":"%s","startDate":"%s"}]`, q.To, q.From) ||
			string(body["returnPropertyQuota"]) != "true" || string(body["limit"]) != `"10000"` {
			t.Fatalf("unexpected report %s", body)
		}
		var offsetText string
		if err := json.Unmarshal(body["offset"], &offsetText); err != nil {
			t.Fatal(err)
		}
		offset, err := strconv.Atoi(offsetText)
		if err != nil {
			t.Fatal(err)
		}
		offsets = append(offsets, offset)
		p := f.Views
		if events {
			p = f.Events
		}
		if !daily {
			if len(body) != 7 || events || offset != 0 {
				t.Fatal("expected dimensionless views total")
			}
			p = f.Total
		} else if len(body) != 8 || string(body["orderBys"]) != `[{"dimension":{"dimensionName":"date"}}]` {
			t.Fatal("expected date ordering")
		}
		p.Rows = p.Rows[offset:min(offset+pageSize, len(p.Rows))]
		if change != nil {
			change(len(offsets), &p)
		}
		return reply(200, encode(t, p)), nil
	}))
	if err == nil {
		want := []int{0, 0, 0}
		if pageSize == 2 {
			want = []int{0, 2, 4, 6, 0, 2, 4, 6, 0}
		}
		if !slices.Equal(offsets, want) {
			t.Fatalf("offsets = %v, want %v", offsets, want)
		}
	}
	return result, err
}

func TestPreview(t *testing.T) {
	for _, size := range []int{2, 7} {
		result, err := loadWeek(t).preview(t, week(), size, nil)
		if err != nil || result.Views() != 28 || result.Days() != 7 {
			t.Fatalf("page size %d, result %v, error %v", size, result, err)
		}
	}
}

func TestPreviewRejectsAmbiguousSourceBeforeNetwork(t *testing.T) {
	for _, change := range []func(*Query){
		func(q *Query) { q.Host = "https://example.org" },
		func(q *Query) { q.Host = "*.example.org" },
		func(q *Query) { q.Host = "example.org,other.example" },
		func(q *Query) { q.Host = "example.org:443" },
		func(q *Query) { q.Host = "Example.org" },
		func(q *Query) { q.Host = "127.0.0.1" },
		func(q *Query) { q.PropertyID = "UA-12345-1" },
		func(q *Query) { q.StreamID = "G-1234" },
		func(q *Query) { q.StreamID = "1,2" },
		func(q *Query) { q.PropertyID = "0" },
		func(q *Query) { q.TimeZone = "Local" },
		func(q *Query) { q.TimeZone = "Not/AZone" },
		func(q *Query) { q.From = "2026-02-29" },
		func(q *Query) { q.To = "2026-05-02" },
		func(q *Query) { q.To = "2026-03-01" },
	} {
		q := week()
		change(&q)
		result, err := q.Preview(t.Context(), transportFunc(func(*http.Request) (*http.Response, error) {
			t.Fatal("unexpected network request")
			return nil, nil
		}))
		if err == nil || result != nil {
			t.Fatalf("accepted invalid query %+v", q)
		}
	}
}

func TestPropertyCalendar(t *testing.T) {
	q := week()
	q.TimeZone = "America/Los_Angeles"
	now := time.Date(2026, 4, 15, 6, 59, 0, 0, time.UTC)
	if q.Validate(now) == nil || q.Validate(now.Add(time.Minute)) != nil {
		t.Fatal("settlement should change at midnight in Los Angeles")
	}

	q.TimeZone = "Europe/Berlin"
	q.From, q.To = "2026-03-26", "2026-04-01"
	f := loadWeek(t)
	for _, report := range []*page{&f.Views, &f.Events, &f.Total} {
		report.Metadata.Zone = q.TimeZone
	}
	for i, date := range []string{"20260326", "20260327", "20260328", "20260329", "20260330", "20260331", "20260401"} {
		f.Views.Rows[i].Dimensions[0].Value = date
		f.Events.Rows[i].Dimensions[0].Value = date
	}
	result, err := f.preview(t, q, 2, nil)
	if err != nil || result.days[3].Date != "2026-03-29" || result.days[6].Date != "2026-04-01" {
		t.Fatalf("DST window = %v, error %v", result, err)
	}
}

func TestInvalidReportNeverReturnsPartialPreview(t *testing.T) {
	for _, tc := range []struct {
		name   string
		page   int
		mutate func(*page)
		want   string
	}{
		{"changed count", 2, func(p *page) { p.Count-- }, "row count"},
		{"stalled", 3, func(p *page) { p.Rows = nil }, "stalled"},
		{"duplicate across pages", 2, func(p *page) { p.Rows[0].Dimensions[0].Value = "20260402" }, "duplicate"},
		{"outside range", 4, func(p *page) { p.Rows[0].Dimensions[0].Value = "20260408" }, "date"},
		{"extra host column", 2, func(p *page) { p.Dimensions = append(p.Dimensions, header{Name: "hostName"}) }, "dimension"},
		{"extra stream value", 2, func(p *page) { p.Rows[0].Dimensions = append(p.Rows[0].Dimensions, cell{"456"}) }, "columns"},
		{"wrong metric", 1, func(p *page) { p.Metrics[0].Name = "sessions" }, "header"},
		{"wrong type", 4, func(p *page) { p.Metrics[0].Type = "TYPE_FLOAT" }, "header"},
		{"negative", 5, func(p *page) { p.Rows[0].Metrics[0].Value = "-1" }, "integer"},
		{"decimal", 6, func(p *page) { p.Rows[0].Metrics[0].Value = "1.0" }, "integer"},
		{"too large", 6, func(p *page) { p.Rows[0].Metrics[0].Value = "9223372036854775808" }, "integer"},
		{"event mismatch", 5, func(p *page) { p.Rows[0].Metrics[0].Value = "2" }, "page_view"},
		{"period mismatch", 9, func(p *page) { p.Rows[0].Metrics[0].Value = "29" }, "period total"},
		{"mixed zones", 8, func(p *page) { p.Metadata.Zone = "Europe/Berlin" }, "time zone"},
		{"unverified zone", 9, func(p *page) { p.Metadata.Zone = "" }, "time zone"},
		{"empty", 3, func(p *page) { p.Metadata.Empty = "private" }, "empty"},
		{"threshold", 8, func(p *page) { p.Metadata.Threshold = true }, "threshold"},
		{"loss", 8, func(p *page) { p.Metadata.Loss = true }, "loss"},
		{"sampled", 8, func(p *page) { p.Metadata.Sampling = []json.RawMessage{json.RawMessage("{}")} }, "sampled"},
		{"truncated", 9, func(p *page) { p.Metadata.Truncation = []json.RawMessage{json.RawMessage("{}")} }, "truncated"},
		{"restricted", 9, func(p *page) { p.Metadata.Restrictions.Active = []json.RawMessage{json.RawMessage("{}")} }, "restricted"},
		{"no quota", 2, func(p *page) { p.Quota = nil }, "quota"},
		{"quota exhausted", 3, func(p *page) { p.Quota["tokensPerProjectPerHour"] = quotaStatus{} }, "quota"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := loadWeek(t).preview(t, week(), 2, func(index int, p *page) {
				if index == tc.page {
					tc.mutate(p)
				}
			})
			if result != nil || err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private") {
				t.Fatalf("result %v, error %v, want %q", result, err, tc.want)
			}
		})
	}
}

func TestMissingDatesAndOverflow(t *testing.T) {
	f := loadWeek(t)
	f.Views.Rows = slices.Delete(f.Views.Rows, 2, 4)
	f.Views.Count -= 2
	if result, err := f.preview(t, week(), 2, nil); result != nil || err == nil || !strings.Contains(err.Error(), "20260403, 20260404") {
		t.Fatalf("missing dates = %v, %v", result, err)
	}
	f = loadWeek(t)
	f.Views.Rows[0].Metrics[0].Value = "9223372036854775807"
	f.Events.Rows[0].Metrics[0].Value = "9223372036854775807"
	if result, err := f.preview(t, week(), 2, nil); result != nil || err == nil || !strings.Contains(err.Error(), "exceed") {
		t.Fatalf("sum overflow = %v, %v", result, err)
	}
}

func TestIncompatibleOrMissingFieldsStopBeforeReports(t *testing.T) {
	for _, change := range []string{"INCOMPATIBLE", "COMPATIBILITY_UNSPECIFIED", ""} {
		f := loadWeek(t)
		f.Compatibility = json.RawMessage(strings.Replace(string(f.Compatibility), "COMPATIBLE", change, 1))
		if result, err := f.preview(t, week(), 2, nil); result != nil || err == nil || !strings.Contains(err.Error(), "compatibility") {
			t.Fatalf("accepted compatibility %q", change)
		}
	}
	for _, name := range []string{"hostName", "eventName", "streamId", "screenPageViews", "eventCount"} {
		f := loadWeek(t)
		f.Compatibility = json.RawMessage(strings.Replace(string(f.Compatibility), name, "unknown", 1))
		if result, err := f.preview(t, week(), 2, nil); result != nil || err == nil || !strings.Contains(err.Error(), "unverified") {
			t.Fatalf("accepted missing field %q", name)
		}
	}
}

func TestBlockedMetricStopsBeforeReports(t *testing.T) {
	f := loadWeek(t)
	body := strings.Replace(string(f.Compatibility), `"eventCount"`, `"eventCount","blockedReasons":["private"]`, 1)
	calls := 0
	result, err := week().Preview(t.Context(), transportFunc(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		calls++
		if !strings.HasSuffix(req.URL.Path, ":checkCompatibility") {
			t.Fatal("issued a report with a blocked metric")
		}
		return reply(200, body), nil
	}))
	if calls != 2 || result != nil || err == nil || !strings.Contains(err.Error(), "blocked") || strings.Contains(err.Error(), "private") {
		t.Fatalf("calls %d, result %v, error %v", calls, result, err)
	}
}

func TestTransportStopsOnErrorsWithoutDisclosure(t *testing.T) {
	for _, code := range []int{0, 200, 307, 400, 401, 403, 429} {
		calls := 0
		result, err := week().Preview(t.Context(), transportFunc(func(req *http.Request) (*http.Response, error) {
			defer req.Body.Close()
			calls++
			if calls > 1 {
				t.Fatal("unexpected retry or redirect")
			}
			if code == 0 {
				return nil, errors.New("private")
			}
			resp := reply(code, `{"error":{"message":"private"}}`)
			resp.Header.Set("Location", "https://example.org/private")
			resp.Header.Set("Retry-After", "3600")
			return resp, nil
		}))
		if calls != 1 || err == nil || result != nil || strings.Contains(err.Error(), "private") {
			t.Fatalf("HTTP %d result %v, error %v", code, result, err)
		}
	}
	f := loadWeek(t)
	calls := 0
	result, err := week().Preview(t.Context(), transportFunc(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		calls++
		switch calls {
		case 1, 2, 3:
			return reply(200, string(f.Compatibility)), nil
		case 4:
			return reply(200, encode(t, f.Views)), nil
		case 5:
			return reply(200, encode(t, f.Events)), nil
		default:
			return reply(200, encode(t, f.Total)+strings.Repeat(" ", maxResponseBytes)), nil
		}
	}))
	if calls != 6 || result != nil || err == nil || !strings.Contains(err.Error(), "oversized") {
		t.Fatalf("expected size failure on the final response, got %v, %v", result, err)
	}
}

func TestRetrySamePageAndRespectCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, lastStatus := range []int{200, 503} {
			start := time.Now()
			calls := 0
			client := &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				defer req.Body.Close()
				body, err := io.ReadAll(req.Body)
				if err != nil || string(body) != `{"offset":"4"}` {
					t.Fatal("changed page on retry")
				}
				calls++
				switch calls {
				case 1:
					resp := reply(429, "private")
					resp.Header.Set("Retry-After", "5")
					return resp, nil
				case 2:
					resp := reply(502, "private")
					resp.Header.Set("Retry-After", time.Now().Add(6*time.Second).UTC().Format(http.TimeFormat))
					return resp, nil
				default:
					return reply(lastStatus, "{}"), nil
				}
			})}
			err := week().post(t.Context(), client, "runReport", map[string]string{"offset": "4"}, &page{})
			if (err == nil) != (lastStatus == 200) || calls != 3 || time.Since(start) != 11*time.Second {
				t.Fatalf("calls %d, elapsed %v, error %v", calls, time.Since(start), err)
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		defer cancel()
		client := &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
			defer req.Body.Close()
			return reply(500, "private"), nil
		})}
		if err := week().post(ctx, client, "runReport", nil, &page{}); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected cancelled retry, got %v", err)
		}
	})
}
