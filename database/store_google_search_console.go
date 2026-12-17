package database

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/searchconsole"
)

type GoogleSearchConsoleConnectionInput struct {
	TeamID             uuid.UUID
	ConnectedByUserID  uuid.UUID
	GoogleAccountEmail string
	GoogleAccountID    string
	AccessToken        string
	RefreshToken       string
	TokenType          string
	Scope              string
	TokenExpiry        time.Time
	ConnectedAt        time.Time
}

type GoogleSearchConsoleConnection struct {
	TeamID             uuid.UUID
	PropertyRevision   uuid.UUID
	ConnectedByUserID  uuid.UUID
	GoogleAccountEmail string
	GoogleAccountID    string
	AccessToken        string
	RefreshToken       string
	TokenType          string
	Scope              string
	TokenExpiry        time.Time
	Connected          bool
	ConnectedAt        time.Time
	DisconnectedAt     *time.Time
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

type GoogleSearchConsolePropertyInput struct {
	TeamID          uuid.UUID
	URI             string
	PermissionLevel string
	SeenAt          time.Time
}

type GoogleSearchConsoleProperty struct {
	TeamID          uuid.UUID
	URI             string
	PermissionLevel string
	LastSeenAt      time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type GoogleSearchConsoleSiteMappingInput struct {
	SiteID      uuid.UUID
	TeamID      uuid.UUID
	PropertyURI string
	MappedBy    uuid.UUID
	MappedAt    time.Time
}

type GoogleSearchConsoleSiteMapping struct {
	Revision    uuid.UUID
	SiteID      uuid.UUID
	TeamID      uuid.UUID
	PropertyURI string
	MappedBy    uuid.UUID
	MappedAt    time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type GoogleSearchConsoleSyncStateInput struct {
	Scope             string // Empty selects Overall Web.
	SiteID            uuid.UUID
	TeamID            uuid.UUID
	State             string
	ImportedStartDate *time.Time
	ImportedEndDate   *time.Time
	LastSuccessAt     *time.Time
	LastAttemptAt     *time.Time
	LastErrorCategory string
	NextRetryAt       *time.Time
	Manual            bool
	// TotalsBackfilledPropertyURI records a completed backfill. An empty value
	// keeps the stored one, so callers that rebuild the row cannot clear it.
	TotalsBackfilledPropertyURI string
}

type GoogleSearchConsoleSyncState struct {
	SiteID            uuid.UUID
	TeamID            uuid.UUID
	State             string
	ImportedStartDate *time.Time
	ImportedEndDate   *time.Time
	LastSuccessAt     *time.Time
	LastAttemptAt     *time.Time
	LastErrorCategory string
	NextRetryAt       *time.Time
	Manual            bool
	// TotalsBackfilledPropertyURI is the property whose older imported days
	// all carry query-free totals, or empty when none has been backfilled.
	TotalsBackfilledPropertyURI string
	UpdatedAt                   time.Time
}

type GoogleSearchConsoleSyncCandidate struct {
	Scope         string
	Revision      uuid.UUID
	SiteID        uuid.UUID
	TeamID        uuid.UUID
	State         string
	LastSuccessAt *time.Time
	NextRetryAt   *time.Time
	Manual        bool
}

type GoogleSearchConsoleSystemStatus struct {
	ConnectedTeams      int
	MappedSites         int
	PendingSyncs        int
	RunningSyncs        int
	FailedSyncs         int
	NeedsAttentionSyncs int
	LastSuccessAt       *time.Time
	LastAttemptAt       *time.Time
	NextRetryAt         *time.Time
}

const GoogleSearchConsoleErrorMessageRetention = 30 * 24 * time.Hour

// SerializeGoogleSearchConsoleConnection protects final authority checks and persistence
// from membership, credential, and account removal changes, after provider HTTP finishes.
func (s *Store) SerializeGoogleSearchConsoleConnection() func() {
	s.lifecycleMu.Lock()
	return s.lifecycleMu.Unlock
}

func (s *Store) UpsertGoogleSearchConsoleConnection(ctx context.Context, input GoogleSearchConsoleConnectionInput) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	return s.Transact(ctx, func(tx *sql.Tx) error {
		return upsertGoogleSearchConsoleConnection(ctx, tx, input)
	})
}

func (s *Store) UpsertGoogleSearchConsoleConnectionWithAudit(ctx context.Context, input GoogleSearchConsoleConnectionInput, audit AuditEntryParams) error {
	return s.Transact(ctx, func(tx *sql.Tx) error {
		if err := upsertGoogleSearchConsoleConnection(ctx, tx, input); err != nil {
			return err
		}
		return appendAuditEntryTx(ctx, tx, audit)
	})
}

func upsertGoogleSearchConsoleConnection(ctx context.Context, exec sqlExecContext, input GoogleSearchConsoleConnectionInput) error {
	if input.TeamID == uuid.Nil {
		return fmt.Errorf("team id is required")
	}
	if input.ConnectedAt.IsZero() {
		input.ConnectedAt = time.Now().UTC()
	}

	_, err := exec.ExecContext(ctx, `
		INSERT INTO google_search_console_connections (
			team_id, connected_by_user_id, google_account_email, google_account_id,
			access_token, refresh_token, token_type, scope, token_expiry,
			connected, connected_at, disconnected_at, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, true, ?, NULL, now(), now())
		ON CONFLICT (team_id) DO UPDATE SET
			connected_by_user_id = excluded.connected_by_user_id,
			google_account_email = excluded.google_account_email,
			google_account_id = excluded.google_account_id,
			access_token = excluded.access_token,
			refresh_token = excluded.refresh_token,
			token_type = excluded.token_type,
			scope = excluded.scope,
			token_expiry = excluded.token_expiry,
			connected = true,
			connected_at = excluded.connected_at,
			disconnected_at = NULL,
			property_revision = uuid(),
			updated_at = now()
	`,
		input.TeamID,
		nullableUUID(input.ConnectedByUserID),
		strings.TrimSpace(input.GoogleAccountEmail),
		strings.TrimSpace(input.GoogleAccountID),
		strings.TrimSpace(input.AccessToken),
		strings.TrimSpace(input.RefreshToken),
		strings.TrimSpace(input.TokenType),
		strings.TrimSpace(input.Scope),
		nullableTime(input.TokenExpiry),
		input.ConnectedAt.UTC(),
	)
	if err != nil {
		return fmt.Errorf("upsert Google Search Console connection: %w", err)
	}
	if err := clearGoogleSearchConsoleProperties(ctx, exec, input.TeamID); err != nil {
		return err
	}
	// A response from the previous grant cannot publish under the new grant.
	if _, err := exec.ExecContext(ctx, `
		UPDATE google_search_console_site_mappings SET revision = uuid() WHERE team_id = ?
	`, input.TeamID); err != nil {
		return fmt.Errorf("invalidate prior Search Console grant: %w", err)
	}
	// Resume authorization failures with the last good coverage intact. Keep
	// quota delays and invalid report requests paused on their own terms.
	if _, err := exec.ExecContext(ctx, `
		UPDATE google_search_console_sync_state
		SET state = 'pending', manual = false, next_retry_at = NULL, last_error_category = '', updated_at = now()
		WHERE team_id = ? AND (state = 'succeeded' OR (state = 'needs_attention'
			AND last_error_category IN ('authorization_revoked', 'token_refresh_failed', 'credentials_invalid',
				'credentials_missing', 'property_access_lost', 'api_disabled')))
	`, input.TeamID); err != nil {
		return fmt.Errorf("resume Search Console sync after reconnect: %w", err)
	}
	return nil
}

func (s *Store) GetGoogleSearchConsoleConnection(ctx context.Context, teamID uuid.UUID) (*GoogleSearchConsoleConnection, error) {
	var conn GoogleSearchConsoleConnection
	var connectedByRaw sql.NullString
	var tokenExpiry sql.NullTime
	var disconnectedAt sql.NullTime

	err := s.db.QueryRowContext(ctx, `
		SELECT
			team_id,
			property_revision,
			CAST(connected_by_user_id AS VARCHAR),
			google_account_email,
			google_account_id,
			access_token,
			refresh_token,
			token_type,
			scope,
			token_expiry,
			connected,
			connected_at,
			disconnected_at,
			created_at,
			updated_at
		FROM google_search_console_connections
		WHERE team_id = ?
		LIMIT 1
	`, teamID).Scan(
		&conn.TeamID,
		&conn.PropertyRevision,
		&connectedByRaw,
		&conn.GoogleAccountEmail,
		&conn.GoogleAccountID,
		&conn.AccessToken,
		&conn.RefreshToken,
		&conn.TokenType,
		&conn.Scope,
		&tokenExpiry,
		&conn.Connected,
		&conn.ConnectedAt,
		&disconnectedAt,
		&conn.CreatedAt,
		&conn.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get Google Search Console connection: %w", err)
	}

	if connectedByRaw.Valid && strings.TrimSpace(connectedByRaw.String) != "" {
		if id, err := uuid.Parse(connectedByRaw.String); err == nil {
			conn.ConnectedByUserID = id
		}
	}
	if tokenExpiry.Valid {
		conn.TokenExpiry = tokenExpiry.Time.UTC()
	}
	if disconnectedAt.Valid {
		value := disconnectedAt.Time.UTC()
		conn.DisconnectedAt = &value
	}
	return &conn, nil
}

func (s *Store) DisconnectGoogleSearchConsoleConnection(ctx context.Context, teamID uuid.UUID, disconnectedAt time.Time) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	return s.Transact(ctx, func(tx *sql.Tx) error {
		return disconnectGoogleSearchConsoleConnection(ctx, tx, teamID, disconnectedAt)
	})
}

func (s *Store) DisconnectGoogleSearchConsoleConnectionWithAudit(ctx context.Context, teamID uuid.UUID, disconnectedAt time.Time, audit AuditEntryParams) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	return s.Transact(ctx, func(tx *sql.Tx) error {
		if err := disconnectGoogleSearchConsoleConnection(ctx, tx, teamID, disconnectedAt); err != nil {
			return err
		}
		return appendAuditEntryTx(ctx, tx, audit)
	})
}

