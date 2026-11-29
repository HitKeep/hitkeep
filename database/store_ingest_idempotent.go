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

func createRowsBulkIdempotent[T any](
	ctx context.Context,
	store *Store,
	table string,
	rows []T,
	fields func(T) (id *uuid.UUID, ts *time.Time, siteID uuid.UUID),
	persist func(context.Context, []T) error,
) ([]T, error) {
	var preAssigned, fresh []T
	for _, row := range rows {
		id, ts, _ := fields(row)
		if id == nil {
			continue
		}
		if ts.IsZero() {
			*ts = time.Now()
		}
		if *id == uuid.Nil {
			*id = uuid.New()
			fresh = append(fresh, row)
			continue
		}
		preAssigned = append(preAssigned, row)
	}
	var missing []T
	if len(preAssigned) > 0 {
		var err error
		missing, err = filterMissingIngestRows(ctx, store, table, preAssigned,
			func(row T) uuid.UUID {
				id, _, _ := fields(row)
				return *id
			},
			func(row T) uuid.UUID {
				_, _, siteID := fields(row)
				return siteID
			},
		)
		if err != nil {
			return nil, err
		}
	}
	if len(fresh) > 0 {
		missing = append(missing, fresh...)
	}
	if len(missing) == 0 {
		return []T{}, nil
	}
	if err := persist(ctx, missing); err != nil {
		return nil, err
	}
	return missing, nil
}

func filterMissingIngestRows[T any](ctx context.Context, store *Store, table string, rows []T, id, siteID func(T) uuid.UUID) ([]T, error) {
	ids := make([]uuid.UUID, 0, len(rows))
	seenIDs := make(map[uuid.UUID]struct{}, len(rows))
	siteIDs := make([]uuid.UUID, 0, 4)
	seenSites := make(map[uuid.UUID]struct{}, 4)
	allHaveSite := true
	for _, row := range rows {
		value := id(row)
		if value == uuid.Nil {
			continue
		}
		if _, dup := seenIDs[value]; dup {
			continue
		}
		seenIDs[value] = struct{}{}
		ids = append(ids, value)
		sid := siteID(row)
		if sid == uuid.Nil {
			allHaveSite = false
		} else if _, dupSite := seenSites[sid]; !dupSite {
			seenSites[sid] = struct{}{}
			siteIDs = append(siteIDs, sid)
		}
	}
	if len(ids) == 0 {
		return []T{}, nil
	}
	idPlaceholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids)+len(siteIDs))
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
		value := id(row)
		if value == uuid.Nil {
			continue
		}
		if _, ok := existing[value]; ok {
			continue
		}
		existing[value] = struct{}{}
		missing = append(missing, row)
	}
	return missing, nil
}
