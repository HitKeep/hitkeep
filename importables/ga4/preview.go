// Package ga4 reconciles a small window of Google Analytics web views.
// Offline snapshot decoding does not run the report client.
package ga4

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Query names one web stream and inclusive calendar dates in the property zone.
type Query struct {
	PropertyID string
	StreamID   string
	Host       string
	TimeZone   string
	From       string
	To         string
}

var (
	numericID = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)
	hostLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	zoneName  = regexp.MustCompile(`^[A-Za-z0-9_+-]+(/[A-Za-z0-9_+-]+)*$`)
)

func validHost(host string) bool {
	if len(host) > 253 || !strings.Contains(host, ".") {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if !hostLabel.MatchString(label) {
			return false
		}
	}
	_, suffix, _ := strings.CutLast(host, ".")
	return strings.Trim(suffix, "0123456789") != ""
}

// Validate runs before authorization, so invalid requests consume no quota.
func (q Query) Validate(now time.Time) error {
	if !numericID.MatchString(q.PropertyID) || !numericID.MatchString(q.StreamID) {
		return errors.New("provide a numeric GA4 property ID and numeric web stream ID")
	}
	return q.validateWindow(now)
}

func (q Query) validateWindow(now time.Time) error {
	if !validHost(q.Host) {
		return errors.New("provide one exact lowercase hostname without a scheme, port or path")
	}
	if len(q.TimeZone) > 100 || q.TimeZone == "Local" || !zoneName.MatchString(q.TimeZone) {
		return errors.New("provide the GA4 property IANA time zone")
	}
	zone, err := time.LoadLocation(q.TimeZone)
	if err != nil {
		return errors.New("unknown GA4 property time zone")
	}

	// Count civil dates, never elapsed hours across a DST transition.
	first, err := time.Parse(time.DateOnly, q.From)
	if err != nil || first.Year() == 0 {
		return errors.New("provide the first GA4 date as YYYY-MM-DD")
	}
	last, err := time.Parse(time.DateOnly, q.To)
	if err != nil || last.Before(first) || last.After(first.AddDate(0, 0, 30)) {
		return errors.New("provide a final GA4 date as YYYY-MM-DD for 1 to 31 inclusive days")
	}
	today, _ := time.Parse(time.DateOnly, now.In(zone).Format(time.DateOnly))
	if last.After(today.AddDate(0, 0, -8)) {
		return errors.New("choose a GA4 range ending at least eight days ago in the property time zone")
	}
	return nil
}

// Result contains only reconciled daily counts in the original property zone.
type Result struct {
	query Query
	days  []Day
	total int64
}

// Day is a count of web views on one property-local calendar date.
type Day struct {
	Date  string `json:"date"`
	Views int64  `json:"views"`
}

func (r *Result) Days() int    { return len(r.days) }
func (r *Result) Views() int64 { return r.total }

// Preview issues only Data API reads using a locally authorized transport.
func (q Query) Preview(ctx context.Context, transport http.RoundTripper) (*Result, error) {
	if err := q.Validate(time.Now()); err != nil {
		return nil, err
	}
	if transport == nil {
		return nil, errors.New("GA4 requires a read-only transport")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	client := &http.Client{
		Transport: transport,
		Timeout:   20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	first, _ := time.Parse(time.DateOnly, q.From)
	var dates []string
	for date := first; date.Format(time.DateOnly) <= q.To; date = date.AddDate(0, 0, 1) {
		dates = append(dates, date.Format("20060102"))
	}

	views := report{metric: "screenPageViews", daily: true}
	events := report{metric: "eventCount", daily: true}
	period := report{metric: "screenPageViews"}
	for _, r := range []report{views, events, period} {
		if err := r.check(ctx, client, q); err != nil {
			return nil, fmt.Errorf("GA4 compatibility: %w", err)
		}
	}
	counts, err := views.run(ctx, client, q, dates)
	if err != nil {
		return nil, fmt.Errorf("GA4 daily views: %w", err)
	}
	check, err := events.run(ctx, client, q, dates)
	if err != nil {
		return nil, fmt.Errorf("GA4 daily page_view events: %w", err)
	}
	if !slices.Equal(counts, check) {
		return nil, errors.New("GA4 daily views disagree with page_view events")
	}
	result := &Result{query: q, days: make([]Day, len(dates))}
	for i, n := range counts {
		if n > math.MaxInt64-result.total {
			return nil, errors.New("GA4 views exceed the supported total")
		}
		result.days[i] = Day{Date: first.AddDate(0, 0, i).Format(time.DateOnly), Views: n}
		result.total += n
	}
	total, err := period.run(ctx, client, q, nil)
	if err != nil {
		return nil, fmt.Errorf("GA4 period views: %w", err)
	}
	if total[0] != result.total {
		return nil, errors.New("GA4 daily views disagree with the period total")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return result, nil
}
