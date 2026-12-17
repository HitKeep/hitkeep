package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/auth"
)

// TakeoutSite binds every site to its owning team. Only a nonzero Revision
// permits exporting Search Console data, from FirstDate onwards if set.
type TakeoutSite struct {
	SiteID, TeamID, Revision uuid.UUID
	PropertyURI, FirstDate   string
}

// TakeoutSites reads ownership, effective access and optional report mappings
// together before routing and after COPY. Select either an account across its
// teams or a single site whose caller is authorized separately by site.view.
func (s *Store) TakeoutSites(ctx context.Context, userID, siteID uuid.UUID) (map[uuid.UUID]TakeoutSite, error) {
	if (userID == uuid.Nil) == (siteID == uuid.Nil) {
		return nil, errors.New("takeout requires one account or site")
	}

	// Wait out transfers and account changes. Release before opening stores
	// or copying analytics, which can take much longer than this control read.
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	checkMembership := false
	if userID != uuid.Nil {
		if err := s.requireAccountNotRemoving(ctx, userID); err != nil {
			return nil, err
		}
		// A deleted account must fail even when it had no sites.
		var instance auth.InstanceRole
		if err := s.db.QueryRowContext(ctx, `
			SELECT coalesce(ir.role, 'user') FROM users u
			LEFT JOIN instance_roles ir ON ir.user_id = u.id WHERE u.id = ?
		`, userID).Scan(&instance); err != nil {
			return nil, err
		}
		checkMembership = !instance.HasPermission(auth.PermInstanceViewAllSites) || !instance.HasPermission(auth.PermSiteView)
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT st.site_id, st.tenant_id, coalesce(m.property_uri, ''), coalesce(m.revision, $3::UUID),
			s.data_retention_days, tm.role, sm.role, s.user_id = $1
		FROM site_tenants st
		JOIN sites s ON s.id = st.site_id
		JOIN tenants t ON t.id = st.tenant_id
		LEFT JOIN tenant_archives ta ON ta.tenant_id = t.id
		LEFT JOIN tenant_members tm ON tm.tenant_id = t.id AND tm.user_id = $1
		LEFT JOIN site_members sm ON sm.site_id = st.site_id AND sm.user_id = $1
		LEFT JOIN google_search_console_site_mappings m ON m.site_id = st.site_id AND m.team_id = st.tenant_id
		WHERE ta.tenant_id IS NULL AND ($2::UUID = $3::UUID OR st.site_id = $2)
			AND (NOT $4 OR tm.user_id IS NOT NULL)
	`, userID, siteID, uuid.Nil, checkMembership)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	now := time.Now()
	sites := make(map[uuid.UUID]TakeoutSite)
	for rows.Next() {
		var site TakeoutSite
		var days int
		var team, explicit sql.NullString
		var owner bool
		if err := rows.Scan(&site.SiteID, &site.TeamID, &site.PropertyURI, &site.Revision, &days, &team, &explicit, &owner); err != nil {
			return nil, err
		}
		if checkMembership {
			role, err := effectiveSiteRole(explicit, owner, team.String)
			if !team.Valid || err != nil || !role.HasPermission(auth.PermSiteView) {
				continue
			}
		}
		if site.SiteID == uuid.Nil || site.TeamID == uuid.Nil || TeamSSOBlocked(ctx, site.TeamID) {
			continue
		}
		if site.Revision == uuid.Nil || site.PropertyURI == "" || strings.TrimSpace(site.PropertyURI) != site.PropertyURI {
			site.Revision = uuid.Nil
			site.PropertyURI = ""
		} else if days > 0 {
			// Preserve published reports for disconnected, still mapped sites.
			site.FirstDate = RetentionCutoff(now, days).Format(time.DateOnly)
		}
		sites[site.SiteID] = site
	}
	return sites, rows.Err()
}

// TakeoutReportIDs restricts all five report projections together. Nil means
// there is no SSO restriction. An empty list allows no reports.
func (s *Store) TakeoutReportIDs(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	blocked := dashboardBlockedTeams(ctx)
	if len(blocked) == 0 || userID == uuid.Nil {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		WITH blocked AS (SELECT unnest($2::UUID[]) AS id)
		SELECT rd.id FROM report_definitions rd
		WHERE (rd.owner_user_id = $1 OR EXISTS (
			SELECT 1 FROM report_recipients rr WHERE rr.report_id = rd.id AND rr.user_id = $1
		)) AND `+dashboardReportScope, userID, blocked)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]uuid.UUID, 0)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
