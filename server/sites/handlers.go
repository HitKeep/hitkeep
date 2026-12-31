package sites

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/assetstore"
	authcore "hitkeep/auth"
	"hitkeep/database"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
	"hitkeep/webhooks"
)

type handler struct {
	ctx *shared.Context
}

func (h *handler) getSitesByTeam(w http.ResponseWriter, r *http.Request) {
	teams, err := h.ctx.Store.GetSitesByTeam(r.Context(), shared.GetUserIDFromContext(r))
	if err != nil {
		shared.LoggerFromContext(r.Context()).Error("Failed to list sites by team", "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	shared.WriteJSON(r.Context(), w, http.StatusOK, teams)
}

func Register(mux *http.ServeMux, ctx *shared.Context) {
	h := &handler{ctx: ctx}
	requireExclusionAccess := ctx.RequireSiteOrInstancePermission(authcore.PermSiteManageData, authcore.PermInstanceManageSiteExclusions)

	mux.HandleFunc("GET /api/sites/{id}/early-warning", ctx.Handler(shared.HandlerConfig{OAuthScope: "analytics:read", SitePerm: authcore.PermSiteView, RateLimiter: ctx.ApiLimiter}, h.earlyWarning))
	for _, method := range []string{"GET", "PUT", "PATCH"} {
		mux.HandleFunc(method+" /api/sites/{id}/traffic-alerts", ctx.Handler(shared.HandlerConfig{SitePerm: authcore.PermSiteManageData, RateLimiter: ctx.ApiLimiter}, h.trafficAlerts))
	}
	mux.HandleFunc("GET /api/sites", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "sites:read",
		RequireAuth: true,
		AllowAPIKey: true,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetSites()))
	mux.HandleFunc("GET /api/sites/by-team", ctx.Handler(shared.HandlerConfig{HumanOnly: true, RateLimiter: ctx.ApiLimiter}, h.getSitesByTeam))
	mux.HandleFunc("GET /api/sites/overview", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		AllowAPIKey: true,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetSitesOverviewStats()))
	mux.HandleFunc("POST /api/sites", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleCreateSite(uuid.Nil)))
	mux.HandleFunc("DELETE /api/sites/{id}", ctx.Handler(shared.HandlerConfig{
		SitePerm:    authcore.PermSiteDelete,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleDeleteSite()))
	mux.HandleFunc("GET /api/sites/{id}/stats", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "analytics:read",
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetSiteStats()))
	mux.HandleFunc("GET /api/sites/{id}/breakdown", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "analytics:read",
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetSiteStatsReport(true)))
	mux.HandleFunc("GET /api/sites/{id}/entry-journeys", ctx.Handler(shared.HandlerConfig{OAuthScope: "analytics:read", SitePerm: authcore.PermSiteView, RateLimiter: ctx.ApiLimiter}, func(w http.ResponseWriter, r *http.Request) {
		if id, ok := shared.PathUUID(w, r, "id", "Invalid site ID"); ok {
			ctx.ServeEntryJourneys(w, r, id)
		}
	}))
	mux.HandleFunc("GET /api/sites/{id}/broken-links", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "analytics:read",
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleBrokenLinks))
	mux.HandleFunc("GET /api/sites/{id}/visible-time", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "analytics:read",
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetSiteVisibleTime()))
	mux.HandleFunc("GET /api/sites/{id}/excluded-crawlers", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "analytics:read",
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetExcludedCrawlers))
	mux.HandleFunc("POST /api/sites/{id}/stats/reset", ctx.Handler(shared.HandlerConfig{
		SitePerm:    authcore.PermSiteDelete,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleResetSiteStats()))
	mux.HandleFunc("GET /api/sites/{id}/setup-state", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "analytics:read",
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetSiteSetupState()))
	mux.HandleFunc("GET /api/sites/{id}/tracking/status", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "analytics:read",
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetSiteTrackingStatus()))
	mux.HandleFunc("GET /api/sites/{id}/tracking-domain-options", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "analytics:read",
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetSiteTrackingDomainOptions()))
	mux.HandleFunc("GET /api/sites/{id}/hits", ctx.Handler(shared.HandlerConfig{
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetSiteHits()))
	mux.HandleFunc("GET /api/sites/{id}/hits/export", ctx.Handler(shared.HandlerConfig{
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleExportSiteHits()))
	mux.HandleFunc("GET /api/sites/{id}/realtime", ctx.Handler(shared.HandlerConfig{
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetSiteRealtime()))
	mux.HandleFunc("GET /api/sites/{id}/ecommerce", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "analytics:read",
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetSiteEcommerceSummary()))
	mux.HandleFunc("GET /api/sites/{id}/ecommerce/transactions/export", ctx.Handler(shared.HandlerConfig{
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleExportTransactions()))
	mux.HandleFunc("GET /api/sites/{id}/ecommerce/timeseries", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "analytics:read",
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetSiteEcommerceTimeseries()))
	mux.HandleFunc("GET /api/sites/{id}/ecommerce/products", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "analytics:read",
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetSiteEcommerceProducts()))
	mux.HandleFunc("GET /api/sites/{id}/ecommerce/sources", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "analytics:read",
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetSiteEcommerceSources()))
	mux.HandleFunc("GET /api/sites/{id}/ai-activity", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "analytics:read",
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetSiteAIActivity()))
	mux.HandleFunc("GET /api/sites/{id}/web-vitals/summary", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "analytics:read",
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetSiteWebVitalsSummary()))
	mux.HandleFunc("GET /api/sites/{id}/web-vitals/timeseries", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "analytics:read",
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetSiteWebVitalsTimeseries()))
	mux.HandleFunc("GET /api/sites/{id}/web-vitals/pages", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "analytics:read",
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetSiteWebVitalsPages()))
	mux.HandleFunc("GET /api/sites/{id}/web-vitals/breakdown", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "analytics:read",
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetSiteWebVitalsBreakdown()))
	mux.HandleFunc("GET /api/favicon/{domain}", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetFavicon()))
	mux.HandleFunc("PUT /api/sites/{id}/domain", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "sites:write",
		SitePerm:    authcore.PermSiteManageData,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleRenameSiteDomain()))
	mux.HandleFunc("PUT /api/sites/{id}/retention", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "sites:write",
		SitePerm:    authcore.PermSiteManageData,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleUpdateSiteRetention()))
	mux.HandleFunc("POST /api/sites/{id}/transfer-team", ctx.Handler(shared.HandlerConfig{
		SitePerm:    authcore.PermSiteManageTeam,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleTransferSiteTeam()))
	mux.HandleFunc("GET /api/sites/{id}/exclusions", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "sites:write",
		RequireAuth: true,
		AllowAPIKey: true,
		RateLimiter: ctx.ApiLimiter,
	}, requireExclusionAccess(h.handleListSiteExclusions())))
	mux.HandleFunc("POST /api/sites/{id}/exclusions", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "sites:write",
		RequireAuth: true,
		AllowAPIKey: true,
		RateLimiter: ctx.ApiLimiter,
	}, requireExclusionAccess(h.handleCreateSiteExclusion())))
	mux.HandleFunc("DELETE /api/sites/{id}/exclusions/{ruleID}", ctx.Handler(shared.HandlerConfig{
		OAuthScope:  "sites:write",
		RequireAuth: true,
		AllowAPIKey: true,
		RateLimiter: ctx.ApiLimiter,
	}, requireExclusionAccess(h.handleDeleteSiteExclusion())))
}

