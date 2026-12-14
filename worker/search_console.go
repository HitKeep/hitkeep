package worker

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"

	"hitkeep/database"
	"hitkeep/hklog"
	"hitkeep/searchconsole"
)

var ErrSearchConsoleSyncInProgress = errors.New("search console sync already running")

type SearchConsoleSyncWorker struct {
	tenantMgr *database.TenantStoreManager
	source    searchconsole.Client
	now       func() time.Time
	interval  time.Duration
	runLimit  int
}

type SearchConsoleSyncRunSummary struct {
	Attempted int
	Succeeded int
	Failed    int
}

const (
	searchConsoleSyncStageQuery         = "query"
	searchConsoleSyncStageImport        = "import"
	searchConsoleSyncStageOrchestration = "orchestration"
)

type searchConsoleSyncError struct {
	stage string
	err   error
}

func (e *searchConsoleSyncError) Error() string {
	if e == nil || e.err == nil {
		return "google search console sync failed"
	}
	return string(searchconsole.ClassifyError(e.err))
}

func (e *searchConsoleSyncError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.err
}

func SearchConsoleSyncLogValues(err error) []any {
	diagnostic := searchconsole.DiagnoseError(err)
	values := []any{
		"stage", searchConsoleSyncErrorStage(err),
		"category", diagnostic.Category,
	}
	switch {
	case errors.Is(err, context.Canceled):
		values = append(values, "error_kind", "canceled")
	case errors.Is(err, context.DeadlineExceeded):
		values = append(values, "error_kind", "timeout")
	}
	if diagnostic.HTTPStatus > 0 {
		values = append(values, "http_status", diagnostic.HTTPStatus)
	}
	return values
}

func searchConsoleSyncErrorStage(err error) string {
	if syncErr, ok := errors.AsType[*searchConsoleSyncError](err); ok && strings.TrimSpace(syncErr.stage) != "" {
		return syncErr.stage
	}
	return searchConsoleSyncStageOrchestration
}

func NewSearchConsoleSyncWorker(tenantMgr *database.TenantStoreManager, source searchconsole.Client) *SearchConsoleSyncWorker {
	return &SearchConsoleSyncWorker{tenantMgr: tenantMgr, source: source, now: time.Now, interval: 15 * time.Minute, runLimit: 25}
}

func (w *SearchConsoleSyncWorker) Start(ctx context.Context) {
	if w == nil || w.tenantMgr == nil || w.source == nil {
		hklog.LoggerFromContext(ctx).Debug("Search Console sync worker is not configured")
		return
	}
	interval, limit := w.startConfig()
	hklog.LoggerFromContext(ctx).Info("Search Console sync worker enabled", "interval", interval.String(), "limit", limit)
	w.runDueAndLog(ctx, limit, "Initial Search Console sync run")
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.runDueAndLog(ctx, limit, "Search Console sync run")
		}
	}
}

func (w *SearchConsoleSyncWorker) startConfig() (time.Duration, int) {
	interval := w.interval
	if interval <= 0 {
		interval = 15 * time.Minute
	}
	limit := w.runLimit
	if limit <= 0 {
		limit = 25
	}
	return interval, limit
}

func (w *SearchConsoleSyncWorker) runDueAndLog(ctx context.Context, limit int, label string) {
	summary, err := w.RunDue(ctx, limit)
	if err != nil {
		hklog.LoggerFromContext(ctx).Error(label+" failed", SearchConsoleSyncLogValues(err)...)
		return
	}
	if summary.Attempted > 0 {
		hklog.LoggerFromContext(ctx).Info(label+" completed", "attempted", summary.Attempted, "succeeded", summary.Succeeded, "failed", summary.Failed)
	}
}

const (
	searchConsoleRunDueTimeout        = time.Minute
	searchConsoleFailureRecordTimeout = 10 * time.Second
)

