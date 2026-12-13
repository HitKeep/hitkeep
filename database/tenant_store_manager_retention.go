package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/hklog"
)

// RetentionCutoff returns the first retained instant, or zero for unlimited
// retention. Daily imports keep its entire UTC date, including across DST.
func RetentionCutoff(now time.Time, days int) time.Time {
	if days <= 0 {
		return time.Time{}
	}
	return now.UTC().AddDate(0, 0, -days)
}

// WithSiteRetentionPolicy serializes policy changes with the last control
// read and commit of a site's prune. Stripe by site to bound lock storage.
// Writers enter from lifecycleMu. Retention enters from visibleTimeMu, which
// already excludes analytics transfers. Never acquire either lock or run
// COPY inside the callback.
func (s *Store) WithSiteRetentionPolicy(siteID uuid.UUID, fn func() error) error {
	mu := &s.siteRetentionMu[int(siteID[15])%len(s.siteRetentionMu)]
	mu.Lock()
	defer mu.Unlock()
	return fn()
}

// SiteRetentionForTenant reads the current control row without the ingest
// owner cache. A missing site or owner mapping cannot authorize a prune.
func (s *Store) SiteRetentionForTenant(ctx context.Context, siteID, tenantID uuid.UUID) (*api.Site, error) {
	var site api.Site
	err := s.db.QueryRowContext(ctx, `
		SELECT s.id, s.data_retention_days, s.retention_synced_from_plan
		FROM sites s JOIN site_tenants st ON st.site_id = s.id
		WHERE s.id = ? AND st.tenant_id = ? AND s.data_retention_days IS NOT NULL
	`, siteID, tenantID).Scan(&site.ID, &site.DataRetentionDays, &site.RetentionSyncedFromPlan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read site retention policy: %w", err)
	}
	return &site, nil
}

// SyncTeamRetention brings every plan-managed site owned by teamID in line
// with the team's plan-resolved retention cap (0 = unlimited, no-op).
//
// Plan-managed sites (RetentionSyncedFromPlan = true) are set to exactly
// maxRetentionDays, in both directions: an upgrade raises the cap, a
// downgrade lowers it. This is what makes retention a real, working signal
// for a customer to upgrade.
//
// Manually-customized sites (RetentionSyncedFromPlan = false, set the
// moment a user edits retention via PUT /api/sites/{id}/retention) are only
// ever clamped downward when their current value exceeds the new cap, and
// are never raised automatically — preserving HitKeep's documented
// "operator-controlled retention windows" compliance behavior.
//
// Returns the number of sites updated.
func (m *TenantStoreManager) SyncTeamRetention(ctx context.Context, teamID uuid.UUID, maxRetentionDays int) (int, error) {
	if teamID == uuid.Nil {
		return 0, nil
	}
	if maxRetentionDays < 0 {
		maxRetentionDays = 0
	}

	sites, err := m.shared.ListSitesForTenant(ctx, teamID)
	if err != nil {
		return 0, err
	}

	updated := 0
	var firstErr error
	for _, site := range sites {
		newDays, needsUpdate := resolveSyncedRetentionDays(site, maxRetentionDays)
		if !needsUpdate {
			continue
		}

		applied, err := m.shared.applyTeamRetention(ctx, teamID, site, newDays)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			hklog.LoggerFromContextOr(ctx, m.logger).Error("Failed to sync site retention to plan cap", "site_id", site.ID, "team_id", teamID, "error", err)
			continue
		}
		if !applied {
			continue
		}
		if err := m.SyncSite(ctx, site.ID); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			hklog.LoggerFromContextOr(ctx, m.logger).Error("Failed to sync tenant mirror after retention sync", "site_id", site.ID, "team_id", teamID, "error", err)
			continue
		}

		updated++
		hklog.LoggerFromContextOr(ctx, m.logger).Info("Synced site retention to plan cap", "site_id", site.ID, "team_id", teamID, "days", newDays)
	}

	if updated > 0 {
		hklog.LoggerFromContextOr(ctx, m.logger).Info("Synced team retention to plan cap", "team_id", teamID, "sites_updated", updated, "max_retention_days", maxRetentionDays)
	}

	return updated, firstErr
}

// A transfer or a manual edit can invalidate the team's list while an
// earlier site is being mirrored. Never apply that stale plan decision.
func (s *Store) applyTeamRetention(ctx context.Context, teamID uuid.UUID, queued api.Site, days int) (bool, error) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	current, err := s.SiteRetentionForTenant(ctx, queued.ID, teamID)
	if err != nil || current == nil || current.DataRetentionDays != queued.DataRetentionDays ||
		current.RetentionSyncedFromPlan != queued.RetentionSyncedFromPlan {
		return false, err
	}
	err = s.setSiteRetentionDaysSystem(ctx, queued.ID, days, queued.RetentionSyncedFromPlan)
	return err == nil, err
}

// resolveSyncedRetentionDays returns the retention value a site should have
// given the team's plan cap, and whether it differs from the site's current
// value (i.e. whether a write is needed).
func resolveSyncedRetentionDays(site api.Site, maxRetentionDays int) (int, bool) {
	if site.RetentionSyncedFromPlan {
		if site.DataRetentionDays == maxRetentionDays {
			return maxRetentionDays, false
		}
		return maxRetentionDays, true
	}

	// Manually customized: only clamp downward, never raise automatically.
	if maxRetentionDays == 0 {
		return site.DataRetentionDays, false
	}
	if site.DataRetentionDays != 0 && site.DataRetentionDays <= maxRetentionDays {
		return site.DataRetentionDays, false
	}
	return maxRetentionDays, true
}
