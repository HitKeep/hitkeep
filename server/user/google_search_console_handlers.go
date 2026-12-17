package user

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/appurl"
	authcore "hitkeep/auth"
	"hitkeep/database"
	json "hitkeep/jsonapi"
	"hitkeep/searchconsole"
	"hitkeep/server/shared"
	"hitkeep/worker"
)

const (
	googleSearchConsoleStatusConnected          = "connected"
	googleSearchConsoleStatusDisconnected       = "disconnected"
	googleSearchConsoleStatusCredentialsMissing = "credentials_missing"
)

func (h *handler) handleGetGoogleSearchConsoleStatus() http.HandlerFunc {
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

		teamID, role, ok := h.resolveGoogleSearchConsoleTeamAccess(w, r, userID)
		if !ok {
			return
		}

		status := h.buildGoogleSearchConsoleStatus(r, teamID, role)
		shared.WriteJSON(r.Context(), w, http.StatusOK, status)
	}
}

func (h *handler) handleConnectGoogleSearchConsole() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if len(r.Header.Values(shared.NativeManagementHeader)) > 0 {
			shared.NativeManagementHeaders(w)
		}
		userID := shared.GetUserIDFromContext(r)
		if userID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		if h.ctx.Store == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}

		teamID, ok := h.requireGoogleSearchConsoleManager(w, r, userID)
		if !ok {
			return
		}
		if !h.googleSearchConsoleCredentialsConfigured() {
			h.appendGoogleSearchConsoleAudit(r, teamID, userID, "google_search_console.connect_failed", "failure", "credentials_missing")
			writeTeamActionError(r.Context(), w, http.StatusPreconditionFailed, "credentials_missing", "Google Search Console credentials are not configured")
			return
		}

		if !validateGoogleSearchConsoleConnectRequest(w, r) {
			return
		}
		management, valid := shared.NativeManagementReference(r)
		if !valid {
			http.Error(w, "Invalid management reference", 400)
			return
		}
		if management != "" && !h.ctx.NativeManagementOperation(w, r, management, shared.NativeManagement{Action: "search_console_connect", TeamID: teamID}, "", true) {
			return
		}
		state := h.ctx.AuthState.CreateGoogleSearchConsoleOAuthState(userID, teamID, googleSearchConsoleConnectionPath, time.Now().UTC().Add(10*time.Minute))

		if management != "" {
			h.ctx.AuthState.BindGoogleSearchConsoleManagement(state, management)
			if !h.ctx.AuthState.BindNativeManagementOperation(management, state) {
				http.Error(w, "Management authorization unavailable", http.StatusForbidden)
				return
			}
		}
		client := h.googleSearchConsoleClient()
		authURL, err := client.AuthCodeURL(state, h.googleSearchConsoleRedirectURL())
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to build Google Search Console OAuth URL", "category", searchconsole.ClassifyError(err), "team_id", teamID)
			http.Error(w, "Could not start Google Search Console connection", http.StatusInternalServerError)
			return
		}

		shared.WriteJSON(r.Context(), w, http.StatusOK, api.GoogleSearchConsoleConnectResponse{AuthURL: authURL})
	}
}

func (h *handler) handleListGoogleSearchConsoleProperties() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		userID := shared.GetUserIDFromContext(r)
		if userID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		if h.ctx.Store == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}

		teamID, ok := h.requireGoogleSearchConsoleManager(w, r, userID)
		if !ok {
			return
		}
		conn, err := h.ctx.Store.GetGoogleSearchConsoleConnection(r.Context(), teamID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to load Google Search Console connection for properties", "category", searchconsole.ClassifyError(err), "team_id", teamID)
			http.Error(w, "Could not load Google Search Console connection", http.StatusInternalServerError)
			return
		}
		if conn == nil || !conn.Connected {
			writeTeamActionError(r.Context(), w, http.StatusPreconditionFailed, "not_connected", "Google Search Console is not connected")
			return
		}

		properties, err := h.googleSearchConsoleClient().ListProperties(r.Context(), googleSearchConsoleConnectionToken(conn))
		if err != nil {
			category := searchconsole.ClassifyError(err)
			shared.LoggerFromContext(r.Context()).Warn("Failed to list Google Search Console properties", "category", category, "team_id", teamID)
			h.appendGoogleSearchConsoleAudit(r, teamID, userID, "google_search_console.properties_refresh_failed", "failure", string(category))
			writeTeamActionError(r.Context(), w, http.StatusBadGateway, string(category), "Could not list Google Search Console properties")
			return
		}

		resp, err := h.cacheGoogleSearchConsoleProperties(r, teamID, userID, conn.PropertyRevision, properties)
		if errors.Is(err, database.ErrTenantMembershipRequired) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if errors.Is(err, database.ErrGoogleSearchConsolePropertiesChanged) {
			writeTeamActionError(r.Context(), w, http.StatusPreconditionFailed, "properties_changed", "Google Search Console connection or properties changed. Refresh to try again.")
			return
		}
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to cache Google Search Console properties", "category", searchconsole.ClassifyError(err), "team_id", teamID)
			http.Error(w, "Could not cache Google Search Console properties", http.StatusInternalServerError)
			return
		}

		shared.WriteJSON(r.Context(), w, http.StatusOK, resp)
	}
}