func (w *SearchConsoleSyncWorker) RunDue(ctx context.Context, limit int) (SearchConsoleSyncRunSummary, error) {
	ctx, cancel := context.WithTimeout(ctx, searchConsoleRunDueTimeout)
	defer cancel()
	if w == nil || w.tenantMgr == nil || w.source == nil {
		return SearchConsoleSyncRunSummary{}, fmt.Errorf("search console sync worker is not configured")
	}
	now := w.now().UTC()
	pruned, pruneErr := w.tenantMgr.Shared().PruneGoogleSearchConsoleErrorMessages(ctx, now.Add(-database.GoogleSearchConsoleErrorMessageRetention))
	if pruneErr != nil {
		hklog.LoggerFromContext(ctx).Error("Failed to prune retained Google Search Console error messages", SearchConsoleSyncLogValues(pruneErr)...)
	} else if pruned > 0 {
		hklog.LoggerFromContext(ctx).Info("Pruned retained Google Search Console error messages", "audit_entries", pruned)
	}
	candidates, err := w.tenantMgr.Shared().ListGoogleSearchConsoleSyncCandidates(ctx, now, limit)
	if err != nil {
		return SearchConsoleSyncRunSummary{}, err
	}
	var summary SearchConsoleSyncRunSummary
	for _, candidate := range candidates {
		err := w.ImportSiteRevision(ctx, candidate.SiteID, candidate.Revision)
		if errors.Is(err, ErrSearchConsoleSyncInProgress) || errors.Is(err, database.ErrGoogleSearchConsoleMappingChanged) {
			continue
		}
		summary.Attempted++
		if err != nil {
			summary.Failed++
			logValues := make([]any, 0, 14)
			logValues = append(logValues,
				"site_id", candidate.SiteID,
				"team_id", candidate.TeamID,
			)
			logValues = append(logValues, SearchConsoleSyncLogValues(err)...)
			hklog.LoggerFromContext(ctx).Warn("Search Console site sync failed", logValues...)
			continue
		}
		summary.Succeeded++
	}
	return summary, nil
}

func (w *SearchConsoleSyncWorker) ImportSite(ctx context.Context, siteID uuid.UUID) error {
	return w.ImportSiteRevision(ctx, siteID, uuid.Nil)
}