func disconnectGoogleSearchConsoleConnection(ctx context.Context, exec sqlExecContext, teamID uuid.UUID, disconnectedAt time.Time) error {
	if disconnectedAt.IsZero() {
		disconnectedAt = time.Now().UTC()
	}

	_, err := exec.ExecContext(ctx, `
		UPDATE google_search_console_connections
		SET
			connected = false,
			access_token = '',
			refresh_token = '',
			token_type = '',
			token_expiry = NULL,
			disconnected_at = ?,
			property_revision = uuid(),
			updated_at = now()
		WHERE team_id = ?
	`, disconnectedAt.UTC(), teamID)
	if err != nil {
		return fmt.Errorf("disconnect Google Search Console connection: %w", err)
	}
	return clearGoogleSearchConsoleProperties(ctx, exec, teamID)
}

func clearGoogleSearchConsoleProperties(ctx context.Context, exec sqlExecContext, teamID uuid.UUID) error {
	if _, err := exec.ExecContext(ctx, "DELETE FROM google_search_console_properties WHERE team_id = ?", teamID); err != nil {
		return fmt.Errorf("clear Google Search Console properties: %w", err)
	}
	return nil
}

func (s *Store) UpsertGoogleSearchConsoleProperty(ctx context.Context, input GoogleSearchConsolePropertyInput) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	return upsertGoogleSearchConsoleProperty(ctx, s.db, input)
}

