package user

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"slices"

	"github.com/google/uuid"

	"hitkeep/auth"
	"hitkeep/database"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
)

// The DNS value is public, stable for the team and unusable as a credential.
func (h *handler) ssoVerificationTXT(teamID uuid.UUID) string {
	mac := hmac.New(sha256.New, []byte(h.ctx.Config.JWTSecret))
	mac.Write([]byte("hitkeep-sso-domain:" + teamID.String()))
	return "hitkeep-sso=" + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

type lookupSSOTXT func(context.Context, string) ([]string, error)

func (h *handler) handleTeamSSOEnforcement(lookup lookupSSOTXT) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		teamID, ok := shared.PathUUID(w, r, "id", "Invalid team ID")
		if !ok || !shared.CheckAgentTeam(w, r, teamID) {
			return
		}
		actorID := shared.GetUserIDFromContext(r)
		var req struct {
			Required *bool `json:"required"`
		}
		if err := json.UnmarshalReadStrict(http.MaxBytesReader(w, r.Body, 1024), &req); err != nil || req.Required == nil {
			writeTeamActionError(r.Context(), w, http.StatusBadRequest, "invalid_request", "Choose whether to require SSO")
			return
		}

		// Instance owners may only turn enforcement off. This recovery path
		// works without a team role, an available IdP or a live plan entitlement.
		session, _ := r.Context().Value(shared.AuthSessionKey).(shared.AuthSessionContext)
		if *req.Required && !h.validateSSOEnforcement(w, r, teamID, actorID, session.SSO, lookup) {
			return
		}
		changed, err := h.ctx.Store.SetSSOEnforcement(r.Context(), teamID, actorID, session.SSO, *req.Required)
		switch {
		case errors.Is(err, database.ErrTenantMembershipRequired):
			http.Error(w, "Access denied", http.StatusForbidden)
			return
		case errors.Is(err, database.ErrSSODomainMismatch):
			writeTeamActionError(r.Context(), w, http.StatusConflict, "sso_domain_mismatch", "Check the email domains of team members and pending invitations")
			return
		case errors.Is(err, database.ErrSSORequired), errors.Is(err, database.ErrTeamSSONotFound):
			writeTeamActionError(r.Context(), w, http.StatusConflict, "sso_sign_in_required", "Sign in with this team's SSO provider first")
			return
		case err != nil:
			shared.LoggerFromContext(r.Context()).Error("Could not update team SSO policy", "team_id", teamID, "error", err)
			http.Error(w, "Could not update SSO policy", http.StatusInternalServerError)
			return
		}
		if changed {
			if *req.Required {
				h.appendTeamSSOAudit(r, teamID, actorID, "sso.enforcement_enabled", "success", "SSO required after a seven-day grace period")
			} else {
				h.appendTeamSSOAudit(r, teamID, actorID, "sso.enforcement_disabled", "success", "SSO made optional")
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *handler) validateSSOEnforcement(w http.ResponseWriter, r *http.Request, teamID, actorID uuid.UUID, proof *auth.SSOProof, lookup lookupSSOTXT) bool {
	role, err := h.ctx.Store.GetTenantRole(r.Context(), teamID, actorID)
	if err != nil || !auth.TeamRoleHasCapability(role, auth.CapTeamManageSettings) {
		http.Error(w, "Access denied", http.StatusForbidden)
		return false
	}
	if _, _, ok := h.resolveTeamSSOAccess(w, r); !ok {
		return false
	}
	config, err := h.ctx.Store.GetTeamSSOConfig(r.Context(), teamID)
	if err != nil {
		http.Error(w, "Could not load SSO configuration", http.StatusInternalServerError)
		return false
	}
	if config == nil || !config.Enabled || len(config.AllowedDomains) == 0 {
		writeTeamActionError(r.Context(), w, http.StatusConflict, "not_configured", "Enable an SSO provider first")
		return false
	}
	if proof == nil || proof.TeamID != teamID || proof.ConfigVersion != config.UpdatedAt.UnixMicro() {
		writeTeamActionError(r.Context(), w, http.StatusConflict, "sso_sign_in_required", "Sign in with this team's SSO provider first")
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), teamSSODiscoveryTimeout)
	defer cancel()
	if _, err := h.ssoClient().Discover(ctx, config.IssuerURL); err != nil {
		writeTeamActionError(r.Context(), w, http.StatusBadGateway, "discovery_failed", "HitKeep could not reach the configured OIDC issuer")
		return false
	}
	expected := h.ssoVerificationTXT(teamID)
	for _, domain := range config.AllowedDomains {
		// An absolute DNS name prevents search-suffix expansion from
		// authenticating a different domain on self-hosted networks.
		values, err := lookup(ctx, "_hitkeep-sso."+domain+".")
		if err != nil || !slices.Contains(values, expected) {
			writeTeamActionError(r.Context(), w, http.StatusConflict, "sso_dns_unverified", "Verify each email domain with its DNS TXT record")
			return false
		}
	}
	return true
}
