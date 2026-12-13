package takeout

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/database"
	"hitkeep/exportfmt"
)

type TakeoutService struct {
	store        *database.Store
	tenantStores *database.TenantStoreManager
	path         string
}

type ExportFile struct {
	File *os.File
	Info os.FileInfo
	Name string
}

func NewTakeoutService(store *database.Store, path string) *TakeoutService {
	return &TakeoutService{
		store: store,
		path:  path,
	}
}

func NewTakeoutServiceWithTenantStores(store *database.Store, tenantStores *database.TenantStoreManager, path string) *TakeoutService {
	return &TakeoutService{
		store:        store,
		tenantStores: tenantStores,
		path:         path,
	}
}

func (s *TakeoutService) ExportUserData(ctx context.Context, userID uuid.UUID, format string) (string, error) {
	plan, err := s.prepareTakeout(ctx, userID, uuid.Nil)
	if err != nil {
		return "", err
	}
	return s.exportData(ctx, plan, format)
}

// ExportSiteData exports active data for a site authorized by the caller.
func (s *TakeoutService) ExportSiteData(ctx context.Context, siteID uuid.UUID, format string) (string, error) {
	plan, err := s.prepareTakeout(ctx, uuid.Nil, siteID)
	if err != nil {
		return "", err
	}
	return s.exportData(ctx, plan, format)
}

var errTakeoutAccessChanged = errors.New("takeout site access or ownership changed")

type takeoutPlan struct {
	userID, siteID uuid.UUID
	sites          map[uuid.UUID]database.TakeoutSite
	sources        []takeoutStoreSource
}

func (s *TakeoutService) prepareTakeout(ctx context.Context, userID, siteID uuid.UUID) (*takeoutPlan, error) {
	sites, err := s.store.TakeoutSites(ctx, userID, siteID)
	if err != nil {
		return nil, fmt.Errorf("resolve takeout sites: %w", err)
	}
	if siteID != uuid.Nil && len(sites) != 1 {
		return nil, errTakeoutAccessChanged
	}
	sources, err := s.takeoutSourcesForSites(ctx, userID, sites)
	if err != nil {
		return nil, err
	}
	return &takeoutPlan{userID: userID, siteID: siteID, sites: sites, sources: sources}, nil
}

// Recheck all selected sites after the last COPY. New access elsewhere cannot
// broaden the file or invalidate a selection that is still authorized.
func (s *TakeoutService) validateTakeout(ctx context.Context, plan *takeoutPlan) error {
	current, err := s.store.TakeoutSites(ctx, plan.userID, plan.siteID)
	if err != nil {
		return fmt.Errorf("recheck takeout sites: %w", err)
	}
	for id, selected := range plan.sites {
		site, ok := current[id]
		if selected.Revision != uuid.Nil && selected != site {
			return database.ErrGoogleSearchConsoleMappingChanged
		}
		if !ok || site.TeamID != selected.TeamID {
			return errTakeoutAccessChanged
		}
	}
	return nil
}

func (s *TakeoutService) exportData(ctx context.Context, plan *takeoutPlan, format string) (string, error) {
	label, id := "site", plan.siteID
	if plan.userID != uuid.Nil {
		label, id = "user", plan.userID
	}
	if err := os.MkdirAll(s.path, 0o700); err != nil {
		return "", fmt.Errorf("failed to create export directory: %w", err)
	}
	format = exportfmt.Normalize(format, exportfmt.FormatXLSX)
	filename, err := s.privateFile(fmt.Sprintf("%s_takeout_%s_*.%s", label, id, format))
	if err != nil {
		return "", err
	}
	// Intermediate Parquet copies must use the final format's text rules.
	for i := range plan.sources {
		plan.sources[i].Source.Spreadsheet = format == exportfmt.FormatCSV || format == exportfmt.FormatXLSX
	}
	_, err = s.exportTakeoutFromSources(ctx, label, filename, format, exportfmt.DuckDBCopyOptions(format), plan.sources)
	if err == nil {
		err = s.validateTakeout(ctx, plan)
	}
	if err != nil {
		s.CleanupExportFile(filename)
		return "", err
	}
	return filename, nil
}