// ImportSiteRevision pins both scheduled and manual work to the mapping that
// queued it. A nil revision selects the current mapping for a direct import.
func (w *SearchConsoleSyncWorker) ImportSiteRevision(ctx context.Context, siteID, revision uuid.UUID) error {
	if w == nil || w.tenantMgr == nil || w.source == nil {
		return fmt.Errorf("search console sync worker is not configured")
	}
	shared := w.tenantMgr.Shared()
	mapping, err := shared.GetGoogleSearchConsoleSiteMapping(ctx, siteID)
	if err != nil {
		return err
	}
	if mapping == nil || (revision != uuid.Nil && revision != mapping.Revision) {
		return database.ErrGoogleSearchConsoleMappingChanged
	}
	release, claimed := w.tenantMgr.ClaimGoogleSearchConsoleImport(mapping.Revision)
	if !claimed {
		return ErrSearchConsoleSyncInProgress
	}
	defer release()

	var conn *database.GoogleSearchConsoleConnection
	var state *database.GoogleSearchConsoleSyncState
	if err := shared.WithGoogleSearchConsoleMapping(ctx, *mapping, func() error {
		conn, err = shared.GetGoogleSearchConsoleConnection(ctx, mapping.TeamID)
		if err != nil {
			return err
		}
		state, err = shared.GetGoogleSearchConsoleSyncState(ctx, siteID)
		if err != nil {
			return err
		}
		return appendSearchConsoleSyncStartedAudit(ctx, shared, *mapping)
	}); err != nil {
		return err
	}
	tenantStore, owner, err := w.tenantMgr.ResolveSiteStore(ctx, siteID)
	if err != nil {
		return err
	}
	if owner != mapping.TeamID {
		return database.ErrGoogleSearchConsoleMappingChanged
	}

	now := w.now().UTC()
	// A request can cross UTC midnight or an owner can shorten retention
	// while Google is responding. Narrow this run, never expand it in flight.
	var firstRetained time.Time
	checkRetention := func() error {
		site, err := shared.SiteRetentionForTenant(ctx, siteID, mapping.TeamID)
		if err != nil {
			return err
		}
		if site == nil {
			return database.ErrGoogleSearchConsoleMappingChanged
		}
		if floor := searchConsoleDate(database.RetentionCutoff(w.now(), site.DataRetentionDays)); floor.After(firstRetained) {
			firstRetained = floor
		}
		return nil
	}
	if err := checkRetention(); err != nil {
		return err
	}
	recent := searchConsoleRecentWindow(now)
	span := recent
	catchUp := state == nil || state.LastSuccessAt == nil || state.Manual
	if catchUp {
		span = searchConsoleInitialWindow(now)
	}
	days, err := searchConsoleSyncDays(ctx, tenantStore, *mapping, span, recent.Start, firstRetained)
	if err != nil {
		return err
	}
	token := googleSearchConsoleToken(conn)
	importedRows := 0
	for _, window := range days {
		if err := checkRetention(); err != nil {
			return err
		}
		if window.Start.Before(firstRetained) {
			break
		}
		rows, err := w.querySearchConsoleDay(ctx, token, mapping.PropertyURI, window)
		if err != nil {
			return w.recordSyncFailure(ctx, *mapping, searchConsoleSyncStageQuery, err)
		}
		inputs := searchConsoleFactInputs(rows, siteID, mapping.PropertyURI, now)
		if err := shared.WithGoogleSearchConsoleMapping(ctx, *mapping, func() error {
			// Policy writers share the mapping's lifecycle lock.
			if err := checkRetention(); err != nil || window.Start.Before(firstRetained) {
				return err
			}
			return tenantStore.ReplaceSearchConsoleFacts(ctx, database.SearchConsoleFactScope{
				SiteID: siteID, PropertyURI: mapping.PropertyURI, StartDate: window.Start, EndDate: window.End,
				DataState: searchconsole.DataStateFinal, TotalsComplete: true, MappingRevision: mapping.Revision,
			}, inputs)
		}); err != nil {
			if errors.Is(err, database.ErrGoogleSearchConsoleMappingChanged) {
				return err
			}
			return w.recordSyncFailure(ctx, *mapping, searchConsoleSyncStageImport, err)
		}
		if window.Start.Before(firstRetained) {
			break
		}
		importedRows += len(rows)
	}
	return shared.WithGoogleSearchConsoleMapping(ctx, *mapping, func() error {
		if err := checkRetention(); err != nil {
			return err
		}
		importedStart, importedEnd := mergedSearchConsoleImportedRange(state, span, firstRetained)
		successState := database.GoogleSearchConsoleSyncStateInput{
			SiteID:            siteID,
			TeamID:            mapping.TeamID,
			State:             "succeeded",
			ImportedStartDate: importedStart,
			ImportedEndDate:   importedEnd,
			LastSuccessAt:     &now,
			LastAttemptAt:     &now,
		}
		if catchUp && !span.Start.Before(firstRetained) {
			successState.TotalsBackfilledPropertyURI = mapping.PropertyURI
		}
		if err := appendSearchConsoleSyncPreparedAudit(ctx, shared, *mapping, importedRows); err != nil {
			return err
		}
		successAudit := searchConsoleSyncAuditParams(ctx, shared, *mapping, importedRows)
		return shared.UpsertGoogleSearchConsoleSyncStateWithAudit(ctx, successState, successAudit)
	})
}

type searchConsoleSyncWindow struct {
	Start time.Time
	End   time.Time
}

func searchConsoleRecentWindow(now time.Time) searchConsoleSyncWindow {
	end := searchConsoleDate(now).AddDate(0, 0, -2)
	return searchConsoleSyncWindow{Start: end.AddDate(0, 0, -6), End: end}
}

