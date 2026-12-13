package takeout

import (
	"context"
	"fmt"
	"maps"
	"slices"

	duckdb "github.com/duckdb/duckdb-go/v2"
	"github.com/google/uuid"

	"hitkeep/database"
)

// A multi-store COPY can outlive a transfer, a remap (even to the same
// property), a permission change or a retention cutoff. Check the exact
// selected mappings once more after the last COPY, before returning any file.
func (s *TakeoutService) validateSearchConsoleMappings(ctx context.Context, sources []takeoutStoreSource) error {
	var userID *uuid.UUID
	selected := make(map[uuid.UUID]database.SearchConsoleTakeoutMapping)
	for _, source := range sources {
		if source.Source.UserID != nil {
			userID = source.Source.UserID
		}
		for _, m := range source.Source.SearchConsole {
			selected[m.SiteID] = m
		}
	}
	if len(selected) == 0 {
		return nil
	}
	current, err := s.store.SearchConsoleTakeoutMappings(ctx, userID, slices.Collect(maps.Keys(selected)))
	if err != nil {
		return fmt.Errorf("recheck Search Console takeout mappings: %w", err)
	}
	if !maps.Equal(current, selected) {
		return database.ErrGoogleSearchConsoleMappingChanged
	}
	return nil
}

// Bind parallel arrays as one relation per logical store. Neither property
// text nor report dimensions become SQL. V1 has no mapping revision and
// cannot distinguish an earlier authorization of the very same property.
func searchConsoleTakeoutSelect(mappings []database.SearchConsoleTakeoutMapping, spreadsheet bool) (string, []any) {
	sites := make([]duckdb.UUID, len(mappings))
	revisions := make([]duckdb.UUID, len(mappings))
	properties := make([]string, len(mappings))
	firstDates := make([]string, len(mappings))
	for i, m := range mappings {
		sites[i] = duckdb.UUID(m.SiteID)
		revisions[i] = duckdb.UUID(m.Revision)
		properties[i] = m.PropertyURI
		firstDates[i] = m.FirstDate
	}

	// Only letters and numbers can start unquoted provider text in a
	// spreadsheet. This also covers whitespace, controls and full-width
	// formula prefixes. Preserve the original values for machine formats.
	text := func(column string) string {
		if !spreadsheet {
			return column
		}
		return fmt.Sprintf(`CASE WHEN regexp_matches(%[1]s, '^[\p{L}\p{N}]') THEN %[1]s ELSE '''' || %[1]s END`, column)
	}

	// The full cell key is required: a single generation spans multiple
	// days and datasets. Keep each dataset's dimensions and scope closed
	// even if future providers add fields or new datasets.
	// #nosec G201 -- substitutions are fixed column expressions, all values are bound.
	query := fmt.Sprintf(`
		SELECT 'search_console_v2' AS record_type, c.site_id,
			%s AS gsc_property_uri, c.date AS gsc_date, c.scope AS gsc_scope,
			c.dataset AS gsc_dataset, c.aggregation_type AS gsc_aggregation_type,
			c.row_count AS gsc_row_count, c.truncated AS gsc_truncated,
			CASE WHEN c.dataset IN ('queries', 'detail') THEN %s END AS gsc_query,
			CASE WHEN c.dataset IN ('pages', 'detail') THEN %s END AS gsc_page,
			CASE WHEN c.dataset IN ('countries', 'audience', 'detail') THEN %s END AS gsc_country,
			CASE WHEN c.dataset IN ('devices', 'audience', 'detail') THEN %s END AS gsc_device,
			CASE WHEN c.dataset = 'appearance' THEN %s END AS gsc_appearance,
			f.clicks AS gsc_clicks, f.impressions AS gsc_impressions,
			CASE WHEN c.scope = 'overall' THEN f.position END AS gsc_position
		FROM search_console_v2_facts f
		JOIN search_console_v2_cells c USING (site_id, scope, generation, date, dataset)
		JOIN (
			SELECT unnest(?::UUID[]) AS site_id, unnest(?::UUID[]) AS mapping_revision,
				unnest(?::VARCHAR[]) AS property_uri, unnest(?::VARCHAR[]) AS first_date
		) m ON c.site_id = m.site_id AND c.mapping_revision = m.mapping_revision AND c.property_uri = m.property_uri
		WHERE c.published_at IS NOT NULL AND c.retired_at IS NULL
			AND (m.first_date = '' OR c.date >= NULLIF(m.first_date, '')::DATE)
			AND c.row_count > 0
			AND ((c.scope = 'overall' AND c.dataset IN ('property', 'queries', 'pages', 'countries', 'devices', 'appearance', 'audience', 'detail'))
				OR (c.scope = 'generativeAi' AND c.date >= DATE '2026-05-18'
					AND (c.dataset IN ('property', 'pages') OR
						(c.dataset = 'audience' AND c.aggregation_type = 'byProperty'
							AND regexp_full_match(f.country, '[A-Z]{3}') AND f.device IN ('DESKTOP', 'MOBILE', 'TABLET')))))
			AND ((c.aggregation_type = 'byProperty' AND c.dataset NOT IN ('pages', 'detail'))
				OR (c.aggregation_type = 'byPage' AND c.dataset <> 'property'))
	`, text("c.property_uri"), text("f.query"), text("f.page"), text("f.country"), text("f.device"), text("f.appearance"))
	return query, []any{sites, revisions, properties, firstDates}
}
