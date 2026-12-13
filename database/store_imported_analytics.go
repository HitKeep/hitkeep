package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"

	duckdb "github.com/duckdb/duckdb-go/v2"
	"github.com/google/uuid"

	"hitkeep/importables"
)

const importedSinkBatchSize = 5000

type importedTable struct {
	name    string
	keys    string
	metrics string
}

var importedTables = [...]importedTable{
	{"imported_traffic_daily", "", "visitors visits pageviews bounces visit_duration"},
	{"imported_dimension_daily", "dimension name detail", "visitors visits pageviews bounces visit_duration events entrances exits"},
	{"imported_event_daily", "event_name path link_url", "visitors events"},
	{"imported_event_properties_daily", "event_name property_key property_value", "visitors events"},
	{"imported_event_dimensions_daily", "event_name dimension name detail", "visitors events"},
}

const (
	importTraffic = iota
	importDimension
	importEvent
	importProperty
	importEventDimension
)

type ImportedDataSink struct {
	siteID, importID duckdb.UUID
	overlap          *ImportOverlapPlan
	ctx              context.Context
	conn             *sql.Conn
	stopClose        func() bool
	tx               *sql.Tx
	pending          [len(importedTables)][][]driver.Value
	buffered         int
	batchRows        int64
	rows             int64
	err              error
}

type ImportedDataSinkOptions struct {
	Overlap *ImportOverlapPlan
}

func NewImportedDataSink(ctx context.Context, store *Store, siteID, importID uuid.UUID) (*ImportedDataSink, error) {
	return NewImportedDataSinkWithOptions(ctx, store, siteID, importID, ImportedDataSinkOptions{})
}

func NewImportedDataSinkWithOptions(ctx context.Context, store *Store, siteID, importID uuid.UUID, options ImportedDataSinkOptions) (*ImportedDataSink, error) {
	conn, err := store.db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("acquire import connection: %w", err)
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("begin imported analytics batch: %w", err)
	}
	return &ImportedDataSink{
		ctx: ctx, conn: conn, tx: tx,
		siteID: duckdb.UUID(siteID), importID: duckdb.UUID(importID), overlap: options.Overlap,
		stopClose: context.AfterFunc(ctx, func() { _ = conn.Close() }),
	}, nil
}

func (s *ImportedDataSink) Rows() int64 {
	// Rows may be queried before Flush. Resolve duplicates in the open
	// transaction without committing it, and surface errors on the next write.
	if s.buffered > 0 && s.err == nil {
		s.err = s.drain(s.ctx)
	}
	return s.rows
}

func (s *ImportedDataSink) PutTraffic(ctx context.Context, row importables.TrafficRow) error {
	if s.overlap.SkipTrafficDate(row.Date) {
		return nil
	}
	return s.put(ctx, importTraffic, row.Date, row.Visitors, row.Visits, row.Pageviews, row.Bounces, row.VisitDuration, row.SourceFile)
}

func (s *ImportedDataSink) PutDimension(ctx context.Context, row importables.DimensionRow) error {
	if s.overlap.SkipTrafficDate(row.Date) {
		return nil
	}
	return s.put(ctx, importDimension, row.Date, row.Dimension, row.Name, nullableString(row.Detail), row.Visitors, row.Visits, row.Pageviews, row.Bounces, row.VisitDuration, row.Events, row.Entrances, row.Exits, row.SourceFile)
}

func (s *ImportedDataSink) PutEvent(ctx context.Context, row importables.EventRow) error {
	if s.overlap.SkipEvent(row.Date, row.EventName) {
		return nil
	}
	return s.put(ctx, importEvent, row.Date, row.EventName, nullableString(row.Path), nullableString(row.LinkURL), row.Visitors, row.Events, row.SourceFile)
}

func (s *ImportedDataSink) PutEventProperty(ctx context.Context, row importables.EventPropertyRow) error {
	if s.overlap.SkipEvent(row.Date, row.EventName) {
		return nil
	}
	return s.put(ctx, importProperty, row.Date, row.EventName, row.PropertyKey, row.PropertyValue, row.Visitors, row.Events, row.SourceFile)
}

func (s *ImportedDataSink) PutEventDimension(ctx context.Context, row importables.EventDimensionRow) error {
	if s.overlap.SkipEvent(row.Date, row.EventName) {
		return nil
	}
	return s.put(ctx, importEventDimension, row.Date, row.EventName, row.Dimension, row.Name, nullableString(row.Detail), row.Visitors, row.Events, row.SourceFile)
}