func searchConsoleInitialWindow(now time.Time) searchConsoleSyncWindow {
	end := searchConsoleRecentWindow(now).End
	return searchConsoleSyncWindow{Start: end.AddDate(0, 0, -89), End: end}
}

// Always refresh recent days. For initial and manual catch-up, the old
// property-wide backfill flag cannot prove that days survived a shorter
// retention policy. Consult the retained daily checkpoints, including empty
// days, and fetch only missing older days.
func searchConsoleSyncDays(ctx context.Context, tenant *database.Store, mapping database.GoogleSearchConsoleSiteMapping, span searchConsoleSyncWindow, recentStart, firstRetained time.Time) ([]searchConsoleSyncWindow, error) {
	if span.Start.Before(firstRetained) {
		span.Start = firstRetained
	}
	done := make(map[time.Time]bool)
	if span.Start.Before(recentStart) {
		withTotals, err := tenant.ListSearchConsoleAudienceTotalsDays(ctx, mapping.SiteID, mapping.PropertyURI, span.Start, recentStart.AddDate(0, 0, -1))
		if err != nil {
			return nil, err
		}
		for _, day := range withTotals {
			done[day] = true
		}
	}
	var days []searchConsoleSyncWindow
	for day := span.End; !day.Before(span.Start); day = day.AddDate(0, 0, -1) {
		if !done[day] {
			days = append(days, searchConsoleSyncWindow{Start: day, End: day})
		}
	}
	return days, nil
}

func mergedSearchConsoleImportedRange(state *database.GoogleSearchConsoleSyncState, span searchConsoleSyncWindow, firstRetained time.Time) (*time.Time, *time.Time) {
	start, end := span.Start, span.End
	if state != nil && (state.ImportedEndDate == nil || !state.ImportedEndDate.Before(firstRetained)) {
		if state.ImportedStartDate != nil && state.ImportedStartDate.Before(start) {
			start = *state.ImportedStartDate
		}
		if state.ImportedEndDate != nil && state.ImportedEndDate.After(end) {
			end = *state.ImportedEndDate
		}
	}
	if start.Before(firstRetained) {
		start = firstRetained
	}
	if start.After(end) {
		return nil, nil
	}
	return &start, &end
}

