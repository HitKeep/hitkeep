package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

// moveSiteAnalytics runs under lifecycleMu. A separate tenant database cannot
// commit with the control store. Before touching it, record which copy is
// disposable. Only the ownership transaction can switch that designation.
func (m *TenantStoreManager) moveSiteAnalytics(ctx context.Context, site *api.Site, from, to uuid.UUID, audits []AuditEntryParams) error {
	source, err := m.ForTenant(ctx, from)
	if err != nil {
		return err
	}
	destination, err := m.ForTenant(ctx, to)
	if err != nil {
		return err
	}
	if source.db == destination.db {
		return errors.New("site transfer requires distinct stores")
	}

	// Wait for previous source writes before copying. lifecycleMu serializes
	// transfers, so only this site needs to retry during the copy and cleanup.
	source.ingestMu.Lock()
	source.movingSite = site.ID
	source.ingestMu.Unlock()
	defer func() {
		source.ingestMu.Lock()
		source.movingSite = uuid.Nil
		source.ingestMu.Unlock()
	}()

	// Retention and visible-time changes must wait through local cleanup.
	source.visibleTimeMu.Lock()
	defer source.visibleTimeMu.Unlock()
	destination.visibleTimeMu.Lock()
	defer destination.visibleTimeMu.Unlock()

	tables, err := listScopedCopyTables(ctx, source.db, destination.db, "site_id", "sites", siteExtraEdges)
	if err != nil {
		return err
	}
	if len(tables) == 0 {
		return errors.New("no common analytics tables for site transfer")
	}
	// Persist the exact ordered plan across upgrades. Both the schema walk
	// and the delete path reject identifiers containing commas.
	names := strings.Join(tables, ",")
	if err := m.shared.Transact(ctx, func(tx *sql.Tx) error {
		if err := appendAuditEntryTx(ctx, tx, siteTransferDataMovePreparedAudit(site, from, to, audits)); err != nil {
			return fmt.Errorf("append site transfer data move audit: %w", err)
		}
		if destination == m.shared {
			return nil
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO site_transfer_cleanup (site_id, tenant_id, table_names) VALUES (?, ?, ?)
		`, site.ID, to, names)
		return err
	}); err != nil {
		return fmt.Errorf("prepare site transfer: %w", err)
	}

	// On error, consult durable state even if Commit's outcome was ambiguous.
	// A canceled request should not strand a partial copy. Failed cleanup is
	// retried on startup or before the next move or deletion of this site.
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if err := m.finishSiteTransferCleanup(cleanupCtx, site.ID, source, destination); err != nil {
			m.logger.Warn("Site transfer cleanup deferred", "site_id", site.ID, "error", err)
		}
	}()

	if destination != m.shared {
		if err := destination.UpsertSiteMirror(ctx, site); err != nil {
			return fmt.Errorf("upsert destination site mirror: %w", err)
		}
		if err := destination.Transact(ctx, func(tx *sql.Tx) error {
			return copySiteAnalyticsTables(ctx, source.db, tx, site.ID, to, tables)
		}); err != nil {
			return err
		}
	}

	defer m.shared.invalidateSiteTenantID(site.ID)
	err = m.shared.Transact(ctx, func(tx *sql.Tx) error {
		// Legacy routing puts default analytics in the control database.
		// Roll back its previous contents on failure in either direction.
		if destination == m.shared {
			if err := copySiteAnalyticsTables(ctx, source.db, tx, site.ID, to, tables); err != nil {
				return err
			}
		}
		// A stale mapping for the destination must not become active on transfer.
		if err := transferSiteTeamWithAuditTx(ctx, tx, site.ID, to, true, audits); err != nil {
			return err
		}
		if source == m.shared {
			if err := deleteSiteAnalyticsTx(ctx, tx, site.ID, tables); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, "DELETE FROM site_transfer_cleanup WHERE site_id = ?", site.ID)
			return err
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO site_transfer_cleanup (site_id, tenant_id, table_names) VALUES (?, ?, ?)
			ON CONFLICT (site_id) DO UPDATE SET tenant_id = excluded.tenant_id
		`, site.ID, from, names)
		return err
	})
	if err != nil {
		return fmt.Errorf("update shared site transfer records: %w", err)
	}
	return nil
}

