package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/mail"
	"slices"
	"strings"
	"time"

	"github.com/duckdb/duckdb-go/v2"
	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/reporting"
)

var (
	ErrReportNotFound              = errors.New("report not found")
	ErrReportAccessRequired        = errors.New("report access required")
	ErrReportChanged               = errors.New("report changed during update")
	ErrReportNoRetryableDeliveries = errors.New("no failed report deliveries eligible for retry")
)

const MaxExternalReportRecipients = 25

type reportScanner interface {
	Scan(dest ...any) error
}

func scanReportDefinition(scanner reportScanner, extra ...any) (*api.ReportDefinition, error) {
	var report api.ReportDefinition
	var tenantID, ownerUserID, createdBy sql.NullString
	var scope, preset, siteMode, frequency, status string
	var weeklyDay, monthlyDay sql.NullInt64
	var nextRun sql.NullTime
	fields := make([]any, 0, 18+len(extra))
	fields = append(fields,
		&report.ID, &tenantID, &ownerUserID, &createdBy, &report.Name,
		&scope, &preset, &siteMode, &frequency, &report.Schedule.Timezone,
		&report.Schedule.LocalTime, &weeklyDay, &monthlyDay, &status,
		&report.ConsentVersion, &nextRun, &report.CreatedAt, &report.UpdatedAt,
	)
	if err := scanner.Scan(append(fields, extra...)...); err != nil {
		return nil, err
	}
	report.Scope = api.ReportScope(scope)
	report.Preset = api.ReportPreset(preset)
	report.SiteMode = api.ReportSiteMode(siteMode)
	report.Schedule.Frequency = api.ReportFrequency(frequency)
	report.Status = api.ReportStatus(status)
	if tenantID.Valid {
		value, err := uuid.Parse(tenantID.String)
		if err != nil {
			return nil, err
		}
		report.TenantID = &value
	}
	if ownerUserID.Valid {
		value, err := uuid.Parse(ownerUserID.String)
		if err != nil {
			return nil, err
		}
		report.OwnerUserID = &value
	}
	if createdBy.Valid {
		value, err := uuid.Parse(createdBy.String)
		if err != nil {
			return nil, err
		}
		report.CreatedBy = &value
	}
	if weeklyDay.Valid {
		value := int(weeklyDay.Int64)
		report.Schedule.WeeklyDay = &value
	}
	if monthlyDay.Valid {
		value := int(monthlyDay.Int64)
		report.Schedule.MonthlyDay = &value
	}
	if nextRun.Valid {
		value := nextRun.Time.UTC()
		report.NextRunAt = &value
	}
	return &report, nil
}

const reportDefinitionColumns = `rd.id, CAST(rd.tenant_id AS VARCHAR), CAST(rd.owner_user_id AS VARCHAR),
	       CAST(rd.created_by AS VARCHAR), rd.name, rd.scope, rd.preset, rd.site_mode,
	       rd.frequency, rd.timezone, rd.local_time, rd.weekly_day, rd.monthly_day,
	       rd.status, rd.consent_version, rd.next_run_at, rd.created_at, rd.updated_at`

const reportDefinitionSelect = "SELECT " + reportDefinitionColumns + " FROM report_definitions rd"

func (s *Store) ListReportDefinitions(ctx context.Context, userID uuid.UUID) ([]api.ReportDefinition, error) {
	query := `
		SELECT ` + reportDefinitionColumns + `,
		       coalesce(rd.owner_user_id = $1, false) OR lower(coalesce(tm.role, '')) IN ('owner', 'admin') AS can_manage
		FROM report_definitions rd
		LEFT JOIN tenant_members tm ON tm.tenant_id = rd.tenant_id AND tm.user_id = $1
		LEFT JOIN report_recipients subscriber ON subscriber.report_id = rd.id AND subscriber.user_id = $1
		WHERE (can_manage OR (rd.tenant_id IS NOT NULL AND subscriber.id IS NOT NULL))`
	args := []any{userID}
	if blocked := dashboardBlockedTeams(ctx); len(blocked) > 0 {
		query = "WITH blocked AS (SELECT unnest($2::UUID[]) AS id) " + query + " AND " + dashboardReportScope
		args = append(args, blocked)
	}
	reports := make([]api.ReportDefinition, 0)
	var managed []duckdb.UUID
	err := s.QueryList(ctx, query+" ORDER BY rd.created_at DESC", func(rows *sql.Rows) error {
		var canManage bool
		report, err := scanReportDefinition(rows, &canManage)
		if err != nil {
			return fmt.Errorf("scan report: %w", err)
		}
		if canManage {
			managed = append(managed, duckdb.UUID(report.ID))
		}
		reports = append(reports, *report)
		return nil
	}, args...)
	if err != nil {
		return nil, fmt.Errorf("list reports: %w", err)
	}
	if len(reports) != 0 {
		if err := s.loadReportRelations(ctx, reports, userID, managed); err != nil {
			return nil, err
		}
	}
	return reports, nil
}