// Replace the day only after every request succeeds.
func (w *SearchConsoleSyncWorker) querySearchConsoleDay(ctx context.Context, token searchconsole.Token, property string, window searchConsoleSyncWindow) ([]searchconsole.SearchAnalyticsRow, error) {
	queries := searchConsoleSyncQueries(property, window)
	results := make([][]searchconsole.SearchAnalyticsRow, len(queries))
	group, groupCtx := errgroup.WithContext(ctx)
	for i, query := range queries {
		group.Go(func() (err error) {
			results[i], err = w.source.QuerySearchAnalytics(groupCtx, token, query)
			return err
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	return slices.Concat(results...), nil
}

// searchConsoleSyncQueries returns one day's requests. Google omits anonymized
// searches from rows grouped by query, and from rows grouped by page together
// with country or device, so page and audience totals are separate requests
// next to the query rows.
func searchConsoleSyncQueries(propertyURI string, window searchConsoleSyncWindow) []searchconsole.SearchAnalyticsQuery {
	dimensionSets := [][]string{
		{"date", "query", "page", "country", "device"},
		{"date", "page"},
		{"date", "country", "device"},
	}
	queries := make([]searchconsole.SearchAnalyticsQuery, 0, len(dimensionSets))
	for _, dimensions := range dimensionSets {
		queries = append(queries, searchconsole.SearchAnalyticsQuery{
			SiteURL:         propertyURI,
			StartDate:       window.Start,
			EndDate:         window.End,
			Dimensions:      dimensions,
			DataState:       searchconsole.DataStateFinal,
			AggregationType: "auto",
			RowLimit:        25000,
		})
	}
	return queries
}

func searchConsoleFactInputs(rows []searchconsole.SearchAnalyticsRow, siteID uuid.UUID, propertyURI string, importedAt time.Time) []database.SearchConsoleFactInput {
	inputs := make([]database.SearchConsoleFactInput, 0, len(rows))
	for _, row := range rows {
		inputs = append(inputs, database.SearchConsoleFactInput{
			SiteID:          siteID,
			PropertyURI:     propertyURI,
			Date:            searchConsoleDate(row.Date),
			Query:           row.Query,
			Page:            row.Page,
			Country:         row.Country,
			Device:          row.Device,
			Clicks:          row.Clicks,
			Impressions:     row.Impressions,
			CTR:             row.CTR,
			Position:        row.Position,
			AggregationType: row.AggregationType,
			DataState:       row.DataState,
			ImportedAt:      importedAt,
		})
	}
	return inputs
}

func (w *SearchConsoleSyncWorker) recordSyncFailure(ctx context.Context, mapping database.GoogleSearchConsoleSiteMapping, stage string, syncErr error) error {
	// The sync often fails because ctx expired or was canceled; the failure
	// must still be recorded so the retry backs off and drops the manual flag.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), searchConsoleFailureRecordTimeout)
	defer cancel()
	now := w.now().UTC()
	diagnostic := searchconsole.DiagnoseError(syncErr)
	category := diagnostic.Category
	nextRetry := searchConsoleRetryTime(now, category)
	state := "failed"
	if nextRetry == nil {
		state = "needs_attention"
	}
	input := database.GoogleSearchConsoleSyncStateInput{
		SiteID:            mapping.SiteID,
		TeamID:            mapping.TeamID,
		State:             state,
		LastAttemptAt:     &now,
		LastErrorCategory: string(category),
		NextRetryAt:       nextRetry,
		Manual:            false,
	}
	shared := w.tenantMgr.Shared()
	if err := shared.WithGoogleSearchConsoleMapping(ctx, mapping, func() error {
		previous, err := shared.GetGoogleSearchConsoleSyncState(ctx, mapping.SiteID)
		if err != nil {
			return err
		}
		if previous != nil {
			input.ImportedStartDate = previous.ImportedStartDate
			input.ImportedEndDate = previous.ImportedEndDate
			input.LastSuccessAt = previous.LastSuccessAt
		}
		failureAudit := searchConsoleSyncFailureAuditParams(ctx, shared, mapping, stage, diagnostic)
		return shared.UpsertGoogleSearchConsoleSyncStateWithAudit(ctx, input, failureAudit)
	}); err != nil {
		return &searchConsoleSyncError{stage: stage, err: fmt.Errorf("record sync failure: %w", err)}
	}
	return &searchConsoleSyncError{stage: stage, err: searchconsole.ClassifiedError(category, syncErr)}
}

func searchConsoleRetryTime(now time.Time, category searchconsole.ErrorCategory) *time.Time {
	switch category {
	case searchconsole.CategoryQuotaLimited:
		return new(now.Add(6 * time.Hour))
	case searchconsole.CategoryGoogleUnavailable, searchconsole.CategoryUnknown:
		return new(now.Add(time.Hour))
	case searchconsole.CategoryAuthorizationRevoked, searchconsole.CategoryTokenRefreshFailed,
		searchconsole.CategoryPropertyAccessLost, searchconsole.CategoryCredentialsInvalid,
		searchconsole.CategoryCredentialsMissing, searchconsole.CategoryInvalidReportRequest,
		searchconsole.CategoryAPIDisabled:
		return nil
	}
	return nil
}

func googleSearchConsoleToken(conn *database.GoogleSearchConsoleConnection) searchconsole.Token {
	if conn == nil {
		return searchconsole.Token{}
	}
	return searchconsole.Token{
		AccessToken:        conn.AccessToken,
		RefreshToken:       conn.RefreshToken,
		TokenType:          conn.TokenType,
		Scope:              conn.Scope,
		Expiry:             conn.TokenExpiry,
		GoogleAccountEmail: conn.GoogleAccountEmail,
		GoogleAccountID:    conn.GoogleAccountID,
	}
}

func searchConsoleDate(value time.Time) time.Time {
	year, month, day := value.UTC().Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func searchConsoleSyncAuditParams(ctx context.Context, shared *database.Store, mapping database.GoogleSearchConsoleSiteMapping, importedRows int) database.AuditEntryParams {
	targetLabel := ""
	if site, err := shared.GetSiteByID(ctx, mapping.SiteID); err == nil && site != nil {
		targetLabel = site.Domain
	}
	return database.AuditEntryParams{
		TeamID:      mapping.TeamID,
		Action:      "google_search_console.sync_imported",
		TargetType:  "site",
		TargetID:    mapping.SiteID.String(),
		TargetLabel: targetLabel,
		Outcome:     "success",
		Details:     fmt.Sprintf("outcome=imported;property_uri=%s;imported_rows=%d", mapping.PropertyURI, importedRows),
	}
}

func appendSearchConsoleSyncPreparedAudit(ctx context.Context, shared *database.Store, mapping database.GoogleSearchConsoleSiteMapping, preparedRows int) error {
	targetLabel := ""
	if site, err := shared.GetSiteByID(ctx, mapping.SiteID); err == nil && site != nil {
		targetLabel = site.Domain
	}
	if err := shared.AppendAuditEntry(ctx, database.AuditEntryParams{
		TeamID:      mapping.TeamID,
		Action:      "google_search_console.sync_import_prepared",
		TargetType:  "site",
		TargetID:    mapping.SiteID.String(),
		TargetLabel: targetLabel,
		Outcome:     "success",
		Details:     fmt.Sprintf("outcome=prepared;property_uri=%s;prepared_rows=%d", strings.TrimSpace(mapping.PropertyURI), preparedRows),
	}); err != nil {
		return fmt.Errorf("append Search Console sync import prepared audit: %w", err)
	}
	return nil
}

func appendSearchConsoleSyncStartedAudit(ctx context.Context, shared *database.Store, mapping database.GoogleSearchConsoleSiteMapping) error {
	targetLabel := ""
	if site, err := shared.GetSiteByID(ctx, mapping.SiteID); err == nil && site != nil {
		targetLabel = site.Domain
	}
	if err := shared.AppendAuditEntry(ctx, database.AuditEntryParams{
		TeamID:      mapping.TeamID,
		Action:      "google_search_console.sync_started",
		TargetType:  "site",
		TargetID:    mapping.SiteID.String(),
		TargetLabel: targetLabel,
		Outcome:     "success",
		Details:     fmt.Sprintf("outcome=started;property_uri=%s", strings.TrimSpace(mapping.PropertyURI)),
	}); err != nil {
		return fmt.Errorf("append Search Console sync start audit: %w", err)
	}
	return nil
}

func searchConsoleSyncFailureAuditParams(ctx context.Context, shared *database.Store, mapping database.GoogleSearchConsoleSiteMapping, stage string, diagnostic searchconsole.ErrorDiagnostic) database.AuditEntryParams {
	targetLabel := ""
	if site, err := shared.GetSiteByID(ctx, mapping.SiteID); err == nil && site != nil {
		targetLabel = site.Domain
	}
	details := fmt.Sprintf("outcome=failed;stage=%s;category=%s", stage, diagnostic.Category)
	if diagnostic.HTTPStatus > 0 {
		details += fmt.Sprintf(";http_status=%d", diagnostic.HTTPStatus)
	}
	return database.AuditEntryParams{
		TeamID:      mapping.TeamID,
		Action:      "google_search_console.sync_failed",
		TargetType:  "site",
		TargetID:    mapping.SiteID.String(),
		TargetLabel: targetLabel,
		Outcome:     "failure",
		Details:     details,
	}
}
