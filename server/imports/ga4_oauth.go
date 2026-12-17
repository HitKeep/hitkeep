package imports

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/appurl"
	authcore "hitkeep/auth"
	"hitkeep/database"
	"hitkeep/importables"
	"hitkeep/importables/ga4"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
)

const ga4OAuthCallbackPath = "/api/integrations/google-analytics/oauth/callback"

func (h *handler) registerGA4OAuth(mux *http.ServeMux, requireImportAccess func(http.HandlerFunc) http.HandlerFunc) {
	ctx := h.ctx
	if h.ga4Client == nil && ctx != nil && ctx.Config != nil {
		clientID, clientSecret := ctx.Config.GoogleAnalyticsOAuthCredentials()
		if clientID != "" && clientSecret != "" {
			h.ga4Client = ga4.NewOAuthClient(ga4.OAuthConfig{
				ClientID:     clientID,
				ClientSecret: clientSecret,
			})
		}
	}
	mux.HandleFunc("GET /api/sites/{id}/imports/ga4/oauth/status", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		HumanOnly:   true,
		RateLimiter: ctx.ApiLimiter,
	}, requireImportAccess(h.handleGA4OAuthStatus())))
	mux.HandleFunc("POST /api/sites/{id}/imports/ga4/oauth/connect", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		HumanOnly:   true,
		RateLimiter: ctx.AuthLimiter,
	}, requireImportAccess(h.handleGA4OAuthConnect())))
	mux.HandleFunc("DELETE /api/sites/{id}/imports/ga4/oauth", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		HumanOnly:   true,
		RateLimiter: ctx.ApiLimiter,
	}, requireImportAccess(h.handleGA4OAuthDisconnect())))
	mux.HandleFunc("GET /api/sites/{id}/imports/ga4/oauth/properties", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		HumanOnly:   true,
		RateLimiter: ctx.ApiLimiter,
	}, requireImportAccess(h.handleGA4OAuthProperties())))
	mux.HandleFunc("GET /api/sites/{id}/imports/ga4/oauth/properties/{propertyID}/streams", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		HumanOnly:   true,
		RateLimiter: ctx.ApiLimiter,
	}, requireImportAccess(h.handleGA4OAuthPropertyDetails())))
	mux.HandleFunc("POST /api/sites/{id}/imports/ga4/oauth/import", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		HumanOnly:   true,
		RateLimiter: ctx.AuthLimiter,
	}, requireImportAccess(h.handleGA4OAuthImport())))
	mux.HandleFunc("GET "+ga4OAuthCallbackPath, ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		HumanOnly:   true,
		RateLimiter: ctx.AuthLimiter,
	}, h.handleGA4OAuthCallback()))
}

func (h *handler) ga4OAuthClient() *ga4.OAuthClient {
	if h.ga4Client != nil {
		return h.ga4Client
	}
	if h.ctx == nil || h.ctx.Config == nil {
		return ga4.NewOAuthClient(ga4.OAuthConfig{})
	}
	clientID, clientSecret := h.ctx.Config.GoogleAnalyticsOAuthCredentials()
	return ga4.NewOAuthClient(ga4.OAuthConfig{
		ClientID:     clientID,
		ClientSecret: clientSecret,
	})
}

func (h *handler) ga4OAuthConfigured() bool {
	if h.ga4Client != nil {
		return true
	}
	if h.ctx == nil || h.ctx.Config == nil {
		return false
	}
	id, secret := h.ctx.Config.GoogleAnalyticsOAuthCredentials()
	return id != "" && secret != ""
}

func (h *handler) ga4OAuthRedirectURL() string {
	if h.ctx == nil || h.ctx.Config == nil {
		return ""
	}
	if configured := strings.TrimSpace(h.ctx.Config.GoogleAnalyticsRedirectURL); configured != "" {
		return configured
	}
	return appurl.Path(h.ctx.Config.PublicURL, ga4OAuthCallbackPath)
}

func (h *handler) ga4ReturnLocation(path string) string {
	if h.ctx != nil && h.ctx.Config != nil && strings.TrimSpace(h.ctx.Config.PublicURL) != "" {
		return appurl.Path(h.ctx.Config.PublicURL, path)
	}
	return path
}

func (h *handler) userCanImportSite(ctx context.Context, userID, siteID uuid.UUID) bool {
	if h.ctx == nil || h.ctx.Store == nil {
		return true
	}
	if role, err := h.ctx.Store.GetInstanceRole(ctx, userID); err == nil && role.HasPermission(authcore.PermInstanceManageImports) {
		return true
	}
	siteRole, err := h.ctx.Store.GetSiteRole(ctx, userID, siteID)
	return err == nil && siteRole.HasPermission(authcore.PermSiteManageData)
}

