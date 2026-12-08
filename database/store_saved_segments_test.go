package database

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"hitkeep/api"
)

func testSegmentDefinition(name string) api.SegmentDefinition {
	return api.SegmentDefinition{Name: name, Filters: []api.Filter{{Type: "path", Operator: api.FilterContains, Value: "/city/"}, {Type: "path", Operator: api.FilterNotContains, Value: "/preview/"}}}
}

func TestSavedSegmentUpgradeAndLifecycle(t *testing.T) {
	store, user, site := setupExclusionStore(t)
	defer store.Close()
	ctx := t.Context()
	for _, stmt := range []string{"DROP TABLE saved_segments", "DELETE FROM migrations WHERE migration='2026_12_07_000000_create_saved_segments.sql'"} {
		if err := store.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	def := testSegmentDefinition("  Straße  ")
	created, err := store.SaveSegment(ctx, site, uuid.Nil, 0, def, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.SavedSegmentByName(ctx, site, "  STRAßE")
	if err != nil || got.ID != created.ID || got.Name != "Straße" || !slices.Equal(got.Filters, def.Filters) || got.Revision != 1 {
		t.Fatalf("lookup %+v %v", got, err)
	}
	now := time.Now().UTC()
	for _, path := range []string{"/city/berlin", "/city/preview/berlin", "/home"} {
		if err := store.CreateHit(ctx, &api.Hit{SiteID: site, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: now, Path: path}); err != nil {
			t.Fatal(err)
		}
	}
	var inline, saved bytes.Buffer
	params := api.HitQueryParams{SiteID: site, UserID: user, Start: now.Add(-time.Hour), End: now.Add(time.Hour), Filters: def.Filters}
	if err := store.ExportHitsCSV(ctx, params, &inline); err != nil {
		t.Fatal(err)
	}
	params.Filters = got.Filters
	if err := store.ExportHitsCSV(ctx, params, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.String() != inline.String() || !strings.Contains(saved.String(), "/city/berlin") || strings.Contains(saved.String(), "/preview/") || strings.Contains(saved.String(), "/home") {
		t.Fatal("saved and inline exports must contain only the matching path")
	}
	foreign := uuid.New()
	if _, err := store.SaveSegment(ctx, foreign, got.ID, 1, def, nil); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("foreign update %v", err)
	}
	if err := store.DeleteSegment(ctx, foreign, got.ID, 1, nil); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("foreign delete %v", err)
	}
	if _, err := store.ResetSiteStats(ctx, site); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SavedSegment(ctx, site, got.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SavedSegment(ctx, site, got.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("survived delete: %v", err)
	}
}

func TestSavedSegmentWriterRaces(t *testing.T) {
	store, _, site := setupExclusionStore(t)
	defer store.Close()
	ctx := t.Context()
	race := func(conflict error, write func(int) error) {
		t.Helper()
		results := make([]error, 2)
		var wg sync.WaitGroup
		for i := range results {
			wg.Go(func() { results[i] = write(i) })
		}
		wg.Wait()
		if !(results[0] == nil && errors.Is(results[1], conflict) || results[1] == nil && errors.Is(results[0], conflict)) {
			t.Fatalf("concurrent results %v, want one %v", results, conflict)
		}
	}
	race(ErrSegmentDuplicate, func(i int) error {
		_, err := store.SaveSegment(ctx, site, uuid.Nil, 0, testSegmentDefinition([]string{"City", " city "}[i]), nil)
		return err
	})
	city, err := store.SavedSegmentByName(ctx, site, "city")
	if err != nil {
		t.Fatal(err)
	}
	race(ErrSegmentStale, func(i int) error {
		_, err := store.SaveSegment(ctx, site, city.ID, 1, testSegmentDefinition(fmt.Sprintf("City %d", i)), nil)
		return err
	})
	if err := store.DeleteSegment(ctx, site, city.ID, 1, nil); !errors.Is(err, ErrSegmentStale) {
		t.Fatal(err)
	}
	for i := range 48 {
		if _, err := store.SaveSegment(ctx, site, uuid.Nil, 0, testSegmentDefinition(fmt.Sprintf("Other %d", i)), nil); err != nil {
			t.Fatal(err)
		}
	}
	race(ErrSegmentQuota, func(i int) error {
		_, err := store.SaveSegment(ctx, site, uuid.Nil, 0, testSegmentDefinition(fmt.Sprintf("Final %d", i)), nil)
		return err
	})
	all, err := store.SavedSegments(ctx, site)
	if err != nil || len(all) != 50 || !slices.IsSortedFunc(all, func(a, b api.SavedSegment) int {
		return strings.Compare(segmentNameKey(a.Name), segmentNameKey(b.Name))
	}) {
		t.Fatalf("catalog: %d %v", len(all), err)
	}
	if err := store.DeleteSegment(ctx, site, city.ID, 2, nil); err != nil {
		t.Fatal(err)
	}
}

func TestSavedSegmentDefinitionBounds(t *testing.T) {
	valid := api.SegmentDefinition{Name: strings.Repeat("界", 80), Filters: slices.Repeat([]api.Filter{{Type: "path", Value: strings.Repeat("é", 256)}}, 12)}
	got, err := normalizeDefinition(valid)
	if err != nil || got.Filters[0].Operator != api.FilterEqual {
		t.Fatalf("boundary %v", err)
	}
	for _, d := range []api.SegmentDefinition{
		{Name: valid.Name + "a", Filters: valid.Filters}, {Name: "\x00", Filters: valid.Filters}, {Name: "City"},
		{Name: "City", Filters: slices.Repeat(valid.Filters, 2)}, {Name: "City", Filters: []api.Filter{{Type: "path", Value: strings.Repeat("é", 257)}}},
		{Name: "City", Filters: []api.Filter{{Type: "browser", Operator: api.FilterContains, Value: "x"}}}, {Name: "City", Filters: []api.Filter{{Type: "qr_code_id", Value: "bad"}}},
	} {
		if _, err := normalizeDefinition(d); !errors.Is(err, ErrSegmentInvalid) {
			t.Fatal("invalid definition accepted")
		}
	}
}
