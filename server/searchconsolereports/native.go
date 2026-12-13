package searchconsolereports

import (
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
)

func parseNativeRange(r *http.Request, values url.Values) (database.SearchConsoleContextParams, bool) {
	var p database.SearchConsoleContextParams
	// These are the only required keys. Reject extras and duplicate values.
	if len(values) != 3 || len(values["from"]) != 1 || len(values["to"]) != 1 || len(values["mapping_revision"]) != 1 ||
		len(r.Header.Values("X-Hitkeep-Search-Query")) != 0 {
		return p, false
	}
	var err error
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
	return p, p.Valid()
}

type nativeReportSource struct {
	site    *api.Site
	mapping *database.GoogleSearchConsoleSiteMapping
	store   *database.Store
}

func (h *handler) resolveNativeReport(w http.ResponseWriter, r *http.Request, siteID, revision uuid.UUID) *nativeReportSource {
	mapping, err := h.searchConsoleMappingForReport(r, siteID)
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return nil
	}
	if mapping == nil || mapping.Revision != revision {
		http.Error(w, "Search Console mapping changed", http.StatusPreconditionFailed)
		return nil
	}
	site, err := h.ctx.Store.GetSiteByID(r.Context(), siteID)
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return nil
	}
	if site == nil {
		http.Error(w, "Site changed", http.StatusPreconditionFailed)
		return nil
	}
	store, teamID, err := h.ctx.TenantStores.ResolveSiteStore(r.Context(), siteID)
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return nil
	}
	if teamID != mapping.TeamID {
		http.Error(w, "Search Console mapping changed", http.StatusPreconditionFailed)
		return nil
	}
	return &nativeReportSource{site: site, mapping: mapping, store: store}
}

// Native reports depend on the site's identity and retention policy in
// addition to the caller's current authority and property mapping.
func (h *handler) withCurrentSite(w http.ResponseWriter, r *http.Request, mapping *database.GoogleSearchConsoleSiteMapping, site *api.Site, next http.HandlerFunc) {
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
		next(w, r)
	})
}
