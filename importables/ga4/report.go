package ga4

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	json "hitkeep/jsonapi"
)

type report struct {
	metric string
	daily  bool
}

type condition struct {
	field string
	value string
}

func (r report) filters(q Query) []condition {
	filters := []condition{{"platform", "web"}, {"streamId", q.StreamID}, {"hostName", q.Host}}
	if r.metric == "eventCount" {
		filters = append(filters, condition{"eventName", "page_view"})
	}
	return filters
}

// Use the same dimensions, metric and exact filters for both RPCs.
func (r report) definition(q Query) map[string]any {
	dimensions := []map[string]string{}
	if r.daily {
		dimensions = append(dimensions, map[string]string{"name": "date"})
	}
	filters := r.filters(q)
	expressions := make([]map[string]any, 0, len(filters))
	for _, f := range filters {
		expressions = append(expressions, map[string]any{
			"filter": map[string]any{
				"fieldName": f.field,
				"stringFilter": map[string]any{
					"matchType":     "EXACT",
					"value":         f.value,
					"caseSensitive": f.field == "eventName",
				},
			},
		})
	}
	return map[string]any{
		"dimensions":      dimensions,
		"metrics":         []map[string]string{{"name": r.metric}},
		"dimensionFilter": map[string]any{"andGroup": map[string]any{"expressions": expressions}},
	}
}

type field struct {
	Name           string   `json:"apiName"`
	BlockedReasons []string `json:"blockedReasons"`
}

func (r report) check(ctx context.Context, client *http.Client, q Query) error {
	var response struct {
		Dimensions []struct {
			Field field  `json:"dimensionMetadata"`
			State string `json:"compatibility"`
		} `json:"dimensionCompatibilities"`
		Metrics []struct {
			Field field  `json:"metricMetadata"`
			State string `json:"compatibility"`
		} `json:"metricCompatibilities"`
	}
	if err := q.post(ctx, client, "checkCompatibility", r.definition(q), &response); err != nil {
		return err
	}
	// The response also describes unrelated fields available for addition.
	// Every field we depend on must appear exactly once as compatible.
	required := make(map[string]bool)
	for _, f := range r.filters(q) {
		required[f.field] = false
	}
	if r.daily {
		required["date"] = false
	}
	for _, d := range response.Dimensions {
		if seen, needed := required[d.Field.Name]; needed {
			if seen || d.State != "COMPATIBLE" {
				return errors.New("incompatible or duplicate dimension")
			}
			required[d.Field.Name] = true
		}
	}
	for _, found := range required {
		if !found {
			return errors.New("unverified dimension")
		}
	}
	found := false
	for _, m := range response.Metrics {
		if m.Field.Name == r.metric {
			// Blocked metrics can still be compatible and return only zeros.
			if len(m.Field.BlockedReasons) > 0 {
				return errors.New("access to the requested metric is blocked")
			}
			if found || m.State != "COMPATIBLE" {
				return errors.New("incompatible or duplicate metric")
			}
			found = true
		}
	}
	if !found {
		return errors.New("unverified metric")
	}
	return nil
}

type header struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type cell struct {
	Value string `json:"value"`
}

type row struct {
	Dimensions []cell `json:"dimensionValues"`
	Metrics    []cell `json:"metricValues"`
}

type quotaStatus struct {
	Remaining int `json:"remaining"`
}

type page struct {
	Dimensions []header `json:"dimensionHeaders"`
	Metrics    []header `json:"metricHeaders"`
	Rows       []row    `json:"rows"`
	Count      int      `json:"rowCount"`
	Metadata   struct {
		Zone         string            `json:"timeZone"`
		Empty        string            `json:"emptyReason"`
		Loss         bool              `json:"dataLossFromOtherRow"`
		Threshold    bool              `json:"subjectToThresholding"`
		Sampling     []json.RawMessage `json:"samplingMetadatas"`
		Truncation   []json.RawMessage `json:"dataTruncationReasons"`
		Restrictions struct {
			Active []json.RawMessage `json:"activeMetricRestrictions"`
		} `json:"schemaRestrictionResponse"`
	} `json:"metadata"`
	Quota map[string]quotaStatus `json:"propertyQuota"`
}

