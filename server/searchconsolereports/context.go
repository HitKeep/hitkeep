package searchconsolereports

import (
	"errors"
	"net/http"
	"net/url"
	"time"

	"hitkeep/database"
	"hitkeep/server/shared"
)

func parseContextParams(r *http.Request) (database.SearchConsoleContextParams, bool) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(r.Header.Values("X-Hitkeep-Search-Page")) != 0 {
		return database.SearchConsoleContextParams{}, false
	}
	return parseNativeRange(r, values)
}

func (h *handler) handleGetContext(w http.ResponseWriter, r *http.Request) {
	siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
	if !ok {
		return
	}
	p, ok := parseContextParams(r)
	if !ok {
		http.Error(w, "Invalid Search Console context parameters", http.StatusBadRequest)
		return
	}
	source := h.resolveNativeReport(w, r, siteID, p.MappingRevision)
	if source == nil {
		return
	}
	report, err := source.store.GetSearchConsoleContext(r.Context(), *source.site, p, time.Now())
	h.withCurrentSite(w, r, source.mapping, source.site, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case errors.Is(err, database.ErrInvalidSearchConsoleContext):
			http.Error(w, "Invalid Search Console context dates", http.StatusBadRequest)
		case err != nil:
			shared.LoggerFromContext(r.Context()).Error("Failed to read Search Console context", "site_id", siteID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
		default:
			shared.WriteJSON(r.Context(), w, http.StatusOK, report)
		}
	})
}
