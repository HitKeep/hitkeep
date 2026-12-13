package auth

import (
	"context"
	"crypto/subtle"
	"errors"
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
	"hitkeep/localization"
	"hitkeep/mailables"
	"hitkeep/mailer"
	"hitkeep/security"
	"hitkeep/server/shared"
	"hitkeep/socialauth"
	"hitkeep/sso"
)

const socialFlowTTL = 10 * time.Minute
const socialCompletionTTL = 5 * time.Minute
const socialStateCookiePrefix = "hk_social_state_"
const socialStateCookieRoute = "/api/auth/social/"

type socialStartRequest struct {
	Flow        string `json:"flow"`
	InviteToken string `json:"invite_token,omitempty"`
	ReturnURL   string `json:"return_url,omitempty"`
	RememberMe  bool   `json:"remember_me,omitempty"`
}

type socialCompletionRequest struct {
	CompletionToken string `json:"completion_token"`
	Email           string `json:"email,omitempty"`
}

type socialPreviewResponse struct {
	Provider                  string `json:"provider"`
	DisplayName               string `json:"display_name"`
	ObservedEmail             string `json:"observed_email,omitempty"`
	EmailVerified             bool   `json:"email_verified"`
	EmailConfirmationRequired bool   `json:"email_confirmation_required"`
	Flow                      string `json:"flow"`
}

type socialCompleteResponse struct {
	Status          string   `json:"status"`
	RedirectURL     string   `json:"redirect_url,omitempty"`
	CompletionToken string   `json:"completion_token,omitempty"`
	ChallengeToken  string   `json:"challenge_token,omitempty"`
	Factors         []string `json:"factors,omitempty"`
	Passkey         any      `json:"passkey,omitempty"`
}

type socialCloudSignupRequest struct {
	CampaignClickID string `json:"sc_click,omitempty"`
	CompletionToken string `json:"completion_token"`
	Email           string `json:"email,omitempty"`
	TeamName        string `json:"team_name"`
	PlanCode        string `json:"plan_code"`
	BillingInterval string `json:"billing"`
	Jurisdiction    string `json:"jurisdiction"`
	Locale          string `json:"locale"`
	AcceptedTOS     bool   `json:"accepted_tos"`
}

func (h *handler) handleSocialProviders() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		providers := make([]api.SocialProvider, 0, 3)
		for _, status := range socialauth.ProviderStatuses(h.ctx.Config) {
			if status.Configured {
				providers = append(providers, api.SocialProvider{ID: status.Provider, DisplayName: status.DisplayName})
			}
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, api.SocialProvidersResponse{
			Providers: providers, SignupEnabled: h.socialSignupEnabled(),
		})
	}
}

func (h *handler) handleSocialStart(linkFlow bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if len(r.Header.Values(shared.NativeManagementHeader)) > 0 {
			shared.NativeManagementHeaders(w)
		}
		if h.ctx.Store == nil || h.ctx.AuthState == nil || h.ctx.SocialAuth == nil {
			writeSocialError(r.Context(), w, http.StatusServiceUnavailable, "social_unavailable")
			return
		}
		providerName := strings.ToLower(strings.TrimSpace(r.PathValue("provider")))
		providerConfig, err := socialauth.ConfigForProvider(h.ctx.Config, providerName)
		if err != nil {
			writeSocialError(r.Context(), w, http.StatusNotFound, "social_provider_unavailable")
			return
		}

		var req socialStartRequest
		if !decodeSocialJSON(w, r, &req, true) {
			return
		}
		flow := strings.ToLower(strings.TrimSpace(req.Flow))
		userID := uuid.Nil
		if linkFlow {
			flow = "link"
			userID = shared.GetUserIDFromContext(r)
			if userID == uuid.Nil {
				writeSocialError(r.Context(), w, http.StatusUnauthorized, "unauthorized")
				return
			}
		} else {
			switch flow {
			case "login":
			case "signup":
				if !h.socialSignupEnabled() {
					writeSocialError(r.Context(), w, http.StatusNotFound, "social_signup_disabled")
					return
				}
			case "invite":
				if strings.TrimSpace(req.InviteToken) == "" {
					writeSocialError(r.Context(), w, http.StatusBadRequest, "invite_token_required")
					return
				}
				if _, err := h.ctx.Store.ResolvePasswordResetEmail(r.Context(), req.InviteToken); err != nil {
					writeSocialError(r.Context(), w, http.StatusForbidden, "invite_invalid")
					return
				}
			default:
				writeSocialError(r.Context(), w, http.StatusBadRequest, "social_flow_invalid")
				return
			}
		}

		if !h.deletionAuthRequest(w, r, req.ReturnURL) {
			return
		}
		if h.deletionReauthentication(req.ReturnURL) && flow != "login" {
			writeSocialError(r.Context(), w, http.StatusForbidden, "social_flow_invalid")
			return
		}
		if h.deletionReauthentication(req.ReturnURL) {
			var ok bool
			userID, ok = h.ctx.AuthState.AccountDeletionSubject(req.ReturnURL, shared.AccountDeletionIssuer(h.ctx.Config.PublicURL))
			if !ok {
				writeSocialError(r.Context(), w, http.StatusForbidden, "social_flow_invalid")
				return
			}
		}
		management, valid := shared.NativeManagementReference(r)
		if !valid || management != "" && !linkFlow {
			writeSocialError(r.Context(), w, 400, "social_request_invalid")
			return
		}
		if management != "" && !h.ctx.NativeManagementOperation(w, r, management, shared.NativeManagement{Action: "social_link", Provider: providerName}, "", true) {
			return
		}
		authorization, err := h.ctx.SocialAuth.Begin(r.Context(), providerConfig)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Warn("Social provider authorization could not be prepared", "provider", providerName, "category", socialErrorCategory(err))
			writeSocialError(r.Context(), w, http.StatusServiceUnavailable, "social_provider_unavailable")
			return
		}
		state := h.ctx.AuthState.CreateSocialOAuthState(shared.SocialOAuthState{
			NativeManagement: management, Provider: providerName, Flow: flow, InviteToken: strings.TrimSpace(req.InviteToken),
			ReturnPath: sanitizeAuthReturnPath(req.ReturnURL), RememberMe: req.RememberMe, UserID: userID,
			Nonce: authorization.FlowState.Nonce, CodeVerifier: authorization.FlowState.CodeVerifier,
			ExpiresAt: time.Now().UTC().Add(socialFlowTTL),
		})
		if management != "" && !h.ctx.AuthState.BindNativeManagementOperation(management, state) {
			writeSocialError(r.Context(), w, 403, "social_request_invalid")
			return
		}
		h.setSocialStateCookie(w, state)
		shared.WriteJSON(r.Context(), w, http.StatusOK, map[string]string{"auth_url": authorization.URL(state)})
	}
}

