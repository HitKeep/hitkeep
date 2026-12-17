package worker

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"golang.org/x/time/rate"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/hklog"
	"hitkeep/searchconsole"
)

var (
	ErrSearchConsoleV2Request = errors.New("invalid Search Console refresh request")
	ErrSearchConsoleV2Pending = errors.New("continue the pending Search Console generation")

	// Limit scheduled and manual imports together, including concurrent sites using
	// one grant. A daily cell needs at most two default-size pages.
	searchConsoleV2Pace = rate.NewLimiter(5, 1)
)

const (
	searchConsoleV2BatchSize    = 8
	searchConsoleV2FetchTimeout = 45 * time.Second

	// SearchConsoleV2RefreshTimeout leaves room for staging and publication
	// within the dashboard's one-minute pause. Earlier cancellations still win.
	SearchConsoleV2RefreshTimeout = searchConsoleV2FetchTimeout + 10*time.Second
)

type searchConsoleV2Refresh struct {
	shared  *database.Store
	tenant  *database.Store
	mapping database.GoogleSearchConsoleSiteMapping
	key     database.SearchConsoleV2Key
	now     func() time.Time
	wait    func(context.Context) error
	audit   database.AuditEntryParams

	minDate, maxDate time.Time
	run              *database.SearchConsoleV2Import
	cells            []database.SearchConsoleV2Coverage
}

func (w *SearchConsoleSyncWorker) resolveV2Refresh(ctx context.Context, mapping database.GoogleSearchConsoleSiteMapping, scope string) (*searchConsoleV2Refresh, error) {
	if w == nil || w.tenantMgr == nil {
		return nil, errors.New("search console sync worker is not configured")
	}
	if len(database.SearchConsoleV2Datasets(scope)) == 0 {
		return nil, ErrSearchConsoleV2Request
	}
	// Resolution can itself sync tenant data. Keep it outside lifecycleMu.
	tenant, owner, err := w.tenantMgr.ResolveSiteStore(ctx, mapping.SiteID)
	if err != nil {
		return nil, err
	}
	if owner != mapping.TeamID {
		return nil, database.ErrGoogleSearchConsoleMappingChanged
	}
	return &searchConsoleV2Refresh{
		shared: w.tenantMgr.Shared(), tenant: tenant, mapping: mapping, now: w.now, wait: w.wait,
		key: database.SearchConsoleV2Key{
			SiteID: mapping.SiteID, PropertyURI: mapping.PropertyURI, Revision: mapping.Revision, Scope: scope,
		},
	}, nil
}

func searchConsoleV2Dates(now time.Time, retentionDays int, scope string) (time.Time, time.Time, error) {
	earliest, latest, err := searchconsole.FinalWebDates(now, scope)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if retentionDays > 0 {
		if cutoff := searchConsoleDate(database.RetentionCutoff(now, retentionDays)); cutoff.After(earliest) {
			earliest = cutoff
		}
	}
	return earliest, latest, nil
}

// load runs under WithGoogleSearchConsoleMapping. Refresh the local snapshot
// after a batch too, since retention or a reset may have changed the window.
func (r *searchConsoleV2Refresh) load(ctx context.Context) error {
	if err := r.loadBounds(ctx); err != nil {
		return err
	}
	var err error
	r.run, r.cells, err = r.tenant.PendingSearchConsoleV2Import(ctx, r.key)
	return err
}

func (r *searchConsoleV2Refresh) loadBounds(ctx context.Context) error {
	site, err := r.shared.GetSiteByID(ctx, r.key.SiteID)
	if err != nil {
		return err
	}
	if site == nil {
		return database.ErrGoogleSearchConsoleMappingChanged
	}
	r.minDate, r.maxDate, err = searchConsoleV2Dates(r.now(), site.DataRetentionDays, r.key.Scope)
	return err
}