func (s *Store) GetReportDefinition(ctx context.Context, reportID uuid.UUID) (*api.ReportDefinition, error) {
	report, err := scanReportDefinition(s.db.QueryRowContext(ctx, reportDefinitionSelect+" WHERE rd.id = ?", reportID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrReportNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get report: %w", err)
	}
	reports := []api.ReportDefinition{*report}
	if err := s.loadReportRelations(ctx, reports, uuid.Nil, []duckdb.UUID{duckdb.UUID(reportID)}); err != nil {
		return nil, err
	}
	return &reports[0], nil
}

// Load only the definitions already authorized by the caller. A subscriber
// can see their own address, managers can see all addresses for their reports.
func (s *Store) loadReportRelations(ctx context.Context, reports []api.ReportDefinition, viewer uuid.UUID, managed []duckdb.UUID) error {
	index := make(map[uuid.UUID]*api.ReportDefinition, len(reports))
	ids := make([]duckdb.UUID, len(reports))
	for i := range reports {
		report := &reports[i]
		report.Sites = []api.ReportSite{}
		report.Recipients = []api.ReportRecipient{}
		index[report.ID] = report
		ids[i] = duckdb.UUID(report.ID)
	}
	predicate, arg := " IN (SELECT unnest(?::UUID[]))", any(ids)
	outcomeOrder := " QUALIFY row_number() OVER (PARTITION BY report_id ORDER BY scheduled_for DESC) = 1"
	if len(reports) == 1 {
		// Keep point lookups cheap for the report editor and scheduler.
		predicate, arg = " = ?", reports[0].ID
		outcomeOrder = " ORDER BY scheduled_for DESC LIMIT 1"
	}
	if err := s.QueryList(ctx, `
		SELECT rds.report_id, s.id, s.domain
		FROM report_definition_sites rds
		JOIN sites s ON s.id = rds.site_id
		WHERE rds.report_id`+predicate+" ORDER BY s.domain", func(rows *sql.Rows) error {
		var id uuid.UUID
		var site api.ReportSite
		if err := rows.Scan(&id, &site.ID, &site.Domain); err != nil {
			return err
		}
		index[id].Sites = append(index[id].Sites, site)
		return nil
	}, arg); err != nil {
		return fmt.Errorf("list report sites: %w", err)
	}

	recipientArgs := []any{arg}
	recipientFilter := predicate
	if len(managed) == 0 {
		recipientFilter += " AND rr.user_id = ?"
		recipientArgs = append(recipientArgs, viewer)
	} else if len(managed) != len(reports) {
		recipientFilter += " AND (rr.user_id = ? OR rr.report_id IN (SELECT unnest(?::UUID[])))"
		recipientArgs = append(recipientArgs, viewer, managed)
	}
	if err := s.QueryList(ctx, `
		SELECT rr.report_id, rr.id, CAST(rr.user_id AS VARCHAR),
		       COALESCE(u.email, rr.external_email), rr.consent_version,
		       rr.confirmation_expires_at, rr.confirmation_sent_at,
		       COALESCE(rr.confirmation_error_code, ''), rr.confirmed_at, rr.opted_out_at
		FROM report_recipients rr
		LEFT JOIN users u ON u.id = rr.user_id
		WHERE rr.report_id`+recipientFilter+" ORDER BY COALESCE(u.email, rr.external_email)", func(rows *sql.Rows) error {
		var id uuid.UUID
		var recipient api.ReportRecipient
		var userID sql.NullString
		var recipientConsentVersion int
		var expiresAt, sentAt, confirmedAt, optedOut sql.NullTime
		var confirmationError string
		if err := rows.Scan(&id, &recipient.ID, &userID, &recipient.Email, &recipientConsentVersion,
			&expiresAt, &sentAt, &confirmationError, &confirmedAt, &optedOut); err != nil {
			return err
		}
		report := index[id]
		if userID.Valid {
			value, err := uuid.Parse(userID.String)
			if err != nil {
				return fmt.Errorf("parse report recipient user: %w", err)
			}
			recipient.UserID = &value
			recipient.Kind = api.ReportRecipientKindMember
			recipient.Status = api.ReportRecipientStatusConfirmed
		} else {
			recipient.Kind = api.ReportRecipientKindExternal
			recipient.Status = api.ReportRecipientStatusPending
			recipient.InvitationState = "pending"
			if sentAt.Valid {
				recipient.InvitationState = "sent"
			}
			if confirmationError != "" {
				recipient.InvitationState = "failed"
			}
			if expiresAt.Valid {
				value := expiresAt.Time.UTC()
				recipient.ConfirmationExpiresAt = &value
			}
			if confirmedAt.Valid {
				value := confirmedAt.Time.UTC()
				recipient.ConfirmedAt = &value
				if recipientConsentVersion == report.ConsentVersion {
					recipient.Status = api.ReportRecipientStatusConfirmed
				}
			}
		}
		if optedOut.Valid {
			value := optedOut.Time.UTC()
			recipient.OptedOutAt = &value
			recipient.Status = api.ReportRecipientStatusOptedOut
		}
		report.Recipients = append(report.Recipients, recipient)
		return nil
	}, recipientArgs...); err != nil {
		return fmt.Errorf("list report recipients: %w", err)
	}

	if err := s.QueryList(ctx, `
		SELECT report_id, id, status, scheduled_for, completed_at
		FROM report_runs
		WHERE report_id`+predicate+outcomeOrder, func(rows *sql.Rows) error {
		var id uuid.UUID
		var last api.ReportLastOutcome
		var completed sql.NullTime
		if err := rows.Scan(&id, &last.RunID, &last.Status, &last.ScheduledAt, &completed); err != nil {
			return err
		}
		if completed.Valid {
			value := completed.Time.UTC()
			last.CompletedAt = &value
		}
		index[id].LastOutcome = &last
		return nil
	}, arg); err != nil {
		return fmt.Errorf("get report outcome: %w", err)
	}
	return nil
}

const managedReport = `
	SELECT rd.id
	FROM report_definitions rd
	LEFT JOIN tenant_members tm ON tm.tenant_id = rd.tenant_id AND tm.user_id = ?
	WHERE rd.id = ?
	  AND (rd.owner_user_id = ? OR lower(COALESCE(tm.role, '')) IN ('owner', 'admin'))
`

func (s *Store) CanManageReport(ctx context.Context, reportID, userID uuid.UUID) (bool, error) {
	if allowed, err := s.dashboardReportAllowed(ctx, reportID); err != nil || !allowed {
		return false, err
	}
	var allowed bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS ("+managedReport+")", userID, reportID, userID).Scan(&allowed)
	return allowed, err
}

func (s *Store) CanViewReport(ctx context.Context, reportID, userID uuid.UUID) (bool, error) {
	if allowed, err := s.dashboardReportAllowed(ctx, reportID); err != nil || !allowed {
		return false, err
	}
	var count int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM report_definitions rd
		WHERE rd.id = ? AND (
			rd.owner_user_id = ?
			OR EXISTS (
				SELECT 1 FROM tenant_members tm
				WHERE tm.tenant_id = rd.tenant_id AND tm.user_id = ?
				  AND lower(tm.role) IN ('owner', 'admin')
			)
			OR EXISTS (SELECT 1 FROM report_recipients rr WHERE rr.report_id = rd.id AND rr.user_id = ?)
		)
	`, reportID, userID, userID, userID).Scan(&count)
	return count > 0, err
}

func normalizeReportRequest(req *api.CreateReportRequest, actorID uuid.UUID) {
	req.Name = strings.TrimSpace(req.Name)
	if req.SiteMode == "" {
		req.SiteMode = api.ReportSiteModeSelected
	}
	if req.Status == "" {
		req.Status = api.ReportStatusDraft
	}
	if req.Scope == api.ReportScopePersonal {
		req.TenantID = nil
		req.RecipientUserIDs = []uuid.UUID{actorID}
	}
	req.SiteIDs = uniqueUUIDs(req.SiteIDs)
	req.RecipientUserIDs = uniqueUUIDs(req.RecipientUserIDs)
	req.ExternalRecipientEmails = uniqueNormalizedEmails(req.ExternalRecipientEmails)
}

func validateReportRequest(req api.CreateReportRequest) error {
	if req.Name == "" || len(req.Name) > 120 {
		return fmt.Errorf("invalid report name")
	}
	if err := reporting.ValidateSchedule(req.Schedule); err != nil {
		return err
	}
	if req.Scope != api.ReportScopePersonal && req.Scope != api.ReportScopeTeam {
		return fmt.Errorf("invalid report scope")
	}
	if req.Scope == api.ReportScopeTeam && (req.TenantID == nil || *req.TenantID == uuid.Nil) {
		return fmt.Errorf("team report requires tenant")
	}
	if req.Preset != api.ReportPresetSiteSummary && req.Preset != api.ReportPresetPortfolioDigest && req.Preset != api.ReportPresetOpportunityBrief {
		return fmt.Errorf("invalid report preset")
	}
	if req.Status != api.ReportStatusDraft && req.Status != api.ReportStatusActive && req.Status != api.ReportStatusPaused {
		return fmt.Errorf("invalid report status")
	}
	if req.SiteMode != api.ReportSiteModeSelected && req.SiteMode != api.ReportSiteModeAllAccessible {
		return fmt.Errorf("invalid site mode")
	}
	if req.Preset != api.ReportPresetPortfolioDigest && len(req.SiteIDs) != 1 {
		return fmt.Errorf("preset requires exactly one site")
	}
	if req.Preset == api.ReportPresetOpportunityBrief && req.Schedule.Frequency == api.ReportFrequencyMonthly {
		return fmt.Errorf("opportunity brief does not support monthly cadence")
	}
	if req.Scope == api.ReportScopeTeam && req.SiteMode == api.ReportSiteModeAllAccessible {
		return fmt.Errorf("team reports require explicit sites")
	}
	if req.SiteMode == api.ReportSiteModeSelected && len(req.SiteIDs) == 0 {
		return fmt.Errorf("selected reports require sites")
	}
	if req.Scope != api.ReportScopeTeam && len(req.ExternalRecipientEmails) > 0 {
		return fmt.Errorf("external recipients require a team report")
	}
	if len(req.ExternalRecipientEmails) > MaxExternalReportRecipients {
		return fmt.Errorf("report supports at most %d external recipients", MaxExternalReportRecipients)
	}
	for _, email := range req.ExternalRecipientEmails {
		parsed, err := mail.ParseAddress(email)
		if err != nil || !strings.EqualFold(parsed.Address, email) {
			return fmt.Errorf("invalid external recipient email")
		}
	}
	if len(req.RecipientUserIDs) == 0 && len(req.ExternalRecipientEmails) == 0 {
		return fmt.Errorf("report requires recipients")
	}
	return nil
}

func uniqueNormalizedEmails(values []string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		normalized := strings.ToLower(strings.TrimSpace(value))
		if normalized != "" && !slices.Contains(result, normalized) {
			result = append(result, normalized)
		}
	}
	return result
}

func uniqueUUIDs(values []uuid.UUID) []uuid.UUID {
	result := make([]uuid.UUID, 0, len(values))
	for _, value := range values {
		if value != uuid.Nil && !slices.Contains(result, value) {
			result = append(result, value)
		}
	}
	return result
}

func (s *Store) CreateReportDefinition(ctx context.Context, actorID uuid.UUID, req api.CreateReportRequest, tokenSecret string) (*api.ReportDefinition, error) {
	normalizeReportRequest(&req, actorID)
	if err := validateReportRequest(req); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	var nextRun *time.Time
	if req.Status == api.ReportStatusActive {
		value, err := reporting.NextOccurrence(req.Schedule, now)
		if err != nil {
			return nil, err
		}
		nextRun = &value
	}

	reportID := uuid.New()
	var ownerUserID any
	var tenantID any
	if req.Scope == api.ReportScopePersonal {
		ownerUserID = actorID
	} else {
		tenantID = *req.TenantID
	}
	siteTenants := make(map[uuid.UUID]uuid.UUID, len(req.SiteIDs))
	for _, siteID := range req.SiteIDs {
		value, err := s.GetSiteTenantID(ctx, siteID)
		if err != nil {
			return nil, err
		}
		siteTenants[siteID] = value
	}

	err := s.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO report_definitions (
				id, tenant_id, owner_user_id, created_by, name, scope, preset, site_mode,
				frequency, timezone, local_time, weekly_day, monthly_day, status,
				consent_version, next_run_at, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?)
		`, reportID, tenantID, ownerUserID, actorID, req.Name, req.Scope, req.Preset, req.SiteMode,
			req.Schedule.Frequency, req.Schedule.Timezone, req.Schedule.LocalTime,
			nullableInt(req.Schedule.WeeklyDay), nullableInt(req.Schedule.MonthlyDay), req.Status,
			nextRun, now, now)
		if err != nil {
			return err
		}
		for _, siteID := range req.SiteIDs {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO report_definition_sites (id, report_id, site_id, tenant_id, created_at)
				VALUES (?, ?, ?, ?, ?)
			`, uuid.New(), reportID, siteID, siteTenants[siteID], now); err != nil {
				return err
			}
		}
		for _, userID := range req.RecipientUserIDs {
			recipientID := uuid.New()
			tokenHash := reporting.UnsubscribeTokenHash(reporting.UnsubscribeToken(tokenSecret, reportID, recipientID))
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO report_recipients (
					id, report_id, tenant_id, user_id, unsubscribe_token_hash, created_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?)
			`, recipientID, reportID, tenantID, userID, tokenHash, now, now); err != nil {
				return err
			}
		}
		for _, email := range req.ExternalRecipientEmails {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO report_recipients (
					id, report_id, tenant_id, external_email, external_locale,
					consent_version, created_at, updated_at
				) VALUES (?, ?, ?, ?, 'en', 1, ?, ?)
			`, uuid.New(), reportID, tenantID, email, now, now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("create report: %w", err)
	}
	return s.GetReportDefinition(ctx, reportID)
}

func nullableInt(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}

// MergeReportPatch preserves omitted fields for both authorization and storage.
func MergeReportPatch(current *api.ReportDefinition, patch api.UpdateReportRequest) api.CreateReportRequest {
	req := api.CreateReportRequest{
		Name: current.Name, Scope: current.Scope, TenantID: current.TenantID,
		Preset: current.Preset, SiteMode: current.SiteMode, Schedule: current.Schedule,
		Status: current.Status,
	}
	for _, site := range current.Sites {
		req.SiteIDs = append(req.SiteIDs, site.ID)
	}
	// Omitted fields keep the manager's selection, including unsubscribed members.
	for _, recipient := range current.Recipients {
		if recipient.UserID != nil {
			req.RecipientUserIDs = append(req.RecipientUserIDs, *recipient.UserID)
		}
		if recipient.Kind == api.ReportRecipientKindExternal {
			req.ExternalRecipientEmails = append(req.ExternalRecipientEmails, recipient.Email)
		}
	}
	if patch.Name != nil {
		req.Name = *patch.Name
	}
	if patch.Preset != nil {
		req.Preset = *patch.Preset
	}
	if patch.SiteMode != nil {
		req.SiteMode = *patch.SiteMode
	}
	if patch.SiteIDs != nil {
		req.SiteIDs = *patch.SiteIDs
	}
	if patch.RecipientUserIDs != nil {
		req.RecipientUserIDs = *patch.RecipientUserIDs
	}
	if patch.ExternalRecipientEmails != nil {
		req.ExternalRecipientEmails = *patch.ExternalRecipientEmails
	}
	if patch.Schedule != nil {
		req.Schedule = *patch.Schedule
	}
	if patch.Status != nil {
		req.Status = *patch.Status
	}
	return req
}

// Keep a report-specific digest and consent timestamps, without the address or its tokens.
const preserveRemovedReportOptOuts = `
	INSERT OR REPLACE INTO removed_report_opt_outs (report_id, tenant_id, address_digest, opted_out_at, confirmation_sent_at)
	SELECT rr.report_id, rr.tenant_id, sha256(rr.report_id::VARCHAR || ':' || lower(trim(COALESCE(rr.external_email, ?, u.email)))),
	       rr.opted_out_at, rr.confirmation_sent_at
	FROM report_recipients rr LEFT JOIN users u ON rr.user_id = u.id
	WHERE rr.tenant_id IS NOT NULL AND rr.opted_out_at IS NOT NULL`

// Keep the old address suppressed and honor the new address's own choice.
// Run after restoring the member ID, in the email change transaction.
func moveReportRecipientEmail(ctx context.Context, tx *sql.Tx, userID uuid.UUID, previous, email string) error {
	if _, err := tx.ExecContext(ctx, preserveRemovedReportOptOuts+` AND rr.user_id = ?`, previous, userID); err != nil {
		return err
	}
	// An existing external invitation owns its consent, links and history.
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM report_recipients
		WHERE user_id = ? AND report_id IN (
			SELECT report_id FROM report_recipients WHERE external_email = lower(?)
		)
	`, userID, email); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE report_recipients AS rr
		SET opted_out_at = COALESCE(rr.opted_out_at, o.opted_out_at),
		    confirmation_sent_at = o.confirmation_sent_at
		FROM removed_report_opt_outs o
		WHERE rr.user_id = ? AND rr.report_id = o.report_id
		  AND o.address_digest = sha256(o.report_id::VARCHAR || ':' || lower(?))
	`, userID, email); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `
		DELETE FROM removed_report_opt_outs
		WHERE address_digest = sha256(report_id::VARCHAR || ':' || lower(?))
		  AND report_id IN (SELECT report_id FROM report_recipients WHERE user_id = ?)
	`, email, userID)
	return err
}

// Match a removed address only within its original report. Session key
// rotation must not turn an unsubscribe into permission to send.
type removedReportOptOut struct {
	digest string
	at     sql.NullTime
	sentAt sql.NullTime
}

func removedReportOptOuts(ctx context.Context, db sqlQueryContext, reportID uuid.UUID, req api.CreateReportRequest) (map[string]removedReportOptOut, error) {
	if req.Scope != api.ReportScopeTeam {
		return nil, nil
	}
	var members, addresses any
	if len(req.RecipientUserIDs) > 0 {
		members = duckDBUUIDs(req.RecipientUserIDs)
	}
	if len(req.ExternalRecipientEmails) > 0 {
		addresses = req.ExternalRecipientEmails
	}
	rows, err := db.QueryContext(ctx, `
		WITH candidates AS (
			SELECT id::VARCHAR AS recipient, email FROM users WHERE id IN (SELECT unnest($2::UUID[]))
			UNION ALL
			SELECT email, email FROM unnest($3::VARCHAR[]) AS selected(email)
		)
		SELECT c.recipient, o.address_digest, o.opted_out_at, o.confirmation_sent_at
		FROM candidates c JOIN removed_report_opt_outs o
		  ON o.address_digest = sha256($1::UUID::VARCHAR || ':' || lower(trim(c.email)))
		WHERE o.report_id = $1
	`, reportID, members, addresses)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	matches := make(map[string]removedReportOptOut)
	for rows.Next() {
		var key string
		var optOut removedReportOptOut
		if err := rows.Scan(&key, &optOut.digest, &optOut.at, &optOut.sentAt); err != nil {
			return nil, err
		}
		matches[key] = optOut
	}
	return matches, rows.Err()
}

func (s *Store) ReportPreviewRecipientCounts(ctx context.Context, actorID uuid.UUID, current *api.ReportDefinition, req api.CreateReportRequest, externalAllowed bool) (int, int, error) {
	normalizeReportRequest(&req, actorID)
	if !externalAllowed {
		req.ExternalRecipientEmails = nil
	}
	if current == nil {
		return len(req.RecipientUserIDs), len(req.ExternalRecipientEmails), nil
	}
	removed, err := removedReportOptOuts(ctx, s.db, current.ID, req)
	if err != nil {
		return 0, 0, err
	}
	listed := make(map[string]api.ReportRecipient, len(current.Recipients))
	for _, recipient := range current.Recipients {
		if recipient.UserID != nil {
			listed[recipient.UserID.String()] = recipient
		} else {
			listed[strings.ToLower(recipient.Email)] = recipient
		}
	}
	confirmed, pending := 0, 0
	for _, userID := range req.RecipientUserIDs {
		key := userID.String()
		if listed[key].OptedOutAt == nil && !removed[key].at.Valid {
			confirmed++
		}
	}
	scopeChanged := ReportConsentScopeChanged(current, req)
	for _, email := range req.ExternalRecipientEmails {
		recipient := listed[email]
		if recipient.OptedOutAt != nil || removed[email].at.Valid {
			continue
		}
		if !scopeChanged && recipient.Status == api.ReportRecipientStatusConfirmed {
			confirmed++
		} else {
			pending++
		}
	}
	return confirmed, pending, nil
}

// PauseReportDefinition leaves recipient choices untouched, even if a member
// has since lost access to a site and can no longer be selected in an edit.
func (s *Store) PauseReportDefinition(ctx context.Context, actorID, reportID uuid.UUID) (*api.ReportDefinition, error) {
	var paused uuid.UUID
	err := s.db.QueryRowContext(ctx, `
		UPDATE report_definitions SET status = 'paused', next_run_at = NULL, updated_at = ?
		WHERE id IN (`+managedReport+`) RETURNING id
	`, time.Now().UTC(), actorID, reportID, actorID).Scan(&paused)
	if IsDuckDBTransactionConflict(err) {
		return nil, ErrReportChanged
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrReportNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.GetReportDefinition(ctx, paused)
}

func (s *Store) UpdateReportDefinition(ctx context.Context, actorID, reportID uuid.UUID, patch api.UpdateReportRequest, tokenSecret string) (*api.ReportDefinition, error) {
	current, err := s.GetReportDefinition(ctx, reportID)
	if err != nil {
		return nil, err
	}
	return s.UpdateReportDefinitionIfCurrent(ctx, actorID, current, patch, tokenSecret)
}

// UpdateReportDefinitionIfCurrent applies a patch only to the definition used for authorization.
func (s *Store) UpdateReportDefinitionIfCurrent(ctx context.Context, actorID uuid.UUID, current *api.ReportDefinition, patch api.UpdateReportRequest, tokenSecret string) (*api.ReportDefinition, error) {
	if current == nil {
		return nil, ErrReportNotFound
	}
	reportID := current.ID
	req := MergeReportPatch(current, patch)
	normalizeReportRequest(&req, actorID)
	if err := validateReportRequest(req); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	consentVersion := current.ConsentVersion
	if consentVersion <= 0 {
		consentVersion = 1
	}
	if ReportConsentScopeChanged(current, req) {
		consentVersion++
	}
	var nextRun *time.Time
	if req.Status == api.ReportStatusActive {
		value, err := reporting.NextOccurrence(req.Schedule, now)
		if err != nil {
			return nil, err
		}
		nextRun = &value
	}
	siteTenants := make(map[uuid.UUID]uuid.UUID, len(req.SiteIDs))
	for _, siteID := range req.SiteIDs {
		value, err := s.GetSiteTenantID(ctx, siteID)
		if err != nil {
			return nil, err
		}
		siteTenants[siteID] = value
	}

	// A recipient can decline after the handler matches their address to a member.
	var selectedMembers any
	if req.Scope == api.ReportScopeTeam && len(req.RecipientUserIDs) > 0 {
		selectedMembers = duckDBUUIDs(req.RecipientUserIDs)
	}
	err := s.Transact(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			UPDATE report_definitions
			SET name = ?, preset = ?, site_mode = ?, frequency = ?, timezone = ?, local_time = ?,
			    weekly_day = ?, monthly_day = ?, status = ?, consent_version = ?, next_run_at = ?, updated_at = ?
			WHERE id IN (`+managedReport+`) AND updated_at = ? AND NOT EXISTS (
				SELECT 1 FROM report_recipients rr
				JOIN users u ON lower(trim(u.email)) = rr.external_email
				WHERE rr.report_id = ? AND rr.opted_out_at IS NOT NULL
				  AND u.id IN (SELECT unnest(?::UUID[]))
			)
		`, req.Name, req.Preset, req.SiteMode, req.Schedule.Frequency, req.Schedule.Timezone,
			req.Schedule.LocalTime, nullableInt(req.Schedule.WeeklyDay), nullableInt(req.Schedule.MonthlyDay),
			req.Status, consentVersion, nextRun, now, actorID, reportID, actorID, current.UpdatedAt, reportID, selectedMembers)
		if err != nil {
			return err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if changed == 0 {
			return ErrReportChanged
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM report_definition_sites WHERE report_id = ?", reportID); err != nil {
			return err
		}
		for _, siteID := range req.SiteIDs {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO report_definition_sites (id, report_id, site_id, tenant_id, created_at)
				VALUES (?, ?, ?, ?, ?)
			`, uuid.New(), reportID, siteID, siteTenants[siteID], now); err != nil {
				return err
			}
		}
		for _, recipient := range current.Recipients {
			removeMember := recipient.UserID != nil && !slices.Contains(req.RecipientUserIDs, *recipient.UserID)
			removeExternal := recipient.Kind == api.ReportRecipientKindExternal && !slices.Contains(req.ExternalRecipientEmails, strings.ToLower(recipient.Email))
			if removeMember || removeExternal {
				// Read consent inside this transaction, including a decline since the edit began.
				if _, err := tx.ExecContext(ctx, preserveRemovedReportOptOuts+` AND rr.id = ?`, nil, recipient.ID); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, "DELETE FROM report_recipients WHERE id = ?", recipient.ID); err != nil {
					return err
				}
			}
		}
		if consentVersion != current.ConsentVersion {
			if _, err := tx.ExecContext(ctx, `
				UPDATE report_recipients
				SET consent_version = ?, confirmation_token_hash = NULL,
				    confirmation_expires_at = NULL,
				    confirmation_sent_at = CASE WHEN opted_out_at IS NOT NULL THEN confirmation_sent_at END,
				    confirmation_error_code = NULL, confirmed_at = NULL, updated_at = ?
				WHERE report_id = ? AND external_email IS NOT NULL
			`, consentVersion, now, reportID); err != nil {
				return err
			}
		}
		removed, err := removedReportOptOuts(ctx, tx, reportID, req)
		if err != nil {
			return err
		}
		for _, userID := range req.RecipientUserIDs {
			recipientID := uuid.New()
			tokenHash := reporting.UnsubscribeTokenHash(reporting.UnsubscribeToken(tokenSecret, reportID, recipientID))
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO report_recipients (
					id, report_id, tenant_id, user_id, unsubscribe_token_hash, opted_out_at, confirmation_sent_at, created_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (report_id, user_id) DO UPDATE SET
					opted_out_at = COALESCE(report_recipients.opted_out_at, excluded.opted_out_at),
					confirmation_sent_at = COALESCE(report_recipients.confirmation_sent_at, excluded.confirmation_sent_at),
					unsubscribe_token_hash = COALESCE(report_recipients.unsubscribe_token_hash, excluded.unsubscribe_token_hash),
					updated_at = excluded.updated_at
			`, recipientID, reportID, current.TenantID, userID, tokenHash, removed[userID.String()].at, removed[userID.String()].sentAt, now, now); err != nil {
				return err
			}
		}
		for _, email := range req.ExternalRecipientEmails {
			optOut := removed[email]
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO report_recipients (
					id, report_id, tenant_id, external_email, external_locale,
					consent_version, opted_out_at, confirmation_sent_at, created_at, updated_at
				) VALUES (?, ?, ?, ?, 'en', ?, ?, ?, ?, ?)
				ON CONFLICT (report_id, external_email) DO UPDATE SET updated_at = excluded.updated_at
			`, uuid.New(), reportID, current.TenantID, email, consentVersion, optOut.at, optOut.sentAt, now, now); err != nil {
				return err
			}
		}
		// The new recipient now owns the opt-out and can personally reverse it.
		for _, match := range removed {
			if _, err := tx.ExecContext(ctx, "DELETE FROM removed_report_opt_outs WHERE report_id = ? AND address_digest = ?", reportID, match.digest); err != nil {
				return err
			}
		}
		return nil
	})
	if IsDuckDBTransactionConflict(err) {
		return nil, ErrReportChanged
	}
	if err != nil {
		return nil, fmt.Errorf("update report: %w", err)
	}
	return s.GetReportDefinition(ctx, reportID)
}

// ReportConsentScopeChanged identifies edits that require fresh external confirmation.
func ReportConsentScopeChanged(current *api.ReportDefinition, next api.CreateReportRequest) bool {
	if current.Preset != next.Preset || current.SiteMode != next.SiteMode || current.Schedule.Frequency != next.Schedule.Frequency || len(current.Sites) != len(next.SiteIDs) {
		return true
	}
	for _, site := range current.Sites {
		if !slices.Contains(next.SiteIDs, site.ID) {
			return true
		}
	}
	return false
}

func (s *Store) DeleteReportDefinition(ctx context.Context, reportID uuid.UUID) error {
	return s.Transact(ctx, func(tx *sql.Tx) error {
		for _, query := range []string{
			"DELETE FROM report_deliveries WHERE report_id = ?",
			"DELETE FROM report_runs WHERE report_id = ?",
			"DELETE FROM removed_report_opt_outs WHERE report_id = ?",
			"DELETE FROM report_recipients WHERE report_id = ?",
			"DELETE FROM report_definition_sites WHERE report_id = ?",
			"DELETE FROM report_definitions WHERE id = ?",
		} {
			if _, err := tx.ExecContext(ctx, query, reportID); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) ListReportRuns(ctx context.Context, reportID uuid.UUID, limit int) ([]api.ReportRun, error) {
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, report_id, scheduled_for, period_start, period_end, status,
		       COALESCE(safe_error_code, ''), started_at, completed_at
		FROM report_runs
		WHERE report_id = ?
		ORDER BY scheduled_for DESC
		LIMIT ?
	`, reportID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	runs := make([]api.ReportRun, 0)
	for rows.Next() {
		var run api.ReportRun
		var started, completed sql.NullTime
		if err := rows.Scan(&run.ID, &run.ReportID, &run.ScheduledFor, &run.PeriodStart, &run.PeriodEnd,
			&run.Status, &run.SafeErrorCode, &started, &completed); err != nil {
			return nil, err
		}
		if started.Valid {
			value := started.Time.UTC()
			run.StartedAt = &value
		}
		if completed.Valid {
			value := completed.Time.UTC()
			run.CompletedAt = &value
		}
		run.Deliveries = []api.ReportDelivery{}
		runs = append(runs, run)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(runs) > 0 {
		if err := s.loadReportDeliveries(ctx, reportID, runs); err != nil {
			return nil, err
		}
	}
	return runs, nil
}

func (s *Store) loadReportDeliveries(ctx context.Context, reportID uuid.UUID, runs []api.ReportRun) error {
	index := make(map[uuid.UUID]*api.ReportRun, len(runs))
	ids := make([]duckdb.UUID, len(runs))
	for i := range runs {
		index[runs[i].ID] = &runs[i]
		ids[i] = duckdb.UUID(runs[i].ID)
	}
	return s.QueryList(ctx, `
		SELECT d.run_id, d.id, d.recipient_id, d.recipient_kind, CAST(rr.user_id AS VARCHAR),
		       COALESCE(u.email, rr.external_email, ''), d.status, d.attempt_count,
		       d.next_attempt_at, COALESCE(d.safe_error_code, ''), d.smtp_accepted_at
		FROM report_deliveries d
		LEFT JOIN report_recipients rr ON rr.id = d.recipient_id AND rr.report_id = d.report_id
		LEFT JOIN users u ON u.id = rr.user_id
		WHERE d.report_id = ? AND d.run_id IN (SELECT unnest(?::UUID[]))
		ORDER BY d.created_at
	`, func(rows *sql.Rows) error {
		var id uuid.UUID
		var delivery api.ReportDelivery
		var kind string
		var userID sql.NullString
		var nextAttempt, accepted sql.NullTime
		if err := rows.Scan(&id, &delivery.ID, &delivery.RecipientID, &kind, &userID, &delivery.RecipientEmail, &delivery.Status,
			&delivery.AttemptCount, &nextAttempt, &delivery.SafeErrorCode, &accepted); err != nil {
			return err
		}
		delivery.RecipientKind = api.ReportRecipientKind(kind)
		if userID.Valid {
			value, err := uuid.Parse(userID.String)
			if err != nil {
				return err
			}
			delivery.RecipientUserID = &value
		}
		if nextAttempt.Valid {
			value := nextAttempt.Time.UTC()
			delivery.NextAttemptAt = &value
		}
		if accepted.Valid {
			value := accepted.Time.UTC()
			delivery.SMTPAcceptedAt = &value
		}
		index[id].Deliveries = append(index[id].Deliveries, delivery)
		return nil
	}, reportID, ids)
}

func (s *Store) RetryReportRun(ctx context.Context, runID uuid.UUID, now time.Time) error {
	result, err := s.db.ExecContext(ctx, `
		UPDATE report_deliveries d
		SET status = 'queued', attempt_count = 0, next_attempt_at = ?, safe_error_code = NULL, updated_at = ?
		WHERE run_id = ? AND status = 'failed' AND `+reportDeliveryHasConsent, now.UTC(), now.UTC(), runID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrReportNoRetryableDeliveries
	}
	return s.FinalizeReportRun(ctx, runID, now)
}

func (s *Store) GetReportIDForRun(ctx context.Context, runID uuid.UUID) (uuid.UUID, error) {
	var reportID uuid.UUID
	if err := s.db.QueryRowContext(ctx, "SELECT report_id FROM report_runs WHERE id = ?", runID).Scan(&reportID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return uuid.Nil, ErrReportNotFound
		}
		return uuid.Nil, err
	}
	return reportID, nil
}

