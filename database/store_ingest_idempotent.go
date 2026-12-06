package database

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

// CreateHitsBulkIdempotent inserts only source IDs that are not already
// durable. It is used by the NSQ ingest path so a post-persist outbox failure
// can safely requeue the original message batch.
//
// Rows arriving with a nil ID are minted a fresh UUIDv4 on the spot and skip
// the existence scan against hits (which has no ART index on id); only rows
// carrying a pre-assigned ID query DuckDB for duplicates.
func (s *Store) CreateHitsBulkIdempotent(ctx context.Context, hits []*api.Hit) ([]*api.Hit, error) {
	return createRowsBulkIdempotent(ctx, s, "hits", hits,
		func(hit *api.Hit) (*uuid.UUID, *time.Time, uuid.UUID) {
			if hit == nil {
				return nil, nil, uuid.Nil
			}
			return &hit.ID, &hit.Timestamp, hit.SiteID
		},
		s.CreateHitsBulk,
	)
}

// CreateHitsBulkIngest persists a consumer batch partitioned into rows known to
// be first-delivery (skipping the unindexed DuckDB duplicate scan) and rows
// that require an idempotency check (NSQ redeliveries or explicit caller IDs).
func (s *Store) CreateHitsBulkIngest(ctx context.Context, fresh, dedup []*api.Hit, boundTimestamp bool) ([]*api.Hit, error) {
	return createRowsBulkIngest(ctx, s, "hits", fresh, dedup, boundTimestamp,
		func(hit *api.Hit) (*uuid.UUID, *time.Time, uuid.UUID) {
			if hit == nil {
				return nil, nil, uuid.Nil
			}
			return &hit.ID, &hit.Timestamp, hit.SiteID
		},
		func(ctx context.Context, rows []*api.Hit) error {
			write, err := s.prepareHitActivity(ctx, rows)
			if err != nil {
				return err
			}
			err = s.createHitsBulk(ctx, rows, false, write)
			if err == nil && write != nil {
				s.pruneAfterIngest(ctx)
			}
			return err
		},
	)
}

func (s *Store) CreateEventsBulkIdempotent(ctx context.Context, events []*api.Event) ([]*api.Event, error) {
	return createRowsBulkIdempotent(ctx, s, "events", events,
		func(event *api.Event) (*uuid.UUID, *time.Time, uuid.UUID) {
			if event == nil {
				return nil, nil, uuid.Nil
			}
			return &event.ID, &event.Timestamp, event.SiteID
		},
		s.CreateEventsBulk,
	)
}

func (s *Store) CreateEventsBulkIngest(ctx context.Context, fresh, dedup []*api.Event, boundTimestamp bool) ([]*api.Event, error) {
	return createRowsBulkIngest(ctx, s, "events", fresh, dedup, boundTimestamp,
		func(event *api.Event) (*uuid.UUID, *time.Time, uuid.UUID) {
			if event == nil {
				return nil, nil, uuid.Nil
			}
			return &event.ID, &event.Timestamp, event.SiteID
		},
		func(ctx context.Context, rows []*api.Event) error {
			write, err := s.prepareEventActivity(ctx, rows)
			if err != nil {
				return err
			}
			err = s.createEventsBulk(ctx, rows, write)
			if err == nil && write != nil {
				s.pruneAfterIngest(ctx)
			}
			return err
		},
	)
}

func (s *Store) CreateWebVitalsBulkIdempotent(ctx context.Context, vitals []*api.WebVital) ([]*api.WebVital, error) {
	return createRowsBulkIdempotent(ctx, s, "web_vitals", vitals,
		func(vital *api.WebVital) (*uuid.UUID, *time.Time, uuid.UUID) {
			if vital == nil {
				return nil, nil, uuid.Nil
			}
			return &vital.ID, &vital.Timestamp, vital.SiteID
		},
		s.CreateWebVitalsBulk,
	)
}

func (s *Store) CreateWebVitalsBulkIngest(ctx context.Context, fresh, dedup []*api.WebVital, boundTimestamp bool) ([]*api.WebVital, error) {
	return createRowsBulkIngest(ctx, s, "web_vitals", fresh, dedup, boundTimestamp,
		func(vital *api.WebVital) (*uuid.UUID, *time.Time, uuid.UUID) {
			if vital == nil {
				return nil, nil, uuid.Nil
			}
			return &vital.ID, &vital.Timestamp, vital.SiteID
		},
		s.CreateWebVitalsBulk,
	)
}

func createRowsBulkIdempotent[T any](
	ctx context.Context,
	store *Store,
	table string,
	rows []T,
	fields func(T) (id *uuid.UUID, ts *time.Time, siteID uuid.UUID),
	persist func(context.Context, []T) error,
) ([]T, error) {
	var fresh, dedup []T
	for _, row := range rows {
		id, _, _ := fields(row)
		if id == nil {
			continue
		}
		if *id == uuid.Nil {
			fresh = append(fresh, row)
			continue
		}
		dedup = append(dedup, row)
	}
	return createRowsBulkIngest(ctx, store, table, fresh, dedup, false, fields, persist)
}

