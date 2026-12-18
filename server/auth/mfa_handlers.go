package auth

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/appurl"
	"hitkeep/database"
	"hitkeep/mailables"
	"hitkeep/mailer"
	"hitkeep/security"
	"hitkeep/server/shared"
)

type mfaTotpVerifyRequest struct {
	ChallengeToken string `json:"challenge_token"`
	Code           string `json:"code"`
}

type mfaEmailLinkRequest struct {
	ChallengeToken string `json:"challenge_token"`
	ReturnURL      string `json:"return_url,omitempty"`
}

func mfaAuditDetails(challenge database.LoginChallenge, reason string) string {
	details := "reason=" + strings.TrimSpace(reason)
	if provider := strings.TrimSpace(challenge.AuthProvider); provider != "" {
		details = "provider=" + provider + ";" + details
	}
	return details
}

func (h *handler) loadMFAChallenge(w http.ResponseWriter, r *http.Request, challengeToken string) (database.LoginChallenge, bool) {
	challengeID, err := uuid.Parse(strings.TrimSpace(challengeToken))
	if err != nil {
		http.Error(w, "Invalid challenge token", http.StatusBadRequest)
		return database.LoginChallenge{}, false
	}

	if h.ctx.AuthState == nil {
		http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
		return database.LoginChallenge{}, false
	}
	challenge, found := h.ctx.AuthState.GetPasskeyLoginChallenge(challengeID)
	if !found {
		http.Error(w, "MFA challenge not found", http.StatusConflict)
		return database.LoginChallenge{}, false
	}
	if strings.TrimSpace(challenge.Flow) != "mfa" || !challenge.HasUserID {
		http.Error(w, "Invalid MFA challenge", http.StatusForbidden)
		return database.LoginChallenge{}, false
	}

	if !h.deletionAuthRequest(w, r, challenge.NativeReturnPath) {
		return database.LoginChallenge{}, false
	}
	return challenge, true
}

func (h *handler) handleMFATOTPVerify() http.HandlerFunc {
	return h.handleMFACodeVerify(false)
}

func (h *handler) handleMFARecoveryCodeVerify() http.HandlerFunc {
	return h.handleMFACodeVerify(true)
}

func (h *handler) handleMFACodeVerify(recovery bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req mfaTotpVerifyRequest
		if !decodeAuthJSON(w, r, &req, false) {
			return
		}
		challenge, ok := h.loadMFAChallenge(w, r, req.ChallengeToken)
		if !ok {
			return
		}
		state := h.ctx.AuthState
		if _, status := state.BeginLoginChallengeVerification(challenge.ID); status != http.StatusOK {
			http.Error(w, http.StatusText(status), status)
			return
		}
		invalidCode := false
		defer func() { state.FinishLoginChallengeAttempt(challenge.ID, invalidCode) }()

		reason := "totp_succeeded"
		if recovery {
			_, consumed, err := h.ctx.Store.ConsumeRecoveryCodeIf(r.Context(), challenge.UserID, req.Code, func() bool {
				return state.CompleteLoginChallenge(challenge.ID)
			})
			if errors.Is(err, database.ErrRecoveryCodeCommitAborted) {
				http.Error(w, "MFA challenge not found", http.StatusConflict)
				return
			}
			if err != nil {
				shared.InternalError(w, r, "consume_recovery_code", err)
				return
			}
			if !consumed {
				invalidCode = true
				http.Error(w, "Invalid recovery code", http.StatusUnauthorized)
				return
			}
			reason = "recovery_code_succeeded"
		} else {
			secret, enabled, err := h.ctx.Store.GetUserTOTPSecret(r.Context(), challenge.UserID)
			if err != nil {
				shared.InternalError(w, r, "load_totp_secret", err)
				return
			}
			if !enabled {
				http.Error(w, "TOTP is not enabled", http.StatusConflict)
				return
			}
			if !security.ValidateTOTPCodeStrict(secret, req.Code, time.Now().UTC()) {
				invalidCode = true
				http.Error(w, "Invalid TOTP code", http.StatusUnauthorized)
				return
			}
			if !state.CompleteLoginChallenge(challenge.ID) {
				http.Error(w, "MFA challenge not found", http.StatusConflict)
				return
			}
		}
		if !h.bindNativeLogin(r, w, challenge.NativeReturnPath, challenge.UserID) {
			return
		}
		if err := h.issueVerifiedLoginSession(r, w, challenge.UserID, challenge.RememberMe, challenge.NativeReturnPath); err != nil {
			shared.InternalError(w, r, "issue_mfa_session", err)
			return
		}
		h.appendAuthAuditForUserTeams(r, challenge.UserID, "auth.mfa_succeeded", "success", mfaAuditDetails(challenge, reason), true)
		h.appendAuthAuditForUserTeams(r, challenge.UserID, "auth.login_succeeded", "success", mfaAuditDetails(challenge, "mfa_succeeded"), true)

		shared.WriteJSON(r.Context(), w, http.StatusOK, loginResponse{Status: "ok"})
	}
}

