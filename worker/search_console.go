package worker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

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
	wait      func(context.Context) error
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
	return &SearchConsoleSyncWorker{tenantMgr: tenantMgr, source: source, now: time.Now, interval: 15 * time.Minute, runLimit: 25, wait: searchConsoleV2Pace.Wait}
}

func (w *SearchConsoleSyncWorker) Start(ctx context.Context) {
	if w == nil || w.tenantMgr == nil || w.source == nil {
		hklog.LoggerFromContext(ctx).Debug("Search Console sync worker is not configured")
		return
	}
	interval, limit := w.startConfig()
	hklog.LoggerFromContext(ctx).Info("Search Console sync worker enabled", "interval", interval.String(), "limit", limit)
	w.runDueAndLog(ctx, limit, "Initial Search Console sync run", true)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.runDueAndLog(ctx, limit, "Search Console sync run", true)
		case <-w.tenantMgr.GoogleSearchConsoleWake():
			w.runDueAndLog(ctx, limit, "Search Console sync run", false)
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

func (w *SearchConsoleSyncWorker) runDueAndLog(ctx context.Context, limit int, label string, prune bool) {
	summary, err := w.runDue(ctx, limit, prune)
	if err != nil {
		hklog.LoggerFromContext(ctx).Error(label+" failed", SearchConsoleSyncLogValues(err)...)
		return
	}
	if summary.Succeeded+summary.Failed > 0 {
		hklog.LoggerFromContext(ctx).Info(label+" completed", "attempted", summary.Attempted, "succeeded", summary.Succeeded, "failed", summary.Failed)
	}
}

const (
	searchConsoleRunDueTimeout        = time.Minute
	searchConsoleFailureRecordTimeout = 10 * time.Second
)

func (w *SearchConsoleSyncWorker) RunDue(ctx context.Context, limit int) (SearchConsoleSyncRunSummary, error) {
	return w.runDue(ctx, limit, true)
}

func (w *SearchConsoleSyncWorker) runDue(ctx context.Context, limit int, prune bool) (SearchConsoleSyncRunSummary, error) {
	ctx, cancel := context.WithTimeout(ctx, searchConsoleRunDueTimeout)
	defer cancel()
	if w == nil || w.tenantMgr == nil || w.source == nil {
		return SearchConsoleSyncRunSummary{}, fmt.Errorf("search console sync worker is not configured")
	}
	now := w.now().UTC()
	// A backfill can wake once per day of data. Keep global audit
	// maintenance on its original startup and periodic cadence.
	if prune {
		pruned, pruneErr := w.tenantMgr.Shared().PruneGoogleSearchConsoleErrorMessages(ctx, now.Add(-database.GoogleSearchConsoleErrorMessageRetention))
		if pruneErr != nil {
			hklog.LoggerFromContext(ctx).Error("Failed to prune retained Google Search Console error messages", SearchConsoleSyncLogValues(pruneErr)...)
		} else if pruned > 0 {
			hklog.LoggerFromContext(ctx).Info("Pruned retained Google Search Console error messages", "audit_entries", pruned)
		}
	}
	candidates, err := w.tenantMgr.Shared().ListGoogleSearchConsoleSyncCandidates(ctx, now, limit)
	if err != nil {
		return SearchConsoleSyncRunSummary{}, err
	}
	var summary SearchConsoleSyncRunSummary
	for _, candidate := range candidates {
		if ctx.Err() != nil {
			break
		}
		pending, err := w.importSiteRevision(ctx, candidate.SiteID, candidate.Revision)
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
		if !pending {
			summary.Succeeded++
		}
	}
	return summary, nil
}

func (w *SearchConsoleSyncWorker) ImportSite(ctx context.Context, siteID uuid.UUID) error {
	return w.ImportSiteRevision(ctx, siteID, uuid.Nil)
}

// ImportSiteRevision pins both scheduled and manual work to the mapping that
// queued it. A nil revision selects the current mapping for a direct import.
func (w *SearchConsoleSyncWorker) ImportSiteRevision(ctx context.Context, siteID, revision uuid.UUID) error {
	_, err := w.importSiteRevision(ctx, siteID, revision)
	return err
}

func (w *SearchConsoleSyncWorker) importSiteRevision(ctx context.Context, siteID, revision uuid.UUID) (bool, error) {
	if w == nil || w.tenantMgr == nil || w.source == nil {
		return false, fmt.Errorf("search console sync worker is not configured")
	}
	shared := w.tenantMgr.Shared()
	mapping, err := shared.GetGoogleSearchConsoleSiteMapping(ctx, siteID)
	if err != nil {
		return false, err
	}
	if mapping == nil || (revision != uuid.Nil && revision != mapping.Revision) {
		return false, database.ErrGoogleSearchConsoleMappingChanged
	}
	release, claimed := w.tenantMgr.ClaimGoogleSearchConsoleImport(mapping.Revision)
	if !claimed {
		return false, ErrSearchConsoleSyncInProgress
	}
	more := false
	defer func() {
		release()
		if more {
			w.tenantMgr.WakeGoogleSearchConsole()
		}
	}()

	r, err := w.resolveV2Refresh(ctx, *mapping, database.SearchConsoleScopeOverall)
	if err != nil {
		return false, err
	}
	var conn *database.GoogleSearchConsoleConnection
	err = shared.WithGoogleSearchConsoleMapping(ctx, *mapping, func() error {
		if err := r.load(ctx); err != nil {
			return err
		}
		if r.run != nil && !r.run.Scheduled {
			// An explicit Explore refresh owns its dates until the manager
			// continues or replaces it. Never spend quota on their behalf.
			return ErrSearchConsoleSyncInProgress
		}
		state, err := shared.GetGoogleSearchConsoleSyncState(ctx, siteID)
		if err != nil {
			return err
		}
		now := w.now().UTC()
		if revision != uuid.Nil && state != nil && state.State == "succeeded" && state.LastSuccessAt != nil && now.Sub(*state.LastSuccessAt) < 24*time.Hour {
			return ErrSearchConsoleSyncInProgress
		}
		if (state != nil && state.NextRetryAt != nil && now.Before(*state.NextRetryAt)) ||
			(r.run != nil && r.run.NextRetryAt != nil && now.Before(*r.run.NextRetryAt)) {
			return ErrSearchConsoleSyncInProgress
		}
		if r.minDate.After(r.maxDate) {
			return shared.UpsertGoogleSearchConsoleSyncState(ctx, database.GoogleSearchConsoleSyncStateInput{
				SiteID: siteID, TeamID: mapping.TeamID, State: "succeeded", LastSuccessAt: &now, LastAttemptAt: &now,
			})
		}
		if r.run == nil || !r.validWindow(r.run.StartDate, r.run.EndDate) {
			start := r.maxDate.AddDate(0, 0, -89)
			if start.Before(r.minDate) {
				start = r.minDate
			}
			if err := appendSearchConsoleSyncStartedAudit(ctx, shared, *mapping); err != nil {
				return err
			}
			if _, err := r.tenant.BeginScheduledSearchConsoleImport(ctx, r.key, start, r.maxDate); err != nil {
				return err
			}
			if err := r.load(ctx); err != nil {
				return err
			}
		}
		conn, err = shared.GetGoogleSearchConsoleConnection(ctx, mapping.TeamID)
		return err
	})
	if err != nil || conn == nil {
		return false, err
	}
	// One bounded batch per site and turn. A wake-up after releasing the
	// mapping claim lets other due sites run before the next batch.
	if err := r.stageBatch(ctx, w.source, googleSearchConsoleToken(conn)); err != nil {
		if errors.Is(err, database.ErrGoogleSearchConsoleMappingChanged) || errors.Is(err, database.ErrSearchConsoleV2Stale) || errors.Is(err, context.Canceled) {
			return false, err
		}
		var provider *searchConsoleSyncError
		if errors.As(err, &provider) {
			return false, w.recordSyncFailure(ctx, r, provider.stage, provider.err)
		}
		return false, w.recordSyncFailure(ctx, r, searchConsoleSyncStageImport, err)
	}
	err = shared.WithGoogleSearchConsoleMapping(ctx, *mapping, func() error {
		if err := r.reloadPending(ctx); err != nil {
			return err
		}
		state, err := shared.GetGoogleSearchConsoleSyncState(ctx, siteID)
		if err != nil {
			return err
		}
		if len(r.cells) < r.status().TotalCells {
			// Record progress only after checking the grant again. A late
			// provider result must not leave a disconnected site pending.
			now := w.now().UTC()
			input := database.GoogleSearchConsoleSyncStateInput{
				SiteID: siteID, TeamID: mapping.TeamID, State: "pending", LastAttemptAt: &now,
			}
			if state != nil {
				input.ImportedStartDate, input.ImportedEndDate = state.ImportedStartDate, state.ImportedEndDate
				input.LastSuccessAt = state.LastSuccessAt
			}
			err := shared.UpsertGoogleSearchConsoleSyncState(ctx, input)
			more = err == nil
			return err
		}
		importedRows := 0
		for _, cell := range r.cells {
			if cell.PublishedAt == nil {
				importedRows += cell.RowCount
			}
		}
		if err := appendSearchConsoleSyncPreparedAudit(ctx, shared, *mapping, importedRows); err != nil {
			return err
		}
		if err := r.tenant.PublishSearchConsoleV2Import(ctx, *r.run); err != nil {
			return err
		}
		now := w.now().UTC()
		span := searchConsoleSyncWindow{Start: r.run.StartDate, End: r.run.EndDate}
		importedStart, importedEnd := mergedSearchConsoleImportedRange(state, span, r.minDate)
		return shared.UpsertGoogleSearchConsoleSyncStateWithAudit(ctx, database.GoogleSearchConsoleSyncStateInput{
			SiteID: siteID, TeamID: mapping.TeamID, State: "succeeded",
			ImportedStartDate: importedStart, ImportedEndDate: importedEnd,
			LastSuccessAt: &now, LastAttemptAt: &now, TotalsBackfilledPropertyURI: mapping.PropertyURI,
		}, searchConsoleSyncAuditParams(ctx, shared, *mapping, importedRows))
	})
	if errors.Is(err, database.ErrSearchConsoleV2Inconsistent) {
		return false, w.recordSyncFailure(ctx, r, searchConsoleSyncStageImport, searchconsole.ClassifiedError(searchconsole.CategoryGoogleUnavailable, err))
	}
	return more, err
}

type searchConsoleSyncWindow struct {
	Start time.Time
	End   time.Time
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

func (w *SearchConsoleSyncWorker) recordSyncFailure(ctx context.Context, r *searchConsoleV2Refresh, stage string, syncErr error) error {
	mapping := r.mapping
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
		if err := r.tenant.RecordSearchConsoleV2Failure(ctx, *r.run, category, nextRetry); err != nil {
			return err
		}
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
