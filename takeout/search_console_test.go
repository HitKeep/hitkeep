package takeout

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/auth"
	"hitkeep/database"
)

func requireTakeoutSuccess(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func mapTakeoutSite(t *testing.T, control *database.Store, siteID uuid.UUID, property string) database.GoogleSearchConsoleSiteMapping {
	t.Helper()
	ctx := t.Context()
	teamID, err := control.GetSiteTenantID(ctx, siteID)
	requireTakeoutSuccess(t, err)
	requireTakeoutSuccess(t, control.UpsertGoogleSearchConsoleSiteMapping(ctx, database.GoogleSearchConsoleSiteMappingInput{
		SiteID: siteID, TeamID: teamID, PropertyURI: property,
	}))
	m, err := control.GetGoogleSearchConsoleSiteMapping(ctx, siteID)
	requireTakeoutSuccess(t, err)
	if m == nil || m.Revision == uuid.Nil {
		t.Fatal("missing mapping")
	}
	return *m
}

// Use real publication for the report and direct inserts for adversarial
// fixtures, including combinations a current importer would refuse.
func publishTakeoutReport(t *testing.T, store *database.Store, m database.GoogleSearchConsoleSiteMapping, day time.Time, scope string, facts map[string]database.SearchConsoleV2Fact) uuid.UUID {
	t.Helper()
	ctx := t.Context()
	key := database.SearchConsoleV2Key{SiteID: m.SiteID, PropertyURI: m.PropertyURI, Revision: m.Revision, Scope: scope}
	run, err := store.BeginSearchConsoleV2Import(ctx, key, day, day)
	requireTakeoutSuccess(t, err)
	for _, dataset := range database.SearchConsoleV2Datasets(scope) {
		cell := database.SearchConsoleV2Cell{Date: day, Dataset: dataset, AggregationType: "byProperty"}
		if dataset == "pages" || dataset == "detail" {
			cell.AggregationType = "byPage"
		}
		if f, ok := facts[dataset]; ok {
			cell.Facts = []database.SearchConsoleV2Fact{f}
		}
		requireTakeoutSuccess(t, store.StageSearchConsoleV2Cell(ctx, run, cell))
	}
	requireTakeoutSuccess(t, store.PublishSearchConsoleV2Import(ctx, run))
	return run.Generation
}

func insertTakeoutQuery(t *testing.T, store *database.Store, m database.GoogleSearchConsoleSiteMapping, day time.Time, query string) {
	t.Helper()
	ctx := t.Context()
	generation := uuid.New()
	requireTakeoutSuccess(t, store.Exec(ctx, `
		INSERT INTO search_console_v2_cells
			(site_id, scope, property_uri, mapping_revision, generation, date, dataset, aggregation_type, row_count, truncated, published_at)
		VALUES (?, 'overall', ?, ?, ?, ?, 'queries', 'byProperty', 1, false, now())`,
		m.SiteID, m.PropertyURI, m.Revision, generation, day))
	requireTakeoutSuccess(t, store.Exec(ctx, `
		INSERT INTO search_console_v2_facts
			(site_id, scope, generation, date, dataset, query, page, country, device, appearance, clicks, impressions)
		VALUES (?, 'overall', ?, ?, 'queries', ?, '', '', '', '', 3, 8)`,
		m.SiteID, generation, day, query))
}

func TestTakeoutSearchConsoleOnlyPublishedMappedFacts(t *testing.T) {
	ctx, store, service, userID, siteID := setupTakeoutFixture(t)
	m := mapTakeoutSite(t, store, siteID, "https://takeout.test/a'b/")
	requireTakeoutSuccess(t, store.UpdateSiteRetention(ctx, siteID, userID, 0, false))
	requireTakeoutSuccess(t, store.UpsertGoogleSearchConsoleConnection(ctx, database.GoogleSearchConsoleConnectionInput{
		TeamID: m.TeamID, AccessToken: "excluded-access", RefreshToken: "excluded-refresh", GoogleAccountEmail: "excluded@example.test",
	}))
	// Connecting rotates the mapping revision, even for the same property.
	current, err := store.GetGoogleSearchConsoleSiteMapping(ctx, siteID)
	requireTakeoutSuccess(t, err)
	if current == nil || current.Revision == m.Revision {
		t.Fatal("expected a fresh grant revision")
	}
	day := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	previous := m
	m = *current
	requireTakeoutSuccess(t, store.UpsertGoogleSearchConsoleSyncState(ctx, database.GoogleSearchConsoleSyncStateInput{
		SiteID: siteID, TeamID: m.TeamID, LastErrorCategory: "excluded-diagnostic",
	}))
	requireTakeoutSuccess(t, store.Exec(ctx, `
		INSERT INTO search_console_facts (site_id, property_uri, date, query)
		VALUES (?, ?, ?, 'excluded-legacy')`, siteID, m.PropertyURI, day))
	publishTakeoutReport(t, store, m, day, "overall", map[string]database.SearchConsoleV2Fact{
		"property": {Clicks: 1, Impressions: 1},
		"queries":  {Query: "excluded-retired"},
	})
	generation := publishTakeoutReport(t, store, m, day, "overall", map[string]database.SearchConsoleV2Fact{
		"property": {Clicks: 21, Impressions: 42},
		"detail":   {Query: "=1+2", Page: "https://takeout.test/product", Country: "us", Device: "desktop", Clicks: 2, Impressions: 3, Position: new(2.25)},
	})
	publishTakeoutReport(t, store, m, day, "generativeAi", map[string]database.SearchConsoleV2Fact{
		"property": {Clicks: 4, Impressions: 9},
		"pages":    {Page: "https://takeout.test/ai", Clicks: 4, Impressions: 9},
		"audience": {Country: "DEU", Device: "TABLET", Clicks: 1, Impressions: 6},
	})
	// A pending refresh must not hide or replace the published result.
	pending, err := store.BeginSearchConsoleV2Import(ctx, database.SearchConsoleV2Key{
		SiteID: siteID, PropertyURI: m.PropertyURI, Revision: m.Revision, Scope: "generativeAi",
	}, day, day)
	requireTakeoutSuccess(t, err)
	requireTakeoutSuccess(t, store.StageSearchConsoleV2Cell(ctx, pending, database.SearchConsoleV2Cell{
		Date: day, Dataset: "pages", AggregationType: "byPage",
		Facts: []database.SearchConsoleV2Fact{{Page: "https://excluded-staged.test/"}},
	}))
	// User Takeout authorizes both mappings. Their components are not
	// interchangeable, even in a single physical store.
	sibling, err := store.CreateSite(ctx, userID, "sibling.test")
	requireTakeoutSuccess(t, err)
	siblingMapping := mapTakeoutSite(t, store, sibling.ID, "sc-domain:sibling.test")
	insertTakeoutQuery(t, store, previous, day, "excluded-previous-grant")
	other := m
	other.Revision = siblingMapping.Revision
	insertTakeoutQuery(t, store, other, day, "excluded-revision")
	other = m
	other.PropertyURI = siblingMapping.PropertyURI
	insertTakeoutQuery(t, store, other, day, "excluded-property")
	other = m
	other.SiteID = uuid.New()
	insertTakeoutQuery(t, store, other, day, "excluded-site")

	// A provider adding a query breakdown to AI or a new scope must not
	// silently extend the export. Give both fixtures matching cells.
	for i, scope := range []string{"generativeAi", "futureScope"} {
		date := day.AddDate(0, 0, -i-1)
		insertTakeoutQuery(t, store, m, date, "excluded-query")
		requireTakeoutSuccess(t, store.Exec(ctx, "UPDATE search_console_v2_cells SET scope = ? WHERE date = ?", scope, date))
		requireTakeoutSuccess(t, store.Exec(ctx, "UPDATE search_console_v2_facts SET scope = ? WHERE date = ?", scope, date))
	}

	// Even with a colliding generation, orphans and unsupported dimensions
	// must not acquire the published cell's authority.
	requireTakeoutSuccess(t, store.Exec(ctx, `
		INSERT INTO search_console_v2_facts
		SELECT site_id, 'generativeAi', generation, date, dataset, 'excluded-scope', page, country, device, appearance, clicks, impressions, position
		FROM search_console_v2_facts WHERE generation = ? AND dataset = 'detail'`, generation))
	requireTakeoutSuccess(t, store.Exec(ctx, `
		UPDATE search_console_v2_facts SET query = 'excluded-dimension', appearance = 'excluded-appearance', position = 99
		WHERE scope = 'generativeAi'`))
	requireTakeoutSuccess(t, store.Exec(ctx, `
		INSERT INTO search_console_v2_facts
		SELECT * REPLACE ('excluded-device' AS device) FROM search_console_v2_facts
		WHERE scope = 'generativeAi' AND dataset = 'audience'`))
	requireTakeoutSuccess(t, store.Exec(ctx, `
		UPDATE search_console_v2_cells SET truncated = true WHERE generation = ? AND dataset = 'detail'`, generation))

	for _, export := range []func() (string, error){
		func() (string, error) { return service.ExportSiteData(ctx, siteID, "json") },
		func() (string, error) { return service.ExportUserData(ctx, userID, "json") },
	} {
		file, err := export()
		requireTakeoutSuccess(t, err)
		raw, err := os.ReadFile(file)
		requireTakeoutSuccess(t, err)
		for _, forbidden := range []string{"excluded", m.Revision.String(), generation.String(), pending.Generation.String(), "mapping_revision", "published_at", "retired_at", "access_token", "refresh_token", "last_error_category"} {
			if strings.Contains(string(raw), forbidden) {
				t.Errorf("unexpected %q in takeout", forbidden)
			}
		}
		count := 0
		for _, row := range readJSONTakeoutRows(t, file) {
			if row["record_type"] != "search_console_v2" {
				continue
			}
			count++
			if row["site_id"] != siteID.String() || row["gsc_property_uri"] != m.PropertyURI || row["gsc_date"] != day.Format(time.DateOnly) || row["gsc_row_count"] != 1.0 {
				t.Fatalf("wrong report identity or row count: %v", row)
			}
			switch row["gsc_dataset"] {
			case "detail":
				if row["gsc_scope"] != "overall" || row["gsc_query"] != "=1+2" || row["gsc_country"] != "USA" || row["gsc_device"] != "DESKTOP" || row["gsc_position"] != 2.25 || row["gsc_truncated"] != true {
					t.Fatal("lost detail dimensions, position or truncation")
				}
			case "property":
				overall := row["gsc_scope"] == "overall" && row["gsc_clicks"] == 21.0 && row["gsc_impressions"] == 42.0
				ai := row["gsc_scope"] == "generativeAi" && row["gsc_clicks"] == 4.0 && row["gsc_impressions"] == 9.0
				if (!overall && !ai) || row["gsc_aggregation_type"] != "byProperty" || row["gsc_position"] != nil {
					t.Fatal("incorrect property totals")
				}
			case "pages":
				if row["gsc_scope"] != "generativeAi" || row["gsc_aggregation_type"] != "byPage" || row["gsc_page"] != "https://takeout.test/ai" || row["gsc_query"] != nil || row["gsc_position"] != nil {
					t.Fatal("incorrect generative AI page")
				}
			case "audience":
				if row["gsc_scope"] != "generativeAi" || row["gsc_aggregation_type"] != "byProperty" ||
					row["gsc_country"] != "DEU" || row["gsc_device"] != "TABLET" || row["gsc_clicks"] != 1.0 || row["gsc_impressions"] != 6.0 ||
					row["gsc_query"] != nil || row["gsc_position"] != nil || row["gsc_page"] != nil || row["gsc_appearance"] != nil {
					t.Fatal("incorrect generative AI audience")
				}
			default:
				t.Fatal("unexpected dataset")
			}
		}
		if count != 5 {
			t.Fatalf("got %d report facts, want 5", count)
		}
	}
}

func TestTakeoutSearchConsoleRejectsStaleSelection(t *testing.T) {
	for _, change := range []string{"retention", "remap", "transfer"} {
		t.Run(change, func(t *testing.T) {
			ctx, store, service, userID, siteID := setupTakeoutFixture(t)
			m := mapTakeoutSite(t, store, siteID, "sc-domain:takeout.test")
			insertTakeoutQuery(t, store, m, time.Now().UTC().AddDate(0, 0, -31), "excluded-history")
			plan, err := service.prepareTakeout(ctx, uuid.Nil, siteID)
			requireTakeoutSuccess(t, err)
			switch change {
			case "retention":
				requireTakeoutSuccess(t, store.UpdateSiteRetention(ctx, siteID, userID, 14, false))
			case "remap":
				requireTakeoutSuccess(t, store.DeleteGoogleSearchConsoleSiteMapping(ctx, siteID))
				mapTakeoutSite(t, store, siteID, m.PropertyURI)
			case "transfer":
				// Even a legacy transfer that left a mapping behind must be safe.
				destination, err := store.CreateTenant(ctx, userID, "Destination", "")
				requireTakeoutSuccess(t, err)
				requireTakeoutSuccess(t, store.TransferSiteTeamWithAudit(ctx, siteID, destination.ID, false, nil))
			}
			file, err := service.exportData(ctx, plan, "json")
			if !errors.Is(err, database.ErrGoogleSearchConsoleMappingChanged) || file != "" {
				t.Fatalf("stale export returned %q, %v", file, err)
			}
			if entries, err := os.ReadDir(service.path); err != nil || len(entries) != 0 {
				t.Fatalf("stale export left files: %v, %v", entries, err)
			}

			file, err = service.ExportSiteData(ctx, siteID, "json")
			requireTakeoutSuccess(t, err)
			raw, err := os.ReadFile(file)
			requireTakeoutSuccess(t, err)
			if strings.Contains(string(raw), "excluded-history") {
				t.Fatal("fresh export inherited formerly authorized report")
			}
		})
	}
}

func TestTakeoutSearchConsoleUserRequiresCurrentReportAccess(t *testing.T) {
	ctx, store, service, ownerID, _ := setupTakeoutFixture(t)
	viewerID, err := store.CreateUser(ctx, "viewer@example.test", "hash")
	requireTakeoutSuccess(t, err)
	team, err := store.CreateTenant(ctx, ownerID, "Inviting team", "")
	requireTakeoutSuccess(t, err)
	requireTakeoutSuccess(t, store.SetActiveTenantID(ctx, ownerID, team.ID))
	site, err := store.CreateSite(ctx, ownerID, "invite.test")
	requireTakeoutSuccess(t, err)
	m := mapTakeoutSite(t, store, site.ID, "sc-domain:invite.test")
	insertTakeoutQuery(t, store, m, time.Now().UTC(), "viewer-report")
	createTakeoutHit(t, store, site.ID, "/viewer-hit")
	requireTakeoutSuccess(t, store.AddPendingSiteMemberInviteAccess(ctx, site.ID, viewerID, auth.SiteViewer, ownerID))

	check := func(want bool) {
		t.Helper()
		file, err := service.ExportUserData(ctx, viewerID, "json")
		requireTakeoutSuccess(t, err)
		raw, err := os.ReadFile(file)
		requireTakeoutSuccess(t, err)
		if strings.Contains(string(raw), "viewer-report") != want || strings.Contains(string(raw), "/viewer-hit") != want {
			t.Fatalf("expected report and hit access %v", want)
		}
		service.CleanupExportFile(file)
	}
	check(false)
	requireTakeoutSuccess(t, store.AddTeamMember(ctx, team.ID, viewerID, database.TenantRoleMember, ownerID))
	check(true)
	plan, err := service.prepareTakeout(ctx, viewerID, uuid.Nil)
	requireTakeoutSuccess(t, err)
	requireTakeoutSuccess(t, store.RemoveSiteMember(ctx, site.ID, viewerID, ownerID))
	if file, err := service.exportData(ctx, plan, "json"); file != "" || !errors.Is(err, database.ErrGoogleSearchConsoleMappingChanged) {
		t.Fatalf("released revoked viewer export: %q, %v", file, err)
	}
	check(false)
}

func TestTakeoutSearchConsoleTenantStores(t *testing.T) {
	for _, split := range []bool{false, true} {
		t.Run(fmt.Sprintf("split=%t", split), func(t *testing.T) {
			ctx, control, _, ownerID, defaultSite := setupTakeoutFixture(t)
			root := t.TempDir()
			if split {
				// A migrated default file lets the manager use the production
				// attached-catalog path without running a split migration.
				id, err := control.GetDefaultTenantID(ctx)
				requireTakeoutSuccess(t, err)
				dir := filepath.Join(root, "tenants", id.String())
				requireTakeoutSuccess(t, os.MkdirAll(dir, 0o700))
				store, err := database.OpenMigratedTenantStore(ctx, filepath.Join(dir, "hitkeep.db"))
				requireTakeoutSuccess(t, err)
				requireTakeoutSuccess(t, store.Close())
				requireTakeoutSuccess(t, control.Exec(ctx, "INSERT INTO data_migrations VALUES ('default_tenant_split_v1', now())"))
			}
			manager := database.NewTenantStoreManager(control, root, database.WithTenantDataPlane(split))
			t.Cleanup(func() { _ = manager.Close() })
			service := NewTakeoutServiceWithTenantStores(control, manager, filepath.Join(root, "exports"))
			viewerID, err := control.CreateUser(ctx, "member@example.test", "hash")
			requireTakeoutSuccess(t, err)
			day := time.Now().UTC().Truncate(24 * time.Hour)
			seed := func(id uuid.UUID, query string) *database.Store {
				t.Helper()
				requireTakeoutSuccess(t, control.UpdateSiteRetention(ctx, id, ownerID, 30, false))
				m := mapTakeoutSite(t, control, id, "sc-domain:shared.test")
				store, _, err := manager.ResolveSiteStore(ctx, id)
				requireTakeoutSuccess(t, err)
				insertTakeoutQuery(t, store, m, day, query)
				insertTakeoutQuery(t, store, m, day.AddDate(0, 0, -31), "excluded-expired")
				if store != control {
					insertTakeoutQuery(t, control, m, day, "excluded-control")
				}
				return store
			}
			requireTakeoutSuccess(t, control.AddSiteMember(ctx, defaultSite, viewerID, auth.SiteViewer, ownerID))
			defaultStore := seed(defaultSite, "default-report")
			var teamSite uuid.UUID
			for i := range 2 {
				team, err := control.CreateTenant(ctx, ownerID, fmt.Sprintf("Reports %d", i), "")
				requireTakeoutSuccess(t, err)
				requireTakeoutSuccess(t, control.SetActiveTenantID(ctx, ownerID, team.ID))
				requireTakeoutSuccess(t, control.AddTeamMember(ctx, team.ID, viewerID, database.TenantRoleMember, ownerID))
				site, err := control.CreateSite(ctx, ownerID, fmt.Sprintf("team%d.shared.test", i))
				requireTakeoutSuccess(t, err)
				requireTakeoutSuccess(t, control.AddSiteMember(ctx, site.ID, viewerID, auth.SiteViewer, ownerID))
				teamSite = site.ID
				store := seed(site.ID, fmt.Sprintf("=team%d", i))
				if store == defaultStore || store == control {
					t.Fatal("team site was not isolated")
				}
				other, err := control.CreateSite(ctx, ownerID, fmt.Sprintf("private%d.shared.test", i))
				requireTakeoutSuccess(t, err)
				seed(other.ID, "excluded-sibling")
			}

			file, err := service.ExportUserData(ctx, viewerID, "json")
			requireTakeoutSuccess(t, err)
			raw, err := os.ReadFile(file)
			requireTakeoutSuccess(t, err)
			if strings.Contains(string(raw), "excluded") || strings.Count(string(raw), "search_console_v2") != 3 {
				t.Fatal("unexpected user report coverage")
			}
			for _, query := range []string{"default-report", "=team0", "=team1"} {
				if !strings.Contains(string(raw), query) {
					t.Fatalf("missing %s", query)
				}
			}

			file, err = service.ExportSiteData(ctx, teamSite, "csv")
			requireTakeoutSuccess(t, err)
			rows := readCSVTakeout(t, file)
			if len(rows) != 2 {
				t.Fatalf("expected header and one team fact, got %d rows", len(rows))
			}
			requireCSVTakeoutRow(t, rows, map[string]string{"record_type": "search_console_v2"}, map[string]string{
				"site_id": teamSite.String(), "gsc_query": "'=team1", "gsc_position": "",
			})
			if split {
				legacy := NewTakeoutService(control, filepath.Join(root, "legacy"))
				if file, err := legacy.ExportSiteData(ctx, defaultSite, "json"); file != "" || err == nil {
					t.Fatal("read legacy control analytics after split")
				}
				checkTakeoutSearchConsoleFormats(t, service, control, viewerID, teamSite)
			}
		})
	}
}

func checkTakeoutSearchConsoleFormats(t *testing.T, service *TakeoutService, control *database.Store, viewerID, siteID uuid.UUID) {
	t.Helper()
	ctx := t.Context()
	file, err := service.ExportUserData(ctx, viewerID, "parquet")
	requireTakeoutSuccess(t, err)
	var count int
	requireTakeoutSuccess(t, control.DB().QueryRowContext(ctx, `
		SELECT count(*) FROM read_parquet(?) WHERE record_type = 'search_console_v2'
			AND site_id = ? AND gsc_query = '=team1' AND gsc_position IS NULL AND gsc_clicks = 3`, file, siteID).Scan(&count))
	if count != 1 {
		t.Fatalf("expected one unmodified Parquet fact, got %d", count)
	}
	file, err = service.ExportUserData(ctx, viewerID, "xlsx")
	requireTakeoutSuccess(t, err)
	var query string
	requireTakeoutSuccess(t, control.DB().QueryRowContext(ctx, `
		SELECT gsc_query FROM read_xlsx(?, header=true, all_varchar=true)
		WHERE record_type = 'search_console_v2' AND site_id = ?`, file, siteID.String()).Scan(&query))
	if query != "'=team1" {
		t.Fatalf("unprotected spreadsheet query %q", query)
	}
	file, err = service.ExportSiteData(ctx, siteID, "ndjson")
	requireTakeoutSuccess(t, err)
	raw, err := os.ReadFile(file)
	requireTakeoutSuccess(t, err)
	if !strings.Contains(string(raw), `"=team1"`) || strings.Contains(string(raw), "excluded") {
		t.Fatal("unexpected NDJSON scope or query")
	}
	another, err := service.ExportSiteData(ctx, siteID, "ndjson")
	requireTakeoutSuccess(t, err)
	if file == another {
		t.Fatal("two requests shared a file")
	}
	info, err := os.Stat(file)
	requireTakeoutSuccess(t, err)
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("export not private: %v", info.Mode())
	}
}