func (h *handler) handleSocialCallback() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if strings.EqualFold(strings.TrimSpace(r.PathValue("provider")), socialauth.ProviderApple) && r.Context().Value(appleReceiptContextKey{}) != true {
			writeSocialError(r.Context(), w, http.StatusBadRequest, "social_request_invalid")
			return
		}

		continueOAuth, err := h.ctx.OAuthProvider.HasContinuation(r.Context(), r)
		if err != nil {
			w.Header().Set("Retry-After", "5")
			http.Error(w, "Service unavailable", http.StatusServiceUnavailable)
			return
		}
		oauthQuery := ""
		if continueOAuth {
			oauthQuery = "&oauth=1"
		}
		providerName := strings.ToLower(strings.TrimSpace(r.PathValue("provider")))
		if h.ctx.AuthState == nil || h.ctx.SocialAuth == nil {
			http.Redirect(w, r, h.loginErrorRedirectURL("social_unavailable")+oauthQuery, http.StatusSeeOther)
			return
		}
		rawState := r.URL.Query().Get("state")
		if !h.hasSocialStateCookie(r, rawState) {
			http.Redirect(w, r, h.loginErrorRedirectURL("social_state_invalid")+oauthQuery, http.StatusSeeOther)
			return
		}
		h.clearSocialStateCookie(w, rawState)
		state, ok := h.ctx.AuthState.ConsumeSocialOAuthState(rawState)
		if !ok || state.Provider != providerName {
			http.Redirect(w, r, h.loginErrorRedirectURL("social_state_invalid")+oauthQuery, http.StatusSeeOther)
			return
		}
		if !h.socialUserAvailable(r, state.UserID) {
			//nolint:gosec // Server-owned state selects only fixed same-instance error/management paths; the opaque handle is query-encoded.
			http.Redirect(w, r, h.socialErrorRedirectURL(state, "social_state_invalid", continueOAuth), http.StatusSeeOther)
			return
		}
		if state.NativeManagement != "" {
			shared.NativeManagementHeaders(w)
		}
		if strings.TrimSpace(r.URL.Query().Get("error")) != "" {
			h.appendAuthAuditSystem(r, "auth.social_login_failed", "failure", providerName, "provider="+providerName+";reason=cancelled")
			//nolint:gosec // Server-owned state selects only fixed same-instance error/management paths; the opaque handle is query-encoded.
			http.Redirect(w, r, h.socialErrorRedirectURL(state, "social_provider_cancelled", continueOAuth), http.StatusSeeOther)
			return
		}
		providerConfig, err := socialauth.ConfigForProvider(h.ctx.Config, providerName)
		if err != nil {
			//nolint:gosec // Server-owned state selects only fixed same-instance error/management paths; the opaque handle is query-encoded.
			http.Redirect(w, r, h.socialErrorRedirectURL(state, "social_provider_unavailable", continueOAuth), http.StatusSeeOther)
			return
		}
		identity, err := h.ctx.SocialAuth.Complete(r.Context(), providerConfig, socialauth.FlowState{
			Nonce: state.Nonce, CodeVerifier: state.CodeVerifier,
		}, r.URL.Query().Get("code"))
		if err != nil {
			shared.LoggerFromContext(r.Context()).Warn("Social provider callback failed", "provider", providerName, "category", socialErrorCategory(err))
			h.appendAuthAuditSystem(r, "auth.social_login_failed", "failure", providerName, "provider="+providerName+";reason="+socialErrorCategory(err))
			//nolint:gosec // The server-owned attempt selects only fixed same-instance paths and query-encodes its opaque handle.
			http.Redirect(w, r, h.socialErrorRedirectURL(state, socialCallbackErrorCode(err), continueOAuth), http.StatusSeeOther)
			return
		}

		if state.Flow == "link" {
			if state.NativeManagement != "" {
				if continueOAuth || !h.ctx.NativeManagementOperation(w, r, state.NativeManagement, shared.NativeManagement{Action: "social_link", Provider: state.Provider}, rawState, false) {
					return
				}
				r = r.WithContext(context.WithValue(r.Context(), nativeManagementMutationKey{}, state.NativeManagement))
			}
			if err := h.completeAuthenticatedSocialLink(r, state.UserID, identity); err != nil {
				category := socialDatabaseErrorCategory(err)
				shared.LoggerFromContext(r.Context()).Warn("Social identity link failed", "provider", providerName, "category", category, "user_id", state.UserID)
				h.appendAuthAuditForUserTeams(r, state.UserID, "auth.social_identity_link_failed", "failure", "provider="+providerName+";reason="+category, true)
				//nolint:gosec // The server-owned attempt selects only fixed same-instance paths and query-encodes its opaque handle.
				http.Redirect(w, r, h.socialErrorRedirectURL(state, "social_identity_conflict", continueOAuth), http.StatusSeeOther)
				return
			}
			if state.NativeManagement != "" {
				h.appendAuthAuditForUserTeams(r, state.UserID, "auth.social_identity_linked", "success", "provider="+providerName+";reason=authenticated_session", true)
				http.Redirect(w, r, appurl.Path(h.ctx.Config.PublicURL, shared.NativeManagementReturnPath(state.NativeManagement)), http.StatusSeeOther)
				return
			}
			h.appendAuthAuditForUserTeams(r, state.UserID, "auth.social_identity_linked", "success", "provider="+providerName+";reason=authenticated_session", true)
			http.Redirect(w, r, appurl.Path(h.ctx.Config.PublicURL, "/settings?tab=security&social=linked"), http.StatusSeeOther)
			return
		}

		credential, err := h.appleLinkCredential(identity)
		if credential == "" {
			identity.AppleClientID = ""
		}
		if err != nil {
			//nolint:gosec // The server-owned attempt selects only fixed same-instance paths and query-encodes its opaque handle.
			http.Redirect(w, r, h.socialErrorRedirectURL(state, "social_login_failed", continueOAuth), http.StatusSeeOther)
			return
		}

		user, _, err := h.ctx.Store.GetUserBySocialIdentity(r.Context(), identity.Provider, identity.Subject)
		if err == nil && user == nil && identity.EmailVerified && identity.Provider != socialauth.ProviderMicrosoft {
			user, err = h.ctx.Store.GetUserByEmail(r.Context(), identity.Email)
		}
		if err != nil || (state.UserID != uuid.Nil && user != nil && user.ID != state.UserID) {
			//nolint:gosec // The server-owned attempt selects only fixed same-instance paths and query-encodes its opaque handle.
			http.Redirect(w, r, h.socialErrorRedirectURL(state, "social_login_failed", continueOAuth), http.StatusSeeOther)
			return
		}
		userID := state.UserID
		if user != nil {
			userID = user.ID
		}
		completionToken := h.ctx.AuthState.CreateSocialCompletion(shared.SocialCompletion{
			UserID:   userID,
			Provider: identity.Provider, Subject: identity.Subject, ObservedEmail: identity.Email,
			EmailVerified: identity.EmailVerified, Flow: state.Flow,
			AppleClientID: identity.AppleClientID, AppleRefreshTokenCiphertext: credential,
			InviteToken: state.InviteToken, ReturnPath: state.ReturnPath, RememberMe: state.RememberMe,
			ExpiresAt: time.Now().UTC().Add(socialCompletionTTL),
		})
		//nolint:gosec // The redirect is constructed from the configured public URL and allowlisted local flow paths.
		http.Redirect(w, r, h.socialCompletionRedirectURL(state, completionToken), http.StatusSeeOther)
	}
}

