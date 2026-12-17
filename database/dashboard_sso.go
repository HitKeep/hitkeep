package database

import (
	"context"
	"fmt"
	"time"

	"github.com/duckdb/duckdb-go/v2"
	"github.com/google/uuid"

	"hitkeep/auth"
)

type dashboardSSOKey struct{}
type dashboardSSO map[uuid.UUID]time.Time

// DashboardSSO refreshes membership and provider binding on each cookie request.
// Scope the result to this request, never to a shared user or site cache. An
// identity linked during an earlier login cannot upgrade a local session.
func (s *Store) DashboardSSO(ctx context.Context, userID uuid.UUID, proof *auth.SSOProof) (context.Context, error) {
	var teamID uuid.UUID
	var version int64
	if proof != nil {
		teamID, version = proof.TeamID, proof.ConfigVersion
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT c.tenant_id, c.required_from
		FROM team_sso_configs c
		JOIN users u ON u.id = $1
		LEFT JOIN instance_roles ir ON ir.user_id = u.id
		LEFT JOIN tenant_members tm ON tm.tenant_id = c.tenant_id AND tm.user_id = u.id
		LEFT JOIN sso_identities si ON si.tenant_id = c.tenant_id AND si.user_id = u.id
			AND si.issuer_url = c.issuer_url AND lower(si.email) = lower(u.email) AND si.updated_at >= c.updated_at
		LEFT JOIN team_sso_domains d ON d.tenant_id = c.tenant_id AND d.domain = split_part(lower(u.email), '@', 2)
		WHERE c.required_from IS NOT NULL AND COALESCE(ir.role, '') <> 'owner'
		  AND NOT EXISTS (SELECT 1 FROM tenant_archives ta WHERE ta.tenant_id = c.tenant_id)
		  AND (tm.user_id IS NOT NULL OR ir.role = 'admin')
		  AND NOT (c.tenant_id = $2 AND epoch_us(c.updated_at) = $3 AND c.enabled
		           AND si.user_id IS NOT NULL AND d.domain IS NOT NULL)
	`, userID, teamID, version)
	if err != nil {
		return ctx, fmt.Errorf("resolve dashboard SSO: %w", err)
	}
	defer rows.Close()

	var restricted dashboardSSO
	for rows.Next() {
		var id uuid.UUID
		var deadline time.Time
		if err := rows.Scan(&id, &deadline); err != nil {
			return ctx, err
		}
		if restricted == nil {
			restricted = make(dashboardSSO)
		}
		restricted[id] = deadline
	}
	if err := rows.Err(); err != nil {
		return ctx, err
	}
	if len(restricted) == 0 {
		return ctx, nil
	}
	return context.WithValue(ctx, dashboardSSOKey{}, restricted), nil
}

func HasSSORestrictions(ctx context.Context) bool {
	return ctx.Value(dashboardSSOKey{}) != nil
}

func TeamSSOBlocked(ctx context.Context, teamID uuid.UUID) bool {
	deadline, ok := TeamSSODeadline(ctx, teamID)
	return ok && !time.Now().Before(deadline)
}

func TeamSSODeadline(ctx context.Context, teamID uuid.UUID) (time.Time, bool) {
	restricted, _ := ctx.Value(dashboardSSOKey{}).(dashboardSSO)
	deadline, ok := restricted[teamID]
	return deadline, ok
}

// SelectLocalLoginTeam only switches at sign-in, never while processing a
// write that was intended for another team. If all memberships are protected,
// dashboard requests will ask the browser to complete the SSO flow.
func (s *Store) SelectLocalLoginTeam(ctx context.Context, userID uuid.UUID) error {
	ctx, err := s.DashboardSSO(ctx, userID, nil)
	if err != nil || !HasSSORestrictions(ctx) {
		return err
	}
	teams, active, err := s.ListUserTeams(ctx, userID)
	if err != nil || !TeamSSOBlocked(ctx, active) {
		return err
	}
	for _, team := range teams {
		if !team.SSORequired {
			return s.SetActiveTenantID(ctx, userID, team.ID)
		}
	}
	return nil
}

func dashboardBlockedTeams(ctx context.Context) []duckdb.UUID {
	restricted, _ := ctx.Value(dashboardSSOKey{}).(dashboardSSO)
	var blocked []duckdb.UUID
	for team, deadline := range restricted {
		if !time.Now().Before(deadline) {
			blocked = append(blocked, duckdb.UUID(team))
		}
	}
	return blocked
}

func DashboardNeedsSSO(ctx context.Context) bool {
	return len(dashboardBlockedTeams(ctx)) > 0
}
