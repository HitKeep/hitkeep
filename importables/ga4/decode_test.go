package ga4

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDecodeSnapshotRequiresExactExport(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("../../tests/fixtures/imports/ga4", ExportName))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 4, 15, 0, 0, 0, 0, time.UTC)
	if err := ValidateSnapshot(data, now); err != nil {
		t.Fatalf("validate local snapshot: %v", err)
	}
	if err := ValidateSnapshot(data, now.Add(-time.Second)); err == nil {
		t.Fatal("accepted unsettled dates locally")
	}
	s, err := DecodeSnapshot(data, "example.org", now)
	if err != nil || s.TotalViews != 28 || len(s.Days) != 7 {
		t.Fatalf("decode example: %+v, %v", s, err)
	}
	if _, err := DecodeSnapshot(data, "www.example.org", now); err == nil {
		t.Fatal("accepted a different host")
	}
	if _, err := DecodeSnapshot(data, "", now); err == nil {
		t.Fatal("accepted replay without a destination host")
	}
	if _, err := DecodeSnapshot(data, "example.org", now.Add(-time.Second)); err == nil {
		t.Fatal("accepted unsettled dates")
	}
	original := string(data)
	mutate := func(from, to string) string {
		t.Helper()
		if !strings.Contains(original, from) {
			t.Fatalf("missing fixture token %q", from)
		}
		return strings.Replace(original, from, to, 1)
	}
	for name, bad := range map[string]string{
		"empty":             "",
		"large":             strings.Repeat(" ", MaxSnapshotBytes) + original,
		"partial":           original[:len(original)-70],
		"missing LF":        strings.TrimSuffix(original, "\n"),
		"trailing":          original + "{}",
		"noncanonical":      " " + original,
		"bad UTF8":          mutate("UTC", "\xff"),
		"schema":            mutate("views.v1", "views.v2"),
		"fingerprint":       mutate(s.SourceSHA256, "short"),
		"placeholder":       mutate(s.SourceSHA256, strings.Repeat("0", 64)),
		"uppercase":         mutate(s.SourceSHA256, strings.ToUpper(s.SourceSHA256)),
		"wrong zone":        mutate("UTC", "Local"),
		"bad zone":          mutate("UTC", "../private"),
		"mixed app":         mutate("web", "app"),
		"wrong metric":      mutate("screenPageViews", "activeUsers"),
		"missing check":     mutate("    \"check\": \"eventCount\",\n", ""),
		"extra report key":  mutate(`"platform": "web"`, `"platform": "web", "token": "private"`),
		"credential":        mutate(`"schema":`, `"private_key": "private", "schema":`),
		"nested identifier": mutate(`"views": 1`, `"views": 1, "user_id": "private"`),
		"duplicate member":  mutate(`"views": 1`, `"views": 1, "views": 1`),
		"duplicate date":    mutate("2026-04-02", "2026-04-01"),
		"gap":               mutate("2026-04-02", "2026-04-08"),
		"range":             mutate("2026-04-07", "2026-04-08"),
		"bad total":         mutate("28,", "27,"),
		"negative":          mutate(`"views": 1`, `"views": -1`),
		"fraction":          mutate(`"views": 1`, `"views": 1.5`),
		"overflow":          mutate(`"views": 1`, `"views": 9223372036854775808`),
		"sum overflow":      mutate(`"views": 1`, `"views": 9223372036854775807`),
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateSnapshot([]byte(bad), now); err == nil || strings.Contains(err.Error(), "private") {
				t.Fatalf("expected sanitized local rejection, got %v", err)
			}
			if _, err := DecodeSnapshot([]byte(bad), "example.org", now); err == nil || strings.Contains(err.Error(), "private") {
				t.Fatalf("expected sanitized rejection, got %v", err)
			}
		})
	}
}

func TestDecodeSnapshotZeroAndMaximum(t *testing.T) {
	q := week()
	q.To = q.From
	for _, n := range []int64{0, math.MaxInt64} {
		r := Result{query: q, days: []Day{{Date: q.From, Views: n}}, total: n}
		data, err := r.snapshot().encode()
		if err != nil {
			t.Fatal(err)
		}
		now := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
		s, err := DecodeSnapshot(data, q.Host, now)
		if err != nil || s.TotalViews != n {
			t.Fatalf("failed to preserve %d views: %v", n, err)
		}
		if n == 0 {
			for _, bad := range []string{
				strings.Replace(string(data), `"views": 0`, `"views": null`, 1),
				strings.Replace(string(data), ",\n      \"views\": 0", "", 1),
				strings.Replace(string(data), "  \"total_views\": 0,\n", "", 1),
			} {
				if _, err := DecodeSnapshot([]byte(bad), q.Host, now); err == nil {
					t.Fatal("accepted an implicit zero")
				}
			}
		}
	}
}