func TestTakeoutSearchConsoleSpreadsheetTextAndUnmapping(t *testing.T) {
	ctx, store, service, _, siteID := setupTakeoutFixture(t)
	m := mapTakeoutSite(t, store, siteID, "sc-domain:takeout.test")
	day := time.Now().UTC().Truncate(24 * time.Hour)
	inputs := []string{"=SUM(1,2)", "-2", "+3", "@sum", "\t=1", "  +2", "＝3", "café", "東京"}
	for i, input := range inputs {
		insertTakeoutQuery(t, store, m, day.AddDate(0, 0, -i), input)
	}
	file, err := service.ExportSiteData(ctx, siteID, "csv")
	requireTakeoutSuccess(t, err)
	rows := readCSVTakeout(t, file)
	for _, input := range inputs {
		want := "'" + input
		if input == "café" || input == "東京" {
			want = input
		}
		requireCSVTakeoutRow(t, rows, map[string]string{"gsc_query": want}, map[string]string{"record_type": "search_console_v2"})
	}
	requireTakeoutSuccess(t, store.DeleteGoogleSearchConsoleSiteMapping(ctx, siteID))
	file, err = service.ExportSiteData(ctx, siteID, "json")
	requireTakeoutSuccess(t, err)
	raw, err := os.ReadFile(file)
	requireTakeoutSuccess(t, err)
	if strings.Contains(string(raw), "search_console_v2") || strings.Contains(string(raw), "SUM(1,2)") {
		t.Fatal("unmapped history visible")
	}
}

