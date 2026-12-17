package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	duckdb "github.com/duckdb/duckdb-go/v2"
	"github.com/google/uuid"

	"hitkeep/api"
	json "hitkeep/jsonapi"
)

// RestorePortableSite publishes a fresh site only once its complete history is
// committed. A split data plane uses the same crash cleanup as team transfers.
func (m *TenantStoreManager) RestorePortableSite(ctx context.Context, team, actor uuid.UUID, site PortableSite, stage string, maxSites int) (uuid.UUID, error) {
	dest, err := m.ForTenant(ctx, team)
	if err != nil {
		return uuid.Nil, err
	}
	control := m.shared
	control.siteQuotaMu.Lock()
	defer control.siteQuotaMu.Unlock()
	control.lifecycleMu.Lock()
	defer control.lifecycleMu.Unlock()
	dest.visibleTimeMu.Lock()
	defer dest.visibleTimeMu.Unlock()
	id := uuid.New()
	root := filepath.Join(stage, site.ID.String())
	if dest != control {
		m.backupRevision++
		tables, err := listScopedCopyTables(ctx, dest.db, dest.db, "site_id", "sites", siteExtraEdges)
		if err != nil {
			return uuid.Nil, err
		}
		err = control.Transact(ctx, func(tx *sql.Tx) error {
			if err := portableOwner(ctx, tx, team, actor); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, "INSERT INTO site_transfer_cleanup(site_id,tenant_id,table_names) VALUES(?,?,?)", id, team, strings.Join(tables, ","))
			return err
		})
		if err != nil {
			return uuid.Nil, err
		}
		defer func() {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			if err := m.finishSiteTransferCleanup(cleanup, id, dest); err != nil {
				m.logger.Warn("Migration cleanup deferred", "site_id", id, "error", err)
			}
		}()
		err = dest.Transact(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, "INSERT INTO sites(id,domain,data_retention_days) VALUES(?,?,?)", id, site.Domain, site.RetentionDays); err != nil {
				return err
			}
			return restoreAnalytics(ctx, tx, id, team, root, site)
		})
		if err != nil {
			return uuid.Nil, err
		}
	}
	err = control.Transact(ctx, func(tx *sql.Tx) error {
		if err := portableOwner(ctx, tx, team, actor); err != nil {
			return err
		}
		if err := insertSiteTx(ctx, tx, actor, team, id, site.Domain, maxSites, time.Now().UTC()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE sites SET data_retention_days=?,retention_synced_from_plan=true WHERE id=?", site.RetentionDays, id); err != nil {
			return err
		}
		if err := restoreConfiguration(ctx, tx, id, root, site); err != nil {
			return err
		}
		if dest == control {
			return restoreAnalytics(ctx, tx, id, team, root, site)
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM site_transfer_cleanup WHERE site_id=?", id)
		return err
	})
	if err != nil {
		return uuid.Nil, err
	}
	control.invalidateSiteDomain(site.Domain)
	return id, nil
}

// Derive the same destination UUID for every occurrence of an old key, including
// IDs stored in segment filters. A new site always has a new namespace.
func portableID(site uuid.UUID, key string) uuid.UUID {
	hash := sha256.Sum256([]byte(site.String() + ":" + key))
	return uuid.UUID(hash[:16])
}