func (p page) validate(r report, zone string) error {
	if len(p.Metrics) != 1 || p.Metrics[0] != (header{r.metric, "TYPE_INTEGER"}) {
		return errors.New("unexpected metric header")
	}
	if r.daily {
		if len(p.Dimensions) != 1 || p.Dimensions[0].Name != "date" {
			return errors.New("expected only the date dimension")
		}
	} else if len(p.Dimensions) != 0 {
		return errors.New("unexpected dimension in period total")
	}
	m := p.Metadata
	switch {
	case m.Zone != zone:
		return errors.New("missing or different GA4 property time zone")
	case m.Empty != "" || p.Count == 0:
		return errors.New("empty report, confirm the source and dates")
	case m.Threshold:
		return errors.New("report subject to thresholding")
	case m.Loss:
		return errors.New("report data loss from the other row")
	case len(m.Sampling) != 0:
		return errors.New("sampled report")
	case len(m.Truncation) != 0:
		return errors.New("truncated report")
	case len(m.Restrictions.Active) != 0:
		return errors.New("restricted metric")
	}
	for _, budget := range []string{
		"tokensPerDay", "tokensPerHour", "tokensPerProjectPerHour",
		"serverErrorsPerProjectPerHour", "concurrentRequests", "potentiallyThresholdedRequestsPerHour",
	} {
		if p.Quota[budget].Remaining <= 0 {
			return errors.New("quota exhausted or unavailable, retry later")
		}
	}
	return nil
}

func (r report) run(ctx context.Context, client *http.Client, q Query, dates []string) ([]int64, error) {
	body := r.definition(q)
	body["dateRanges"] = []map[string]string{{"startDate": q.From, "endDate": q.To}}
	body["returnPropertyQuota"] = true
	body["limit"] = "10000"
	if r.daily {
		body["orderBys"] = []map[string]any{{"dimension": map[string]string{"dimensionName": "date"}}}
	}

	// A dimensionless report has exactly one row. Daily reports may return
	// short pages, but must always advance and cover every requested date.
	maxRows := max(1, len(dates))
	counts := make([]int64, 0, maxRows)
	var missing []string
	nextDate, rowCount := 0, -1
	for {
		body["offset"] = strconv.Itoa(len(counts))
		var p page
		if err := q.post(ctx, client, "runReport", body, &p); err != nil {
			return nil, err
		}
		if err := p.validate(r, q.TimeZone); err != nil {
			return nil, err
		}
		if p.Count < 1 || p.Count > maxRows || (rowCount != -1 && p.Count != rowCount) {
			return nil, errors.New("invalid or changing row count")
		}
		rowCount = p.Count
		if len(p.Rows) == 0 || len(p.Rows) > rowCount-len(counts) {
			return nil, errors.New("stalled or oversized report page")
		}
		for _, row := range p.Rows {
			if len(row.Dimensions) != len(p.Dimensions) || len(row.Metrics) != 1 {
				return nil, errors.New("unexpected row columns")
			}
			if r.daily {
				date := row.Dimensions[0].Value
				for nextDate < len(dates) && dates[nextDate] < date {
					missing = append(missing, dates[nextDate])
					nextDate++
				}
				if nextDate >= len(dates) || dates[nextDate] != date {
					return nil, errors.New("invalid, duplicate or unordered date")
				}
				nextDate++
			}
			raw := row.Metrics[0].Value
			value, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || strings.HasPrefix(raw, "-") || strings.HasPrefix(raw, "+") {
				return nil, errors.New("expected one nonnegative integer")
			}
			counts = append(counts, value)
		}
		if len(counts) == rowCount {
			break
		}
	}
	missing = append(missing, dates[nextDate:]...)
	if len(missing) > 0 {
		return nil, fmt.Errorf("missing GA4 dates %s", strings.Join(missing, ", "))
	}
	return counts, nil
}
