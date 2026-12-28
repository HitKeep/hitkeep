package hitkeepcmd

import (
	"bufio"
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/klauspost/compress/zstd"
	"github.com/spf13/afero"

	"hitkeep/config"
	"hitkeep/database"
	json "hitkeep/jsonapi"
	"hitkeep/worker"
)

func recoveryExit(code int) error {
	if code == 0 {
		return nil
	}
	return &ExitError{Code: code}
}

func recoveryFlagExit(err error) error {
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	return recoveryExit(2)
}

// A positional argument stops flag parsing. Never silently use configured
// paths when the intended destination or tenant was left unparsed.
func parseRecoveryFileFlags(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		err := errors.New("unexpected positional argument. Use -help for flags and -yes without a separate value")
		fmt.Fprintln(fs.Output(), err)
		return err
	}
	// A quoted empty shell variable must never select the configured
	// database, latest snapshot, or default tenant. Omitted flags still can.
	var invalid error
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "db", "data-path", "archive-path", "tenant", "snapshot":
			if invalid == nil && strings.TrimSpace(f.Value.String()) == "" {
				invalid = fmt.Errorf("-%s cannot be blank. Omit the flag to use its default", f.Name)
			}
		}
	})
	if invalid != nil {
		fmt.Fprintln(fs.Output(), invalid)
	}
	return invalid
}

// confirm reads the operator's answer and reports whether it was "yes".
func (r recoveryCommand) confirm(prompt string) bool {
	fmt.Fprint(r.out, prompt)
	scanner := bufio.NewScanner(r.in)
	scanner.Scan()
	if strings.TrimSpace(scanner.Text()) != "yes" {
		fmt.Fprintln(r.out, "Aborted.")
		return false
	}
	return true
}

type recoveryCommand struct {
	ctx        context.Context
	fs         afero.Fs
	in         io.Reader
	out        io.Writer
	errOut     io.Writer
	logger     *slog.Logger
	configFile string
}

// Recover handles the "hitkeep recover <subcommand>" family of commands.
// These are offline recovery operations that require HitKeep to be stopped
// (DuckDB allows only one writer at a time).
func Recover(ctx context.Context, fs afero.Fs, args []string, in io.Reader, out, errOut io.Writer, logger *slog.Logger, configFile string) error {
	if len(args) == 0 {
		fmt.Fprintln(errOut, recoverUsage)
		return recoveryExit(1)
	}

	r := recoveryCommand{ctx: ctx, fs: fs, in: in, out: out, errOut: errOut, logger: logger, configFile: configFile}
	switch args[0] {
	case "disable-2fa":
		return r.recoverDisable2FA(args[1:])
	case "inspect-backups":
		return r.inspectBackups(args[1:])
	case "restore-backup":
		return r.recoverRestoreBackup(args[1:])
	case "restore-database-bundle":
		return r.recoverRestoreDatabaseBundle(args[1:])
	case "rebuild-default-tenant":
		return r.recoverRebuildDefaultTenant(args[1:])
	case "import-archives":
		return r.recoverImportArchives(args[1:])
	default:
		//nolint:gosec // G705: writes to stderr, not an HTTP response; %q safely quotes the argument.
		fmt.Fprintf(errOut, "Unknown recover subcommand: %q\n\n%s\n", args[0], recoverUsage)
		return recoveryExit(1)
	}
}

const recoverUsage = `Usage: hitkeep recover <subcommand> [flags]

Subcommands:
  disable-2fa      Remove all 2FA methods (TOTP + passkeys) for a user.
                   Allows the user to log in with email/password again.
  inspect-backups  Count local snapshot dependencies without changing files.
  restore-backup   Restore databases from a backup snapshot.
  restore-database-bundle
                   Restore the exact database and WAL files retained before
                   an automatic DuckDB recovery.
  rebuild-default-tenant
                   Recreate a missing default tenant database as an empty,
                   schema-migrated file when no backup exists. Analytics
                   history is NOT restored.
  import-archives  Import local retention archive parquet exports back into
                   a tenant database, for example after rebuild-default-tenant.
                   Use a fresh copy. Files commit separately, even if a later file fails.

Flags for disable-2fa:
  -email string   User email address (required)
  -db    string   Path to hitkeep.db (default: same as server config)
  -yes            Skip interactive confirmation prompt

Flags for inspect-backups:
  -from string   Local backup root (required)

Flags for restore-backup:
  -from      string   Backup source path (required) — local dir or s3://
  -snapshot  string   Specific snapshot timestamp (default: latest local)
  -db        string   Target hitkeep.db path (default: same as server config)
  -data-path string   Target data directory (default: same as server config)
  -yes                Skip confirmation prompt
  -s3-access-key-id, -s3-secret-access-key, -s3-session-token, -s3-region, -s3-endpoint,
  -s3-url-style, -s3-use-ssl   (fall back to HITKEEP_S3_* env vars)

Flags for restore-database-bundle:
  -from string   Recovery bundle directory containing manifest.json (required)
  -db   string   Target hitkeep.db path (default: same as server config)
  -yes           Skip interactive confirmation prompt

Flags for rebuild-default-tenant:
  -db        string   Path to hitkeep.db (default: same as server config)
  -data-path string   Tenant data directory (default: same as server config)
  -yes                Skip interactive confirmation prompt

Flags for import-archives:
  -db           string   Path to hitkeep.db (default: same as server config)
  -data-path    string   Tenant data directory (default: same as server config)
  -archive-path string   Local archive root containing tenants/ (default: same as server config)
  -tenant       string   Tenant ID to import into (default: the default tenant)
  -yes                   Skip interactive confirmation prompt

NOTE: Stop HitKeep before recovery commands that write to a database.
      Run inspect-backups between local backup cycles.`