func socialStateCookieName(rawState string) (string, string, bool) {
	stateID, err := uuid.Parse(strings.TrimSpace(rawState))
	if err != nil || stateID == uuid.Nil {
		return "", "", false
	}
	canonical := stateID.String()
	return socialStateCookiePrefix + canonical, canonical, true
}

func (h *handler) setSocialStateCookie(w http.ResponseWriter, rawState string) {
	name, canonical, ok := socialStateCookieName(rawState)
	if !ok {
		return
	}
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure follows the configured public URL; local HTTP development intentionally uses an insecure cookie.
		Name: name, Value: canonical, Path: h.socialStateCookiePath(),
		Expires: time.Now().UTC().Add(socialFlowTTL), MaxAge: int(socialFlowTTL / time.Second),
		HttpOnly: true, Secure: authcore.CookieSecure(h.ctx.Config.PublicURL),
		SameSite: http.SameSiteLaxMode,
	})
}

func (h *handler) hasSocialStateCookie(r *http.Request, rawState string) bool {
	name, canonical, ok := socialStateCookieName(rawState)
	if !ok {
		return false
	}
	cookie, err := r.Cookie(name)
	return err == nil && subtle.ConstantTimeCompare([]byte(strings.TrimSpace(cookie.Value)), []byte(canonical)) == 1
}

func (h *handler) clearSocialStateCookie(w http.ResponseWriter, rawState string) {
	name, _, ok := socialStateCookieName(rawState)
	if !ok {
		return
	}
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure follows the configured public URL; local HTTP development intentionally uses an insecure cookie.
		Name: name, Value: "", Path: h.socialStateCookiePath(), Expires: time.Unix(0, 0), MaxAge: -1,
		HttpOnly: true, Secure: authcore.CookieSecure(h.ctx.Config.PublicURL),
		SameSite: http.SameSiteLaxMode,
	})
}

func (h *handler) socialStateCookiePath() string {
	if h == nil || h.ctx == nil || h.ctx.Config == nil {
		return socialStateCookieRoute
	}
	publicURL, err := url.Parse(strings.TrimSpace(h.ctx.Config.PublicURL))
	if err != nil {
		return socialStateCookieRoute
	}
	_, prefix, ok := appurl.Prefix(publicURL.EscapedPath())
	if !ok {
		return socialStateCookieRoute
	}
	if prefix == "" {
		return socialStateCookieRoute
	}
	return prefix + socialStateCookieRoute
}

// Linking can commit before the store's final read fails; invalidate either way.
func (h *handler) linkPrimarySocialIdentity(r *http.Request, input database.LinkSocialIdentityInput) (*database.SocialIdentity, error) {
	identity, err := h.ctx.Store.LinkSocialIdentity(r.Context(), input)
	if handle, _ := r.Context().Value(nativeManagementMutationKey{}).(string); handle != "" && err == nil {
		h.ctx.FinishNativeManagementMutation(r, handle, input.UserID)
	} else {
		h.ctx.AuthState.InvalidateNativeAuth(input.UserID)
	}
	return identity, err
}

func (h *handler) socialUserAvailable(r *http.Request, userID uuid.UUID) bool {
	if userID == uuid.Nil {
		return true
	}
	available, err := h.ctx.HumanSessionUserAvailable(r.Context(), userID)
	return err == nil && available
}

func (h *handler) completeAuthenticatedSocialLink(r *http.Request, userID uuid.UUID, identity socialauth.Identity) error {
	if userID == uuid.Nil {
		return errors.New("authenticated user is required")
	}
	if identity.EmailVerified && identity.Email != "" {
		matched, err := h.ctx.Store.GetUserByEmail(r.Context(), identity.Email)
		if err != nil {
			return err
		}
		if matched != nil && matched.ID != userID {
			return database.ErrSocialIdentityConflict
		}
	}
	credential, err := h.appleLinkCredential(identity)
	if credential == "" {
		identity.AppleClientID = ""
	}
	if err != nil {
		return err
	}
	_, err = h.linkPrimarySocialIdentity(r, database.LinkSocialIdentityInput{
		AppleClientID: identity.AppleClientID, AppleRefreshTokenCiphertext: credential,
		UserID: userID, Provider: identity.Provider, Subject: identity.Subject, ObservedEmail: identity.Email,
	})
	return err
}

func (h *handler) handleSocialPreview() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.ctx == nil || h.ctx.AuthState == nil || h.ctx.Store == nil {
			writeSocialError(r.Context(), w, http.StatusServiceUnavailable, "social_unavailable")
			return
		}
		var req socialCompletionRequest
		if !decodeSocialJSON(w, r, &req, false) {
			return
		}
		completion, ok := h.ctx.AuthState.GetSocialCompletion(req.CompletionToken)
		if !ok || !h.socialUserAvailable(r, completion.UserID) {
			writeSocialError(r.Context(), w, http.StatusConflict, "social_completion_invalid")
			return
		}
		config, err := socialauth.ConfigForProvider(h.ctx.Config, completion.Provider)
		if err != nil {
			writeSocialError(r.Context(), w, http.StatusServiceUnavailable, "social_provider_unavailable")
			return
		}
		emailConfirmationRequired := false
		if completion.Provider == socialauth.ProviderMicrosoft {
			identity, err := h.ctx.Store.GetSocialIdentity(r.Context(), completion.Provider, completion.Subject)
			if err != nil {
				writeSocialError(r.Context(), w, http.StatusInternalServerError, "social_login_failed")
				return
			}
			emailConfirmationRequired = identity == nil
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, socialPreviewResponse{
			Provider: completion.Provider, DisplayName: config.DisplayName, ObservedEmail: completion.ObservedEmail,
			EmailVerified: completion.EmailVerified, EmailConfirmationRequired: emailConfirmationRequired, Flow: completion.Flow,
		})
	}
}

