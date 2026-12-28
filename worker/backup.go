package worker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/duckdb/duckdb-go/v2"
	"github.com/google/uuid"

	"hitkeep/database"
	"hitkeep/hklog"
)

// BackupTimestampLayout orders UTC snapshot directories lexicographically.
const BackupTimestampLayout = "2006-01-02T150405Z"

// BackupWorker periodically exports all DuckDB databases to Parquet snapshots.
type BackupWorker struct {
	tenantMgr      *database.TenantStoreManager
	dataPath       string
	backupPath     string
	intervalMin    int
	retentionCount int
	s3Config       *S3Config
	status         *database.BackupStatusTracker
}

// NewBackupWorker creates a BackupWorker. An empty path disables exports.
func NewBackupWorker(
	tenantMgr *database.TenantStoreManager,
	dataPath string,
	backupPath string,
	intervalMin int,
	retentionCount int,
	s3Config *S3Config,
	status *database.BackupStatusTracker,
) *BackupWorker {
	return &BackupWorker{
		tenantMgr:      tenantMgr,
		dataPath:       dataPath,
		backupPath:     strings.TrimSpace(backupPath),
		intervalMin:    intervalMin,
		retentionCount: retentionCount,
		s3Config:       s3Config,
		status:         status,
	}
}

// Start runs the backup worker on a ticker loop. It returns immediately if
// backupPath is empty (backups disabled).
func (w *BackupWorker) Start(ctx context.Context) {
	if w.status != nil {
		if err := w.status.StartMonitoring(w.dataPath, time.Now().UTC()); err != nil {
			hklog.LoggerFromContext(ctx).Error("Backup monitoring unavailable", "error_kind", backupErrorKind(err))
		}
	}
	if w.backupPath == "" {
		return
	}
	if w.intervalMin <= 0 || int64(w.intervalMin) > (1<<63-1)/int64(2*time.Minute) {
		hklog.LoggerFromContext(ctx).Error("Invalid backup interval")
		return
	}

	if IsS3ArchivePath(w.backupPath) {
		hklog.LoggerFromContext(ctx).Info("S3 backup enabled", "interval_min", w.intervalMin, "retention", w.retentionCount)
	} else {
		hklog.LoggerFromContext(ctx).Info("Local backup enabled", "interval_min", w.intervalMin, "retention", w.retentionCount)
	}
	if w.status != nil {
		w.status.SetNextBackup(time.Now().UTC().Add(30 * time.Second))
	}

	// Use a single loop so a slow initial backup cannot overlap the next one.
	ticker := time.NewTicker(time.Duration(w.intervalMin) * time.Minute)
	defer ticker.Stop()
	if !waitForDelay(ctx, 30*time.Second) {
		return
	}
	if err := w.Run(ctx); err != nil {
		logBackupFailure(ctx, "Initial backup run failed", err)
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := w.Run(ctx); err != nil {
				logBackupFailure(ctx, "Backup worker failed", err)
			}
		}
	}
}

