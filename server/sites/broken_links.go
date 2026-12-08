package sites

import (
	"net/http"
	"strconv"
	"time"

	"hitkeep/api"
	"hitkeep/server/filterparams"
	"hitkeep/server/shared"
)

func (h *handler) handleBrokenLinks(w http.ResponseWriter, r *http.Request) {
	if h.ctx.Store == nil {
		http.Error(w, "Service unavailable", http.StatusServiceUnavailable)
		return
	}
	params, ok := parseSiteHitReportParams(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	params.CompareStart, params.CompareEnd = filterparams.ParseComparisonRange(q.Get("compare_from"), q.Get("compare_to"))
	validRange := func(start, end time.Time) bool {
		return !start.IsZero() && !end.Before(start) && end.Sub(start) <= 366*24*time.Hour
	}
	if !validRange(params.Start, params.End) || ((q.Has("compare_from") || q.Has("compare_to")) && !validRange(params.CompareStart, params.CompareEnd)) {
		http.Error(w, "Invalid report window", http.StatusBadRequest)
		return
	}
	filters := api.BrokenLinkFilters{Path: q.Get("path"), SourceKind: q.Get("source_kind"), StatusClass: q.Get("status_class")}
	if q.Has("status_code") {
		code, err := strconv.Atoi(q.Get("status_code"))
		if err != nil {
			http.Error(w, "Invalid status_code", http.StatusBadRequest)
			return
		}
		filters.StatusCode = &code
	}
	if !filters.Valid() {
		http.Error(w, "Invalid error report filters", http.StatusBadRequest)
		return
	}
	limit, offset := 50, 0
	var err error
	if q.Has("limit") {
		limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil || limit < 1 || limit > 50 {
			http.Error(w, "Invalid limit", http.StatusBadRequest)
			return
		}
	}
	if q.Has("offset") {
		offset, err = strconv.Atoi(q.Get("offset"))
		if err != nil || offset < 0 || offset > 1000000 {
			http.Error(w, "Invalid offset", http.StatusBadRequest)
			return
		}
	}
	store, err := h.ctx.AnalyticsStore(r.Context(), params.SiteID)
	if err == nil {
		var report api.BrokenLinksReport
		report, err = store.GetBrokenLinks(r.Context(), params, filters, limit, offset)
		if err == nil {
			shared.WriteJSON(r.Context(), w, http.StatusOK, report)
			return
		}
	}
	shared.LoggerFromContext(r.Context()).Error("Failed to get broken links", "site_id", params.SiteID, "error", err)
	http.Error(w, "Internal server error", http.StatusInternalServerError)
}