type databaseRecoveryBundleManifest struct {
	Version   int                              `json:"version"`
	Artifacts []databaseRecoveryBundleArtifact `json:"artifacts"`
}

type databaseRecoveryBundleArtifact struct {
	Name         string `json:"name"`
	OriginalSize int64  `json:"original_size"`
	SHA256       string `json:"sha256"`
}

func (r recoveryCommand) recoverDisable2FA(args []string) error {
	fs := flag.NewFlagSet("disable-2fa", flag.ContinueOnError)
	fs.SetOutput(r.errOut)
	email := fs.String("email", "", "User email address (required)")
	dbPath := fs.String("db", "", "Path to hitkeep.db (defaults to server config value)")
	yes := fs.Bool("yes", false, "Skip confirmation prompt")
	if err := fs.Parse(args); err != nil {
		return recoveryFlagExit(err)
	}

	if *email == "" {
		fmt.Fprintln(r.errOut, "Error: -email is required")
		fmt.Fprintln(r.errOut)
		fs.Usage()
		return recoveryExit(1)
	}

	// Resolve DB path: flag overrides config default
	if *dbPath == "" {
		conf, err := config.LoadArgs(r.fs, nil, r.configFile, r.logger)
		if err != nil {
			return fmt.Errorf("load recovery configuration: %w", err)
		}
		*dbPath = conf.DBPath
	}

	ctx := r.ctx

	// ---- Connect --------------------------------------------------------
	fmt.Fprintf(r.out, "HitKeep Recovery — Disable 2FA\n")
	fmt.Fprintf(r.out, "================================\n")
	fmt.Fprintf(r.out, "DB:    %s\n", *dbPath)
	fmt.Fprintf(r.out, "User:  %s\n\n", *email)

	store, err := database.OpenMigratedStore(ctx, *dbPath)
	if err != nil {
		fmt.Fprintf(r.errOut, "Error: could not open database: %v\n", err)
		fmt.Fprintln(r.errOut, "Make sure HitKeep is stopped before running recovery commands.")
		return recoveryExit(1)
	}
	defer store.Close()

	// ---- Look up user ---------------------------------------------------
	user, err := store.GetUserByEmail(ctx, *email)
	if err != nil {
		fmt.Fprintf(r.errOut, "Error: database lookup failed: %v\n", err)
		return recoveryExit(1)
	}
	if user == nil {
		fmt.Fprintf(r.errOut, "Error: no user found with email %q\n", *email)
		return recoveryExit(1)
	}

	name := strings.TrimSpace(user.GivenName + " " + user.LastName)
	if name == "" {
		name = "(no name set)"
	}
	fmt.Fprintf(r.out, "Found user: %s (%s)\n\n", name, user.Email)

	// ---- Inventory active 2FA ------------------------------------------
	hasTOTP, err := store.HasEnabledTOTP(ctx, user.ID)
	if err != nil {
		fmt.Fprintf(r.errOut, "Error: could not check TOTP status: %v\n", err)
		return recoveryExit(1)
	}

	passkeys, err := store.ListUserPasskeys(ctx, user.ID)
	if err != nil {
		fmt.Fprintf(r.errOut, "Error: could not list passkeys: %v\n", err)
		return recoveryExit(1)
	}
	recoveryCodesRemaining, err := store.CountActiveRecoveryCodes(ctx, user.ID)
	if err != nil {
		fmt.Fprintf(r.errOut, "Error: could not count recovery codes: %v\n", err)
		return recoveryExit(1)
	}

	if !hasTOTP && len(passkeys) == 0 && recoveryCodesRemaining == 0 {
		fmt.Fprintln(r.out, "No 2FA methods are active for this user. Nothing to do.")
		return nil
	}

	fmt.Fprintln(r.out, "Active 2FA methods:")
	if hasTOTP {
		fmt.Fprintln(r.out, "  TOTP:     enabled")
	} else {
		fmt.Fprintln(r.out, "  TOTP:     not enabled")
	}
	if len(passkeys) > 0 {
		fmt.Fprintf(r.out, "  Passkeys: %d\n", len(passkeys))
		for _, pk := range passkeys {
			fmt.Fprintf(r.out, "    - %s\n", pk.Name)
		}
	} else {
		fmt.Fprintln(r.out, "  Passkeys: none")
	}
	if recoveryCodesRemaining > 0 {
		fmt.Fprintf(r.out, "  Recovery codes: %d active\n", recoveryCodesRemaining)
	} else {
		fmt.Fprintln(r.out, "  Recovery codes: none")
	}

	fmt.Fprintln(r.out)
	fmt.Fprintln(r.out, "This will:")
	if hasTOTP {
		fmt.Fprintln(r.out, "  • Disable TOTP authenticator")
	}
	if len(passkeys) > 0 {
		fmt.Fprintf(r.out, "  • Delete %d passkey(s)\n", len(passkeys))
	}
	if recoveryCodesRemaining > 0 {
		fmt.Fprintf(r.out, "  • Invalidate %d recovery code(s)\n", recoveryCodesRemaining)
	}
	fmt.Fprintln(r.out, "  • Invalidate all remember-me sessions")
	fmt.Fprintln(r.out)

	// ---- Confirm -------------------------------------------------------
	if !*yes {
		if !r.confirm(`Type "yes" to confirm: `) {
			return nil
		}
		fmt.Fprintln(r.out)
	}

	// ---- Execute -------------------------------------------------------
	result, err := store.DisableUserMFA(ctx, user.ID)
	if err != nil {
		fmt.Fprintf(r.errOut, "Error: could not disable MFA: %v\n", err)
		return recoveryExit(1)
	}

	if result.TOTPDisabled {
		fmt.Fprintln(r.out, "✓ TOTP disabled")
	}
	if result.PasskeysDeleted > 0 {
		fmt.Fprintf(r.out, "✓ Deleted %d passkey(s)\n", result.PasskeysDeleted)
	}
	if recoveryCodesRemaining > 0 {
		fmt.Fprintf(r.out, "✓ Invalidated %d recovery code(s)\n", recoveryCodesRemaining)
	}
	if result.SessionsInvalidated > 0 {
		fmt.Fprintf(r.out, "✓ Invalidated %d remember-me session(s)\n", result.SessionsInvalidated)
	} else {
		fmt.Fprintln(r.out, "✓ Remember-me sessions invalidated")
	}

	fmt.Fprintf(r.out, "\nDone. %s can now log in with email and password.\n", user.Email)
	return nil
}