// Run executes a single backup cycle: export shared DB + all tenant DBs,
// then prune old snapshots beyond the retention count.
func (w *BackupWorker) Run(ctx context.Context) (err error) {
	if w.status != nil {
		defer func() {
			at := time.Now().UTC()
			if err != nil {
				w.status.SetFailed(at, err.Error())
			} else if saveErr := w.status.SetLastBackup(at); saveErr != nil {
				hklog.LoggerFromContext(ctx).Error("Could not record backup completion", "error_kind", backupErrorKind(saveErr))
			}
			if w.intervalMin > 0 {
				w.status.SetNextBackup(at.Add(time.Duration(w.intervalMin) * time.Minute))
			}
		}()
	}

	timestamp := time.Now().UTC().Format(BackupTimestampLayout)
	hklog.LoggerFromContext(ctx).Debug("Starting database backup", "timestamp", timestamp)

	root := w.backupPath
	local := !IsS3ArchivePath(root)
	if local {
		// Keep partial cycles outside shared/, where restore looks for the latest snapshot.
		if err := os.MkdirAll(root, 0o750); err != nil {
			return fmt.Errorf("backup shared database: %w", &backupStageError{"create_directory", err})
		}
		// Pruning and default restores order controls by their directory names.
		// After a clock change, do not publish a backup behind the latest one.
		controls, readErr := os.ReadDir(filepath.Join(root, "shared"))
		if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
			return &backupStageError{"read_backup_times", readErr}
		}
		for _, entry := range slices.Backward(controls) {
			if entry.Name() < timestamp {
				break
			}
			if _, parseErr := time.Parse(BackupTimestampLayout, entry.Name()); parseErr == nil && entry.IsDir() {
				return &backupStageError{"backup_time_not_newer", errors.New("check local clock and backup timestamps")}
			}
		}
		root, err = os.MkdirTemp(root, ".backup-")
		if err != nil {
			return &backupStageError{"create_directory", err}
		}
		defer os.RemoveAll(root)
	}

	control := w.tenantMgr.Control()
	dirs := []string{"shared"}
	exportTenants := func(tenantIDs []uuid.UUID) error {
		for _, id := range tenantIDs {
			store, err := w.tenantMgr.ForTenant(ctx, id)
			if err != nil {
				return fmt.Errorf("open tenant %s: %w", id, &backupStageError{"tenant_open", err})
			}
			if store == control {
				return &backupStageError{"tenant_open", errors.New("split tenant resolved to the control database")}
			}
			dir := "tenants/" + id.String()
			if err := w.exportDatabase(ctx, store, JoinArchivePath(root, dir, timestamp), nil); err != nil {
				return fmt.Errorf("backup tenant %s database: %w", id, err)
			}
			dirs = append(dirs, dir)
		}
		return nil
	}
	if err := w.exportDatabase(ctx, control, JoinArchivePath(root, "shared", timestamp), exportTenants); err != nil {
		return fmt.Errorf("backup shared database: %w", err)
	}

	if local {
		// Publish shared last. A failed export or rename must never evict a good set.
		for _, dir := range slices.Backward(dirs) {
			dest := filepath.Join(w.backupPath, dir)
			if err := os.MkdirAll(dest, 0o750); err != nil {
				return &backupStageError{"create_directory", err}
			}
			if err := os.Rename(filepath.Join(root, dir, timestamp), filepath.Join(dest, timestamp)); err != nil {
				return &backupStageError{"publish", err}
			}
		}
		w.pruneLocalSnapshots(ctx, dirs)
	}

	hklog.LoggerFromContext(ctx).Info("Database backup completed", "timestamp", timestamp)
	return nil
}

// EXPORT reads committed rows directly, including rows still in the WAL.
// Pin the control snapshot first, then export its tenants. Check for
// cross-catalog changes before writing any control files, including on S3.
func (w *BackupWorker) exportDatabase(ctx context.Context, store *database.Store, dest string, exportTenants func([]uuid.UUID) error) error {
	isS3 := IsS3ArchivePath(dest)
	if !isS3 {
		if err := os.MkdirAll(dest, 0o750); err != nil {
			return &backupStageError{"create_directory", err}
		}
	}
	// EXPORT requires a string literal for the destination.
	query := fmt.Sprintf("EXPORT DATABASE '%s' (FORMAT PARQUET)", strings.ReplaceAll(dest, "'", "''"))
	var revision uint64
	if exportTenants != nil {
		revision = w.tenantMgr.BackupRevision()
	}
	err := store.WithDuckDBSession(ctx, database.DuckDBSessionOptions{
		S3: s3ConfigForSession(isS3, w.s3Config),
	}, func(conn *sql.Conn) error {
		if exportTenants == nil && !isS3 {
			_, err := conn.ExecContext(ctx, query)
			return err
		}
		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		if exportTenants != nil {
			ids, err := database.RequiredBackupTenantIDs(ctx, tx)
			if err != nil {
				return &backupStageError{"tenant_discovery", err}
			}
			if err := exportTenants(ids); err != nil {
				return err
			}
			if revision != w.tenantMgr.BackupRevision() {
				return &backupStageError{"site_layout_changed", errors.New("site analytics changed catalogs during backup")}
			}
		}
		if _, err := tx.ExecContext(ctx, query); err != nil {
			return err
		}
		if isS3 {
			if err := exportS3Scripts(ctx, tx, dest); err != nil {
				return &backupStageError{"export_scripts", err}
			}
		}
		return tx.Commit()
	})
	if err != nil {
		if _, ok := errors.AsType[*backupStageError](err); ok {
			return err
		}
		return &backupStageError{"export", err}
	}
	return nil
}

