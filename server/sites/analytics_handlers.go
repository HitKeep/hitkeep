package sites

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/server/filterparams"
	"hitkeep/server/shared"
)

func (h *handler) handleGetSitesOverviewStats() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID := shared.GetUserIDFromContext(r)
		apiClientAuth, _ := r.Context().Value(shared.APIClientAuthKey).(*database.APIClientAuth)
		if userID == uuid.Nil && apiClientAuth == nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		if userID == uuid.Nil && apiClientAuth != nil && apiClientAuth.TenantID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		if h.ctx.Store == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}

		var (
			sites []api.Site
			teams []api.TeamSites
			err   error
		)
		switch scope := r.URL.Query().Get("scope"); scope {
		case "", "team":
			sites, err = h.listAccessibleSites(r.Context(), userID, apiClientAuth)
		case "teams":
			// Cross-team overview is a dashboard view for people. API clients stay
			// bound to the team their credential belongs to.
			if userID == uuid.Nil || apiClientAuth != nil {
				http.Error(w, "scope=teams requires a user session", http.StatusBadRequest)
				return
			}
			teams, err = h.ctx.Store.GetSitesByTeam(r.Context(), userID)
			for _, team := range teams {
				sites = append(sites, team.Sites...)
			}
		default:
			http.Error(w, "Invalid scope", http.StatusBadRequest)
			return
		}
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to get overview sites", "error", err, "user_id", userID, "tenant_id", apiClientAuthTenantID(apiClientAuth))
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		start, end := filterparams.ParseLenientAnalyticsRange(r.URL.Query())
		response := api.SitesOverviewStatsResponse{
			Sites: make([]api.SiteOverviewStats, len(sites)),
			Teams: teams,
		}

		if !h.fillOverview(r.Context(), userID, sites, response.Sites, start, end) {
			return
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, response)
	}
}

// Resolve each authorized site through the same ownership check as other
// analytics requests. A worker handles one tenant at a time, in bounded chunks.
func (h *handler) fillOverview(ctx context.Context, userID uuid.UUID, sites []api.Site, output []api.SiteOverviewStats, start, end time.Time) bool {
	groups := make(map[*database.Store][]int)
	for i, site := range sites {
		if ctx.Err() != nil {
			return false
		}
		store, err := h.ctx.AnalyticsStore(ctx, site.ID)
		if err != nil {
			output[i] = overviewStatsError(site.ID)
			if ctx.Err() == nil {
				shared.LoggerFromContext(ctx).Error("Failed to resolve overview analytics store", "error", err, "site_id", site.ID)
			}
			continue
		}
		groups[store] = append(groups[store], i)
	}
	// RFC 3339 offsets identify the requested instants. Use UTC bucket
	// keys for both the grouped reads and the individual fallback.
	start, end = start.UTC(), end.UTC()
	read := func(store *database.Store) {
		for indexes := range slices.Chunk(groups[store], database.OverviewBatchSize) {
			if ctx.Err() != nil {
				return
			}
			if len(indexes) > 1 {
				ids := make([]uuid.UUID, len(indexes))
				for i, idx := range indexes {
					ids[i] = sites[idx].ID
				}
				batch, err := store.GetSitesOverviewStats(ctx, ids, start, end)
				if err == nil {
					for i, idx := range indexes {
						output[idx] = *batch[ids[i]]
					}
					continue
				}
			}
			// Isolate one unavailable site without dropping a tenant's other rows.
			for _, idx := range indexes {
				if ctx.Err() != nil {
					return
				}
				output[idx] = fetchSiteOverviewStats(ctx, store, userID, sites[idx].ID, start, end)
			}
		}
	}
	if len(groups) < 2 {
		for store := range groups {
			read(store)
		}
		return ctx.Err() == nil
	}
	const maxOverviewWorkers = 4
	jobs := make(chan *database.Store, len(groups))
	for store := range groups {
		jobs <- store
	}
	close(jobs)
	var wg sync.WaitGroup
	for range min(len(groups), maxOverviewWorkers) {
		wg.Go(func() {
			for store := range jobs {
				read(store)
			}
		})
	}
	wg.Wait()
	return ctx.Err() == nil
}