func (r recoveryCommand) recoverRestoreDatabaseBundle(args []string) error {
	fs := flag.NewFlagSet("restore-database-bundle", flag.ContinueOnError)
	fs.SetOutput(r.errOut)
	from := fs.String("from", "", "Recovery bundle directory containing manifest.json (required)")
	dbPath := fs.String("db", "", "Target hitkeep.db path (defaults to server config value)")
	yes := fs.Bool("yes", false, "Skip confirmation prompt")
	if err := parseRecoveryFileFlags(fs, args); err != nil {
		return recoveryFlagExit(err)
	}
	if strings.TrimSpace(*from) == "" {
		fmt.Fprintln(r.errOut, "Error: -from is required")
		fs.Usage()
		return recoveryExit(1)
	}
	// An explicit target still uses the configured recovery directory.
	conf, err := config.LoadArgs(r.fs, nil, r.configFile, r.logger)
	if err != nil {
		return fmt.Errorf("load recovery configuration: %w", err)
	}
	if strings.TrimSpace(*dbPath) == "" {
		*dbPath = conf.DBPath
	}

	manifest, err := readDatabaseRecoveryBundle(*from)
	if err != nil {
		fmt.Fprintf(r.errOut, "Error: invalid recovery bundle: %v\n", err)
		return recoveryExit(1)
	}
	fmt.Fprintln(r.out, "HitKeep Recovery — Restore Database Bundle")
	fmt.Fprintln(r.out, "==========================================")
	fmt.Fprintf(r.out, "Source:    %s\n", *from)
	fmt.Fprintf(r.out, "Target DB: %s\n", *dbPath)
	fmt.Fprintln(r.out)
	fmt.Fprintln(r.out, "This restores the exact pre-recovery database and WAL state.")
	fmt.Fprintln(r.out, "It may intentionally restore the original DuckDB failure for rollback or forensic work.")
	fmt.Fprintln(r.out)
	if !*yes {
		if !r.confirm(`Type "yes" to confirm: `) {
			return nil
		}
	}

	if err := restoreDatabaseRecoveryBundle(*from, *dbPath, manifest, conf.DBRecoveryPath, filepath.Join(conf.DataPath, "recovery")); err != nil {
		fmt.Fprintf(r.errOut, "Error restoring database recovery bundle: %v\n", err)
		return recoveryExit(1)
	}
	fmt.Fprintln(r.out, "Database recovery bundle restored successfully.")
	return nil
}

func readDatabaseRecoveryBundle(bundleDir string) (databaseRecoveryBundleManifest, error) {
	data, err := os.ReadFile(filepath.Join(bundleDir, "manifest.json"))
	if err != nil {
		return databaseRecoveryBundleManifest{}, err
	}
	var manifest databaseRecoveryBundleManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return databaseRecoveryBundleManifest{}, err
	}
	if manifest.Version != 1 {
		return databaseRecoveryBundleManifest{}, fmt.Errorf("unsupported manifest version %d", manifest.Version)
	}
	if len(manifest.Artifacts) == 0 {
		return databaseRecoveryBundleManifest{}, fmt.Errorf("manifest has no artifacts")
	}
	hasDatabase := false
	for _, artifact := range manifest.Artifacts {
		switch artifact.Name {
		case "database.zst":
			hasDatabase = true
		case "wal.zst":
		default:
			return databaseRecoveryBundleManifest{}, fmt.Errorf("unsupported artifact %q", artifact.Name)
		}
		if artifact.OriginalSize < 0 || len(strings.TrimSpace(artifact.SHA256)) != sha256.Size*2 {
			return databaseRecoveryBundleManifest{}, fmt.Errorf("invalid metadata for artifact %q", artifact.Name)
		}
	}
	if !hasDatabase {
		return databaseRecoveryBundleManifest{}, fmt.Errorf("manifest has no database artifact")
	}
	return manifest, nil
}

func restoreDatabaseRecoveryBundle(bundleDir, targetPath string, manifest databaseRecoveryBundleManifest, recoveryRoots ...string) error {
	if err := database.CheckRestoreTarget(targetPath, recoveryRoots...); err != nil {
		return err
	}
	targetDir := filepath.Dir(targetPath)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return fmt.Errorf("create target directory: %w", err)
	}
	tempBase := filepath.Join(targetDir, fmt.Sprintf(".%s.bundle-restore-%d.tmp", filepath.Base(targetPath), time.Now().UTC().UnixNano()))
	tempWal := tempBase + ".wal"
	defer func() {
		_ = os.Remove(tempBase)
		_ = os.Remove(tempWal)
	}()

	for _, artifact := range manifest.Artifacts {
		target := tempBase
		if artifact.Name == "wal.zst" {
			target = tempWal
		}
		if err := decompressRecoveryBundleArtifact(
			filepath.Join(bundleDir, artifact.Name),
			target,
			artifact,
		); err != nil {
			return err
		}
	}

	backupPath, err := moveExistingDatabaseAside(targetPath)
	if err != nil {
		return err
	}
	return activateRestoredDatabase(tempBase, tempWal, targetPath, backupPath)
}