func (h *handler) cacheGoogleSearchConsoleProperties(r *http.Request, teamID, userID, revision uuid.UUID, properties []searchconsole.Property) (api.GoogleSearchConsolePropertiesResponse, error) {
	resp := api.GoogleSearchConsolePropertiesResponse{Properties: make([]api.GoogleSearchConsoleProperty, 0, len(properties))}
	inputs := make([]database.GoogleSearchConsolePropertyInput, 0, len(properties))
	seenAt := time.Now().UTC()
	for _, property := range properties {
		propertyURI := strings.TrimSpace(property.URI)
		permissionLevel := strings.TrimSpace(property.PermissionLevel)
		inputs = append(inputs, database.GoogleSearchConsolePropertyInput{
			TeamID:          teamID,
			URI:             propertyURI,
			PermissionLevel: permissionLevel,
			SeenAt:          seenAt,
		})
		resp.Properties = append(resp.Properties, api.GoogleSearchConsoleProperty{
			URI:             propertyURI,
			PermissionLevel: permissionLevel,
		})
	}
	audit, err := h.googleSearchConsoleAuditParams(r, teamID, userID, "google_search_console.properties_refreshed", "success", "properties_refreshed")
	if err != nil {
		return api.GoogleSearchConsolePropertiesResponse{}, err
	}
	// Access and the grant can change while Google is responding.
	release := h.ctx.Store.SerializeGoogleSearchConsoleConnection()
	defer release()
	available, err := h.ctx.HumanSessionUserAvailable(r.Context(), userID)
	role, roleErr := h.ctx.Store.GetTenantRole(r.Context(), teamID, userID)
	if err != nil || !available || roleErr != nil || !canManageTeam(role) {
		return api.GoogleSearchConsolePropertiesResponse{}, database.ErrTenantMembershipRequired
	}
	if err := h.ctx.Store.ReplaceGoogleSearchConsolePropertiesWithAudit(r.Context(), revision, inputs, audit); err != nil {
		return api.GoogleSearchConsolePropertiesResponse{}, err
	}
	return resp, nil
}

func (h *handler) handleGetGoogleSearchConsoleSiteMapping() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		userID := shared.GetUserIDFromContext(r)
		if userID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		siteID, teamID, ok := h.resolveGoogleSearchConsoleSiteScope(w, r, userID)
		if !ok {
			return
		}
		role, _ := h.ctx.Store.GetSiteRole(r.Context(), userID, siteID)
		resp, err := h.googleSearchConsoleSiteMappingResponse(r.Context(), siteID, teamID, googleSearchConsoleRoleCanManageSite(role))
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to load Google Search Console site mapping", "category", searchconsole.ClassifyError(err), "site_id", siteID)
			http.Error(w, "Could not load Google Search Console site mapping", http.StatusInternalServerError)
			return
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, resp)
	}
}

func (h *handler) handleMapGoogleSearchConsoleSiteProperty() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID := shared.GetUserIDFromContext(r)
		if userID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		siteID, teamID, ok := h.resolveGoogleSearchConsoleSiteScope(w, r, userID)
		if !ok {
			return
		}
		if !h.requireGoogleSearchConsoleConnectedTeam(w, r, teamID) {
			return
		}

		var req api.GoogleSearchConsoleMapPropertyRequest
		if err := json.UnmarshalReadStrict(http.MaxBytesReader(w, r.Body, 1<<20), &req); err != nil {
			http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
			return
		}
		propertyURI := strings.TrimSpace(req.PropertyURI)
		if propertyURI == "" {
			http.Error(w, "property_uri is required", http.StatusBadRequest)
			return
		}
		if !h.requireGoogleSearchConsolePropertyMatchesSite(w, r, teamID, siteID, propertyURI) {
			return
		}

		audit, err := h.googleSearchConsoleSiteAuditParams(r, teamID, siteID, userID, "google_search_console.property_mapped", "success", "")
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to build Google Search Console map audit", "category", searchconsole.ClassifyError(err), "team_id", teamID, "site_id", siteID)
			http.Error(w, "Could not map Google Search Console property", http.StatusInternalServerError)
			return
		}
		err = h.ctx.Store.UpsertGoogleSearchConsoleSiteMappingWithAudit(r.Context(), database.GoogleSearchConsoleSiteMappingInput{
			SiteID:      siteID,
			TeamID:      teamID,
			PropertyURI: propertyURI,
			MappedBy:    userID,
			MappedAt:    time.Now().UTC(),
		}, audit)
		switch {
		case errors.Is(err, database.ErrGoogleSearchConsolePropertyUnavailable):
			http.Error(w, "Google Search Console property is not available for this team", http.StatusBadRequest)
			return
		case errors.Is(err, database.ErrGoogleSearchConsoleMappingChanged):
			writeTeamActionError(r.Context(), w, http.StatusPreconditionFailed, "not_connected", "Google Search Console is not connected")
			return
		case err != nil:
			shared.LoggerFromContext(r.Context()).Error("Failed to map Google Search Console property", "category", searchconsole.ClassifyError(err), "team_id", teamID, "site_id", siteID)
			http.Error(w, "Could not map Google Search Console property", http.StatusInternalServerError)
			return
		}

		resp, err := h.googleSearchConsoleSiteMappingResponse(r.Context(), siteID, teamID, true)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to load mapped Google Search Console site mapping", "category", searchconsole.ClassifyError(err), "site_id", siteID)
			http.Error(w, "Could not load Google Search Console site mapping", http.StatusInternalServerError)
			return
		}
		if resp.SyncStatus == nil && h.ctx.TenantStores != nil {
			h.ctx.TenantStores.WakeGoogleSearchConsole()
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, resp)
	}
}

