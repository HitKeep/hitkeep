package shared

import (
	"net/http"
	"strconv"

	"hitkeep/api"
	"hitkeep/database"
)

func WriteDimensionBreakdown(w http.ResponseWriter, r *http.Request, store *database.Store, params api.AnalyticsParams) {
	q := r.URL.Query()
	dimension := q.Get("dimension")
	if !database.IsSiteReportDimension(dimension) {
		http.Error(w, "Invalid dimension", http.StatusBadRequest)
		return
	}
	limit, offset := 50, 0
	var err error
	if q.Has("limit") {
		limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil || limit < 1 || limit > 500 {
			http.Error(w, "Invalid limit", http.StatusBadRequest)
			return
		}
	}
	if q.Has("offset") {
		offset, err = strconv.Atoi(q.Get("offset"))
		if err != nil || offset < 0 {
			http.Error(w, "Invalid offset", http.StatusBadRequest)
			return
		}
	}
	result, err := store.GetDimensionBreakdownPage(r.Context(), params, dimension, q.Get("search"), q.Get("sort"), q.Get("order"), limit, offset)
	if err != nil {
		LoggerFromContext(r.Context()).Error("Failed to get dimension breakdown", "error", err, "site_id", params.SiteID)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	WriteJSON(r.Context(), w, http.StatusOK, result)
}