func (h *handler) handleSocialComplete() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.ctx == nil || h.ctx.AuthState == nil || h.ctx.Store == nil {
			writeSocialError(r.Context(), w, http.StatusServiceUnavailable, "social_unavailable")
			return
		}
		var req socialCompletionRequest
		if !decodeSocialJSON(w, r, &req, false) {
			return
		}
		completion, ok := h.ctx.AuthState.ConsumeSocialCompletion(req.CompletionToken)
		if !ok || !h.socialUserAvailable(r, completion.UserID) {
			writeSocialError(r.Context(), w, http.StatusConflict, "social_completion_invalid")
			return
		}
		if h.deletionReauthentication(completion.ReturnPath) && completion.Flow != "login" {
			writeSocialError(r.Context(), w, http.StatusForbidden, "social_flow_invalid")
			return
		}
		if !h.deletionAuthRequest(w, r, completion.ReturnPath) {
			return
		}
		switch completion.Flow {
		case "invite":
			h.completeSocialInvite(w, r, completion)
		case "login":
			h.completeSocialLogin(w, r, req, completion)
		default:
			writeSocialError(r.Context(), w, http.StatusBadRequest, "social_flow_invalid")
		}
	}
}

func (h *handler) completeSocialLogin(w http.ResponseWriter, r *http.Request, req socialCompletionRequest, completion shared.SocialCompletion) {
	user, identity, err := h.ctx.Store.GetUserBySocialIdentity(r.Context(), completion.Provider, completion.Subject)
	if err != nil {
		writeSocialError(r.Context(), w, http.StatusInternalServerError, "social_login_failed")
		return
	}
	if h.deletionReauthentication(completion.ReturnPath) && (identity == nil || user == nil || !h.validateDeletionSubject(completion.ReturnPath, user.ID)) {
		writeSocialError(r.Context(), w, http.StatusForbidden, "social_login_failed")
		return
	}
	if identity == nil && completion.EmailVerified && completion.Provider != socialauth.ProviderMicrosoft {
		user, err = h.ctx.Store.GetUserByEmail(r.Context(), completion.ObservedEmail)
		if err != nil {
			writeSocialError(r.Context(), w, http.StatusInternalServerError, "social_login_failed")
			return
		}
		if user != nil {
			if completion.UserID != uuid.Nil && completion.UserID != user.ID {
				writeSocialError(r.Context(), w, http.StatusConflict, "social_completion_invalid")
				return
			}
			identity, err = h.linkPrimarySocialIdentity(r, database.LinkSocialIdentityInput{
				UserID: user.ID, Provider: completion.Provider, Subject: completion.Subject,
				ObservedEmail: completion.ObservedEmail, MarkUsed: true,
				AppleClientID: completion.AppleClientID, AppleRefreshTokenCiphertext: completion.AppleRefreshTokenCiphertext,
			})
			if err != nil {
				h.appendAuthAuditSystem(r, "auth.social_login_failed", "failure", completion.Provider, "provider="+completion.Provider+";reason=identity_conflict")
				writeSocialError(r.Context(), w, http.StatusConflict, "social_identity_conflict")
				return
			}
			h.appendAuthAuditForUserTeams(r, user.ID, "auth.social_identity_linked", "success", "provider="+completion.Provider+";reason=verified_email_match", true)
		}
	}
	if identity != nil && user != nil {
		if completion.UserID != uuid.Nil && completion.UserID != user.ID {
			writeSocialError(r.Context(), w, http.StatusConflict, "social_completion_invalid")
			return
		}
		_, err = h.ctx.Store.LinkSocialIdentity(r.Context(), database.LinkSocialIdentityInput{
			UserID: user.ID, Provider: completion.Provider, Subject: completion.Subject,
			ObservedEmail: completion.ObservedEmail, MarkUsed: true,
			AppleClientID: completion.AppleClientID, AppleRefreshTokenCiphertext: completion.AppleRefreshTokenCiphertext,
		})
		if err != nil {
			writeSocialError(r.Context(), w, http.StatusConflict, "social_identity_conflict")
			return
		}
		h.writeCompletedSocialLogin(w, r, user.ID, completion)
		return
	}

	if completion.Provider == socialauth.ProviderMicrosoft {
		targetEmail := strings.TrimSpace(req.Email)
		if targetEmail == "" {
			targetEmail = completion.ObservedEmail
		}
		targetEmail, _, err = sso.NormalizeEmail(targetEmail)
		if err != nil {
			writeSocialError(r.Context(), w, http.StatusBadRequest, "social_email_required")
			return
		}
		targetUser, err := h.ctx.Store.GetUserByEmail(r.Context(), targetEmail)
		if err != nil {
			writeSocialError(r.Context(), w, http.StatusInternalServerError, "social_login_failed")
			return
		}
		if targetUser == nil {
			if h.socialSignupEnabled() {
				shared.WriteJSON(r.Context(), w, http.StatusOK, h.socialSignupRequiredResponse(completion))
				return
			}
			h.appendAuthAuditSystem(r, "auth.social_login_failed", "failure", completion.Provider, "provider="+completion.Provider+";reason=account_not_found")
			writeSocialError(r.Context(), w, http.StatusForbidden, "social_account_not_found")
			return
		}
		if err := h.sendSocialConfirmation(r, completion, targetEmail, &targetUser.ID, socialCloudSignupRequest{}); err != nil {
			writeSocialError(r.Context(), w, http.StatusBadGateway, "social_confirmation_failed")
			return
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, socialCompleteResponse{Status: "verification_sent"})
		return
	}

	if completion.Provider == socialauth.ProviderApple && !completion.EmailVerified {
		writeSocialError(r.Context(), w, http.StatusForbidden, "social_email_unverified")
		return
	}
	if h.socialSignupEnabled() {
		shared.WriteJSON(r.Context(), w, http.StatusOK, h.socialSignupRequiredResponse(completion))
		return
	}
	writeSocialError(r.Context(), w, http.StatusForbidden, "social_account_not_found")
	h.appendAuthAuditSystem(r, "auth.social_login_failed", "failure", completion.Provider, "provider="+completion.Provider+";reason=account_not_found")
}