func (r *searchConsoleV2Refresh) status() api.SearchConsoleV2RefreshStatus {
	status := api.SearchConsoleV2RefreshStatus{
		SiteID: r.key.SiteID, MappingRevision: r.key.Revision, PropertyURI: r.key.PropertyURI,
		Scope: r.key.Scope, State: "idle", MinDate: api.NewDateOnlyPtr(&r.minDate), MaxDate: api.NewDateOnly(r.maxDate),
	}
	if r.run != nil {
		status.State = "pending"
		status.Scheduled = r.run.Scheduled
		status.Generation = r.run.Generation
		status.StartDate = api.NewDateOnlyPtr(&r.run.StartDate)
		status.EndDate = api.NewDateOnlyPtr(&r.run.EndDate)
		status.CompletedCells = len(r.cells)
		days := int(r.run.EndDate.Sub(r.run.StartDate)/(24*time.Hour)) + 1
		status.TotalCells = days * len(database.SearchConsoleV2Datasets(r.key.Scope))
		if r.run.ErrorCategory != "" {
			status.State = "failed"
			status.ErrorCategory = string(r.run.ErrorCategory)
			status.NextRetryAt = r.run.NextRetryAt
		}
	}
	return status
}

// SearchConsoleV2Status only reads local state for a connected mapping.
func (w *SearchConsoleSyncWorker) SearchConsoleV2Status(ctx context.Context, mapping database.GoogleSearchConsoleSiteMapping, scope string) (api.SearchConsoleV2RefreshStatus, error) {
	r, err := w.resolveV2Refresh(ctx, mapping, scope)
	if err != nil {
		return api.SearchConsoleV2RefreshStatus{}, err
	}
	err = r.shared.WithGoogleSearchConsoleMapping(ctx, mapping, func() error { return r.load(ctx) })
	if err != nil {
		return api.SearchConsoleV2RefreshStatus{}, err
	}
	return r.status(), nil
}

// AdvanceSearchConsoleV2 never queues work. The caller must explicitly pass
// the pending generation on every subsequent chunk, including after failure.
func (w *SearchConsoleSyncWorker) AdvanceSearchConsoleV2(ctx context.Context, mapping database.GoogleSearchConsoleSiteMapping, req api.SearchConsoleV2RefreshRequest, audit database.AuditEntryParams) (api.SearchConsoleV2RefreshStatus, error) {
	var empty api.SearchConsoleV2RefreshStatus
	if w == nil || w.tenantMgr == nil || w.source == nil {
		return empty, errors.New("search console sync worker is not configured")
	}
	if req.MappingRevision == uuid.Nil || audit.TeamID != mapping.TeamID || audit.ActorID == uuid.Nil {
		return empty, ErrSearchConsoleV2Request
	}
	if req.MappingRevision != mapping.Revision {
		return empty, database.ErrGoogleSearchConsoleMappingChanged
	}
	release, claimed := w.tenantMgr.ClaimGoogleSearchConsoleImport(mapping.Revision)
	if !claimed {
		return empty, ErrSearchConsoleSyncInProgress
	}
	wake := false
	defer func() {
		release()
		if wake {
			w.tenantMgr.WakeGoogleSearchConsole()
		}
	}()

	r, err := w.resolveV2Refresh(ctx, mapping, req.Scope)
	if err != nil {
		return empty, err
	}
	r.audit = audit
	var conn *database.GoogleSearchConsoleConnection
	err = r.shared.WithGoogleSearchConsoleMapping(ctx, mapping, func() error {
		if err := r.load(ctx); err != nil {
			return err
		}
		conn, err = r.prepare(ctx, req)
		return err
	})
	if err != nil {
		return empty, err
	}
	if conn == nil { // Scope is still in backoff.
		return r.status(), nil
	}
	status, err := r.advance(ctx, w.source, googleSearchConsoleToken(conn))
	wake = err == nil && status.State == "succeeded" && req.Scope == database.SearchConsoleScopeOverall
	return status, err
}

func (r *searchConsoleV2Refresh) validWindow(start, end time.Time) bool {
	return !start.IsZero() && !start.Before(r.minDate) && !end.After(r.maxDate) &&
		!end.Before(start) && !end.After(start.AddDate(0, 0, 89))
}

