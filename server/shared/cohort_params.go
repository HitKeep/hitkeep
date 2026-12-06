package shared

import (
	"net/url"
	"slices"

	"github.com/google/uuid"

	"hitkeep/api"
)

func parseCohortParams(q url.Values, params *api.AnalyticsParams) error {
	for _, cohort := range [...]struct {
		key string
		ids *[]uuid.UUID
	}{
		{"cohort_goal_id", &params.GoalIDs},
		{"funnel_id", &params.FunnelIDs},
	} {
		values := q[cohort.key]
		ids := slices.Grow(*cohort.ids, len(values))
		for _, raw := range values {
			id, err := uuid.Parse(raw)
			if err != nil {
				return err
			}
			ids = append(ids, id)
		}
		*cohort.ids = ids
	}
	return nil
}
