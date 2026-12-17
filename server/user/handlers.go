package user

import (
	"context"
	"crypto/md5" //nolint:gosec // Gravatar requires MD5 hashes for avatar lookups.
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/mail"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	authcore "hitkeep/auth"
	"hitkeep/database"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
)

type handler struct {
	ctx *shared.Context
}

func Register(mux *http.ServeMux, ctx *shared.Context) {
	h := &handler{ctx: ctx}
	h.registerAccountDeletion(mux)
	h.registerDataForSEO(mux, http.DefaultTransport)
	mux.HandleFunc("GET /api/user/bootstrap", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetUserBootstrap()))
	mux.HandleFunc("GET /api/user/profile", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetUserProfile()))
	mux.HandleFunc("PUT /api/user/profile", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleUpdateUserProfile()))
	mux.HandleFunc("GET /api/user/avatar", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetUserAvatar()))
	mux.HandleFunc("GET /api/user/current-ip", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetCurrentIP()))
	mux.HandleFunc("GET /api/user/preferences", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetUserPreferences()))
	mux.HandleFunc("PUT /api/user/preferences", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleUpdateUserPreferences()))
	mux.HandleFunc("GET /api/user/onboarding", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetUserOnboarding()))
	mux.HandleFunc("POST /api/user/onboarding/dismiss", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleDismissUserOnboarding()))
	mux.HandleFunc("GET /api/user/security", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetUserSecurityStatus()))
	mux.HandleFunc("POST /api/user/security/totp/setup/start", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.AuthLimiter,
	}, h.handleStartTOTPSetup()))
	mux.HandleFunc("POST /api/user/security/totp/setup/verify", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.AuthLimiter,
	}, h.handleVerifyTOTPSetup()))
	mux.HandleFunc("POST /api/user/security/totp/disable", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.AuthLimiter,
	}, h.handleDisableTOTP()))
	mux.HandleFunc("POST /api/user/security/passkeys/register/start", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.AuthLimiter,
	}, h.handleStartPasskeyRegistration()))
	mux.HandleFunc("POST /api/user/security/passkeys/register/finish", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.AuthLimiter,
	}, h.handleFinishPasskeyRegistration()))
	mux.HandleFunc("DELETE /api/user/security/passkeys/{id}", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.AuthLimiter,
	}, h.handleDeleteUserPasskey()))
	mux.HandleFunc("POST /api/user/security/recovery-codes/regenerate", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.AuthLimiter,
	}, h.handleRegenerateRecoveryCodes()))
	mux.HandleFunc("GET /api/user/api-clients", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleListAPIClients()))
	mux.HandleFunc("POST /api/user/api-clients", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleCreateAPIClient()))
	mux.HandleFunc("PUT /api/user/api-clients/{id}", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleUpdateAPIClient()))
	mux.HandleFunc("POST /api/user/api-clients/{id}/rotate", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleRotateAPIClient()))
	mux.HandleFunc("DELETE /api/user/api-clients/{id}", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleDeleteAPIClient()))
	mux.HandleFunc("GET /api/user/teams/{id}/api-clients", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageAPIClients,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleListTeamAPIClients()))
	mux.HandleFunc("POST /api/user/teams/{id}/api-clients", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageAPIClients,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleCreateTeamAPIClient()))
	mux.HandleFunc("PUT /api/user/teams/{id}/api-clients/{clientId}", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageAPIClients,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleUpdateTeamAPIClient()))
	mux.HandleFunc("POST /api/user/teams/{id}/api-clients/{clientId}/rotate", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageAPIClients,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleRotateTeamAPIClient()))
	mux.HandleFunc("DELETE /api/user/teams/{id}/api-clients/{clientId}", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageAPIClients,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleDeleteTeamAPIClient()))
	mux.HandleFunc("GET /api/reports", ctx.Handler(shared.HandlerConfig{RequireAuth: true, RateLimiter: ctx.ApiLimiter}, h.handleListReports()))
	mux.HandleFunc("POST /api/reports", ctx.Handler(shared.HandlerConfig{RequireAuth: true, HumanOnly: true, RateLimiter: ctx.ApiLimiter}, h.handleCreateReport()))
	mux.HandleFunc("POST /api/reports/preview", ctx.Handler(shared.HandlerConfig{RequireAuth: true, HumanOnly: true, RateLimiter: ctx.ApiLimiter}, h.handlePreviewReport()))
	mux.HandleFunc("GET /api/report-recipient-confirmations/{opaque_token}", ctx.Handler(shared.HandlerConfig{RateLimiter: ctx.ApiLimiter}, h.handleGetReportRecipientConfirmation()))
	mux.HandleFunc("POST /api/report-recipient-confirmations/{opaque_token}", ctx.Handler(shared.HandlerConfig{RateLimiter: ctx.ApiLimiter}, h.handleConfirmReportRecipient()))
	mux.HandleFunc("GET /api/reports/{report_id}", ctx.Handler(shared.HandlerConfig{RequireAuth: true, RateLimiter: ctx.ApiLimiter}, h.handleGetReport()))
	mux.HandleFunc("PATCH /api/reports/{report_id}", ctx.Handler(shared.HandlerConfig{RequireAuth: true, HumanOnly: true, RateLimiter: ctx.ApiLimiter}, h.handleUpdateReport()))
	mux.HandleFunc("DELETE /api/reports/{report_id}", ctx.Handler(shared.HandlerConfig{RequireAuth: true, HumanOnly: true, RateLimiter: ctx.ApiLimiter}, h.handleDeleteReport()))
	mux.HandleFunc("POST /api/reports/{report_id}/recipients/{recipient_id}/confirmation", ctx.Handler(shared.HandlerConfig{RequireAuth: true, HumanOnly: true, RateLimiter: ctx.ApiLimiter}, h.handleResendReportRecipientConfirmation()))
	mux.HandleFunc("GET /api/reports/{report_id}/{action}", h.handleReportGetAction())
	mux.HandleFunc("POST /api/reports/{report_id}/{action}", h.handleReportPostAction())
	mux.HandleFunc("POST /api/report-runs/{run_id}/retry", ctx.Handler(shared.HandlerConfig{RequireAuth: true, HumanOnly: true, RateLimiter: ctx.ApiLimiter}, h.handleRetryReportRun()))
	mux.HandleFunc("POST /api/user/teams", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleCreateTeam()))
	mux.HandleFunc("GET /api/user/teams", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetTeams()))
	mux.HandleFunc("PUT /api/user/teams/active", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleSetActiveTeam()))
	mux.HandleFunc("PATCH /api/user/teams/{id}", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageSettings,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleUpdateTeam()))
	mux.HandleFunc("PUT /api/user/teams/{id}", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageSettings,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleUpdateTeam()))
	mux.HandleFunc("GET /api/user/teams/{id}/exclusions", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageSettings,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleListTeamExclusions()))
	mux.HandleFunc("POST /api/user/teams/{id}/exclusions", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageSettings,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleCreateTeamExclusion()))
	mux.HandleFunc("DELETE /api/user/teams/{id}/exclusions/{ruleID}", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageSettings,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleDeleteTeamExclusion()))
	mux.HandleFunc("GET /api/user/teams/{id}/sso", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageSettings,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetTeamSSO()))
	mux.HandleFunc("PUT /api/user/teams/{id}/sso", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageSettings,
		RateLimiter: ctx.AuthLimiter,
	}, h.handleUpsertTeamSSO()))
	mux.HandleFunc("PUT /api/user/teams/{id}/sso/enforcement", ctx.Handler(shared.HandlerConfig{
		HumanOnly:   true,
		RateLimiter: ctx.AuthLimiter,
	}, h.handleTeamSSOEnforcement(net.DefaultResolver.LookupTXT)))
	mux.HandleFunc("POST /api/user/teams/{id}/sso/test", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageSettings,
		RateLimiter: ctx.AuthLimiter,
	}, h.handleTestTeamSSO()))
	mux.HandleFunc("DELETE /api/user/teams/{id}/sso", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageSettings,
		RateLimiter: ctx.AuthLimiter,
	}, h.handleDeleteTeamSSO()))
	mux.HandleFunc("GET /api/user/teams/{id}/tracking-domains", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageSettings,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleListCustomTrackingDomains()))
	mux.HandleFunc("POST /api/user/teams/{id}/tracking-domains", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageSettings,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleCreateCustomTrackingDomain()))
	mux.HandleFunc("POST /api/user/teams/{id}/tracking-domains/{domainId}/verify", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageSettings,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleVerifyCustomTrackingDomain()))
	mux.HandleFunc("PATCH /api/user/teams/{id}/tracking-domains/{domainId}", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageSettings,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleUpdateCustomTrackingDomain()))
	mux.HandleFunc("DELETE /api/user/teams/{id}/tracking-domains/{domainId}", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageSettings,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleDeleteCustomTrackingDomain()))
	mux.HandleFunc("POST /api/user/teams/{id}/transfer-ownership", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamTransferOwnership,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleTransferTeamOwnership()))
	mux.HandleFunc("POST /api/user/teams/{id}/archive", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamArchive,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleArchiveTeam()))
	mux.HandleFunc("GET /api/user/teams/{id}/members", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamViewMembers,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetTeamMembers()))
	mux.HandleFunc("GET /api/user/teams/{id}/invites", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageMembers,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetTeamInvites()))
	mux.HandleFunc("GET /api/user/teams/{id}/audit", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamViewAudit,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetTeamAudit()))
	mux.HandleFunc("GET /api/user/teams/{id}/integrations/google-search-console/status", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageIntegrations,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetGoogleSearchConsoleStatus()))
	mux.HandleFunc("POST /api/user/teams/{id}/integrations/google-search-console/connect", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageIntegrations,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleConnectGoogleSearchConsole()))
	mux.HandleFunc("GET /api/user/teams/{id}/integrations/google-search-console/properties", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageIntegrations,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleListGoogleSearchConsoleProperties()))
	mux.HandleFunc("GET /api/sites/{id}/integrations/google-search-console", ctx.Handler(shared.HandlerConfig{
		SitePerm:    authcore.PermSiteView,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleGetGoogleSearchConsoleSiteMapping()))
	mux.HandleFunc("PUT /api/sites/{id}/integrations/google-search-console/property", ctx.Handler(shared.HandlerConfig{
		SitePerm:    authcore.PermSiteManageTeam,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleMapGoogleSearchConsoleSiteProperty()))
	mux.HandleFunc("DELETE /api/sites/{id}/integrations/google-search-console/property", ctx.Handler(shared.HandlerConfig{
		SitePerm:    authcore.PermSiteManageTeam,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleUnmapGoogleSearchConsoleSiteProperty()))
	mux.HandleFunc("POST /api/sites/{id}/integrations/google-search-console/sync", ctx.Handler(shared.HandlerConfig{
		SitePerm:    authcore.PermSiteManageTeam,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleRequestGoogleSearchConsoleSiteSync()))
	mux.HandleFunc("GET /api/sites/{id}/integrations/google-search-console/sync-v2", ctx.Handler(shared.HandlerConfig{
		SitePerm:    authcore.PermSiteManageTeam,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleSearchConsoleV2Refresh()))
	mux.HandleFunc("POST /api/sites/{id}/integrations/google-search-console/sync-v2", ctx.Handler(shared.HandlerConfig{
		SitePerm:    authcore.PermSiteManageTeam,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleSearchConsoleV2Refresh()))
	mux.HandleFunc("DELETE /api/user/teams/{id}/integrations/google-search-console", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageIntegrations,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleDisconnectGoogleSearchConsole()))
	mux.HandleFunc("POST /api/user/teams/{id}/members", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageMembers,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleAddTeamMember()))
	mux.HandleFunc("POST /api/user/teams/{id}/invites/{inviteId}/resend", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageMembers,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleResendTeamInvite()))
	mux.HandleFunc("DELETE /api/user/teams/{id}/invites/{inviteId}", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageMembers,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleRevokeTeamInvite()))
	mux.HandleFunc("DELETE /api/user/teams/{id}/members/{userId}", ctx.Handler(shared.HandlerConfig{
		TeamCap:     authcore.CapTeamManageMembers,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleRemoveTeamMember()))
	mux.HandleFunc("DELETE /api/user/teams/{id}/leave", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.ApiLimiter,
	}, h.handleLeaveTeam()))
	mux.HandleFunc("GET /api/integrations/google-search-console/oauth/callback", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true,
		RateLimiter: ctx.AuthLimiter,
	}, h.handleGoogleSearchConsoleCallback()))
}