func (r *searchConsoleV2Refresh) prepare(ctx context.Context, req api.SearchConsoleV2RefreshRequest) (*database.GoogleSearchConsoleConnection, error) {
	if r.run != nil && r.run.Scheduled {
		return nil, ErrSearchConsoleV2Pending
	}
	var start, end time.Time
	if req.Generation != nil {
		if *req.Generation == uuid.Nil || req.ReplaceGeneration != nil || req.StartDate != nil || req.EndDate != nil {
			return nil, ErrSearchConsoleV2Request
		}
		if r.run == nil || r.run.Generation != *req.Generation || !r.validWindow(r.run.StartDate, r.run.EndDate) {
			return nil, database.ErrSearchConsoleV2Stale
		}
		start, end = r.run.StartDate, r.run.EndDate
	} else {
		if req.StartDate == nil || req.EndDate == nil {
			return nil, ErrSearchConsoleV2Request
		}
		start, end = time.Time(*req.StartDate), time.Time(*req.EndDate)
		if !r.validWindow(start, end) {
			return nil, ErrSearchConsoleV2Request
		}
		// The import claim protects the read and start together. A second
		// manager may have started work since the caller last read status.
		if req.ReplaceGeneration != nil {
			if *req.ReplaceGeneration == uuid.Nil {
				return nil, ErrSearchConsoleV2Request
			}
			if r.run == nil || *req.ReplaceGeneration != r.run.Generation {
				return nil, database.ErrSearchConsoleV2Stale
			}
		}
		if r.run != nil && (req.ReplaceGeneration == nil || (r.run.StartDate.Equal(start) && r.run.EndDate.Equal(end))) {
			return nil, ErrSearchConsoleV2Pending
		}
	}
	// Starting a different range must not bypass an active quota delay.
	if r.run != nil && r.run.NextRetryAt != nil && r.now().Before(*r.run.NextRetryAt) {
		return nil, nil
	}
	conn, err := r.shared.GetGoogleSearchConsoleConnection(ctx, r.mapping.TeamID)
	if err != nil {
		return nil, err
	}
	if conn == nil || !conn.Connected {
		return nil, database.ErrGoogleSearchConsoleMappingChanged
	}
	r.audit.Details = fmt.Sprintf("scope=%s;start_date=%s;end_date=%s;resume=%t",
		r.key.Scope, start.Format(time.DateOnly), end.Format(time.DateOnly), req.Generation != nil)
	if err := r.shared.AppendAuditEntry(ctx, r.audit); err != nil {
		return nil, err
	}
	if req.Generation == nil {
		run, err := r.tenant.BeginSearchConsoleV2Import(ctx, r.key, start, end)
		if err != nil {
			return nil, err
		}
		r.run, r.cells = &run, nil
	}
	return conn, nil
}

type searchConsoleV2CellID struct {
	date    time.Time
	dataset string
}

func (r *searchConsoleV2Refresh) nextCells() []searchConsoleV2CellID {
	done := make(map[searchConsoleV2CellID]bool, len(r.cells))
	for _, cell := range r.cells {
		done[searchConsoleV2CellID{cell.Date.UTC(), cell.Dataset}] = true
	}
	batch := make([]searchConsoleV2CellID, 0, searchConsoleV2BatchSize)
	datasets := database.SearchConsoleV2Datasets(r.key.Scope)
	for day := r.run.EndDate.UTC(); !day.Before(r.run.StartDate); day = day.AddDate(0, 0, -1) {
		for _, dataset := range datasets {
			id := searchConsoleV2CellID{day, dataset}
			if !done[id] {
				batch = append(batch, id)
				if len(batch) == searchConsoleV2BatchSize {
					return batch
				}
			}
		}
	}
	return batch
}

