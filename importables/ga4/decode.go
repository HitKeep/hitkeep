package ga4

import (
	"bytes"
	"errors"
	"maps"
	"math"
	"regexp"
	"strings"
	"time"

	json "hitkeep/jsonapi"
)

var fingerprint = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ValidateSnapshot checks a local export before any upload. Only the server
// knows the destination host and must use DecodeSnapshot for replay.
func ValidateSnapshot(data []byte, now time.Time) error {
	_, err := decodeSnapshot(data, now)
	return err
}

// DecodeSnapshot requires a canonical export for the exact destination host.
func DecodeSnapshot(data []byte, siteDomain string, now time.Time) (*Snapshot, error) {
	s, err := decodeSnapshot(data, now)
	if err != nil {
		return nil, err
	}
	if s.Host != siteDomain {
		return nil, errors.New("GA4 host must match the destination site")
	}
	return s, nil
}

// The export omits property and stream IDs, so the digest cannot authenticate
// the source or prove that the uploader ran the reports.
func decodeSnapshot(data []byte, now time.Time) (*Snapshot, error) {
	var s Snapshot
	if len(data) > MaxSnapshotBytes || json.UnmarshalStrict(data, &s) != nil ||
		s.Schema != snapshotSchema || !maps.Equal(s.Report, reportDefinition()) {
		return nil, errors.New("expected a GA4 web views v1 snapshot")
	}
	if !fingerprint.MatchString(s.SourceSHA256) || strings.Trim(s.SourceSHA256, "0") == "" {
		return nil, errors.New("invalid GA4 source fingerprint")
	}
	q := Query{Host: s.Host, TimeZone: s.TimeZone, From: s.From, To: s.To}
	if err := q.validateWindow(now); err != nil {
		return nil, err
	}
	date, _ := time.Parse(time.DateOnly, s.From)
	var total int64
	for _, d := range s.Days {
		if d.Date != date.Format(time.DateOnly) || d.Date > s.To {
			return nil, errors.New("expected consecutive GA4 dates in the selected range")
		}
		if d.Views < 0 || d.Views > math.MaxInt64-total {
			return nil, errors.New("invalid GA4 view count")
		}
		total += d.Views
		date = date.AddDate(0, 0, 1)
	}
	if len(s.Days) == 0 || s.Days[len(s.Days)-1].Date != s.To || total != s.TotalViews {
		return nil, errors.New("GA4 days do not reconcile with the period")
	}
	// Require explicit zeroes as well as every other field. This also rejects
	// null, alternate encodings and trailing bytes, including a missing LF.
	canonical, err := s.encode()
	if err != nil || !bytes.Equal(data, canonical) {
		return nil, errors.New("upload the unmodified GA4 preview export")
	}
	return &s, nil
}