func decompressRecoveryBundleArtifact(sourcePath, targetPath string, artifact databaseRecoveryBundleArtifact) error {
	source, err := os.Open(sourcePath)
	if err != nil {
		return fmt.Errorf("open recovery artifact %q: %w", artifact.Name, err)
	}
	defer source.Close()
	target, err := os.OpenFile(targetPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("create restored artifact %q: %w", artifact.Name, err)
	}
	defer target.Close()
	decoder, err := zstd.NewReader(source, zstd.WithDecoderConcurrency(1), zstd.WithDecoderLowmem(true))
	if err != nil {
		return fmt.Errorf("create recovery artifact decoder %q: %w", artifact.Name, err)
	}
	defer decoder.Close()
	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(target, hash), decoder)
	if err != nil {
		return fmt.Errorf("decompress recovery artifact %q: %w", artifact.Name, err)
	}
	if written != artifact.OriginalSize {
		return fmt.Errorf("recovery artifact %q size mismatch", artifact.Name)
	}
	if actual := hex.EncodeToString(hash.Sum(nil)); !strings.EqualFold(actual, artifact.SHA256) {
		return fmt.Errorf("recovery artifact %q checksum mismatch", artifact.Name)
	}
	if err := target.Sync(); err != nil {
		return fmt.Errorf("sync restored artifact %q: %w", artifact.Name, err)
	}
	return nil
}

func restoreMovedDatabaseBackup(targetPath, backupPath string) error {
	if backupPath == "" {
		return nil
	}
	var restoreErrors []error
	if fileExistsForRestore(backupPath) {
		if err := os.Rename(backupPath, targetPath); err != nil {
			restoreErrors = append(restoreErrors, fmt.Errorf("restore database: %w", err))
		}
	}
	if fileExistsForRestore(backupPath + ".wal") {
		if err := os.Rename(backupPath+".wal", targetPath+".wal"); err != nil {
			restoreErrors = append(restoreErrors, fmt.Errorf("restore WAL: %w", err))
		}
	}
	return errors.Join(restoreErrors...)
}

func activateRestoredDatabase(tempDatabasePath, tempWALPath, targetPath, backupPath string) (retErr error) {
	defer func() {
		if retErr == nil {
			return
		}
		_ = os.Remove(targetPath)
		_ = os.Remove(targetPath + ".wal")
		if restoreErr := restoreMovedDatabaseBackup(targetPath, backupPath); restoreErr != nil {
			retErr = fmt.Errorf("%w (failed to restore original database: %v)", retErr, restoreErr)
		}
	}()

	if err := os.Rename(tempDatabasePath, targetPath); err != nil {
		return fmt.Errorf("activate restored database: %w", err)
	}
	if fileExistsForRestore(tempWALPath) {
		if err := os.Rename(tempWALPath, targetPath+".wal"); err != nil {
			return fmt.Errorf("activate restored WAL: %w", err)
		}
	}
	if err := os.Chmod(targetPath, 0o600); err != nil {
		return fmt.Errorf("secure restored database: %w", err)
	}
	if fileExistsForRestore(targetPath + ".wal") {
		if err := os.Chmod(targetPath+".wal", 0o600); err != nil {
			return fmt.Errorf("secure restored WAL: %w", err)
		}
	}
	return nil
}

