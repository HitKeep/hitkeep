package main

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"hitkeep/database"
	"hitkeep/searchconsole"
)

// Use the same synthetic search rows to seed the default week and its comparison.
// Limit the number of complete daily publications even for a large demo seed.
func seedFinalWebReports(ctx context.Context, shared, tenant *database.Store, teamID uuid.UUID, rows []database.SearchConsoleFactInput, now time.Time) error {
	if len(rows) == 0 {
		return nil
	}
	mapping, err := shared.GetGoogleSearchConsoleSiteMappingForTeam(ctx, rows[0].SiteID, teamID)
	if err != nil {
		return err
	}
	if mapping == nil || mapping.PropertyURI != rows[0].PropertyURI {
		return database.ErrGoogleSearchConsoleMappingChanged
	}
	byDate := make(map[time.Time][]database.SearchConsoleFactInput)
	for _, row := range rows {
		byDate[row.Date] = append(byDate[row.Date], row)
	}
	for _, scope := range []string{searchconsole.ScopeOverall, searchconsole.ScopeGenerativeAI} {
		earliest, end, err := searchconsole.FinalWebDates(now, scope)
		if err != nil {
			return err
		}
		start := end.AddDate(0, 0, -13)
		// Seed rows are newest first. Short fixtures can end before
		// the most recent settled Pacific day.
		if oldest := rows[len(rows)-1].Date; oldest.After(start) {
			start = oldest
		}
		if earliest.After(start) {
			start = earliest
		}
		if start.After(end) {
			continue
		}
		key := database.SearchConsoleV2Key{SiteID: mapping.SiteID, PropertyURI: mapping.PropertyURI, Revision: mapping.Revision, Scope: scope}
		var run database.SearchConsoleV2Import
		if err := shared.WithGoogleSearchConsoleMapping(ctx, *mapping, func() error {
			var err error
			run, err = tenant.BeginSearchConsoleV2Import(ctx, key, start, end)
			return err
		}); err != nil {
			return err
		}
		for date := end; !date.Before(start); date = date.AddDate(0, 0, -1) {
			if len(byDate[date]) == 0 {
				return errors.New("missing Search Console demo date")
			}
			for _, dataset := range database.SearchConsoleV2Datasets(scope) {
				cell := finalWebSeedCell(byDate[date], scope, dataset)
				if err := tenant.StageSearchConsoleV2Cell(ctx, run, cell); err != nil {
					return err
				}
			}
		}
		if err := shared.WithGoogleSearchConsoleMapping(ctx, *mapping, func() error {
			return tenant.PublishSearchConsoleV2Import(ctx, run)
		}); err != nil {
			return err
		}
	}
	return nil
}

func finalWebSeedCell(rows []database.SearchConsoleFactInput, scope, dataset string) database.SearchConsoleV2Cell {
	cell := database.SearchConsoleV2Cell{Date: rows[0].Date, Dataset: dataset, AggregationType: "byProperty"}
	if dataset == "pages" || dataset == "detail" {
		cell.AggregationType = "byPage"
	}
	// Keep first-seen order and consolidate duplicate dimensions such as
	// mobile across countries. AI is a subset without query or position.
	index := make(map[database.SearchConsoleV2Fact]int)
	for _, row := range rows {
		var dimensions database.SearchConsoleV2Fact
		switch dataset {
		case "queries":
			dimensions.Query = row.Query
		case "pages":
			dimensions.Page = row.Page
		case "countries":
			dimensions.Country = row.Country
		case "devices":
			dimensions.Device = row.Device
		case "audience":
			dimensions.Country, dimensions.Device = row.Country, row.Device
		case "detail":
			dimensions.Query, dimensions.Page = row.Query, row.Page
			dimensions.Country, dimensions.Device = row.Country, row.Device
		case "appearance":
			// Model video appearances on the demo documentation page.
			if row.Page != "https://acme-analytics.io/docs" {
				continue
			}
			dimensions.Appearance = "VIDEO"
		}
		i, found := index[dimensions]
		if !found {
			i = len(cell.Facts)
			index[dimensions] = i
			cell.Facts = append(cell.Facts, dimensions)
		}
		f := &cell.Facts[i]
		if scope == searchconsole.ScopeGenerativeAI {
			f.Clicks += int64(row.Clicks / 5)
			f.Impressions += int64(row.Impressions / 6)
			continue
		}
		if f.Position == nil {
			f.Position = new(float64)
		}
		f.Clicks += int64(row.Clicks)
		f.Impressions += int64(row.Impressions)
		*f.Position += (row.Position - *f.Position) * float64(row.Impressions) / float64(f.Impressions)
	}
	return cell
}