func fetchSiteOverviewStats(ctx context.Context, analyticsStore *database.Store, userID, siteID uuid.UUID, start, end time.Time) api.SiteOverviewStats {
	stats, err := analyticsStore.GetSiteOverviewStats(ctx, api.AnalyticsParams{
		SiteID: siteID,
		UserID: userID,
		Start:  start,
		End:    end,
	})
	if err != nil {
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			shared.LoggerFromContext(ctx).Error("Failed to get overview site stats", "error", err, "site_id", siteID)
		}
		return overviewStatsError(siteID)
	}
	return *stats
}

func (h *handler) listAccessibleSites(ctx context.Context, userID uuid.UUID, apiClientAuth *database.APIClientAuth) ([]api.Site, error) {
	var (
		sites []api.Site
		err   error
	)
	switch {
	case userID != uuid.Nil:
		sites, err = h.ctx.Store.GetSites(ctx, userID)
	case apiClientAuth != nil && apiClientAuth.TenantID != uuid.Nil:
		sites, err = h.ctx.Store.ListSitesForTenant(ctx, apiClientAuth.TenantID)
	default:
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	if apiClientAuth != nil {
		filtered := make([]api.Site, 0, len(sites))
		for _, site := range sites {
			if _, allowed := apiClientAuth.SiteRoles[site.ID]; allowed {
				filtered = append(filtered, site)
			}
		}
		sites = filtered
	}

	return sites, nil
}

func overviewStatsError(siteID uuid.UUID) api.SiteOverviewStats {
	return api.SiteOverviewStats{
		SiteID:    siteID,
		Status:    api.SiteOverviewStatsError,
		ChartData: []api.ChartDataPoint{},
		Error:     "stats_unavailable",
	}
}

func (h *handler) handleGetSiteStats() http.HandlerFunc {
	return h.handleGetSiteStatsReport(false)
}

func (h *handler) handleGetSiteStatsReport(breakdown bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID := shared.GetUserIDFromContext(r)
		if userID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		if h.ctx.Store == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}

		siteIDStr := r.PathValue("id")
		siteID, err := uuid.Parse(siteIDStr)
		if err != nil {
			http.Error(w, "Invalid site_id", http.StatusBadRequest)
			return
		}

		window, ok := parseAnalyticsWindow(w, r)
		if !ok {
			return
		}
		start, end, filters := window.Start, window.End, window.Filters

		q := r.URL.Query()
		var goalIDs []uuid.UUID
		for _, rawID := range q["goal_id"] {
			id, err := uuid.Parse(rawID)
			if err != nil {
				http.Error(w, "Invalid goal_id", http.StatusBadRequest)
				return
			}
			goalIDs = append(goalIDs, id)
		}

		var funnelIDs []uuid.UUID
		for _, rawID := range q["funnel_id"] {
			id, err := uuid.Parse(rawID)
			if err != nil {
				http.Error(w, "Invalid funnel_id", http.StatusBadRequest)
				return
			}
			funnelIDs = append(funnelIDs, id)
		}

		params := api.AnalyticsParams{
			UTMOverview: q.Get("view") == "utm",
			SiteID:      siteID,
			UserID:      userID,
			Start:       start,
			End:         end,
			Filters:     filters,
			GoalIDs:     goalIDs,
			FunnelIDs:   funnelIDs,
		}

		params.CompareStart, params.CompareEnd = filterparams.ParseComparisonRange(q.Get("compare_from"), q.Get("compare_to"))

		analyticsStore, err := h.ctx.AnalyticsStore(r.Context(), siteID)
		if err != nil {
			shared.InternalError(w, r, "tenant_lookup", err)
			return
		}

		if breakdown {
			shared.WriteDimensionBreakdown(w, r, analyticsStore, params)
			return
		}
		stats, err := analyticsStore.GetSiteStats(r.Context(), params)
		if err != nil {
			if strings.Contains(err.Error(), "not found") {
				http.Error(w, "Site not found", http.StatusNotFound)
			} else {
				shared.InternalError(w, r, "site_stats", err)
			}
			return
		}

		shared.WriteJSON(r.Context(), w, http.StatusOK, stats)
	}
}