const gravatarBaseURL = "https://www.gravatar.com"

func (h *handler) handleGetUserProfile() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID := shared.GetUserIDFromContext(r)
		if userID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		resp, err := h.userProfileResponse(r.Context(), userID)
		if err != nil {
			if errors.Is(err, errBootstrapUserNotFound) {
				http.Error(w, "User not found", http.StatusNotFound)
				return
			}
			shared.LoggerFromContext(r.Context()).Error("Failed to load user profile", "error", err, "user_id", userID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		shared.WriteJSON(r.Context(), w, http.StatusOK, resp)
	}
}

func (h *handler) handleUpdateUserProfile() http.HandlerFunc {
	type request struct {
		Email     string `json:"email"`
		GivenName string `json:"given_name"`
		LastName  string `json:"last_name"`
	}

	return func(w http.ResponseWriter, r *http.Request) {
		userID := shared.GetUserIDFromContext(r)
		if userID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		var req request
		if err := json.UnmarshalReadStrict(http.MaxBytesReader(w, r.Body, 1<<20), &req); err != nil {
			http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
			return
		}

		email := strings.ToLower(strings.TrimSpace(req.Email))
		givenName := strings.TrimSpace(req.GivenName)
		lastName := strings.TrimSpace(req.LastName)

		if email == "" {
			http.Error(w, "Email is required", http.StatusBadRequest)
			return
		}
		if len(email) > 320 {
			http.Error(w, "Email must be 320 characters or fewer", http.StatusBadRequest)
			return
		}
		parsed, err := mail.ParseAddress(email)
		if err != nil || parsed.Address != email {
			http.Error(w, "Invalid email address", http.StatusBadRequest)
			return
		}
		if len(givenName) > 120 || len(lastName) > 120 {
			http.Error(w, "Given and last name must be 120 characters or fewer", http.StatusBadRequest)
			return
		}

		err = h.ctx.Store.UpdateUserProfile(r.Context(), userID, email, givenName, lastName)
		// Profile storage can commit the email before a later cleanup/read fails.
		h.ctx.AuthState.InvalidateNativeAuth(userID)
		if err != nil {
			switch {
			case errors.Is(err, database.ErrSSOEnforced):
				writeTeamActionError(r.Context(), w, http.StatusForbidden, "sso_email_managed", "A team requires SSO for this email")
			case errors.Is(err, database.ErrUserEmailAlreadyExists):
				http.Error(w, "Email already exists", http.StatusConflict)
			case errors.Is(err, database.ErrUserNotFound):
				http.Error(w, "User not found", http.StatusNotFound)
			default:
				shared.LoggerFromContext(r.Context()).Error("Failed to update user profile", "error", err, "user_id", userID)
				http.Error(w, "Internal server error", http.StatusInternalServerError)
			}
			return
		}

		user, err := h.ctx.Store.GetUserByID(r.Context(), userID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to load updated user profile", "error", err, "user_id", userID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if user == nil {
			http.Error(w, "User not found", http.StatusNotFound)
			return
		}

		resp := api.UserProfile{
			ID:          user.ID,
			Email:       user.Email,
			GivenName:   user.GivenName,
			LastName:    user.LastName,
			DisplayName: displayNameForUser(user),
			AvatarURL:   "/api/user/avatar?s=96",
		}

		shared.WriteJSON(r.Context(), w, http.StatusOK, resp)
	}
}

