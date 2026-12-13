package searchconsole

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	searchconsoleapi "google.golang.org/api/searchconsole/v1"
)

const (
	// These select a performance report within Web. OAuth remains read-only.
	ScopeOverall      = "overall"
	ScopeGenerativeAI = "generativeAi"

	// DailyRowLimit is Google's top-row ceiling per property and search type.
	DailyRowLimit = 50000
)

type SearchAnalyticsMetadata struct {
	// AggregationType is byProperty or byPage, or empty if no rows and
	// Google didn't resolve the aggregation.
	AggregationType string
	// Truncated signals possible loss at Google's daily row limit.
	Truncated bool
}

// The SDK serializes the discovery enums verbatim. Keep the allowed ordered
// dimensions explicit, especially SEARCH_APPEARANCE which must stand alone.
func finalWebDimensions(q SearchAnalyticsQuery) []string {
	switch {
	case slices.Equal(q.Dimensions, []string{"date"}):
		return []string{"DATE"}
	case slices.Equal(q.Dimensions, []string{"date", "page"}):
		return []string{"DATE", "PAGE"}
	case slices.Equal(q.Dimensions, []string{"date", "country", "device"}):
		return []string{"DATE", "COUNTRY", "DEVICE"}
	case q.Scope != ScopeOverall:
		return nil
	case slices.Equal(q.Dimensions, []string{"date", "query"}):
		return []string{"DATE", "QUERY"}
	case slices.Equal(q.Dimensions, []string{"date", "country"}):
		return []string{"DATE", "COUNTRY"}
	case slices.Equal(q.Dimensions, []string{"date", "device"}):
		return []string{"DATE", "DEVICE"}
	case slices.Equal(q.Dimensions, []string{"searchAppearance"}):
		return []string{"SEARCH_APPEARANCE"}
	case slices.Equal(q.Dimensions, []string{"date", "query", "page", "country", "device"}):
		return []string{"DATE", "QUERY", "PAGE", "COUNTRY", "DEVICE"}
	default:
		return nil
	}
}

// Dates are Pacific calendar labels represented at UTC midnight. Only a
// date-only probe can span days without obscuring per-day coverage and limits.
func finalWebRequest(q SearchAnalyticsQuery) (*searchconsoleapi.SearchAnalyticsQueryRequest, string) {
	site := strings.TrimSpace(q.SiteURL)
	if site == "" || isCreatorProfile(site) || (q.DataState != "" && q.DataState != DataStateFinal) {
		return nil, ""
	}
	if !validDay(q.StartDate) || !validDay(q.EndDate) || q.EndDate.Before(q.StartDate) {
		return nil, ""
	}
	dimensions := finalWebDimensions(q)
	if len(dimensions) == 0 || (!q.StartDate.Equal(q.EndDate) && !slices.Equal(dimensions, []string{"DATE"})) {
		return nil, ""
	}
	request := &searchconsoleapi.SearchAnalyticsQueryRequest{
		StartDate:       searchConsoleDateString(q.StartDate),
		EndDate:         searchConsoleDateString(q.EndDate),
		Dimensions:      dimensions,
		Type:            "WEB",
		DataState:       "FINAL",
		AggregationType: "BY_PROPERTY",
		RowLimit:        q.RowLimit,
		ForceSendFields: []string{"StartRow"},
	}
	switch q.Scope {
	case ScopeOverall:
		request.Scope = "OVERALL"
	case ScopeGenerativeAI:
		if request.StartDate < "2026-05-18" {
			return nil, ""
		}
		request.Scope = "GENERATIVE_AI"
	default:
		return nil, ""
	}
	if request.RowLimit == 0 {
		request.RowLimit = 25000
	}
	if request.RowLimit < 1 || request.RowLimit > 25000 {
		return nil, ""
	}
	expected := "byProperty"
	if slices.Contains(dimensions, "PAGE") || dimensions[0] == "SEARCH_APPEARANCE" {
		request.AggregationType = "AUTO"
		expected = "byPage"
	}
	switch q.AggregationType {
	case "":
	case "auto":
		request.AggregationType = "AUTO"
	case "byProperty":
		if expected != "byProperty" {
			return nil, ""
		}
	default:
		return nil, ""
	}
	return request, expected
}

func validDay(day time.Time) bool {
	year := day.UTC().Year()
	return !day.IsZero() && year > 0 && year <= 9999 && day.Equal(day.Truncate(24*time.Hour))
}