func fileExistsForRestore(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (r recoveryCommand) inspectBackups(args []string) error {
	fs := flag.NewFlagSet("inspect-backups", flag.ContinueOnError)
	fs.SetOutput(r.errOut)
	var from string
	fs.Func("from", "Local backup root (required)", func(value string) error {
		if from != "" || strings.TrimSpace(value) == "" {
			return errors.New("supply one local backup root")
		}
		from = value
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return recoveryFlagExit(err)
	}
	if fs.NArg() != 0 || from == "" {
		fmt.Fprintln(r.errOut, "Supply only -from with a local backup root.")
		return recoveryExit(2)
	}
	inventory, err := worker.InspectLocalBackups(r.ctx, from)
	if err != nil {
		fmt.Fprintf(r.errOut, "Inventory incomplete because %v. No files changed.\n", err)
		return recoveryExit(1)
	}
	fmt.Fprintf(r.out, "Control snapshots %d\nRequired tenant snapshots %d\nUnreferenced tenant snapshots %d (%d bytes)\n",
		inventory.Controls, inventory.Required, inventory.Unreferenced, inventory.UnreferencedBytes)
	fmt.Fprintln(r.out, "Read-only inventory. Review unreferenced snapshots separately. No files changed.")
	return nil
}

func (r recoveryCommand) recoverRestoreBackup(args []string) error {
	fs := flag.NewFlagSet("restore-backup", flag.ContinueOnError)
	fs.SetOutput(r.errOut)
	from := fs.String("from", "", "Backup source path (required) — local dir or s3://")
	snapshot := fs.String("snapshot", "", "Specific snapshot timestamp (default: latest)")
	dbPath := fs.String("db", "", "Target hitkeep.db path (defaults to server config value)")
	dataPath := fs.String("data-path", "", "Target data directory (defaults to server config value)")
	yes := fs.Bool("yes", false, "Skip confirmation prompt")

	s3AccessKeyID := fs.String("s3-access-key-id", "", "S3 access key ID")
	s3SecretAccessKey := fs.String("s3-secret-access-key", "", "S3 secret access key")
	s3SessionToken := fs.String("s3-session-token", "", "S3 session token")
	s3Region := fs.String("s3-region", "", "S3 region")
	s3Endpoint := fs.String("s3-endpoint", "", "S3 custom endpoint")
	s3URLStyle := fs.String("s3-url-style", "", "S3 URL style: path or vhost")
	s3UseSSL := fs.Bool("s3-use-ssl", true, "S3 use SSL")

	if err := parseRecoveryFileFlags(fs, args); err != nil {
		return recoveryFlagExit(err)
	}
	s3UseSSLSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "s3-use-ssl" {
			s3UseSSLSet = true
		}
	})

	if *from == "" {
		fmt.Fprintln(r.errOut, "Error: -from is required")
		fmt.Fprintln(r.errOut)
		fs.Usage()
		return recoveryExit(1)
	}

	// Resolve defaults from config.
	conf, err := config.LoadArgs(r.fs, nil, r.configFile, r.logger)
	if err != nil {
		return fmt.Errorf("load recovery configuration: %w", err)
	}
	if *dbPath == "" {
		*dbPath = conf.DBPath
	}
	if *dataPath == "" {
		*dataPath = conf.DataPath
	}

	isS3Source := worker.IsS3ArchivePath(*from)

	// Find snapshot.
	snapshotName := *snapshot
	if snapshotName == "" {
		if isS3Source {
			fmt.Fprintln(r.errOut, "Error: -snapshot is required when restoring from S3 (directory listing not supported)")
			return recoveryExit(1)
		}
		var err error
		snapshotName, err = findLatestLocalSnapshot(filepath.Join(*from, "shared"))
		if err != nil {
			fmt.Fprintf(r.errOut, "Error: could not find latest snapshot: %v\n", err)
			return recoveryExit(1)
		}
	}

	// Print summary.
	fmt.Fprintf(r.out, "HitKeep Recovery — Restore Backup\n")
	fmt.Fprintf(r.out, "====================================\n")
	fmt.Fprintf(r.out, "Source:     %s\n", *from)
	fmt.Fprintf(r.out, "Snapshot:   %s\n", snapshotName)
	fmt.Fprintf(r.out, "Target DB:  %s\n", *dbPath)
	fmt.Fprintf(r.out, "Data Path:  %s\n", *dataPath)
	fmt.Fprintln(r.out, "Tenants:    discovered from the restored control snapshot")
	fmt.Fprintln(r.out)

	// Confirm.
	if !*yes {
		if !r.confirm(`Type "yes" to confirm restore: `) {
			return nil
		}
		fmt.Fprintln(r.out)
	}

	// Build S3 config if source is S3.
	var s3Conf *worker.S3Config
	if isS3Source {
		s3Conf = resolveRestoreS3Config(conf, restoreS3Options{
			accessKeyID:     *s3AccessKeyID,
			secretAccessKey: *s3SecretAccessKey,
			sessionToken:    *s3SessionToken,
			region:          *s3Region,
			endpoint:        *s3Endpoint,
			urlStyle:        *s3URLStyle,
			useSSL:          *s3UseSSL,
			useSSLSet:       s3UseSSLSet,
		})
	}

	// The control and tenant files can come from different data roots.
	// Either can still have a repair from before a custom path was set.
	recoveryRoots := []string{conf.DBRecoveryPath}
	for _, data := range []string{conf.DataPath, *dataPath} {
		if dir := filepath.Join(data, "recovery"); !slices.Contains(recoveryRoots, dir) {
			recoveryRoots = append(recoveryRoots, dir)
		}
	}
	if err := r.restoreSnapshot(*dbPath, *dataPath, *from, snapshotName, s3Conf, recoveryRoots...); err != nil {
		fmt.Fprintf(r.errOut, "Error %v\n", err)
		return recoveryExit(1)
	}
	fmt.Fprintln(r.out, "\nRestore completed successfully.")
	return nil
}

type stagedDatabase struct {
	target, temp, previous string
}

// Import the entire set before touching any original database or WAL. Stage
// each file next to its target so activation is a same-filesystem rename.
func (r recoveryCommand) restoreSnapshot(dbPath, dataPath, root, snapshot string, s3 *worker.S3Config, recoveryRoots ...string) error {
	if len(recoveryRoots) == 0 {
		recoveryRoots = []string{filepath.Join(dataPath, "recovery")}
	}
	var staged []stagedDatabase
	defer func() {
		for _, db := range staged {
			_ = os.RemoveAll(filepath.Dir(db.temp))
		}
	}()

	var tenantIDs []string
	stage := func(target, source string, control bool) error {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if err := database.CheckRestoreTarget(target, recoveryRoots...); err != nil {
			return err
		}
		dir := filepath.Dir(target)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return err
		}
		tmp, err := os.MkdirTemp(dir, ".restore-")
		if err != nil {
			return err
		}
		path := filepath.Join(tmp, "hitkeep.db")
		staged = append(staged, stagedDatabase{target: target, temp: path})
		store := database.NewStore(path, database.WithLogger(r.logger))
		if err := store.Connect(); err != nil {
			return fmt.Errorf("create staging database: %w", err)
		}
		defer store.Close()
		if err := store.WithDuckDBSession(r.ctx, database.DuckDBSessionOptions{S3: s3}, func(conn *sql.Conn) error {
			_, err := conn.ExecContext(r.ctx, "IMPORT DATABASE '"+strings.ReplaceAll(source, "'", "''")+"'")
			return err
		}); err != nil {
			return fmt.Errorf("import database from %s: %w", source, err)
		}
		if control {
			tenantIDs, err = discoverTenantBackupsFromControl(r.ctx, store)
			if err != nil {
				return err
			}
		}
		// Store.Close checkpoints the imported data. Verify no WAL remains.
		return finalizeRestoredDatabase(path, store)
	}

	if err := stage(dbPath, worker.JoinArchivePath(root, "shared", snapshot), true); err != nil {
		return fmt.Errorf("restoring shared database: %w", err)
	}
	for _, id := range tenantIDs {
		target := filepath.Join(dataPath, "tenants", id, "hitkeep.db")
		if err := stage(target, worker.JoinArchivePath(root, "tenants", id, snapshot), false); err != nil {
			return fmt.Errorf("restoring tenant %s: %w", id, err)
		}
	}
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if err := activateSnapshot(staged, recoveryRoots...); err != nil {
		return err
	}
	for _, db := range staged {
		if db.previous != "" {
			fmt.Fprintf(r.out, "  Existing DB renamed to %s\n", db.previous)
		}
		fmt.Fprintf(r.out, "Database restored to %s\n", db.target)
	}
	return nil
}