// Concurrent downloads must never overwrite a different authorization snapshot.
func (s *TakeoutService) privateFile(pattern string) (string, error) {
	file, err := os.CreateTemp(s.path, pattern)
	if err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}

func (s *TakeoutService) ExportQRCodeData(ctx context.Context, siteID, qrCodeID uuid.UUID, format string) (string, error) {
	if err := os.MkdirAll(s.path, 0755); err != nil {
		return "", fmt.Errorf("failed to create export directory: %w", err)
	}

	normalizedFormat := exportfmt.Normalize(format, exportfmt.FormatXLSX)
	filename := filepath.Join(s.path, fmt.Sprintf("qr_takeout_%s_%d.%s", qrCodeID, time.Now().Unix(), normalizedFormat))

	analyticsStore := s.store
	if s.tenantStores != nil {
		resolved, _, err := s.tenantStores.ResolveSiteStore(ctx, siteID)
		if err != nil {
			return "", fmt.Errorf("failed to resolve qr analytics store: %w", err)
		}
		analyticsStore = resolved
	}

	if analyticsStore == s.store {
		return s.exportQRCodeTakeoutFromStore(ctx, s.store, filename, normalizedFormat, exportfmt.DuckDBCopyOptions(normalizedFormat), siteID, qrCodeID, true, true)
	}

	tempFiles := []string{
		filepath.Join(s.path, fmt.Sprintf("qr_takeout_control_%d.parquet", time.Now().UnixNano())),
		filepath.Join(s.path, fmt.Sprintf("qr_takeout_analytics_%d.parquet", time.Now().UnixNano())),
	}
	defer func() {
		for _, tempFile := range tempFiles {
			_ = os.Remove(tempFile)
		}
	}()

	if _, err := s.exportQRCodeTakeoutFromStore(ctx, s.store, tempFiles[0], exportfmt.FormatParquet, exportfmt.DuckDBCopyOptions(exportfmt.FormatParquet), siteID, qrCodeID, true, false); err != nil {
		return "", err
	}
	if _, err := s.exportQRCodeTakeoutFromStore(ctx, analyticsStore, tempFiles[1], exportfmt.FormatParquet, exportfmt.DuckDBCopyOptions(exportfmt.FormatParquet), siteID, qrCodeID, false, true); err != nil {
		return "", err
	}

	query := buildTakeoutMergeQuery(tempFiles, filename, exportfmt.DuckDBCopyOptions(normalizedFormat))
	err := s.store.WithDuckDBSession(ctx, database.DuckDBSessionOptions{
		Excel: normalizedFormat == exportfmt.FormatXLSX,
	}, func(conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx, query)
		return err
	})
	if err != nil {
		return "", fmt.Errorf("failed to export qr data: %w", err)
	}
	return filename, nil
}

type takeoutQuerySource struct {
	WhereClause      string
	IncludeAnalytics bool
	IncludeControl   bool
	UserID           *uuid.UUID
	SearchConsole    []database.TakeoutSite
	Spreadsheet      bool
}

type takeoutStoreSource struct {
	Store  *database.Store
	Source takeoutQuerySource
}

