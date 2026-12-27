package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/singleflight"

	"hitkeep/api"
	"hitkeep/internal/ttlcache"
	json "hitkeep/jsonapi"
)

const (
	siteSyncMemoSize = 16384
	siteSyncMemoTTL  = 30 * time.Second
)

// siteSyncKey memoizes per-site mirror syncs. The tenant is part of the key
// so a site transfer (new tenant) always syncs immediately.
type siteSyncKey struct {
	siteID   uuid.UUID
	tenantID uuid.UUID
}

// TenantStoreManager provides per-tenant database isolation. During the
// transition release the control store remains hitkeep.db, while a published
// default tenant file becomes the root of one shared tenant-data DuckDB
// instance and non-default files are attached as catalogs.
type TenantStoreManager struct {
	shared   *Store
	basePath string
	logger   *slog.Logger

	mu                 sync.RWMutex
	stores             map[uuid.UUID]*Store
	attachedAliases    map[uuid.UUID]string
	dataPlaneRoot      *Store
	dataPlaneEnabled   bool
	dataPlaneOptionSet bool

	backupRevision uint64 // protected by shared.lifecycleMu

	// recentSyncs suppresses repeated mirror syncs on the ingest path;
	// explicit SyncSite calls bypass it and force a refresh.
	recentSyncs *ttlcache.Cache[siteSyncKey, struct{}]
	siteSyncs   singleflight.Group

	// HTTP and scheduled workers share the same manager.
	searchConsoleImports sync.Map // mapping revision -> struct{}
	searchConsoleWake    chan struct{}

	defaultID uuid.UUID

	maintenanceCtx context.Context

	compaction                     *CompactionOptions
	fatalErrors                    chan error
	accountDeletionProviderRevoker func(context.Context, uuid.UUID) []api.AccountDeletionProviderRevocation
}

// TenantStoreManagerOption configures a TenantStoreManager.
type TenantStoreManagerOption func(*TenantStoreManager)

// WithAccountDeletionProviderRevoker binds the configured provider service before
// startup recovery or HTTP handlers can discard personal identity credentials.
func WithAccountDeletionProviderRevoker(revoke func(context.Context, uuid.UUID) []api.AccountDeletionProviderRevocation) TenantStoreManagerOption {
	return func(m *TenantStoreManager) { m.accountDeletionProviderRevoker = revoke }
}

// WithTenantCompaction rewrites a tenant's database file on lazy open when
// its share of free blocks exceeds the given thresholds, returning space
// freed by retention and deletes to the operating system.
func WithTenantCompaction(opts CompactionOptions) TenantStoreManagerOption {
	return func(m *TenantStoreManager) {
		m.compaction = &opts
	}
}

// WithTenantDataPlane controls whether a completed default-tenant split is
// used for routing. It is deliberately separate from the split marker so a
// The option remains available to isolated compatibility tests and recovery
// tooling. Production startup always enables the tenant data plane.
func WithTenantDataPlane(enabled bool) TenantStoreManagerOption {
	return func(m *TenantStoreManager) {
		m.dataPlaneEnabled = enabled
		m.dataPlaneOptionSet = true
	}
}

// NewTenantStoreManager creates a TenantStoreManager that wraps the shared store.
// It resolves and caches the default tenant ID from the shared database.
func NewTenantStoreManager(shared *Store, basePath string, opts ...TenantStoreManagerOption) *TenantStoreManager {
	mgr := &TenantStoreManager{
		shared:            shared,
		basePath:          basePath,
		logger:            shared.logger,
		stores:            make(map[uuid.UUID]*Store),
		attachedAliases:   make(map[uuid.UUID]string),
		recentSyncs:       ttlcache.New[siteSyncKey, struct{}](siteSyncMemoSize, siteSyncMemoTTL),
		fatalErrors:       make(chan error, 1),
		searchConsoleWake: make(chan struct{}, 1),
	}
	for _, opt := range opts {
		opt(mgr)
	}

	// Best-effort default tenant ID resolution. If the tenant table doesn't
	// exist yet (pre-migration) we'll resolve lazily.
	defaultID, err := shared.GetDefaultTenantID(context.Background())
	if err != nil {
		mgr.logger.Debug("TenantStoreManager: could not resolve default tenant ID at init (will resolve lazily)", "error", err)
	} else {
		mgr.defaultID = defaultID
		if !mgr.dataPlaneOptionSet {
			if applied, markerErr := shared.HasDefaultTenantSplit(context.Background()); markerErr == nil && applied {
				path := filepath.Join(basePath, "tenants", defaultID.String(), "hitkeep.db")
				if _, statErr := os.Stat(path); statErr == nil {
					mgr.dataPlaneEnabled = true
				}
			}
		}
	}

	return mgr
}

// Shared returns the legacy-named control store. New callers should use
// Control to make the control/data-plane boundary explicit.
func (m *TenantStoreManager) Shared() *Store {
	return m.shared
}

// Control returns the control-plane store (hitkeep.db).
func (m *TenantStoreManager) Control() *Store { return m.shared }

// BackupRevision changes when a site can disappear from an analytics
// catalog independently of the control snapshot. Even a move out and back
// invalidates the copy. Never hold lifecycleMu during an export.
func (m *TenantStoreManager) BackupRevision() uint64 {
	m.shared.lifecycleMu.Lock()
	defer m.shared.lifecycleMu.Unlock()
	return m.backupRevision
}