func (h *handler) handleUnmapGoogleSearchConsoleSiteProperty() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID := shared.GetUserIDFromContext(r)
		if userID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		siteID, teamID, ok := h.resolveGoogleSearchConsoleSiteScope(w, r, userID)
		if !ok {
			return
		}
		if !h.requireGoogleSearchConsoleConnectedTeam(w, r, teamID) {
			return
		}
		audit, err := h.googleSearchConsoleSiteAuditParams(r, teamID, siteID, userID, "google_search_console.property_unmapped", "success", "")
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to build Google Search Console unmap audit", "category", searchconsole.ClassifyError(err), "team_id", teamID, "site_id", siteID)
			http.Error(w, "Could not unmap Google Search Console property", http.StatusInternalServerError)
			return
		}
		if err := h.ctx.Store.DeleteGoogleSearchConsoleSiteMappingWithAudit(r.Context(), siteID, audit); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to unmap Google Search Console property", "category", searchconsole.ClassifyError(err), "site_id", siteID)
			http.Error(w, "Could not unmap Google Search Console property", http.StatusInternalServerError)
			return
		}

		resp, err := h.googleSearchConsoleSiteMappingResponse(r.Context(), siteID, teamID, true)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to load unmapped Google Search Console site mapping", "category", searchconsole.ClassifyError(err), "site_id", siteID)
			http.Error(w, "Could not load Google Search Console site mapping", http.StatusInternalServerError)
			return
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, resp)
	}
}

func (h *handler) handleRequestGoogleSearchConsoleSiteSync() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID := shared.GetUserIDFromContext(r)
		if userID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		siteID, teamID, ok := h.resolveGoogleSearchConsoleSiteScope(w, r, userID)
		if !ok {
			return
		}
		if !h.requireGoogleSearchConsoleConnectedTeam(w, r, teamID) {
			return
		}
		mapping, err := h.ctx.Store.GetGoogleSearchConsoleSiteMappingForTeam(r.Context(), siteID, teamID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to load Google Search Console mapping for sync", "category", searchconsole.ClassifyError(err), "site_id", siteID)
			http.Error(w, "Could not request Google Search Console sync", http.StatusInternalServerError)
			return
		}
		if mapping == nil {
			writeTeamActionError(r.Context(), w, http.StatusPreconditionFailed, "not_mapped", "Google Search Console property is not mapped")
			return
		}

		audit, err := h.googleSearchConsoleSiteAuditParams(r, teamID, siteID, userID, "google_search_console.sync_requested", "success", "sync_requested")
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to build Google Search Console sync audit", "category", searchconsole.ClassifyError(err), "team_id", teamID, "site_id", siteID)
			http.Error(w, "Could not request Google Search Console sync", http.StatusInternalServerError)
			return
		}
		if err := h.ctx.Store.RequestGoogleSearchConsoleSync(r.Context(), *mapping, audit); errors.Is(err, database.ErrGoogleSearchConsoleMappingChanged) {
			writeTeamActionError(r.Context(), w, http.StatusPreconditionFailed, "not_mapped", "Google Search Console mapping changed")
			return
		} else if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to mark Google Search Console sync pending", "category", searchconsole.ClassifyError(err), "site_id", siteID)
			http.Error(w, "Could not request Google Search Console sync", http.StatusInternalServerError)
			return
		}
		if err := h.runGoogleSearchConsoleManualSync(r, *mapping); err != nil && !errors.Is(err, worker.ErrSearchConsoleSyncInProgress) && !errors.Is(err, database.ErrGoogleSearchConsoleMappingChanged) {
			logValues := make([]any, 0, 14)
			logValues = append(logValues,
				"site_id", siteID,
				"team_id", teamID,
			)
			logValues = append(logValues, worker.SearchConsoleSyncLogValues(err)...)
			shared.LoggerFromContext(r.Context()).Warn("Immediate Google Search Console sync failed", logValues...)
		}

		resp, err := h.googleSearchConsoleSiteMappingResponse(r.Context(), siteID, teamID, true)
		if err != nil {
			if shared.RequestCanceled(r, err) {
				return
			}
			shared.LoggerFromContext(r.Context()).Error("Failed to load Google Search Console sync response", "category", searchconsole.ClassifyError(err), "site_id", siteID)
			http.Error(w, "Could not load Google Search Console site mapping", http.StatusInternalServerError)
			return
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, resp)
	}
}