func (s *TakeoutService) exportTakeoutFromSources(ctx context.Context, label, filename, normalizedFormat, duckFormat string, sources []takeoutStoreSource) (string, error) {
	if len(sources) == 0 {
		return s.exportTakeoutFromStore(ctx, s.store, label, filename, normalizedFormat, duckFormat, []takeoutQuerySource{{WhereClause: "FALSE"}})
	}
	if len(sources) == 1 {
		return s.exportTakeoutFromStore(ctx, sources[0].Store, label, filename, normalizedFormat, duckFormat, []takeoutQuerySource{sources[0].Source})
	}

	tempFiles := make([]string, 0, len(sources))
	defer func() {
		for _, tempFile := range tempFiles {
			_ = os.Remove(tempFile)
		}
	}()

	for _, source := range sources {
		tempFile, err := s.privateFile("takeout_merge_*.parquet")
		if err != nil {
			return "", err
		}
		tempFiles = append(tempFiles, tempFile)
		if _, err := s.exportTakeoutFromStore(ctx, source.Store, label, tempFile, exportfmt.FormatParquet, exportfmt.DuckDBCopyOptions(exportfmt.FormatParquet), []takeoutQuerySource{source.Source}); err != nil {
			return "", err
		}
	}
	if len(tempFiles) == 0 {
		return s.exportTakeoutFromStore(ctx, s.store, label, filename, normalizedFormat, duckFormat, []takeoutQuerySource{{WhereClause: "FALSE"}})
	}

	// Keep the private file's permissions instead of replacing it on success.
	query := buildTakeoutMergeQuery(tempFiles, filename, duckFormat+", USE_TMP_FILE false")
	err := s.store.WithDuckDBSession(ctx, database.DuckDBSessionOptions{
		Excel: normalizedFormat == exportfmt.FormatXLSX,
	}, func(conn *sql.Conn) error {
		if _, err := conn.ExecContext(ctx, query); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("failed to export %s data: %w", label, err)
	}

	return filename, nil
}

func (s *TakeoutService) exportTakeoutFromStore(ctx context.Context, store *database.Store, label, filename, normalizedFormat, duckFormat string, sources []takeoutQuerySource) (string, error) {
	query, args := buildTakeoutQuery(sources, filename, duckFormat)
	err := store.WithDuckDBSession(ctx, database.DuckDBSessionOptions{
		Excel: normalizedFormat == exportfmt.FormatXLSX,
	}, func(conn *sql.Conn) error {
		if _, err := conn.ExecContext(ctx, query, args...); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("failed to export %s data: %w", label, err)
	}

	return filename, nil
}

func (s *TakeoutService) takeoutSourcesForSites(ctx context.Context, actor uuid.UUID, selected map[uuid.UUID]database.TakeoutSite) ([]takeoutStoreSource, error) {
	var userID *uuid.UUID
	if actor != uuid.Nil {
		userID = &actor
	}
	ids := slices.Collect(maps.Keys(selected))
	if len(ids) > 0 && !s.tenantStores.TenantDataPlaneEnabled() {
		split, err := s.store.HasDefaultTenantSplit(ctx)
		if err != nil {
			return nil, err
		}
		if split {
			return nil, fmt.Errorf("tenant analytics data plane is unavailable for takeout")
		}
	}

	// Group by the logical store, including when multiple attached catalogs
	// share one DuckDB instance. Never look for analytics in a fallback store.
	byStore := make(map[*database.Store][]uuid.UUID)
	for _, id := range ids {
		store := s.store
		if s.tenantStores != nil {
			resolved, teamID, err := s.tenantStores.ResolveSiteStore(ctx, id)
			if err != nil {
				return nil, fmt.Errorf("failed to resolve analytics store for site %s: %w", id, err)
			}
			if selected[id].TeamID != teamID {
				return nil, errTakeoutAccessChanged
			}
			store = resolved
		}
		byStore[store] = append(byStore[store], id)
	}

	analytics := func(store *database.Store, sites []uuid.UUID) takeoutStoreSource {
		source := takeoutQuerySource{WhereClause: takeoutWhereClauseForSiteIDs(sites), IncludeAnalytics: true}
		for _, id := range sites {
			if m := selected[id]; m.Revision != uuid.Nil {
				source.SearchConsole = append(source.SearchConsole, m)
			}
		}
		return takeoutStoreSource{Store: store, Source: source}
	}
	if s.tenantStores == nil || (userID == nil && len(byStore[s.store]) != 0) ||
		(len(ids) == 0 && !s.tenantStores.TenantDataPlaneEnabled()) {
		source := analytics(s.store, ids)
		source.Source.IncludeControl = true
		source.Source.UserID = userID
		return []takeoutStoreSource{source}, nil
	}

	control := takeoutStoreSource{
		Store:  s.store,
		Source: takeoutQuerySource{WhereClause: takeoutWhereClauseForSiteIDs(ids), IncludeControl: true, UserID: userID},
	}
	sources := make([]takeoutStoreSource, 0, len(byStore)+1)
	if shared := byStore[s.store]; len(shared) > 0 {
		sources = append(sources, analytics(s.store, shared))
	}
	if userID != nil {
		sources = append(sources, control)
	}
	for store, sites := range byStore {
		if store != s.store {
			sources = append(sources, analytics(store, sites))
		}
	}
	if userID == nil {
		sources = append(sources, control)
	}
	return sources, nil
}

func (s *TakeoutService) CleanupExportFile(filename string) {
	if filename == "" {
		return
	}

	cleanedFile, ok := s.cleanExportPath(filename)
	if !ok {
		return
	}

	//nolint:gosec // cleaned path is constrained to a takeout export under the configured export directory.
	_ = os.Remove(cleanedFile)
}

func (s *TakeoutService) OpenExportFile(filename string) (*ExportFile, error) {
	cleanedFile, ok := s.cleanExportPath(filename)
	if !ok {
		return nil, fmt.Errorf("invalid takeout export path")
	}

	file, err := os.Open(cleanedFile) //nolint:gosec // cleaned path is constrained to a takeout export under the configured export directory.
	if err != nil {
		return nil, fmt.Errorf("open takeout export: %w", err)
	}

	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("stat takeout export: %w", err)
	}

	return &ExportFile{
		File: file,
		Info: info,
		Name: filepath.Base(cleanedFile),
	}, nil
}

func (s *TakeoutService) cleanExportPath(filename string) (string, bool) {
	cleanedFile := filepath.Clean(filename)
	base := filepath.Base(cleanedFile)
	if !strings.HasPrefix(base, "user_takeout_") && !strings.HasPrefix(base, "site_takeout_") && !strings.HasPrefix(base, "qr_takeout_") {
		return "", false
	}

	exportDir := filepath.Clean(s.path)
	rel, err := filepath.Rel(exportDir, cleanedFile)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return "", false
	}

	return cleanedFile, true
}

