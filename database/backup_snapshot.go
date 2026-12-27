package database

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"

	"github.com/google/uuid"
)

// LocalSnapshotTenantIDs reads the same active tenant set as restoration.
// The inventory supplies a validated local control directory and a scratch
// in-memory store. Never execute SQL or resolve object URLs from a snapshot.
func (s *Store) LocalSnapshotTenantIDs(ctx context.Context, dir string) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	defaults := 0
	err := s.QueryList(ctx, `
		SELECT t.id, t.is_default, a.tenant_id IS NULL, EXISTS (
			SELECT 1 FROM read_parquet(?) WHERE name = ?
		)
		FROM read_parquet(?) t LEFT JOIN read_parquet(?) a ON t.id = a.tenant_id`,
		func(rows *sql.Rows) error {
			var id uuid.UUID
			var isDefault, active, split bool
			if err := rows.Scan(&id, &isDefault, &active, &split); err != nil {
				return err
			}
			if isDefault {
				defaults++
			}
			if active && (split || !isDefault) {
				ids = append(ids, id)
			}
			return nil
		}, filepath.Join(dir, "data_migrations.parquet"), defaultTenantSplitMarker,
		filepath.Join(dir, "tenants.parquet"), filepath.Join(dir, "tenant_archives.parquet"))
	if err != nil {
		return nil, err
	}
	if defaults != 1 {
		return nil, errors.New("expected one default tenant in the control snapshot")
	}
	return ids, nil
}
