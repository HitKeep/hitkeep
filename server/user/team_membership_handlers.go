package user

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strings"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/entitlements"
	json "hitkeep/jsonapi"
	serverauth "hitkeep/server/auth"
	"hitkeep/server/shared"
	"hitkeep/webhooks"
)

type addTeamMemberRequest struct {
	Email string `json:"email"`
	Role  string `json:"role"`
}

func (h *handler) handleAddTeamMember() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actorID := shared.GetUserIDFromContext(r)
		if actorID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		teamID, ok := shared.PathUUID(w, r, "id", "Invalid team ID")
		if !ok {
			return
		}

		actorRole, err := h.ctx.Store.GetTenantRole(r.Context(), teamID, actorID)
		if err != nil || !canManageTeam(actorRole) {
			http.Error(w, "Access denied", http.StatusForbidden)
			return
		}

		email, role, ok := parseAddTeamMemberRequest(w, r, actorRole)
		if !ok {
			return
		}

		if err := h.ctx.Store.CheckInviteSSODomain(r.Context(), teamID, email); err != nil {
			if errors.Is(err, database.ErrSSODomainMismatch) {
				writeTeamActionError(r.Context(), w, http.StatusConflict, "sso_domain_mismatch", "Invite a member with a verified SSO email domain")
				return
			}
			http.Error(w, "Could not check the invitation domain", http.StatusInternalServerError)
			return
		}

		limitsBypassed := h.ctx.Limits().BypassesCloudLimits(r.Context(), actorID)

		user, err := h.ctx.Store.GetUserByEmail(r.Context(), email)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to lookup invitee user", "error", err, "team_id", teamID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		var targetUserID uuid.UUID
		wasMember := false
		requiresPasswordSetup := false
		if user != nil {
			targetUserID = user.ID

			isMember, err := h.ctx.Store.IsTenantMember(r.Context(), teamID, targetUserID)
			if err != nil {
				shared.LoggerFromContext(r.Context()).Error("Failed to check team membership", "error", err, "team_id", teamID)
				http.Error(w, "Internal server error", http.StatusInternalServerError)
				return
			}

			if isMember && targetUserID == actorID {
				http.Error(w, "Cannot change your own role", http.StatusConflict)
				return
			}
			wasMember = isMember
		} else {
			requiresPasswordSetup = true
			if h.ctx.Config.CloudHosted && !limitsBypassed {
				if err := h.ctx.Limits().RequireTeamMemberCapacity(r.Context(), teamID); err != nil {
					h.writeCloudTeamMemberPreflightError(r.Context(), w, err, teamID, actorID)
					return
				}
			}

			targetUserID, err = h.createInviteeUser(r.Context(), email)
			if err != nil {
				shared.LoggerFromContext(r.Context()).Error("Failed to create invitee user", "error", err, "team_id", teamID)
				http.Error(w, "Internal server error", http.StatusInternalServerError)
				return
			}
		}

		if h.ctx.Config.CloudHosted && !wasMember {
			err := h.validateHostedCloudInvitee(r.Context(), teamID, targetUserID, email, user != nil && !limitsBypassed)
			if err != nil {
				h.writeCloudTeamMemberPreflightError(r.Context(), w, err, teamID, actorID)
				return
			}
		}

		if wasMember {
			h.updateExistingTeamMember(w, r, teamID, actorID, targetUserID, email, role)
			return
		}

		h.createPendingTeamInvite(w, r, teamID, actorID, targetUserID, email, role, requiresPasswordSetup)
	}
}