func (r *searchConsoleV2Refresh) advance(ctx context.Context, source searchconsole.Client, token searchconsole.Token) (api.SearchConsoleV2RefreshStatus, error) {
	if err := r.stageBatch(ctx, source, token); err != nil {
		var provider *searchConsoleSyncError
		if errors.As(err, &provider) {
			return r.fail(ctx, searchconsole.DiagnoseError(provider.err))
		}
		return api.SearchConsoleV2RefreshStatus{}, err
	}
	status, err := r.finish(ctx)
	if errors.Is(err, database.ErrSearchConsoleV2Inconsistent) {
		// Publication has already released the lifecycle lock and removed
		// the conflicting dates from progress. Use normal retry and audit.
		r.audit.Details += ";reason=inconsistent_property"
		return r.fail(ctx, searchconsole.ErrorDiagnostic{Category: searchconsole.CategoryGoogleUnavailable})
	}
	return status, err
}

func (r *searchConsoleV2Refresh) stageBatch(ctx context.Context, source searchconsole.Client, token searchconsole.Token) error {
	// Both pages share the fetch budget. Either page can be the slower one.
	batchCtx, cancel := context.WithTimeout(ctx, searchConsoleV2FetchTimeout)
	defer cancel()
	for i, id := range r.nextCells() {
		// Once we have progress, defer the next cell to a fresh call if
		// less than half the budget remains. Pages cannot be staged alone.
		if deadline, ok := batchCtx.Deadline(); ok && i > 0 && time.Until(deadline) < searchConsoleV2FetchTimeout/2 {
			break
		}
		if r.wait != nil {
			if err := r.wait(batchCtx); err != nil {
				return err
			}
		}
		if err := r.checkWindow(batchCtx); err != nil {
			return err
		}
		cell, err := r.fetch(batchCtx, source, token, id)
		if err != nil {
			diagnostic := searchconsole.DiagnoseError(err)
			// A disconnect cannot turn a definite quota response into
			// immediate permission to retry. Cancellation alone is resumable.
			if diagnostic.Category == searchconsole.CategoryQuotaLimited {
				return &searchConsoleSyncError{stage: searchConsoleSyncStageQuery, err: err}
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, context.Canceled) {
				return context.Canceled
			}
			// Only a spent local budget after progress warrants continuation.
			// Back off on a failed first cell instead of looping on pending.
			if i > 0 && errors.Is(err, context.DeadlineExceeded) && batchCtx.Err() != nil {
				break
			}
			return &searchConsoleSyncError{stage: searchConsoleSyncStageQuery, err: err}
		}
		if err := r.checkWindow(ctx); err != nil {
			return err
		}
		// No lifecycle lock during network I/O or potentially large writes.
		// The storage handle also guards against retention, reset and takeover.
		if err := r.tenant.StageSearchConsoleV2Cell(ctx, *r.run, cell); err != nil {
			return err
		}
	}
	return nil
}

func (r *searchConsoleV2Refresh) checkWindow(ctx context.Context) error {
	return r.shared.WithGoogleSearchConsoleMapping(ctx, r.mapping, func() error {
		if err := r.loadBounds(ctx); err != nil {
			return err
		}
		if !r.validWindow(r.run.StartDate, r.run.EndDate) {
			return database.ErrSearchConsoleV2Stale
		}
		return ctx.Err()
	})
}

var searchConsoleV2Dimensions = map[string][]string{
	"property":   {"date"},
	"queries":    {"date", "query"},
	"pages":      {"date", "page"},
	"countries":  {"date", "country"},
	"devices":    {"date", "device"},
	"appearance": {"searchAppearance"},
	"audience":   {"date", "country", "device"},
	"detail":     {"date", "query", "page", "country", "device"},
}