func createRowsBulkIngest[T any](
	ctx context.Context,
	store *Store,
	table string,
	fresh []T,
	dedup []T,
	boundTimestamp bool,
	fields func(T) (id *uuid.UUID, ts *time.Time, siteID uuid.UUID),
	persist func(context.Context, []T) error,
) ([]T, error) {
	// Normalize timestamps and separate nil-ID rows once. Only preserve
	// boundTimestamp when every dedup row already had a wire timestamp before
	// fallback so retries with missing timestamps are never excluded from scans.
	dedupRows := make([]T, 0, len(dedup))
	dedupIDs := make(map[uuid.UUID]struct{}, len(dedup))
	for _, row := range dedup {
		id, ts, _ := fields(row)
		if id == nil {
			continue
		}
		if ts.IsZero() {
			boundTimestamp = false
			*ts = time.Now()
		}
		if *id == uuid.Nil {
			*id = uuid.New()
			fresh = append(fresh, row)
			continue
		}
		dedupIDs[*id] = struct{}{}
		dedupRows = append(dedupRows, row)
	}

	var missing []T
	seen := make(map[uuid.UUID]struct{}, len(dedupRows)+len(fresh))
	if len(dedupRows) > 0 {
		var err error
		missing, err = filterMissingIngestRows(ctx, store, table, dedupRows, boundTimestamp, fields)
		if err != nil {
			return nil, err
		}
		for id := range dedupIDs {
			seen[id] = struct{}{}
		}
	}

	for _, row := range fresh {
		id, ts, _ := fields(row)
		if id == nil {
			continue
		}
		if ts.IsZero() {
			*ts = time.Now()
		}
		if *id == uuid.Nil {
			*id = uuid.New()
		}
		if _, dup := seen[*id]; dup {
			continue
		}
		seen[*id] = struct{}{}
		missing = append(missing, row)
	}

	if len(missing) == 0 {
		return []T{}, nil
	}
	if err := persist(ctx, missing); err != nil {
		return nil, err
	}
	return missing, nil
}

func filterMissingIngestRows[T any](
	ctx context.Context,
	store *Store,
	table string,
	rows []T,
	boundTimestamp bool,
	fields func(T) (id *uuid.UUID, ts *time.Time, siteID uuid.UUID),
) ([]T, error) {
	ids := make([]uuid.UUID, 0, len(rows))
	seenIDs := make(map[uuid.UUID]struct{}, len(rows))
	siteIDs := make([]uuid.UUID, 0, 4)
	seenSites := make(map[uuid.UUID]struct{}, 4)
	allHaveSite := true
	var minTS, maxTS time.Time
	for _, row := range rows {
		idPtr, tsPtr, sid := fields(row)
		if idPtr == nil || *idPtr == uuid.Nil {
			continue
		}
		value := *idPtr
		if _, dup := seenIDs[value]; dup {
			continue
		}
		seenIDs[value] = struct{}{}
		ids = append(ids, value)
		if sid == uuid.Nil {
			allHaveSite = false
		} else if _, dupSite := seenSites[sid]; !dupSite {
			seenSites[sid] = struct{}{}
			siteIDs = append(siteIDs, sid)
		}
		if boundTimestamp && tsPtr != nil && !tsPtr.IsZero() {
			ts := tsPtr.UTC()
			if minTS.IsZero() || ts.Before(minTS) {
				minTS = ts
			}
			if maxTS.IsZero() || ts.After(maxTS) {
				maxTS = ts
			}
		} else if boundTimestamp {
			boundTimestamp = false
		}
	}
	if len(ids) == 0 {
		return []T{}, nil
	}
	idPlaceholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids)+len(siteIDs)+2)
	// #nosec G202 -- table is selected only by the three typed bulk ingestion methods; placeholders are local "?" tokens.
	query := "SELECT id FROM " + table + " WHERE id IN (" + idPlaceholders + ")"
	for _, value := range ids {
		args = append(args, value)
	}
	if allHaveSite && len(siteIDs) > 0 {
		sitePlaceholders := strings.TrimSuffix(strings.Repeat("?,", len(siteIDs)), ",")
		query += " AND site_id IN (" + sitePlaceholders + ")"
		for _, sid := range siteIDs {
			args = append(args, sid)
		}
	}
	if boundTimestamp && !minTS.IsZero() && !maxTS.IsZero() {
		query += " AND timestamp >= ? AND timestamp <= ?"
		args = append(args, minTS, maxTS)
	}
	existingRows, err := store.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("load existing %s ingest IDs: %w", table, err)
	}
	defer existingRows.Close()
	existing := make(map[uuid.UUID]struct{}, len(ids))
	for existingRows.Next() {
		var value uuid.UUID
		if err := existingRows.Scan(&value); err != nil {
			return nil, fmt.Errorf("scan existing %s ingest ID: %w", table, err)
		}
		existing[value] = struct{}{}
	}
	if err := existingRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate existing %s ingest IDs: %w", table, err)
	}
	missing := make([]T, 0, len(rows)-len(existing))
	for _, row := range rows {
		idPtr, _, _ := fields(row)
		if idPtr == nil || *idPtr == uuid.Nil {
			continue
		}
		value := *idPtr
		if _, ok := existing[value]; ok {
			continue
		}
		existing[value] = struct{}{}
		missing = append(missing, row)
	}
	return missing, nil
}
