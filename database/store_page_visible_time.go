package database

import (
	"context"
	"fmt"

	duckdb "github.com/duckdb/duckdb-go/v2"
	"github.com/google/uuid"

	"hitkeep/api"
)

// ApplyPageVisibleTime serializes the write with site transfer and deletion.
// An occupied lifecycle lock defers the batch to the consumer's retry budget.
func (m *TenantStoreManager) ApplyPageVisibleTime(ctx context.Context, store *Store, samples []api.PageVisibleTimeSample) ([]bool, error) {
	if !m.shared.lifecycleMu.TryLock() {
		return make([]bool, len(samples)), nil
	}
	defer m.shared.lifecycleMu.Unlock()
	return store.applyPageVisibleTime(ctx, samples)
}

// applyPageVisibleTime returns a flag for each sample whose pageview exists.
// A duplicate or lower value for a matched pageview requires no storage write.
func (s *Store) applyPageVisibleTime(ctx context.Context, samples []api.PageVisibleTimeSample) ([]bool, error) {
	matched := make([]bool, len(samples))
	if len(samples) == 0 || !s.visibleTimeMu.TryLock() {
		return matched, nil
	}
	defer s.visibleTimeMu.Unlock()

	siteIDs := make([]duckdb.UUID, len(samples))
	pageIDs := make([]duckdb.UUID, len(samples))
	durations := make([]int32, len(samples))
	for i, sample := range samples {
		if sample.SiteID == uuid.Nil || sample.PageID == uuid.Nil || sample.VisibleMS < 0 || sample.VisibleMS > api.MaxPageVisibleTimeMS {
			return nil, fmt.Errorf("invalid page visible time sample")
		}
		siteIDs[i] = duckdb.UUID(sample.SiteID)
		pageIDs[i] = duckdb.UUID(sample.PageID)
		durations[i] = int32(sample.VisibleMS)
	}
	// The modifying CTE writes once per page. The final SELECT also acknowledges
	// duplicate and lower samples, which do not change stored values.
	rows, err := s.db.QueryContext(ctx, `
		WITH incoming AS (
			SELECT unnest($1::UUID[]) AS site_id, unnest($2::UUID[]) AS page_id,
				unnest($3::INTEGER[]) AS visible_ms, generate_subscripts($3::INTEGER[], 1) AS idx
		), matched AS MATERIALIZED (
			SELECT i.* FROM incoming i
			SEMI JOIN sites s ON s.id = i.site_id
			SEMI JOIN hits h ON h.site_id = i.site_id AND h.page_id = i.page_id
		), written AS (
			INSERT INTO page_visible_time (site_id, page_id, visible_ms)
			SELECT m.site_id, m.page_id, max(m.visible_ms) FROM matched m
			LEFT JOIN page_visible_time old USING (site_id, page_id)
			WHERE old.visible_ms IS NULL OR m.visible_ms > old.visible_ms
			GROUP BY m.site_id, m.page_id
			ON CONFLICT (site_id, page_id) DO UPDATE SET visible_ms = excluded.visible_ms
			WHERE excluded.visible_ms > page_visible_time.visible_ms
		)
		SELECT idx FROM matched
	`, siteIDs, pageIDs, durations)
	if err != nil {
		return nil, fmt.Errorf("apply page visible time: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var index int
		if err := rows.Scan(&index); err != nil {
			return nil, fmt.Errorf("read matched pageview: %w", err)
		}
		matched[index-1] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read matched pageviews: %w", err)
	}
	return matched, nil
}

// WithPageVisibleTimeRetention keeps a sample from changing between the hit's
// archive export and its deletion. Stats reset takes the same lock.
func (s *Store) WithPageVisibleTimeRetention(fn func() error) error {
	s.visibleTimeMu.Lock()
	defer s.visibleTimeMu.Unlock()
	return fn()
}