func (h *handler) handleGetUserAvatar() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID := shared.GetUserIDFromContext(r)
		if userID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		user, err := h.ctx.Store.GetUserByID(r.Context(), userID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to load user for avatar", "error", err, "user_id", userID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if user == nil {
			http.Error(w, "User not found", http.StatusNotFound)
			return
		}

		size := clampAvatarSize(r.URL.Query().Get("s"))
		req, err := newGravatarRequest(r.Context(), user.Email, size)
		if err != nil {
			http.Error(w, "Failed to request avatar", http.StatusInternalServerError)
			return
		}

		client := &http.Client{Timeout: 5 * time.Second}
		resp, err := client.Do(req) //nolint:gosec // Request target is pinned to the Gravatar origin by newGravatarRequest; see avatar_test.go.
		if err != nil {
			shared.LoggerFromContext(r.Context()).Warn("Failed to fetch gravatar", "error_kind", gravatarErrorKind(err), "user_id", userID)
			http.Error(w, "Avatar unavailable", http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()

		if resp.StatusCode >= http.StatusBadRequest {
			http.Error(w, "Avatar unavailable", resp.StatusCode)
			return
		}

		if contentType := resp.Header.Get("Content-Type"); contentType != "" {
			w.Header().Set("Content-Type", contentType)
		}
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.WriteHeader(resp.StatusCode)
		if _, err := io.Copy(w, resp.Body); err != nil {
			shared.LoggerFromContext(r.Context()).Warn("Failed to proxy gravatar response", "error_kind", gravatarErrorKind(err), "user_id", userID)
		}
	}
}