func (h *handler) handleGA4OAuthStatus() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
		if !ok {
			return
		}
		userID := shared.GetUserIDFromContext(r)
		resp := map[string]any{
			"configured": h.ga4OAuthConfigured(),
			"connected":  false,
		}
		if tok, ok := h.ctx.AuthState.GetGA4OAuthToken(userID, siteID); ok {
			resp["connected"] = true
			resp["expires_at"] = tok.ExpiresAt.UTC().Format(time.RFC3339)
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, resp)
	}
}

func (h *handler) handleGA4OAuthConnect() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
		if !ok {
			return
		}
		if !h.ga4OAuthConfigured() {
			http.Error(w, "Google Analytics OAuth is not configured on this instance", http.StatusPreconditionFailed)
			return
		}
		userID := shared.GetUserIDFromContext(r)
		returnPath := "/import-export/import?provider=ga4"
		state := h.ctx.AuthState.CreateGA4OAuthState(userID, siteID, returnPath, time.Now().UTC().Add(10*time.Minute))
		authURL, err := h.ga4OAuthClient().AuthCodeURL(state, h.ga4OAuthRedirectURL())
		if err != nil {
			http.Error(w, "Could not start Google Analytics authorization", http.StatusInternalServerError)
			return
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, map[string]string{"auth_url": authURL})
	}
}

func (h *handler) handleGA4OAuthCallback() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		userID := shared.GetUserIDFromContext(r)
		rawState := strings.TrimSpace(r.URL.Query().Get("state"))
		entry, ok := h.ctx.AuthState.ConsumeGA4OAuthState(rawState)
		if !ok || entry.UserID != userID || !h.userCanImportSite(r.Context(), userID, entry.SiteID) {
			http.Redirect(w, r, h.ga4ReturnLocation("/import-export/import?provider=ga4&ga4_oauth=error"), http.StatusSeeOther)
			return
		}
		if strings.TrimSpace(r.URL.Query().Get("error")) != "" {
			http.Redirect(w, r, h.ga4ReturnLocation(entry.ReturnPath+"&ga4_oauth=cancelled"), http.StatusSeeOther)
			return
		}
		code := strings.TrimSpace(r.URL.Query().Get("code"))
		if code == "" {
			http.Redirect(w, r, h.ga4ReturnLocation(entry.ReturnPath+"&ga4_oauth=error"), http.StatusSeeOther)
			return
		}
		tok, err := h.ga4OAuthClient().ExchangeCode(r.Context(), code, h.ga4OAuthRedirectURL())
		if err != nil {
			shared.LoggerFromContext(r.Context()).Warn("GA4 OAuth code exchange failed", "error", err, "site_id", entry.SiteID)
			http.Redirect(w, r, h.ga4ReturnLocation(entry.ReturnPath+"&ga4_oauth=error"), http.StatusSeeOther)
			return
		}
		h.ctx.AuthState.PutGA4OAuthToken(userID, entry.SiteID, tok.AccessToken, tok.ExpiresAt)
		http.Redirect(w, r, h.ga4ReturnLocation(entry.ReturnPath+"&ga4_oauth=connected"), http.StatusSeeOther)
	}
}

func (h *handler) handleGA4OAuthDisconnect() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
		if !ok {
			return
		}
		h.ctx.AuthState.DeleteGA4OAuthToken(shared.GetUserIDFromContext(r), siteID)
		shared.WriteJSON(r.Context(), w, http.StatusOK, map[string]any{"connected": false})
	}
}

func (h *handler) handleGA4OAuthProperties() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
		if !ok {
			return
		}
		userID := shared.GetUserIDFromContext(r)
		tok, ok := h.ctx.AuthState.GetGA4OAuthToken(userID, siteID)
		if !ok {
			http.Error(w, "Connect Google Analytics first", http.StatusUnauthorized)
			return
		}
		props, err := h.ga4OAuthClient().ListProperties(r.Context(), tok.AccessToken)
		if err != nil {
			h.writeGA4OAuthError(r.Context(), w, userID, siteID, err)
			return
		}
		if props == nil {
			props = []ga4.PropertySummary{}
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, map[string]any{"properties": props})
	}
}

func (h *handler) handleGA4OAuthPropertyDetails() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
		if !ok {
			return
		}
		propertyID := strings.TrimSpace(r.PathValue("propertyID"))
		userID := shared.GetUserIDFromContext(r)
		tok, ok := h.ctx.AuthState.GetGA4OAuthToken(userID, siteID)
		if !ok {
			http.Error(w, "Connect Google Analytics first", http.StatusUnauthorized)
			return
		}
		details, err := h.ga4OAuthClient().GetPropertyDetails(r.Context(), tok.AccessToken, propertyID)
		if err != nil {
			h.writeGA4OAuthError(r.Context(), w, userID, siteID, err)
			return
		}
		if details.Streams == nil {
			details.Streams = []ga4.WebStream{}
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, details)
	}
}

