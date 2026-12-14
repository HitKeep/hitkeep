package database

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/assetstore"
	json "hitkeep/jsonapi"
)

// PortableSite describes one independent, immutable capture. The destination
// derives all ownership and tracking identifiers locally.
type PortableSite struct {
	ID            uuid.UUID      `json:"id"`
	Domain        string         `json:"domain"`
	Rows          int64          `json:"rows"`
	FirstDay      string         `json:"first_day,omitempty"`
	LastDay       string         `json:"last_day,omitempty"`
	CapturedAt    time.Time      `json:"captured_at"`
	RetentionDays int            `json:"retention_days"`
	Files         []PortableFile `json:"files"`
}

type PortableFile struct {
	Name   string `json:"name"`
	Bytes  int64  `json:"bytes"`
	Rows   int64  `json:"rows"`
	SHA256 string `json:"sha256"`
}

type portableManifest struct {
	Version    int            `json:"version"`
	AppVersion string         `json:"app_version"`
	CreatedAt  time.Time      `json:"created_at"`
	ID         uuid.UUID      `json:"id"`
	Sites      []PortableSite `json:"sites"`
	Excluded   []string       `json:"excluded"`
}

var portableControl = map[string]string{
	"site_annotations": "id, starts_at, ends_at, body, created_at",
	"saved_segments":   "id, name, filters, revision, created_at, updated_at",
	"qr_codes":         "id, name, destination_url, utm_source, utm_medium, utm_campaign, utm_term, utm_content, custom_params_json, style_json, created_at, updated_at, archived_at",
	"site_imports":     "id, provider, source_hash, manifest, rows_scanned, rows_imported, created_at, updated_at, finished_at",
}

var ErrInvalidArchive = errors.New("invalid HitKeep migration archive")

const maxPortableAsset = 2 << 20
const maxPortableEntries = 32768
const maxPortableManifest = 8 << 20

// Use the exported rows for both the archive preview and the destination retention check.
func (s *PortableSite) includeDays(ctx context.Context, q tenantRowQueryer, table, path string, rows int64) error {
	date := portableDate(table)
	if date == "" || rows == 0 {
		return nil
	}
	var from, to string
	if err := q.QueryRowContext(ctx, "SELECT min("+date+")::DATE::VARCHAR,max("+date+")::DATE::VARCHAR FROM read_parquet(?)", path).Scan(&from, &to); err != nil {
		return err
	}
	if s.FirstDay == "" || from < s.FirstDay {
		s.FirstDay = from
	}
	if to > s.LastDay {
		s.LastDay = to
	}
	return nil
}

func portableDate(table string) string {
	switch table {
	case "hits", "events", "ai_fetches", "web_vitals", "qr_code_opens":
		return "timestamp"
	default:
		if strings.HasPrefix(table, "imported_") {
			return "date"
		}
		return ""
	}
}

type archiveWriter struct {
	entries int
	zip     *zip.Writer
	assets  *assetstore.Store
	dir     string
	left    int64
}

func (w *archiveWriter) add(site *PortableSite, name string, rows int64, r io.Reader) error {
	w.entries++
	if w.entries >= maxPortableEntries {
		return ErrInvalidArchive
	}
	dest, err := w.zip.CreateHeader(&zip.FileHeader{Name: "sites/" + site.ID.String() + "/" + name, Method: zip.Store})
	if err != nil {
		return err
	}
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(dest, digest), io.LimitReader(r, w.left+1))
	if err != nil {
		return err
	}
	w.left -= n
	if w.left < 0 {
		return errors.New("archive exceeds staging limit")
	}
	site.Rows += rows
	site.Files = append(site.Files, PortableFile{Name: name, Rows: rows, Bytes: n, SHA256: hex.EncodeToString(digest.Sum(nil))})
	return nil
}

