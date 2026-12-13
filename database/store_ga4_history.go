package database

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	duckdb "github.com/duckdb/duckdb-go/v2"
	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/importables"
	json "hitkeep/jsonapi"
)

// GA4History covers only the requested property dates. Counts stay lossless
// across JSON clients and dates from different property zones stay separate.
type GA4History struct {
	Days        []GA4HistoryDay `json:"days"`
	MissingDays int             `json:"missing_days"`
}
type GA4HistoryDay struct {
	Date          string `json:"date"`
	TimeZone      string `json:"time_zone"`
	Views         string `json:"views"`
	PartialImport bool   `json:"partial_import"`
}

// ReadGA4History joins the bounded tenant date index to completed control
// records. Use the same retention and contiguity checks as the import screen.
// Never forward job IDs, manifests, uploaded files or creator details.
func (s *Store) ReadGA4History(ctx context.Context, analytics *Store, siteID uuid.UUID, from, to time.Time) (GA4History, error) {
	if siteID == uuid.Nil || analytics == nil || from.IsZero() || to.Before(from) || !to.Before(from.AddDate(0, 0, 90)) ||
		!from.Equal(from.UTC().Truncate(24*time.Hour)) || !to.Equal(to.UTC().Truncate(24*time.Hour)) {
		return GA4History{}, errors.New("invalid GA4 date window")
	}
	start, end := from.UTC().Format(time.DateOnly), to.UTC().Format(time.DateOnly)
	// One fact read, then one authorization read regardless of the number of
	// imports. Each date belongs to at most one import of at most 31 days.
	// Include adjacent dates of matching imports to check whole-job integrity.
	byImport := make(map[uuid.UUID][]api.GA4ViewDay)
	ids := []duckdb.UUID{}
	err := analytics.QueryList(ctx, `
        SELECT import_id, date, views FROM imported_ga4_views_daily
        WHERE site_id = ? AND import_id IN (
            SELECT import_id FROM imported_ga4_views_daily
            WHERE site_id = ? AND date BETWEEN ?::DATE AND ?::DATE
        ) ORDER BY date DESC LIMIT 2791
    `, func(rows *sql.Rows) error {
		var id uuid.UUID
		var date time.Time
		var views int64
		if err := rows.Scan(&id, &date, &views); err != nil {
			return err
		}
		if len(byImport[id]) == 0 {
			ids = append(ids, duckdb.UUID(id))
		}
		if len(byImport[id]) >= 31 {
			return errors.New("invalid GA4 import duration")
		}
		byImport[id] = append(byImport[id], api.GA4ViewDay{Date: date.Format(time.DateOnly), Views: views})
		return nil
	}, siteID, siteID, start, end)
	if err != nil {
		return GA4History{}, err
	}

	byDay := make(map[string]GA4HistoryDay)
	if len(ids) > 0 {
		err = s.QueryList(ctx, `
            SELECT id, rows_imported, CAST(manifest AS VARCHAR)
            FROM site_imports SEMI JOIN (SELECT unnest(?::UUID[]) AS id) ids USING (id)
            WHERE site_id=? AND provider=? AND status=? AND manifest IS NOT NULL
        `, func(rows *sql.Rows) error {
			var id uuid.UUID
			var n int64
			var raw string
			if err := rows.Scan(&id, &n, &raw); err != nil {
				return err
			}
			var manifest api.ImportManifest
			if err := json.Unmarshal([]byte(raw), &manifest); err != nil {
				return err
			}
			views, err := validatedGA4Views(&manifest, n, byImport[id])
			if err != nil || views == nil {
				return err
			}
			for _, day := range views.Days {
				if day.Date >= start && day.Date <= end {
					byDay[day.Date] = GA4HistoryDay{Date: day.Date, TimeZone: views.TimeZone, Views: strconv.FormatInt(day.Views, 10), PartialImport: views.Partial}
				}
			}
			return nil
		}, ids, siteID, importables.ProviderGA4, ImportStatusCompleted)
		if err != nil {
			return GA4History{}, err
		}
	}
	out := GA4History{Days: []GA4HistoryDay{}}
	for day := from.UTC(); !day.After(to); day = day.AddDate(0, 0, 1) {
		if row, ok := byDay[day.Format(time.DateOnly)]; ok {
			out.Days = append(out.Days, row)
		} else {
			out.MissingDays++
		}
	}
	return out, nil
}
