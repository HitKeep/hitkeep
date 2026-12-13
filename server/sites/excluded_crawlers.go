package sites

import (
	"errors"
	"net/http"
	"net/url"
	"time"

	"hitkeep/database"
	"hitkeep/server/shared"
)

func (h *handler) handleGetExcludedCrawlers(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if h.ctx.Store == nil {
		http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
		return
	}
	siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
	if !ok {
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) != 2 || len(query["from"]) != 1 || len(query["to"]) != 1 {
		http.Error(w, "Supply from and to exactly once, without filters", http.StatusBadRequest)
		return
	}
	from, fromErr := time.Parse(time.DateOnly, query.Get("from"))
	to, toErr := time.Parse(time.DateOnly, query.Get("to"))
	if fromErr != nil || toErr != nil {
		http.Error(w, "Expected YYYY-MM-DD dates", http.StatusBadRequest)
		return
	}
	report, err := h.ctx.Store.GetExcludedCrawlers(r.Context(), siteID, from, to)
	if errors.Is(err, database.ErrExcludedCrawlerRange) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err != nil {
		shared.LoggerFromContext(r.Context()).Error("Failed to read excluded crawler counts", "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	h.ctx.RecheckSiteView(func(w http.ResponseWriter, r *http.Request) {
		shared.WriteJSON(r.Context(), w, http.StatusOK, report)
	})(w, r)
}
