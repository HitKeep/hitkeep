package database

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"

	"hitkeep/auth"
)

var ErrDataForSEODuplicate = errors.New("DataForSEO lookup already requested")

type DataForSEOCitationScope struct {
	TeamID, ActorID, SiteID uuid.UUID
	Domain                  string
	Connection              DataForSEOConnection
}

// Check site authority and the exact confirmed host in the same snapshot as
// the team and connection. This deliberately bypasses the ingest routing cache.
func (scope DataForSEOCitationScope) check(ctx context.Context, tx *sql.Tx) (string, error) {
	current, role, err := dataForSEOConnection(ctx, tx, scope.TeamID, scope.ActorID)
	if err != nil {
		return "", err
	}
	if current.EncryptedCredentials == "" || !current.Matches(scope.Connection) {
		return "", ErrDataForSEOStale
	}
	fallback, err := getDefaultTenantID(ctx, tx)
	if err != nil {
		return "", err
	}
	var explicit sql.NullString
	var owned bool
	var domain string
	err = tx.QueryRowContext(ctx, `
        SELECT sm.role, s.user_id = ?, s.domain
        FROM sites s
        LEFT JOIN site_tenants st ON st.site_id = s.id
        LEFT JOIN site_members sm ON sm.site_id = s.id AND sm.user_id = ?
        WHERE s.id = ? AND COALESCE(st.tenant_id, ?) = ?
          AND NOT EXISTS (SELECT 1 FROM tenant_archives WHERE tenant_id = ?)
    `, scope.ActorID, scope.ActorID, scope.SiteID, fallback, scope.TeamID, scope.TeamID).Scan(&explicit, &owned, &domain)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrTenantMembershipRequired
	}
	if err != nil {
		return "", err
	}
	siteRole, err := effectiveSiteRole(explicit, owned, role)
	if err != nil || !siteRole.HasPermission(auth.PermSiteManageTeam) {
		return "", ErrTenantMembershipRequired
	}
	if domain != scope.Domain {
		return "", ErrDataForSEOStale
	}
	return role, nil
}

func (s *Store) CheckDataForSEOCitation(ctx context.Context, scope DataForSEOCitationScope) error {
	if err := s.requireTeamMembershipWritable(ctx, scope.TeamID, scope.ActorID); err != nil {
		return err
	}
	return s.Transact(ctx, func(tx *sql.Tx) error {
		_, err := scope.check(ctx, tx)
		return err
	})
}

// Reserve before contacting the billable endpoint. Keep the audit record on
// ambiguous outcomes, including cancellation. The provider may have charged.
// No network request runs inside the transaction or while holding lifecycleMu.
func (s *Store) ReserveDataForSEOCitation(ctx context.Context, scope DataForSEOCitationScope, requestID uuid.UUID) error {
	const action = "dataforseo.citations_requested"
	if requestID == uuid.Nil {
		return ErrDataForSEOStale
	}
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if err := s.requireTeamMembershipWritable(ctx, scope.TeamID, scope.ActorID); err != nil {
		return err
	}
	return s.Transact(ctx, func(tx *sql.Tx) error {
		role, err := scope.check(ctx, tx)
		if err != nil {
			return err
		}
		var used bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM instance_audit_log WHERE team_id = ? AND action = ? AND request_id = ?)`, scope.TeamID, action, requestID.String()).Scan(&used); err != nil {
			return err
		}
		if used {
			return ErrDataForSEODuplicate
		}
		return appendAuditEntryTx(ctx, tx, AuditEntryParams{
			ActorID: scope.ActorID, ActorRole: role, TeamID: scope.TeamID, Action: action,
			TargetType: "site", TargetID: scope.SiteID.String(), TargetLabel: "DataForSEO", RequestID: requestID.String(),
		})
	})
}
