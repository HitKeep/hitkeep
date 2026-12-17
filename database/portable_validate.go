package database

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"

	json "hitkeep/jsonapi"
)

// StagePortableArchive rewrites untrusted data in a separate connection with
// access confined to an empty job directory. Only the newly written files
// with fixed projections are subsequently read by the application catalogs.
func (s *Store) StagePortableArchive(ctx context.Context, path, dir string, limit int64) ([]PortableSite, error) {
	z, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	if len(z.File) > maxPortableEntries {
		return nil, ErrInvalidArchive
	}
	entries := make(map[string]*zip.File, len(z.File))
	for _, entry := range z.File {
		if entry.Method != zip.Store || !entry.Mode().IsRegular() || entries[entry.Name] != nil || entry.UncompressedSize64 > uint64(max(0, limit)) {
			return nil, ErrInvalidArchive
		}
		limit -= int64(entry.UncompressedSize64) //nolint:gosec // Bounded by the remaining signed limit above.
		entries[entry.Name] = entry
	}
	header := entries["manifest.json"]
	if header == nil || header.UncompressedSize64 > maxPortableManifest {
		return nil, ErrInvalidArchive
	}
	delete(entries, "manifest.json")
	manifest, err := readManifest(header)
	if err != nil {
		return nil, err
	}
	if err = os.Mkdir(dir, 0700); err != nil {
		return nil, err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	sandbox, err := sql.Open("duckdb", "")
	if err != nil {
		return nil, err
	}
	defer sandbox.Close()
	conn, err := sandbox.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	for _, stmt := range []string{
		"SET threads=1", "SET memory_limit='256MB'", "SET temp_directory=''", "SET autoinstall_known_extensions=false",
		"SET allowed_directories=['" + escapeSQLString(dir+string(os.PathSeparator)) + "']", "SET enable_external_access=false", "SET lock_configuration=true",
	} {
		if _, err = conn.ExecContext(ctx, stmt); err != nil {
			return nil, fmt.Errorf("restrict staging connection: %w", err)
		}
	}
	tables := PortableAnalyticsColumns()
	maps.Copy(tables, portableControl)
	domains := map[string]bool{}
	for i := range manifest.Sites {
		item := &manifest.Sites[i]
		if item.ID == uuid.Nil || item.Domain == "" || domains[item.Domain] || item.RetentionDays < 0 || item.CapturedAt.IsZero() {
			return nil, ErrInvalidArchive
		}
		domains[item.Domain] = true
		root := filepath.Join(dir, item.ID.String())
		if err = os.Mkdir(root, 0700); err != nil {
			return nil, err
		}
		required := maps.Clone(tables)
		var count int64
		item.FirstDay, item.LastDay = "", ""
		for _, file := range item.Files {
			if err = ctx.Err(); err != nil {
				return nil, err
			}
			key := "sites/" + item.ID.String() + "/" + file.Name
			entry := entries[key]
			if entry == nil || file.Bytes <= 0 || entry.UncompressedSize64 != uint64(file.Bytes) || file.Rows < 0 || file.Rows > 1_000_000_000 {
				return nil, ErrInvalidArchive
			}
			delete(entries, key)
			if qr, ok := strings.CutSuffix(file.Name, ".image"); ok {
				id, parseErr := uuid.Parse(qr)
				if parseErr != nil || qr != id.String() || file.Bytes > maxPortableAsset || file.Rows != 0 {
					return nil, ErrInvalidArchive
				}
				if err = unpackPortable(entry, filepath.Join(root, id.String()+".image"), file); err != nil {
					return nil, err
				}
				continue
			}
			table, ok := strings.CutSuffix(file.Name, ".parquet")
			cols := required[table]
			if !ok || cols == "" || (table == "saved_segments" && file.Rows > maxSavedSegments) {
				return nil, ErrInvalidArchive
			}
			delete(required, table)
			input := filepath.Join(root, "source.parquet")
			if err = unpackPortable(entry, input, file); err != nil {
				return nil, err
			}
			output := filepath.Join(root, table+".parquet")
			if err = s.normalizePortable(ctx, conn, item, table, cols, input, output, file.Rows); err != nil {
				return nil, fmt.Errorf("validate %s: %w", table, err)
			}
			if err = os.Remove(input); err != nil {
				return nil, err
			}
			count += file.Rows
		}
		if len(required) != 0 || count != item.Rows {
			return nil, ErrInvalidArchive
		}
		if err = checkPortableLinks(ctx, conn, root); err != nil {
			return nil, err
		}
	}
	if len(entries) > 0 {
		return nil, ErrInvalidArchive
	}
	return manifest.Sites, nil
}

func readManifest(header *zip.File) (portableManifest, error) {
	var m portableManifest
	f, err := header.Open()
	if err != nil {
		return m, err
	}
	defer f.Close()
	if err = json.UnmarshalReadStrict(io.LimitReader(f, maxPortableManifest+1), &m); err != nil || m.Version != 1 || m.ID == uuid.Nil || len(m.Sites) == 0 || len(m.Sites) > 1000 {
		return m, ErrInvalidArchive
	}
	return m, nil
}

func unpackPortable(entry *zip.File, path string, meta PortableFile) error {
	f, err := entry.Open()
	if err != nil {
		return err
	}
	defer f.Close()
	dest, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(dest, digest), io.LimitReader(f, meta.Bytes+1))
	closeErr := dest.Close()
	if err != nil || closeErr != nil || n != meta.Bytes || hex.EncodeToString(digest.Sum(nil)) != meta.SHA256 {
		return ErrInvalidArchive
	}
	return nil
}