var ErrGoogleSearchConsolePropertiesChanged = errors.New("search console connection or properties changed")

// ReplaceGoogleSearchConsolePropertiesWithAudit publishes a complete list, even
// when empty. Hold SerializeGoogleSearchConsoleConnection from the final access
// check through this call. A newer grant or successful list invalidates the reply.
func (s *Store) ReplaceGoogleSearchConsolePropertiesWithAudit(ctx context.Context, revision uuid.UUID, inputs []GoogleSearchConsolePropertyInput, audit AuditEntryParams) error {
	return s.Transact(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			UPDATE google_search_console_connections SET property_revision = uuid()
			WHERE team_id = ? AND connected AND property_revision = ?
		`, audit.TeamID, revision)
		if err != nil {
			return fmt.Errorf("validate Google Search Console properties: %w", err)
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if changed != 1 {
			return ErrGoogleSearchConsolePropertiesChanged
		}
		if err := clearGoogleSearchConsoleProperties(ctx, tx, audit.TeamID); err != nil {
			return err
		}
		for _, input := range inputs {
			if input.TeamID != audit.TeamID {
				return ErrActiveTenantChanged
			}
			if err := upsertGoogleSearchConsoleProperty(ctx, tx, input); err != nil {
				return err
			}
		}
		// Only the current grant's verified properties can resume an access pause.
		if _, err := tx.ExecContext(ctx, `
			UPDATE google_search_console_sync_state AS ss
			SET state = 'pending', manual = false, next_retry_at = NULL, last_error_category = '', updated_at = now()
			`+googleSearchConsoleMappingsSQL+`
			JOIN google_search_console_properties p ON p.team_id = m.team_id AND p.property_uri = m.property_uri
			WHERE m.team_id = ? AND ss.site_id = m.site_id AND ss.team_id = m.team_id
				AND ss.state = 'needs_attention' AND ss.last_error_category = 'property_access_lost'
				AND p.permission_level IN ('siteOwner', 'siteFullUser', 'siteRestrictedUser')
		`, audit.TeamID); err != nil {
			return fmt.Errorf("resume restored Search Console property access: %w", err)
		}
		return appendAuditEntryTx(ctx, tx, audit)
	})
}

func upsertGoogleSearchConsoleProperty(ctx context.Context, exec sqlExecContext, input GoogleSearchConsolePropertyInput) error {
	if input.TeamID == uuid.Nil {
		return fmt.Errorf("team id is required")
	}
	propertyURI := strings.TrimSpace(input.URI)
	if propertyURI == "" {
		return fmt.Errorf("property uri is required")
	}
	if input.SeenAt.IsZero() {
		input.SeenAt = time.Now().UTC()
	}

	_, err := exec.ExecContext(ctx, `
		INSERT INTO google_search_console_properties (
			team_id, property_uri, permission_level, last_seen_at, created_at, updated_at
		) VALUES (?, ?, ?, ?, now(), now())
		ON CONFLICT (team_id, property_uri) DO UPDATE SET
			permission_level = excluded.permission_level,
			last_seen_at = excluded.last_seen_at,
			updated_at = now()
	`, input.TeamID, propertyURI, strings.TrimSpace(input.PermissionLevel), input.SeenAt.UTC())
	if err != nil {
		return fmt.Errorf("upsert Google Search Console property: %w", err)
	}
	return nil
}

func (s *Store) GetGoogleSearchConsoleProperty(ctx context.Context, teamID uuid.UUID, propertyURI string) (*GoogleSearchConsoleProperty, error) {
	var property GoogleSearchConsoleProperty
	err := s.db.QueryRowContext(ctx, `
		SELECT team_id, property_uri, permission_level, last_seen_at, created_at, updated_at
		FROM google_search_console_properties
		WHERE team_id = ? AND property_uri = ?
		LIMIT 1
	`, teamID, strings.TrimSpace(propertyURI)).Scan(
		&property.TeamID,
		&property.URI,
		&property.PermissionLevel,
		&property.LastSeenAt,
		&property.CreatedAt,
		&property.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get Google Search Console property: %w", err)
	}
	return &property, nil
}

// UpsertGoogleSearchConsoleSiteMapping seeds a mapping without a provider grant.
// User requests must use UpsertGoogleSearchConsoleSiteMappingWithAudit.
func (s *Store) UpsertGoogleSearchConsoleSiteMapping(ctx context.Context, input GoogleSearchConsoleSiteMappingInput) error {
	return s.saveGoogleSearchConsoleMapping(ctx, input, nil)
}

func (s *Store) UpsertGoogleSearchConsoleSiteMappingWithAudit(ctx context.Context, input GoogleSearchConsoleSiteMappingInput, audit AuditEntryParams) error {
	return s.saveGoogleSearchConsoleMapping(ctx, input, &audit)
}

var ErrGoogleSearchConsolePropertyUnavailable = errors.New("search console property is unavailable for this team")

func (s *Store) saveGoogleSearchConsoleMapping(ctx context.Context, input GoogleSearchConsoleSiteMappingInput, audit *AuditEntryParams) error {
	propertyURI := strings.TrimSpace(input.PropertyURI)
	if propertyURI == "" {
		return fmt.Errorf("property uri is required")
	}
	if input.MappedAt.IsZero() {
		input.MappedAt = time.Now().UTC()
	}

	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	previous, err := s.googleSearchConsoleMappingForChange(ctx, input.SiteID, input.TeamID, audit, propertyURI)
	if err != nil {
		return err
	}
	return s.Transact(ctx, func(tx *sql.Tx) error {
		// A site admin can map a known property without listing the team's
		// account. Check the current list before changing any sync progress.
		if audit != nil {
			var available bool
			if err := tx.QueryRowContext(ctx, `
				SELECT EXISTS (SELECT 1 FROM google_search_console_properties WHERE team_id = ? AND property_uri = ?)
			`, input.TeamID, propertyURI).Scan(&available); err != nil {
				return fmt.Errorf("validate Google Search Console property: %w", err)
			}
			if !available {
				return ErrGoogleSearchConsolePropertyUnavailable
			}
		}
		if previous == nil || previous.PropertyURI != propertyURI {
			// The scheduler treats a committed mapping without state as due.
			// Do not carry any coverage, manual flag or retry across mappings.
			if err := deleteGoogleSearchConsoleSyncState(ctx, tx, input.SiteID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO google_search_console_site_mappings (
					site_id, team_id, property_uri, mapped_by_user_id, mapped_at, revision
				) VALUES (?, ?, ?, ?, ?, uuid())
				ON CONFLICT (site_id) DO UPDATE SET
					team_id = excluded.team_id,
					property_uri = excluded.property_uri,
					mapped_by_user_id = excluded.mapped_by_user_id,
					mapped_at = excluded.mapped_at,
					updated_at = now(),
					revision = excluded.revision
			`, input.SiteID, input.TeamID, propertyURI, nullableUUID(input.MappedBy), input.MappedAt.UTC()); err != nil {
				return fmt.Errorf("upsert Google Search Console site mapping: %w", err)
			}
		}
		if audit != nil {
			return appendAuditEntryTx(ctx, tx, *audit)
		}
		return nil
	})
}