// DuckDB 2.0.1 writes the Parquet objects but leaves the two SQL file
// handles unclosed on S3. Generate just the scripts from a schema-only copy
// and use COPY's finalized BLOB writer. Keep the data on the direct S3 path.
func exportS3Scripts(ctx context.Context, tx *sql.Tx, dest string) error {
	dir, err := os.MkdirTemp("", "hitkeep-schema-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	var source string
	if err := tx.QueryRowContext(ctx, "SELECT current_database()").Scan(&source); err != nil {
		return err
	}
	alias := "snapshot_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	for _, stmt := range []string{
		"ATTACH ':memory:' AS " + alias,
		`COPY FROM DATABASE "` + strings.ReplaceAll(source, `"`, `""`) + `" TO ` + alias + " (SCHEMA)",
		"EXPORT DATABASE " + alias + " TO '" + strings.ReplaceAll(dir, "'", "''") + "' (FORMAT PARQUET)",
		"DETACH " + alias,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	for _, name := range []string{"load.sql", "schema.sql"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		if name == "load.sql" {
			local := strings.ReplaceAll(filepath.ToSlash(dir), "'", "''")
			data = []byte(strings.ReplaceAll(string(data), local, strings.ReplaceAll(dest, "'", "''")))
		}
		if _, err := tx.ExecContext(ctx, "COPY (SELECT $1::BLOB) TO $2 (FORMAT BLOB)", data, JoinArchivePath(dest, name)); err != nil {
			return err
		}
	}
	return nil
}

// Only published control snapshots count towards retention. A partial
// publish may have left a newer tenant directory without a matching control.
func (w *BackupWorker) pruneLocalSnapshots(ctx context.Context, dirs []string) {
	keep := max(1, w.retentionCount)
	retained := make(map[string]bool)
	for _, dir := range dirs { // shared is always first
		if dir != "shared" && len(retained) == 0 {
			return
		}
		base := filepath.Join(w.backupPath, dir)
		entries, err := os.ReadDir(base)
		if err != nil {
			hklog.LoggerFromContext(ctx).Warn("Could not read backup directory for pruning", "dir", base, "error_kind", backupErrorKind(err))
			return
		}
		for _, entry := range slices.Backward(entries) {
			name := entry.Name()
			if !entry.IsDir() || retained[name] {
				continue
			}
			if _, err := time.Parse(BackupTimestampLayout, name); err != nil {
				continue
			}
			if dir == "shared" && len(retained) < keep {
				retained[name] = true
				continue
			}
			path := filepath.Join(base, name)
			if err := os.RemoveAll(path); err != nil {
				hklog.LoggerFromContext(ctx).Error("Failed to prune old backup snapshot", "path", path, "error_kind", backupErrorKind(err))
				return
			}
		}
	}
}

type backupStageError struct {
	stage string
	err   error
}

func (e *backupStageError) Error() string { return e.stage + ": " + backupErrorKind(e.err) }
func (e *backupStageError) Unwrap() error { return e.err }

func backupErrorKind(err error) string {
	e, _ := errors.AsType[*duckdb.Error](err)
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, os.ErrNotExist):
		return "not_found"
	case errors.Is(err, os.ErrPermission) || (e != nil && e.Type == duckdb.ErrorTypePermission):
		return "permission_denied"
	case e != nil && e.Type == duckdb.ErrorTypeIO:
		return "io"
	case e != nil && (e.Type == duckdb.ErrorTypeHTTP || e.Type == duckdb.ErrorTypeNetwork):
		return "network"
	default:
		return "backup_failed"
	}
}

func logBackupFailure(ctx context.Context, message string, err error) {
	logger := hklog.LoggerFromContext(ctx)
	if failure, ok := errors.AsType[*backupStageError](err); ok {
		logger = logger.With("stage", failure.stage)
	}
	logger.Error(message, "error_kind", backupErrorKind(err))
}
