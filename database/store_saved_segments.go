package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"hitkeep/api"
	json "hitkeep/jsonapi"
)

var (
	ErrSegmentInvalid   = errors.New("invalid saved segment")
	ErrSegmentDuplicate = errors.New("segment name already exists")
	ErrSegmentQuota     = errors.New("site segment limit reached")
	ErrSegmentStale     = errors.New("segment revision has changed")
)

const maxSavedSegments = 50

const segmentColumns = "id, site_id, name, filters::VARCHAR, revision, created_at, updated_at"

func segmentNameKey(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

func normalizeDefinition(d api.SegmentDefinition) (api.SegmentDefinition, error) {
	d.Name = strings.TrimSpace(d.Name)
	if d.Name == "" || utf8.RuneCountInString(d.Name) > 80 || strings.IndexFunc(d.Name, unicode.IsControl) >= 0 || len(d.Filters) < 1 || len(d.Filters) > 12 {
		return d, ErrSegmentInvalid
	}
	d.Filters = slices.Clone(d.Filters)
	for i, f := range d.Filters {
		f.Value = strings.TrimSpace(f.Value)
		f.Type = strings.ToLower(strings.TrimSpace(f.Type))
		f.Operator = f.Operator.Effective()
		if !f.Valid() || len(f.Value) > 512 {
			return d, ErrSegmentInvalid
		}
		if f.Type == "qr_code_id" {
			if _, err := uuid.Parse(f.Value); err != nil {
				return d, ErrSegmentInvalid
			}
		}
		d.Filters[i] = f
	}
	return d, nil
}

func scanSegment(row interface{ Scan(...any) error }) (api.SavedSegment, error) {
	var s api.SavedSegment
	var raw string
	if err := row.Scan(&s.ID, &s.SiteID, &s.Name, &raw, &s.Revision, &s.CreatedAt, &s.UpdatedAt); err != nil {
		return s, err
	}
	err := json.Unmarshal([]byte(raw), &s.Filters)
	return s, err
}

func (s *Store) SavedSegment(ctx context.Context, site, id uuid.UUID) (api.SavedSegment, error) {
	return scanSegment(s.db.QueryRowContext(ctx, "SELECT "+segmentColumns+" FROM saved_segments WHERE site_id=? AND id=?", site, id))
}

func (s *Store) SavedSegmentByName(ctx context.Context, site uuid.UUID, name string) (api.SavedSegment, error) {
	return scanSegment(s.db.QueryRowContext(ctx, "SELECT "+segmentColumns+" FROM saved_segments WHERE site_id=? AND name_key=?", site, segmentNameKey(name)))
}

func (s *Store) SavedSegments(ctx context.Context, site uuid.UUID) ([]api.SavedSegment, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+segmentColumns+" FROM saved_segments WHERE site_id=? ORDER BY name_key, id", site)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []api.SavedSegment{}
	for rows.Next() {
		segment, err := scanSegment(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, segment)
	}
	return result, rows.Err()
}

// SaveSegment creates at revision zero or replaces the supplied ID at its last-read revision.
func (s *Store) SaveSegment(ctx context.Context, site, id uuid.UUID, revision int64, d api.SegmentDefinition, audit *AuditEntryParams) (api.SavedSegment, error) {
	var result api.SavedSegment
	creating := id == uuid.Nil
	if revision < 0 || creating != (revision == 0) {
		return result, ErrSegmentInvalid
	}
	d, err := normalizeDefinition(d)
	if err != nil {
		return result, err
	}
	raw, err := json.Marshal(d.Filters)
	if err != nil {
		return result, err
	}
	key := segmentNameKey(d.Name)
	// The single control writer serializes the quota check with its insert.
	s.segmentMu.Lock()
	defer s.segmentMu.Unlock()
	err = runStoreTx(ctx, s.db, func(tx *sql.Tx) error {
		if !creating {
			if err := checkSegmentRevision(ctx, tx, site, id, revision); err != nil {
				return err
			}
		}
		var count, duplicates int
		if err := tx.QueryRowContext(ctx, "SELECT count(seg.id), count(*) FILTER (WHERE seg.name_key=? AND seg.id<>?) FROM sites LEFT JOIN saved_segments seg ON seg.site_id=sites.id WHERE sites.id=? GROUP BY sites.id", key, id, site).Scan(&count, &duplicates); err != nil {
			return err
		}
		if duplicates > 0 {
			return ErrSegmentDuplicate
		}
		if creating && count >= maxSavedSegments {
			return ErrSegmentQuota
		}
		now := time.Now().UTC()
		var row *sql.Row
		if creating {
			row = tx.QueryRowContext(ctx, `
				INSERT INTO saved_segments (id, site_id, name, name_key, filters, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING `+segmentColumns,
				uuid.New(), site, d.Name, key, string(raw), now, now)
		} else {
			row = tx.QueryRowContext(ctx, `
				UPDATE saved_segments SET name=?, name_key=?, filters=?, revision=revision+1, updated_at=?
				WHERE site_id=? AND id=? AND revision=? RETURNING `+segmentColumns,
				d.Name, key, string(raw), now, site, id, revision)
		}
		result, err = scanSegment(row)
		if err != nil {
			return err
		}
		return auditSegment(ctx, tx, audit, result)
	})
	return result, err
}

func checkSegmentRevision(ctx context.Context, tx *sql.Tx, site, id uuid.UUID, revision int64) error {
	var stored int64
	if err := tx.QueryRowContext(ctx, "SELECT revision FROM saved_segments WHERE site_id=? AND id=?", site, id).Scan(&stored); err != nil {
		return err
	}
	if stored != revision {
		return ErrSegmentStale
	}
	return nil
}

func (s *Store) DeleteSegment(ctx context.Context, site, id uuid.UUID, revision int64, audit *AuditEntryParams) error {
	if revision < 1 {
		return ErrSegmentInvalid
	}
	s.segmentMu.Lock()
	defer s.segmentMu.Unlock()
	return runStoreTx(ctx, s.db, func(tx *sql.Tx) error {
		segment, err := scanSegment(tx.QueryRowContext(ctx, "DELETE FROM saved_segments WHERE site_id=? AND id=? AND revision=? RETURNING "+segmentColumns, site, id, revision))
		if errors.Is(err, sql.ErrNoRows) {
			return checkSegmentRevision(ctx, tx, site, id, revision)
		}
		if err != nil {
			return err
		}
		return auditSegment(ctx, tx, audit, segment)
	})
}

func auditSegment(ctx context.Context, tx *sql.Tx, audit *AuditEntryParams, segment api.SavedSegment) error {
	if audit == nil {
		return nil
	}
	entry := *audit
	entry.TargetID = segment.ID.String()
	entry.MetadataJSON = fmt.Sprintf(`{"site_id":"%s","revision":%d,"rule_count":%d}`, segment.SiteID, segment.Revision, len(segment.Filters))
	return appendAuditEntryTx(ctx, tx, entry)
}
