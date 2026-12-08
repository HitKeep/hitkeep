package share

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/appurl"
	authcore "hitkeep/auth"
	"hitkeep/database"
	"hitkeep/exportfmt"
	opportunitysvc "hitkeep/opportunities"
	"hitkeep/server/filterparams"
	"hitkeep/server/shared"
)

type handler struct {
	ctx *shared.Context
}

func Register(mux *http.ServeMux, ctx *shared.Context) {
	h := &handler{ctx: ctx}

	mux.HandleFunc("GET /api/sites/{id}/share", ctx.Handler(shared.HandlerConfig{
		SitePerm:    authcore.PermSiteManageTeam,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleListShareLinks()))

	mux.HandleFunc("POST /api/sites/{id}/share", ctx.Handler(shared.HandlerConfig{
		SitePerm:    authcore.PermSiteManageTeam,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleCreateShareLink()))

	mux.HandleFunc("DELETE /api/sites/{id}/share/{shareID}", ctx.Handler(shared.HandlerConfig{
		SitePerm:    authcore.PermSiteManageTeam,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleDeleteShareLink()))

	mux.HandleFunc("GET /api/share/{token}/site", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareSite()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/entry-journeys", ctx.Handler(shared.HandlerConfig{RateLimiter: ctx.ApiLimiter}, func(w http.ResponseWriter, r *http.Request) {
		if site, ok := h.loadShareSite(w, r); ok && h.ensureSiteMatch(w, r, site) {
			ctx.ServeEntryJourneys(w, r, site.ID)
		}
	}))
	mux.HandleFunc("GET /api/share/{token}/sites/{id}/stats", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareSiteStats()))
	mux.HandleFunc("GET /api/share/{token}/sites/{id}/breakdown", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareSiteStatsReport(true)))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/opportunities", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareOpportunities()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/hits", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareHits()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/hits/export", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleExportShareHits()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/realtime", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareRealtime()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/goals", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareGoals()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/goals/timeseries", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareGoalTimeseries()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/funnels", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareFunnels()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/funnels/timeseries", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareFunnelTimeseries()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/funnels/{funnelID}/stats", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareFunnelStats()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/events/names", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareEventNames()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/events/properties", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareEventPropertyKeys()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/events/breakdown", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareEventPropertyBreakdown()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/events/timeseries", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareEventTimeseries()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/events/audience", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareEventAudience()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/ecommerce", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareEcommerceSummary()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/ecommerce/timeseries", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareEcommerceTimeseries()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/ecommerce/products", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareEcommerceProducts()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/ecommerce/sources", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareEcommerceSources()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/ai-activity", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareAIActivity()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/web-vitals/summary", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareWebVitalsSummary()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/web-vitals/timeseries", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareWebVitalsTimeseries()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/web-vitals/pages", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareWebVitalsPages()))

	mux.HandleFunc("GET /api/share/{token}/sites/{id}/web-vitals/breakdown", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetShareWebVitalsBreakdown()))
}

func (h *handler) handleListShareLinks() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.ctx.Store == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}

		siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
		if !ok {
			return
		}

		links, err := h.ctx.Store.ListShareLinks(r.Context(), siteID)
		if err != nil {
			//nolint:gosec // IDs are parsed as UUIDs before logging; structured logging is intentional.
			shared.LoggerFromContext(r.Context()).Error("Failed to list share links", "error", err, "site_id", siteID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		shared.WriteJSON(r.Context(), w, http.StatusOK, links)
	}
}