func TestTakeoutNewFormatsPreserveSplitSpreadsheetRules(t *testing.T) {
	ctx, control, _, owner, _ := setupTakeoutFixture(t)
	manager := database.NewTenantStoreManager(control, t.TempDir())
	t.Cleanup(func() { _ = manager.Close() })
	team, err := control.CreateTenant(ctx, owner, "Formats", "")
	requireTakeoutSuccess(t, err)
	requireTakeoutSuccess(t, control.SetActiveTenantID(ctx, owner, team.ID))
	site, err := control.CreateSite(ctx, owner, "formats.example.test")
	requireTakeoutSuccess(t, err)
	store, _, err := manager.ResolveSiteStore(ctx, site.ID)
	requireTakeoutSuccess(t, err)
	createTakeoutHit(t, store, site.ID, "=visitor")
	mapping := mapTakeoutSite(t, control, site.ID, "sc-domain:formats.example.test")
	insertTakeoutQuery(t, store, mapping, time.Now().UTC().Truncate(24*time.Hour), "=search")
	service := NewTakeoutServiceWithTenantStores(control, manager, t.TempDir())
	for _, tc := range []struct {
		format, reader, guard string
	}{
		{"csv.gz", "read_csv(?, header=true, all_varchar=true)", "'"},
		{"tsv", "read_csv(?, header=true, all_varchar=true, delim='\\t')", "'"},
		{"ndjson.gz", "read_ndjson(?)", ""},
		{"parquet-zstd", "read_parquet(?)", ""},
	} {
		t.Run(tc.format, func(t *testing.T) {
			file, err := service.ExportSiteData(ctx, site.ID, tc.format)
			requireTakeoutSuccess(t, err)
			defer service.CleanupExportFile(file)
			var path, search string
			query := "SELECT max(path), max(gsc_query) FROM " + tc.reader
			requireTakeoutSuccess(t, control.DB().QueryRowContext(ctx, query, file).Scan(&path, &search))
			if path != tc.guard+"=visitor" || search != tc.guard+"=search" {
				t.Fatalf("unexpected visitor and provider text: %q, %q", path, search)
			}
		})
	}
}