const takeoutHitSelect = "SELECT 'hit' AS record_type, h.*, v.visible_ms FROM hits h LEFT JOIN page_visible_time v USING (site_id, page_id)"

func buildTakeoutQuery(sources []takeoutQuerySource, filename, format string) (string, []any) {
	if len(sources) == 0 {
		sources = []takeoutQuerySource{{WhereClause: "FALSE"}}
	}

	var reports []string
	var args []any
	selects := make([]string, 0, len(sources)*12)
	for _, source := range sources {
		whereClause := source.WhereClause
		if whereClause == "" {
			whereClause = "FALSE"
		}
		includeAnalytics := source.IncludeAnalytics
		includeControl := source.IncludeControl
		if !includeAnalytics && !includeControl {
			includeAnalytics = true
			includeControl = true
		}
		if includeAnalytics {
			if len(source.SearchConsole) != 0 {
				query, params := searchConsoleTakeoutSelect(source.SearchConsole, source.Spreadsheet)
				reports = append(reports, query)
				args = append(args, params...)
			}
			selects = append(selects,
				takeoutHitSelect+" WHERE "+whereClause,
				fmt.Sprintf("SELECT 'event' as record_type, * FROM events WHERE %s", whereClause),
				fmt.Sprintf("SELECT 'web_vital' as record_type, * FROM web_vitals WHERE %s", whereClause),
				fmt.Sprintf("SELECT 'ai_fetch' as record_type, * FROM ai_fetches WHERE %s", whereClause),
				fmt.Sprintf("SELECT 'qr_code_open' as record_type, * FROM qr_code_opens WHERE %s", whereClause),
				fmt.Sprintf("SELECT 'goal' as record_type, * FROM goals WHERE %s", whereClause),
				fmt.Sprintf("SELECT 'funnel' as record_type, * FROM funnels WHERE %s", whereClause),
				fmt.Sprintf("SELECT 'imported_traffic' as record_type, * FROM imported_traffic_daily WHERE %s", whereClause),
				fmt.Sprintf("SELECT 'imported_dimension' as record_type, * FROM imported_dimension_daily WHERE %s", whereClause),
				fmt.Sprintf("SELECT 'imported_event' as record_type, * FROM imported_event_daily WHERE %s", whereClause),
				fmt.Sprintf("SELECT 'imported_event_dimension' as record_type, * FROM imported_event_dimensions_daily WHERE %s", whereClause),
				fmt.Sprintf("SELECT 'imported_event_property' as record_type, * FROM imported_event_properties_daily WHERE %s", whereClause),
			)
		}
		if includeControl {
			selects = append(selects,
				fmt.Sprintf("SELECT 'qr_code' AS record_type, * FROM qr_codes WHERE %s", whereClause),
				qrAssetTakeoutSelect(whereClause),
				fmt.Sprintf("SELECT 'qr_code_share_link' AS record_type, * FROM qr_code_share_links WHERE %s", whereClause),
				// Notes carry no author: takeout matches what the API and MCP expose.
				fmt.Sprintf("SELECT 'annotation' AS record_type, id, site_id, starts_at, ends_at, body, created_at FROM site_annotations WHERE %s", whereClause),
				fmt.Sprintf("SELECT 'saved_segment' AS record_type, id, site_id, name, filters, revision, created_at, updated_at FROM saved_segments WHERE %s", whereClause),
				opportunityTakeoutSelect(whereClause),
				aiRunTakeoutSelect(whereClause),
				webhookTakeoutSelect(whereClause),
				webhookSubscriptionTakeoutSelect(whereClause),
				webhookDeliveryTakeoutSelect(whereClause),
				webhookDeliveryAttemptTakeoutSelect(whereClause),
			)
			if source.UserID != nil && *source.UserID != uuid.Nil {
				selects = append(selects,
					socialIdentityTakeoutSelect(*source.UserID),
					reportDefinitionTakeoutSelect(*source.UserID),
					reportSiteTakeoutSelect(*source.UserID),
					reportRecipientTakeoutSelect(*source.UserID),
					reportRunTakeoutSelect(*source.UserID),
					reportDeliveryTakeoutSelect(*source.UserID),
				)
			}
		}
	}
	if len(selects) == 0 {
		selects = append(selects, "SELECT 'empty' as record_type WHERE FALSE")
	}

	// Keep report facts out of the existing wide UNION's duplicate elimination.
	// Each published cell already has unique dimensions.
	var body strings.Builder
	body.WriteString(strings.Join(selects, "\n\t\tUNION BY NAME\n\t\t"))
	for _, report := range reports {
		body.WriteString("\nUNION ALL BY NAME\n" + report)
	}
	return fmt.Sprintf("COPY (%s) TO '%s' (FORMAT %s, USE_TMP_FILE false);", body.String(), escapeTakeoutSQLString(filename), format), args
}

