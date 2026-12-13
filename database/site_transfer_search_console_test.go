package database

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

// Give each team the same property but a distinct mapping revision. Publish
// all three cells and leave the next generation partially staged.
func (f *transferFixture) seedSearchConsole(t *testing.T, team uuid.UUID) SearchConsoleV2Import {
	t.Helper()
	ctx := t.Context()
	control, store := f.manager.shared, f.store(t, team)
	requireTransferOK(t, control.UpsertGoogleSearchConsoleConnection(ctx, GoogleSearchConsoleConnectionInput{TeamID: team}))
	requireTransferOK(t, control.UpsertGoogleSearchConsoleSiteMapping(ctx, GoogleSearchConsoleSiteMappingInput{
		SiteID: f.site, TeamID: team, MappedBy: f.actor, PropertyURI: "sc-domain:example.org",
	}))
	mapping, err := control.GetGoogleSearchConsoleSiteMappingForTeam(ctx, f.site, team)
	requireTransferOK(t, err)
	if mapping == nil {
		t.Fatal("missing Search Console mapping")
	}
	key := SearchConsoleV2Key{
		SiteID: f.site, PropertyURI: mapping.PropertyURI, Revision: mapping.Revision, Scope: SearchConsoleScopeGenerativeAI,
	}
	day := searchConsoleV2TestDay
	begin := func() SearchConsoleV2Import {
		t.Helper()
		var run SearchConsoleV2Import
		requireTransferOK(t, control.WithGoogleSearchConsoleMapping(ctx, *mapping, func() error {
			var err error
			run, err = store.BeginSearchConsoleV2Import(ctx, key, day, day)
			return err
		}))
		return run
	}
	run := begin()
	stageSearchConsoleV2(t, store, run, day, "property", SearchConsoleV2Fact{Clicks: 3, Impressions: 4})
	stageSearchConsoleV2(t, store, run, day, "pages", SearchConsoleV2Fact{Page: "https://example.org/", Clicks: 3, Impressions: 4})
	stageSearchConsoleV2(t, store, run, day, "audience", SearchConsoleV2Fact{Country: "usa", Device: "mobile", Clicks: 3, Impressions: 4})
	requireTransferOK(t, control.WithGoogleSearchConsoleMapping(ctx, *mapping, func() error {
		return store.PublishSearchConsoleV2Import(ctx, run)
	}))
	refresh := begin()
	stageSearchConsoleV2(t, store, refresh, day, "property", SearchConsoleV2Fact{Clicks: 7, Impressions: 8})
	return refresh
}

func (f *transferFixture) assertSearchConsoleOwner(t *testing.T, team uuid.UUID, refresh SearchConsoleV2Import) {
	t.Helper()
	ctx := t.Context()
	mapping, err := f.manager.shared.GetGoogleSearchConsoleSiteMappingForTeam(ctx, f.site, team)
	requireTransferOK(t, err)
	if mapping == nil || mapping.Revision != refresh.Key.Revision || mapping.PropertyURI != refresh.Key.PropertyURI {
		t.Fatalf("changed Search Console mapping: %+v", mapping)
	}
	store := f.store(t, team)
	for _, dataset := range []string{"property", "pages", "audience"} {
		assertSearchConsoleV2Active(t, store, refresh.Key, dataset, 1, 3)
	}
	pending, cells, err := store.PendingSearchConsoleV2Import(ctx, refresh.Key)
	requireTransferOK(t, err)
	if pending == nil || pending.Generation != refresh.Generation || len(cells) != 1 ||
		cells[0].Dataset != "property" || cells[0].RowCount != 1 || cells[0].PublishedAt != nil {
		t.Fatalf("lost pending refresh: %+v, cells %+v", pending, cells)
	}
	assertTableCount(t, ctx, store, "search_console_v2_facts", "generation", refresh.Generation, 1)
}

func (f *transferFixture) assertRetiredMapping(t *testing.T, team uuid.UUID, refresh SearchConsoleV2Import) {
	t.Helper()
	ctx := t.Context()
	old := GoogleSearchConsoleSiteMapping{
		SiteID: f.site, TeamID: team, PropertyURI: refresh.Key.PropertyURI, Revision: refresh.Key.Revision,
	}
	err := f.manager.shared.WithGoogleSearchConsoleMapping(ctx, old, func() error { return nil })
	if !errors.Is(err, ErrGoogleSearchConsoleMappingChanged) {
		t.Fatalf("former owner can still publish: %v", err)
	}
	assertTableCount(t, ctx, f.manager.shared, "google_search_console_site_mappings", "site_id", f.site, 0)
}
