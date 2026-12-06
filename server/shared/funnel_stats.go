package shared

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/server/filterparams"
)

// ServeFunnelStats serves the report after the caller has authorized siteID.
// Both routes historically accept missing or malformed date bounds.
func (c *Context) ServeFunnelStats(w http.ResponseWriter, r *http.Request, siteID, userID uuid.UUID) {
	funnelID, ok := PathUUID(w, r, "funnelID", "Invalid funnel_id")
	if !ok {
		return
	}
	q := r.URL.Query()
	start, end := filterparams.ParseLenientAnalyticsRange(q)
	filters, err := filterparams.ParseHitFilters(q, filterparams.LegacyPair{TypeParam: "filter_type", ValueParam: "filter_value"})
	if err != nil {
		http.Error(w, "Invalid filter", http.StatusBadRequest)
		return
	}
	params := api.AnalyticsParams{SiteID: siteID, UserID: userID, Start: start, End: end, Filters: filters}
	if err := parseCohortParams(q, &params); err != nil {
		http.Error(w, "Invalid cohort ID", http.StatusBadRequest)
		return
	}
	opts := database.FunnelStatsOptions{Breakdown: strings.TrimSpace(q.Get("breakdown"))}
	if opts.Breakdown != "" && !database.IsFunnelBreakdownDimension(opts.Breakdown) {
		http.Error(w, "Invalid breakdown dimension", http.StatusBadRequest)
		return
	}
	if raw := q.Get("breakdown_limit"); raw != "" {
		opts.BreakdownLimit, err = strconv.Atoi(raw)
		if err != nil || opts.BreakdownLimit <= 0 {
			http.Error(w, "Invalid breakdown_limit", http.StatusBadRequest)
			return
		}
	}
	store, err := c.AnalyticsStore(r.Context(), siteID)
	if err != nil {
		LoggerFromContext(r.Context()).Error("Failed to resolve analytics store", "error", err, "site_id", siteID)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	stats, err := store.GetFunnelStats(r.Context(), funnelID, params, opts)
	if err != nil {
		switch {
		case errors.Is(err, database.ErrInvalidFunnelBreakdown):
			http.Error(w, "Invalid breakdown dimension", http.StatusBadRequest)
		case errors.Is(err, database.ErrFunnelNotFound):
			http.Error(w, "Funnel not found", http.StatusNotFound)
		default:
			LoggerFromContext(r.Context()).Error("Failed to get funnel stats", "error", err, "site_id", siteID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
		}
		return
	}
	WriteJSON(r.Context(), w, http.StatusOK, stats)
}