func (h *handler) handleGetUserPreferences() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID := shared.GetUserIDFromContext(r)
		if userID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		prefs, err := h.userPreferencesResponse(r, userID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to load user preferences", "error", err, "user_id", userID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		shared.WriteJSON(r.Context(), w, http.StatusOK, prefs)
	}
}

func (h *handler) handleGetCurrentIP() http.HandlerFunc {
	type response struct {
		IP   string `json:"ip"`
		CIDR string `json:"cidr"`
	}

	return func(w http.ResponseWriter, r *http.Request) {
		ipValue := strings.TrimSpace(shared.GetRealIP(r, h.ctx.Config.GetTrustedProxyNetworks()))
		if _, err := netip.ParseAddr(ipValue); err != nil {
			ipValue = strings.TrimSpace(shared.RemoteIPFromAddr(ipValue))
		}

		parsedIP, err := netip.ParseAddr(ipValue)
		if err != nil {
			http.Error(w, "Unable to resolve client IP", http.StatusBadRequest)
			return
		}
		parsedIP = parsedIP.Unmap()

		cidrSuffix := "/128"
		if parsedIP.Is4() {
			cidrSuffix = "/32"
		}

		resp := response{
			IP:   parsedIP.String(),
			CIDR: parsedIP.String() + cidrSuffix,
		}

		shared.WriteJSON(r.Context(), w, http.StatusOK, resp)
	}
}

