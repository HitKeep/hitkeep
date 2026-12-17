package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"uuid"

	"github.com/duckdb/duckdb-go/v2"
	legacyuuid "github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/auth"
)

var ErrSiteAccessDenied = errors.New("no access to site")

// Sites predating team assignments belong to the default team. Keep
// ownership and membership checks on the same database snapshot.
const siteOwnership = `
	FROM sites s
	LEFT JOIN site_tenants st ON st.site_id = s.id
	JOIN tenants t ON st.tenant_id = t.id OR (st.tenant_id IS NULL AND t.is_default)
	LEFT JOIN tenant_archives ta ON ta.tenant_id = t.id`

const siteRoleBindings = siteOwnership + `
	JOIN tenant_members tm ON tm.tenant_id = t.id AND tm.user_id = $1
	LEFT JOIN site_members sm ON sm.site_id = s.id AND sm.user_id = $1
	WHERE t.id = $2 AND ta.tenant_id IS NULL`

// GetSiteResource resolves current ownership without the ingestion routing cache.
func (s *Store) GetSiteResource(ctx context.Context, siteID uuid.UUID) (auth.Resource, error) {
	_, teamID, err := s.GetLiveSite(ctx, legacyuuid.UUID(siteID))
	if err != nil {
		return auth.Resource{}, err
	}
	return auth.Resource{Kind: auth.ResourceSite, ID: siteID, TeamID: uuid.UUID(teamID)}, nil
}

// GetLiveSite reads the site and its non-archived team in the same snapshot.
// Callers still check the actor's access to the resource.
func (s *Store) GetLiveSite(ctx context.Context, siteID legacyuuid.UUID) (api.Site, legacyuuid.UUID, error) {
	var site api.Site
	var teamID legacyuuid.UUID
	err := s.db.QueryRowContext(ctx, `
		SELECT s.id, s.user_id, s.domain, s.data_retention_days, COALESCE(s.retention_synced_from_plan, FALSE),
		       s.created_at, t.id`+siteOwnership+`
		WHERE s.id = ? AND ta.tenant_id IS NULL`, siteID).Scan(
		&site.ID, &site.UserID, &site.Domain, &site.DataRetentionDays, &site.RetentionSyncedFromPlan, &site.CreatedAt, &teamID)
	if errors.Is(err, sql.ErrNoRows) {
		return api.Site{}, legacyuuid.Nil, ErrSiteAccessDenied
	}
	if err != nil {
		return api.Site{}, legacyuuid.Nil, fmt.Errorf("resolve site ownership: %w", err)
	}
	if TeamSSOBlocked(ctx, teamID) {
		return api.Site{}, legacyuuid.Nil, ErrSiteAccessDenied
	}
	return site, teamID, nil
}

// GetSiteRoleForTenant resolves current consent-team authority independently of
// the dashboard selection and runtime caches.
func (s *Store) GetSiteRoleForTenant(ctx context.Context, userID, siteID, tenantID uuid.UUID) (auth.SiteRole, error) {
	if userID == uuid.Nil() || siteID == uuid.Nil() || tenantID == uuid.Nil() || TeamSSOBlocked(ctx, legacyuuid.UUID(tenantID)) {
		return "", ErrSiteAccessDenied
	}
	var explicit sql.NullString
	var owner bool
	var teamRole string
	err := s.db.QueryRowContext(ctx, `SELECT sm.role, s.user_id = $1, tm.role`+siteRoleBindings+` AND s.id = $3`,
		legacyuuid.UUID(userID), legacyuuid.UUID(tenantID), legacyuuid.UUID(siteID)).Scan(&explicit, &owner, &teamRole)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrSiteAccessDenied
	}
	if err != nil {
		return "", fmt.Errorf("resolve site role: %w", err)
	}
	return effectiveSiteRole(explicit, owner, teamRole)
}

// SiteBinding is the site's current data and the member's role before delegation.
type SiteBinding struct {
	Site api.Site
	Role auth.SiteRole
}

// ListSiteBindings reads only the requested sites. The caller still applies its
// protocol's scope and consent checks to each role.
func (s *Store) ListSiteBindings(ctx context.Context, userID, tenantID uuid.UUID, siteIDs []uuid.UUID) ([]SiteBinding, error) {
	if userID == uuid.Nil() || tenantID == uuid.Nil() || len(siteIDs) == 0 || TeamSSOBlocked(ctx, legacyuuid.UUID(tenantID)) {
		return nil, nil
	}
	ids := make([]duckdb.UUID, len(siteIDs))
	for i, id := range siteIDs {
		ids[i] = duckdb.UUID(id)
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.id, s.user_id, s.domain, s.data_retention_days, COALESCE(s.retention_synced_from_plan, FALSE),
		       s.created_at, sm.role, s.user_id = $1, tm.role`+siteRoleBindings+`
		  AND s.id IN (SELECT unnest($3::UUID[]))
		ORDER BY s.created_at DESC`, legacyuuid.UUID(userID), legacyuuid.UUID(tenantID), ids)
	if err != nil {
		return nil, fmt.Errorf("list site bindings: %w", err)
	}
	defer rows.Close()
	bindings := make([]SiteBinding, 0, len(ids))
	for rows.Next() {
		var site api.Site
		var explicit sql.NullString
		var owner bool
		var teamRole string
		if err := rows.Scan(&site.ID, &site.UserID, &site.Domain, &site.DataRetentionDays, &site.RetentionSyncedFromPlan, &site.CreatedAt, &explicit, &owner, &teamRole); err != nil {
			return nil, err
		}
		role, err := effectiveSiteRole(explicit, owner, teamRole)
		if errors.Is(err, ErrSiteAccessDenied) {
			continue
		}
		if err != nil {
			return nil, err
		}
		bindings = append(bindings, SiteBinding{Site: site, Role: role})
	}
	return bindings, rows.Err()
}

// effectiveSiteRole keeps scalar and batched binding reads on the same role policy.
func effectiveSiteRole(explicitRole sql.NullString, isOwner bool, tenantRole string) (auth.SiteRole, error) {
	var effectiveRole auth.SiteRole
	hasEffectiveRole := false
	mergeRole := func(role auth.SiteRole) {
		if !hasEffectiveRole {
			effectiveRole, hasEffectiveRole = role, true
			return
		}
		effectiveRole = auth.MinSiteRole(effectiveRole, role)
	}
	if explicitRole.Valid {
		mergeRole(auth.SiteRole(explicitRole.String))
	}
	if isOwner {
		mergeRole(auth.SiteOwner)
	}
	if role, ok := tenantRoleSiteRole(tenantRole); ok {
		mergeRole(role)
	}
	if !hasEffectiveRole {
		return "", ErrSiteAccessDenied
	}
	return effectiveRole, nil
}