func (h *handler) requireGoogleSearchConsoleManager(w http.ResponseWriter, r *http.Request, userID uuid.UUID) (uuid.UUID, bool) {
	teamID, role, ok := h.resolveGoogleSearchConsoleTeamAccess(w, r, userID)
	if !ok {
		return uuid.Nil, false
	}
	if !canManageTeam(role) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return uuid.Nil, false
	}
	return teamID, true
}

func (h *handler) runGoogleSearchConsoleManualSync(r *http.Request, mapping database.GoogleSearchConsoleSiteMapping) error {
	if h == nil || h.ctx == nil || h.ctx.TenantStores == nil {
		return fmt.Errorf("search console sync worker is not configured")
	}
	// A manager retry can also requeue a stopped Google AI import.
	defer h.ctx.TenantStores.WakeGoogleSearchConsole()
	syncWorker := worker.NewSearchConsoleSyncWorker(h.ctx.TenantStores, h.googleSearchConsoleClient())
	return syncWorker.ImportSiteRevision(r.Context(), mapping.SiteID, mapping.Revision)
}

const googleSearchConsoleConnectionPath = "/search-console?tab=connection"

// Accept return_path from older dashboards but never redirect to user-supplied paths.
func validateGoogleSearchConsoleConnectRequest(w http.ResponseWriter, r *http.Request) bool {
	type request struct {
		ReturnPath string `json:"return_path"`
	}
	var req request
	if r.Body == nil {
		return true
	}
	if err := json.UnmarshalReadOptionalStrict(http.MaxBytesReader(w, r.Body, 1<<20), &req); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
		return false
	}
	return true
}

// Only consumed, user-bound web states may return to the dashboard. Keep the
// native management protocol's HTTP failure responses and separate success URL.
func (h *handler) googleSearchConsoleCallbackFailure(w http.ResponseWriter, r *http.Request, state shared.GoogleSearchConsoleOAuthState, status int, message string) {
	if state.NativeManagement != "" {
		http.Error(w, message, status)
		return
	}
	result := "failed"
	switch status {
	case http.StatusForbidden:
		result = "denied"
	case http.StatusBadRequest:
		if r.URL.Query().Get("error") == "access_denied" {
			result = "cancelled"
		}
	}
	http.Redirect(w, r, appurl.Path(h.ctx.Config.PublicURL, googleSearchConsoleConnectionPath+"&oauth="+result), http.StatusFound)
}

func (h *handler) handleGoogleSearchConsoleCallback() http.HandlerFunc {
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

		state, code, ok := h.validateGoogleSearchConsoleCallback(w, r, userID)
		if !ok {
			return
		}
		role, err := h.ctx.Store.GetTenantRole(r.Context(), state.TeamID, userID)
		if err != nil || !canManageTeam(role) {
			h.appendGoogleSearchConsoleAudit(r, state.TeamID, userID, "google_search_console.connect_failed", "failure", "permission_lost")
			h.googleSearchConsoleCallbackFailure(w, r, state, http.StatusForbidden, "Forbidden")
			return
		}
		if state.NativeManagement != "" && !h.ctx.NativeManagementOperation(w, r, state.NativeManagement, shared.NativeManagement{Action: "search_console_connect", TeamID: state.TeamID}, r.URL.Query().Get("state"), false) {
			return
		}
		if !h.completeGoogleSearchConsoleConnection(w, r, state, code) {
			return
		}

		if state.NativeManagement != "" {
			http.Redirect(w, r, appurl.Path(h.ctx.Config.PublicURL, shared.NativeManagementReturnPath(state.NativeManagement)), http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, appurl.Path(h.ctx.Config.PublicURL, googleSearchConsoleConnectionPath+"&oauth=connected"), http.StatusFound)
	}
}

func (h *handler) validateGoogleSearchConsoleCallback(w http.ResponseWriter, r *http.Request, userID uuid.UUID) (shared.GoogleSearchConsoleOAuthState, string, bool) {
	rawState := r.URL.Query().Get("state")
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	state, ok := h.ctx.AuthState.ConsumeGoogleSearchConsoleOAuthState(rawState)
	if state.NativeManagement != "" {
		shared.NativeManagementHeaders(w)
	}
	if !ok || state.UserID != userID || state.TeamID == uuid.Nil {
		http.Error(w, "Invalid OAuth state", http.StatusBadRequest)
		return shared.GoogleSearchConsoleOAuthState{}, "", false
	}
	if code == "" || r.URL.Query().Has("error") {
		h.appendGoogleSearchConsoleAudit(r, state.TeamID, userID, "google_search_console.connect_failed", "failure", "missing_code")
		h.googleSearchConsoleCallbackFailure(w, r, state, http.StatusBadRequest, "Missing OAuth code")
		return shared.GoogleSearchConsoleOAuthState{}, "", false
	}
	return state, code, true
}