func socialIdentityTakeoutSelect(userID uuid.UUID) string {
	return fmt.Sprintf(`
		SELECT
			'social_identity' AS record_type,
			user_id,
			provider,
			subject,
			observed_email,
			linked_at,
			updated_at,
			last_used_at
		FROM social_identities
		WHERE user_id = '%s'
	`, userID)
}

func reportDefinitionTakeoutSelect(userID uuid.UUID) string {
	return fmt.Sprintf(`
		SELECT 'report_definition' AS record_type,
			rd.id, rd.tenant_id, rd.owner_user_id, rd.name, rd.scope, rd.preset,
			rd.site_mode, rd.frequency, rd.timezone, rd.local_time, rd.weekly_day,
			rd.monthly_day, rd.status, rd.consent_version, rd.next_run_at, rd.created_at, rd.updated_at
		FROM report_definitions rd
		WHERE rd.owner_user_id = '%[1]s'
		   OR EXISTS (SELECT 1 FROM report_recipients rr WHERE rr.report_id = rd.id AND rr.user_id = '%[1]s')
	`, userID)
}

func reportSiteTakeoutSelect(userID uuid.UUID) string {
	return fmt.Sprintf(`
		SELECT 'report_site' AS record_type, rds.report_id, rds.site_id, rds.created_at
		FROM report_definition_sites rds
		WHERE rds.report_id IN (
			SELECT rd.id FROM report_definitions rd
			WHERE rd.owner_user_id = '%[1]s'
			   OR EXISTS (SELECT 1 FROM report_recipients rr WHERE rr.report_id = rd.id AND rr.user_id = '%[1]s')
		)
	`, userID)
}

func reportRecipientTakeoutSelect(userID uuid.UUID) string {
	return fmt.Sprintf(`
		SELECT 'report_recipient' AS record_type, report_id, user_id, opted_out_at, created_at, updated_at
		FROM report_recipients WHERE user_id = '%s'
	`, userID)
}