func (r *searchConsoleV2Refresh) fetch(ctx context.Context, source searchconsole.Client, token searchconsole.Token, id searchConsoleV2CellID) (database.SearchConsoleV2Cell, error) {
	var meta searchconsole.SearchAnalyticsMetadata
	rows, err := source.QuerySearchAnalytics(ctx, token, searchconsole.SearchAnalyticsQuery{
		SiteURL: r.key.PropertyURI, Scope: r.key.Scope, StartDate: id.date, EndDate: id.date, DataState: searchconsole.DataStateFinal,
		Dimensions: searchConsoleV2Dimensions[id.dataset], Metadata: &meta,
	})
	if err != nil {
		return database.SearchConsoleV2Cell{}, err
	}
	cell := database.SearchConsoleV2Cell{
		Date: id.date, Dataset: id.dataset, AggregationType: meta.AggregationType,
		Facts: make([]database.SearchConsoleV2Fact, len(rows)),
	}
	for i, row := range rows {
		if !row.Date.Equal(id.date) || row.DataState != searchconsole.DataStateFinal || row.AggregationType != meta.AggregationType {
			return database.SearchConsoleV2Cell{}, searchconsole.ClassifiedError(searchconsole.CategoryGoogleUnavailable, nil)
		}
		cell.Facts[i] = database.SearchConsoleV2Fact{
			Query: row.Query, Page: row.Page, Country: row.Country, Device: row.Device, Appearance: row.Appearance,
			Clicks: int64(row.Clicks), Impressions: int64(row.Impressions),
		}
		if row.PositionAvailable && r.key.Scope == database.SearchConsoleScopeOverall {
			cell.Facts[i].Position = new(row.Position)
		}
	}
	return cell, nil
}

func (r *searchConsoleV2Refresh) fail(ctx context.Context, diagnostic searchconsole.ErrorDiagnostic) (api.SearchConsoleV2RefreshStatus, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), searchConsoleFailureRecordTimeout)
	defer cancel()
	err := r.shared.WithGoogleSearchConsoleMapping(ctx, r.mapping, func() error {
		retry := searchConsoleRetryTime(r.now().UTC(), diagnostic.Category)
		if err := r.tenant.RecordSearchConsoleV2Failure(ctx, *r.run, diagnostic.Category, retry); err != nil {
			return err
		}
		r.audit.Action = "google_search_console.sync_v2_failed"
		r.audit.Outcome = "failure"
		r.audit.Details += ";category=" + string(diagnostic.Category)
		if err := r.shared.AppendAuditEntry(ctx, r.audit); err != nil {
			return err
		}
		return r.reloadPending(ctx)
	})
	if err != nil {
		return api.SearchConsoleV2RefreshStatus{}, err
	}
	return r.status(), nil
}

func (r *searchConsoleV2Refresh) reloadPending(ctx context.Context) error {
	original := r.run
	if err := r.load(ctx); err != nil {
		return err
	}
	if r.run == nil || r.run.Generation != original.Generation || !r.validWindow(r.run.StartDate, r.run.EndDate) {
		return database.ErrSearchConsoleV2Stale
	}
	return nil
}

func (r *searchConsoleV2Refresh) finish(ctx context.Context) (api.SearchConsoleV2RefreshStatus, error) {
	var status api.SearchConsoleV2RefreshStatus
	err := r.shared.WithGoogleSearchConsoleMapping(ctx, r.mapping, func() error {
		if err := r.reloadPending(ctx); err != nil {
			return err
		}
		status = r.status()
		if status.CompletedCells != status.TotalCells {
			return nil
		}
		r.audit.Action = "google_search_console.sync_v2_prepared"
		if err := r.shared.AppendAuditEntry(ctx, r.audit); err != nil {
			return err
		}
		if err := r.tenant.PublishSearchConsoleV2Import(ctx, *r.run); err != nil {
			return err
		}
		status.State = "succeeded"
		// Pruning can remove a failed day and leave a complete window,
		// without another staging write to clear the previous failure.
		status.ErrorCategory = ""
		status.NextRetryAt = nil
		r.audit.Action = "google_search_console.sync_v2_imported"
		// The tenant commit is final. A missing confirmation audit cannot
		// make the import retryable. The mandatory prepared audit remains.
		auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), searchConsoleFailureRecordTimeout)
		defer cancel()
		if err := r.shared.AppendAuditEntry(auditCtx, r.audit); err != nil {
			hklog.LoggerFromContext(ctx).Error("Failed to confirm Search Console publication in audit", "site_id", r.key.SiteID, "scope", r.key.Scope)
		}
		return nil
	})
	return status, err
}