func activateSnapshot(staged []stagedDatabase, recoveryRoots ...string) error {
	// Staging has created every parent directory. Resolve relative paths and
	// directory aliases before moving any original database or WAL aside.
	seen := make(map[string]bool, 2*len(staged))
	for _, db := range staged {
		if err := database.CheckRestoreTarget(db.target, recoveryRoots...); err != nil {
			return err
		}
		path, err := filepath.Abs(db.target)
		if err != nil {
			return fmt.Errorf("resolve restore target: %w", err)
		}
		parent, err := filepath.EvalSymlinks(filepath.Dir(path))
		if err != nil {
			return fmt.Errorf("resolve restore directory: %w", err)
		}
		name := filepath.Join(parent, filepath.Base(path))
		if seen[name] || seen[name+".wal"] {
			return fmt.Errorf("database restore targets overlap: %s", db.target)
		}
		seen[name], seen[name+".wal"] = true, true
	}

	for i, db := range staged {
		previous, err := moveExistingDatabaseAside(db.target)
		if err == nil {
			err = activateRestoredDatabase(db.temp, db.temp+".wal", db.target, previous)
		}
		if err != nil {
			// activateRestoredDatabase rolls back its own file. Undo earlier swaps too.
			for _, done := range slices.Backward(staged[:i]) {
				if undo := os.Rename(done.target, done.temp); undo != nil {
					err = errors.Join(err, undo)
					continue
				}
				err = errors.Join(err, restoreMovedDatabaseBackup(done.target, done.previous))
			}
			return fmt.Errorf("activating %s: %w", db.target, err)
		}
		staged[i].previous = previous
	}
	return nil
}

type restoreS3Options struct {
	accessKeyID     string
	secretAccessKey string
	sessionToken    string
	region          string
	endpoint        string
	urlStyle        string
	useSSL          bool
	useSSLSet       bool
}

func resolveRestoreS3Config(conf *config.Config, opts restoreS3Options) *worker.S3Config {
	s3 := s3Config(conf)
	s3.AccessKeyID = cmp.Or(opts.accessKeyID, s3.AccessKeyID)
	s3.SecretAccessKey = cmp.Or(opts.secretAccessKey, s3.SecretAccessKey)
	s3.SessionToken = cmp.Or(opts.sessionToken, s3.SessionToken)
	s3.Region = cmp.Or(opts.region, s3.Region)
	s3.Endpoint = cmp.Or(opts.endpoint, s3.Endpoint)
	s3.URLStyle = cmp.Or(opts.urlStyle, s3.URLStyle)
	if opts.useSSLSet {
		s3.UseSSL = opts.useSSL
	}
	return s3
}

func finalizeRestoredDatabase(dbPath string, store *database.Store) error {
	if err := store.Close(); err != nil {
		return fmt.Errorf("close restored database: %w", err)
	}

	walPath := dbPath + ".wal"
	if _, err := os.Stat(walPath); err == nil {
		return fmt.Errorf("restored database left unexpected WAL file %s; aborting to avoid partially replayable state", walPath)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat restored WAL %s: %w", walPath, err)
	}

	return nil
}

func moveExistingDatabaseAside(targetPath string) (string, error) {
	backup := fmt.Sprintf("%s.pre-restore.%s", targetPath, time.Now().UTC().Format("2006-01-02T150405.000000000Z"))
	databaseRenamed := false
	walRenamed := false

	if _, err := os.Stat(targetPath); err == nil {
		if err := os.Rename(targetPath, backup); err != nil {
			return "", fmt.Errorf("could not rename existing database %s to %s: %w", targetPath, backup, err)
		}
		databaseRenamed = true
	} else if err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("stat existing database %s: %w", targetPath, err)
	}

	walPath := targetPath + ".wal"
	if _, err := os.Stat(walPath); err == nil {
		walBackup := backup + ".wal"
		if renameErr := os.Rename(walPath, walBackup); renameErr != nil {
			rollbackErr := restoreMovedDatabaseBackup(targetPath, backup)
			if rollbackErr != nil {
				return "", fmt.Errorf(
					"could not rename existing WAL %s to %s: %w (failed to restore database: %v)",
					walPath,
					walBackup,
					renameErr,
					rollbackErr,
				)
			}
			return "", fmt.Errorf("could not rename existing WAL %s to %s: %w", walPath, walBackup, renameErr)
		}
		walRenamed = true
	} else if err != nil && !os.IsNotExist(err) {
		if databaseRenamed {
			if rollbackErr := restoreMovedDatabaseBackup(targetPath, backup); rollbackErr != nil {
				return "", fmt.Errorf("stat existing WAL %s: %w (failed to restore database: %v)", walPath, err, rollbackErr)
			}
		}
		return "", fmt.Errorf("stat existing WAL %s: %w", walPath, err)
	}

	if databaseRenamed || walRenamed {
		return backup, nil
	}

	return "", nil
}

