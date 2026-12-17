package exportfmt

import "regexp"

const formulaPrefix = `^[\p{Z}\p{C}]*[-+=@＝＋－＠\t\r\n]`

var spreadsheetFormula = regexp.MustCompile(formulaPrefix)

// SpreadsheetText protects a text cell while retaining leading whitespace.
func SpreadsheetText(value string) string {
	if spreadsheetFormula.MatchString(value) {
		return "'" + value
	}
	return value
}

// SpreadsheetQuery guards formula prefixes in every text column of a trusted
// SELECT. COLUMNS expands at bind time, preserving column names and types
// (including actual negative numbers), nulls, and all parameter bindings.
func SpreadsheetQuery(query string) string {
	return `SELECT CASE WHEN typeof(COLUMNS(*)) = 'VARCHAR'
		AND regexp_matches(COLUMNS(*)::VARCHAR, '` + formulaPrefix + `')
		THEN cast_to_type('''' || COLUMNS(*)::VARCHAR, COLUMNS(*))
		ELSE COLUMNS(*) END AS "\0" FROM (` + query + `)`
}
