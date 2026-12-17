package shared

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSharedDownloadSizeLimit(t *testing.T) {
	const limit = 256 << 20
	for _, format := range []string{"tsv", "csv.gz", "ndjson.gz", "parquet-zstd"} {
		w := httptest.NewRecorder()
		if !AllowSharedExportSize(w, format, limit) || AllowSharedExportSize(w, format, limit+1) || w.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("unexpected size policy for %s", format)
		}
	}
}

func TestHitExportQuery(t *testing.T) {
	for _, query := range []string{"format=xml", "format=csv&format=json", "format=", "from=bad", "to=", "from=2030-01-01T00:00:00Z&to=2025-01-01T00:00:00Z", "sort=wrong", "order=wrong", "filters=path", "q=%zz"} {
		w := httptest.NewRecorder()
		if q, _, _ := HitExportQuery(w, httptest.NewRequest(http.MethodGet, "/export?"+query, nil)); q != nil || w.Code != 400 {
			t.Errorf("accepted %s", query)
		}
	}
	w := httptest.NewRecorder()
	q, _, _ := HitExportQuery(w, httptest.NewRequest(http.MethodGet, "/export?filter=country:US&filter=path:/", nil))
	if q.Get("format") != "csv" || len(q["filter"]) != 2 {
		t.Fatalf("unexpected defaults: %v", q)
	}
}

func TestStreamCSVFailure(t *testing.T) {
	for _, format := range []string{"csv", "csv.gz", "tsv"} {
		t.Run(format, func(t *testing.T) {
			failure := errors.New("private details")
			w := httptest.NewRecorder()
			err := StreamCSV(w, "export", format, func(io.Writer) error { return failure })
			if err != failure || w.Code != 500 || w.Header().Get("Content-Disposition") != "" || w.Body.String() != "Failed to export records\n" {
				t.Fatalf("early error: %v, %d %s", err, w.Code, w.Body)
			}
			defer func() {
				if recover() != http.ErrAbortHandler {
					t.Error("partial file was not aborted")
				}
			}()
			_ = StreamCSV(httptest.NewRecorder(), "export", format, func(dst io.Writer) error {
				_, _ = io.WriteString(dst, "row")
				return failure
			})
		})
	}
}