func (h *handler) completeSocialInvite(w http.ResponseWriter, r *http.Request, completion shared.SocialCompletion) {
	email, err := h.ctx.Store.ResolvePasswordResetEmail(r.Context(), completion.InviteToken)
	if err != nil {
		writeSocialError(r.Context(), w, http.StatusBadRequest, "invite_invalid")
		return
	}
	if completion.Provider != socialauth.ProviderMicrosoft {
		providerEmail, _, normalizeErr := sso.NormalizeEmail(completion.ObservedEmail)
		if normalizeErr != nil || !completion.EmailVerified || !strings.EqualFold(providerEmail, email) {
			h.appendAuthAuditSystem(r, "auth.social_login_failed", "failure", completion.Provider, "provider="+completion.Provider+";reason=invite_email_mismatch")
			writeSocialError(r.Context(), w, http.StatusForbidden, "social_invite_email_mismatch")
			return
		}
	}
	user, err := h.ctx.Store.GetUserByEmail(r.Context(), email)
	if err != nil || user == nil {
		writeSocialError(r.Context(), w, http.StatusBadRequest, "invite_invalid")
		return
	}
	if completion.UserID != uuid.Nil && completion.UserID != user.ID {
		writeSocialError(r.Context(), w, http.StatusConflict, "social_completion_invalid")
		return
	}
	pendingInvites, err := h.ctx.Store.ListPendingTeamInvitesByEmail(r.Context(), email)
	if err != nil || len(pendingInvites) == 0 {
		writeSocialError(r.Context(), w, http.StatusBadRequest, "invite_invalid")
		return
	}
	if err := h.validateCloudInviteAcceptance(r.Context(), email, user.ID, pendingInvites); err != nil {
		h.writeInviteAcceptanceError(r.Context(), w, err, user.ID)
		return
	}
	if _, err := h.linkPrimarySocialIdentity(r, database.LinkSocialIdentityInput{
		UserID: user.ID, Provider: completion.Provider, Subject: completion.Subject,
		ObservedEmail: completion.ObservedEmail, MarkUsed: true,
		AppleClientID: completion.AppleClientID, AppleRefreshTokenCiphertext: completion.AppleRefreshTokenCiphertext,
	}); err != nil {
		writeSocialError(r.Context(), w, http.StatusConflict, "social_identity_conflict")
		return
	}
	h.appendAuthAuditForUserTeams(r, user.ID, "auth.social_identity_linked", "success", "provider="+completion.Provider+";reason=valid_invite", true)
	acceptedEmail, acceptedInvites, err := h.ctx.Store.AcceptInviteForAuthenticatedUser(r.Context(), completion.InviteToken, user.ID)
	if err != nil {
		h.writeInviteAcceptanceError(r.Context(), w, err, user.ID)
		return
	}
	h.appendInviteAcceptedAuditEvents(r, user.ID, acceptedEmail, acceptedInvites)
	h.writeCompletedSocialLogin(w, r, user.ID, completion)
}

func (h *handler) writeCompletedSocialLogin(w http.ResponseWriter, r *http.Request, userID uuid.UUID, completion shared.SocialCompletion) {
	if !h.bindNativeLogin(r, w, completion.ReturnPath, userID) {
		return
	}
	r = withNativeReturnPath(r, completion.ReturnPath)
	response, err := h.beginUserLogin(r, w, userID, completion.RememberMe, completion.Provider)
	if err != nil {
		shared.LoggerFromContext(r.Context()).Error("Failed to complete social login", "error_kind", socialLoginErrorCategory(err), "provider", completion.Provider, "user_id", userID)
		writeSocialError(r.Context(), w, http.StatusInternalServerError, "social_login_failed")
		return
	}
	if response.Status == "mfa_required" {
		h.appendAuthAuditForUserTeams(r, userID, "auth.mfa_required", "success", "provider="+completion.Provider+";reason=local_mfa_enabled", true)
	} else {
		h.appendAuthAuditForUserTeams(r, userID, "auth.social_login_succeeded", "success", "provider="+completion.Provider+";reason=success", true)
	}
	shared.WriteJSON(r.Context(), w, http.StatusOK, socialCompleteResponse{
		Status: response.Status, RedirectURL: completion.ReturnPath, ChallengeToken: response.ChallengeToken,
		Factors: response.Factors, Passkey: response.Passkey,
	})
}

func (h *handler) handleSocialCloudSignupComplete() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.ctx == nil || h.ctx.AuthState == nil || h.ctx.Store == nil {
			writeSocialError(r.Context(), w, http.StatusServiceUnavailable, "social_unavailable")
			return
		}
		if !h.socialSignupEnabled() {
			writeSocialError(r.Context(), w, http.StatusNotFound, "social_signup_disabled")
			return
		}
		var req socialCloudSignupRequest
		if !decodeSocialJSON(w, r, &req, false) {
			return
		}
		completion, ok := h.ctx.AuthState.GetSocialCompletion(req.CompletionToken)
		if !ok || completion.UserID != uuid.Nil || (completion.Flow != "signup" && completion.Flow != "login") {
			writeSocialError(r.Context(), w, http.StatusConflict, "social_completion_invalid")
			return
		}

		req.TeamName = strings.TrimSpace(req.TeamName)
		req.Locale = mailer.NormalizeLocale(req.Locale)
		req.PlanCode = normalizeSocialPlan(req.PlanCode)
		req.BillingInterval = normalizeSocialBilling(req.BillingInterval)
		req.Jurisdiction = strings.ToUpper(strings.TrimSpace(req.Jurisdiction))
		if req.TeamName == "" {
			req.TeamName = localization.DefaultTeamName(req.Locale, "")
		}
		if !req.AcceptedTOS || req.TeamName == "" || req.PlanCode == "" || req.BillingInterval == "" || (req.Jurisdiction != "EU" && req.Jurisdiction != "US") {
			writeSocialError(r.Context(), w, http.StatusBadRequest, "social_signup_invalid")
			return
		}
		configuredJurisdiction := shared.NormalizeCloudJurisdiction(h.ctx.Config.CloudJurisdiction)
		if configuredJurisdiction != "" && req.Jurisdiction != "" && configuredJurisdiction != req.Jurisdiction {
			writeSocialError(r.Context(), w, http.StatusBadRequest, "jurisdiction_mismatch")
			return
		}

		if completion.Provider == socialauth.ProviderApple && !completion.EmailVerified {
			writeSocialError(r.Context(), w, http.StatusForbidden, "social_email_unverified")
			return
		}
		targetEmail := completion.ObservedEmail
		if completion.Provider == socialauth.ProviderMicrosoft {
			targetEmail = req.Email
		}
		var err error
		targetEmail, _, err = sso.NormalizeEmail(targetEmail)
		if err != nil {
			writeSocialError(r.Context(), w, http.StatusBadRequest, "social_email_required")
			return
		}
		existing, err := h.ctx.Store.GetUserByEmail(r.Context(), targetEmail)
		if err != nil {
			writeSocialError(r.Context(), w, http.StatusInternalServerError, "social_signup_failed")
			return
		}
		if existing != nil {
			writeSocialError(r.Context(), w, http.StatusConflict, "social_account_exists")
			return
		}
		consumed, ok := h.ctx.AuthState.ConsumeSocialCompletion(req.CompletionToken)
		if !ok {
			writeSocialError(r.Context(), w, http.StatusConflict, "social_completion_invalid")
			return
		}
		completion = consumed

		if completion.Provider == socialauth.ProviderMicrosoft {
			if err := h.sendSocialConfirmation(r, completion, targetEmail, nil, req); err != nil {
				writeSocialError(r.Context(), w, http.StatusBadGateway, "social_confirmation_failed")
				return
			}
			shared.WriteJSON(r.Context(), w, http.StatusCreated, map[string]any{
				"status": "verification_sent", "plan_code": req.PlanCode, "billing": req.BillingInterval,
			})
			return
		}

		account, err := h.createSocialCloudAccount(r, completion, targetEmail, req)
		if err != nil {
			status := http.StatusInternalServerError
			code := "social_signup_failed"
			if errors.Is(err, database.ErrUserEmailAlreadyExists) || errors.Is(err, database.ErrSocialIdentityConflict) {
				status = http.StatusConflict
				code = "social_account_exists"
			}
			writeSocialError(r.Context(), w, status, code)
			return
		}
		if !h.bindNativeLogin(r, w, completion.ReturnPath, account.UserID) {
			return
		}
		if _, _, err := h.ctx.IssueLoginSession(r, w, account.UserID, shared.LoginSessionOptions{}); err != nil {
			writeSocialError(r.Context(), w, http.StatusInternalServerError, "social_signup_failed")
			return
		}
		h.appendAuthAuditForUserTeams(r, account.UserID, "auth.social_signup_succeeded", "success", "provider="+completion.Provider+";reason=verified_provider_email", true)
		shared.WriteJSON(r.Context(), w, http.StatusCreated, map[string]any{
			"status": "ok", "plan_code": req.PlanCode, "billing": req.BillingInterval,
			"redirect_url": nativeSignupDestination(completion.ReturnPath, socialSignupRedirect(req.PlanCode, req.BillingInterval)),
		})
	}
}

