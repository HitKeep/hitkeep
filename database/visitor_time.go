package database

import (
	"fmt"

	"hitkeep/api"
)

// DuckDB ignores NULL arguments to least/greatest. Test for the evidence
// explicitly so an unmeasured exit remains NULL and a measured zero survives.
func triangulatedPageDurationSQL(visibleMS, startTS, nextTS string) string {
	return fmt.Sprintf(`CASE
		WHEN %[1]s IS NOT NULL THEN least(%[1]s, %[4]d) / 1000.0
		WHEN %[3]s IS NOT NULL THEN least(greatest(epoch(%[3]s - %[2]s), 0.0), %[4]d / 1000.0)
	END`, visibleMS, startTS, nextTS, api.MaxPageVisibleTimeMS)
}

// All callers expose the pageview as h. Equality also excludes SQL NULL page IDs.
const pageVisibleTimeJoin = ` LEFT JOIN page_visible_time v
	ON v.site_id = h.site_id AND v.page_id = h.page_id
	AND h.page_id <> '00000000-0000-0000-0000-000000000000'::UUID`