// findLatestLocalSnapshot finds the latest snapshot directory (lexicographic sort)
// under the given directory.
func findLatestLocalSnapshot(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("could not read snapshot directory %s: %w", dir, err)
	}

	for _, entry := range slices.Backward(entries) {
		if _, err := time.Parse(worker.BackupTimestampLayout, entry.Name()); err == nil && entry.IsDir() {
			return entry.Name(), nil
		}
	}
	return "", fmt.Errorf("no snapshots found in %s", dir)
}

// The imported control database defines the required set for both local
// and S3 backups. Before the split the default tenant lived in shared.
func discoverTenantBackupsFromControl(ctx context.Context, control *database.Store) ([]string, error) {
	split, err := control.HasDefaultTenantSplit(ctx)
	if err != nil {
		return nil, err
	}
	var tenantIDs []uuid.UUID
	if split {
		tenantIDs, err = database.RequiredBackupTenantIDs(ctx, control.DB())
	} else {
		tenantIDs, err = preSplitBackupTenantIDs(ctx, control)
	}
	if err != nil {
		return nil, fmt.Errorf("list tenants in restored control database: %w", err)
	}

	ids := make([]string, 0, len(tenantIDs))
	for _, tenantID := range tenantIDs {
		ids = append(ids, tenantID.String())
	}
	return ids, nil
}

// Before team archival, there was no tenant_archives table to join.
// Distinguish that layout from a pre-tenancy database without suppressing
// errors from malformed or unreadable tables.
func preSplitBackupTenantIDs(ctx context.Context, control *database.Store) ([]uuid.UUID, error) {
	var tenants, archives string
	if err := control.DB().QueryRowContext(ctx, `
		SELECT coalesce(max(table_type) FILTER (WHERE lower(table_name) = 'tenants'), ''),
		       coalesce(max(table_type) FILTER (WHERE lower(table_name) = 'tenant_archives'), '')
		FROM information_schema.tables
		WHERE table_catalog = current_database() AND table_schema = 'main'
	`).Scan(&tenants, &archives); err != nil {
		return nil, err
	}
	switch {
	case tenants == "" && archives == "":
		return nil, nil
	case tenants != "BASE TABLE" || (archives != "" && archives != "BASE TABLE"):
		return nil, errors.New("invalid tenant tables in control snapshot")
	case archives != "":
		return control.ListNonDefaultTenantIDs(ctx)
	}

	var ids []uuid.UUID
	err := control.QueryList(ctx, "SELECT id, is_default FROM main.tenants ORDER BY created_at", func(rows *sql.Rows) error {
		var id uuid.UUID
		var isDefault bool
		if err := rows.Scan(&id, &isDefault); err != nil {
			return err
		}
		if id == uuid.Nil {
			return errors.New("invalid tenant ID in control snapshot")
		}
		if !isDefault {
			ids = append(ids, id)
		}
		return nil
	})
	return ids, err
}

func (r recoveryCommand) recoverRebuildDefaultTenant(args []string) error {
	fs := flag.NewFlagSet("rebuild-default-tenant", flag.ContinueOnError)
	fs.SetOutput(r.errOut)
	dbPath := fs.String("db", "", "Path to hitkeep.db (defaults to server config value)")
	dataPath := fs.String("data-path", "", "Tenant data directory (defaults to server config value)")
	yes := fs.Bool("yes", false, "Skip confirmation prompt")
	if err := parseRecoveryFileFlags(fs, args); err != nil {
		return recoveryFlagExit(err)
	}
	conf, err := config.LoadArgs(r.fs, nil, r.configFile, r.logger)
	if err != nil {
		return fmt.Errorf("load recovery configuration: %w", err)
	}
	if *dbPath == "" {
		*dbPath = conf.DBPath
	}
	if *dataPath == "" {
		*dataPath = conf.DataPath
	}

	fmt.Fprintf(r.out, "HitKeep Recovery — Rebuild Default Tenant Database\n")
	fmt.Fprintf(r.out, "===================================================\n")
	fmt.Fprintf(r.out, "Control DB: %s\n", *dbPath)
	fmt.Fprintf(r.out, "Data path:  %s\n\n", *dataPath)
	fmt.Fprintln(r.out, "This recreates the default tenant's database as an EMPTY, schema-migrated")
	fmt.Fprintln(r.out, "file with fresh site mirrors. Its analytics history is NOT restored; use a")
	fmt.Fprintln(r.out, "backup restore instead whenever one exists. HitKeep must be stopped.")
	fmt.Fprintln(r.out)

	if !*yes {
		if !r.confirm(`Type "yes" to confirm: `) {
			return nil
		}
		fmt.Fprintln(r.out)
	}

	tenantPath, err := database.RebuildDefaultTenantFile(r.ctx, *dbPath, *dataPath,
		database.WithLogger(r.logger),
		database.WithAutomaticRecovery(false, conf.DBRecoveryPath),
		database.WithMemoryLimit(conf.DuckDBMemoryLimit),
		database.WithThreads(conf.DuckDBThreads),
	)
	if err != nil {
		fmt.Fprintf(r.errOut, "Error: %v\n", err)
		fmt.Fprintln(r.errOut, "Make sure HitKeep is stopped before running recovery commands.")
		return recoveryExit(1)
	}
	fmt.Fprintf(r.out, "✓ Rebuilt empty default tenant database at %s\n", tenantPath)
	fmt.Fprintln(r.out, "Start HitKeep to begin collecting analytics again.")
	return nil
}