func (h *handler) handleGA4OAuthImport() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if h.ctx.Store == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}
		siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
		if !ok {
			return
		}
		userID := shared.GetUserIDFromContext(r)
		tok, ok := h.ctx.AuthState.GetGA4OAuthToken(userID, siteID)
		if !ok {
			http.Error(w, "Connect Google Analytics first", http.StatusUnauthorized)
			return
		}
		var req ga4.ImportParams
		if err := json.UnmarshalReadStrict(http.MaxBytesReader(w, r.Body, 8<<10), &req); err != nil {
			http.Error(w, "Invalid GA4 import request", http.StatusBadRequest)
			return
		}
		fromDate, toDate, err := req.Validate(time.Now())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		req.Host = strings.ToLower(strings.TrimSpace(req.Host))
		teamID, err := h.ctx.Store.GetSiteTenantID(r.Context(), siteID)
		if err != nil {
			http.Error(w, "Site unavailable", http.StatusServiceUnavailable)
			return
		}
		data, err := h.ga4OAuthClient().FetchAnalytics(r.Context(), tok.AccessToken, req)
		if err != nil {
			h.writeGA4OAuthError(r.Context(), w, userID, siteID, err)
			return
		}

		sourceName := fmt.Sprintf("ga4-oauth-property-%s-%s-%s.json", strings.TrimSpace(req.PropertyID), strings.TrimSpace(req.From), strings.TrimSpace(req.To))
		sum := sha256.Sum256([]byte(siteID.String() + ":" + sourceName + ":" + strings.TrimSpace(req.Host)))
		sourceHash := hex.EncodeToString(sum[:])

		job, release, err := h.ctx.Store.BeginGA4OAuthImport(r.Context(), siteID, userID, sourceHash)
		defer release()
		if err != nil {
			http.Error(w, "Could not start GA4 import", http.StatusInternalServerError)
			return
		}
		if job.Status == database.ImportStatusCompleted {
			writeStateConflict(w, r, "This source has already been imported")
			return
		}
		if current, err := h.ctx.Store.GetSiteTenantID(r.Context(), siteID); err != nil || current != teamID {
			h.failImport(r.Context(), job, "site changed during GA4 import")
			writeStateConflict(w, r, "Site changed during GA4 import")
			return
		}
		analyticsStore, err := h.ctx.AnalyticsStore(r.Context(), siteID)
		if err != nil {
			h.failImport(r.Context(), job, "could not resolve analytics store")
			http.Error(w, "Analytics store unavailable", http.StatusServiceUnavailable)
			return
		}
		fail := func(message string, cause error) {
			shared.LoggerFromContext(r.Context()).Error(message, "error", cause, "import_id", job.ID)
			h.abortGA4OAuthImport(r.Context(), analyticsStore, job, message)
			http.Error(w, message, http.StatusInternalServerError)
		}

		overlapPlan, err := analyticsStore.BuildImportOverlapPlan(r.Context(), siteID, fromDate, toDate)
		if err != nil {
			fail("Could not evaluate existing traffic overlap", err)
			return
		}

		sink, err := database.NewImportedDataSinkWithOptions(r.Context(), analyticsStore, siteID, job.ID, database.ImportedDataSinkOptions{
			Overlap: overlapPlan,
		})
		if err != nil {
			fail("Could not open analytics import sink", err)
			return
		}
		defer sink.Abort()

		var totalPageviews int64
		var skippedRows int64
		datasetCounts := map[string]struct{ rows, pageviews int64 }{}
		for _, row := range data.Traffic {
			if overlapPlan.SkipTrafficDate(row.Date) {
				skippedRows++
				continue
			}
			if err := sink.PutTraffic(r.Context(), importables.TrafficRow{
				Date:          row.Date,
				Visitors:      row.Visitors,
				Visits:        row.Visits,
				Pageviews:     row.Pageviews,
				Bounces:       row.Bounces,
				VisitDuration: row.VisitDuration,
				SourceFile:    sourceName,
			}); err != nil {
				sink.Abort()
				fail("Could not save GA4 traffic rows", err)
				return
			}
			totalPageviews += row.Pageviews
			c := datasetCounts["traffic"]
			c.rows++
			c.pageviews += row.Pageviews
			datasetCounts["traffic"] = c
		}
		for _, dim := range data.Dimensions {
			if overlapPlan.SkipTrafficDate(dim.Date) {
				skippedRows++
				continue
			}
			if err := sink.PutDimension(r.Context(), importables.DimensionRow{
				Date:          dim.Date,
				Dimension:     dim.Dimension,
				Name:          dim.Name,
				Visitors:      dim.Visitors,
				Visits:        dim.Visits,
				Pageviews:     dim.Pageviews,
				Bounces:       dim.Bounces,
				VisitDuration: dim.VisitDuration,
				SourceFile:    sourceName,
			}); err != nil {
				sink.Abort()
				fail("Could not save GA4 breakdown rows", err)
				return
			}
			c := datasetCounts[dim.Dimension]
			c.rows++
			c.pageviews += dim.Pageviews
			datasetCounts[dim.Dimension] = c
		}
		if err := sink.Flush(r.Context()); err != nil {
			fail("Could not commit GA4 import", err)
			return
		}

		datasets := make([]api.ImportDatasetSummary, 0, len(datasetCounts))
		for name, counts := range datasetCounts {
			datasets = append(datasets, api.ImportDatasetSummary{
				Name:         name,
				RowsAccepted: counts.rows,
				Pageviews:    counts.pageviews,
			})
		}
		warnings := make([]api.ImportWarning, 0, len(data.Warnings))
		for _, msg := range data.Warnings {
			warnings = append(warnings, api.ImportWarning{Code: "ga4_breakdown_skipped", Message: msg})
		}
		rowsImported := sink.Rows()
		manifest := &api.ImportManifest{
			Provider:     importables.ProviderGA4,
			SourceHash:   sourceHash,
			DateStart:    &fromDate,
			DateEnd:      &toDate,
			RowsScanned:  int64(len(data.Traffic) + len(data.Dimensions)),
			RowsAccepted: rowsImported,
			Datasets:     datasets,
			Warnings:     warnings,
			Overlap: api.ImportOverlapSummary{
				Policy:               database.ImportOverlapPolicySkipNativeDay,
				NativeTrafficDays:    len(overlapPlan.NativeTrafficDays),
				ImportedTrafficDays:  len(data.Traffic),
				EstimatedSkippedRows: skippedRows,
			},
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
		defer cancel()
		if err := h.ctx.Store.MarkImportCompleted(ctx, siteID, job.ID, rowsImported, manifest); err != nil {
			fail("Could not finalize GA4 import", err)
			return
		}

		h.appendImportAudit(ctx, r, siteID, job.ID, userID, importables.ProviderGA4, "import.completed", "success", fmt.Sprintf("GA4 OAuth import completed (%d rows, %d pageviews)", rowsImported, totalPageviews))
		h.publishImportChange(siteID, rowsImported)
		h.emitImportEvent(ctx, siteID, job.ID)
		completed, err := h.ctx.Store.GetSiteImport(ctx, siteID, job.ID)
		if err != nil || completed == nil {
			job.Status = database.ImportStatusCompleted
			job.Manifest = manifest
			job.RowsScanned, job.RowsImported = manifest.RowsScanned, rowsImported
			completed = job
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, completed)
	}
}

