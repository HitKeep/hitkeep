package database

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"

	"hitkeep/auth"
)

var ErrDataForSEOStale = errors.New("DataForSEO connection has changed")

type DataForSEOConnection struct {
	Revision             uuid.UUID
	EncryptedCredentials string `json:"-"`
	LastCheckedAt        *time.Time
	preferencesUpdatedAt time.Time
}

// Matches checks both the stored generation and the actor's selection at
// request start. Switching away and back during a lookup changes the latter,
// even when the same team is active again. Other preference edits also
// invalidate a pending lookup, conservatively requiring a fresh submission.
func (c DataForSEOConnection) Matches(previous DataForSEOConnection) bool {
	return c.Revision == previous.Revision && c.preferencesUpdatedAt.Equal(previous.preferencesUpdatedAt) &&
		c.EncryptedCredentials == previous.EncryptedCredentials
}

func (s *Store) GetDataForSEOConnection(ctx context.Context, teamID, actorID uuid.UUID) (DataForSEOConnection, error) {
	if err := s.requireTeamMembershipWritable(ctx, teamID, actorID); err != nil {
		return DataForSEOConnection{}, err
	}
	var conn DataForSEOConnection
	err := s.Transact(ctx, func(tx *sql.Tx) error {
		var err error
		conn, _, err = dataForSEOConnection(ctx, tx, teamID, actorID)
		return err
	})
	return conn, err
}

func dataForSEOConnection(ctx context.Context, q tenantRowQueryer, teamID, actorID uuid.UUID) (DataForSEOConnection, string, error) {
	var conn DataForSEOConnection
	role, err := getTenantRole(ctx, q, teamID, actorID)
	if err != nil {
		return conn, "", err
	}
	active, err := getActiveTenantID(ctx, q, actorID)
	if err != nil {
		return conn, "", err
	}
	if active != teamID || !auth.TeamRoleHasCapability(role, auth.CapTeamManageIntegrations) {
		return conn, "", ErrTenantMembershipRequired
	}

	// A team-specific initial revision requires no write on GET.
	var checked, preferences sql.NullTime
	err = q.QueryRowContext(ctx, `
		SELECT COALESCE(c.revision, t.id), COALESCE(c.credentials_encrypted, ''), c.last_checked_at,
		       (SELECT updated_at FROM user_preferences WHERE user_id = ?)
		FROM tenants t
		LEFT JOIN dataforseo_connections c ON c.tenant_id = t.id
		WHERE t.id = ?
	`, actorID, teamID).Scan(&conn.Revision, &conn.EncryptedCredentials, &checked, &preferences)
	if err != nil {
		return DataForSEOConnection{}, "", err
	}
	conn.LastCheckedAt = nullableTimeValue(checked)
	conn.preferencesUpdatedAt = preferences.Time
	return conn, role, nil
}

// UpdateDataForSEOConnection serializes only the final authority check and
// audited write with team switches, account removal and membership changes.
// Provider validation must finish before entering the critical section.
func (s *Store) UpdateDataForSEOConnection(ctx context.Context, teamID, actorID uuid.UUID, previous, next DataForSEOConnection) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	if err := s.requireTeamMembershipWritable(ctx, teamID, actorID); err != nil {
		return err
	}
	return s.Transact(ctx, func(tx *sql.Tx) error {
		current, role, err := dataForSEOConnection(ctx, tx, teamID, actorID)
		if err != nil {
			return err
		}
		if !current.Matches(previous) || next.Revision == uuid.Nil || next.Revision == current.Revision || next.Revision == teamID {
			return ErrDataForSEOStale
		}
		action := "dataforseo.connected"
		switch {
		case next.EncryptedCredentials == "":
			if current.EncryptedCredentials == "" {
				return ErrDataForSEOStale
			}
			action = "dataforseo.disconnected"
		case current.EncryptedCredentials != "":
			action = "dataforseo.replaced"
		}

		_, err = tx.ExecContext(ctx, `
			INSERT INTO dataforseo_connections (tenant_id, revision, credentials_encrypted, last_checked_at)
			VALUES (?, ?, ?, ?)
			ON CONFLICT (tenant_id) DO UPDATE SET
				revision = excluded.revision,
				credentials_encrypted = excluded.credentials_encrypted,
				last_checked_at = excluded.last_checked_at
		`, teamID, next.Revision, next.EncryptedCredentials, nullableTimePtr(next.LastCheckedAt))
		if err != nil {
			return err
		}
		// Snapshots belong to one connection revision, including after key loss.
		if _, err := tx.ExecContext(ctx, "DELETE FROM dataforseo_citation_snapshots WHERE tenant_id = ?", teamID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM dataforseo_cited_prompts WHERE tenant_id = ?", teamID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM dataforseo_keyword_volumes WHERE tenant_id = ?", teamID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM dataforseo_citation_scopes WHERE tenant_id = ?", teamID); err != nil {
			return err
		}
		return appendAuditEntryTx(ctx, tx, AuditEntryParams{
			ActorID: actorID, ActorRole: role, TeamID: teamID, Action: action,
			TargetType: "integration", TargetID: "dataforseo", TargetLabel: "DataForSEO",
		})
	})
}
