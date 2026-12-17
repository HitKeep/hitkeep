package database

import (
	"context"
	"database/sql"
	"errors"
	"math"

	"github.com/google/uuid"

	"hitkeep/auth"
	"hitkeep/dataforseo"
)

var ErrDataForSEODuplicate = errors.New("DataForSEO lookup already requested")

type DataForSEOCitationScope struct {
	TeamID, ActorID, SiteID uuid.UUID
	Connection              DataForSEOConnection
	dataforseo.CitationTarget
}

// A reservation is local to the confirmed request. Never serialize it or send
// credentials, request IDs or billing metadata to the analytics readers.
type DataForSEOCitationReservation struct {
	scope      DataForSEOCitationScope
	requestID  uuid.UUID
	generation uuid.UUID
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
func (s *Store) ReserveDataForSEOCitation(ctx context.Context, scope DataForSEOCitationScope, requestID uuid.UUID) (DataForSEOCitationReservation, error) {
	if !scope.CitationTarget.Valid() {
		return DataForSEOCitationReservation{}, ErrDataForSEOStale
	}
	return s.reserveDataForSEOScope(ctx, scope, "dataforseo.citations_requested", requestID)
}

func (s *Store) ReserveDataForSEOPrompts(ctx context.Context, scope DataForSEOCitationScope, requestID uuid.UUID) (DataForSEOCitationReservation, error) {
	if !scope.CitationTarget.Valid() {
		return DataForSEOCitationReservation{}, ErrDataForSEOStale
	}
	return s.reserveDataForSEOScope(ctx, scope, "dataforseo.prompts_requested", requestID)
}

func (s *Store) ReserveDataForSEOKeywordVolume(ctx context.Context, scope DataForSEOCitationScope, requestID uuid.UUID) (DataForSEOCitationReservation, error) {
	if scope.Domain == "" || scope.LocationCode <= 0 || scope.LocationCode > math.MaxInt32 || !dataForSEOLanguageCode.MatchString(scope.LanguageCode) {
		return DataForSEOCitationReservation{}, ErrDataForSEOStale
	}
	return s.reserveDataForSEOScope(ctx, scope, "dataforseo.keyword_volume_requested", requestID)
}

func (s *Store) reserveDataForSEOScope(ctx context.Context, scope DataForSEOCitationScope, action string, requestID uuid.UUID) (DataForSEOCitationReservation, error) {
	if requestID == uuid.Nil {
		return DataForSEOCitationReservation{}, ErrDataForSEOStale
	}
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	// Standalone store resets and deletes can run outside lifecycleMu.
	s.dataForSEOCitationMu.Lock()
	defer s.dataForSEOCitationMu.Unlock()
	if err := s.requireTeamMembershipWritable(ctx, scope.TeamID, scope.ActorID); err != nil {
		return DataForSEOCitationReservation{}, err
	}
	var generation uuid.UUID
	err := s.Transact(ctx, func(tx *sql.Tx) error {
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
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO dataforseo_citation_scopes (site_id, tenant_id, generation)
			VALUES (?, ?, ?) ON CONFLICT (site_id) DO NOTHING
		`, scope.SiteID, scope.TeamID, uuid.New()); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, "SELECT generation FROM dataforseo_citation_scopes WHERE site_id = ? AND tenant_id = ?", scope.SiteID, scope.TeamID).Scan(&generation); err != nil {
			return err
		}
		return appendAuditEntryTx(ctx, tx, AuditEntryParams{
			ActorID: scope.ActorID, ActorRole: role, TeamID: scope.TeamID, Action: action,
			TargetType: "site", TargetID: scope.SiteID.String(), TargetLabel: "DataForSEO", RequestID: requestID.String(),
		})
	})
	if err != nil {
		return DataForSEOCitationReservation{}, err
	}
	return DataForSEOCitationReservation{scope: scope, requestID: requestID, generation: generation}, nil
}

// Clearing the generation also invalidates replies after a transfer back to
// the same team or a rename back to the original domain.
func clearDataForSEOCitations(ctx context.Context, exec sqlExecContext, siteID, keepTeamID uuid.UUID) error {
	if _, err := exec.ExecContext(ctx, "DELETE FROM dataforseo_citation_snapshots WHERE site_id = ? AND tenant_id <> ?", siteID, keepTeamID); err != nil {
		return err
	}
	if _, err := exec.ExecContext(ctx, "DELETE FROM dataforseo_cited_prompts WHERE site_id = ? AND tenant_id <> ?", siteID, keepTeamID); err != nil {
		return err
	}
	if _, err := exec.ExecContext(ctx, "DELETE FROM dataforseo_keyword_volumes WHERE site_id = ? AND tenant_id <> ?", siteID, keepTeamID); err != nil {
		return err
	}
	_, err := exec.ExecContext(ctx, "DELETE FROM dataforseo_citation_scopes WHERE site_id = ? AND tenant_id <> ?", siteID, keepTeamID)
	return err
}
