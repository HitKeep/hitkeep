package database

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"hitkeep/api"
)

// GetSiteSetupState reports whether a site has ever recorded data for the
// optional dashboard surfaces. The flags are lifetime signals, so the query
// deliberately applies no date range.
//
// Every table it reads (ai_fetches, events, web_vitals) is site-scoped analytics
// data, so this must run against the site's tenant store — not the control-plane
// store, which holds no hits.
func (s *Store) GetSiteSetupState(ctx context.Context, siteID uuid.UUID) (api.SiteSetupState, error) {
	var state api.SiteSetupState
	err := s.queryAnalyticsRow(ctx, "site_setup_state", `
		SELECT
			EXISTS (SELECT 1 FROM ai_fetches WHERE site_id = $1),
			EXISTS (SELECT 1 FROM events WHERE site_id = $1 AND name LIKE 'assistant.%'),
			EXISTS (SELECT 1 FROM events WHERE site_id = $1),
			EXISTS (SELECT 1 FROM events WHERE site_id = $1 AND list_contains($2::VARCHAR[], lower(trim(name)))),
			EXISTS (SELECT 1 FROM web_vitals WHERE site_id = $1),
			EXISTS (SELECT 1 FROM hits WHERE site_id = $1 AND status_code >= 400)
	`,
		[]any{siteID, ecommerceSignalEventNames},
		&state.HasAIFetches, &state.HasChatbotEvents, &state.HasCustomEvents, &state.HasEcommerceEvents, &state.HasWebVitals, &state.HasErrorHits)
	if err != nil {
		return api.SiteSetupState{}, fmt.Errorf("query site setup state: %w", err)
	}
	return state, nil
}
