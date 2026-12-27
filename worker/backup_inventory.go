package worker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/database"
)

// LocalBackupInventory is an accounting of local dependencies, never a
// deletion plan. It does not verify the contents of every analytics file.
type LocalBackupInventory struct {
	Controls          int
	Required          int
	Unreferenced      int
	UnreferencedBytes int64
}

type backupDependency struct {
	tenant uuid.UUID
	stamp  string
}

var errAmbiguousBackup = errors.New("some local snapshots are missing, partial, unreadable or linked")

// InspectLocalBackups considers every published control, including copies
// older than the configured rotation count. Never inspect a live catalog.
func InspectLocalBackups(ctx context.Context, root string) (LocalBackupInventory, error) {
	var empty LocalBackupInventory
	if strings.TrimSpace(root) == "" || strings.Contains(root, "://") || strings.HasPrefix(filepath.ToSlash(root), "//") || strings.HasPrefix(root, `\\`) {
		return empty, errors.New("a local backup directory is required")
	}
	abs, err := filepath.Abs(root)
	if err != nil || strings.ContainsAny(abs, "*?[") {
		return empty, errors.New("a literal local backup directory is required")
	}
	entries, err := readBackupDir(abs)
	if err != nil {
		return empty, errAmbiguousBackup
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".backup-") {
			return empty, errAmbiguousBackup
		}
	}
	controls, err := readBackupDir(filepath.Join(abs, "shared"))
	if err != nil {
		return empty, errAmbiguousBackup
	}
	scratch := database.NewStore(":memory:", database.WithThreads(1), database.WithMemoryLimit("64MB"), database.WithCheckpointInterval(0))
	if err := scratch.Connect(); err != nil {
		return empty, errors.New("the in-memory inventory reader could not start")
	}
	defer scratch.Close()
	if err := scratch.Exec(ctx, "SET temp_directory=''"); err != nil {
		return empty, errors.New("the inventory reader could not disable temporary storage")
	}
	var result LocalBackupInventory
	required := make(map[backupDependency]bool)
	oldest := ""
	for _, control := range controls {
		stamp := control.Name()
		if !backupStamp(stamp) {
			continue
		}
		dir := filepath.Join(abs, "shared", stamp)
		if _, err := snapshotFiles(dir, "data_migrations.parquet", "tenants.parquet", "tenant_archives.parquet"); err != nil {
			return empty, errAmbiguousBackup
		}
		ids, err := scratch.LocalSnapshotTenantIDs(ctx, dir)
		if err != nil {
			return empty, errAmbiguousBackup
		}
		if oldest == "" {
			oldest = stamp // os.ReadDir sorts names chronologically for this layout.
		}
		result.Controls++
		for _, id := range ids {
			required[backupDependency{id, stamp}] = true
		}
	}
	if result.Controls == 0 {
		return empty, errAmbiguousBackup
	}
	result.Required = len(required)
	tenantRoot := filepath.Join(abs, "tenants")
	tenants, err := readBackupDir(tenantRoot)
	if err != nil && !(errors.Is(err, os.ErrNotExist) && result.Required == 0) {
		return empty, errAmbiguousBackup
	}
	for _, tenant := range tenants {
		id, err := uuid.Parse(tenant.Name())
		if err != nil || id.String() != tenant.Name() {
			continue
		}
		dir := filepath.Join(tenantRoot, tenant.Name())
		snapshots, err := readBackupDir(dir)
		if err != nil {
			return empty, errAmbiguousBackup
		}
		for _, snapshot := range snapshots {
			if ctx.Err() != nil {
				return empty, ctx.Err()
			}
			stamp := snapshot.Name()
			if !backupStamp(stamp) {
				continue
			}
			size, err := snapshotFiles(filepath.Join(dir, stamp), "hits.parquet")
			if err != nil {
				return empty, errAmbiguousBackup
			}
			key := backupDependency{id, stamp}
			if required[key] {
				delete(required, key)
			} else if stamp < oldest {
				result.Unreferenced++
				result.UnreferencedBytes += size
			} else {
				// A tenant-only publish can precede its control snapshot.
				return empty, errAmbiguousBackup
			}
		}
	}
	if len(required) > 0 {
		return empty, errAmbiguousBackup
	}
	return result, nil
}

func backupStamp(name string) bool {
	at, err := time.Parse(BackupTimestampLayout, name)
	return err == nil && at.Format(BackupTimestampLayout) == name
}

func readBackupDir(path string) ([]os.DirEntry, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errAmbiguousBackup
	}
	return os.ReadDir(path)
}

func snapshotFiles(path string, metadata ...string) (int64, error) {
	entries, err := readBackupDir(path)
	if err != nil {
		return 0, err
	}
	var size int64
	files := make(map[string]bool, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return 0, errAmbiguousBackup
		}
		files[entry.Name()] = true
		size += info.Size()
	}
	for _, name := range append(metadata, "schema.sql", "load.sql") {
		if !files[name] {
			return 0, errAmbiguousBackup
		}
	}
	return size, nil
}