func (h *handler) updateExistingTeamMember(w http.ResponseWriter, r *http.Request, teamID, actorID, targetUserID uuid.UUID, email, role string) {
	previous, err := h.ctx.Store.UpdateTeamMemberRole(r.Context(), teamID, actorID, targetUserID, role)
	if err != nil {
		if writeTeamMemberMutationError(w, err) {
			return
		}
		shared.LoggerFromContext(r.Context()).Error("Failed to update team member", "error", err, "team_id", teamID, "target_user_id", targetUserID, "actor_id", actorID)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	details := fmt.Sprintf("Member %s role changed from %s to %s", email, previous, role)
	targetID := targetUserID
	h.appendTeamAudit(r, teamID, actorID, "member.role_updated", details, &targetID)

	shared.WriteJSON(r.Context(), w, http.StatusOK, map[string]any{"status": "ok", "is_invite": false})
}

func (h *handler) createPendingTeamInvite(w http.ResponseWriter, r *http.Request, teamID, actorID, targetUserID uuid.UUID, email, role string, requiresPasswordSetup bool) {
	invite, err := h.ctx.Store.CreateTeamInvite(r.Context(), teamID, email, role, &targetUserID, actorID, requiresPasswordSetup)
	if err != nil {
		if errors.Is(err, database.ErrTeamInviteAlreadyPending) {
			http.Error(w, "Invite already pending", http.StatusConflict)
			return
		}
		shared.LoggerFromContext(r.Context()).Error("Failed to create team invite", "error", err, "team_id", teamID, "target_user_id", targetUserID, "actor_id", actorID)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	details := fmt.Sprintf("Invitation sent to %s with role %s", email, role)
	targetID := targetUserID
	h.appendTeamAudit(r, teamID, actorID, "member.invited", details, &targetID)
	h.sendTeamInviteEmail(r, teamID, actorID, invite)

	shared.WriteJSON(r.Context(), w, http.StatusOK, map[string]any{"status": "ok", "is_invite": true, "invite": invite})
}

func parseAddTeamMemberRequest(w http.ResponseWriter, r *http.Request, actorRole string) (string, string, bool) {
	req, ok := decodeAddTeamMemberRequest(w, r)
	if !ok {
		return "", "", false
	}

	email, ok := normalizeAddTeamMemberEmail(w, req.Email)
	if !ok {
		return "", "", false
	}

	role, ok := normalizeAssignableTeamRole(r.Context(), w, req.Role, actorRole)
	if !ok {
		return "", "", false
	}
	return email, role, true
}

func decodeAddTeamMemberRequest(w http.ResponseWriter, r *http.Request) (addTeamMemberRequest, bool) {
	var req addTeamMemberRequest
	if err := json.UnmarshalReadStrict(http.MaxBytesReader(w, r.Body, 1<<20), &req); err != nil {
		http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
		return addTeamMemberRequest{}, false
	}
	return req, true
}

func normalizeAddTeamMemberEmail(w http.ResponseWriter, value string) (string, bool) {
	email := strings.ToLower(strings.TrimSpace(value))
	parsedEmail, err := mail.ParseAddress(email)
	if err != nil || parsedEmail.Address != email {
		http.Error(w, "Invalid email", http.StatusBadRequest)
		return "", false
	}
	return email, true
}

func normalizeAssignableTeamRole(ctx context.Context, w http.ResponseWriter, value, actorRole string) (string, bool) {
	role := strings.TrimSpace(strings.ToLower(value))
	if role == "" {
		role = database.TenantRoleMember
	}
	if !database.IsValidTenantRole(role) {
		http.Error(w, "Invalid role", http.StatusBadRequest)
		return "", false
	}
	if !database.CanAssignTenantRole(actorRole, role) {
		http.Error(w, "Forbidden role assignment", http.StatusForbidden)
		return "", false
	}
	if role == database.TenantRoleOwner {
		writeTeamActionError(ctx, w, http.StatusConflict, "ownership_transfer_required", "Use the ownership transfer action to assign the owner role")
		return "", false
	}
	return role, true
}

func (h *handler) createInviteeUser(ctx context.Context, email string) (uuid.UUID, error) {
	tempPassword := uuid.New().String()
	hashedPassword, err := serverauth.HashPassword(tempPassword)
	if err != nil {
		return uuid.Nil, fmt.Errorf("hash invitee password: %w", err)
	}
	if h.ctx.Config.CloudHosted {
		return h.ctx.Store.CreatePlaceholderUserWithoutDefaultTenant(ctx, email, hashedPassword)
	}
	return h.ctx.Store.CreatePlaceholderUser(ctx, email, hashedPassword)
}

func (h *handler) validateHostedCloudInvitee(ctx context.Context, teamID, targetUserID uuid.UUID, email string, requireCapacity bool) error {
	if requireCapacity {
		if err := h.ctx.Limits().RequireTeamMemberCapacity(ctx, teamID); err != nil {
			return err
		}
	}
	// Pending invites to other teams reserve membership slots so the invitee
	// cannot be promised more teams than their entitlement allows.
	pendingInvites, err := h.ctx.Store.ListPendingTeamInvitesByEmail(ctx, email)
	if err != nil {
		return fmt.Errorf("load pending cloud invites: %w", err)
	}
	pendingOutsideTeam := 0
	for _, pendingInvite := range pendingInvites {
		if pendingInvite.TeamID != teamID {
			pendingOutsideTeam++
		}
	}
	return h.ctx.Limits().RequireTeamMembershipCapacity(ctx, targetUserID, 1+pendingOutsideTeam)
}

func (h *handler) writeCloudTeamMemberPreflightError(ctx context.Context, w http.ResponseWriter, err error, teamID, actorID uuid.UUID) {
	switch {
	case errors.Is(err, entitlements.ErrTeamMemberLimitReached):
		shared.LoggerFromContext(ctx).Warn("Cloud team member limit reached", "error", err, "team_id", teamID, "actor_id", actorID)
		http.Error(w, "Team member limit reached", http.StatusForbidden)
	case errors.Is(err, entitlements.ErrTeamMembershipLimitReached):
		http.Error(w, "Managed cloud accounts are limited to one team", http.StatusConflict)
	default:
		shared.LoggerFromContext(ctx).Error("Failed to validate hosted cloud team member", "error", err, "team_id", teamID, "actor_id", actorID)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

func (h *handler) handleResendTeamInvite() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actorID := shared.GetUserIDFromContext(r)
		if actorID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		teamID, ok := shared.PathUUID(w, r, "id", "Invalid team ID")
		if !ok {
			return
		}
		inviteID, ok := shared.PathUUID(w, r, "inviteId", "Invalid invite ID")
		if !ok {
			return
		}

		actorRole, err := h.ctx.Store.GetTenantRole(r.Context(), teamID, actorID)
		if err != nil || !canManageTeam(actorRole) {
			http.Error(w, "Access denied", http.StatusForbidden)
			return
		}

		invite, err := h.ctx.Store.ResendTeamInvite(r.Context(), teamID, inviteID)
		if err != nil {
			switch {
			case errors.Is(err, database.ErrTeamInviteNotFound):
				http.Error(w, "Invite not found", http.StatusNotFound)
				return
			default:
				shared.LoggerFromContext(r.Context()).Error("Failed to resend team invite", "error", err, "team_id", teamID, "invite_id", inviteID, "actor_id", actorID)
				http.Error(w, "Internal server error", http.StatusInternalServerError)
				return
			}
		}

		h.sendTeamInviteEmail(r, teamID, actorID, invite)
		h.appendTeamAudit(r, teamID, actorID, "member.invite_resent", fmt.Sprintf("Invitation resent to %s", invite.Email), invite.InvitedUserID)

		shared.WriteJSON(r.Context(), w, http.StatusOK, map[string]any{"status": "ok", "invite": invite})
	}
}

func (h *handler) handleRevokeTeamInvite() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actorID := shared.GetUserIDFromContext(r)
		if actorID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		teamID, ok := shared.PathUUID(w, r, "id", "Invalid team ID")
		if !ok {
			return
		}
		inviteID, ok := shared.PathUUID(w, r, "inviteId", "Invalid invite ID")
		if !ok {
			return
		}

		actorRole, err := h.ctx.Store.GetTenantRole(r.Context(), teamID, actorID)
		if err != nil || !canManageTeam(actorRole) {
			http.Error(w, "Access denied", http.StatusForbidden)
			return
		}

		invite, err := h.ctx.Store.GetTeamInvite(r.Context(), teamID, inviteID)
		if err != nil {
			switch {
			case errors.Is(err, database.ErrTeamInviteNotFound):
				http.Error(w, "Invite not found", http.StatusNotFound)
				return
			default:
				shared.LoggerFromContext(r.Context()).Error("Failed to load team invite", "error", err, "team_id", teamID, "invite_id", inviteID, "actor_id", actorID)
				http.Error(w, "Internal server error", http.StatusInternalServerError)
				return
			}
		}

		if err := h.ctx.Store.RevokeTeamInvite(r.Context(), teamID, inviteID); err != nil {
			switch {
			case errors.Is(err, database.ErrTeamInviteNotFound):
				http.Error(w, "Invite not found", http.StatusNotFound)
				return
			default:
				shared.LoggerFromContext(r.Context()).Error("Failed to revoke team invite", "error", err, "team_id", teamID, "invite_id", inviteID, "actor_id", actorID)
				http.Error(w, "Internal server error", http.StatusInternalServerError)
				return
			}
		}

		h.appendTeamAudit(r, teamID, actorID, "member.invite_revoked", fmt.Sprintf("Invitation revoked for %s", invite.Email), invite.InvitedUserID)

		shared.WriteJSON(r.Context(), w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func (h *handler) handleUpdateTeam() http.HandlerFunc {
	type request struct {
		Name    string `json:"name"`
		LogoURL string `json:"logo_url"`
	}

	return func(w http.ResponseWriter, r *http.Request) {
		actorID := shared.GetUserIDFromContext(r)
		if actorID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		teamID, ok := shared.PathUUID(w, r, "id", "Invalid team ID")
		if !ok {
			return
		}

		actorRole, err := h.ctx.Store.GetTenantRole(r.Context(), teamID, actorID)
		if err != nil || !canManageTeam(actorRole) {
			http.Error(w, "Access denied", http.StatusForbidden)
			return
		}

		var req request
		if err := json.UnmarshalReadStrict(http.MaxBytesReader(w, r.Body, 1<<20), &req); err != nil {
			http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
			return
		}

		name := strings.TrimSpace(req.Name)
		if name == "" {
			http.Error(w, "Team name is required", http.StatusBadRequest)
			return
		}
		if len(name) > 120 {
			http.Error(w, "Team name must be 120 characters or fewer", http.StatusBadRequest)
			return
		}

		logoURL := strings.TrimSpace(req.LogoURL)
		if !h.validateTeamLogo(w, r, actorID, teamID, logoURL) {
			return
		}

		before, err := h.ctx.Store.GetTenant(r.Context(), teamID)
		if err != nil || before == nil {
			http.Error(w, "Failed to load team", http.StatusInternalServerError)
			return
		}
		if err := h.ctx.Store.UpdateTenant(r.Context(), teamID, name, logoURL); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to update team", "error", err, "team_id", teamID, "actor_id", actorID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		h.appendTeamAudit(r, teamID, actorID, "team.updated", fmt.Sprintf("Team settings updated (name=%q)", name), nil)
		team := webhooks.TeamSnapshot(*before)
		team.Name, team.LogoURL = name, logoURL
		h.ctx.EmitWebhookEvent(r.Context(), webhooks.Event{Type: webhooks.EventTeamUpdated,
			Data: webhooks.TeamData{Team: team, Actor: webhooks.Actor(actorID),
				Changes: &webhooks.TeamChanges{Name: webhooks.Changed(before.Name, name), LogoURL: webhooks.Changed(before.LogoURL, logoURL)}},
		})

		shared.WriteJSON(r.Context(), w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func (h *handler) handleTransferTeamOwnership() http.HandlerFunc {
	type request struct {
		TargetUserID string `json:"target_user_id"`
	}

	return func(w http.ResponseWriter, r *http.Request) {
		actorID := shared.GetUserIDFromContext(r)
		if actorID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		teamID, ok := shared.PathUUID(w, r, "id", "Invalid team ID")
		if !ok {
			return
		}

		var req request
		if err := json.UnmarshalReadStrict(http.MaxBytesReader(w, r.Body, 1<<20), &req); err != nil {
			http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
			return
		}

		targetUserID, err := uuid.Parse(strings.TrimSpace(req.TargetUserID))
		if err != nil {
			http.Error(w, "Invalid target user ID", http.StatusBadRequest)
			return
		}

		if err := h.ctx.Store.TransferTeamOwnership(r.Context(), teamID, actorID, targetUserID); err != nil {
			switch {
			case errors.Is(err, database.ErrTenantMembershipRequired), errors.Is(err, database.ErrTeamTransferRequiresOwner):
				writeTeamActionError(r.Context(), w, http.StatusForbidden, "ownership_transfer_forbidden", "Only team owners can transfer ownership")
				return
			case errors.Is(err, database.ErrTeamTransferTargetNotMember):
				writeTeamActionError(r.Context(), w, http.StatusBadRequest, "ownership_transfer_target_invalid", "The selected user must already be a team member")
				return
			case errors.Is(err, database.ErrTeamTransferSelf):
				writeTeamActionError(r.Context(), w, http.StatusConflict, "ownership_transfer_self", "Ownership transfer requires a different team member")
				return
			case errors.Is(err, database.ErrTeamTransferTargetAlreadyOwner):
				writeTeamActionError(r.Context(), w, http.StatusConflict, "ownership_transfer_already_owner", "The selected member is already an owner")
				return
			default:
				shared.LoggerFromContext(r.Context()).Error("Failed to transfer team ownership", "error", err, "team_id", teamID, "actor_id", actorID, "target_user_id", targetUserID)
				http.Error(w, "Internal server error", http.StatusInternalServerError)
				return
			}
		}

		h.appendTeamAudit(r, teamID, actorID, "ownership.transferred", fmt.Sprintf("Ownership transferred to %s", targetUserID), &targetUserID)

		shared.WriteJSON(r.Context(), w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func (h *handler) handleArchiveTeam() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actorID := shared.GetUserIDFromContext(r)
		if actorID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		teamID, ok := shared.PathUUID(w, r, "id", "Invalid team ID")
		if !ok {
			return
		}

		if h.ctx.Config.CloudHosted {
			writeTeamActionError(r.Context(), w, http.StatusForbidden, "team_archive_cloud_forbidden", "Managed cloud teams cannot be archived")
			return
		}

		team, err := h.ctx.Store.GetTenant(r.Context(), teamID)
		if err != nil {
			http.Error(w, "Failed to load team", http.StatusInternalServerError)
			return
		}
		if err := h.ctx.Store.ArchiveTenant(r.Context(), teamID, actorID); err != nil {
			switch {
			case errors.Is(err, database.ErrTenantMembershipRequired), errors.Is(err, database.ErrTeamArchiveRequiresOwner):
				writeTeamActionError(r.Context(), w, http.StatusForbidden, "team_archive_forbidden", "Only team owners can archive this team")
				return
			case errors.Is(err, database.ErrTeamArchiveDefaultTenant):
				writeTeamActionError(r.Context(), w, http.StatusBadRequest, "team_archive_default_forbidden", "The default team cannot be archived")
				return
			case errors.Is(err, database.ErrTeamArchiveHasSites):
				writeTeamActionError(r.Context(), w, http.StatusBadRequest, "team_archive_has_sites", "Transfer or delete all sites before archiving this team")
				return
			default:
				shared.LoggerFromContext(r.Context()).Error("Failed to archive team", "error", err, "team_id", teamID, "actor_id", actorID)
				http.Error(w, "Internal server error", http.StatusInternalServerError)
				return
			}
		}

		h.appendTeamAudit(r, teamID, actorID, "team.archived", fmt.Sprintf("Team %s archived", teamID), nil)
		if team != nil {
			h.ctx.EmitWebhookEvent(r.Context(), webhooks.Event{Type: webhooks.EventTeamArchived,
				Data: webhooks.TeamData{Team: webhooks.TeamSnapshot(*team), Actor: webhooks.Actor(actorID)},
			})
		}

		teams, activeTeamID, teamsErr := h.ctx.Store.ListUserTeams(r.Context(), actorID)
		if teamsErr != nil {
			shared.LoggerFromContext(r.Context()).Warn("Failed to load team list after archiving team", "error", teamsErr, "user_id", actorID, "team_id", teamID)
			teams = nil
			activeTeamID, _ = h.ctx.Store.GetActiveTenantID(r.Context(), actorID)
		}

		shared.WriteJSON(r.Context(), w, http.StatusOK, map[string]any{
			"status":          "ok",
			"active_team_id":  activeTeamID,
			"recent_team_ids": orderedRecentTeamIDs(teams, activeTeamID),
		})
	}
}

func writeTeamMemberMutationError(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, database.ErrTenantMembershipRequired), errors.Is(err, database.ErrTeamMemberForbidden):
		http.Error(w, "Access denied", http.StatusForbidden)
	case errors.Is(err, database.ErrTeamMemberNotFound):
		http.Error(w, "Team member not found", http.StatusNotFound)
	case errors.Is(err, database.ErrTeamLastOwner):
		http.Error(w, "Team must retain at least one owner", http.StatusBadRequest)
	default:
		return false
	}
	return true
}

func (h *handler) handleRemoveTeamMember() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actorID := shared.GetUserIDFromContext(r)
		if actorID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		teamID, ok := shared.PathUUID(w, r, "id", "Invalid team ID")
		if !ok {
			return
		}
		targetUserID, ok := shared.PathUUID(w, r, "userId", "Invalid user ID")
		if !ok {
			return
		}

		if err := h.ctx.Store.RemoveTeamMemberAs(r.Context(), teamID, actorID, targetUserID); err != nil {
			if writeTeamMemberMutationError(w, err) {
				return
			}
			shared.LoggerFromContext(r.Context()).Error("Failed to remove team member", "error", err, "team_id", teamID, "target_user_id", targetUserID, "actor_id", actorID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		removedUserID := targetUserID
		h.appendTeamAudit(r, teamID, actorID, "member.removed", fmt.Sprintf("Member %s removed", targetUserID), &removedUserID)

		shared.WriteJSON(r.Context(), w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func (h *handler) handleLeaveTeam() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID := shared.GetUserIDFromContext(r)
		if userID == uuid.Nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		teamID, ok := shared.PathUUID(w, r, "id", "Invalid team ID")
		if !ok {
			return
		}

		nextActiveTeamID, err := h.ctx.Store.LeaveTeam(r.Context(), teamID, userID)
		if err != nil {
			switch {
			case errors.Is(err, database.ErrTenantMembershipRequired):
				writeTeamActionError(r.Context(), w, http.StatusForbidden, "team_membership_required", "Access denied")
				return
			case errors.Is(err, database.ErrTeamLastOwner):
				writeTeamActionError(r.Context(), w, http.StatusBadRequest, "team_last_owner", "Cannot leave as the last owner")
				return
			case errors.Is(err, database.ErrUserOnlyTeam):
				writeTeamActionError(r.Context(), w, http.StatusBadRequest, "user_only_team", "Cannot leave your only team")
				return
			default:
				shared.LoggerFromContext(r.Context()).Error("Failed to leave team", "error", err, "user_id", userID, "team_id", teamID)
				http.Error(w, "Internal server error", http.StatusInternalServerError)
				return
			}
		}

		leftUserID := userID
		h.appendTeamAudit(r, teamID, userID, "member.left", fmt.Sprintf("Member %s left the team", userID), &leftUserID)

		teams, activeTeamID, teamsErr := h.ctx.Store.ListUserTeams(r.Context(), userID)
		if teamsErr != nil {
			shared.LoggerFromContext(r.Context()).Warn("Failed to load team list after leaving team", "error", teamsErr, "user_id", userID, "team_id", teamID)
			teams = nil
			activeTeamID = nextActiveTeamID
		}

		shared.WriteJSON(r.Context(), w, http.StatusOK, map[string]any{
			"status":          "ok",
			"active_team_id":  activeTeamID,
			"recent_team_ids": orderedRecentTeamIDs(teams, activeTeamID),
		})
	}
}

func orderedRecentTeamIDs(teams []api.Team, activeTeamID uuid.UUID) []uuid.UUID {
	recent := make([]uuid.UUID, 0, len(teams))
	if activeTeamID != uuid.Nil {
		recent = append(recent, activeTeamID)
	}
	for _, team := range teams {
		if team.ID == uuid.Nil || team.ID == activeTeamID {
			continue
		}
		recent = append(recent, team.ID)
	}
	return recent
}