func (h *handler) sendSocialConfirmation(r *http.Request, completion shared.SocialCompletion, targetEmail string, targetUserID *uuid.UUID, signup socialCloudSignupRequest) error {
	if h.ctx.Mailer == nil {
		return errors.New("mailer is unavailable")
	}
	entry := database.PendingSocialConfirmation{
		CampaignClickID: signup.CampaignClickID,
		Provider:        completion.Provider, Subject: completion.Subject, ObservedEmail: completion.ObservedEmail,
		TargetEmail: targetEmail, TargetUserID: targetUserID, TeamName: signup.TeamName,
		Jurisdiction: signup.Jurisdiction, Locale: signup.Locale, PlanCode: signup.PlanCode,
		BillingInterval: signup.BillingInterval, ReturnPath: nativeSignupReturnPath(completion.ReturnPath),
		RememberMe: completion.RememberMe,
	}
	if signup.AcceptedTOS {
		entry.AcceptedTosAt = time.Now().UTC()
	}
	token, err := h.ctx.Store.CreatePendingSocialConfirmation(r.Context(), entry)
	if err != nil {
		return err
	}
	locale := signup.Locale
	if targetUserID != nil {
		locale = h.preferredMailLocale(r, *targetUserID)
	}
	confirmURL := appurl.Path(h.ctx.Config.PublicURL, "/api/auth/social/confirm?token="+url.QueryEscape(token))
	lifetime := int(database.PendingSocialConfirmationTTL / time.Minute)
	return h.ctx.Mailer.Send(targetEmail, mailables.NewSocialConfirmation(confirmURL, providerDisplayName(completion.Provider), locale, lifetime))
}

func providerDisplayName(provider string) string {
	switch provider {
	case socialauth.ProviderGoogle:
		return "Google"
	case socialauth.ProviderGitHub:
		return "GitHub"
	case socialauth.ProviderApple:
		return "Apple"
	case socialauth.ProviderMicrosoft:
		return "Microsoft"
	default:
		return "the selected provider"
	}
}

func (h *handler) socialSignupRequiredResponse(completion shared.SocialCompletion) socialCompleteResponse {
	completion.Flow = "signup"
	completion.ExpiresAt = time.Now().UTC().Add(socialCompletionTTL)
	destination := "/signup/social/complete"
	if handle := shared.NativeAuthHandle(completion.ReturnPath); handle != "" {
		destination += "?native=" + url.QueryEscape(handle)
	}
	return socialCompleteResponse{
		Status: "signup_required", RedirectURL: destination,
		CompletionToken: h.ctx.AuthState.CreateSocialCompletion(completion),
	}
}

