//go:build billing

package database

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func TestCloudSetupCohorts(t *testing.T) {
	t.Parallel()
	s := newSharedTestFixtureStore(t)
	ctx := t.Context()
	week := time.Date(2026, time.March, 23, 0, 0, 0, 0, time.UTC)
	now := week.AddDate(0, 0, 14)
	record := func(id uuid.UUID, name string, at time.Time) {
		t.Helper()
		// Distinct keys exercise retries that get past write-time deduplication.
		if err := s.Exec(ctx, `
			INSERT INTO cloud_conversion_events
			VALUES (uuid(), ?, ?, 'free', 'monthly', uuid(), ?, ?)
		`, id, name, at, at); err != nil {
			t.Fatal(err)
		}
	}
	verified := func(at time.Time) uuid.UUID {
		t.Helper()
		id := createTestTenant(t, s, "Workspace")
		record(id, CloudConversionSignupVerified, at)
		return id
	}

	for i := range 5 {
		at := week.Add(time.Duration(i) * 24 * time.Hour)
		id := verified(at)
		record(id, CloudConversionSignupVerified, at.Add(time.Hour))
		record(id, CloudConversionFirstHitReceived, at.Add(7*24*time.Hour-time.Microsecond))
		record(id, CloudConversionFirstHitReceived, at.Add(8*24*time.Hour))

		// A late hit and one before verification must both be excluded.
		late := verified(at)
		record(late, CloudConversionFirstSiteCreated, at)
		record(late, CloudConversionFirstHitReceived, at.Add(7*24*time.Hour))
		early := verified(at)
		record(early, CloudConversionFirstSiteCreated, at.Add(time.Hour))
		record(early, CloudConversionFirstHitReceived, at.Add(-time.Second))

		// A hit without a server verification cannot start a cohort.
		record(createTestTenant(t, s, "Unverified"), CloudConversionFirstHitReceived, at)
		verified(week.AddDate(0, 0, 7))
		verified(week.AddDate(0, 0, -77).Add(-time.Microsecond))
		verified(week.AddDate(0, 0, -77))
	}
	cohorts, err := s.CloudSetupCohorts(ctx, now.In(time.FixedZone("west", -7*3600)))
	if err != nil {
		t.Fatal(err)
	}
	if len(cohorts) != 2 {
		t.Fatalf("expected two mature cohorts, got %+v", cohorts)
	}
	c := cohorts[0]
	if !c.WeekStart.Equal(week) || c.VerifiedWorkspaces != 15 || c.FirstSite7d == nil || *c.FirstSite7d != 10 || c.FirstHit7d == nil || *c.FirstHit7d != 5 {
		t.Fatalf("unexpected setup counts: %+v", c)
	}
	oldest := cohorts[1]
	if !oldest.WeekStart.Equal(week.AddDate(0, 0, -77)) || oldest.VerifiedWorkspaces != 5 || oldest.FirstHit7d == nil || *oldest.FirstHit7d != 0 {
		t.Fatalf("expected oldest mature week with no setup: %+v", oldest)
	}
}

func TestCloudSetupSuppressesSmallCellsAndDifferences(t *testing.T) {
	t.Parallel()
	s := newSharedTestFixtureStore(t)
	ctx := t.Context()
	week := time.Date(2026, time.March, 23, 0, 0, 0, 0, time.UTC)
	for i := range 24 {
		at, site, hit := week, i < 7, i < 1
		switch {
		case i >= 12:
			at, site, hit = week.AddDate(0, 0, -14), i < 18, i < 17
		case i >= 8:
			at = week.AddDate(0, 0, -7)
		}
		id := createTestTenant(t, s, "Workspace")
		if err := s.Exec(ctx, `
			INSERT INTO cloud_conversion_events
			SELECT uuid(), ?, name, 'free', 'monthly', uuid(), ?, ?
			FROM (VALUES ('signup_verified', true), ('first_site_created', ?), ('first_hit_received', ?)) events(name, include)
			WHERE include
		`, id, at, at, site, hit); err != nil {
			t.Fatal(err)
		}
	}
	cohorts, err := s.CloudSetupCohorts(ctx, week.AddDate(0, 0, 14))
	if err != nil {
		t.Fatal(err)
	}
	if len(cohorts) != 2 || cohorts[0].VerifiedWorkspaces != 8 || cohorts[0].FirstSite7d != nil || cohorts[0].FirstHit7d != nil {
		t.Fatalf("expected small cohort omitted and both counts hidden, got %+v", cohorts)
	}
	if c := cohorts[1]; c.VerifiedWorkspaces != 12 || c.FirstSite7d != nil || c.FirstHit7d == nil || *c.FirstHit7d != 5 {
		t.Fatalf("expected site count hidden to protect a small difference, got %+v", c)
	}
}

func TestFirstHitCloudConversionUsesEarliestSiteInBatch(t *testing.T) {
	t.Parallel()
	s := newSharedTestFixtureStore(t)
	ctx := t.Context()
	account, err := s.CreateManagedCloudAccount(ctx, CreateManagedCloudAccountInput{
		Email:          "owner@example.test",
		HashedPassword: "hash",
		TeamName:       "Workspace",
	})
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.CreateSite(ctx, account.UserID, "first.example.test")
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.CreateSite(ctx, account.UserID, "second.example.test")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Truncate(time.Second)
	hits := []*api.Hit{
		{SiteID: first.ID, Timestamp: at.Add(time.Second)},
		{SiteID: second.ID, Timestamp: at.Add(time.Minute)},
		{SiteID: second.ID, Timestamp: at},
	}
	for range 2 {
		if err := s.RecordFirstHitCloudConversions(ctx, hits); err != nil {
			t.Fatal(err)
		}
	}
	events, err := s.ListCloudConversionEvents(ctx, account.TenantID)
	if err != nil || len(events) != 1 || events[0].EventName != CloudConversionFirstHitReceived || !events[0].OccurredAt.Equal(at) {
		t.Fatalf("expected one earliest workspace hit, got %+v, err=%v", events, err)
	}
}