func reportRunTakeoutSelect(userID uuid.UUID) string {
	return fmt.Sprintf(`
		SELECT 'report_run' AS record_type, rr.id, rr.report_id, rr.scheduled_for,
			rr.period_start, rr.period_end, rr.status, rr.safe_error_code,
			rr.started_at, rr.completed_at, rr.created_at, rr.updated_at
		FROM report_runs rr
		WHERE rr.report_id IN (
			SELECT rd.id FROM report_definitions rd
			WHERE rd.owner_user_id = '%[1]s'
			   OR EXISTS (SELECT 1 FROM report_recipients rc WHERE rc.report_id = rd.id AND rc.user_id = '%[1]s')
		)
	`, userID)
}

func reportDeliveryTakeoutSelect(userID uuid.UUID) string {
	return fmt.Sprintf(`
		SELECT 'report_delivery' AS record_type, d.id, d.report_id, d.run_id, d.recipient_id,
			d.recipient_kind, d.status, d.attempt_count, d.next_attempt_at,
			d.safe_error_code, d.smtp_accepted_at, d.created_at, d.updated_at
		FROM report_deliveries d
		JOIN report_recipients rr ON rr.id = d.recipient_id
		WHERE rr.user_id = '%s'
	`, userID)
}

func (s *TakeoutService) exportQRCodeTakeoutFromStore(ctx context.Context, store *database.Store, filename, normalizedFormat, duckFormat string, siteID, qrCodeID uuid.UUID, includeControl, includeAnalytics bool) (string, error) {
	query := buildQRCodeTakeoutQuery(filename, duckFormat, siteID, qrCodeID, includeControl, includeAnalytics)
	err := store.WithDuckDBSession(ctx, database.DuckDBSessionOptions{
		Excel: normalizedFormat == exportfmt.FormatXLSX,
	}, func(conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx, query)
		return err
	})
	if err != nil {
		return "", fmt.Errorf("failed to export qr data: %w", err)
	}
	return filename, nil
}

func buildQRCodeTakeoutQuery(filename, format string, siteID, qrCodeID uuid.UUID, includeControl, includeAnalytics bool) string {
	site := escapeTakeoutSQLString(siteID.String())
	qr := escapeTakeoutSQLString(qrCodeID.String())
	selects := []string{}
	if includeControl {
		selects = append(selects,
			fmt.Sprintf("SELECT 'qr_code' AS record_type, * FROM qr_codes WHERE site_id = '%s' AND id = '%s'", site, qr),
			qrAssetTakeoutSelect(fmt.Sprintf("site_id = '%s' AND qr_code_id = '%s'", site, qr)),
			fmt.Sprintf("SELECT 'qr_code_share_link' AS record_type, * FROM qr_code_share_links WHERE site_id = '%s' AND qr_code_id = '%s'", site, qr),
		)
	}
	if includeAnalytics {
		sessionScope := fmt.Sprintf("SELECT DISTINCT session_id FROM hits WHERE site_id = '%s' AND qr_code_id = '%s'", site, qr)
		selects = append(selects,
			fmt.Sprintf(takeoutHitSelect+" WHERE site_id = '%s' AND qr_code_id = '%s'", site, qr),
			fmt.Sprintf("SELECT 'qr_code_open' AS record_type, * FROM qr_code_opens WHERE site_id = '%s' AND qr_code_id = '%s'", site, qr),
			fmt.Sprintf("SELECT 'event' AS record_type, * FROM events WHERE site_id = '%s' AND session_id IN (%s)", site, sessionScope),
			fmt.Sprintf("SELECT 'web_vital' AS record_type, * FROM web_vitals WHERE site_id = '%s' AND session_id IN (%s)", site, sessionScope),
		)
	}
	if len(selects) == 0 {
		selects = append(selects, "SELECT 'empty' AS record_type WHERE FALSE")
	}
	return fmt.Sprintf(`
	COPY (
		%s
	) TO '%s' (FORMAT %s);
`, strings.Join(selects, "\n\t\tUNION BY NAME\n\t\t"), escapeTakeoutSQLString(filename), format)
}