func (h *handler) handleSocialConfirmation() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Keep the one-time email confirmation retryable while OAuth state is unavailable.
		continueOAuth, err := h.ctx.OAuthProvider.HasContinuation(r.Context(), r)
		if err != nil {
			w.Header().Set("Retry-After", "5")
			http.Error(w, "Service unavailable", http.StatusServiceUnavailable)
			return
		}
		oauthQuery := ""
		if continueOAuth {
			oauthQuery = "&oauth=1"
		}
		token := strings.TrimSpace(r.URL.Query().Get("token"))
		entry, err := h.ctx.Store.ConsumePendingSocialConfirmation(r.Context(), token)
		if err != nil {
			http.Redirect(w, r, h.loginErrorRedirectURL("social_confirmation_invalid")+oauthQuery, http.StatusSeeOther)
			return
		}
		if entry.TargetUserID != nil {
			user, err := h.ctx.Store.GetUserByID(r.Context(), *entry.TargetUserID)
			if err != nil || user == nil || !strings.EqualFold(user.Email, entry.TargetEmail) {
				http.Redirect(w, r, h.loginErrorRedirectURL("social_confirmation_invalid")+oauthQuery, http.StatusSeeOther)
				return
			}
			if _, err := h.linkPrimarySocialIdentity(r, database.LinkSocialIdentityInput{
				UserID: user.ID, Provider: entry.Provider, Subject: entry.Subject, ObservedEmail: entry.ObservedEmail,
			}); err != nil {
				http.Redirect(w, r, h.loginErrorRedirectURL("social_identity_conflict")+oauthQuery, http.StatusSeeOther)
				return
			}
			h.appendAuthAuditForUserTeams(r, user.ID, "auth.social_identity_linked", "success", "provider="+entry.Provider+";reason=hitkeep_email_confirmed", true)
			completionToken := h.ctx.AuthState.CreateSocialCompletion(shared.SocialCompletion{
				UserID:   user.ID,
				Provider: entry.Provider, Subject: entry.Subject, ObservedEmail: entry.ObservedEmail,
				Flow: "login", ReturnPath: sanitizeAuthReturnPath(entry.ReturnPath), RememberMe: entry.RememberMe,
				ExpiresAt: time.Now().UTC().Add(socialCompletionTTL),
			})
			query := url.Values{"info": {"social_confirmed"}, "email": {user.Email}}
			if shared.NativeAuthHandle(entry.ReturnPath) != "" {
				query.Set("returnUrl", entry.ReturnPath)
			}
			if continueOAuth {
				query.Set("oauth", "1")
			}
			redirectURL := appurl.Path(h.ctx.Config.PublicURL, "/login?"+query.Encode()) + "#social_token=" + url.QueryEscape(completionToken)
			http.Redirect(w, r, redirectURL, http.StatusSeeOther)
			return
		}
		if !h.socialSignupEnabled() || entry.AcceptedTosAt.IsZero() {
			http.Redirect(w, r, appurl.Path(h.ctx.Config.PublicURL, "/signup?error=social_confirmation_invalid"+oauthQuery), http.StatusSeeOther)
			return
		}
		completion := shared.SocialCompletion{
			Provider: entry.Provider, Subject: entry.Subject, ObservedEmail: entry.ObservedEmail,
		}
		signup := socialCloudSignupRequest{
			CampaignClickID: entry.CampaignClickID,
			TeamName:        entry.TeamName, PlanCode: entry.PlanCode, BillingInterval: entry.BillingInterval,
			Jurisdiction: entry.Jurisdiction, Locale: entry.Locale, AcceptedTOS: true,
		}
		account, err := h.createSocialCloudAccount(r, completion, entry.TargetEmail, signup)
		if err != nil {
			http.Redirect(w, r, appurl.Path(h.ctx.Config.PublicURL, "/signup?error=social_confirmation_invalid"+oauthQuery), http.StatusSeeOther)
			return
		}
		if !h.bindNativeLogin(r, w, entry.ReturnPath, account.UserID) {
			return
		}
		if _, _, err := h.ctx.IssueLoginSession(r, w, account.UserID, shared.LoginSessionOptions{RememberMe: entry.RememberMe}); err != nil {
			http.Redirect(w, r, appurl.Path(h.ctx.Config.PublicURL, "/signup?error=social_confirmation_invalid"+oauthQuery), http.StatusSeeOther)
			return
		}
		h.appendAuthAuditForUserTeams(r, account.UserID, "auth.social_signup_succeeded", "success", "provider="+entry.Provider+";reason=hitkeep_email_confirmed", true)
		destination := nativeSignupDestination(entry.ReturnPath, socialSignupRedirect(entry.PlanCode, entry.BillingInterval))
		if continueOAuth && destination == "/dashboard" {
			destination = "/oauth/consent"
		}
		//nolint:gosec // G710: destination is a bounded native reference or allowlisted plan path; publicRedirectURL pins the configured origin and prefix.
		http.Redirect(w, r, h.publicRedirectURL(destination), http.StatusSeeOther)
	}
}

func (h *handler) createSocialCloudAccount(r *http.Request, completion shared.SocialCompletion, email string, req socialCloudSignupRequest) (*database.ManagedSocialAccount, error) {
	randomPassword, err := security.GenerateRandomChallenge(48)
	if err != nil {
		return nil, err
	}
	passwordHash, err := HashPassword(randomPassword)
	if err != nil {
		return nil, err
	}
	account, err := h.ctx.Store.CreateManagedSocialAccount(r.Context(), database.CreateManagedSocialAccountInput{
		CampaignClickID: req.CampaignClickID,
		Email:           email, HashedPassword: passwordHash, TeamName: req.TeamName, Locale: req.Locale,
		Provider: completion.Provider, Subject: completion.Subject, ObservedEmail: completion.ObservedEmail,
		AppleClientID: completion.AppleClientID, AppleRefreshTokenCiphertext: completion.AppleRefreshTokenCiphertext,
		PlanCode: req.PlanCode, BillingInterval: req.BillingInterval,
	})
	if err != nil {
		return nil, err
	}
	if _, err := h.ctx.Store.RecordCloudConversionEvent(r.Context(), database.CloudConversionEvent{
		TenantID: account.TenantID, EventName: database.CloudConversionSignupVerified,
		PlanCode: req.PlanCode, BillingInterval: req.BillingInterval,
	}); err != nil {
		shared.LoggerFromContext(r.Context()).Warn("Failed to record social signup conversion", "error", err, "team_id", account.TenantID, "provider", completion.Provider)
	}
	return account, nil
}

func (h *handler) handleSocialUnlink() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID := shared.GetUserIDFromContext(r)
		provider := strings.ToLower(strings.TrimSpace(r.PathValue("provider")))
		var req struct {
			CurrentPassword string `json:"current_password"`
		}
		if !decodeSocialJSON(w, r, &req, true) {
			return
		}

		passwordConfirmed := false
		if req.CurrentPassword != "" {
			user, err := h.ctx.Store.GetUserByID(r.Context(), userID)
			if err != nil || user == nil {
				writeSocialError(r.Context(), w, http.StatusInternalServerError, "social_unlink_failed")
				return
			}
			if user.PasswordLoginEnabled {
				match, verifyErr := verifyPassword(req.CurrentPassword, user.Password)
				passwordConfirmed = verifyErr == nil && match
			}
		}

		manualRevocation := false
		if err := h.ctx.Store.DeleteSocialIdentityWithGuardAndHook(r.Context(), userID, provider, passwordConfirmed, func(identity *database.SocialIdentity) {
			manualRevocation = !h.revokeAppleIdentity(r.Context(), identity)
		}); err != nil {
			reason := "storage"
			switch {
			case errors.Is(err, database.ErrSocialIdentityNotFound):
				reason = "identity_not_found"
				writeSocialError(r.Context(), w, http.StatusNotFound, "social_identity_not_found")
			case errors.Is(err, database.ErrSocialLastLoginMethod):
				reason = "last_login_method"
				writeSocialError(r.Context(), w, http.StatusConflict, "social_last_login_method")
			default:
				writeSocialError(r.Context(), w, http.StatusInternalServerError, "social_unlink_failed")
			}
			h.appendAuthAuditForUserTeams(r, userID, "auth.social_identity_unlink_failed", "failure", "provider="+provider+";reason="+reason, true)
			return
		}
		h.ctx.AuthState.InvalidateNativeAuth(userID)
		h.appendAuthAuditForUserTeams(r, userID, "auth.social_identity_unlinked", "success", "provider="+provider+";reason=alternative_method_available", true)
		if provider == socialauth.ProviderApple {
			status := "revoked"
			if manualRevocation {
				status = "manual_revocation_required"
			}
			shared.WriteJSON(r.Context(), w, http.StatusOK, api.SocialUnlinkResponse{Status: "unlinked", ProviderRevocations: []api.AccountDeletionProviderRevocation{{Provider: socialauth.ProviderApple, Status: status}}})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *handler) socialSignupEnabled() bool {
	return h.ctx != nil && h.ctx.Config != nil && h.ctx.Config.CloudHosted && h.ctx.Config.CloudSignupEnabled && h.ctx.Config.SocialSignupEnabled
}