// TenantDataPlaneEnabled reports whether analytics routing uses the split
// tenant data plane for this process.
func (m *TenantStoreManager) TenantDataPlaneEnabled() bool {
	return m != nil && m.dataPlaneEnabled
}

// FatalErrors reports tenant database conditions that require a controlled
// process restart.
func (m *TenantStoreManager) FatalErrors() <-chan error {
	if m == nil {
		return nil
	}
	return m.fatalErrors
}

// UnavailableDatabaseStatus returns one non-healthy tenant database status.
// Callers use it to make readiness and request availability conservative while
// a tenant database is recovering.
func (m *TenantStoreManager) UnavailableDatabaseStatus() (DatabaseStatus, bool) {
	if m == nil {
		return DatabaseStatus{}, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, store := range m.stores {
		if store.IsDatabaseHealthy() {
			continue
		}
		if status := store.DatabaseStatus(); status.State != DatabaseStateHealthy {
			return status, true
		}
	}
	return DatabaseStatus{}, false
}

// StartMaintenance runs periodic checkpoint maintenance on every per-tenant
// store: those already open and those opened later. The shared store's
// maintenance is managed by its owner.
func (m *TenantStoreManager) StartMaintenance(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.maintenanceCtx = ctx
	for _, store := range m.stores {
		store.StartMaintenance(ctx)
	}
}

// DefaultTenantID returns the cached default tenant ID, resolving lazily if needed.
func (m *TenantStoreManager) DefaultTenantID(ctx context.Context) (uuid.UUID, error) {
	if m.defaultID != uuid.Nil {
		return m.defaultID, nil
	}

	defaultID, err := m.shared.GetDefaultTenantID(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	m.defaultID = defaultID
	return defaultID, nil
}

// ForTenant returns the Store for the given tenant. uuid.Nil resolves to the
// default tenant. In split mode the default file is the root catalog and
// non-default files are attached lazily under deterministic aliases.
func (m *TenantStoreManager) ForTenant(ctx context.Context, tenantID uuid.UUID) (*Store, error) {
	defaultID, err := m.DefaultTenantID(ctx)
	if err != nil {
		return nil, fmt.Errorf("could not resolve default tenant: %w", err)
	}
	if tenantID == uuid.Nil {
		tenantID = defaultID
	}
	if tenantID == defaultID && !m.dataPlaneEnabled {
		return m.shared, nil
	}

	// Fast path: check cache with read lock.
	m.mu.RLock()
	if store, ok := m.stores[tenantID]; ok {
		m.mu.RUnlock()
		return store, nil
	}
	m.mu.RUnlock()

	// Slow path: create with write lock.
	m.mu.Lock()
	defer m.mu.Unlock()

	// Double-check after acquiring write lock.
	if store, ok := m.stores[tenantID]; ok {
		return store, nil
	}

	if tenantID == defaultID {
		store, err := m.openDefaultTenantStore(ctx, defaultID)
		if err != nil {
			return nil, err
		}
		m.stores[tenantID] = store
		return store, nil
	}

	store, err := m.openTenantStore(ctx, tenantID)
	if err != nil {
		return nil, err
	}

	m.stores[tenantID] = store
	return store, nil
}

// ResolveTenantStore resolves the active tenant for a user and returns
// the tenant's store along with the tenant ID.
func (m *TenantStoreManager) ResolveTenantStore(ctx context.Context, userID uuid.UUID) (*Store, uuid.UUID, error) {
	tenantID, err := m.shared.GetActiveTenantID(ctx, userID)
	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("could not resolve active tenant for user %s: %w", userID, err)
	}

	store, err := m.ForTenant(ctx, tenantID)
	if err != nil {
		return nil, uuid.Nil, err
	}
	return store, tenantID, nil
}

// ErrIngestRouteChanged asks the queue to resolve a moving site again.
var ErrIngestRouteChanged = errors.New("site analytics store changed during ingest")

// WithIngestRoutes validates each distinct site once at flush time. The
// callback writes only entries with nil errors. Do not take lifecycleMu in
// write, as a transfer holds it while waiting for previous writes to finish.
func (m *TenantStoreManager) WithIngestRoutes(ctx context.Context, store *Store, sites map[uuid.UUID]error, write func() error) error {
	store.ingestMu.RLock()
	defer store.ingestMu.RUnlock()
	for id := range sites {
		sites[id] = m.validateIngestRoute(ctx, store, id)
	}
	return write()
}

// The caller holds store.ingestMu for reading.
func (m *TenantStoreManager) validateIngestRoute(ctx context.Context, store *Store, siteID uuid.UUID) error {
	if store.movingSite == siteID {
		return ErrIngestRouteChanged
	}
	owner, err := m.shared.GetSiteTenantID(ctx, siteID)
	if err != nil {
		return err
	}
	expected := store.tenantID
	if store == m.shared {
		expected = m.defaultID
	}
	if owner != expected {
		return ErrIngestRouteChanged
	}
	return nil
}

// ResolveSiteStore resolves the tenant for a site, ensures the tenant-local
// mirror/config bridge is in place, and returns the analytics store.
func (m *TenantStoreManager) ResolveSiteStore(ctx context.Context, siteID uuid.UUID) (*Store, uuid.UUID, error) {
	tenantID, err := m.shared.GetSiteTenantID(ctx, siteID)
	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("resolve tenant for site %s: %w", siteID, err)
	}

	store, err := m.ForTenant(ctx, tenantID)
	if err != nil {
		return nil, uuid.Nil, err
	}

	// Ingest resolves the same sites continuously; memoize the mirror sync
	// instead of re-running it per message.
	key := siteSyncKey{siteID: siteID, tenantID: tenantID}
	if _, ok := m.recentSyncs.Get(key); ok {
		return store, tenantID, nil
	}

	// A burst at expiry needs only one refresh for this owner. A transfer
	// must never join a refresh of the previous tenant's mirror.
	refreshed := m.siteSyncs.DoChan(tenantID.String()+"/"+siteID.String(), func() (any, error) {
		if _, ok := m.recentSyncs.Get(key); ok {
			return nil, nil
		}
		// A delayed refresh must not recreate the previous owner's mirror.
		store.ingestMu.RLock()
		defer store.ingestMu.RUnlock()
		if err := m.validateIngestRoute(ctx, store, siteID); err != nil {
			return nil, err
		}
		if err := m.syncSiteTenantData(ctx, siteID, tenantID); err != nil {
			return nil, err
		}
		m.recentSyncs.Add(key, struct{}{})
		return nil, nil
	})
	select {
	case <-ctx.Done():
		return nil, uuid.Nil, ctx.Err()
	case result := <-refreshed:
		if result.Err != nil {
			return nil, uuid.Nil, result.Err
		}
		return store, tenantID, nil
	}
}