// Called under lifecycleMu so a transfer or another save cannot change the
// owner or the previous URI between building the audit and committing it.
func (s *Store) googleSearchConsoleMappingForChange(ctx context.Context, siteID, teamID uuid.UUID, audit *AuditEntryParams, next string) (*GoogleSearchConsoleSiteMapping, error) {
	owner, err := s.querySiteTenantID(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if owner != teamID || (audit != nil && audit.TeamID != owner) {
		return nil, ErrActiveTenantChanged
	}
	previous, err := s.GetGoogleSearchConsoleSiteMappingForTeam(ctx, siteID, teamID)
	if err != nil {
		return nil, err
	}
	if audit != nil {
		conn, err := s.GetGoogleSearchConsoleConnection(ctx, teamID)
		if err != nil {
			return nil, err
		}
		if conn == nil || !conn.Connected {
			return nil, ErrGoogleSearchConsoleMappingChanged
		}
		if audit.Details == "" {
			old := ""
			if previous != nil {
				old = previous.PropertyURI
			}
			audit.Details = "old_property_uri=" + old + ";new_property_uri=" + next
		}
	}
	return previous, nil
}

// Only current owners may use a mapping, even if legacy rows survived a move.
const googleSearchConsoleMappingsSQL = `
	FROM google_search_console_site_mappings m
	JOIN site_tenants st ON st.site_id = m.site_id AND st.tenant_id = m.team_id`

func (s *Store) GetGoogleSearchConsoleSiteMapping(ctx context.Context, siteID uuid.UUID) (*GoogleSearchConsoleSiteMapping, error) {
	var mapping GoogleSearchConsoleSiteMapping
	var mappedByRaw sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT m.site_id, m.team_id, m.property_uri, CAST(m.mapped_by_user_id AS VARCHAR),
			m.mapped_at, m.created_at, m.updated_at, m.revision
		`+googleSearchConsoleMappingsSQL+`
		WHERE m.site_id = ?
		LIMIT 1
	`, siteID).Scan(
		&mapping.SiteID,
		&mapping.TeamID,
		&mapping.PropertyURI,
		&mappedByRaw,
		&mapping.MappedAt,
		&mapping.CreatedAt,
		&mapping.UpdatedAt,
		&mapping.Revision,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get Google Search Console site mapping: %w", err)
	}
	if mappedByRaw.Valid && strings.TrimSpace(mappedByRaw.String) != "" {
		if id, err := uuid.Parse(mappedByRaw.String); err == nil {
			mapping.MappedBy = id
		}
	}
	return &mapping, nil
}

func (s *Store) GetGoogleSearchConsoleSiteMappingForTeam(ctx context.Context, siteID, teamID uuid.UUID) (*GoogleSearchConsoleSiteMapping, error) {
	mapping, err := s.GetGoogleSearchConsoleSiteMapping(ctx, siteID)
	if err != nil || mapping == nil || mapping.TeamID != teamID {
		return nil, err
	}
	return mapping, nil
}

func (s *Store) DeleteGoogleSearchConsoleSiteMapping(ctx context.Context, siteID uuid.UUID) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	return s.Transact(ctx, func(tx *sql.Tx) error {
		return deleteGoogleSearchConsoleSiteMapping(ctx, tx, siteID)
	})
}

func (s *Store) DeleteGoogleSearchConsoleSiteMappingWithAudit(ctx context.Context, siteID uuid.UUID, audit AuditEntryParams) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if _, err := s.googleSearchConsoleMappingForChange(ctx, siteID, audit.TeamID, &audit, ""); err != nil {
		return err
	}
	return s.Transact(ctx, func(tx *sql.Tx) error {
		if err := deleteGoogleSearchConsoleSiteMapping(ctx, tx, siteID); err != nil {
			return err
		}
		return appendAuditEntryTx(ctx, tx, audit)
	})
}

func (s *Store) TransferSiteTeamWithAudit(ctx context.Context, siteID, destinationTeamID uuid.UUID, clearSearchConsoleMapping bool, audits []AuditEntryParams) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	defer s.invalidateSiteTenantID(siteID)
	return s.Transact(ctx, func(tx *sql.Tx) error {
		return transferSiteTeamWithAuditTx(ctx, tx, siteID, destinationTeamID, clearSearchConsoleMapping, audits)
	})
}

func transferSiteTeamWithAuditTx(ctx context.Context, tx *sql.Tx, siteID, destinationTeamID uuid.UUID, clearSearchConsoleMapping bool, audits []AuditEntryParams) error {
	if err := updateSiteTenant(ctx, tx, siteID, destinationTeamID); err != nil {
		return err
	}
	if clearSearchConsoleMapping {
		if err := deleteGoogleSearchConsoleSiteMapping(ctx, tx, siteID); err != nil {
			return err
		}
	}
	for _, audit := range audits {
		if err := appendAuditEntryTx(ctx, tx, audit); err != nil {
			return err
		}
	}
	return nil
}

func deleteGoogleSearchConsoleSiteMapping(ctx context.Context, exec sqlExecContext, siteID uuid.UUID) error {
	if err := deleteGoogleSearchConsoleSyncState(ctx, exec, siteID); err != nil {
		return err
	}
	if _, err := exec.ExecContext(ctx, "DELETE FROM google_search_console_site_mappings WHERE site_id = ?", siteID); err != nil {
		return fmt.Errorf("delete Google Search Console site mapping: %w", err)
	}
	return nil
}

func deleteGoogleSearchConsoleSyncState(ctx context.Context, exec sqlExecContext, siteID uuid.UUID) error {
	if _, err := exec.ExecContext(ctx, "DELETE FROM google_search_console_sync_state WHERE site_id = ?", siteID); err != nil {
		return fmt.Errorf("delete Google Search Console sync state: %w", err)
	}
	return nil
}

var ErrGoogleSearchConsoleMappingChanged = errors.New("search console mapping or connection changed")

// WakeGoogleSearchConsole coalesces mapping and continuation signals. The
// durable mapping and pending state remain authoritative across a restart.
func (m *TenantStoreManager) WakeGoogleSearchConsole() {
	select {
	case m.searchConsoleWake <- struct{}{}:
	default:
	}
}

func (m *TenantStoreManager) GoogleSearchConsoleWake() <-chan struct{} {
	return m.searchConsoleWake
}

// ClaimGoogleSearchConsoleImport prevents simultaneous imports from racing to
// overwrite the same day. A replacement mapping can start immediately, even
// when the old provider call is still blocked.
func (m *TenantStoreManager) ClaimGoogleSearchConsoleImport(revision uuid.UUID) (release func(), claimed bool) {
	if _, running := m.searchConsoleImports.LoadOrStore(revision, struct{}{}); running {
		return nil, false
	}
	return func() { m.searchConsoleImports.Delete(revision) }, true
}

// WithGoogleSearchConsoleMapping serializes a local write with mapping, grant
// and ownership changes. Never make provider requests inside the callback.
func (s *Store) WithGoogleSearchConsoleMapping(ctx context.Context, mapping GoogleSearchConsoleSiteMapping, write func() error) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	var current bool
	if err := s.db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 `+googleSearchConsoleMappingsSQL+`
			JOIN google_search_console_connections c ON c.team_id = m.team_id AND c.connected
			WHERE m.site_id = ? AND m.team_id = ? AND m.property_uri = ? AND m.revision = ?)
	`, mapping.SiteID, mapping.TeamID, mapping.PropertyURI, mapping.Revision).Scan(&current); err != nil {
		return fmt.Errorf("validate Search Console mapping: %w", err)
	}
	if !current {
		return ErrGoogleSearchConsoleMappingChanged
	}
	return write()
}