func insertPortable(ctx context.Context, tx *sql.Tx, id uuid.UUID, root string, site PortableSite, table, cols string) error {
	fields := strings.Split(cols, ", ")
	for i, name := range fields {
		switch name {
		case "id", "session_id", "page_id", "qr_code_id", "import_id":
			fields[i] = "left(sha256($1::UUID::VARCHAR || ':' || " + name + "::VARCHAR),32)::UUID"
		}
	}
	if table == "site_imports" {
		cols += ", status"
		fields = append(fields, "'completed'")
	}
	// #nosec G202 -- All identifiers are from compiled projections. Site ID and path are bound.
	query := "INSERT INTO " + table + " (site_id, " + cols + ") SELECT $1::UUID, " + strings.Join(fields, ", ") + " FROM read_parquet($2)"
	res, err := tx.ExecContext(ctx, query, id, filepath.Join(root, table+".parquet"))
	if err != nil {
		return fmt.Errorf("restore %s: %w", table, err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	for _, file := range site.Files {
		if file.Name == table+".parquet" && file.Rows == rows {
			return nil
		}
	}
	return fmt.Errorf("unexpected row count in %s: %w", table, ErrInvalidArchive)
}

func restoreAnalytics(ctx context.Context, tx *sql.Tx, id, team uuid.UUID, root string, site PortableSite) error {
	tables := PortableAnalyticsColumns()
	for _, name := range slices.Sorted(maps.Keys(tables)) {
		if err := insertPortable(ctx, tx, id, root, site, name, tables[name]); err != nil {
			return err
		}
	}
	// The normal rollup reader recomputes marked buckets on demand.
	for _, unit := range []string{"hour", "day", "month"} {
		if _, err := tx.ExecContext(ctx, `INSERT INTO rollup_dirty_buckets(site_id,rollup_type,bucket_unit,bucket,updated_at)
   SELECT $1, kind, $2, bucket, now() FROM (SELECT DISTINCT date_trunc($2, timestamp) bucket FROM hits WHERE site_id=$1)
   CROSS JOIN (VALUES ('hit'),('session')) AS kinds(kind)`, id, unit); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO site_activity_hourly_counts(site_id,tenant_id,bucket,hits,events,updated_at)
  SELECT $1,$2,date_trunc('hour',ts),sum(h),sum(e),now() FROM (
   SELECT timestamp AS ts,1 h,0 e FROM hits WHERE site_id=$1 UNION ALL
   SELECT timestamp,0,1 FROM events WHERE site_id=$1
  ) WHERE ts >= now()-INTERVAL 31 DAY GROUP BY 3`, id, team); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO site_activity_summary(site_id,tenant_id,first_hit_at,last_hit_at,last_event_at,last_hostname,last_event_name,updated_at)
  SELECT $1,$2,first_hit,last_hit,last_event,host,event_name,now() FROM
   (SELECT min(timestamp) first_hit,max(timestamp) last_hit,arg_max(hostname,timestamp) host FROM hits WHERE site_id=$1)
  CROSS JOIN (SELECT max(timestamp) last_event,arg_max(name,timestamp) event_name FROM events WHERE site_id=$1)
  WHERE last_hit IS NOT NULL OR last_event IS NOT NULL`, id, team)
	return err
}

func restoreConfiguration(ctx context.Context, tx *sql.Tx, id uuid.UUID, root string, site PortableSite) error {
	for _, name := range []string{"site_imports", "site_annotations"} {
		if err := insertPortable(ctx, tx, id, root, site, name, portableControl[name]); err != nil {
			return err
		}
	}
	// Collect small configuration records before writing on the same connection.
	rows, err := tx.QueryContext(ctx, "SELECT id,name,filters::VARCHAR,revision,created_at,updated_at FROM read_parquet(?)", filepath.Join(root, "saved_segments.parquet"))
	if err != nil {
		return err
	}
	defer rows.Close()
	var segments []api.SavedSegment
	for rows.Next() {
		var s api.SavedSegment
		var raw string
		if err = rows.Scan(&s.ID, &s.Name, &raw, &s.Revision, &s.CreatedAt, &s.UpdatedAt); err != nil {
			return err
		}
		if err = json.Unmarshal([]byte(raw), &s.Filters); err != nil {
			return err
		}
		def, err := normalizeDefinition(api.SegmentDefinition{Name: s.Name, Filters: s.Filters})
		if err != nil {
			return err
		}
		s.Name, s.Filters = def.Name, def.Filters
		for i, f := range s.Filters {
			if f.Type == "qr_code_id" {
				s.Filters[i].Value = portableID(id, strings.ToLower(f.Value)).String()
			}
		}
		segments = append(segments, s)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, s := range segments {
		filters, err := json.Marshal(s.Filters)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO saved_segments(id,site_id,name,name_key,filters,revision,created_at,updated_at)
   VALUES (?,?,?,?,?,?,?,?)`, portableID(id, s.ID.String()), id, s.Name, segmentNameKey(s.Name), string(filters), s.Revision, s.CreatedAt, s.UpdatedAt); err != nil {
			return err
		}
	}
	return restoreQR(ctx, tx, id, root, site)
}

func restoreQR(ctx context.Context, tx *sql.Tx, id uuid.UUID, root string, site PortableSite) error {
	path := filepath.Join(root, "qr_codes.parquet")
	rows, err := tx.QueryContext(ctx, "SELECT id,name,destination_url FROM read_parquet(?)", path)
	if err != nil {
		return err
	}
	defer rows.Close()
	codes := map[uuid.UUID]uuid.UUID{}
	var oldIDs, newIDs []duckdb.UUID
	var tokens, hashes []string
	for rows.Next() {
		var key uuid.UUID
		var name, destination string
		if err = rows.Scan(&key, &name, &destination); err != nil {
			return err
		}
		u, err := url.ParseRequestURI(destination)
		if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || name == "" || len(name) > 120 {
			return ErrInvalidArchive
		}
		if _, exists := codes[key]; exists {
			return ErrInvalidArchive
		}
		token, hash, err := generateShareToken()
		if err != nil {
			return err
		}
		codes[key] = portableID(id, key.String())
		oldIDs = append(oldIDs, duckdb.UUID(key))
		newIDs = append(newIDs, duckdb.UUID(codes[key]))
		tokens = append(tokens, token)
		hashes = append(hashes, hash)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if len(codes) > 0 {
		// Restore every code with fresh credentials in one scan of the file.
		cols := strings.TrimPrefix(portableControl["qr_codes"], "id, ")
		// #nosec G202 -- cols is the fixed qr_codes projection, independent of archive content.
		if _, err = tx.ExecContext(ctx, `INSERT INTO qr_codes (id,site_id,token,token_hash,token_hint,`+cols+`)
        SELECT new_id, $1, token, token_hash, left(token_hash,8), `+cols+`
        FROM read_parquet($2)
        JOIN (SELECT unnest($3::UUID[]) id, unnest($4::UUID[]) new_id,
                     unnest($5::VARCHAR[]) token, unnest($6::VARCHAR[]) token_hash) USING (id)`,
			id, path, oldIDs, newIDs, tokens, hashes); err != nil {
			return err
		}
	}
	for _, file := range site.Files {
		key, ok := strings.CutSuffix(file.Name, ".image")
		if !ok {
			continue
		}
		old, err := uuid.Parse(key)
		if err != nil || codes[old] == uuid.Nil {
			return ErrInvalidArchive
		}
		data, err := os.ReadFile(filepath.Join(root, old.String()+".image"))
		if err != nil {
			return err
		}
		kind, err := portableImage(data)
		if err != nil {
			return err
		}
		digest := sha256.Sum256(data)
		if _, err = tx.ExecContext(ctx, `INSERT INTO qr_code_assets(qr_code_id,site_id,filename,content_type,byte_size,checksum,storage_key,data,created_at,updated_at)
   VALUES(?,?,?,?,?,?,'',?,now(),now())`, codes[old], id, "logo."+strings.TrimPrefix(kind, "image/"), kind, len(data), hex.EncodeToString(digest[:]), data); err != nil {
			return err
		}
	}
	return nil
}