func (h *handler) parseEcommerceParams(w http.ResponseWriter, r *http.Request, defaultLimit int) (api.EcommerceParams, bool) {
	if h.ctx.Store == nil {
		http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
		return api.EcommerceParams{}, false
	}

	siteIDStr := r.PathValue("id")
	siteID, err := uuid.Parse(siteIDStr)
	if err != nil {
		http.Error(w, "Invalid site_id", http.StatusBadRequest)
		return api.EcommerceParams{}, false
	}

	now := time.Now().UTC()
	end := now.AddDate(0, 0, 1)
	start := end.AddDate(0, 0, -30)
	q := r.URL.Query()

	if fromStr := q.Get("from"); fromStr != "" {
		if parsed, err := time.Parse(time.RFC3339, fromStr); err == nil {
			start = parsed
		}
	}
	if toStr := q.Get("to"); toStr != "" {
		if parsed, err := time.Parse(time.RFC3339, toStr); err == nil {
			end = parsed
		}
	}

	filters, err := parseFilters(q)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return api.EcommerceParams{}, false
	}

	limit := defaultLimit
	if rawLimit := q.Get("limit"); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil {
			http.Error(w, "Invalid limit", http.StatusBadRequest)
			return api.EcommerceParams{}, false
		}
		limit = parsed
	}

	return api.EcommerceParams{
		SiteID:   siteID,
		Start:    start,
		End:      end,
		Filters:  filters,
		ItemID:   strings.TrimSpace(q.Get("item_id")),
		ItemName: strings.TrimSpace(q.Get("item_name")),
		Limit:    limit,
	}, true
}

func (h *handler) handleGetSiteEcommerceSummary() http.HandlerFunc {
	return h.handleGetSiteEcommerce(func(ctx context.Context, store *database.Store, params api.EcommerceParams) (any, error) {
		return store.GetEcommerceSummary(ctx, params)
	}, "summary")
}

func (h *handler) handleGetSiteEcommerceTimeseries() http.HandlerFunc {
	return h.handleGetSiteEcommerce(func(ctx context.Context, store *database.Store, params api.EcommerceParams) (any, error) {
		return store.GetEcommerceTimeSeries(ctx, params)
	}, "timeseries")
}

func (h *handler) handleGetSiteEcommerceProducts() http.HandlerFunc {
	return h.handleGetSiteEcommerce(func(ctx context.Context, store *database.Store, params api.EcommerceParams) (any, error) {
		return store.GetEcommerceTopProducts(ctx, params)
	}, "products")
}

func (h *handler) handleGetSiteEcommerceSources() http.HandlerFunc {
	return h.handleGetSiteEcommerce(func(ctx context.Context, store *database.Store, params api.EcommerceParams) (any, error) {
		return store.GetEcommerceSources(ctx, params)
	}, "sources")
}

func (h *handler) handleGetSiteEcommerce(load func(context.Context, *database.Store, api.EcommerceParams) (any, error), label string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		params, ok := h.parseEcommerceParams(w, r, 10)
		if !ok {
			return
		}

		analyticsStore, err := h.ctx.AnalyticsStore(r.Context(), params.SiteID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to resolve analytics store", "error", err, "site_id", params.SiteID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		payload, err := load(r.Context(), analyticsStore, params)
		if err != nil {
			if errors.Is(err, database.ErrMixedEcommerceCurrencies) {
				http.Error(w, "Ecommerce reporting requires one currency per site", http.StatusUnprocessableEntity)
				return
			}
			shared.LoggerFromContext(r.Context()).Error("Failed to get ecommerce "+label, "error", err, "site_id", params.SiteID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		shared.WriteJSON(r.Context(), w, http.StatusOK, payload)
	}
}

// analyticsWindow holds the from/to/filter triple every hit-backed analytics
// endpoint accepts.
type analyticsWindow struct {
	Start   time.Time
	End     time.Time
	Filters []api.Filter
}

// parseAnalyticsWindow resolves the shared from/to/filter query parameters and
// writes the error response itself when one is malformed. Site stats and the AI
// traffic series share it so their defaults and validation cannot drift apart.
func parseAnalyticsWindow(w http.ResponseWriter, r *http.Request) (analyticsWindow, bool) {
	q := r.URL.Query()
	start, end, ok := filterparams.ParseAnalyticsRange(w, q.Get("from"), q.Get("to"))
	if !ok {
		return analyticsWindow{}, false
	}

	filters, err := parseFilters(q)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return analyticsWindow{}, false
	}

	return analyticsWindow{Start: start, End: end, Filters: filters}, true
}

func parseFilters(q url.Values) ([]api.Filter, error) {
	return filterparams.ParseHitFilters(q, filterparams.LegacyPair{
		TypeParam:          "filter_type",
		ValueParam:         "filter_value",
		MissingMessage:     "filter_type and filter_value are required together",
		InvalidTypeMessage: "invalid filter_type",
	})
}