func (h *handler) writeGA4OAuthError(ctx context.Context, w http.ResponseWriter, userID, siteID uuid.UUID, err error) {
	switch {
	case errors.Is(err, ga4.ErrOAuthUnauthorized):
		h.ctx.AuthState.DeleteGA4OAuthToken(userID, siteID)
		http.Error(w, err.Error(), http.StatusUnauthorized)
	case errors.Is(err, ga4.ErrOAuthNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, ga4.ErrOAuthQuota):
		http.Error(w, err.Error(), http.StatusTooManyRequests)
	default:
		shared.LoggerFromContext(ctx).Warn("GA4 OAuth API request failed", "error", err, "site_id", siteID)
		http.Error(w, "Google Analytics API request failed", http.StatusBadGateway)
	}
}

func (h *handler) abortGA4OAuthImport(ctx context.Context, store *database.Store, job *api.ImportJob, message string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if removed, err := store.DeleteImportedDataForImport(ctx, job.SiteID, job.ID); err != nil {
		shared.LoggerFromContext(ctx).Error("Could not clear partial GA4 import", "error", err, "import_id", job.ID)
		message = "partial data may remain after import failure. Delete this import to retry cleanup"
	} else if removed > 0 {
		h.publishImportChange(job.SiteID, removed)
	}
	h.failImport(ctx, job, message)
}

func (h *handler) recoverGA4OAuthImport(ctx context.Context, siteID, importID uuid.UUID) {
	job, release, err := h.ctx.Store.SiteImportForMutation(ctx, siteID, importID)
	defer release()
	if err != nil || job == nil || job.Status != database.ImportStatusRunning {
		return
	}
	store, err := h.ctx.AnalyticsStore(ctx, siteID)
	if err != nil {
		shared.LoggerFromContext(ctx).Error("GA4 import cleanup deferred", "error", err, "import_id", importID)
		return
	}
	h.abortGA4OAuthImport(ctx, store, job, "Google Analytics import was interrupted. Start it again.")
}
