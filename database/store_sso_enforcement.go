package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"hitkeep/auth"
)

var (
	ErrSSOEnforced       = errors.New("turn off SSO enforcement before changing the provider or email")
	ErrSSODomainMismatch = errors.New("member or invitation is outside the configured SSO domains")
	ErrSSORequired       = errors.New("sign in through the team SSO provider")
)

const teamSSOGracePeriod = 7 * 24 * time.Hour

func (s *Store) checkSSOConfigMutable(ctx context.Context, teamID uuid.UUID) error {
	var locked bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM team_sso_configs WHERE tenant_id = ? AND required_from IS NOT NULL
	)`, teamID).Scan(&locked)
	if err != nil {
		return err
	}
	if locked {
		return ErrSSOEnforced
	}
	return nil
}

// SetSSOEnforcement keeps provider edits, domain coverage and the grace period
// ordered. Retrying an enable must never postpone the existing deadline.
func (s *Store) SetSSOEnforcement(ctx context.Context, teamID, actorID uuid.UUID, proof *auth.SSOProof, required bool) (bool, error) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	role, err := s.GetTenantRole(ctx, teamID, actorID)
	if err != nil || !auth.TeamRoleHasCapability(role, auth.CapTeamManageSettings) {
		if required {
			return false, ErrTenantMembershipRequired
		}
		instance, err := s.GetInstanceRole(ctx, actorID)
		if err != nil || instance != auth.InstanceOwner {
			return false, ErrTenantMembershipRequired
		}
	}

	if !required {
		result, err := s.db.ExecContext(ctx, `UPDATE team_sso_configs SET required_from = NULL
			WHERE tenant_id = ? AND required_from IS NOT NULL`, teamID)
		return ssoPolicyChanged(result, err)
	}
	config, err := s.GetTeamSSOConfig(ctx, teamID)
	if err != nil {
		return false, err
	}
	if config == nil || !config.Enabled || len(config.AllowedDomains) == 0 {
		return false, ErrTeamSSONotFound
	}
	if proof == nil || proof.TeamID != teamID || proof.ConfigVersion != config.UpdatedAt.UnixMicro() {
		return false, ErrSSORequired
	}
	var verified, mismatch bool
	err = s.db.QueryRowContext(ctx, `
		WITH covered AS (
			SELECT tm.user_id, d.domain, si.user_id IS NOT NULL AS linked, COALESCE(ir.role, '') AS instance_role
			FROM tenant_members tm
			JOIN users u ON u.id = tm.user_id
			LEFT JOIN instance_roles ir ON ir.user_id = tm.user_id
			LEFT JOIN team_sso_domains d ON d.tenant_id = tm.tenant_id AND d.domain = split_part(lower(u.email), '@', 2)
			LEFT JOIN sso_identities si ON si.user_id = u.id AND si.tenant_id = tm.tenant_id
				AND si.issuer_url = $3 AND lower(si.email) = lower(u.email) AND si.updated_at >= $4
			WHERE tm.tenant_id = $1
		)
		SELECT EXISTS (SELECT 1 FROM covered WHERE user_id = $2 AND domain IS NOT NULL AND linked),
			EXISTS (SELECT 1 FROM covered WHERE domain IS NULL AND instance_role <> 'owner')
			OR EXISTS (
				SELECT 1 FROM team_invites i
				LEFT JOIN team_sso_domains d ON d.tenant_id = i.tenant_id AND d.domain = split_part(lower(i.email), '@', 2)
				WHERE i.tenant_id = $1 AND i.status = 'pending' AND i.expires_at > now() AND d.domain IS NULL
			)`, teamID, actorID, config.IssuerURL, config.UpdatedAt).Scan(&verified, &mismatch)
	if err != nil {
		return false, fmt.Errorf("validate SSO coverage: %w", err)
	}
	if !verified {
		return false, ErrSSORequired
	}
	if mismatch {
		return false, ErrSSODomainMismatch
	}
	result, err := s.db.ExecContext(ctx, `UPDATE team_sso_configs SET required_from = ?
		WHERE tenant_id = ? AND required_from IS NULL AND enabled AND updated_at = ?`,
		time.Now().UTC().Add(teamSSOGracePeriod), teamID, config.UpdatedAt)
	return ssoPolicyChanged(result, err)
}

func ssoPolicyChanged(result sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

// CheckInviteSSODomain also applies during the grace period. Sending an
// invitation that the recipient cannot use after the deadline is misleading.
func (s *Store) CheckInviteSSODomain(ctx context.Context, teamID uuid.UUID, email string) error {
	var mismatch bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM team_sso_configs c
		LEFT JOIN team_sso_domains d ON d.tenant_id = c.tenant_id AND d.domain = split_part(lower(?), '@', 2)
		WHERE c.tenant_id = ? AND c.required_from IS NOT NULL AND d.domain IS NULL
	)`, email, teamID).Scan(&mismatch)
	if err != nil {
		return err
	}
	if mismatch {
		return ErrSSODomainMismatch
	}
	return nil
}