func opportunityTakeoutSelect(whereClause string) string {
	return fmt.Sprintf(`
		SELECT
			'opportunity' AS record_type,
			id,
			team_id,
			site_id,
			kind,
			type_key,
			title_key,
			summary_key,
			action_key,
			digest_key,
			copy_params_json,
			impact_value,
			impact_label_key,
			confidence,
			score,
			score_breakdown_json,
			status,
			route_label_key,
			route_params_json,
			route_icon,
			detector_version,
			evidence_json,
			cited_evidence_ids_json,
			ai_run_id,
			generated_at,
			created_at,
			updated_at
		FROM opportunities
		WHERE %s
	`, whereClause)
}

func qrAssetTakeoutSelect(whereClause string) string {
	return fmt.Sprintf(`
		SELECT
			'qr_code_asset' AS record_type,
			qr_code_id,
			site_id,
			filename,
			content_type,
			byte_size,
			width,
			height,
			checksum,
			created_at,
			updated_at
		FROM qr_code_assets
		WHERE %s
	`, whereClause)
}

func aiRunTakeoutSelect(whereClause string) string {
	return fmt.Sprintf(`
		SELECT
			'ai_run' AS record_type,
			id,
			team_id,
			site_id,
			actor_id,
			actor_type,
			feature,
			provider,
			model,
			template_version,
			evidence_ids_json,
			input_hash,
			output_hash,
			input_tokens,
			output_tokens,
			total_tokens,
			tool_call_count,
			lifecycle_events_json,
			status,
			error_category,
			latency_ms,
			created_at
		FROM ai_runs
		WHERE %s
	`, whereClause)
}

func webhookTakeoutSelect(whereClause string) string {
	return fmt.Sprintf(`
		SELECT
			'webhook' AS record_type,
			id,
			site_id,
			name,
			description,
			enabled,
			created_at,
			updated_at
		FROM webhooks
		WHERE %s
	`, whereClause)
}

func webhookSubscriptionTakeoutSelect(whereClause string) string {
	return fmt.Sprintf(`
		SELECT
			'webhook_event_subscription' AS record_type,
			webhook_id,
			event_type
		FROM webhook_event_subscriptions
		WHERE webhook_id IN (SELECT id FROM webhooks WHERE %s)
	`, whereClause)
}

func webhookDeliveryTakeoutSelect(whereClause string) string {
	return fmt.Sprintf(`
		SELECT
			'webhook_delivery' AS record_type,
			id,
			event_id,
			webhook_id,
			site_id,
			event_type,
			webhook_name,
			status,
			attempt_count,
			next_attempt_at,
			last_attempt_at,
			completed_at,
			response_status,
			last_error_code,
			created_at,
			updated_at
		FROM webhook_deliveries
		WHERE webhook_id IN (SELECT id FROM webhooks WHERE %s)
	`, whereClause)
}

func webhookDeliveryAttemptTakeoutSelect(whereClause string) string {
	return fmt.Sprintf(`
		SELECT
			'webhook_delivery_attempt' AS record_type,
			id,
			delivery_id,
			site_id,
			attempt_number,
			status,
			response_status,
			error_code,
			started_at,
			completed_at,
			next_attempt_at
		FROM webhook_delivery_attempts
		WHERE delivery_id IN (
			SELECT id FROM webhook_deliveries
			WHERE webhook_id IN (SELECT id FROM webhooks WHERE %s)
		)
	`, whereClause)
}

func buildTakeoutMergeQuery(filenames []string, filename, format string) string {
	escapedFiles := make([]string, 0, len(filenames))
	for _, sourceFile := range filenames {
		escapedFiles = append(escapedFiles, fmt.Sprintf("'%s'", escapeTakeoutSQLString(sourceFile)))
	}
	return fmt.Sprintf(`
	COPY (
		SELECT * FROM read_parquet([%s], union_by_name = true)
	) TO '%s' (FORMAT %s);
`, strings.Join(escapedFiles, ", "), escapeTakeoutSQLString(filename), format)
}

func takeoutWhereClauseForSiteIDs(siteIDs []uuid.UUID) string {
	if len(siteIDs) == 0 {
		return "FALSE"
	}

	ids := make([]string, 0, len(siteIDs))
	for _, siteID := range siteIDs {
		ids = append(ids, fmt.Sprintf("'%s'", siteID))
	}
	return fmt.Sprintf("site_id IN (%s)", strings.Join(ids, ", "))
}

func escapeTakeoutSQLString(value string) string {
	return strings.ReplaceAll(value, "'", "''")
}
