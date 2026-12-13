package database

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestDataForSEOCitationReservation(t *testing.T) {
	t.Parallel()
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
	scope := DataForSEOCitationScope{TeamID: team, ActorID: owner, SiteID: site.ID, Domain: site.Domain, Connection: conn}
	requestID := uuid.New()
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- s.ReserveDataForSEOCitation(ctx, scope, requestID) }()
	}
	a, b := <-results, <-results
	if a == nil {
		a, b = b, a
	}
	if b != nil || !errors.Is(a, ErrDataForSEODuplicate) {
		t.Fatalf("expected exactly one reservation, got %v and %v", a, b)
	}
	if err := s.UpdateSiteDomain(ctx, site.ID, "other.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckDataForSEOCitation(ctx, scope); !errors.Is(err, ErrDataForSEOStale) {
		t.Fatalf("late result after rename: %v", err)
	}
	if err := s.ReserveDataForSEOCitation(ctx, scope, uuid.New()); !errors.Is(err, ErrDataForSEOStale) {
		t.Fatalf("charged after rename: %v", err)
	}
	other, err := s.CreateTenant(ctx, owner, "Other", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetActiveTenantID(ctx, owner, other.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckDataForSEOCitation(ctx, scope); !errors.Is(err, ErrTenantMembershipRequired) {
		t.Fatalf("late result after team change: %v", err)
	}
}
