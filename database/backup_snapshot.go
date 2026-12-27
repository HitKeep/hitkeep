package database

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"

	"github.com/google/uuid"
)

// RequiredBackupTenantIDs reads the separate catalogs needed to restore
// this control snapshot. The backup worker must pass its export transaction.
func RequiredBackupTenantIDs(ctx context.Context, db sqlQueryContext) ([]uuid.UUID, error) {
	return backupDependencies(db.QueryContext(ctx, `
		SELECT t.id, t.is_default, a.tenant_id IS NULL, EXISTS (
			SELECT 1 FROM data_migrations WHERE name = ?
		)
		FROM tenants t LEFT JOIN tenant_archives a ON t.id = a.tenant_id
		ORDER BY t.created_at`, defaultTenantSplitMarker))
}

// LocalSnapshotTenantIDs reads the same dependencies from a validated
// control directory. Never execute SQL or resolve object URLs from a snapshot.
func (s *Store) LocalSnapshotTenantIDs(ctx context.Context, dir string) ([]uuid.UUID, error) {
	return backupDependencies(s.db.QueryContext(ctx, `
		SELECT t.id, t.is_default, a.tenant_id IS NULL, EXISTS (
			SELECT 1 FROM read_parquet(?) WHERE name = ?
		)
		FROM read_parquet(?) t LEFT JOIN read_parquet(?) a ON t.id = a.tenant_id`,
		filepath.Join(dir, "data_migrations.parquet"), defaultTenantSplitMarker,
		filepath.Join(dir, "tenants.parquet"), filepath.Join(dir, "tenant_archives.parquet")))
}

func backupDependencies(rows *sql.Rows, err error) ([]uuid.UUID, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []uuid.UUID
	seen := make(map[uuid.UUID]bool)
	defaults := 0
	for rows.Next() {
		var id uuid.UUID
		var isDefault, active, split bool
		if err := rows.Scan(&id, &isDefault, &active, &split); err != nil {
			return nil, err
		}
		if id == uuid.Nil || seen[id] {
			return nil, errors.New("empty or duplicate tenant ID in the control snapshot")
		}
		seen[id] = true
		if isDefault {
			defaults++
			// Cloud account closure can archive the default team. Its split
			// file remains the attachment root for every other tenant.
			if !split {
				continue
			}
		} else if !active {
			continue
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if defaults != 1 {
		return nil, errors.New("expected one default tenant in the control snapshot")
	}
	return ids, nil
}