// The caller holds lifecycleMu, and during the original move also both
// visibleTimeMu locks. Re-read the target and owner on every attempt. A stale
// retry must never clear the live site, even after a reverse transfer.
func (m *TenantStoreManager) finishSiteTransferCleanup(ctx context.Context, siteID uuid.UUID, locked ...*Store) error {
	var target uuid.UUID
	var names string
	var exists, published bool
	err := m.shared.db.QueryRowContext(ctx, `
		SELECT c.tenant_id, c.table_names,
			EXISTS (SELECT 1 FROM tenants t WHERE t.id = c.tenant_id),
			EXISTS (SELECT 1 FROM sites s WHERE s.id = c.site_id)
		FROM site_transfer_cleanup c WHERE c.site_id = ?
	`, siteID).Scan(&target, &names, &exists, &published)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read pending site transfer cleanup: %w", err)
	}
	// A migration can leave an unpublished mirror if it stops before activation.
	var owner uuid.UUID
	if published {
		owner, err = m.shared.querySiteTenantID(ctx, siteID)
		if err != nil {
			return err
		}
	}
	if exists && owner != target {
		// Purge removes the directory before committing metadata cleanup.
		// Never recreate it if the process stopped between those steps.
		if _, err := os.Stat(m.tenantDataDir(target)); err != nil {
			return fmt.Errorf("locate pending site transfer catalog: %w", err)
		}
		store, err := m.ForTenant(ctx, target)
		if err != nil {
			return err
		}
		if store == m.shared || target == uuid.Nil {
			return errors.New("refusing to delete a site mirror from the control store")
		}
		if !slices.Contains(locked, store) {
			store.visibleTimeMu.Lock()
			defer store.visibleTimeMu.Unlock()
		}
		if err := store.Transact(ctx, func(tx *sql.Tx) error {
			return deleteSiteAnalyticsTx(ctx, tx, siteID, strings.Split(names, ","))
		}); err != nil {
			return err
		}
		// DuckDB checks the parent against committed child rows. A crash
		// between commits simply repeats the scoped deletes on the next try.
		if err := store.deleteSiteRow(ctx, siteID); err != nil {
			return err
		}
		store.invalidateSiteTenantID(siteID)
		m.recentSyncs.Remove(siteSyncKey{siteID: siteID, tenantID: target})
	}
	return m.shared.Exec(ctx, "DELETE FROM site_transfer_cleanup WHERE site_id = ? AND tenant_id = ?", siteID, target)
}

// SyncAllTenants runs at startup before requests are admitted.
func (m *TenantStoreManager) resumeSiteTransferCleanup(ctx context.Context) error {
	m.shared.lifecycleMu.Lock()
	defer m.shared.lifecycleMu.Unlock()
	return m.drainSiteTransferCleanup(ctx, uuid.Nil)
}

// Called under lifecycleMu. Drain one retained catalog before purging its
// metadata, or retry all at startup. Close each cursor before opening stores.
func (m *TenantStoreManager) drainSiteTransferCleanup(ctx context.Context, tenantID uuid.UUID) error {
	var cursor uuid.UUID
	for {
		var sites []uuid.UUID
		err := m.shared.QueryList(ctx, `
			SELECT site_id FROM site_transfer_cleanup
			WHERE site_id > ? AND (? OR tenant_id = ?) ORDER BY site_id LIMIT 128
		`, func(rows *sql.Rows) error {
			var siteID uuid.UUID
			if err := rows.Scan(&siteID); err != nil {
				return err
			}
			sites = append(sites, siteID)
			return nil
		}, cursor, tenantID == uuid.Nil, tenantID)
		if err != nil || len(sites) == 0 {
			return err
		}
		for _, siteID := range sites {
			if err := m.finishSiteTransferCleanup(ctx, siteID); err != nil {
				if tenantID != uuid.Nil || ctx.Err() != nil {
					return err
				}
				m.logger.Warn("Site transfer cleanup deferred", "site_id", siteID, "error", err)
			}
			cursor = siteID
		}
	}
}
