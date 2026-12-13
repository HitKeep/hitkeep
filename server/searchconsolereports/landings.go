package searchconsolereports

import (
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/server/shared"
)

func parseLandingParams(r *http.Request) (database.SearchConsoleLandingParams, bool) {
	var p database.SearchConsoleLandingParams
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(r.Header.Values("X-Hitkeep-Search-Query")) != 0 {
		return p, false
	}
	for name, entries := range values {
		if len(entries) != 1 || entries[0] == "" {
			return p, false
		}
		switch name {
		case "from", "to", "mapping_revision", "goal_id":
		default:
			return p, false
		}
	}
	p.From, err = time.Parse(time.DateOnly, values.Get("from"))
	if err != nil {
		return p, false
	}
	p.To, err = time.Parse(time.DateOnly, values.Get("to"))
	if err != nil {
		return p, false
	}
	p.MappingRevision, err = uuid.Parse(values.Get("mapping_revision"))
	if err != nil || len(values.Get("mapping_revision")) != 36 {
		return p, false
	}
	if id := values.Get("goal_id"); id != "" {
		p.GoalID, err = uuid.Parse(id)
		if err != nil || len(id) != 36 || p.GoalID == uuid.Nil {
			return p, false
		}
	}
	var ok bool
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
	mapping, err := h.searchConsoleMappingForReport(r, siteID)
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	if mapping == nil || mapping.Revision != p.MappingRevision {
		http.Error(w, "Search Console mapping changed", http.StatusPreconditionFailed)
		return
	}
	site, err := h.ctx.Store.GetSiteByID(r.Context(), siteID)
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	if site == nil {
		http.Error(w, "Site changed", http.StatusPreconditionFailed)
		return
	}
	store, teamID, err := h.ctx.TenantStores.ResolveSiteStore(r.Context(), siteID)
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	if teamID != mapping.TeamID {
		http.Error(w, "Search Console mapping changed", http.StatusPreconditionFailed)
		return
	}
	report, err := store.GetSearchConsoleLandings(r.Context(), *site, *mapping, p)
	h.writeLandings(w, r, mapping, site, report, err)
}

func (h *handler) writeLandings(w http.ResponseWriter, r *http.Request, mapping *database.GoogleSearchConsoleSiteMapping, site *api.Site, report api.SearchConsoleLandings, readErr error) {
	h.withCurrentMapping(w, r, mapping, func(w http.ResponseWriter, r *http.Request) {
		current, err := h.ctx.Store.GetSiteByID(r.Context(), mapping.SiteID)
		if err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if current == nil || current.ID != site.ID || current.Domain != site.Domain ||
			current.DataRetentionDays != site.DataRetentionDays || !current.CreatedAt.Equal(site.CreatedAt) {
			http.Error(w, "Site changed", http.StatusPreconditionFailed)
			return
		}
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
