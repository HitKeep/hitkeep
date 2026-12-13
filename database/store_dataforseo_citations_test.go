package database

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func dataForSEOCitationFixture(t *testing.T) (*Store, DataForSEOCitationScope) {
	t.Helper()
	ctx := t.Context()
	s, team, owner := dataForSEOTestTeam(t)
	site, err := s.CreateSite(ctx, owner, "example.com")
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.GetDataForSEOConnection(ctx, team, owner)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateDataForSEOConnection(ctx, team, owner, first, dataForSEOTestConnection(t, team)); err != nil {
		t.Fatal(err)
	}
	conn, err := s.GetDataForSEOConnection(ctx, team, owner)
	if err != nil {
		t.Fatal(err)
	}
	return s, DataForSEOCitationScope{
		TeamID: team, ActorID: owner, SiteID: site.ID, Connection: conn,
		Domain: site.Domain, LocationCode: 2276, LanguageCode: "de", Platform: "google",
	}
}

func TestDataForSEOCitationReservation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, scope := dataForSEOCitationFixture(t)
	requestID := uuid.New()
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := s.ReserveDataForSEOCitation(ctx, scope, requestID)
			results <- err
		}()
	}
	a, b := <-results, <-results
	if a == nil {
		a, b = b, a
	}
	if b != nil || !errors.Is(a, ErrDataForSEODuplicate) {
		t.Fatalf("expected exactly one reservation, got %v and %v", a, b)
	}
	if err := s.UpdateSiteDomain(ctx, scope.SiteID, "other.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckDataForSEOCitation(ctx, scope); !errors.Is(err, ErrDataForSEOStale) {
		t.Fatalf("late result after rename: %v", err)
	}
	if _, err := s.ReserveDataForSEOCitation(ctx, scope, uuid.New()); !errors.Is(err, ErrDataForSEOStale) {
		t.Fatalf("charged after rename: %v", err)
	}
	other, err := s.CreateTenant(ctx, scope.ActorID, "Other", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetActiveTenantID(ctx, scope.ActorID, other.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckDataForSEOCitation(ctx, scope); !errors.Is(err, ErrTenantMembershipRequired) {
		t.Fatalf("late result after team change: %v", err)
	}
}

func reserveDataForSEOTestLookup(t *testing.T, s *Store, scope DataForSEOCitationScope) DataForSEOCitationReservation {
	t.Helper()
	res, err := s.ReserveDataForSEOCitation(t.Context(), scope, uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestDataForSEOCitationSnapshots(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, scope := dataForSEOCitationFixture(t)
	now := time.Now().UTC()
	q := DataForSEOCitationQuery{SiteID: scope.SiteID, From: now.Add(-time.Hour), To: now.Add(time.Hour)}
	read := func(query DataForSEOCitationQuery, count int, truncated bool) []DataForSEOCitationSnapshot {
		t.Helper()
		result, err := s.GetDataForSEOCitations(ctx, query)
		if err != nil || len(result.Snapshots) != count || result.Truncated != truncated {
			t.Fatalf("unexpected history %+v, err %v", result, err)
		}
		return result.Snapshots
	}
	first := reserveDataForSEOTestLookup(t, s, scope)
	read(q, 0, false)
	zero, negative, large := int64(0), int64(-1), int64(1<<53)
	for _, pair := range [][2]*int64{{nil, &zero}, {&zero, nil}, {&negative, &zero}, {&zero, &large}, {&large, &zero}} {
		if err := s.SaveDataForSEOCitation(ctx, first, pair[0], pair[1]); err == nil {
			t.Fatal("accepted invalid counts")
		}
	}
	read(q, 0, false)
	if err := s.SaveDataForSEOCitation(ctx, first, &zero, &zero); err != nil {
		t.Fatal(err)
	}
	scope.Platform, scope.LocationCode, scope.LanguageCode = "chat_gpt", 2840, "en"
	if err := s.SaveDataForSEOCitation(ctx, reserveDataForSEOTestLookup(t, s, scope), nil, nil); err != nil {
		t.Fatal(err)
	}
	observations := read(q, 2, false)
	if !observations[0].NoData || observations[0].Mentions != nil || observations[0].AISearchVolume != nil ||
		observations[1].NoData || observations[1].Mentions == nil || *observations[1].Mentions != 0 ||
		observations[1].AISearchVolume == nil || *observations[1].AISearchVolume != 0 {
		t.Fatal("missing coverage and measured zero must stay distinct")
	}
	limited := q
	limited.Limit = 1
	read(limited, 1, true)
	isolated := q
	isolated.SiteID = uuid.New()
	read(isolated, 0, false)
	filtered := q
	filtered.Platform, filtered.LocationCode, filtered.LanguageCode = "google", 2276, "de"
	if got := read(filtered, 1, false); got[0].CapturedAt != observations[1].CapturedAt {
		t.Fatal("market filtering returned another observation")
	}
	filtered.LocationCode = 2840
	read(filtered, 0, false)
	split, err := time.Parse(time.RFC3339Nano, observations[0].CapturedAt)
	if err != nil {
		t.Fatal(err)
	}
	left, right := q, q
	left.To, right.From = split, split
	read(left, 1, false)
	read(right, 1, false)

	for _, edit := range []func(*DataForSEOCitationQuery){
		func(q *DataForSEOCitationQuery) { q.From = q.To },
		func(q *DataForSEOCitationQuery) { q.From = q.To.Add(-91 * 24 * time.Hour) },
		func(q *DataForSEOCitationQuery) { q.Platform = "bing" },
		func(q *DataForSEOCitationQuery) { q.LanguageCode = "DE" },
		func(q *DataForSEOCitationQuery) { q.LocationCode = -1 },
		func(q *DataForSEOCitationQuery) { q.Limit = 101 },
	} {
		bad := q
		edit(&bad)
		if _, err := s.GetDataForSEOCitations(ctx, bad); !errors.Is(err, ErrInvalidDataForSEOCitationQuery) {
			t.Fatalf("invalid query returned %v", err)
		}
	}
}

func TestDataForSEOCitationBounds(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, scope := dataForSEOCitationFixture(t)
	now := time.Now().UTC()
	_, err := s.DB().ExecContext(ctx, `
		INSERT INTO dataforseo_citation_snapshots
		(site_id, tenant_id, revision, request_id, domain, captured_at, platform, location_code, language_code, mentions, ai_search_volume)
		SELECT ?, ?, ?, uuid(), ?, CAST(? AS TIMESTAMPTZ) - i * INTERVAL '1 hour', 'google', 2276, 'de', i, i
		FROM range(1, 102) AS fixture(i)
	`, scope.SiteID, scope.TeamID, scope.Connection.Revision, scope.Domain, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(ctx, "UPDATE dataforseo_citation_snapshots SET captured_at = ? WHERE mentions = 1", now.Add(-100*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	q := DataForSEOCitationQuery{SiteID: scope.SiteID, From: now.Add(-105 * 24 * time.Hour), To: now.Add(-95 * 24 * time.Hour)}
	if result, err := s.GetDataForSEOCitations(ctx, q); err != nil || len(result.Snapshots) != 0 {
		t.Fatalf("expired row visible, err %v", err)
	}
	if err := s.SaveDataForSEOCitation(ctx, reserveDataForSEOTestLookup(t, s, scope), nil, nil); err != nil {
		t.Fatal(err)
	}
	assertTableCount(t, ctx, s, "dataforseo_citation_snapshots", "site_id", scope.SiteID, 100)
	q.From, q.To = now.Add(-6*24*time.Hour), now.Add(time.Hour)
	result, err := s.GetDataForSEOCitations(ctx, q)
	if err != nil || !result.Truncated || len(result.Snapshots) != 30 || !result.Snapshots[0].NoData {
		t.Fatalf("unexpected default page, err %v", err)
	}
	q.Limit = 100
	result, err = s.GetDataForSEOCitations(ctx, q)
	if err != nil || result.Truncated || len(result.Snapshots) != 100 || result.Snapshots[99].Mentions == nil || *result.Snapshots[99].Mentions != 100 {
		t.Fatalf("unexpected retained snapshots, err %v", err)
	}
}

func TestDataForSEOCitationInvalidation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, scope := dataForSEOCitationFixture(t)
	otherTeam, err := s.GetDefaultTenantID(ctx)
	if err != nil || otherTeam == scope.TeamID {
		t.Fatalf("no alternate team, err %v", err)
	}
	seed := func() DataForSEOCitationReservation {
		t.Helper()
		if err := s.SaveDataForSEOCitation(ctx, reserveDataForSEOTestLookup(t, s, scope), nil, nil); err != nil {
			t.Fatal(err)
		}
		return reserveDataForSEOTestLookup(t, s, scope)
	}
	assertExpired := func(pending DataForSEOCitationReservation) {
		t.Helper()
		if err := s.SaveDataForSEOCitation(ctx, pending, nil, nil); err == nil {
			t.Fatal("late lookup recreated cleared history")
		}
		for _, table := range []string{"dataforseo_citation_snapshots", "dataforseo_citation_scopes"} {
			assertTableCount(t, ctx, s, table, "site_id", scope.SiteID, 0)
		}
	}

	pending := seed()
	if _, err := s.ResetSiteStats(ctx, scope.SiteID); err != nil {
		t.Fatal(err)
	}
	assertExpired(pending)

	pending = seed()
	for _, domain := range []string{"renamed.example.com", scope.Domain} {
		if err := s.UpdateSiteDomain(ctx, scope.SiteID, domain); err != nil {
			t.Fatal(err)
		}
	}
	assertExpired(pending)

	pending = seed()
	for _, team := range []uuid.UUID{otherTeam, scope.TeamID} {
		if err := s.UpdateSiteTenant(ctx, scope.SiteID, team); err != nil {
			t.Fatal(err)
		}
	}
	assertExpired(pending)

	for _, next := range []DataForSEOConnection{dataForSEOTestConnection(t, scope.TeamID), {Revision: uuid.New()}} {
		pending = seed()
		if err := s.UpdateDataForSEOConnection(ctx, scope.TeamID, scope.ActorID, scope.Connection, next); err != nil {
			t.Fatal(err)
		}
		assertExpired(pending)
		scope.Connection, err = s.GetDataForSEOConnection(ctx, scope.TeamID, scope.ActorID)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := s.UpdateDataForSEOConnection(ctx, scope.TeamID, scope.ActorID, scope.Connection, dataForSEOTestConnection(t, scope.TeamID)); err != nil {
		t.Fatal(err)
	}
	scope.Connection, err = s.GetDataForSEOConnection(ctx, scope.TeamID, scope.ActorID)
	if err != nil {
		t.Fatal(err)
	}
	pending = seed()
	if err := s.DeleteSite(ctx, scope.SiteID); err != nil {
		t.Fatal(err)
	}
	assertExpired(pending)
}