func (s *Store) OptOutReportRecipient(ctx context.Context, reportID, recipientID uuid.UUID, tokenHash string, now time.Time) error {
	return s.recordReportDecision(ctx, ErrReportNotFound, `
		UPDATE report_recipients
		SET opted_out_at = COALESCE(opted_out_at, ?), confirmation_token_hash = NULL,
		    confirmation_expires_at = NULL, confirmation_error_code = NULL, updated_at = ?
		WHERE id = ? AND report_id = ? AND unsubscribe_token_hash = ?
	`, now.UTC(), now.UTC(), recipientID, reportID, tokenHash)
}

func (s *Store) ResubscribeReportRecipient(ctx context.Context, reportID, userID uuid.UUID, now time.Time) error {
	return s.recordReportDecision(ctx, nil, `
		UPDATE report_recipients
		SET opted_out_at = NULL, updated_at = ?
		WHERE report_id = ? AND user_id = ? AND opted_out_at IS NOT NULL
	`, now.UTC(), reportID, userID)
}

func (s *Store) SetReportRecipientTokenHash(ctx context.Context, recipientID uuid.UUID, tokenHash string) error {
	return s.Exec(ctx, `
		UPDATE report_recipients
		SET unsubscribe_token_hash = ?, updated_at = ?
		WHERE id = ? AND (unsubscribe_token_hash IS NULL OR unsubscribe_token_hash <> ?)
	`, tokenHash, time.Now().UTC(), recipientID, tokenHash)
}