// WritePortableArchive exports the authorized sites only. Never copy a catalog
// or execute restore scripts as part of a site migration.
func (m *TenantStoreManager) WritePortableArchive(ctx context.Context, team, actor uuid.UUID, sites []api.Site, path, dataPath, version string, limit int64) ([]PortableSite, error) {
	if len(sites) == 0 || len(sites) > 1000 || limit <= 0 {
		return nil, ErrInvalidArchive
	}
	defaultTeam, err := m.shared.GetDefaultTenantID(ctx)
	if err != nil {
		return nil, err
	}
	tenant, err := m.ForTenant(ctx, team)
	if err != nil {
		return nil, err
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	defer out.Close()
	scratch, err := os.MkdirTemp(filepath.Dir(path), "capture-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(scratch)
	w := archiveWriter{zip: zip.NewWriter(out), assets: assetstore.New(dataPath), dir: scratch, left: limit}
	manifest := portableManifest{Version: 1, ID: uuid.New(), AppVersion: version, CreatedAt: time.Now().UTC(), Excluded: []string{"credentials", "memberships", "billing", "share links", "automation", "opportunities", "scheduled reports", "external integrations", "expired data"}}
	for _, site := range sites {
		item := PortableSite{ID: site.ID, Domain: site.Domain, RetentionDays: site.DataRetentionDays, CapturedAt: time.Now().UTC()}
		err = m.shared.Transact(ctx, func(tx *sql.Tx) error {
			if err := portableOwner(ctx, tx, team, actor); err != nil {
				return err
			}
			var domain string
			if err := tx.QueryRowContext(ctx, "SELECT s.domain FROM sites s LEFT JOIN site_tenants st ON st.site_id=s.id WHERE s.id=? AND COALESCE(st.tenant_id,?)=?", site.ID, defaultTeam, team).Scan(&domain); err != nil || domain != site.Domain {
				return ErrActiveTenantChanged
			}
			if err := w.writeRelations(ctx, tx, &item, portableControl); err != nil {
				return err
			}
			if err := w.writeAssets(ctx, tx, &item); err != nil {
				return err
			}
			if tenant == m.shared {
				return w.writeRelations(ctx, tx, &item, PortableAnalyticsColumns())
			}
			return tenant.Transact(ctx, func(data *sql.Tx) error { return w.writeRelations(ctx, data, &item, PortableAnalyticsColumns()) })
		})
		if err != nil {
			return nil, err
		}
		if err := os.Remove(filepath.Join(scratch, "site_imports.parquet")); err != nil {
			return nil, err
		}
		manifest.Sites = append(manifest.Sites, item)
	}
	b, err := json.Marshal(manifest)
	if err != nil || len(b) > maxPortableManifest {
		return nil, ErrInvalidArchive
	}
	f, err := w.zip.CreateHeader(&zip.FileHeader{Name: "manifest.json", Method: zip.Store})
	if err != nil {
		return nil, err
	}
	if _, err = f.Write(b); err != nil {
		return nil, err
	}
	if err = w.zip.Close(); err != nil {
		return nil, err
	}
	info, err := out.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > limit {
		return nil, errors.New("archive exceeds staging limit")
	}
	return manifest.Sites, out.Close()
}

func (w *archiveWriter) writeRelations(ctx context.Context, tx *sql.Tx, site *PortableSite, tables map[string]string) error {
	for _, table := range slices.Sorted(maps.Keys(tables)) {
		// Table and column names only come from the two compiled projections.
		query := "SELECT " + tables[table] + " FROM " + table + " WHERE site_id=$1"
		name := table + ".parquet"
		path := filepath.Join(w.dir, name)
		args := []any{site.ID, path}
		if table == "site_imports" {
			query += " AND status='completed'"
		} else if strings.HasPrefix(table, "imported_") {
			// Analytics can be in a separate database. Only carry rows for
			// completed imports captured in this site's control snapshot.
			query += " AND import_id IN (SELECT id FROM read_parquet($3))"
			args = append(args, filepath.Join(w.dir, "site_imports.parquet"))
		}
		if err := ensureAvailableSpace(w.dir, 512<<20); err != nil {
			return err
		}
		var rows int64
		err := tx.QueryRowContext(ctx, "WITH output AS (COPY ("+query+") TO $2 (FORMAT PARQUET, COMPRESSION ZSTD, RETURN_STATS)) SELECT count FROM output", args...).Scan(&rows)
		if err != nil {
			return fmt.Errorf("export %s: %w", table, err)
		}
		if err = site.includeDays(ctx, tx, table, path, rows); err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		err = w.add(site, name, rows, f)
		f.Close()
		if err != nil {
			return err
		}
		if table == "site_imports" {
			continue
		}
		if err = os.Remove(path); err != nil {
			return err
		}
	}
	return nil
}

func (w *archiveWriter) writeAssets(ctx context.Context, tx *sql.Tx, site *PortableSite) error {
	rows, err := tx.QueryContext(ctx, "SELECT qr_code_id,storage_key,data FROM qr_code_assets WHERE site_id=?", site.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var key string
		var data []byte
		if err = rows.Scan(&id, &key, &data); err != nil {
			return err
		}
		if key != "" {
			f, openErr := w.assets.Open(key)
			if openErr == nil {
				data, err = io.ReadAll(io.LimitReader(f, maxPortableAsset+1))
				f.Close()
				if err != nil {
					return err
				}
			}
		}
		if len(data) == 0 || len(data) > maxPortableAsset {
			return ErrInvalidArchive
		}
		if _, err = portableImage(data); err != nil {
			return err
		}
		if err = w.add(site, id.String()+".image", 0, bytes.NewReader(data)); err != nil {
			return err
		}
	}
	return rows.Err()
}

func portableOwner(ctx context.Context, tx *sql.Tx, team, actor uuid.UUID) error {
	active, err := getActiveTenantID(ctx, tx, actor)
	if err != nil {
		return err
	}
	if active != team {
		return ErrActiveTenantChanged
	}
	role, err := getTenantRole(ctx, tx, team, actor)
	if err != nil {
		return err
	}
	if role != TenantRoleOwner {
		return ErrTeamTransferRequiresOwner
	}
	return nil
}

// CheckMigrationSpace leaves room for verified staging and database writes.
func CheckMigrationSpace(path string, size int64) error {
	if size < 0 || size > 1<<60 {
		return ErrInvalidArchive
	}
	return ensureAvailableSpace(path, size*3+(512<<20))
}
