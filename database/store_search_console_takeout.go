package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	duckdb "github.com/duckdb/duckdb-go/v2"
	"github.com/google/uuid"

	"hitkeep/auth"
)

// SearchConsoleTakeoutMapping binds a report read to one current owner and
// mapping. FirstDate is the inclusive retention boundary, empty for unlimited.
type SearchConsoleTakeoutMapping struct {
	SiteID, TeamID, Revision uuid.UUID
	PropertyURI, FirstDate   string
}

// SearchConsoleTakeoutMappings reads the control snapshot before routing and
// again before releasing the file. A nil user is only for a single site already
// authorized by site.view. Account exports span teams and must recheck current
// report access, including team membership for pending site invitations.
func (s *Store) SearchConsoleTakeoutMappings(ctx context.Context, userID *uuid.UUID, sites []uuid.UUID) (map[uuid.UUID]SearchConsoleTakeoutMapping, error) {
	var actor uuid.UUID
	if userID == nil {
		if len(sites) != 1 {
			return nil, errors.New("site takeout requires one site")
		}
	} else {
		actor = *userID
		if actor == uuid.Nil {
			return nil, errors.New("missing takeout user")
		}
	}
	if len(sites) == 0 {
		return nil, nil
	}
	ids := make([]duckdb.UUID, len(sites))
	for i, site := range sites {
		ids[i] = duckdb.UUID(site)
	}

	// Wait for any in-flight transfer. Never hold this lock during analytics
	// reads. Like site reports, a disconnected but still mapped site keeps
	// its published data. Connection details are irrelevant to this read.
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	rows, err := s.db.QueryContext(ctx, `
		SELECT m.site_id, m.team_id, m.property_uri, m.revision, s.data_retention_days,
			ir.role, tm.role, sm.role, s.user_id = $2
		`+googleSearchConsoleMappingsSQL+`
		JOIN sites s ON s.id = m.site_id
		JOIN tenants t ON t.id = m.team_id
		LEFT JOIN tenant_archives ta ON ta.tenant_id = t.id
		LEFT JOIN instance_roles ir ON ir.user_id = $2
		LEFT JOIN tenant_members tm ON tm.tenant_id = t.id AND tm.user_id = $2
		LEFT JOIN site_members sm ON sm.site_id = m.site_id AND sm.user_id = $2
		WHERE ta.tenant_id IS NULL AND m.revision IS NOT NULL
			AND m.site_id IN (SELECT unnest($1::UUID[]))
	`, ids, actor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	now := time.Now()
	mappings := make(map[uuid.UUID]SearchConsoleTakeoutMapping)
	for rows.Next() {
		var m SearchConsoleTakeoutMapping
		var days int
		var instance, team, site sql.NullString
		var owner bool
		if err := rows.Scan(&m.SiteID, &m.TeamID, &m.PropertyURI, &m.Revision, &days, &instance, &team, &site, &owner); err != nil {
			return nil, err
		}
		if userID != nil && !auth.InstanceRole(instance.String).HasPermission(auth.PermSiteView) {
			role, err := effectiveSiteRole(site, owner, team.String)
			if !team.Valid || err != nil || !role.HasPermission(auth.PermSiteView) {
				continue
			}
		}
		if m.SiteID == uuid.Nil || m.TeamID == uuid.Nil || m.Revision == uuid.Nil ||
			m.PropertyURI == "" || strings.TrimSpace(m.PropertyURI) != m.PropertyURI {
			continue
		}
		if days > 0 {
			// Match the retention worker's inclusive UTC date label even
			// before the next daily prune.
			m.FirstDate = now.AddDate(0, 0, -days).UTC().Format(time.DateOnly)
		}
		mappings[m.SiteID] = m
	}
	return mappings, rows.Err()
}
