package database

import (
	"context"
	"database/sql"
	"fmt"
	"os"

	"hitkeep/exportfmt"
)

func (s *Store) exportQueryToTempFile(
	ctx context.Context,
	prefix string,
	selectQuery string,
	args []any,
	format string,
) (string, error) {
	normalizedFormat := exportfmt.Normalize(format, exportfmt.FormatCSV)
	tmpFile, err := os.CreateTemp("", prefix+"*"+exportfmt.Suffix(normalizedFormat))
	if err != nil {
		return "", fmt.Errorf("failed to create export file: %w", err)
	}

	filename := tmpFile.Name()
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(filename)
		return "", fmt.Errorf("failed to close export file: %w", err)
	}

	duckFormat := exportfmt.DuckDBCopyOptions(normalizedFormat)
	if exportfmt.IsSpreadsheet(normalizedFormat) {
		selectQuery = exportfmt.SpreadsheetQuery(selectQuery)
	}
	//nolint:gosec // filename is generated locally; selectQuery uses parameter placeholders.
	copyQuery := fmt.Sprintf("COPY (%s) TO '%s' (FORMAT %s, USE_TMP_FILE false);", selectQuery, escapeSQLString(filename), duckFormat)
	err = s.WithDuckDBSession(ctx, DuckDBSessionOptions{
		Excel: normalizedFormat == exportfmt.FormatXLSX,
	}, func(conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx, copyQuery, args...)
		return err
	})
	if err != nil {
		_ = os.Remove(filename)
		return "", err
	}

	return filename, nil
}