func (h *handler) socialCompletionRedirectURL(state shared.SocialOAuthState, token string) string {
	fragment := "#social_token=" + url.QueryEscape(token)
	switch state.Flow {
	case "signup":
		path := state.ReturnPath
		if !strings.HasPrefix(path, "/signup/social/complete") {
			path = "/signup/social/complete"
		}
		return appurl.Path(h.ctx.Config.PublicURL, path) + fragment
	case "invite":
		destination := "/accept-invite?token=" + url.QueryEscape(state.InviteToken)
		if shared.NativeAuthHandle(state.ReturnPath) != "" {
			destination += "&returnUrl=" + url.QueryEscape(state.ReturnPath)
		}
		return appurl.Path(h.ctx.Config.PublicURL, destination) + fragment
	default:
		loginPath := "/login"
		if shared.NativeAuthHandle(state.ReturnPath) != "" {
			loginPath += "?returnUrl=" + url.QueryEscape(state.ReturnPath)
		}
		return appurl.Path(h.ctx.Config.PublicURL, loginPath) + fragment
	}
}

func (h *handler) socialErrorRedirectURL(state shared.SocialOAuthState, code string, continueOAuth bool) string {
	if state.NativeManagement != "" {
		h.ctx.AuthState.FailNativeManagement(state.NativeManagement)
		return appurl.Path(h.ctx.Config.PublicURL, shared.NativeManagementReturnPath(state.NativeManagement))
	}
	oauthQuery := ""
	if continueOAuth {
		oauthQuery = "&oauth=1"
	}
	switch state.Flow {
	case "link":
		return appurl.Path(h.ctx.Config.PublicURL, "/settings?tab=security&social="+url.QueryEscape(code))
	case "signup":
		retry := url.Values{"error": {code}}
		if continueOAuth {
			retry.Set("oauth", "1")
		}
		if u, err := url.ParseRequestURI(state.ReturnPath); err == nil && u.Path == "/signup/social/complete" {
			query := u.Query()
			if plan := normalizeSocialPlan(query.Get("plan")); plan != "" {
				retry.Set("plan", plan)
			}
			if billing := normalizeSocialBilling(query.Get("billing")); billing != "" {
				retry.Set("billing", billing)
			}
			if region := query.Get("region"); region == "EU" || region == "US" {
				retry.Set("region", region)
			}
			if lang := query.Get("lang"); lang != "" {
				retry.Set("lang", localization.NormalizeLocale(lang))
			}
			if clicks := query["sc_click"]; len(clicks) == 1 && database.NormalizeCampaignClickID(clicks[0]) != "" {
				retry.Set("sc_click", clicks[0])
			}
			if path := nativeSignupReturnPath(state.ReturnPath); shared.NativeAuthHandle(path) != "" {
				retry.Set("returnUrl", path)
			}
		}
		return appurl.Path(h.ctx.Config.PublicURL, "/signup?"+retry.Encode())
	case "invite":
		query := url.Values{"token": {state.InviteToken}, "error": {code}}
		return appurl.Path(h.ctx.Config.PublicURL, "/accept-invite?"+query.Encode())
	default:
		return h.loginErrorRedirectURL(code) + oauthQuery
	}
}

func normalizeSocialPlan(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "free", "pro", "business":
		return strings.ToLower(strings.TrimSpace(value))
	default:
		return ""
	}
}

func normalizeSocialBilling(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "monthly", "annual":
		return strings.ToLower(strings.TrimSpace(value))
	default:
		return ""
	}
}

func socialSignupRedirect(planCode, billing string) string {
	if planCode == "pro" || planCode == "business" {
		query := url.Values{"plan": {planCode}, "billing": {normalizeSocialBilling(billing)}}
		return "/signup/verified?" + query.Encode()
	}
	return "/dashboard"
}

func socialCallbackErrorCode(err error) string {
	switch {
	case errors.Is(err, socialauth.ErrEmailNotVerified):
		return "social_email_unverified"
	case errors.Is(err, socialauth.ErrProviderUnavailable), errors.Is(err, socialauth.ErrNotConfigured):
		return "social_provider_unavailable"
	default:
		return "social_login_failed"
	}
}

func socialErrorCategory(err error) string {
	switch {
	case errors.Is(err, socialauth.ErrTokenExchange):
		return "token_exchange"
	case errors.Is(err, socialauth.ErrTokenValidation):
		return "token_validation"
	case errors.Is(err, socialauth.ErrEmailNotVerified):
		return "email_unverified"
	case errors.Is(err, socialauth.ErrIdentityClaims):
		return "identity_claims"
	case errors.Is(err, socialauth.ErrNotConfigured):
		return "not_configured"
	default:
		return "provider_unavailable"
	}
}

func socialDatabaseErrorCategory(err error) string {
	switch {
	case errors.Is(err, database.ErrSocialIdentityConflict):
		return "subject_conflict"
	case errors.Is(err, database.ErrSocialProviderAlreadyLinked):
		return "provider_conflict"
	default:
		return "storage"
	}
}

func socialLoginErrorCategory(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, errAuthStateUnavailable):
		return "auth_state_unavailable"
	default:
		return "login_preparation_failed"
	}
}

func writeSocialError(ctx context.Context, w http.ResponseWriter, status int, code string) {
	shared.WriteJSON(ctx, w, status, map[string]string{"status": "error", "code": code})
}

func decodeSocialJSON(w http.ResponseWriter, r *http.Request, dest any, allowEmpty bool) bool {
	if err := json.UnmarshalReadOptionalStrict(http.MaxBytesReader(w, r.Body, maxAuthPayloadBytes), dest); err != nil {
		if allowEmpty && err == io.EOF {
			return true
		}
		writeSocialError(r.Context(), w, http.StatusBadRequest, "social_request_invalid")
		return false
	}
	return true
}