func portableTypes(rows *sql.Rows, err error) ([]*sql.ColumnType, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return rows.ColumnTypes()
}

func (s *Store) normalizePortable(ctx context.Context, conn *sql.Conn, item *PortableSite, table, cols, input, output string, want int64) error {
	// #nosec G202 -- The table and columns are resolved against compiled projections.
	types, err := portableTypes(s.db.QueryContext(ctx, "SELECT "+cols+" FROM "+table+" LIMIT 0"))
	if err != nil {
		return err
	}
	inputTypes, err := portableTypes(conn.QueryContext(ctx, "SELECT * FROM read_parquet(?) LIMIT 0", input))
	if err != nil || len(types) != len(inputTypes) {
		return ErrInvalidArchive
	}
	for i, t := range types {
		if inputTypes[i].Name() != t.Name() || inputTypes[i].DatabaseTypeName() != t.DatabaseTypeName() {
			return fmt.Errorf("unexpected column %s: %w", t.Name(), ErrInvalidArchive)
		}
	}
	// Stop at one row beyond the declared count even for highly compressed input.
	var count int64
	err = conn.QueryRowContext(ctx, "WITH output AS (COPY (SELECT "+cols+" FROM read_parquet($1) LIMIT $3) TO $2 (FORMAT PARQUET, COMPRESSION ZSTD, RETURN_STATS)) SELECT count FROM output", input, output, want+1).Scan(&count)
	if err != nil {
		return err
	}
	if count != want {
		return ErrInvalidArchive
	}
	return item.includeDays(ctx, conn, table, output, count)
}

func checkPortableLinks(ctx context.Context, conn *sql.Conn, dir string) error {
	var invalidProvider bool
	if err := conn.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM read_parquet(?) WHERE provider IS NULL OR provider NOT IN ('ga4','plausible','simpleanalytics'))", filepath.Join(dir, "site_imports.parquet")).Scan(&invalidProvider); err != nil {
		return err
	}
	if invalidProvider {
		return ErrInvalidArchive
	}
	for table := range PortableAnalyticsColumns() {
		if !strings.HasPrefix(table, "imported_") {
			continue
		}
		var invalid bool
		err := conn.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM read_parquet(?) d LEFT JOIN read_parquet(?) p ON d.import_id=p.id
   WHERE p.id IS NULL OR (p.provider='ga4')<>?)`,
			filepath.Join(dir, table+".parquet"), filepath.Join(dir, "site_imports.parquet"), table == "imported_ga4_views_daily").Scan(&invalid)
		if err != nil {
			return err
		}
		if invalid {
			return ErrInvalidArchive
		}
	}
	return nil
}

func portableImage(data []byte) (string, error) {
	kind := http.DetectContentType(data)
	if !slices.Contains([]string{"image/png", "image/jpeg", "image/webp"}, kind) {
		return "", ErrInvalidArchive
	}
	return kind, nil
}