func (h *handler) handleCreateShareLink() http.HandlerFunc {
	type response struct {
		ID        uuid.UUID `json:"id"`
		URL       string    `json:"url"`
		Token     string    `json:"token"`
		TokenHint string    `json:"token_hint"`
		CreatedAt time.Time `json:"created_at"`
	}

	return func(w http.ResponseWriter, r *http.Request) {
		if h.ctx.Store == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}

		userID := shared.GetUserIDFromContext(r)
		if userID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
		if !ok {
			return
		}

		link, token, err := h.ctx.Store.CreateShareLink(r.Context(), siteID, userID)
		if err != nil {
			//nolint:gosec // IDs are sourced from auth context/path UUID parsing; structured logging is intentional.
			shared.LoggerFromContext(r.Context()).Error("Failed to create share link", "error", err, "site_id", siteID, "user_id", userID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		resp := response{
			ID:        link.ID,
			URL:       appurl.Path(h.ctx.Config.PublicURL, "/share/"+token),
			Token:     token,
			TokenHint: link.TokenHint,
			CreatedAt: link.CreatedAt,
		}

		shared.WriteJSON(r.Context(), w, http.StatusOK, resp)
	}
}

func (h *handler) handleDeleteShareLink() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.ctx.Store == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}

		siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
		if !ok {
			return
		}

		shareID, ok := shared.PathUUID(w, r, "shareID", "Invalid share_id")
		if !ok {
			return
		}

		revoked, err := h.ctx.Store.RevokeShareLink(r.Context(), siteID, shareID)
		if err != nil {
			//nolint:gosec // IDs are parsed as UUIDs before logging; structured logging is intentional.
			shared.LoggerFromContext(r.Context()).Error("Failed to delete share link", "error", err, "site_id", siteID, "share_id", shareID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if !revoked {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *handler) handleGetShareSite() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		site, ok := h.loadShareSite(w, r)
		if !ok {
			return
		}

		shared.WriteJSON(r.Context(), w, http.StatusOK, site)
	}
}

func (h *handler) handleGetShareSiteStats() http.HandlerFunc {
	return h.handleGetShareSiteStatsReport(false)
}

func (h *handler) handleGetShareSiteStatsReport(breakdown bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		site, ok := h.loadShareSite(w, r)
		if !ok {
			return
		}
		if !h.ensureSiteMatch(w, r, site) {
			return
		}

		q := r.URL.Query()
		start, end := filterparams.ParseLenientAnalyticsRange(q)

		filters, err := parseFilters(q)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		goalIDs, err := parseUUIDQueryParam(q, "goal_id")
		if err != nil {
			http.Error(w, "Invalid goal_id", http.StatusBadRequest)
			return
		}

		funnelIDs, err := parseUUIDQueryParam(q, "funnel_id")
		if err != nil {
			http.Error(w, "Invalid funnel_id", http.StatusBadRequest)
			return
		}

		params := api.AnalyticsParams{
			UTMOverview: q.Get("view") == "utm",
			SiteID:      site.ID,
			UserID:      site.UserID,
			Start:       start,
			End:         end,
			Filters:     filters,
			GoalIDs:     goalIDs,
			FunnelIDs:   funnelIDs,
		}

		analyticsStore, err := h.ctx.AnalyticsStore(r.Context(), site.ID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to resolve analytics store", "error", err, "site_id", site.ID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		if breakdown {
			if !database.IsReportDimension(q.Get("dimension")) {
				http.Error(w, "Invalid dimension", http.StatusBadRequest)
				return
			}
			shared.WriteDimensionBreakdown(w, r, analyticsStore, params)
			return
		}
		params.CompareStart, params.CompareEnd = filterparams.ParseComparisonRange(q.Get("compare_from"), q.Get("compare_to"))
		sections := database.AllSiteStatsSections
		sections.VisibleTime = false
		if params.UTMOverview {
			sections = database.SiteStatsSections{Chart: true}
		}
		stats, err := analyticsStore.GetSiteStatsSections(r.Context(), params, sections)
		if err != nil {
			//nolint:gosec // site_id comes from a validated share-site association and is logged for diagnostics.
			shared.LoggerFromContext(r.Context()).Error("Failed to get share stats", "error", err, "site_id", site.ID)
			if strings.Contains(err.Error(), "not found") {
				http.Error(w, "Not found", http.StatusNotFound)
			} else {
				http.Error(w, "Internal server error", http.StatusInternalServerError)
			}
			return
		}

		shared.WriteJSON(r.Context(), w, http.StatusOK, stats)
	}
}