func (h *handler) completeGoogleSearchConsoleConnection(w http.ResponseWriter, r *http.Request, state shared.GoogleSearchConsoleOAuthState, code string) bool {
	teamID, userID := state.TeamID, state.UserID
	token, err := h.googleSearchConsoleClient().ExchangeCode(r.Context(), code, h.googleSearchConsoleRedirectURL())
	if err != nil {
		h.appendGoogleSearchConsoleAudit(r, teamID, userID, "google_search_console.connect_failed", "failure", "exchange_failed")
		shared.LoggerFromContext(r.Context()).Warn("Google Search Console OAuth exchange failed", "team_id", teamID)
		h.googleSearchConsoleCallbackFailure(w, r, state, http.StatusBadGateway, "Could not connect Google Search Console")
		return false
	}
	if strings.TrimSpace(token.RefreshToken) == "" {
		h.appendGoogleSearchConsoleAudit(r, teamID, userID, "google_search_console.connect_failed", "failure", "refresh_token_missing")
		shared.LoggerFromContext(r.Context()).Warn("Google Search Console OAuth exchange did not return a refresh token", "team_id", teamID)
		h.googleSearchConsoleCallbackFailure(w, r, state, http.StatusBadGateway, "Could not connect Google Search Console")
		return false
	}

	audit, err := h.googleSearchConsoleAuditParams(r, teamID, userID, "google_search_console.connected", "success", "connected")
	if err != nil {
		shared.LoggerFromContext(r.Context()).Error("Failed to build Google Search Console connection audit", "category", searchconsole.ClassifyError(err), "team_id", teamID)
		h.googleSearchConsoleCallbackFailure(w, r, state, http.StatusInternalServerError, "Could not store Google Search Console connection")
		return false
	}
	release := h.ctx.Store.SerializeGoogleSearchConsoleConnection()
	defer release()
	available, err := h.ctx.HumanSessionUserAvailable(r.Context(), userID)
	role, roleErr := h.ctx.Store.GetTenantRole(r.Context(), teamID, userID)
	if err != nil || !available || roleErr != nil || !canManageTeam(role) {
		h.googleSearchConsoleCallbackFailure(w, r, state, http.StatusForbidden, "Forbidden")
		return false
	}
	persist := func() error {
		return h.ctx.Store.UpsertGoogleSearchConsoleConnectionWithAudit(r.Context(), databaseGoogleSearchConsoleConnectionInput(teamID, userID, token, time.Now().UTC()), audit)
	}
	if state.NativeManagement != "" {
		err = h.ctx.CommitNativeManagementConnection(r, state.NativeManagement, teamID, r.URL.Query().Get("state"), persist)
	} else {
		err = persist()
	}
	if errors.Is(err, shared.ErrNativeManagementUnavailable) || errors.Is(err, shared.ErrNativeAccountMissing) {
		h.googleSearchConsoleCallbackFailure(w, r, state, http.StatusForbidden, "Forbidden")
		return false
	}
	if err != nil {
		shared.LoggerFromContext(r.Context()).Error("Failed to store Google Search Console connection", "category", searchconsole.ClassifyError(err), "team_id", teamID)
		h.googleSearchConsoleCallbackFailure(w, r, state, http.StatusInternalServerError, "Could not store Google Search Console connection")
		return false
	}
	if h.ctx.TenantStores != nil {
		h.ctx.TenantStores.WakeGoogleSearchConsole()
	}
	return true
}