// GetUserOnboarding keeps account and team progress on the control plane but
// reads first-hit and automatic-event activity from each owning tenant store.
func (m *TenantStoreManager) GetUserOnboarding(ctx context.Context, userID uuid.UUID) (*api.UserOnboarding, error) {
	return m.GetUserOnboardingWithOptions(ctx, userID, OnboardingOptions{})
}

// GetUserOnboardingWithOptions keeps account and team progress on the control
// plane while reading site activity from each owning tenant store.
func (m *TenantStoreManager) GetUserOnboardingWithOptions(ctx context.Context, userID uuid.UUID, opts OnboardingOptions) (*api.UserOnboarding, error) {
	if m == nil || m.shared == nil {
		return nil, fmt.Errorf("tenant store manager is not configured")
	}
	return m.shared.GetUserOnboardingWithOptions(ctx, userID, opts, func(ctx context.Context, siteID uuid.UUID) (*Store, error) {
		store, _, err := m.ResolveSiteStore(ctx, siteID)
		return store, err
	})
}

// SyncSite mirrors the site's metadata into the tenant-local store and
// backfills legacy shared goals/funnels for bridge-release compatibility.
// It always performs the sync; ResolveSiteStore memoizes it for ingest.
func (m *TenantStoreManager) SyncSite(ctx context.Context, siteID uuid.UUID) error {
	tenantID, err := m.shared.GetSiteTenantID(ctx, siteID)
	if err != nil {
		return fmt.Errorf("resolve tenant for site %s: %w", siteID, err)
	}
	if err := m.syncSiteTenantData(ctx, siteID, tenantID); err != nil {
		return err
	}
	m.recentSyncs.Add(siteSyncKey{siteID: siteID, tenantID: tenantID}, struct{}{})
	return nil
}

// SyncAllTenants eagerly syncs all known sites into their tenant-local stores.
func (m *TenantStoreManager) SyncAllTenants(ctx context.Context) error {
	if err := m.resumeSiteTransferCleanup(ctx); err != nil {
		return err
	}
	sites, err := m.shared.ListAllSites(ctx)
	if err != nil {
		return fmt.Errorf("list sites for tenant sync: %w", err)
	}
	for _, site := range sites {
		if err := m.SyncSite(ctx, site.ID); err != nil {
			return err
		}
	}
	return nil
}

// DeleteSite removes tenant-local analytics data first, then deletes the
// shared control-plane records.
func (m *TenantStoreManager) DeleteSite(ctx context.Context, siteID uuid.UUID) error {
	m.shared.lifecycleMu.Lock()
	defer m.shared.lifecycleMu.Unlock()
	return m.deleteSite(ctx, siteID)
}

func (m *TenantStoreManager) deleteSite(ctx context.Context, siteID uuid.UUID) error {
	if err := m.finishSiteTransferCleanup(ctx, siteID); err != nil {
		return err
	}
	if err := m.removeGA4Uploads(ctx, siteID); err != nil {
		return err
	}
	analyticsStore, _, err := m.ResolveSiteStore(ctx, siteID)
	if err != nil {
		return err
	}

	if analyticsStore != m.shared {
		m.backupRevision++
		if err := analyticsStore.DeleteSite(ctx, siteID); err != nil {
			return fmt.Errorf("delete tenant analytics site %s: %w", siteID, err)
		}
	}

	if err := m.shared.DeleteSite(ctx, siteID); err != nil {
		return fmt.Errorf("delete shared site %s: %w", siteID, err)
	}
	return nil
}