func (h *handler) handleMFAEmailLinkRequest() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.ctx.Mailer == nil {
			http.Error(w, "Email sign-in is not available", http.StatusServiceUnavailable)
			return
		}

		var req mfaEmailLinkRequest
		if !decodeAuthJSON(w, r, &req, false) {
			return
		}

		challenge, ok := h.loadMFAChallenge(w, r, req.ChallengeToken)
		if !ok {
			return
		}
		user, err := h.ctx.Store.GetUserByID(r.Context(), challenge.UserID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to load user for mfa email link", "error", err, "user_id", challenge.UserID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if user == nil {
			http.Error(w, "MFA challenge not found", http.StatusConflict)
			return
		}

		returnPath := sanitizeAuthReturnPath(req.ReturnURL)
		if challenge.NativeReturnPath != "" {
			returnPath = challenge.NativeReturnPath
		}
		tokenID, status := h.ctx.AuthState.CreateMFAEmailLink(challenge.ID, returnPath)
		if status != http.StatusOK {
			http.Error(w, http.StatusText(status), status)
			return
		}
		verifyURL := appurl.Path(h.ctx.Config.PublicURL, "/api/auth/mfa/email-link/verify?token="+tokenID.String())
		locale := h.preferredMailLocale(r, user.ID)

		// Only the stored challenge can identify a sensitive account action.
		makeMessage := mailables.NewMFAMagicLink
		if shared.AccountDeletionHandle(challenge.NativeReturnPath) != "" {
			makeMessage = mailables.NewDeletionVerification
		} else if handle := shared.NativeAuthHandle(challenge.NativeReturnPath); handle != "" {
			if entry, ok := h.ctx.AuthState.GetNativeAuth(handle); ok {
				switch entry.Start.Purpose {
				case "account_delete":
					makeMessage = mailables.NewDeletionVerification
				case "management":
					makeMessage = mailables.NewManagementVerification
				}
			}
		}
		if err := h.ctx.Mailer.Send(user.Email, makeMessage(verifyURL, locale, challenge.ExpiresAt)); err != nil {
			details := mailer.DescribeError(err)
			shared.LoggerFromContext(r.Context()).Error("Failed to send mfa email link", "error_code", "smtp_send_failed", "error_stage", details.Stage, "error_kind", details.Kind, "error_message", details.Message, "smtp_code", details.SMTPCode, "user_id", user.ID)
			http.Error(w, "Failed to send email sign-in link", http.StatusBadGateway)
			return
		}

		shared.WriteJSON(r.Context(), w, http.StatusOK, map[string]string{"status": "sent"})
	}
}

func (h *handler) handleMFAEmailLinkVerify() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tokenID, err := uuid.Parse(strings.TrimSpace(r.URL.Query().Get("token")))
		if err != nil {
			http.Redirect(w, r, h.loginErrorRedirectURL("mfa_link_invalid"), http.StatusSeeOther)
			return
		}
		if h.ctx.AuthState == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}

		link, challenge, status := h.ctx.AuthState.ConsumeMFAEmailLink(tokenID)
		if status == http.StatusGone {
			http.Redirect(w, r, h.loginErrorRedirectURL("mfa_link_invalid"), http.StatusSeeOther)
			return
		}
		if status != http.StatusOK {
			http.Error(w, http.StatusText(status), status)
			return
		}

		if !h.bindNativeLogin(r, w, challenge.NativeReturnPath, challenge.UserID) {
			return
		}
		if err := h.issueVerifiedLoginSession(r, w, challenge.UserID, challenge.RememberMe, challenge.NativeReturnPath); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to issue login session after mfa email link verification", "error", err, "user_id", challenge.UserID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		h.appendAuthAuditForUserTeams(r, challenge.UserID, "auth.mfa_succeeded", "success", mfaAuditDetails(challenge, "email_link_succeeded"), true)
		h.appendAuthAuditForUserTeams(r, challenge.UserID, "auth.login_succeeded", "success", mfaAuditDetails(challenge, "mfa_succeeded"), true)

		http.Redirect(w, r, h.publicRedirectURL(link.ReturnPath), http.StatusSeeOther)
	}
}