func (h *handler) handleDisconnectGoogleSearchConsole() http.HandlerFunc {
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

		teamID, ok := h.requireGoogleSearchConsoleManager(w, r, userID)
		if !ok {
			return
		}

		audit, err := h.googleSearchConsoleAuditParams(r, teamID, userID, "google_search_console.disconnected", "success", "disconnected")
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to build Google Search Console disconnect audit", "category", searchconsole.ClassifyError(err), "team_id", teamID)
			http.Error(w, "Could not disconnect Google Search Console", http.StatusInternalServerError)
			return
		}
		if err := h.ctx.Store.DisconnectGoogleSearchConsoleConnectionWithAudit(r.Context(), teamID, time.Now().UTC(), audit); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to disconnect Google Search Console", "category", searchconsole.ClassifyError(err), "team_id", teamID)
			http.Error(w, "Could not disconnect Google Search Console", http.StatusInternalServerError)
			return
		}

		shared.WriteJSON(r.Context(), w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func (h *handler) resolveGoogleSearchConsoleTeamAccess(w http.ResponseWriter, r *http.Request, userID uuid.UUID) (uuid.UUID, string, bool) {
	teamID, ok := shared.PathUUID(w, r, "id", "Invalid team_id")
	if !ok {
		return uuid.Nil, "", false
	}

	role, err := h.ctx.Store.GetTenantRole(r.Context(), teamID, userID)
	if err != nil {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return uuid.Nil, "", false
	}

	return teamID, role, true
}

func (h *handler) resolveGoogleSearchConsoleSiteScope(w http.ResponseWriter, r *http.Request, userID uuid.UUID) (uuid.UUID, uuid.UUID, bool) {
	if h.ctx == nil || h.ctx.Store == nil {
		http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
		return uuid.Nil, uuid.Nil, false
	}
	siteID, ok := shared.PathUUID(w, r, "id", "Invalid site_id")
	if !ok {
		return uuid.Nil, uuid.Nil, false
	}
	teamID, err := h.ctx.Store.GetSiteTenantID(r.Context(), siteID)
	if err != nil {
		http.Error(w, "Invalid site_id", http.StatusBadRequest)
		return uuid.Nil, uuid.Nil, false
	}
	activeTeamID, err := h.ctx.Store.GetActiveTenantID(r.Context(), userID)
	if err != nil || activeTeamID != teamID {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return uuid.Nil, uuid.Nil, false
	}
	return siteID, teamID, true
}

func (h *handler) requireGoogleSearchConsoleConnectedTeam(w http.ResponseWriter, r *http.Request, teamID uuid.UUID) bool {
	conn, err := h.ctx.Store.GetGoogleSearchConsoleConnection(r.Context(), teamID)
	if err != nil {
		shared.LoggerFromContext(r.Context()).Error("Failed to load Google Search Console connection", "category", searchconsole.ClassifyError(err), "team_id", teamID)
		http.Error(w, "Could not load Google Search Console connection", http.StatusInternalServerError)
		return false
	}
	if conn == nil || !conn.Connected {
		writeTeamActionError(r.Context(), w, http.StatusPreconditionFailed, "not_connected", "Google Search Console is not connected")
		return false
	}
	return true
}

func (h *handler) requireGoogleSearchConsolePropertyMatchesSite(w http.ResponseWriter, r *http.Request, teamID, siteID uuid.UUID, propertyURI string) bool {
	site, err := h.ctx.Store.GetSiteByID(r.Context(), siteID)
	if err != nil {
		shared.LoggerFromContext(r.Context()).Error("Failed to load site for Google Search Console property validation", "category", searchconsole.ClassifyError(err), "team_id", teamID, "site_id", siteID)
		http.Error(w, "Could not validate Google Search Console property", http.StatusInternalServerError)
		return false
	}
	if site == nil || !googleSearchConsolePropertyMatchesSite(site.Domain, propertyURI) {
		http.Error(w, "Google Search Console property does not match this site", http.StatusBadRequest)
		return false
	}
	return true
}

func (h *handler) googleSearchConsoleSiteMappingResponse(ctx context.Context, siteID, teamID uuid.UUID, canManage bool) (api.GoogleSearchConsoleSiteMappingResponse, error) {
	// Read property and sync state from the same mapping revision.
	release := h.ctx.Store.SerializeGoogleSearchConsoleConnection()
	defer release()
	resp := api.GoogleSearchConsoleSiteMappingResponse{
		SiteID:    siteID,
		TeamID:    teamID,
		CanManage: canManage,
	}
	mapping, err := h.ctx.Store.GetGoogleSearchConsoleSiteMappingForTeam(ctx, siteID, teamID)
	if err != nil {
		return resp, err
	}
	if mapping == nil {
		return resp, nil
	}
	resp.Mapped = true
	resp.MappingRevision = mapping.Revision
	resp.PropertyURI = mapping.PropertyURI
	mappedAt := mapping.MappedAt
	resp.MappedAt = &mappedAt
	property, err := h.ctx.Store.GetGoogleSearchConsoleProperty(ctx, teamID, mapping.PropertyURI)
	if err != nil {
		return resp, err
	}
	if property != nil {
		resp.PropertyPermissionLevel = property.PermissionLevel
	}
	syncState, err := h.ctx.Store.GetGoogleSearchConsoleSyncState(ctx, siteID)
	if err != nil {
		return resp, err
	}
	if syncState != nil && syncState.TeamID == teamID {
		resp.SyncStatus = googleSearchConsoleSyncStatusResponse(syncState)
	}
	return resp, nil
}

func (h *handler) buildGoogleSearchConsoleStatus(r *http.Request, teamID uuid.UUID, role string) api.GoogleSearchConsoleStatus {
	credentialStatus := "configured"
	configured := h.googleSearchConsoleCredentialsConfigured()
	status := googleSearchConsoleStatusDisconnected
	if !configured {
		credentialStatus = "missing"
		status = googleSearchConsoleStatusCredentialsMissing
	}

	if h.ctx != nil && h.ctx.Store != nil {
		conn, err := h.ctx.Store.GetGoogleSearchConsoleConnection(r.Context(), teamID)
		if err == nil && conn != nil && conn.Connected {
			connectedAt := conn.ConnectedAt
			return api.GoogleSearchConsoleStatus{
				Status:                 googleSearchConsoleStatusConnected,
				Configured:             configured,
				Connected:              true,
				CredentialStatus:       credentialStatus,
				ConnectedAccountLabel:  conn.GoogleAccountEmail,
				LastConnectedAt:        &connectedAt,
				NeedsAdminAction:       false,
				CanManage:              canManageTeam(role),
				ManagedCredentialsMode: h.googleSearchConsoleCredentialsMode(),
			}
		}
	}

	statusResp := api.GoogleSearchConsoleStatus{
		Status:                 status,
		Configured:             configured,
		Connected:              false,
		CredentialStatus:       credentialStatus,
		NeedsAdminAction:       !configured,
		CanManage:              canManageTeam(role),
		ManagedCredentialsMode: h.googleSearchConsoleCredentialsMode(),
	}
	if h.ctx != nil && h.ctx.Store != nil {
		conn, err := h.ctx.Store.GetGoogleSearchConsoleConnection(r.Context(), teamID)
		if err == nil && conn != nil && conn.DisconnectedAt != nil {
			statusResp.LastDisconnectedAt = conn.DisconnectedAt
		}
	}
	return statusResp
}

func (h *handler) googleSearchConsoleCredentialsConfigured() bool {
	if h == nil || h.ctx == nil || h.ctx.Config == nil {
		return false
	}
	return strings.TrimSpace(h.ctx.Config.GoogleSearchConsoleClientID) != "" &&
		strings.TrimSpace(h.ctx.Config.GoogleSearchConsoleClientSecret) != ""
}

func (h *handler) googleSearchConsoleCredentialsMode() string {
	if h != nil && h.ctx != nil && h.ctx.Config != nil && h.ctx.Config.CloudHosted {
		return "managed"
	}
	return "self_hosted"
}

func (h *handler) googleSearchConsoleRedirectURL() string {
	if h == nil || h.ctx == nil || h.ctx.Config == nil {
		return ""
	}
	if configured := strings.TrimSpace(h.ctx.Config.GoogleSearchConsoleRedirectURL); configured != "" {
		return configured
	}
	return appurl.Path(h.ctx.Config.PublicURL, "/api/integrations/google-search-console/oauth/callback")
}

func (h *handler) googleSearchConsoleClient() searchconsole.Client {
	if h != nil && h.ctx != nil && h.ctx.SearchConsole != nil {
		return h.ctx.SearchConsole
	}
	return newSearchConsoleClientFromHandler(h)
}

func newSearchConsoleClientFromHandler(h *handler) searchconsole.Client {
	if h == nil || h.ctx == nil || h.ctx.Config == nil {
		return searchconsole.NewGoogleClient(searchconsole.OAuthConfig{})
	}
	return searchconsole.NewGoogleClient(searchconsole.OAuthConfig{
		ClientID:     h.ctx.Config.GoogleSearchConsoleClientID,
		ClientSecret: h.ctx.Config.GoogleSearchConsoleClientSecret,
	})
}

func (h *handler) appendGoogleSearchConsoleAudit(r *http.Request, teamID, actorID uuid.UUID, action, outcome, detail string) {
	params, err := h.googleSearchConsoleAuditParams(r, teamID, actorID, action, outcome, detail)
	if err != nil {
		shared.LoggerFromContext(r.Context()).Error("Failed to build Google Search Console audit", "category", searchconsole.ClassifyError(err), "action", action, "team_id", teamID)
		return
	}
	if err := h.ctx.Store.AppendAuditEntry(r.Context(), params); err != nil {
		shared.LoggerFromContext(r.Context()).Error("Failed to append Google Search Console audit", "category", searchconsole.ClassifyError(err), "action", action, "team_id", teamID)
	}
}

func (h *handler) googleSearchConsoleAuditParams(r *http.Request, teamID, actorID uuid.UUID, action, outcome, detail string) (database.AuditEntryParams, error) {
	targetLabel := ""
	if h != nil && h.ctx != nil && h.ctx.Store != nil {
		if team, err := h.ctx.Store.GetTenant(r.Context(), teamID); err == nil && team != nil {
			targetLabel = team.Name
		}
	}
	return h.ctx.BuildAuditEntryParams(r.Context(), r, shared.AuditEvent{
		ActorID:     actorID,
		TeamID:      teamID,
		Action:      action,
		TargetType:  googleSearchConsoleConnectionTargetType(),
		TargetID:    googleSearchConsoleConnectionTargetID(teamID),
		TargetLabel: targetLabel,
		Outcome:     googleSearchConsoleAuditOutcome(outcome),
		Details:     googleSearchConsoleAuditDetails(detail),
	})
}

func (h *handler) googleSearchConsoleSiteAuditParams(r *http.Request, teamID, siteID, actorID uuid.UUID, action, outcome, details string) (database.AuditEntryParams, error) {
	targetLabel := ""
	if h != nil && h.ctx != nil && h.ctx.Store != nil {
		if site, err := h.ctx.Store.GetSiteByID(r.Context(), siteID); err == nil && site != nil {
			targetLabel = site.Domain
		}
	}
	return h.ctx.BuildAuditEntryParams(r.Context(), r, shared.AuditEvent{
		ActorID:     actorID,
		TeamID:      teamID,
		Action:      action,
		TargetType:  "site",
		TargetID:    siteID.String(),
		TargetLabel: targetLabel,
		Outcome:     googleSearchConsoleAuditOutcome(outcome),
		Details:     details,
	})
}

func databaseGoogleSearchConsoleConnectionInput(teamID, userID uuid.UUID, token searchconsole.Token, connectedAt time.Time) database.GoogleSearchConsoleConnectionInput {
	return database.GoogleSearchConsoleConnectionInput{
		TeamID:             teamID,
		ConnectedByUserID:  userID,
		GoogleAccountEmail: token.GoogleAccountEmail,
		GoogleAccountID:    token.GoogleAccountID,
		AccessToken:        token.AccessToken,
		RefreshToken:       token.RefreshToken,
		TokenType:          token.TokenType,
		Scope:              token.Scope,
		TokenExpiry:        token.Expiry,
		ConnectedAt:        connectedAt,
	}
}

func googleSearchConsoleConnectionToken(conn *database.GoogleSearchConsoleConnection) searchconsole.Token {
	if conn == nil {
		return searchconsole.Token{}
	}
	return searchconsole.Token{
		AccessToken:  conn.AccessToken,
		RefreshToken: conn.RefreshToken,
		TokenType:    conn.TokenType,
		Scope:        conn.Scope,
		Expiry:       conn.TokenExpiry,
	}
}

func googleSearchConsolePropertyMatchesSite(siteDomain, propertyURI string) bool {
	siteHost := googleSearchConsoleNormalizeHost(siteDomain)
	if siteHost == "" {
		return false
	}
	property := strings.ToLower(strings.TrimSpace(propertyURI))
	if after, ok := strings.CutPrefix(property, "sc-domain:"); ok {
		propertyDomain := googleSearchConsoleNormalizeHost(after)
		return propertyDomain != "" && (siteHost == propertyDomain || strings.HasSuffix(siteHost, "."+propertyDomain))
	}
	parsed, err := url.Parse(property)
	if err != nil {
		return false
	}
	propertyHost := googleSearchConsoleNormalizeHost(parsed.Hostname())
	if propertyHost == "" {
		return false
	}
	return googleSearchConsoleHostWithoutWWW(siteHost) == googleSearchConsoleHostWithoutWWW(propertyHost)
}

func googleSearchConsoleNormalizeHost(value string) string {
	host := strings.ToLower(strings.TrimSpace(value))
	if strings.Contains(host, "://") {
		parsed, err := url.Parse(host)
		if err != nil {
			return ""
		}
		host = parsed.Hostname()
	}
	return strings.TrimSuffix(host, ".")
}

func googleSearchConsoleHostWithoutWWW(host string) string {
	return strings.TrimPrefix(host, "www.")
}

func googleSearchConsoleConnectionTargetType() string {
	return "google_search_console_connection"
}

func googleSearchConsoleConnectionTargetID(teamID uuid.UUID) string {
	if teamID == uuid.Nil {
		return ""
	}
	return teamID.String()
}

func googleSearchConsoleAuditDetails(outcome string) string {
	outcome = strings.TrimSpace(outcome)
	if outcome == "" {
		return "outcome=unknown"
	}
	return "outcome=" + outcome
}

func googleSearchConsoleAuditOutcome(outcome string) string {
	outcome = strings.TrimSpace(outcome)
	if outcome == "" {
		return "success"
	}
	return outcome
}

func googleSearchConsoleRoleCanManageSite(role authcore.SiteRole) bool {
	return role == authcore.SiteOwner || role == authcore.SiteAdmin
}

func googleSearchConsoleSyncStatusResponse(state *database.GoogleSearchConsoleSyncState) *api.GoogleSearchConsoleSyncStatus {
	if state == nil {
		return nil
	}
	category := ""
	if state.LastErrorCategory != "" {
		category = string(searchconsole.SafeCategory(searchconsole.ErrorCategory(state.LastErrorCategory)))
	}
	return &api.GoogleSearchConsoleSyncStatus{
		State:             state.State,
		ImportedStartDate: api.NewDateOnlyPtr(state.ImportedStartDate),
		ImportedEndDate:   api.NewDateOnlyPtr(state.ImportedEndDate),
		LastSuccessAt:     state.LastSuccessAt,
		LastAttemptAt:     state.LastAttemptAt,
		LastErrorCategory: category,
		NextRetryAt:       state.NextRetryAt,
		Manual:            state.Manual,
	}
}
