package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/appurl"
	authcore "hitkeep/auth"
	"hitkeep/database"
	"hitkeep/entitlements"
	json "hitkeep/jsonapi"
	"hitkeep/mailables"
	"hitkeep/mailer"
	"hitkeep/server/shared"
	"hitkeep/webhooks"
)

func (h *handler) handleForgotPassword() http.HandlerFunc {
	type request struct {
		ReturnURL string `json:"return_url,omitempty"`
		Email     string `json:"email"`
		Plan      string `json:"plan"`
		Billing   string `json:"billing"`
	}

	return func(w http.ResponseWriter, r *http.Request) {
		var req request
		if err := json.UnmarshalRead(r.Body, &req); err != nil {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}

		user, err := h.ctx.Store.GetUserByEmail(r.Context(), req.Email)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Database error checking user", "error", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		if user == nil {
			w.WriteHeader(http.StatusOK)
			if err := json.MarshalWrite(w, map[string]string{"message": "If an account exists, a reset link has been sent."}); err != nil {
				shared.LoggerFromContext(r.Context()).Error("Failed to encode response", "error", err)
			}
			return
		}

		token, err := h.ctx.Store.CreatePasswordResetToken(r.Context(), user.Email)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to create reset token", "error", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		h.ctx.AuthState.SaveNativeEmailReturn(token, req.ReturnURL)
		resetLink := appurl.Path(h.ctx.Config.PublicURL, "/reset-password?token="+token)
		if h.ctx.Config.CloudHosted && h.ctx.Config.CloudSignupEnabled {
			plan := normalizeSocialPlan(req.Plan)
			if plan == "pro" || plan == "business" {
				billing := normalizeSocialBilling(req.Billing)
				if billing == "" {
					billing = "monthly"
				}
				resetLink += "&plan=" + url.QueryEscape(plan) + "&billing=" + url.QueryEscape(billing)
			}
		}
		if nativeReturn := h.ctx.AuthState.NativeEmailReturn(token); nativeReturn != "" {
			resetLink += "&returnUrl=" + url.QueryEscape(nativeReturn)
		}
		locale := h.preferredMailLocale(r, user.ID)

		if h.ctx.Mailer == nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to send password reset email", "error_code", "mailer_unavailable")
		} else {
			err = h.ctx.Mailer.Send(user.Email, mailables.NewPasswordReset(resetLink, locale))
			if err != nil {
				details := mailer.DescribeError(err)
				shared.LoggerFromContext(r.Context()).Error("Failed to send password reset email", "error_code", "smtp_send_failed", "error_stage", details.Stage, "error_kind", details.Kind, "error_message", details.Message, "smtp_code", details.SMTPCode)
			} else {
				shared.LoggerFromContext(r.Context()).Info("Password reset requested", "user_id", user.ID)
			}
		}

		w.WriteHeader(http.StatusOK)
		if err := json.MarshalWrite(w, map[string]string{"message": "If an account exists, a reset link has been sent."}); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to encode response", "error", err)
		}
	}
}