func (h *handler) handleGetShareOpportunities() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		site, ok := h.loadShareSite(w, r)
		if !ok {
			return
		}
		if !h.ensureSiteMatch(w, r, site) {
			return
		}

		opportunities, err := h.ctx.Store.ListOpportunities(r.Context(), site.ID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to get share opportunities", "error", err, "site_id", site.ID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		opportunities = opportunitysvc.RankOpportunities(opportunities)

		shared.WriteJSON(r.Context(), w, http.StatusOK, api.SharedOpportunityListResponse{Opportunities: sharedOpportunities(opportunities)})
	}
}

func sharedOpportunities(opportunities []api.Opportunity) []api.SharedOpportunity {
	out := make([]api.SharedOpportunity, 0, len(opportunities))
	for _, opportunity := range opportunities {
		if opportunity.Status == "dismissed" {
			continue
		}
		out = append(out, api.SharedOpportunity{
			ID:               opportunity.ID,
			SiteID:           opportunity.SiteID,
			Kind:             opportunity.Kind,
			TypeKey:          opportunity.TypeKey,
			TitleKey:         opportunity.TitleKey,
			SummaryKey:       opportunity.SummaryKey,
			ActionKey:        opportunity.ActionKey,
			DigestKey:        opportunity.DigestKey,
			CopyParams:       opportunity.CopyParams,
			ImpactValue:      opportunity.ImpactValue,
			ImpactLabelKey:   opportunity.ImpactLabelKey,
			Confidence:       opportunity.Confidence,
			Score:            opportunity.Score,
			ScoreBreakdown:   opportunity.ScoreBreakdown,
			Status:           opportunity.Status,
			RouteLabelKey:    opportunity.RouteLabelKey,
			RouteParams:      opportunity.RouteParams,
			RouteIcon:        opportunity.RouteIcon,
			DetectorVersion:  opportunity.DetectorVersion,
			Evidence:         opportunity.Evidence,
			CitedEvidenceIDs: opportunity.CitedEvidenceIDs,
			GeneratedAt:      opportunity.GeneratedAt,
			CreatedAt:        opportunity.CreatedAt,
			UpdatedAt:        opportunity.UpdatedAt,
		})
	}
	return out
}