var domainRegex = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)+$`)

// normalizeSiteDomain lowercases and validates a user-supplied site domain.
// It returns the normalized domain, or a user-facing error message.
func normalizeSiteDomain(raw string) (string, string) {
	domain := strings.ToLower(strings.TrimSpace(raw))
	if domain == "" {
		return "", "Domain is required"
	}
	if strings.Contains(domain, "://") {
		return "", "Domain must not contain protocol (http:// or https://)"
	}
	if strings.HasPrefix(domain, "www.") {
		return "", "Domain must not start with 'www.' (we track subdomains automatically)"
	}
	if len(domain) > 253 || net.ParseIP(domain) != nil || !domainRegex.MatchString(domain) {
		return "", "Invalid domain format (e.g. example.com)"
	}
	return domain, ""
}

func canManageTenantRole(role string) bool {
	switch strings.TrimSpace(strings.ToLower(role)) {
	case database.TenantRoleOwner, database.TenantRoleAdmin:
		return true
	default:
		return false
	}
}

func (h *handler) handleGetSites() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID := shared.GetUserIDFromContext(r)
		apiClientAuth, _ := r.Context().Value(shared.APIClientAuthKey).(*database.APIClientAuth)
		grant, _ := r.Context().Value(shared.OAuthGrantKey).(*authcore.OAuthGrant)
		if userID == uuid.Nil && apiClientAuth == nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		if h.ctx.Store == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}

		var (
			sites []api.Site
			err   error
		)
		switch {
		case grant != nil:
			sites, err = h.ctx.ListOAuthSites(r.Context(), grant, h.ctx.OAuthProvider.Resource("api"), "sites:read")
		case userID != uuid.Nil:
			sites, err = h.ctx.Store.GetSites(r.Context(), userID)
		case apiClientAuth != nil && apiClientAuth.TenantID != uuid.Nil:
			sites, err = h.ctx.Store.ListSitesForTenant(r.Context(), apiClientAuth.TenantID)
		default:
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to get sites", "error", err, "user_id", userID, "tenant_id", apiClientAuthTenantID(apiClientAuth))
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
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

		shared.WriteJSON(r.Context(), w, http.StatusOK, sites)
	}
}

func apiClientAuthTenantID(authz *database.APIClientAuth) uuid.UUID {
	if authz == nil {
		return uuid.Nil
	}
	return authz.TenantID
}

// CreateSite reuses the normal creation policies for authenticated onboarding flows.
func CreateSite(ctx *shared.Context, expectedTeamID uuid.UUID) http.HandlerFunc {
	return (&handler{ctx: ctx}).handleCreateSite(expectedTeamID)
}

func (h *handler) handleCreateSite(expectedTeamID uuid.UUID) http.HandlerFunc {
	type request struct {
		Domain string `json:"domain"`
	}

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

		var req request
		if err := json.UnmarshalRead(r.Body, &req); err != nil {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}

		domain, validationErr := normalizeSiteDomain(req.Domain)
		if validationErr != "" {
			http.Error(w, validationErr, http.StatusBadRequest)
			return
		}

		teamID, err := h.ctx.Store.GetActiveTenantID(r.Context(), userID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to resolve active team for site creation", "error", err, "user_id", userID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if expectedTeamID != uuid.Nil && teamID != expectedTeamID {
			writeCreateSiteError(r.Context(), w, database.ErrActiveTenantChanged, 0)
			return
		}
		if !shared.CheckAgentTeam(w, r, teamID) {
			return
		}
		limit := h.ctx.Limits().TeamSiteLimit(r.Context(), teamID)
		site, err := h.ctx.Store.CreateSiteWithQuota(r.Context(), userID, teamID, domain, limit)
		if err != nil {
			if writeCreateSiteError(r.Context(), w, err, limit) {
				return
			}
			shared.LoggerFromContext(r.Context()).Error("Failed to create site", "error", err, "domain", domain)
			http.Error(w, "Failed to create site (domain might already exist)", http.StatusConflict)
			return
		}

		if h.ctx.Config.DataRetentionDays > 0 {
			if err := h.ctx.Store.UpdateSiteRetention(r.Context(), site.ID, userID, h.ctx.Config.DataRetentionDays, true); err != nil {
				shared.LoggerFromContext(r.Context()).Warn("Failed to set default data retention policy", "site_id", site.ID, "error", err)
			} else {
				site.DataRetentionDays = h.ctx.Config.DataRetentionDays
			}
		}

		if h.ctx.TenantStores != nil {
			if err := h.ctx.TenantStores.SyncSite(r.Context(), site.ID); err != nil {
				shared.LoggerFromContext(r.Context()).Error("Failed to sync tenant site mirror after create", "error", err, "site_id", site.ID)
				http.Error(w, "Failed to create site", http.StatusInternalServerError)
				return
			}
		}
		h.refreshIPFilter(r.Context())

		if teamID, err := h.ctx.Store.GetSiteTenantID(r.Context(), site.ID); err == nil {
			if _, conversionErr := h.ctx.Store.RecordCloudConversionEvent(r.Context(), database.CloudConversionEvent{
				TenantID:  teamID,
				EventName: database.CloudConversionFirstSiteCreated,
			}); conversionErr != nil {
				shared.LoggerFromContext(r.Context()).Warn("Failed to record first site conversion", "error", conversionErr, "team_id", teamID, "site_id", site.ID)
			}
			h.ctx.AppendAuditEvent(r.Context(), r, shared.AuditEvent{
				ActorID:     userID,
				TeamID:      teamID,
				Action:      "site.created",
				TargetType:  "site",
				TargetID:    site.ID.String(),
				TargetLabel: site.Domain,
				Outcome:     "success",
				Details:     fmt.Sprintf("Site %s created", site.Domain),
			})
		}

		shared.LoggerFromContext(r.Context()).Info("Site created", "id", site.ID, "domain", domain, "user_id", userID)
		h.ctx.EmitWebhookEvent(r.Context(), webhooks.Event{
			Type:   webhooks.EventSiteCreated,
			SiteID: &site.ID,
			Data:   webhooks.SiteData{Site: webhooks.SiteSnapshot(*site, teamID), Actor: webhooks.Actor(userID)},
		})
		shared.WriteJSON(r.Context(), w, http.StatusOK, site)
	}
}

func writeCreateSiteError(ctx context.Context, w http.ResponseWriter, err error, limit int) bool {
	switch {
	case errors.Is(err, database.ErrSiteLimitReached):
		shared.WriteJSON(ctx, w, http.StatusForbidden, map[string]any{"error": "Site limit reached", "code": "site_limit_reached", "limit": limit})
	case errors.Is(err, database.ErrActiveTenantChanged):
		http.Error(w, "Active team changed; retry", http.StatusConflict)
	default:
		return false
	}
	return true
}

func (h *handler) handleDeleteSite() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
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

		userID := shared.GetUserIDFromContext(r)
		site, err := h.ctx.Store.GetSiteByID(r.Context(), siteID)
		if err != nil || site == nil {
			http.Error(w, "Site not found", http.StatusNotFound)
			return
		}
		siteLabel := site.Domain
		teamID, teamErr := h.ctx.Store.GetSiteTenantID(r.Context(), siteID)
		if teamErr != nil {
			http.Error(w, "Failed to load site team", http.StatusInternalServerError)
			return
		}
		if err := h.ctx.DeleteSiteWithWebhookEvent(r.Context(), siteID, webhooks.SiteData{Site: webhooks.SiteSnapshot(*site, teamID), Actor: webhooks.Actor(userID)}); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to delete site", "error", err, "site_id", siteID)
			http.Error(w, "Failed to delete site", http.StatusInternalServerError)
			return
		}
		if h.ctx.Config != nil {
			if err := assetstore.New(h.ctx.Config.DataPath).DeleteQRCodeAssetsForSite(siteID); err != nil {
				shared.LoggerFromContext(r.Context()).Warn("Failed to delete QR asset files for deleted site", "error", err, "site_id", siteID)
			}
		}

		if teamErr == nil {
			h.ctx.AppendAuditEvent(r.Context(), r, shared.AuditEvent{
				ActorID:     userID,
				TeamID:      teamID,
				Action:      "site.deleted",
				TargetType:  "site",
				TargetID:    siteID.String(),
				TargetLabel: siteLabel,
				Outcome:     "success",
				Details:     fmt.Sprintf("Site %s deleted", siteLabel),
			})
		}

		w.WriteHeader(http.StatusOK)
		if err := json.MarshalWrite(w, map[string]string{"status": "ok"}); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to encode response", "error", err)
		}
	}
}

func (h *handler) handleResetSiteStats() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.ctx.Store == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}
		if apiClientAuth, _ := r.Context().Value(shared.APIClientAuthKey).(*database.APIClientAuth); apiClientAuth != nil {
			http.Error(w, "Dashboard session required", http.StatusForbidden)
			return
		}

		siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
		if !ok {
			return
		}

		site, err := h.ctx.Store.GetSiteByID(r.Context(), siteID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to get site for stats reset", "error", err, "site_id", siteID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if site == nil {
			http.Error(w, "Site not found", http.StatusNotFound)
			return
		}

		var req api.SiteStatsResetRequest
		if err := json.UnmarshalRead(http.MaxBytesReader(w, r.Body, 1<<20), &req); err != nil {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}
		if !strings.EqualFold(strings.TrimSpace(req.ConfirmDomain), strings.TrimSpace(site.Domain)) {
			http.Error(w, "Confirmation does not match site domain", http.StatusBadRequest)
			return
		}

		var result api.SiteStatsResetResponse
		if h.ctx.TenantStores != nil {
			result, err = h.ctx.TenantStores.ResetSiteStats(r.Context(), siteID)
		} else {
			result, err = h.ctx.Store.ResetSiteStats(r.Context(), siteID)
		}
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to reset site stats", "error", err, "site_id", siteID)
			http.Error(w, "Failed to reset site stats", http.StatusInternalServerError)
			return
		}

		teamID, err := h.ctx.Store.GetSiteTenantID(r.Context(), siteID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to resolve site team for stats reset audit", "error", err, "site_id", siteID)
			http.Error(w, "Failed to audit site stats reset", http.StatusInternalServerError)
			return
		}
		userID := shared.GetUserIDFromContext(r)
		if err := h.ctx.AppendAuditEventChecked(r.Context(), r, shared.AuditEvent{
			ActorID:     userID,
			TeamID:      teamID,
			Action:      "site.stats_reset",
			TargetType:  "site",
			TargetID:    siteID.String(),
			TargetLabel: site.Domain,
			Outcome:     "success",
			Details: fmt.Sprintf(
				"Reset stats for %s; rows_cleared=%d imports_marked_deleted=%d families=%s",
				site.Domain,
				result.RowsCleared,
				result.ImportsMarkedDeleted,
				strings.Join(result.FamiliesCleared, ","),
			),
		}); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to append site stats reset audit", "error", err, "site_id", siteID)
			http.Error(w, "Failed to audit site stats reset", http.StatusInternalServerError)
			return
		}

		shared.WriteJSON(r.Context(), w, http.StatusOK, result)
	}
}

func (h *handler) handleRenameSiteDomain() http.HandlerFunc {
	type request struct {
		Domain string `json:"domain"`
	}

	return func(w http.ResponseWriter, r *http.Request) {
		if h.ctx.Store == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}

		siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
		if !ok {
			return
		}

		site, err := h.ctx.Store.GetSiteByID(r.Context(), siteID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to get site for domain rename", "error", err, "site_id", siteID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if site == nil {
			http.Error(w, "Site not found", http.StatusNotFound)
			return
		}

		var req request
		if err := json.UnmarshalRead(http.MaxBytesReader(w, r.Body, 1<<20), &req); err != nil {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}

		domain, validationErr := normalizeSiteDomain(req.Domain)
		if validationErr != "" {
			http.Error(w, validationErr, http.StatusBadRequest)
			return
		}

		oldDomain := site.Domain
		if domain != oldDomain {
			existing, err := h.ctx.Store.FindSiteByDomain(r.Context(), domain)
			if err != nil {
				shared.LoggerFromContext(r.Context()).Error("Failed to check domain availability", "error", err, "domain", domain)
				http.Error(w, "Internal server error", http.StatusInternalServerError)
				return
			}
			if existing != nil {
				http.Error(w, "Domain already in use by another site", http.StatusConflict)
				return
			}

			if err := h.ctx.Store.UpdateSiteDomain(r.Context(), siteID, domain); err != nil {
				shared.LoggerFromContext(r.Context()).Error("Failed to rename site domain", "error", err, "site_id", siteID, "domain", domain)
				http.Error(w, "Internal server error", http.StatusInternalServerError)
				return
			}

			if h.ctx.TenantStores != nil {
				if err := h.ctx.TenantStores.SyncSite(r.Context(), siteID); err != nil {
					shared.LoggerFromContext(r.Context()).Error("Failed to sync tenant site mirror after domain rename", "error", err, "site_id", siteID)
					http.Error(w, "Internal server error", http.StatusInternalServerError)
					return
				}
			}

			site.Domain = domain
			userID := shared.GetUserIDFromContext(r)
			if teamID, err := h.ctx.Store.GetSiteTenantID(r.Context(), siteID); err == nil {
				h.ctx.AppendAuditEvent(r.Context(), r, shared.AuditEvent{
					ActorID:     userID,
					TeamID:      teamID,
					Action:      "site.domain_renamed",
					TargetType:  "site",
					TargetID:    siteID.String(),
					TargetLabel: domain,
					Outcome:     "success",
					Details:     fmt.Sprintf("Domain renamed from %s to %s", oldDomain, domain),
				})
				h.ctx.EmitWebhookEvent(r.Context(), webhooks.Event{
					Type: webhooks.EventSiteUpdated, SiteID: &siteID,
					Data: webhooks.SiteData{Site: webhooks.SiteSnapshot(*site, teamID), Actor: webhooks.Actor(userID),
						Changes: &webhooks.SiteChanges{Domain: webhooks.Changed(oldDomain, domain)}},
				})
			}
			shared.LoggerFromContext(r.Context()).Info("Site domain renamed", "site_id", siteID, "old_domain", oldDomain, "new_domain", domain, "user_id", userID)
		}

		shared.WriteJSON(r.Context(), w, http.StatusOK, site)
	}
}

func (h *handler) handleUpdateSiteRetention() http.HandlerFunc {
	type request struct {
		Days int `json:"days"`
	}

	return func(w http.ResponseWriter, r *http.Request) {
		userID := shared.GetUserIDFromContext(r)
		if userID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		siteIDStr := r.PathValue("id")
		siteID, err := uuid.Parse(siteIDStr)
		if err != nil {
			http.Error(w, "Invalid site_id", http.StatusBadRequest)
			return
		}

		var site *api.Site
		if grant, _ := r.Context().Value(shared.OAuthGrantKey).(*authcore.OAuthGrant); grant != nil {
			// The shared guard already checked the consent team and current site authority.
			site, err = h.ctx.Store.GetSiteByID(r.Context(), siteID)
		} else {
			site, err = h.ctx.Store.GetSite(r.Context(), siteID, userID)
		}
		if err != nil || site == nil || site.UserID != userID {
			http.Error(w, "Site not found", http.StatusNotFound)
			return
		}

		var req request
		if err := json.UnmarshalRead(r.Body, &req); err != nil {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}

		if req.Days < 0 {
			http.Error(w, "Retention days must be non-negative", http.StatusBadRequest)
			return
		}

		if err := h.ctx.Store.UpdateSiteRetention(r.Context(), siteID, userID, req.Days, false); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to update site retention", "error", err, "site_id", siteID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		if h.ctx.TenantStores != nil {
			if err := h.ctx.TenantStores.SyncSite(r.Context(), siteID); err != nil {
				shared.LoggerFromContext(r.Context()).Error("Failed to sync tenant site mirror after retention update", "error", err, "site_id", siteID)
				http.Error(w, "Internal server error", http.StatusInternalServerError)
				return
			}
		}

		if teamID, err := h.ctx.Store.GetSiteTenantID(r.Context(), siteID); err == nil {
			h.ctx.AppendAuditEvent(r.Context(), r, shared.AuditEvent{
				ActorID:     userID,
				TeamID:      teamID,
				Action:      "site.retention_updated",
				TargetType:  "site",
				TargetID:    siteID.String(),
				TargetLabel: site.Domain,
				Outcome:     "success",
				Details:     fmt.Sprintf("Retention updated to %d days for %s", req.Days, site.Domain),
			})
			changes := &webhooks.SiteChanges{DataRetentionDays: webhooks.Changed(site.DataRetentionDays, req.Days)}
			site.DataRetentionDays = req.Days
			h.ctx.EmitWebhookEvent(r.Context(), webhooks.Event{
				Type: webhooks.EventSiteUpdated, SiteID: &siteID,
				Data: webhooks.SiteData{Site: webhooks.SiteSnapshot(*site, teamID), Actor: webhooks.Actor(userID), Changes: changes},
			})
		}

		w.WriteHeader(http.StatusOK)
	}
}

func (h *handler) handleTransferSiteTeam() http.HandlerFunc {
	type request struct {
		TeamID string `json:"team_id"`
	}

	return func(w http.ResponseWriter, r *http.Request) {
		if h.ctx.Store == nil || h.ctx.TenantStores == nil {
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

		var req request
		if err := json.UnmarshalReadStrict(http.MaxBytesReader(w, r.Body, 1<<20), &req); err != nil {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}

		destinationTeamID, err := uuid.Parse(strings.TrimSpace(req.TeamID))
		if err != nil {
			http.Error(w, "Invalid team_id", http.StatusBadRequest)
			return
		}

		destinationRole, err := h.ctx.Store.GetTenantRole(r.Context(), destinationTeamID, userID)
		if err != nil || !canManageTenantRole(destinationRole) {
			http.Error(w, "Access denied", http.StatusForbidden)
			return
		}

		sourceTeamID, err := h.ctx.Store.GetSiteTenantID(r.Context(), siteID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to resolve source team for site transfer", "error", err, "site_id", siteID, "user_id", userID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		searchConsoleMapping, err := h.googleSearchConsoleMappingForTransfer(r, siteID, sourceTeamID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to load Search Console mapping before site transfer", "error", err, "site_id", siteID, "source_team_id", sourceTeamID, "user_id", userID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		site, _ := h.ctx.Store.GetSiteByID(r.Context(), siteID)
		siteLabel := siteID.String()
		if site != nil && site.Domain != "" {
			siteLabel = site.Domain
		}
		auditEntries, err := h.siteTransferAuditEntries(r, userID, sourceTeamID, destinationTeamID, siteID, siteLabel, searchConsoleMapping)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to build site transfer audit entries", "error", err, "site_id", siteID, "source_team_id", sourceTeamID, "destination_team_id", destinationTeamID, "user_id", userID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		limit := h.ctx.Limits().TeamSiteLimit(r.Context(), destinationTeamID)
		if err := h.ctx.TenantStores.TransferSiteWithQuota(r.Context(), siteID, destinationTeamID, limit, auditEntries...); err != nil {
			if writeCreateSiteError(r.Context(), w, err, limit) {
				return
			}
			shared.LoggerFromContext(r.Context()).Error("Failed to transfer site to team", "error", err, "site_id", siteID, "source_team_id", sourceTeamID, "destination_team_id", destinationTeamID, "user_id", userID)
			http.Error(w, "Failed to transfer site", http.StatusInternalServerError)
			return
		}
		h.refreshIPFilter(r.Context())

		shared.WriteJSON(r.Context(), w, http.StatusOK, map[string]any{
			"status":              "ok",
			"site_id":             siteID,
			"source_team_id":      sourceTeamID,
			"destination_team_id": destinationTeamID,
		})
	}
}

func (h *handler) googleSearchConsoleMappingForTransfer(r *http.Request, siteID, sourceTeamID uuid.UUID) (*database.GoogleSearchConsoleSiteMapping, error) {
	mapping, err := h.ctx.Store.GetGoogleSearchConsoleSiteMappingForTeam(r.Context(), siteID, sourceTeamID)
	if err != nil {
		return nil, err
	}
	return mapping, nil
}

func (h *handler) siteTransferAuditEntries(r *http.Request, userID, sourceTeamID, destinationTeamID, siteID uuid.UUID, siteLabel string, mapping *database.GoogleSearchConsoleSiteMapping) ([]database.AuditEntryParams, error) {
	events := make([]shared.AuditEvent, 0, 3)
	events = append(events,
		shared.AuditEvent{
			ActorID:     userID,
			TeamID:      sourceTeamID,
			Action:      "site.transferred_out",
			TargetType:  "site",
			TargetID:    siteID.String(),
			TargetLabel: siteLabel,
			Outcome:     "success",
			Details:     fmt.Sprintf("Site %s moved to team %s", siteLabel, destinationTeamID),
		},
		shared.AuditEvent{
			ActorID:     userID,
			TeamID:      destinationTeamID,
			Action:      "site.transferred_in",
			TargetType:  "site",
			TargetID:    siteID.String(),
			TargetLabel: siteLabel,
			Outcome:     "success",
			Details:     fmt.Sprintf("Site %s moved into this team", siteLabel),
		},
	)
	if mapping == nil {
		return h.auditParamsForEvents(r, events)
	}
	events = append(events, shared.AuditEvent{
		ActorID:     userID,
		TeamID:      sourceTeamID,
		Action:      "google_search_console.property_unmapped",
		TargetType:  "site",
		TargetID:    siteID.String(),
		TargetLabel: siteLabel,
		Outcome:     "success",
		Details:     fmt.Sprintf("old_property_uri=%s;new_property_uri=;reason=site_transfer", mapping.PropertyURI),
	})
	return h.auditParamsForEvents(r, events)
}

func (h *handler) auditParamsForEvents(r *http.Request, events []shared.AuditEvent) ([]database.AuditEntryParams, error) {
	entries := make([]database.AuditEntryParams, 0, len(events))
	for _, event := range events {
		params, err := h.ctx.BuildAuditEntryParams(r.Context(), r, event)
		if err != nil {
			return nil, err
		}
		entries = append(entries, params)
	}
	return entries, nil
}
