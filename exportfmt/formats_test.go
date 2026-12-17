package exportfmt

import "testing"

func TestNormalize(t *testing.T) {
	tests := []struct {
		name     string
		format   string
		fallback string
		want     string
	}{
		{name: "supported lowercase", format: "json", fallback: FormatXLSX, want: FormatJSON},
		{name: "supported uppercase", format: "NDJSON", fallback: FormatXLSX, want: FormatNDJSON},
		{name: "unknown uses fallback", format: "xml", fallback: FormatCSV, want: FormatCSV},
		{name: "bad fallback uses xlsx", format: "xml", fallback: "bad", want: FormatXLSX},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Normalize(tc.format, tc.fallback); got != tc.want {
				t.Fatalf("expected normalized format %q, got %q", tc.want, got)
			}
		})
	}
}

func TestDuckDBCopyOptions(t *testing.T) {
	tests := []struct {
		format string
		want   string
	}{
		{format: FormatCSV, want: "CSV, HEADER"},
		{format: FormatXLSX, want: "XLSX, HEADER true"},
		{format: FormatParquet, want: "PARQUET, COMPRESSION 'SNAPPY'"},
		{format: FormatJSON, want: "JSON, ARRAY true"},
		{format: FormatNDJSON, want: "JSON"},
	}

	for _, tc := range tests {
		if got := DuckDBCopyOptions(tc.format); got != tc.want {
			t.Fatalf("expected copy option %q for format %q, got %q", tc.want, tc.format, got)
		}
	}
}

func TestContentTypeForFilename(t *testing.T) {
	tests := []struct {
		filename string
		want     string
	}{
		{filename: "report.xlsx", want: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"},
		{filename: "report.csv", want: "text/csv; charset=utf-8"},
		{filename: "report.parquet", want: "application/octet-stream"},
		{filename: "report.json", want: "application/json; charset=utf-8"},
		{filename: "report.ndjson", want: "application/x-ndjson; charset=utf-8"},
		{filename: "report.bin", want: "application/octet-stream"},
	}

	for _, tc := range tests {
		if got := ContentTypeForFilename(tc.filename); got != tc.want {
			t.Fatalf("expected content type %q for file %q, got %q", tc.want, tc.filename, got)
		}
	}
}

func TestSuffixAndMediaType(t *testing.T) {
	for _, tc := range []struct{ format, suffix, mime string }{
		{"tsv", ".tsv", "text/tab-separated-values; charset=utf-8"},
		{"csv.gz", ".csv.gz", "application/gzip"},
		{"ndjson.gz", ".ndjson.gz", "application/gzip"},
		{"parquet-zstd", ".parquet", "application/octet-stream"},
	} {
		if Suffix(tc.format) != tc.suffix || ContentType(tc.format) != tc.mime || ContentTypeForFilename("report"+tc.suffix) != tc.mime {
			t.Errorf("invalid attachment mapping for %s", tc.format)
		}
	}
	for _, value := range []string{"duckdb", "hitkeep.zip", "csv.gz.zip", "../../csv"} {
		if IsSupported(value) || Suffix(value) != "" {
			t.Errorf("accepted unsupported format %q", value)
		}
	}
}

func TestSpreadsheetText(t *testing.T) {
	for _, text := range []string{"=1", "  -2", "\t@sum", "＋3", "\r4", "\n5", "\uFEFF＝6"} {
		if SpreadsheetText(text) != "'"+text {
			t.Errorf("unprotected text %q", text)
		}
	}
	for _, text := range []string{"", "café", "/a?b=c", "東京", "0", "O'Brien"} {
		if SpreadsheetText(text) != text {
			t.Errorf("changed text %q", text)
		}
	}
}