func queryFinalWeb(ctx context.Context, service *searchconsoleapi.Service, q SearchAnalyticsQuery) ([]SearchAnalyticsRow, error) {
	request, expected := finalWebRequest(q)
	if request == nil {
		return nil, ClassifiedError(CategoryInvalidReportRequest, nil)
	}
	var rows []SearchAnalyticsRow
	var metadata SearchAnalyticsMetadata
	seen := make(map[webRowKey]struct{})
	singleDay := request.StartDate == request.EndDate
	for range maxSearchAnalyticsPages {
		request.StartRow = int64(len(rows))
		if singleDay {
			request.RowLimit = min(request.RowLimit, DailyRowLimit-request.StartRow)
		}
		response, err := service.Searchanalytics.Query(strings.TrimSpace(q.SiteURL), request).Context(ctx).Do()
		if err != nil {
			return nil, ClassifiedError(ClassifyError(err), err)
		}
		aggregation, ok := finalPageAggregation(response, request.AggregationType, expected)
		if !ok || int64(len(response.Rows)) > request.RowLimit || len(rows)+len(response.Rows) > DailyRowLimit {
			return nil, ClassifiedError(CategoryGoogleUnavailable, nil)
		}
		if aggregation != "" {
			metadata.AggregationType = aggregation
		}
		for _, source := range response.Rows {
			row, key, ok := finalWebRow(source, q, aggregation)
			if _, duplicate := seen[key]; !ok || duplicate {
				return nil, ClassifiedError(CategoryGoogleUnavailable, nil)
			}
			seen[key] = struct{}{}
			rows = append(rows, row)
		}
		if err := ctx.Err(); err != nil {
			return nil, ClassifiedError(CategoryUnknown, err)
		}
		// Google exposes at most 50,000 rows per property, day and type.
		// A probe beyond that ceiling cannot establish completeness.
		metadata.Truncated = singleDay && len(rows) == DailyRowLimit
		if metadata.Truncated || int64(len(response.Rows)) < request.RowLimit {
			if q.Metadata != nil {
				*q.Metadata = metadata
			}
			return rows, nil
		}
	}
	return nil, ClassifiedError(CategoryGoogleUnavailable, nil)
}

func finalPageAggregation(response *searchconsoleapi.SearchAnalyticsQueryResponse, requested, expected string) (string, bool) {
	if response == nil || response.HTTPStatusCode != http.StatusOK {
		return "", false
	}
	if m := response.Metadata; m != nil && (m.FirstIncompleteDate != "" || m.FirstIncompleteHour != "") {
		return "", false
	}
	switch response.ResponseAggregationType {
	case "BY_PAGE", "byPage":
		return "byPage", expected == "byPage"
	case "BY_PROPERTY", "byProperty":
		return "byProperty", expected == "byProperty"
	case "AUTO", "auto":
		// An empty page has no metrics to aggregate. Keep any concrete
		// aggregation from earlier pages and never infer one from AUTO.
		return "", requested == "AUTO" && len(response.Rows) == 0
	case "":
		return "", len(response.Rows) == 0
	default:
		return "", false
	}
}

func validCount(value float64) bool {
	// Leave no ambiguity when converting the SDK's doubles to Go integers.
	return value >= 0 && value < 1<<53 && value <= math.MaxInt && value == math.Trunc(value)
}

// The widest dataset is date, query, page, country and device. Compare the
// normalized tuple across all pages, independent of metrics or row order.
type webRowKey [5]string

func finalWebRow(source *searchconsoleapi.ApiDataRow, q SearchAnalyticsQuery, aggregation string) (SearchAnalyticsRow, webRowKey, bool) {
	var row SearchAnalyticsRow
	var key webRowKey
	if source == nil || len(source.Keys) != len(q.Dimensions) || len(source.Keys) > len(key) {
		return row, key, false
	}
	if !validCount(source.Clicks) || !validCount(source.Impressions) {
		return row, key, false
	}
	if source.Ctr < 0 || math.IsNaN(source.Ctr) || math.IsInf(source.Ctr, 0) {
		return row, key, false
	}
	row.Clicks = int(source.Clicks)
	row.Impressions = int(source.Impressions)
	row.CTR = source.Ctr
	row.DataState = DataStateFinal
	row.AggregationType = aggregation
	if q.Scope == ScopeOverall && source.Position != 0 {
		// The SDK decodes an omitted position as zero. Ranks start at one.
		if source.Position < 1 || math.IsNaN(source.Position) || math.IsInf(source.Position, 0) {
			return row, key, false
		}
		row.Position = source.Position
		row.PositionAvailable = true
	}
	for i, dimension := range q.Dimensions {
		value := strings.TrimSpace(source.Keys[i])
		if value == "" {
			return row, key, false
		}
		switch dimension {
		case "date":
			date, err := time.Parse(time.DateOnly, value)
			if err != nil || date.Before(q.StartDate) || date.After(q.EndDate) {
				return row, key, false
			}
			row.Date = date
		case "query":
			// Whitespace distinguishes exact query filters and duplicate keys.
			value = source.Keys[i]
			if !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl) {
				return row, key, false
			}
			row.Query = value
		case "page":
			u, err := url.Parse(value)
			if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
				return row, key, false
			}
			row.Page = value
		case "country":
			value = strings.ToUpper(value)
			if len(value) != 3 || strings.Trim(value, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
				return row, key, false
			}
			row.Country = value
		case "device":
			value = strings.ToUpper(value)
			if value != "DESKTOP" && value != "MOBILE" && value != "TABLET" {
				return row, key, false
			}
			row.Device = value
		case "searchAppearance":
			row.Appearance = value
			row.Date = q.StartDate.UTC()
		default:
			return row, key, false
		}
		key[i] = value
	}
	return row, key, true
}
