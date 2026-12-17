package exportfmt

import "strings"

const (
	FormatXLSX        = "xlsx"
	FormatCSV         = "csv"
	FormatParquet     = "parquet"
	FormatJSON        = "json"
	FormatNDJSON      = "ndjson"
	FormatTSV         = "tsv"
	FormatCSVGzip     = "csv.gz"
	FormatNDJSONGzip  = "ndjson.gz"
	FormatParquetZstd = "parquet-zstd"
)

const binaryContentType = "application/octet-stream"

type fileFormat struct {
	value, suffix, contentType, copyOptions string
	spreadsheet                             bool
}

var formats = []fileFormat{
	{FormatXLSX, ".xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "XLSX, HEADER true", true},
	{FormatCSV, ".csv", "text/csv; charset=utf-8", "CSV, HEADER", true},
	{FormatParquet, ".parquet", binaryContentType, "PARQUET, COMPRESSION 'SNAPPY'", false},
	{FormatJSON, ".json", "application/json; charset=utf-8", "JSON, ARRAY true", false},
	{FormatNDJSON, ".ndjson", "application/x-ndjson; charset=utf-8", "JSON", false},
	{FormatTSV, ".tsv", "text/tab-separated-values; charset=utf-8", "CSV, HEADER, DELIMITER '\\t'", true},
	{FormatCSVGzip, ".csv.gz", "application/gzip", "CSV, HEADER, COMPRESSION 'gzip'", true},
	{FormatNDJSONGzip, ".ndjson.gz", "application/gzip", "JSON, COMPRESSION 'gzip'", false},
	{FormatParquetZstd, ".parquet", binaryContentType, "PARQUET, COMPRESSION 'ZSTD'", false},
}

func SupportedFormats() []string {
	out := make([]string, len(formats))
	for i, format := range formats {
		out[i] = format.value
	}
	return out
}

func lookup(value string) fileFormat {
	value = strings.ToLower(strings.TrimSpace(value))
	for _, format := range formats {
		if format.value == value {
			return format
		}
	}
	return fileFormat{}
}

func IsSupported(format string) bool {
	return lookup(format).value != ""
}

func Normalize(format, fallback string) string {
	if f := lookup(format); f.value != "" {
		return f.value
	}
	if f := lookup(fallback); f.value != "" {
		return f.value
	}
	return FormatXLSX
}

// Suffix includes the leading dot and is independent of the wire value.
func Suffix(format string) string {
	return lookup(format).suffix
}

func IsSpreadsheet(format string) bool {
	return lookup(format).spreadsheet
}

func DuckDBCopyOptions(format string) string {
	if f := lookup(format); f.value != "" {
		return f.copyOptions
	}
	return lookup(FormatXLSX).copyOptions
}

func ContentType(format string) string {
	if f := lookup(format); f.value != "" {
		return f.contentType
	}
	return binaryContentType
}

func ContentTypeForFilename(filename string) string {
	filename = strings.ToLower(filename)
	for _, format := range formats {
		if strings.HasSuffix(filename, format.suffix) {
			return format.contentType
		}
	}
	return binaryContentType
}
