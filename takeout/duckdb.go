package takeout

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/google/uuid"
)

// ExportSiteDuckDB is only for human sessions with site.manage_data. It
// includes imported GA4 views, which ordinary site takeouts must omit.
func (s *TakeoutService) ExportSiteDuckDB(ctx context.Context, siteID uuid.UUID) (string, error) {
	plan, err := s.prepareTakeout(ctx, uuid.Nil, siteID)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(s.path, 0o700); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(s.path, "analysis_*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "analysis.duckdb")
	for _, source := range plan.sources {
		if !source.Source.IncludeAnalytics {
			continue
		}
		if err := source.Store.ExportSiteAnalysis(ctx, siteID, path); err != nil {
			return "", err
		}
		if err := s.validateTakeout(ctx, plan); err != nil {
			return "", err
		}
		if err := os.Chmod(path, 0o600); err != nil {
			return "", err
		}
		file, err := s.privateFile(fmt.Sprintf("site_takeout_%s_*.duckdb", siteID))
		if err != nil {
			return "", err
		}
		if err := os.Rename(path, file); err != nil {
			s.CleanupExportFile(file)
			return "", err
		}
		return file, nil
	}
	return "", errTakeoutAccessChanged
}