func (h *handler) handleResetPassword() http.HandlerFunc {
	type request struct {
		Token string `json:"token"`
		//nolint:gosec // request payload intentionally accepts plaintext password input.
		Password string `json:"password"`
	}

	return func(w http.ResponseWriter, r *http.Request) {
		var req request
		if err := json.UnmarshalRead(r.Body, &req); err != nil {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}

		if req.Token == "" || len(req.Password) < 8 {
			http.Error(w, "Invalid token or password too short", http.StatusBadRequest)
			return
		}

		hashedPassword, err := HashPassword(req.Password)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to hash password", "error", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		resetEmail, _ := h.ctx.Store.ResolvePasswordResetEmail(r.Context(), req.Token)
		resetUser, _ := h.ctx.Store.GetUserByEmail(r.Context(), resetEmail)
		err = h.ctx.Store.CompletePasswordReset(r.Context(), req.Token, hashedPassword)
		if err != nil {
			if errors.Is(err, database.ErrPasswordResetInvalid) || errors.Is(err, database.ErrPasswordResetExpired) {
				http.Error(w, "Invalid or expired link", http.StatusBadRequest)
				return
			}

			shared.LoggerFromContext(r.Context()).Error("Failed to complete password reset", "error", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		if resetUser != nil {
			h.ctx.AuthState.InvalidateNativeAuth(resetUser.ID)
		}
		shared.LoggerFromContext(r.Context()).Info("Password reset successful")

		w.WriteHeader(http.StatusOK)
		err = json.MarshalWrite(w, map[string]string{"status": "ok", "message": "Password updated successfully"})
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to complete password reset", "error", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
	}
}
func (h *handler) handleAcceptInvite() http.HandlerFunc {
	type request struct {
		ReturnURL string `json:"return_url,omitempty"`
		Token     string `json:"token"`
		//nolint:gosec // request payload intentionally accepts plaintext password input.
		Password string `json:"password"`
	}

	return func(w http.ResponseWriter, r *http.Request) {
		var req request
		if err := json.UnmarshalRead(r.Body, &req); err != nil {
			writeInviteRejection(r.Context(), w, http.StatusBadRequest, "invite_invalid_request", "Invalid request body")
			return
		}

		if strings.TrimSpace(req.Token) == "" {
			h.writeInviteAcceptanceError(r.Context(), w, database.ErrPasswordResetInvalid, uuid.Nil)
			return
		}

		email, err := h.ctx.Store.ResolvePasswordResetEmail(r.Context(), req.Token)
		if err != nil {
			if errors.Is(err, database.ErrPasswordResetInvalid) || errors.Is(err, database.ErrPasswordResetExpired) {
				h.writeInviteAcceptanceError(r.Context(), w, err, uuid.Nil)
				return
			}
			shared.LoggerFromContext(r.Context()).Error("Failed to resolve invite token", "error", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		user, err := h.ctx.Store.GetUserByEmail(r.Context(), email)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to load invited user", "error", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if user == nil {
			h.writeInviteAcceptanceError(r.Context(), w, database.ErrTeamInviteNotFound, uuid.Nil)
			return
		}

		pendingInvites, err := h.ctx.Store.ListPendingTeamInvitesByEmail(r.Context(), email)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to list pending invites", "error", err, "user_id", user.ID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if len(pendingInvites) == 0 {
			h.writeInviteAcceptanceError(r.Context(), w, database.ErrTeamInviteNotFound, uuid.Nil)
			return
		}

		authenticatedUserID := h.userIDFromLogoutRequest(r)
		if authenticatedUserID != uuid.Nil {
			authenticatedUser, err := h.ctx.Store.GetUserByID(r.Context(), authenticatedUserID)
			if err != nil {
				shared.LoggerFromContext(r.Context()).Error("Failed to load authenticated invite user", "error", err, "user_id", authenticatedUserID)
				http.Error(w, "Internal server error", http.StatusInternalServerError)
				return
			}
			if authenticatedUser == nil {
				h.writeInviteAcceptanceError(r.Context(), w, database.ErrTeamInviteLoginRequired, authenticatedUserID)
				return
			}
			if !strings.EqualFold(authenticatedUser.Email, email) {
				h.writeInviteAcceptanceError(r.Context(), w, database.ErrTeamInviteEmailMismatch, authenticatedUserID)
				return
			}

			if err := h.validateCloudInviteAcceptance(r.Context(), email, authenticatedUser.ID, pendingInvites); err != nil {
				h.writeInviteAcceptanceError(r.Context(), w, err, authenticatedUser.ID)
				return
			}

			acceptedEmail, acceptedInvites, err := h.ctx.Store.AcceptInviteForAuthenticatedUser(r.Context(), req.Token, authenticatedUser.ID)
			if err != nil {
				h.writeInviteAcceptanceError(r.Context(), w, err, authenticatedUser.ID)
				return
			}
			if !h.bindNativeLogin(r, w, req.ReturnURL, authenticatedUser.ID) {
				return
			}
			h.appendInviteAcceptedAuditEvents(r, authenticatedUser.ID, acceptedEmail, acceptedInvites)

			shared.LoggerFromContext(r.Context()).Info("Invite accepted by existing user", "user_id", authenticatedUser.ID)
			shared.WriteJSON(r.Context(), w, http.StatusOK, loginResponse{Status: "ok"})
			return
		}

		requiresPasswordSetup := false
		for _, invite := range pendingInvites {
			if invite.RequiresPasswordSetup {
				requiresPasswordSetup = true
				break
			}
		}
		if !requiresPasswordSetup {
			h.writeInviteAcceptanceError(r.Context(), w, database.ErrTeamInviteLoginRequired, user.ID)
			return
		}

		if len(req.Password) < 8 {
			writeInviteRejection(r.Context(), w, http.StatusBadRequest, "invite_invalid_request", "Invalid token or password too short")
			return
		}

		if err := h.validateCloudInviteAcceptance(r.Context(), email, user.ID, pendingInvites); err != nil {
			h.writeInviteAcceptanceError(r.Context(), w, err, user.ID)
			return
		}

		hashedPassword, err := HashPassword(req.Password)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to hash password", "error", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		acceptedEmail, userID, acceptedInvites, err := h.ctx.Store.AcceptInviteWithPassword(r.Context(), req.Token, hashedPassword)
		if err != nil {
			h.writeInviteAcceptanceError(r.Context(), w, err, user.ID)
			return
		}
		h.appendInviteAcceptedAuditEvents(r, userID, acceptedEmail, acceptedInvites)

		if !h.bindNativeLogin(r, w, req.ReturnURL, userID) {
			return
		}
		if _, _, err := h.ctx.IssueLoginSession(r, w, userID, shared.LoginSessionOptions{}); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to issue invite acceptance session", "error", err, "user_id", userID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		h.appendAuthAuditForUserTeams(r, userID, "auth.login_succeeded", "success", "Login succeeded after accepting an invitation", true)

		shared.LoggerFromContext(r.Context()).Info("Invite accepted", "user_id", userID)

		shared.WriteJSON(r.Context(), w, http.StatusOK, loginResponse{Status: "ok"})
	}
}

func (h *handler) validateCloudInviteAcceptance(ctx context.Context, email string, userID uuid.UUID, pendingInvites []api.TeamInvite) error {
	if !h.ctx.Config.CloudHosted {
		return nil
	}

	targetTeams := make(map[uuid.UUID]struct{})
	for _, invite := range pendingInvites {
		isMember, err := h.ctx.Store.IsTenantMember(ctx, invite.TeamID, userID)
		if err != nil {
			return fmt.Errorf("check cloud invite membership for team %s: %w", invite.TeamID, err)
		}
		if !isMember {
			targetTeams[invite.TeamID] = struct{}{}
		}
	}

	if len(targetTeams) == 0 {
		return nil
	}
	return h.ctx.Limits().RequireTeamMembershipCapacity(ctx, userID, len(targetTeams))
}

func writeInviteRejection(ctx context.Context, w http.ResponseWriter, status int, code, message string) {
	shared.WriteJSON(ctx, w, status, map[string]string{"code": code, "message": message})
}

func (h *handler) writeInviteAcceptanceError(ctx context.Context, w http.ResponseWriter, err error, userID uuid.UUID) {
	switch {
	case errors.Is(err, database.ErrPasswordResetInvalid), errors.Is(err, database.ErrPasswordResetExpired), errors.Is(err, database.ErrTeamInviteNotFound):
		writeInviteRejection(ctx, w, http.StatusBadRequest, "invite_invalid_or_expired", "Invalid or expired link")
	case errors.Is(err, database.ErrTeamInviteLoginRequired):
		writeInviteRejection(ctx, w, http.StatusUnauthorized, "invite_login_required", "Sign in to accept this invitation")
	case errors.Is(err, database.ErrTeamInviteEmailMismatch):
		writeInviteRejection(ctx, w, http.StatusForbidden, "invite_email_mismatch", "Invite does not match signed-in user")
	case errors.Is(err, entitlements.ErrTeamMembershipLimitReached):
		writeInviteRejection(ctx, w, http.StatusForbidden, "team_membership_limit", "The account has reached its team membership limit")
	default:
		shared.LoggerFromContext(ctx).Error("Failed to accept invite", "error", err, "user_id", userID)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

func (h *handler) appendInviteAcceptedAuditEvents(r *http.Request, userID uuid.UUID, email string, acceptedInvites []api.TeamInvite) {
	for _, invite := range acceptedInvites {
		h.ctx.AppendAuditEvent(r.Context(), r, shared.AuditEvent{
			ActorID:      userID,
			TeamID:       invite.TeamID,
			TargetUserID: userID,
			Action:       "member.invite_accepted",
			TargetType:   "user",
			TargetID:     userID.String(),
			TargetLabel:  email,
			Outcome:      "success",
			Details:      fmt.Sprintf("Invitation accepted by %s", email),
		})
		h.ctx.AppendAuditEvent(r.Context(), r, shared.AuditEvent{
			ActorID:      userID,
			TeamID:       invite.TeamID,
			TargetUserID: userID,
			Action:       "member.added",
			TargetType:   "user",
			TargetID:     userID.String(),
			TargetLabel:  email,
			Outcome:      "success",
			Details:      fmt.Sprintf("Member %s added after accepting an invitation", email),
		})
		h.ctx.EmitWebhookEvent(r.Context(), webhooks.Event{
			Type: webhooks.EventTeamMemberAdded,
			Data: webhooks.MembershipData{
				Team: webhooks.Reference{ID: invite.TeamID}, Member: webhooks.Reference{ID: userID},
				Cause: "invite_accepted", Actor: webhooks.Actor(userID),
			},
		})
	}
}

func (h *handler) handleChangePassword() http.HandlerFunc {
	type request struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}

	return func(w http.ResponseWriter, r *http.Request) {
		userID := shared.GetUserIDFromContext(r)
		if h.ctx.Store == nil {
			http.Error(w, "Service unavailable", http.StatusServiceUnavailable)
			return
		}

		var req request
		if err := json.UnmarshalRead(r.Body, &req); err != nil {
			http.Error(w, "Invalid request", http.StatusBadRequest)
			return
		}

		if len(req.NewPassword) < 8 {
			http.Error(w, "New password must be at least 8 characters", http.StatusBadRequest)
			return
		}

		user, err := h.ctx.Store.GetUserByID(r.Context(), userID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to fetch user", "error", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if user == nil {
			http.Error(w, "User not found", http.StatusNotFound)
			return
		}

		match, err := verifyPassword(req.CurrentPassword, user.Password)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Error verifying password", "error", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if !match {
			http.Error(w, "Current password is incorrect", http.StatusForbidden)
			return
		}

		newHash, err := HashPassword(req.NewPassword)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to hash new password", "error", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		if err := h.ctx.Store.UpdatePasswordByID(r.Context(), userID.String(), newHash); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to update password", "error", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		h.ctx.AuthState.InvalidateNativeAuth(userID)
		shared.LoggerFromContext(r.Context()).Info("User changed password", "user_id", userID)
		w.WriteHeader(http.StatusOK)
		_ = json.MarshalWrite(w, map[string]string{"status": "ok"})
	}
}

func (h *handler) userIDFromLogoutRequest(r *http.Request) uuid.UUID {
	userID := shared.GetUserIDFromContext(r)
	if userID != uuid.Nil {
		return userID
	}
	if h.ctx == nil || h.ctx.Store == nil || h.ctx.Config == nil {
		return uuid.Nil
	}

	if cookie, err := r.Cookie(authcore.CookieName); err == nil && strings.TrimSpace(cookie.Value) != "" {
		if claims, err := authcore.ValidateTokenClaims(cookie.Value, h.ctx.Config.JWTSecret, h.ctx.Config.PublicURL); err == nil && claims != nil {
			return claims.UserID
		}
	}
	if cookie, err := r.Cookie(authcore.RememberMeCookieName); err == nil && strings.TrimSpace(cookie.Value) != "" {
		if rememberedUserID, err := h.ctx.Store.ValidateRememberMeToken(r.Context(), cookie.Value); err == nil {
			return rememberedUserID
		}
	}
	return uuid.Nil
}

func (h *handler) handleLogout() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		isSecure := authcore.CookieSecure(h.ctx.Config.PublicURL)
		userID := h.userIDFromLogoutRequest(r)

		if cookie, err := r.Cookie(authcore.RememberMeCookieName); err == nil {
			if err := h.ctx.Store.DeleteRememberMeToken(r.Context(), cookie.Value); err != nil {
				shared.LoggerFromContext(r.Context()).Error("Failed to delete remember me token", "error", err)
			}
		}

		h.ctx.AuthState.InvalidateNativeAuth(userID)
		authcore.ClearCookies(w, isSecure)
		if userID != uuid.Nil {
			h.appendAuthAuditForUserTeams(r, userID, "auth.logout", "success", "User logged out", true)
		}
		w.WriteHeader(http.StatusOK)
		_ = json.MarshalWrite(w, map[string]string{"status": "ok"})
	}
}
