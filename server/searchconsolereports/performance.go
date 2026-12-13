package searchconsolereports

import (
	"cmp"
	"context"
	"encoding/base64"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"hitkeep/api"
	"hitkeep/auth"
	"hitkeep/database"
	"hitkeep/server/shared"
)

func (h *handler) performanceHandler() http.HandlerFunc {
	authorized := h.ctx.Handler(shared.HandlerConfig{
		SitePerm:    auth.PermSiteView,
		RateLimiter: h.ctx.ApiLimiter,
	}, h.handleGetPerformance)
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if h.ctx.Store == nil || h.ctx.TenantStores == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}
		authorized(w, r)
	}
}

func (h *handler) handleGetPerformance(w http.ResponseWriter, r *http.Request) {
	siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
	if !ok {
		return
	}
	p, scope, valid := parsePerformanceParams(r)
	if !valid {
		http.Error(w, "Invalid Search Console performance parameters", http.StatusBadRequest)
		return
	}
	mapping, err := h.searchConsoleMappingForReport(r, siteID)
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	if mapping == nil {
		http.Error(w, "Search Console property is not mapped", http.StatusPreconditionFailed)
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
	key := database.SearchConsoleV2Key{
		SiteID: siteID, PropertyURI: mapping.PropertyURI, Revision: mapping.Revision, Scope: scope,
	}
	report, err := store.GetSearchConsolePerformance(r.Context(), key, p)
	if err != nil {
		// Driver errors may include sensitive filter values.
		shared.LoggerFromContext(r.Context()).Error("Failed to read Search Console performance", "site_id", siteID, "scope", scope)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	h.writePerformance(w, r, mapping, report)
}

// A read can span an ownership change or a remap back to the same property.
// Recheck authority and the owner-bound revision after the tenant transaction,
// without holding the control store lifecycle lock during the scan or response.
func (h *handler) writePerformance(w http.ResponseWriter, r *http.Request, mapping *database.GoogleSearchConsoleSiteMapping, report api.SearchConsolePerformance) {
	if client, ok := r.Context().Value(shared.APIClientAuthKey).(*database.APIClientAuth); ok {
		current, err := h.ctx.Store.RevalidateAPIClientAuth(r.Context(), client)
		if err != nil || current == nil {
			http.Error(w, "Access denied", http.StatusForbidden)
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), shared.APIClientAuthKey, current))
	}
	h.ctx.RequirePermission(auth.PermSiteView)(func(w http.ResponseWriter, r *http.Request) {
		current, err := h.ctx.Store.GetGoogleSearchConsoleSiteMappingForTeam(r.Context(), mapping.SiteID, mapping.TeamID)
		if err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if current == nil || current.Revision != mapping.Revision || current.PropertyURI != mapping.PropertyURI {
			http.Error(w, "Search Console mapping changed", http.StatusPreconditionFailed)
			return
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, report)
	})(w, r)
}

func parsePerformanceParams(r *http.Request) (database.SearchConsolePerformanceParams, string, bool) {
	var p database.SearchConsolePerformanceParams
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return p, "", false
	}
	for name, entries := range values {
		if len(entries) != 1 || entries[0] == "" {
			return p, "", false
		}
		switch name {
		case "scope", "from", "to", "page", "country", "device", "table":
		case "sort", "direction", "limit", "offset":
			if !values.Has("table") {
				return p, "", false
			}
		default:
			return p, "", false
		}
	}
	scope := cmp.Or(values.Get("scope"), database.SearchConsoleScopeOverall)
	p.From, err = time.Parse(time.DateOnly, values.Get("from"))
	if err != nil {
		return p, "", false
	}
	p.To, err = time.Parse(time.DateOnly, values.Get("to"))
	if err != nil {
		return p, "", false
	}
	p.Country, p.Device = values.Get("country"), values.Get("device")
	p.Page = values.Get("page")
	if p.Page != "" {
		if len(p.Page) > 4096 || !utf8.ValidString(p.Page) || strings.ContainsFunc(p.Page, unicode.IsSpace) {
			return p, "", false
		}
		page, err := url.Parse(p.Page)
		if err != nil || page.Hostname() == "" || page.User != nil || (page.Scheme != "http" && page.Scheme != "https") {
			return p, "", false
		}
	}
	// Keep exact query text (including non-ASCII) out of URLs and access logs.
	if filters := r.Header.Values("X-Hitkeep-Search-Query"); len(filters) > 0 {
		if len(filters) != 1 || len(filters[0]) > base64.RawURLEncoding.EncodedLen(2048) {
			return p, "", false
		}
		query, err := base64.RawURLEncoding.Strict().DecodeString(filters[0])
		if err != nil || len(query) == 0 || !utf8.Valid(query) || strings.ContainsFunc(string(query), unicode.IsControl) {
			return p, "", false
		}
		p.Query = string(query)
	}
	p.Table = values.Get("table")
	if p.Table != "" {
		p.Sort = cmp.Or(values.Get("sort"), "clicks")
		p.Direction = cmp.Or(values.Get("direction"), "desc")
		limit, err := strconv.ParseUint(cmp.Or(values.Get("limit"), "25"), 10, 8)
		if err != nil {
			return p, "", false
		}
		offset, err := strconv.ParseUint(cmp.Or(values.Get("offset"), "0"), 10, 31)
		if err != nil {
			return p, "", false
		}
		p.Limit, p.Offset = int(limit), int(offset)
	}
	return p, scope, p.Valid(scope)
}
