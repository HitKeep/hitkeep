package shared

import (
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/server/filterparams"
)

// ServeEntryJourneys serves the report after the caller has authorized siteID.
func (c *Context) ServeEntryJourneys(w http.ResponseWriter, r *http.Request, siteID uuid.UUID) {
	q := r.URL.Query()
	start, end, ok := filterparams.ParseAnalyticsRange(w, q.Get("from"), q.Get("to"))
	if !ok {
		return
	}
	filters, err := filterparams.ParseHitFilters(q, filterparams.LegacyPair{TypeParam: "filter_type", ValueParam: "filter_value"})
	if err != nil {
		http.Error(w, "Invalid filter", http.StatusBadRequest)
		return
	}
	p := api.AnalyticsParams{SiteID: siteID, Start: start, End: end, Filters: filters}
	for key, ids := range map[string]*[]uuid.UUID{"cohort_goal_id": &p.GoalIDs, "funnel_id": &p.FunnelIDs} {
		for _, raw := range q[key] {
			id, err := uuid.Parse(raw)
			if err != nil {
				http.Error(w, "Invalid cohort ID", http.StatusBadRequest)
				return
			}
			*ids = append(*ids, id)
		}
	}
	var goalID *uuid.UUID
	if q.Has("goal_id") {
		id, err := uuid.Parse(q.Get("goal_id"))
		if err != nil {
			http.Error(w, "Invalid goal ID", http.StatusBadRequest)
			return
		}
		goalID = &id
	}
	limit := 20
	if q.Has("limit") {
		limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil {
			http.Error(w, "Invalid limit", http.StatusBadRequest)
			return
		}
	}
	store, err := c.AnalyticsStore(r.Context(), siteID)
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	report, err := store.GetEntryJourneys(r.Context(), p, goalID, limit)
	if err != nil {
		LoggerFromContext(r.Context()).Error("Entry journeys failed", "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	WriteJSON(r.Context(), w, http.StatusOK, report)
}