func (r recoveryCommand) recoverImportArchives(args []string) error {
	fs := flag.NewFlagSet("import-archives", flag.ContinueOnError)
	fs.SetOutput(r.errOut)
	dbPath := fs.String("db", "", "Path to hitkeep.db (defaults to server config value)")
	dataPath := fs.String("data-path", "", "Tenant data directory (defaults to server config value)")
	archivePath := fs.String("archive-path", "", "Local archive root containing tenants/ (defaults to server config value)")
	tenantFlag := fs.String("tenant", "", "Tenant ID to import into (defaults to the default tenant)")
	yes := fs.Bool("yes", false, "Skip confirmation prompt")
	if err := parseRecoveryFileFlags(fs, args); err != nil {
		return recoveryFlagExit(err)
	}
	conf, err := config.LoadArgs(r.fs, nil, r.configFile, r.logger)
	if err != nil {
		return fmt.Errorf("load recovery configuration: %w", err)
	}
	if *dbPath == "" {
		*dbPath = conf.DBPath
	}
	if *dataPath == "" {
		*dataPath = conf.DataPath
	}
	if *archivePath == "" {
		*archivePath = conf.ArchivePath
	}
	if worker.IsS3ArchivePath(*archivePath) {
		fmt.Fprintln(r.errOut, "Error: import-archives reads local archives only; download the s3:// archive directory first and pass it via -archive-path")
		return recoveryExit(1)
	}

	ctx := r.ctx
	// Opening a missing database would create and migrate a new control
	// before the prompt, resolving a fresh default tenant instead of ours.
	roots := []string{conf.DBRecoveryPath, filepath.Join(*dataPath, "recovery")}
	if err := database.CheckRestoreTarget(*dbPath, roots...); err != nil {
		fmt.Fprintf(r.errOut, "Error: %v\n", err)
		return recoveryExit(1)
	}
	if _, err := os.Stat(*dbPath); err != nil {
		fmt.Fprintf(r.errOut, "Error: import-archives requires an existing control database: %v\n", err)
		return recoveryExit(1)
	}
	control, err := database.OpenMigratedStore(ctx, *dbPath)
	if err != nil {
		fmt.Fprintf(r.errOut, "Error: could not open database: %v\n", err)
		fmt.Fprintln(r.errOut, "Make sure HitKeep is stopped before running recovery commands.")
		return recoveryExit(1)
	}
	defer control.Close()
	defaultID, err := control.GetDefaultTenantID(ctx)
	if err != nil {
		fmt.Fprintf(r.errOut, "Error: could not resolve default tenant: %v\n", err)
		return recoveryExit(1)
	}
	tenantID := defaultID
	if *tenantFlag != "" {
		tenantID, err = uuid.Parse(*tenantFlag)
		if err != nil {
			fmt.Fprintf(r.errOut, "Error: invalid -tenant %q: %v\n", *tenantFlag, err)
			return recoveryExit(1)
		}
	}

	files, err := database.DiscoverLocalRetentionArchives(*archivePath, tenantID, tenantID == defaultID)
	if err != nil {
		fmt.Fprintf(r.errOut, "Error: %v\n", err)
		return recoveryExit(1)
	}
	if len(files) == 0 {
		fmt.Fprintf(r.out, "No retention archives found for tenant %s under %s. Nothing to do.\n", tenantID, *archivePath)
		fmt.Fprintf(r.out, "Check -archive-path. The archive root should contain tenants/%s/sites/<site-id>/site_*.parquet.\n", tenantID)
		fmt.Fprintln(r.out, "Only the default tenant also reads files directly in the archive root.")
		return nil
	}
	tenantPath := filepath.Join(*dataPath, "tenants", tenantID.String(), "hitkeep.db")
	if err := database.CheckRestoreTarget(tenantPath, roots...); err != nil {
		fmt.Fprintf(r.errOut, "Error: %v\n", err)
		return recoveryExit(1)
	}

	fmt.Fprintf(r.out, "HitKeep Recovery — Import Retention Archives\n")
	fmt.Fprintf(r.out, "=============================================\n")
	fmt.Fprintf(r.out, "Tenant DB: %s\n", tenantPath)
	fmt.Fprintf(r.out, "Archives:  %d parquet file(s) under %s\n\n", len(files), *archivePath)
	fmt.Fprintln(r.out, "Files commit separately. Rows with missing parents are skipped.")
	fmt.Fprintln(r.out, "Monthly totals can change when HitKeep recalculates them from the available data.")
	fmt.Fprintln(r.out, "Keep the original databases and any WAL files. Import into a fresh copy.")
	fmt.Fprintln(r.out, "Recovery checks GA4 jobs and Search Console mappings against the")
	fmt.Fprintln(r.out, "control database. Legacy Search Console Web days without a verified")
	fmt.Fprintln(r.out, "checkpoint are skipped. HitKeep must be stopped.")
	fmt.Fprintln(r.out)

	if !*yes {
		if !r.confirm(`Type "yes" to confirm: `) {
			return nil
		}
		fmt.Fprintln(r.out)
	}

	summary, err := control.ImportTenantRetentionArchives(ctx, tenantID, tenantPath, files,
		database.WithMemoryLimit(conf.DuckDBMemoryLimit),
		database.WithThreads(conf.DuckDBThreads),
	)
	if err != nil {
		fmt.Fprintf(r.errOut, "Error: %v\n", err)
		if summary.Files > 0 {
			fmt.Fprintf(r.errOut, "Confirmed commits for %d of %d archive files. Keep this copy offline.\n", summary.Files, len(files))
			fmt.Fprintln(r.errOut, "Resolve the error and retry the full selection on a fresh copy of the original databases.")
		}
		return recoveryExit(1)
	}

	fmt.Fprintf(r.out, "✓ Imported %d archive file(s)\n", summary.Files)
	for _, table := range slices.Sorted(maps.Keys(summary.Imported)) {
		if summary.Imported[table] == 0 && summary.Skipped[table] == 0 {
			continue
		}
		fmt.Fprintf(r.out, "  %-32s %8d imported %8d skipped\n", table, summary.Imported[table], summary.Skipped[table])
	}
	return nil
}