func (h *handler) handleUpdateUserPreferences() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID := shared.GetUserIDFromContext(r)
		if userID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		var payload api.UserPreferences
		if err := json.UnmarshalReadStrict(http.MaxBytesReader(w, r.Body, 1<<20), &payload); err != nil {
			http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
			return
		}

		prefs, err := validateUserPreferences(payload)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		if err := h.ctx.Store.UpsertUserPreferences(r.Context(), userID, prefs); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to update user preferences", "error", err, "user_id", userID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		saved, err := h.ctx.Store.GetUserPreferences(r.Context(), userID)
		if err != nil {
			http.Error(w, "Internal server error", 500)
			return
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, saved)
	}
}

func newGravatarRequest(ctx context.Context, email string, size int) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, gravatarBaseURL, nil)
	if err != nil {
		return nil, err
	}

	hash := gravatarHash(email)
	params := url.Values{
		"s": {strconv.Itoa(size)},
		"d": {"mp"},
	}

	req.URL.Path = "/avatar/" + hash
	req.URL.RawQuery = params.Encode()
	return req, nil
}

func gravatarHash(email string) string {
	normalized := strings.TrimSpace(strings.ToLower(email))
	sum := md5.Sum([]byte(normalized)) //nolint:gosec // Gravatar requires MD5 hashes for avatar lookups.
	return hex.EncodeToString(sum[:])
}

func gravatarErrorKind(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	default:
		return "upstream_request_failed"
	}
}

func clampAvatarSize(raw string) int {
	if raw == "" {
		return 96
	}
	size, err := strconv.Atoi(raw)
	if err != nil {
		return 96
	}
	if size < 32 {
		return 32
	}
	if size > 256 {
		return 256
	}
	return size
}

func displayNameFromEmail(email string) string {
	local, _, _ := strings.Cut(strings.TrimSpace(email), "@")
	if local == "" {
		return "User"
	}
	parts := strings.FieldsFunc(local, func(r rune) bool {
		return r == '.' || r == '_' || r == '-'
	})
	for i, part := range parts {
		if part == "" {
			continue
		}
		parts[i] = strings.ToUpper(part[:1]) + part[1:]
	}
	name := strings.TrimSpace(strings.Join(parts, " "))
	if name == "" {
		return "User"
	}
	return name
}

func displayNameForUser(user *api.User) string {
	if user == nil {
		return "User"
	}
	parts := make([]string, 0, 2)
	if given := strings.TrimSpace(user.GivenName); given != "" {
		parts = append(parts, given)
	}
	if last := strings.TrimSpace(user.LastName); last != "" {
		parts = append(parts, last)
	}
	if len(parts) > 0 {
		return strings.Join(parts, " ")
	}
	return displayNameFromEmail(user.Email)
}
