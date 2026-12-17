package shared

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"hitkeep/exportfmt"
)

// ExportQuery rejects malformed or unsupported inputs instead of silently
// producing a different file. Only omitted formats use the endpoint default.
func ExportQuery(w http.ResponseWriter, r *http.Request, fallback string, allowed ...string) url.Values {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		http.Error(w, "Invalid export query", http.StatusBadRequest)
		return nil
	}
	for key, values := range q {
		if key != "format" && !slices.Contains(allowed, key) {
			http.Error(w, "Unsupported export parameter", http.StatusBadRequest)
			return nil
		}
		if len(values) != 1 && key != "filter" && key != "goal_id" && key != "funnel_id" {
			http.Error(w, "Repeated export parameter", http.StatusBadRequest)
			return nil
		}
		if key == "from" || key == "to" {
			if _, err := time.Parse(time.RFC3339, q.Get(key)); err != nil {
				http.Error(w, "Expected an RFC3339 timestamp for "+key, http.StatusBadRequest)
				return nil
			}
		}
	}
	if q.Has("format") && !exportfmt.IsSupported(q.Get("format")) {
		http.Error(w, "Unsupported export format", http.StatusBadRequest)
		return nil
	}
	q.Set("format", exportfmt.Normalize(q.Get("format"), fallback))
	return q
}

// HitExportQuery keeps shared and signed-in downloads on identical defaults.
func HitExportQuery(w http.ResponseWriter, r *http.Request) (url.Values, time.Time, time.Time) {
	q := ExportQuery(w, r, exportfmt.FormatCSV, "from", "to", "sort", "order", "q", "filter", "filter_type", "filter_value", "goal_id", "funnel_id")
	if q == nil {
		return nil, time.Time{}, time.Time{}
	}
	end := time.Now().UTC()
	start := end.Add(-24 * time.Hour)
	if q.Has("from") {
		start, _ = time.Parse(time.RFC3339, q.Get("from"))
	}
	if q.Has("to") {
		end, _ = time.Parse(time.RFC3339, q.Get("to"))
	}
	if end.Before(start) || (q.Has("sort") && !slices.Contains([]string{"timestamp", "path", "referrer", "device"}, q.Get("sort"))) ||
		(q.Has("order") && !slices.Contains([]string{"asc", "desc"}, strings.ToLower(q.Get("order")))) {
		http.Error(w, "Invalid hit export dates or ordering", http.StatusBadRequest)
		return nil, time.Time{}, time.Time{}
	}
	return q, start, end
}

type exportWriter struct {
	dst     io.Writer
	started bool
}

func (w *exportWriter) Write(p []byte) (int, error) {
	w.started = true
	return w.dst.Write(p)
}

// StreamCSV sends a file, including gzip files, without HTTP content encoding.
// Once bytes are on the wire, abort the response so a partial file cannot
// appear to be a successful download.
func StreamCSV(w http.ResponseWriter, name, format string, write func(io.Writer) error) error {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Disposition", "attachment; filename="+name)
	w.Header().Set("Content-Type", exportfmt.ContentType(format))
	out := &exportWriter{dst: w}
	var err error
	if format == exportfmt.FormatCSVGzip {
		compressed := gzip.NewWriter(out)
		if err = write(compressed); err == nil {
			err = compressed.Close()
		}
	} else {
		err = write(out)
	}
	if err != nil {
		if out.started {
			panic(http.ErrAbortHandler)
		}
		w.Header().Del("Content-Disposition")
		http.Error(w, "Failed to export records", http.StatusInternalServerError)
	}
	return err
}

// Keep legacy links working while bounding new shared attachment formats.
func AllowSharedExportSize(w http.ResponseWriter, format string, size int64) bool {
	const maxBytes = 256 << 20
	switch format {
	case exportfmt.FormatTSV, exportfmt.FormatCSVGzip, exportfmt.FormatNDJSONGzip, exportfmt.FormatParquetZstd:
		if size > maxBytes {
			http.Error(w, "Shared export exceeds 256 MiB", http.StatusRequestEntityTooLarge)
			return false
		}
	}
	return true
}

func CleanupTempExportFile(filename, prefix string) {
	if cleaned, ok := cleanTempExportPath(filename, prefix); ok {
		//nolint:gosec // Path is constrained to an app-owned temporary export.
		_ = os.Remove(cleaned)
	}
}

// ServeSiteExport rechecks current site access before handing over a completed
// file and releases the private attachment on success or denial.
func (c *Context) ServeSiteExport(w http.ResponseWriter, r *http.Request, filename, downloadName, format, prefix string) {
	defer CleanupTempExportFile(filename, prefix)
	c.RecheckSiteView(func(w http.ResponseWriter, r *http.Request) {
		ServeTempExportFile(w, r, filename, downloadName, exportfmt.ContentType(format), prefix)
	})(w, r)
}

// ServeTempExportFile serves an app-created export under os.TempDir.
func ServeTempExportFile(w http.ResponseWriter, r *http.Request, filename, downloadName, contentType, cleanupPrefix string) bool {
	return serveTempExportFile(w, r, filename, downloadName, contentType, cleanupPrefix, "")
}

func ServeSharedTempExportFile(w http.ResponseWriter, r *http.Request, filename, downloadName, format, cleanupPrefix string) bool {
	return serveTempExportFile(w, r, filename, downloadName, exportfmt.ContentType(format), cleanupPrefix, format)
}

func serveTempExportFile(w http.ResponseWriter, r *http.Request, filename, downloadName, contentType, cleanupPrefix, sharedFormat string) bool {
	cleaned, ok := cleanTempExportPath(filename, cleanupPrefix)
	if !ok {
		http.Error(w, "Failed to export file", http.StatusInternalServerError)
		return false
	}

	file, err := os.Open(cleaned) //nolint:gosec // cleaned path is constrained to an app-owned temp export with the expected prefix.
	if err != nil {
		LoggerFromContext(r.Context()).Error("Failed to open export file", "error", err, "filename", filepath.Base(cleaned))
		http.Error(w, "Failed to export file", http.StatusInternalServerError)
		return false
	}
	defer func() {
		if err := file.Close(); err != nil {
			LoggerFromContext(r.Context()).Warn("Failed to close export file", "error", err, "filename", filepath.Base(cleaned))
		}
	}()

	info, err := file.Stat()
	if err != nil {
		LoggerFromContext(r.Context()).Error("Failed to stat export file", "error", err, "filename", filepath.Base(cleaned))
		http.Error(w, "Failed to export file", http.StatusInternalServerError)
		return false
	}

	w.Header().Set("Cache-Control", "private, no-store")
	if sharedFormat != "" && !AllowSharedExportSize(w, sharedFormat, info.Size()) {
		return false
	}
	w.Header().Set("Content-Disposition", "attachment; filename="+downloadName)
	w.Header().Set("Content-Type", contentType)
	http.ServeContent(w, r, downloadName, info.ModTime(), file)
	return true
}

func cleanTempExportPath(filename, cleanupPrefix string) (string, bool) {
	if filename == "" || cleanupPrefix == "" {
		return "", false
	}

	cleaned := filepath.Clean(filename)
	base := filepath.Base(cleaned)
	if !strings.HasPrefix(base, cleanupPrefix) {
		return "", false
	}

	tempDir := filepath.Clean(os.TempDir())
	rel, err := filepath.Rel(tempDir, cleaned)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return "", false
	}

	return cleaned, true
}
