package database

import (
	"bytes"
	"compress/gzip"
	"encoding/csv"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/exportfmt"
	json "hitkeep/jsonapi"
)

func TestExportFilesProtectSpreadsheetsAndPreserveMachineData(t *testing.T) {
	ctx := t.Context()
	store := newSharedTestFixtureStore(t)
	const input = " \t＝SUM(\"東京\",\n2)"
	for _, format := range exportfmt.SupportedFormats() {
		t.Run(format, func(t *testing.T) {
			const query = `SELECT ?::VARCHAR AS label, NULL::VARCHAR AS missing, -2::INTEGER AS amount, 0 AS clicks`
			file, err := store.exportQueryToTempFile(ctx, "hitkeep_test_", query, []any{input}, format)
			if err != nil {
				t.Fatal(err)
			}
			defer os.Remove(file)
			info, err := os.Stat(file)
			if err != nil || !strings.HasSuffix(file, exportfmt.Suffix(format)) || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
				t.Fatalf("invalid attachment: %v, %v", info, err)
			}
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasSuffix(format, ".gz") {
				reader, err := gzip.NewReader(bytes.NewReader(raw))
				if err != nil {
					t.Fatal(err)
				}
				defer reader.Close()
				raw, err = io.ReadAll(reader)
				if err != nil {
					t.Fatal(err)
				}
			}
			switch format {
			case "csv", "csv.gz", "tsv":
				reader := csv.NewReader(bytes.NewReader(raw))
				if format == "tsv" {
					reader.Comma = '\t'
				}
				rows, err := reader.ReadAll()
				if err != nil || len(rows) != 2 || rows[1][0] != "'"+input || rows[1][1] != "" || rows[1][2] != "-2" || rows[1][3] != "0" {
					t.Fatalf("unexpected spreadsheet values: %q (%v)", rows, err)
				}
			case "ndjson", "ndjson.gz", "json":
				if format != "json" {
					raw = append(append([]byte{'['}, raw...), ']')
				}
				var rows []map[string]any
				if err := json.Unmarshal(raw, &rows); err != nil || len(rows) != 1 || rows[0]["label"] != input || rows[0]["missing"] != nil || rows[0]["clicks"] != 0.0 {
					t.Fatalf("unexpected JSON values: %v (%v)", rows, err)
				}
			case "xlsx":
				var label string
				err := store.DB().QueryRowContext(ctx, "SELECT label FROM read_xlsx(?, header=true, all_varchar=true)", file).Scan(&label)
				if err != nil || label != "'"+input {
					t.Fatalf("unexpected XLSX cell %q (%v)", label, err)
				}
			case "parquet", "parquet-zstd":
				want := "SNAPPY"
				if format == "parquet-zstd" {
					want = "ZSTD"
				}
				var ok bool
				err := store.DB().QueryRowContext(ctx, `
					SELECT label = ? AND missing IS NULL AND amount = -2 AND clicks = 0
						AND (SELECT bool_and(compression = ?) FROM parquet_metadata(?))
					FROM read_parquet(?)`, input, want, file, file).Scan(&ok)
				if err != nil || !ok {
					t.Fatalf("expected original values and %s: %v", want, err)
				}
			}
		})
	}
}

func TestExportHitsCSVProtectsTextAndPreservesFilters(t *testing.T) {
	ctx := t.Context()
	store := newSharedTestFixtureStore(t)
	now := time.Now().UTC()
	user, err := store.CreateUser(ctx, "stream@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, user, "stream.example.test")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/included", "/excluded"} {
		if err := store.CreateHit(ctx, &api.Hit{SiteID: site.ID, PageID: uuid.New(), SessionID: uuid.New(), Timestamp: now, Path: path, UserAgent: new("@formula")}); err != nil {
			t.Fatal(err)
		}
	}
	var dst bytes.Buffer
	params := api.HitQueryParams{SiteID: site.ID, Start: now.Add(-time.Hour), End: now.Add(time.Hour), Query: "included"}
	if err := store.ExportHitsCSV(ctx, params, &dst); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(dst.String(), "'@formula") || strings.Contains(dst.String(), "/excluded") {
		t.Fatal("wrong spreadsheet handling or filters")
	}
}

func TestEmptyGzipExports(t *testing.T) {
	store := newSharedTestFixtureStore(t)
	for format, want := range map[string]string{"csv.gz": "label\n", "ndjson.gz": ""} {
		t.Run(format, func(t *testing.T) {
			file, err := store.exportQueryToTempFile(t.Context(), "hitkeep_test_", "SELECT 1 AS label WHERE FALSE", nil, format)
			if err != nil {
				t.Fatal(err)
			}
			defer os.Remove(file)
			stream, err := os.Open(file)
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Close()
			reader, err := gzip.NewReader(stream)
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			raw, err := io.ReadAll(reader)
			if err != nil || string(raw) != want {
				t.Fatalf("unexpected empty export: %q, %v", raw, err)
			}
		})
	}
}