func (h *handler) handleGetShareHits() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		site, ok := h.loadShareSite(w, r)
		if !ok {
			return
		}
		if !h.ensureSiteMatch(w, r, site) {
			return
		}

		q := r.URL.Query()

		now := time.Now().UTC()
		start := now.Add(-24 * time.Hour)
		end := now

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
			return
		}
		goalIDs, err := parseUUIDQueryParam(q, "goal_id")
		if err != nil {
			http.Error(w, "Invalid goal_id", http.StatusBadRequest)
			return
		}
		funnelIDs, err := parseUUIDQueryParam(q, "funnel_id")
		if err != nil {
			http.Error(w, "Invalid funnel_id", http.StatusBadRequest)
			return
		}

		limit := 10
		offset := 0
		if l := q.Get("limit"); l != "" {
			if val, err := strconv.Atoi(l); err == nil {
				limit = val
			}
		}
		if o := q.Get("offset"); o != "" {
			if val, err := strconv.Atoi(o); err == nil {
				offset = val
			}
		}
		if limit > 100 {
			limit = 100
		}
		if limit < 1 {
			limit = 10
		}

		params := api.HitQueryParams{
			SiteID:    site.ID,
			UserID:    site.UserID,
			Start:     start,
			End:       end,
			Query:     q.Get("q"),
			SortField: q.Get("sort"),
			SortOrder: q.Get("order"),
			Limit:     limit,
			Offset:    offset,
			Filters:   filters,
			GoalIDs:   goalIDs,
			FunnelIDs: funnelIDs,
		}

		analyticsStore, err := h.ctx.AnalyticsStore(r.Context(), site.ID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to resolve analytics store", "error", err, "site_id", site.ID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		result, err := analyticsStore.GetHits(r.Context(), params)
		if err != nil {
			//nolint:gosec // site_id comes from a validated share-site association and is logged for diagnostics.
			shared.LoggerFromContext(r.Context()).Error("Failed to get share hits", "error", err, "site_id", site.ID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		shared.WriteJSON(r.Context(), w, http.StatusOK, result)
	}
}

func (h *handler) handleExportShareHits() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		site, ok := h.loadShareSite(w, r)
		if !ok {
			return
		}
		if !h.ensureSiteMatch(w, r, site) {
			return
		}

		q := r.URL.Query()

		now := time.Now().UTC()
		start := now.Add(-24 * time.Hour)
		end := now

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
			return
		}
		goalIDs, err := parseUUIDQueryParam(q, "goal_id")
		if err != nil {
			http.Error(w, "Invalid goal_id", http.StatusBadRequest)
			return
		}
		funnelIDs, err := parseUUIDQueryParam(q, "funnel_id")
		if err != nil {
			http.Error(w, "Invalid funnel_id", http.StatusBadRequest)
			return
		}

		format := exportfmt.Normalize(q.Get("format"), exportfmt.FormatCSV)

		params := api.HitQueryParams{
			SiteID:    site.ID,
			UserID:    site.UserID,
			Start:     start,
			End:       end,
			Query:     q.Get("q"),
			Filters:   filters,
			GoalIDs:   goalIDs,
			FunnelIDs: funnelIDs,
		}

		analyticsStore, err := h.ctx.AnalyticsStore(r.Context(), site.ID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to resolve analytics store", "error", err, "site_id", site.ID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		if format == exportfmt.FormatCSV {
			filename := fmt.Sprintf("hits_%s_%d.csv", site.ID, time.Now().Unix())
			w.Header().Set("Content-Type", exportfmt.ContentType(exportfmt.FormatCSV))
			w.Header().Set("Content-Disposition", "attachment; filename="+filename)

			if err := analyticsStore.ExportHitsCSV(r.Context(), params, w); err != nil {
				//nolint:gosec // site_id comes from a validated share-site association and is logged for diagnostics.
				shared.LoggerFromContext(r.Context()).Error("Failed to export share hits", "error", err, "site_id", site.ID)
			}
			return
		}

		filename, err := analyticsStore.ExportHitsFile(r.Context(), params, format)
		if err != nil {
			//nolint:gosec // site_id comes from a validated share-site association and is logged for diagnostics.
			shared.LoggerFromContext(r.Context()).Error("Failed to export share hits", "error", err, "site_id", site.ID)
			http.Error(w, "Failed to export hits", http.StatusInternalServerError)
			return
		}
		downloadName := fmt.Sprintf("hits_%s_%d.%s", site.ID, time.Now().Unix(), format)
		shared.ServeTempExportFile(w, r, filename, downloadName, exportfmt.ContentType(format), "hitkeep_hits_")

		go func() {
			cleanupShareHitsExportFile(filename)
		}()
	}
}

func cleanupShareHitsExportFile(filename string) {
	if filename == "" {
		return
	}

	cleaned := filepath.Clean(filename)
	base := filepath.Base(cleaned)
	if !strings.HasPrefix(base, "hitkeep_hits_") {
		return
	}

	tempDir := filepath.Clean(os.TempDir())
	rel, err := filepath.Rel(tempDir, cleaned)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return
	}

	//nolint:gosec // cleaned path is constrained to an app-owned temp export under os.TempDir.
	_ = os.Remove(cleaned)
}