func (s *ImportedDataSink) put(ctx context.Context, table int, row ...driver.Value) error {
	if s.err != nil {
		return s.err
	}
	if s.tx == nil {
		return sql.ErrTxDone
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.ctx.Err(); err != nil {
		return err
	}
	s.pending[table] = append(s.pending[table], row)
	s.buffered++
	// A duplicate leaves room in this transaction. Commit at precisely the
	// same inserted-row boundary as a stream of individual writes.
	if int64(s.buffered)+s.batchRows < importedSinkBatchSize {
		return nil
	}
	if s.err = s.drain(ctx); s.err != nil {
		return s.err
	}
	if s.batchRows < importedSinkBatchSize {
		return nil
	}
	if s.err = s.commit(); s.err != nil {
		return s.err
	}
	s.tx, s.err = s.conn.BeginTx(s.ctx, nil)
	return s.err
}

func (s *ImportedDataSink) drain(ctx context.Context) error {
	for i, batch := range s.pending {
		if len(batch) == 0 {
			continue
		}
		count, err := s.insertBatch(ctx, importedTables[i], batch)
		if err != nil {
			return fmt.Errorf("insert %s: %w", importedTables[i].name, err)
		}
		s.batchRows += count
		s.rows += count
		s.pending[i] = nil
	}
	s.buffered = 0
	return nil
}

func (t importedTable) appenderColumns() ([]string, []duckdb.TypeInfo, error) {
	var names []string
	var types []duckdb.TypeInfo
	for _, group := range []struct {
		names string
		kind  duckdb.Type
	}{
		{"seq", duckdb.TYPE_BIGINT}, {"site_id import_id", duckdb.TYPE_UUID}, {"date", duckdb.TYPE_DATE},
		{t.keys, duckdb.TYPE_VARCHAR}, {t.metrics, duckdb.TYPE_BIGINT}, {"source_file", duckdb.TYPE_VARCHAR},
	} {
		info, err := duckdb.NewTypeInfo(group.kind)
		if err != nil {
			return nil, nil, err
		}
		for name := range strings.FieldsSeq(group.names) {
			names = append(names, name)
			types = append(types, info)
		}
	}
	return names, types, nil
}

func (s *ImportedDataSink) insertBatch(ctx context.Context, table importedTable, batch [][]driver.Value) (int64, error) {
	keys := strings.Fields("site_id date " + table.keys)
	columns, types, err := table.appenderColumns()
	if err != nil {
		return 0, err
	}
	// All identifiers come from importedTables. The ordinal preserves the
	// first input row even when DuckDB runs window partitions in parallel.
	predicates := make([]string, len(keys))
	for i, key := range keys {
		predicates[i] = "old." + key + " IS NOT DISTINCT FROM a." + key
	}
	query := "INSERT INTO temp.import_batch BY NAME SELECT a.* FROM appended_data a " +
		"ANTI JOIN " + table.name + " old ON " + strings.Join(predicates, " AND ")
	// Query appenders do not return an affected-row count. Stage just the
	// new keys and deduplicate across all native flushes in the final insert.
	//nolint:gosec // table and column identifiers come from fixed importedTables definitions.
	stage := "CREATE TEMP TABLE import_batch AS SELECT 0::BIGINT AS seq, " + strings.Join(columns[1:], ", ") + " FROM " + table.name + " LIMIT 0"
	if _, err := s.tx.ExecContext(ctx, stage); err != nil {
		return 0, err
	}
	if err := s.conn.Raw(func(raw any) error {
		if unwrapper, ok := raw.(duckdbConnUnwrapper); ok {
			raw = unwrapper.UnwrapDuckDBConn()
		}
		conn, ok := raw.(driver.Conn)
		if !ok {
			return fmt.Errorf("unexpected DuckDB connection %T", raw)
		}
		app, err := duckdb.NewQueryAppender(conn, query, "appended_data", types, columns)
		if err != nil {
			return err
		}
		values := make([]driver.Value, 3, len(columns))
		values[1], values[2] = s.siteID, s.importID
		for i, row := range batch {
			values[0] = i
			if err := app.AppendRow(append(values, row...)...); err != nil {
				return errors.Join(err, app.CloseWithCancel(ctx))
			}
		}
		return app.CloseWithCancel(ctx)
	}); err != nil {
		return 0, err
	}
	//nolint:gosec // table and key identifiers come from fixed importedTables definitions.
	insert := "INSERT INTO " + table.name + " BY NAME SELECT * EXCLUDE(seq) FROM temp.import_batch " +
		"QUALIFY row_number() OVER (PARTITION BY " + strings.Join(keys, ", ") + " ORDER BY seq) = 1"
	result, err := s.tx.ExecContext(ctx, insert)
	if err != nil {
		return 0, err
	}
	if _, err := s.tx.ExecContext(ctx, "DROP TABLE temp.import_batch"); err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (s *ImportedDataSink) commit() error {
	if err := s.tx.Commit(); err != nil {
		return fmt.Errorf("commit imported analytics batch: %w", err)
	}
	s.batchRows = 0
	s.tx = nil
	return nil
}

func (s *ImportedDataSink) Flush(ctx context.Context) error {
	defer s.Abort()
	if s.err != nil {
		return s.err
	}
	if s.tx == nil {
		return nil
	}
	s.err = s.drain(ctx)
	if s.err == nil {
		s.err = s.commit()
	}
	return s.err
}

func (s *ImportedDataSink) Abort() {
	if s.tx != nil {
		// Rows includes accepted rows even when the caller rolls them back.
		if s.buffered > 0 && s.err == nil && s.ctx.Err() == nil {
			s.err = s.drain(s.ctx)
		}
		_ = s.tx.Rollback()
		s.tx = nil
	}
	if s.conn != nil {
		s.stopClose()
		_ = s.conn.Close()
		s.conn = nil
	}
	clear(s.pending[:])
	s.buffered = 0
	s.batchRows = 0
}

func (s *Store) DeleteImportedDataForImport(ctx context.Context, siteID, importID uuid.UUID) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin imported data delete: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var deleted int64
	for _, query := range []string{
		"DELETE FROM imported_ga4_views_daily WHERE site_id = ? AND import_id = ?",
		"DELETE FROM imported_event_properties_daily WHERE site_id = ? AND import_id = ?",
		"DELETE FROM imported_event_dimensions_daily WHERE site_id = ? AND import_id = ?",
		"DELETE FROM imported_event_daily WHERE site_id = ? AND import_id = ?",
		"DELETE FROM imported_dimension_daily WHERE site_id = ? AND import_id = ?",
		"DELETE FROM imported_traffic_daily WHERE site_id = ? AND import_id = ?",
	} {
		result, err := tx.ExecContext(ctx, query, siteID, importID)
		if err != nil {
			return 0, fmt.Errorf("delete imported data: %w", err)
		}
		if affected, err := result.RowsAffected(); err == nil {
			deleted += affected
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit imported data delete: %w", err)
	}
	return deleted, nil
}
