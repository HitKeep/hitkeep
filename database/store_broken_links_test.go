package database

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func TestBrokenLinks(t *testing.T) {
	ctx := t.Context()
	s := newSharedTestFixtureStore(t)
	user, err := s.CreateUser(ctx, "missing@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	site, err := s.CreateSite(ctx, user, "missing.example")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateSite(ctx, user, "other.example")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	session := uuid.New()
	for _, h := range []struct {
		id        uuid.UUID
		at        time.Time
		path, ref string
		status    *int
	}{
		{site.ID, now, "/lost?token=secret", "https://www.missing.example/catalog?private", new(404)},
		{site.ID, now, "/lost", "https://u:p@missing.example/catalog#private", new(404)},
		{site.ID, now, "/lost", "https://missing.example.evil.test", new(404)},
		{site.ID, now, "/lost", "https://missing.example/", new(404)},
		{site.ID, now, "/lost", "", new(404)},
		{site.ID, now, "/lost", "https://outside.example/blog", new(500)},
		{site.ID, now.Add(-48 * time.Hour), "/lost", "", new(404)},
		{site.ID, now.Add(-48 * time.Hour), "/old", "", new(404)},
		{other.ID, now, "/private", "", new(404)},
		{site.ID, now, "/ok", "", new(200)},
		{site.ID, now, "/unmeasured", "", nil},
	} {
		if err := s.CreateHit(ctx, &api.Hit{SiteID: h.id, SessionID: session, PageID: uuid.New(), Timestamp: h.at, Path: h.path, Referrer: &h.ref, StatusCode: h.status}); err != nil {
			t.Fatal(err)
		}
	}
	params := api.AnalyticsParams{SiteID: site.ID, Start: now.Add(-time.Hour), End: now.Add(time.Hour), CompareStart: now.Add(-49 * time.Hour), CompareEnd: now.Add(-47 * time.Hour)}
	result, err := s.GetBrokenLinks(ctx, params, api.BrokenLinkFilters{}, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if result.Total != 3 || len(result.Items) != 1 {
		t.Fatalf("page = %+v", result)
	}
	row := result.Items[0]
	if row.StatusCode != 404 || row.Path != "/lost" || row.Hits != 5 || row.Visitors != 1 || *row.PreviousHits != 1 || *row.Delta != 4 || *row.Percent != 400 || len(row.Sources) != 3 {
		t.Fatalf("row = %+v", row)
	}
	result, err = s.GetBrokenLinks(ctx, params, api.BrokenLinkFilters{Path: "/lost", SourceKind: "internal"}, 10, 0)
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("internal = %+v %v", result, err)
	}
	row = result.Items[0]
	if row.Hits != 3 || row.Percent != nil || len(row.Sources) != 2 || row.Sources[0].Page != "/catalog" || row.Sources[0].ClassHits != 3 || row.Sources[1].Page != "missing.example" {
		t.Fatalf("internal = %+v", row)
	}
	result, err = s.GetBrokenLinks(ctx, params, api.BrokenLinkFilters{StatusClass: "5xx", StatusCode: new(500)}, 10, 0)
	if err != nil || result.Total != 1 || len(result.Items) != 1 || result.Items[0].StatusCode != 500 || result.Items[0].Hits != 1 || len(result.Items[0].Sources) != 1 || result.Items[0].Sources[0].Page != "outside.example/blog" {
		t.Fatalf("server errors = %+v %v", result, err)
	}
	result, err = s.GetBrokenLinks(ctx, params, api.BrokenLinkFilters{}, 1, 2)
	if err != nil || len(result.Items) != 1 || result.Items[0].Path != "/old" || result.Items[0].Hits != 0 || *result.Items[0].Delta != -1 {
		t.Fatalf("previous only = %+v %v", result, err)
	}
}