func (m *TenantStoreManager) DeleteSiteWithWebhookEvent(ctx context.Context, siteID uuid.UUID, event WebhookEventInput) ([]WebhookDeliveryJob, error) {
	m.shared.lifecycleMu.Lock()
	defer m.shared.lifecycleMu.Unlock()
	return m.deleteSiteWithWebhookEvent(ctx, siteID, event)
}

func (m *TenantStoreManager) deleteSiteWithWebhookEvent(ctx context.Context, siteID uuid.UUID, event WebhookEventInput) ([]WebhookDeliveryJob, error) {
	if err := m.finishSiteTransferCleanup(ctx, siteID); err != nil {
		return nil, err
	}
	if err := m.removeGA4Uploads(ctx, siteID); err != nil {
		return nil, err
	}
	analyticsStore, _, err := m.ResolveSiteStore(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if analyticsStore != m.shared {
		m.backupRevision++
		if err := analyticsStore.DeleteSite(ctx, siteID); err != nil {
			return nil, fmt.Errorf("delete tenant analytics site %s: %w", siteID, err)
		}
	}
	jobs, err := m.shared.DeleteSiteWithWebhookEvent(ctx, siteID, event)
	if err != nil {
		return nil, fmt.Errorf("delete shared site %s with webhook event: %w", siteID, err)
	}
	return jobs, nil
}

func (m *TenantStoreManager) ResetSiteStats(ctx context.Context, siteID uuid.UUID) (api.SiteStatsResetResponse, error) {
	m.shared.lifecycleMu.Lock()
	defer m.shared.lifecycleMu.Unlock()

	analyticsStore, _, err := m.ResolveSiteStore(ctx, siteID)
	if err != nil {
		return api.SiteStatsResetResponse{Status: "reset"}, err
	}

	if analyticsStore == m.shared {
		return m.shared.ResetSiteStats(ctx, siteID)
	}

	m.backupRevision++
	result, err := analyticsStore.resetSiteAnalyticsMeasurements(ctx, siteID)
	if err != nil {
		return result, fmt.Errorf("reset tenant analytics stats for site %s: %w", siteID, err)
	}
	sharedResult, err := m.shared.resetSiteSharedMeasurements(ctx, siteID)
	if err != nil {
		return result, fmt.Errorf("reset shared stats for site %s: %w", siteID, err)
	}
	mergeSiteStatsResetResult(&result, sharedResult)
	return result, nil
}

// PurgeArchivedTenant removes the per-tenant analytics database directory and
// deletes archived control-plane records for a non-default tenant.
func (m *TenantStoreManager) PurgeArchivedTenant(ctx context.Context, tenantID uuid.UUID) (*api.Team, error) {
	// Keep cleanup retries from reopening a catalog between removal of the
	// tenant directory and the schema-driven purge of its cleanup records.
	m.shared.lifecycleMu.Lock()
	defer m.shared.lifecycleMu.Unlock()

	team, err := m.shared.GetPurgeableTenant(ctx, tenantID)
	if err != nil || team == nil {
		return team, err
	}

	if err := m.closeTenantStore(tenantID); err != nil {
		return nil, err
	}

	if err := os.RemoveAll(m.tenantDataDir(tenantID)); err != nil {
		return nil, fmt.Errorf("remove tenant data directory: %w", err)
	}

	deleted, err := m.shared.DeleteArchivedTenantMetadata(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if deleted != nil {
		m.logger.Info("Purged archived tenant", "tenant_id", tenantID, "name", deleted.Name)
	}

	return deleted, nil
}

// TransferSite copies site-scoped analytics into the destination tenant store,
// updates the shared site->tenant mapping, and removes stale analytics from the
// previous tenant's data plane.
func (m *TenantStoreManager) TransferSite(ctx context.Context, siteID, destinationTenantID uuid.UUID, auditEntries ...AuditEntryParams) error {
	return m.transferSite(ctx, siteID, destinationTenantID, 0, auditEntries...)
}

// TransferSiteWithQuota holds site quota serialization through the full data
// move so a denied transfer cannot copy or delete analytics.
func (m *TenantStoreManager) TransferSiteWithQuota(ctx context.Context, siteID, destinationTenantID uuid.UUID, maxSites int, auditEntries ...AuditEntryParams) error {
	m.shared.siteQuotaMu.Lock()
	defer m.shared.siteQuotaMu.Unlock()
	return m.transferSite(ctx, siteID, destinationTenantID, maxSites, auditEntries...)
}

func (m *TenantStoreManager) transferSite(ctx context.Context, siteID, destinationTenantID uuid.UUID, maxSites int, auditEntries ...AuditEntryParams) error {
	m.shared.lifecycleMu.Lock()
	defer m.shared.lifecycleMu.Unlock()
	for _, audit := range auditEntries {
		if audit.ActorID != uuid.Nil {
			if err := m.shared.requireAccountNotRemoving(ctx, audit.ActorID); err != nil {
				return err
			}
		}
	}
	closed, err := m.shared.IsClosedCloudAccount(ctx, destinationTenantID, "", "")
	if err != nil {
		return err
	}
	if closed {
		return ErrAccountDeletionBlocked
	}

	// Ownership decisions that can delete data must bypass the ingest cache.
	sourceTenantID, err := m.shared.querySiteTenantID(ctx, siteID)
	if err != nil {
		return fmt.Errorf("resolve source tenant for site %s: %w", siteID, err)
	}
	if sourceTenantID == destinationTenantID {
		return m.finishSiteTransferCleanup(ctx, siteID)
	}
	if maxSites > 0 {
		count, err := m.shared.CountTeamSites(ctx, destinationTenantID)
		if err != nil {
			return err
		}
		if count >= maxSites {
			return ErrSiteLimitReached
		}
	}

	site, err := m.shared.GetSiteByID(ctx, siteID)
	if err != nil {
		return fmt.Errorf("load site %s for transfer: %w", siteID, err)
	}
	if site == nil {
		return fmt.Errorf("site %s not found", siteID)
	}

	searchConsoleMapping, err := m.shared.GetGoogleSearchConsoleSiteMappingForTeam(ctx, siteID, sourceTenantID)
	if err != nil {
		return fmt.Errorf("load Search Console mapping before site transfer: %w", err)
	}
	if !hasSiteTransferAudit(auditEntries, siteID, sourceTenantID, destinationTenantID) {
		return fmt.Errorf("site transfer audit is required")
	}
	if searchConsoleMapping != nil && !hasSearchConsoleTransferAudit(auditEntries, siteID, sourceTenantID) {
		return fmt.Errorf("search console transfer audit is required")
	}

	var active bool
	if err := m.shared.db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM tenants t LEFT JOIN tenant_archives a ON t.id = a.tenant_id
			WHERE t.id = ? AND a.tenant_id IS NULL)
	`, destinationTenantID).Scan(&active); err != nil {
		return err
	}
	if !active || destinationTenantID == uuid.Nil {
		return ErrTenantMembershipRequired
	}

	// Drain the previous move before preparing another, including a move back.
	if err := m.finishSiteTransferCleanup(ctx, siteID); err != nil {
		return err
	}
	m.backupRevision++
	if err := m.moveSiteAnalytics(ctx, site, sourceTenantID, destinationTenantID, auditEntries); err != nil {
		return err
	}
	return m.SyncSite(ctx, siteID)
}

func siteTransferDataMovePreparedAudit(site *api.Site, sourceTenantID, destinationTenantID uuid.UUID, audits []AuditEntryParams) AuditEntryParams {
	entry := AuditEntryParams{
		TeamID:      sourceTenantID,
		Action:      "site.transfer_data_move_prepared",
		TargetType:  "site",
		TargetID:    site.ID.String(),
		TargetLabel: site.Domain,
		Outcome:     "success",
		Details:     fmt.Sprintf("outcome=prepared;destination_team_id=%s", destinationTenantID),
	}
	if len(audits) == 0 {
		return entry
	}
	base := audits[0]
	entry.ActorID = base.ActorID
	entry.ActorEmail = base.ActorEmail
	entry.ActorRole = base.ActorRole
	entry.IPAddress = base.IPAddress
	entry.IPCountryCode = base.IPCountryCode
	entry.UserAgent = base.UserAgent
	entry.RequestID = base.RequestID
	return entry
}

func hasSiteTransferAudit(audits []AuditEntryParams, siteID, sourceTeamID, destinationTeamID uuid.UUID) bool {
	var hasTransferredOut bool
	var hasTransferredIn bool
	for _, audit := range audits {
		if audit.TargetType != "site" || audit.TargetID != siteID.String() || audit.Outcome != "success" {
			continue
		}
		if audit.TeamID == sourceTeamID && audit.Action == "site.transferred_out" {
			hasTransferredOut = true
		}
		if audit.TeamID == destinationTeamID && audit.Action == "site.transferred_in" {
			hasTransferredIn = true
		}
	}
	return hasTransferredOut && hasTransferredIn
}

func hasSearchConsoleTransferAudit(audits []AuditEntryParams, siteID, teamID uuid.UUID) bool {
	for _, audit := range audits {
		if audit.TeamID == teamID &&
			audit.Action == "google_search_console.property_unmapped" &&
			audit.TargetType == "site" &&
			audit.TargetID == siteID.String() &&
			audit.Outcome == "success" {
			return true
		}
	}
	return false
}

// Close closes all per-tenant stores and detaches shared data-plane catalogs.
// The caller is responsible for closing the control store separately.
func (m *TenantStoreManager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	var firstErr error
	for id, store := range m.stores {
		if id == m.defaultID {
			continue
		}
		if err := store.Close(); err != nil {
			m.logger.Error("Failed to close tenant store", "tenant_id", id, "error", err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	if m.dataPlaneRoot != nil {
		for id, alias := range m.attachedAliases {
			if _, err := m.dataPlaneRoot.DB().ExecContext(context.Background(), "DETACH "+safeCatalogIdentifier(alias)); err != nil {
				m.logger.Warn("Failed to detach tenant catalog during shutdown", "tenant_id", id, "error", err)
			}
		}
		if err := m.dataPlaneRoot.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		m.dataPlaneRoot = nil
	}
	m.stores = make(map[uuid.UUID]*Store)
	m.attachedAliases = make(map[uuid.UUID]string)
	return firstErr
}

func (m *TenantStoreManager) openDefaultTenantStore(ctx context.Context, tenantID uuid.UUID) (*Store, error) {
	if m.dataPlaneRoot != nil {
		return m.dataPlaneRoot, nil
	}
	dir := m.tenantDataDir(tenantID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("could not create default tenant data directory %s: %w", dir, err)
	}
	dbPath := filepath.Join(dir, "hitkeep.db")
	if err := recoverCompactionSwap(dbPath); err != nil {
		return nil, err
	}
	if _, err := os.Stat(dbPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errMissingSplitTenantFile(dbPath, "restore the tenant file from a backup, or run 'hitkeep recover rebuild-default-tenant' to accept the loss and rebuild an empty one")
		}
		return nil, fmt.Errorf("stat default tenant database %s: %w", dbPath, err)
	}
	if m.compaction != nil {
		if result, err := MaybeCompactDatabase(ctx, dbPath, *m.compaction, PrepareTenantSchema); err != nil {
			m.logger.Warn("Skipping default tenant database compaction", "path", dbPath, "error", err)
		} else if result.Compacted {
			m.logger.Info("Compacted default tenant database", "path", dbPath, "bytes_before", result.BytesBefore, "bytes_after", result.BytesAfter)
		}
	}
	options := m.tenantStoreOptions(tenantID)
	store := NewStore(dbPath, options...)
	if err := store.Connect(); err != nil {
		return nil, fmt.Errorf("could not connect to default tenant database %s: %w", dbPath, err)
	}
	if err := store.migrateTenant(ctx, migrationRunOptions{guarded: true}); err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("could not migrate default tenant database %s: %w", dbPath, err)
	}
	if m.maintenanceCtx != nil {
		store.StartMaintenance(m.maintenanceCtx)
	}
	m.dataPlaneRoot = store
	m.logger.Info("Opened shared tenant data-plane root", "tenant_id", tenantID, "path", dbPath)
	return store, nil
}

// openTenantStore creates the directory structure and opens a tenant. In
// split mode the physical file is prepared standalone, then attached to the
// default root and exposed through a catalog-specific logical Store.
// Must be called with m.mu held.
func (m *TenantStoreManager) openTenantStore(ctx context.Context, tenantID uuid.UUID) (*Store, error) {
	dir := m.tenantDataDir(tenantID)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("could not create tenant data directory %s: %w", dir, err)
	}

	dbPath := filepath.Join(dir, "hitkeep.db")
	if err := recoverCompactionSwap(dbPath); err != nil {
		return nil, err
	}

	// Compaction remains best effort. A replay-failing WAL makes measurement
	// fail without rewriting the file; the subsequent Store.Connect call then
	// retains a recovery bundle and follows the configured recovery policy.
	if m.compaction != nil {
		if result, err := MaybeCompactDatabase(ctx, dbPath, *m.compaction, PrepareTenantSchema); err != nil {
			m.logger.Warn("Skipping tenant database compaction", "tenant_id", tenantID, "path", dbPath, "error", err)
		} else if result.Compacted {
			m.logger.Info("Compacted tenant database", "tenant_id", tenantID, "path", dbPath, "bytes_before", result.BytesBefore, "bytes_after", result.BytesAfter)
		}
	}

	storeOptions := m.tenantStoreOptions(tenantID)
	if m.dataPlaneEnabled {
		if _, err := m.openDefaultTenantStore(ctx, m.defaultID); err != nil {
			return nil, err
		}
		standalone := NewStore(dbPath, storeOptions...)
		// This connection only migrates the local file. The attached store
		// uses the signed extensions already loaded by the shared root.
		standalone.localMaintenance = true
		if err := standalone.Connect(); err != nil {
			return nil, fmt.Errorf("could not connect to tenant database %s: %w", dbPath, err)
		}
		if err := standalone.migrateTenant(ctx, migrationRunOptions{guarded: true}); err != nil {
			_ = standalone.Close()
			return nil, fmt.Errorf("could not migrate tenant database %s: %w", dbPath, err)
		}
		if err := standalone.Close(); err != nil {
			return nil, fmt.Errorf("close tenant database before attach %s: %w", dbPath, err)
		}
		alias := "tenant_" + strings.ReplaceAll(tenantID.String(), "-", "")
		if _, err := m.dataPlaneRoot.DB().ExecContext(ctx, fmt.Sprintf("ATTACH '%s' AS %s;", escapeSQLString(dbPath), safeCatalogIdentifier(alias))); err != nil {
			return nil, fmt.Errorf("attach tenant database %s: %w", tenantID, err)
		}
		store := newAttachedStore(m.dataPlaneRoot.path, dbPath, alias, storeOptions...)
		// Set the shared gates before Connect builds the reconnecting
		// connector. Assigning them after Connect would leave the pool using
		// its private semaphore and defeat the process-wide native connection
		// cap required by the shared data plane.
		store.checkpointGate = m.dataPlaneRoot.checkpointGate
		store.connectionGate = m.dataPlaneRoot.connectionGate
		if err := store.Connect(); err != nil {
			_, _ = m.dataPlaneRoot.DB().ExecContext(ctx, "DETACH "+safeCatalogIdentifier(alias))
			return nil, fmt.Errorf("connect attached tenant database %s: %w", tenantID, err)
		}
		if m.maintenanceCtx != nil {
			store.StartMaintenance(m.maintenanceCtx)
		}
		m.attachedAliases[tenantID] = alias
		m.logger.Info("Attached tenant database", "tenant_id", tenantID, "catalog", alias, "path", dbPath)
		return store, nil
	}
	store := NewStore(dbPath, storeOptions...)
	if err := store.Connect(); err != nil {
		if status := store.DatabaseStatus(); status.State != DatabaseStateHealthy {
			m.tenantFatalReporter(tenantID)(fmt.Errorf("tenant database recovery failed during open: %w", err))
		}
		return nil, fmt.Errorf("could not connect to tenant database %s: %w", dbPath, err)
	}
	if err := store.migrateTenant(ctx, migrationRunOptions{guarded: true}); err != nil {
		store.Close()
		return nil, fmt.Errorf("could not migrate tenant database %s: %w", dbPath, err)
	}

	if m.maintenanceCtx != nil {
		store.StartMaintenance(m.maintenanceCtx)
	}

	m.logger.Info("Opened per-tenant database", "tenant_id", tenantID, "path", dbPath)
	return store, nil
}

// tenantStoreOptions keeps every tenant connection aligned with the shared
// store's DuckDB settings while adding tenant-specific routing and failure
// reporting.
func (m *TenantStoreManager) tenantStoreOptions(tenantID uuid.UUID) []StoreOption {
	return append(m.shared.duckDBOptions(),
		withTenantID(tenantID),
		withFatalReporter(m.tenantFatalReporter(tenantID)),
	)
}

func (m *TenantStoreManager) tenantFatalReporter(tenantID uuid.UUID) func(error) {
	return func(err error) {
		if m == nil || err == nil {
			return
		}
		select {
		case m.fatalErrors <- fmt.Errorf("tenant %s database requires controlled restart: %w", tenantID, err):
		default:
		}
	}
}

func (m *TenantStoreManager) tenantDataDir(tenantID uuid.UUID) string {
	return filepath.Join(m.basePath, "tenants", tenantID.String())
}

func (m *TenantStoreManager) closeTenantStore(tenantID uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	store, ok := m.stores[tenantID]
	if !ok {
		return nil
	}

	if err := store.Close(); err != nil {
		return fmt.Errorf("close tenant store %s: %w", tenantID, err)
	}
	if alias, ok := m.attachedAliases[tenantID]; ok && m.dataPlaneRoot != nil {
		if _, err := m.dataPlaneRoot.DB().ExecContext(context.Background(), "DETACH "+safeCatalogIdentifier(alias)); err != nil {
			return fmt.Errorf("detach tenant store %s: %w", tenantID, err)
		}
		delete(m.attachedAliases, tenantID)
	}
	delete(m.stores, tenantID)
	return nil
}

func (m *TenantStoreManager) syncSiteTenantData(ctx context.Context, siteID, tenantID uuid.UUID) error {
	if tenantID == uuid.Nil {
		return nil
	}

	tenantStore, err := m.ForTenant(ctx, tenantID)
	if err != nil {
		return err
	}
	// Legacy routing keeps the default tenant's analytics in the control
	// database, where a tenant-local site mirror would conflict with the
	// analytics rows' foreign keys. Split mode returns a distinct data-plane
	// root and therefore continues through the mirror/backfill path.
	if tenantStore == m.shared {
		return nil
	}

	site, err := m.shared.GetSiteByID(ctx, siteID)
	if err != nil {
		return fmt.Errorf("load site %s for tenant sync: %w", siteID, err)
	}
	if site == nil {
		return fmt.Errorf("site %s not found", siteID)
	}

	if err := tenantStore.UpsertSiteMirror(ctx, site); err != nil {
		return fmt.Errorf("mirror site %s into tenant %s: %w", siteID, tenantID, err)
	}

	if err := m.backfillLegacyGoals(ctx, tenantStore, siteID, tenantID); err != nil {
		return err
	}
	if err := m.backfillLegacyFunnels(ctx, tenantStore, siteID, tenantID); err != nil {
		return err
	}
	return nil
}

func copySiteAnalyticsTables(ctx context.Context, sourceDB *sql.DB, destinationDB sqlExecContext, siteID, destinationTenantID uuid.UUID, tables []string) error {
	for _, table := range tables {
		if err := copySiteAnalyticsTable(ctx, sourceDB, destinationDB, table, siteID, destinationTenantID); err != nil {
			return fmt.Errorf("copy site analytics table %s: %w", table, err)
		}
	}
	return nil
}

func copySiteAnalyticsTable(ctx context.Context, sourceDB *sql.DB, destinationDB sqlExecContext, table string, siteID, destinationTenantID uuid.UUID) error {
	// Replace the site's rows wholesale: the analytics tables carry no unique
	// constraints (their ART indexes were dropped for memory and ingest
	// performance), so conflict-based upserts are not available here.
	// #nosec G201 -- table is validated via isSafeIdentifier before formatting.
	deleteQuery := fmt.Sprintf("DELETE FROM %s WHERE site_id = ?", table)
	if _, err := destinationDB.ExecContext(ctx, deleteQuery, siteID); err != nil {
		return fmt.Errorf("clear destination rows: %w", err)
	}

	// Search Console history and checkpoints belong to the granting team.
	// Clear the destination as usual and keep the family in source cleanup,
	// but never transfer those rows under the recipient's Google grant.
	if strings.HasPrefix(table, "search_console_") {
		return nil
	}

	// #nosec G201 -- table is validated via isSafeIdentifier before formatting.
	query := fmt.Sprintf("SELECT * FROM %s WHERE site_id = ?", table)
	rows, err := sourceDB.QueryContext(ctx, query, siteID)
	if err != nil {
		return err
	}
	defer rows.Close()

	columns, err := rows.Columns()
	if err != nil {
		return fmt.Errorf("list columns: %w", err)
	}
	columnTypes, err := rows.ColumnTypes()
	if err != nil {
		return fmt.Errorf("list column types: %w", err)
	}
	if len(columns) == 0 {
		return nil
	}
	for _, column := range columns {
		if !isSafeIdentifier(column) {
			return fmt.Errorf("unsafe analytics transfer column %q", column)
		}
	}

	// #nosec G201 -- table and columns are validated via isSafeIdentifier before formatting.
	insertSQL := fmt.Sprintf(
		"INSERT INTO %s (%s) VALUES (%s)",
		table,
		strings.Join(columns, ", "),
		placeholders(len(columns)),
	)

	values := make([]any, len(columns))
	scanTargets := make([]any, len(columns))
	for i := range values {
		scanTargets[i] = &values[i]
	}

	for rows.Next() {
		if err := rows.Scan(scanTargets...); err != nil {
			return fmt.Errorf("scan row: %w", err)
		}
		for i := range values {
			// Activity rows are scoped to both the site and its tenant.
			// Leaving the old owner here lets its purge erase live activity
			// after a transfer back to the shared catalog.
			if columns[i] == "tenant_id" {
				values[i] = destinationTenantID
				continue
			}
			values[i], err = normalizeAnalyticsTransferValue(values[i], columnTypes[i])
			if err != nil {
				return fmt.Errorf("normalize %s.%s: %w", table, columns[i], err)
			}
		}
		if _, err := destinationDB.ExecContext(ctx, insertSQL, values...); err != nil {
			return fmt.Errorf("insert row: %w", err)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate rows: %w", err)
	}

	return nil
}

func normalizeAnalyticsTransferValue(value any, columnType *sql.ColumnType) (any, error) {
	if value == nil || columnType == nil {
		return value, nil
	}

	if strings.EqualFold(columnType.DatabaseTypeName(), "JSON") {
		switch typed := value.(type) {
		case string, []byte:
			return typed, nil
		default:
			encoded, err := json.Marshal(typed)
			if err != nil {
				return nil, fmt.Errorf("marshal json value: %w", err)
			}
			return string(encoded), nil
		}
	}

	return value, nil
}

func placeholders(count int) string {
	if count <= 0 {
		return ""
	}

	values := make([]string, count)
	for i := range count {
		values[i] = "?"
	}
	return strings.Join(values, ", ")
}

func (m *TenantStoreManager) backfillLegacyGoals(ctx context.Context, tenantStore *Store, siteID, tenantID uuid.UUID) error {
	goals, err := tenantStore.GetGoals(ctx, siteID)
	if err != nil {
		return fmt.Errorf("list tenant goals for site %s: %w", siteID, err)
	}
	if len(goals) > 0 {
		return nil
	}

	legacyGoals, err := m.shared.GetGoals(ctx, siteID)
	if err != nil {
		return fmt.Errorf("list shared goals for site %s: %w", siteID, err)
	}
	for _, goal := range legacyGoals {
		goalCopy := goal
		if err := tenantStore.UpsertGoal(ctx, &goalCopy); err != nil {
			return fmt.Errorf("backfill goal %s into tenant %s: %w", goal.ID, tenantID, err)
		}
	}
	if len(legacyGoals) > 0 {
		m.logger.Debug("Backfilled legacy goals into tenant analytics store", "tenant_id", tenantID, "site_id", siteID, "count", len(legacyGoals))
	}
	return nil
}

func (m *TenantStoreManager) backfillLegacyFunnels(ctx context.Context, tenantStore *Store, siteID, tenantID uuid.UUID) error {
	funnels, err := tenantStore.GetFunnels(ctx, siteID)
	if err != nil {
		return fmt.Errorf("list tenant funnels for site %s: %w", siteID, err)
	}
	if len(funnels) > 0 {
		return nil
	}

	legacyFunnels, err := m.shared.GetFunnels(ctx, siteID)
	if err != nil {
		return fmt.Errorf("list shared funnels for site %s: %w", siteID, err)
	}
	for _, funnel := range legacyFunnels {
		funnelCopy := funnel
		if err := tenantStore.UpsertFunnel(ctx, &funnelCopy); err != nil {
			return fmt.Errorf("backfill funnel %s into tenant %s: %w", funnel.ID, tenantID, err)
		}
	}
	if len(legacyFunnels) > 0 {
		m.logger.Debug("Backfilled legacy funnels into tenant analytics store", "tenant_id", tenantID, "site_id", siteID, "count", len(legacyFunnels))
	}
	return nil
}

func IsNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "not found")
}
