package searchconsolereports

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/server/shared"
)

func parseLandingParams(r *http.Request) (database.SearchConsoleLandingParams, bool) {
	var p database.SearchConsoleLandingParams
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return p, false
	}
	if values.Has("goal_id") {
		id := values.Get("goal_id")
		p.GoalID, err = uuid.Parse(id)
		if err != nil || len(values["goal_id"]) != 1 || len(id) != 36 || p.GoalID == uuid.Nil {
			return p, false
		}
		values.Del("goal_id")
	}
	dates, ok := parseNativeRange(r, values)
	if !ok {
		return p, false
	}
	p.From, p.To, p.MappingRevision = dates.From, dates.To, dates.MappingRevision
	p.Page, ok = exactFilter(r, "X-HitKeep-Search-Page", 4096)
	if !ok || !p.Valid() {
		return p, false
	}
	page, err := url.Parse(p.Page)
	return p, err == nil && page.User == nil && page.Hostname() != "" && (page.Scheme == "https" || page.Scheme == "http")
}

func (h *handler) handleGetLandings(w http.ResponseWriter, r *http.Request) {
	siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
	if !ok {
		return
	}
	p, ok := parseLandingParams(r)
	if !ok {
		http.Error(w, "Invalid landing report parameters", http.StatusBadRequest)
		return
	}
	source := h.resolveNativeReport(w, r, siteID, p.MappingRevision)
	if source == nil {
		return
	}
	report, err := source.store.GetSearchConsoleLandings(r.Context(), *source.site, *source.mapping, p)
	h.writeLandings(w, r, source.mapping, source.site, report, err)
}

func (h *handler) writeLandings(w http.ResponseWriter, r *http.Request, mapping *database.GoogleSearchConsoleSiteMapping, site *api.Site, report api.SearchConsoleLandings, readErr error) {
	h.withCurrentSite(w, r, mapping, site, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case errors.Is(readErr, database.ErrGoalNotFound):
			http.Error(w, "Goal unavailable", http.StatusNotFound)
		case errors.Is(readErr, database.ErrSearchConsoleLandingUnavailable):
			http.Error(w, "Landing page or coverage unavailable", http.StatusUnprocessableEntity)
		case readErr != nil:
			// Driver errors can contain sensitive page or goal values.
			shared.LoggerFromContext(r.Context()).Error("Failed to read landing outcomes", "site_id", site.ID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
		default:
			shared.WriteJSON(r.Context(), w, http.StatusOK, report)
		}
	})
}