func (s *Store) EnsureReportNextRuns(ctx context.Context, now time.Time) error {
	rows, err := s.db.QueryContext(ctx, reportDefinitionSelect+`
		WHERE rd.status = 'active' AND rd.next_run_at IS NULL
	`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type update struct {
		id   uuid.UUID
		next time.Time
	}
	updates := make([]update, 0)
	for rows.Next() {
		report, err := scanReportDefinition(rows)
		if err != nil {
			return err
		}
		next, err := reporting.NextOccurrence(report.Schedule, now)
		if err != nil {
			return err
		}
		updates = append(updates, update{id: report.ID, next: next})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for _, value := range updates {
		if err := s.Exec(ctx, `UPDATE report_definitions SET next_run_at = ?, updated_at = ? WHERE id = ? AND status = 'active' AND next_run_at IS NULL`, value.next, now.UTC(), value.id); err != nil {
			return err
		}
	}
	return nil
}

// A personal report can span teams. Filter selected sites as well as
// team-owned and all-sites reports. The blocked CTE comes from this session.
const dashboardReportScope = `rd.site_mode <> 'all_accessible'
	AND (rd.tenant_id IS NULL OR rd.tenant_id NOT IN (SELECT id FROM blocked))
	AND NOT EXISTS (
		SELECT 1 FROM report_definition_sites rs
		LEFT JOIN site_tenants st ON st.site_id = rs.site_id
		WHERE rs.report_id = rd.id AND COALESCE(st.tenant_id, rs.tenant_id) IN (SELECT id FROM blocked)
	)`

func (s *Store) dashboardReportAllowed(ctx context.Context, reportID uuid.UUID) (bool, error) {
	blocked := dashboardBlockedTeams(ctx)
	if len(blocked) == 0 {
		return true, nil
	}
	var allowed bool
	err := s.db.QueryRowContext(ctx, `
		WITH blocked AS (SELECT unnest($2::UUID[]) AS id)
		SELECT EXISTS (
			SELECT 1 FROM report_definitions rd
			WHERE rd.id = $1 AND `+dashboardReportScope+`
		)`, reportID, blocked).Scan(&allowed)
	return allowed, err
}