// RequestGoogleSearchConsoleSync records the manual request only for the
// exact mapping the site manager was authorized to refresh.
func (s *Store) RequestGoogleSearchConsoleSync(ctx context.Context, mapping GoogleSearchConsoleSiteMapping, audit AuditEntryParams) error {
	return s.WithGoogleSearchConsoleMapping(ctx, mapping, func() error {
		if audit.TeamID != mapping.TeamID {
			return ErrActiveTenantChanged
		}
		return s.Transact(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO google_search_console_sync_state (site_id, team_id)
				VALUES (?, ?) ON CONFLICT (site_id, scope) DO NOTHING
			`, mapping.SiteID, mapping.TeamID); err != nil {
				return fmt.Errorf("initialize Web sync state: %w", err)
			}
			// A stopped AI report needs a manager's explicit retry after a fix.
			// Preserve both scopes' coverage, checkpoints and quota deadlines.
			result, err := tx.ExecContext(ctx, `
				UPDATE google_search_console_sync_state
				SET state = 'pending', manual = true, last_attempt_at = now(), updated_at = now(),
					last_error_category = '', next_retry_at = NULL
				WHERE site_id = ? AND team_id = ? AND (scope = 'overall' OR state = 'needs_attention')
					AND (next_retry_at IS NULL OR next_retry_at <= now())
			`, mapping.SiteID, mapping.TeamID)
			if err != nil {
				return fmt.Errorf("request Search Console sync: %w", err)
			}
			if count, err := result.RowsAffected(); err != nil || count == 0 {
				return err
			}
			return appendAuditEntryTx(ctx, tx, audit)
		})
	})
}

func (s *Store) UpsertGoogleSearchConsoleSyncState(ctx context.Context, input GoogleSearchConsoleSyncStateInput) error {
	return upsertGoogleSearchConsoleSyncState(ctx, s.db, input)
}

func (s *Store) UpsertGoogleSearchConsoleSyncStateWithAudit(ctx context.Context, input GoogleSearchConsoleSyncStateInput, audit AuditEntryParams) error {
	return s.Transact(ctx, func(tx *sql.Tx) error {
		if err := upsertGoogleSearchConsoleSyncState(ctx, tx, input); err != nil {
			return err
		}
		return appendAuditEntryTx(ctx, tx, audit)
	})
}

func upsertGoogleSearchConsoleSyncState(ctx context.Context, exec sqlExecContext, input GoogleSearchConsoleSyncStateInput) error {
	if input.SiteID == uuid.Nil {
		return fmt.Errorf("site id is required")
	}
	if input.TeamID == uuid.Nil {
		return fmt.Errorf("team id is required")
	}
	state := strings.TrimSpace(input.State)
	if state == "" {
		state = "idle"
	}
	_, err := exec.ExecContext(ctx, `
		INSERT INTO google_search_console_sync_state (
			site_id, team_id, scope, state, imported_start_date, imported_end_date,
			last_success_at, last_attempt_at, last_error_category, next_retry_at,
			manual, totals_backfilled_property_uri, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, now())
		ON CONFLICT (site_id, scope) DO UPDATE SET
			team_id = excluded.team_id,
			state = excluded.state,
			imported_start_date = excluded.imported_start_date,
			imported_end_date = excluded.imported_end_date,
			last_success_at = excluded.last_success_at,
			last_attempt_at = excluded.last_attempt_at,
			last_error_category = excluded.last_error_category,
			next_retry_at = excluded.next_retry_at,
			manual = excluded.manual,
			totals_backfilled_property_uri = COALESCE(
				NULLIF(excluded.totals_backfilled_property_uri, ''),
				google_search_console_sync_state.totals_backfilled_property_uri
			),
			updated_at = now()
	`,
		input.SiteID,
		input.TeamID,
		cmp.Or(input.Scope, SearchConsoleScopeOverall),
		state,
		nullableTimePtr(input.ImportedStartDate),
		nullableTimePtr(input.ImportedEndDate),
		nullableTimePtr(input.LastSuccessAt),
		nullableTimePtr(input.LastAttemptAt),
		strings.TrimSpace(input.LastErrorCategory),
		nullableTimePtr(input.NextRetryAt),
		input.Manual,
		strings.TrimSpace(input.TotalsBackfilledPropertyURI),
	)
	if err != nil {
		return fmt.Errorf("upsert Google Search Console sync state: %w", err)
	}
	return nil
}

func (s *Store) GetGoogleSearchConsoleSyncState(ctx context.Context, siteID uuid.UUID) (*GoogleSearchConsoleSyncState, error) {
	return s.GetGoogleSearchConsoleScopeSyncState(ctx, siteID, SearchConsoleScopeOverall)
}

func (s *Store) GetGoogleSearchConsoleScopeSyncState(ctx context.Context, siteID uuid.UUID, scope string) (*GoogleSearchConsoleSyncState, error) {
	var state GoogleSearchConsoleSyncState
	var importedStart, importedEnd, lastSuccess, lastAttempt, nextRetry sql.NullTime
	err := s.db.QueryRowContext(ctx, `
		SELECT ss.site_id, ss.team_id, ss.state, imported_start_date, imported_end_date,
			last_success_at, last_attempt_at, last_error_category, next_retry_at,
			manual, COALESCE(totals_backfilled_property_uri, ''), ss.updated_at
		`+googleSearchConsoleMappingsSQL+`
		JOIN google_search_console_sync_state ss ON ss.site_id = m.site_id AND ss.team_id = m.team_id
		WHERE m.site_id = ? AND ss.scope = ?
		LIMIT 1
	`, siteID, scope).Scan(
		&state.SiteID,
		&state.TeamID,
		&state.State,
		&importedStart,
		&importedEnd,
		&lastSuccess,
		&lastAttempt,
		&state.LastErrorCategory,
		&nextRetry,
		&state.Manual,
		&state.TotalsBackfilledPropertyURI,
		&state.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get Google Search Console sync state: %w", err)
	}
	// Older aggregate clients also recognize quota_exceeded.
	if state.LastErrorCategory != "" && state.LastErrorCategory != "quota_exceeded" {
		state.LastErrorCategory = string(searchconsole.SafeCategory(searchconsole.ErrorCategory(state.LastErrorCategory)))
	}
	state.ImportedStartDate = nullableTimeValue(importedStart)
	state.ImportedEndDate = nullableTimeValue(importedEnd)
	state.LastSuccessAt = nullableTimeValue(lastSuccess)
	state.LastAttemptAt = nullableTimeValue(lastAttempt)
	state.NextRetryAt = nullableTimeValue(nextRetry)
	return &state, nil
}

func (s *Store) PruneGoogleSearchConsoleErrorMessages(ctx context.Context, before time.Time) (int64, error) {
	if before.IsZero() {
		return 0, fmt.Errorf("search console error retention cutoff is required")
	}
	auditResult, err := s.db.ExecContext(ctx, `
			UPDATE instance_audit_log
			SET details = `+auditDetailsSQL+`
			WHERE action = 'google_search_console.sync_failed'
				AND created_at < ?
				AND (strpos(details, ';error_message=') > 0 OR strpos(details, ';provider_reason=') > 0)
	`, before.UTC())
	if err != nil {
		return 0, fmt.Errorf("prune retained Google Search Console audit errors: %w", err)
	}
	pruned, err := auditResult.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("count pruned Google Search Console audit errors: %w", err)
	}
	return pruned, nil
}

func (s *Store) ListGoogleSearchConsoleSyncCandidates(ctx context.Context, now time.Time, limit, offset int) ([]GoogleSearchConsoleSyncCandidate, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if limit <= 0 {
		limit = 25
	}
	recurringBefore := now.UTC().Add(-24 * time.Hour)
	rows, err := s.db.QueryContext(ctx, `
		SELECT
			m.revision,
			m.site_id,
			m.team_id,
			report.scope,
			COALESCE(ss.state, 'idle') AS state,
			ss.last_success_at,
			ss.next_retry_at,
			COALESCE(ss.manual, false) AS manual
		`+googleSearchConsoleMappingsSQL+`
		JOIN google_search_console_connections c
			ON c.team_id = m.team_id
			AND c.connected = true
		CROSS JOIN (VALUES ('overall'), ('generativeAi')) AS report(scope)
		LEFT JOIN google_search_console_sync_state ss
			ON ss.site_id = m.site_id AND ss.team_id = m.team_id AND ss.scope = report.scope
		-- Verify the property with its first Web import before scheduling AI.
		WHERE (report.scope = 'overall' OR EXISTS (
			SELECT 1 FROM google_search_console_sync_state web
			WHERE web.site_id = m.site_id AND web.team_id = m.team_id AND web.scope = 'overall'
				AND web.last_success_at IS NOT NULL
		)) AND (
			ss.site_id IS NULL
			OR ss.state = 'pending'
			OR (ss.state IN ('idle', 'failed') AND (ss.next_retry_at IS NULL OR ss.next_retry_at <= ?))
			OR (ss.state = 'succeeded' AND (ss.last_success_at IS NULL OR ss.last_success_at <= ?))
		)
		ORDER BY
			COALESCE(ss.manual, false) DESC,
			ss.last_attempt_at ASC NULLS FIRST,
			ss.next_retry_at ASC NULLS FIRST,
			ss.last_success_at ASC NULLS FIRST,
			m.site_id ASC, report.scope DESC
		LIMIT ? OFFSET ?
	`, now.UTC(), recurringBefore, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list Google Search Console sync candidates: %w", err)
	}
	defer rows.Close()

	var candidates []GoogleSearchConsoleSyncCandidate
	for rows.Next() {
		var candidate GoogleSearchConsoleSyncCandidate
		var lastSuccess, nextRetry sql.NullTime
		if err := rows.Scan(
			&candidate.Revision,
			&candidate.SiteID,
			&candidate.TeamID,
			&candidate.Scope,
			&candidate.State,
			&lastSuccess,
			&nextRetry,
			&candidate.Manual,
		); err != nil {
			return nil, fmt.Errorf("scan Google Search Console sync candidate: %w", err)
		}
		candidate.LastSuccessAt = nullableTimeValue(lastSuccess)
		candidate.NextRetryAt = nullableTimeValue(nextRetry)
		candidates = append(candidates, candidate)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read Google Search Console sync candidates: %w", err)
	}
	return candidates, nil
}

func (s *Store) GetGoogleSearchConsoleSystemStatus(ctx context.Context) (GoogleSearchConsoleSystemStatus, error) {
	var status GoogleSearchConsoleSystemStatus
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM google_search_console_connections WHERE connected = true`).Scan(&status.ConnectedTeams); err != nil {
		return status, fmt.Errorf("count Google Search Console connected teams: %w", err)
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) `+googleSearchConsoleMappingsSQL).Scan(&status.MappedSites); err != nil {
		return status, fmt.Errorf("count Google Search Console mapped sites: %w", err)
	}

	var lastSuccess, lastAttempt, nextRetry sql.NullTime
	if err := s.db.QueryRowContext(ctx, `
		SELECT
			COALESCE(SUM(CASE WHEN state = 'pending' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN state = 'running' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN state = 'failed' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN state = 'needs_attention' THEN 1 ELSE 0 END), 0),
			MAX(last_success_at),
			MAX(last_attempt_at),
			MIN(next_retry_at)
		`+googleSearchConsoleMappingsSQL+`
		JOIN google_search_console_sync_state ss ON ss.site_id = m.site_id AND ss.team_id = m.team_id
	`).Scan(
		&status.PendingSyncs,
		&status.RunningSyncs,
		&status.FailedSyncs,
		&status.NeedsAttentionSyncs,
		&lastSuccess,
		&lastAttempt,
		&nextRetry,
	); err != nil {
		return status, fmt.Errorf("summarize Google Search Console sync state: %w", err)
	}
	status.LastSuccessAt = nullableTimeValue(lastSuccess)
	status.LastAttemptAt = nullableTimeValue(lastAttempt)
	status.NextRetryAt = nullableTimeValue(nextRetry)
	return status, nil
}

func nullableTime(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return value.UTC()
}

func nullableTimePtr(value *time.Time) any {
	if value == nil || value.IsZero() {
		return nil
	}
	return value.UTC()
}

func nullableTimeValue(value sql.NullTime) *time.Time {
	if !value.Valid {
		return nil
	}
	out := value.Time.UTC()
	return &out
}
