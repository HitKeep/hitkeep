package database

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/dataforseo"
)

func dataForSEOTestTeam(t *testing.T) (*Store, uuid.UUID, uuid.UUID) {
	t.Helper()
	s := setupTenantStore(t)
	owner, err := s.CreateUser(t.Context(), "owner@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	team, err := s.CreateTenant(t.Context(), owner, "Markets", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetActiveTenantID(t.Context(), owner, team.ID); err != nil {
		t.Fatal(err)
	}
	return s, team.ID, owner
}

func dataForSEOTestConnection(t *testing.T, team uuid.UUID) DataForSEOConnection {
	t.Helper()
	pair, err := dataforseo.NewCredentials("fixture", "test-only")
	if err != nil {
		t.Fatal(err)
	}
	revision := uuid.New()
	sealed, err := pair.Seal(strings.Repeat("a", 32), team, revision)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	return DataForSEOConnection{Revision: revision, EncryptedCredentials: sealed, LastCheckedAt: &now}
}

func TestDataForSEOConcurrentSaveAndTenantPurge(t *testing.T) {
	t.Parallel()
	s, team, owner := dataForSEOTestTeam(t)
	ctx := t.Context()
	initial, err := s.GetDataForSEOConnection(ctx, team, owner)
	if err != nil || initial.Revision == uuid.Nil || initial.LastCheckedAt != nil {
		t.Fatal("expected a disconnected team with an initial revision")
	}

	results := make(chan error, 2)
	for range 2 {
		next := dataForSEOTestConnection(t, team)
		go func() {
			results <- s.UpdateDataForSEOConnection(ctx, team, owner, initial, next)
		}()
	}
	first, second := <-results, <-results
	if first == nil {
		first, second = second, first
	}
	if second != nil || !errors.Is(first, ErrDataForSEOStale) {
		t.Fatal("expected one commit and one stale save")
	}
	assertRows := func(want int) {
		t.Helper()
		var count int
		if err := s.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM dataforseo_connections WHERE tenant_id = ?", team).Scan(&count); err != nil || count != want {
			t.Fatalf("expected %d rows, got %d (err %v)", want, count, err)
		}
	}
	assertRows(1)
	if err := s.ArchiveTenant(ctx, team, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetDataForSEOConnection(ctx, team, owner); !errors.Is(err, ErrTenantMembershipRequired) {
		t.Fatal("archived team credentials accessible")
	}
	if _, err := s.DeleteArchivedTenantMetadata(ctx, team); err != nil {
		t.Fatal(err)
	}
	assertRows(0)
}

func TestDataForSEOAuditFailureRollsBackReplacement(t *testing.T) {
	t.Parallel()
	s, team, owner := dataForSEOTestTeam(t)
	ctx := t.Context()
	initial, err := s.GetDataForSEOConnection(ctx, team, owner)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateDataForSEOConnection(ctx, team, owner, initial, dataForSEOTestConnection(t, team)); err != nil {
		t.Fatal(err)
	}
	current, err := s.GetDataForSEOConnection(ctx, team, owner)
	if err != nil {
		t.Fatal(err)
	}
	// Force the second audit insert for this integration to fail.
	if err := s.Exec(ctx, "CREATE UNIQUE INDEX test_dataforseo_audit ON instance_audit_log (target_id)"); err != nil {
		t.Fatal(err)
	}
	err = s.UpdateDataForSEOConnection(ctx, team, owner, current, dataForSEOTestConnection(t, team))
	if err == nil || !strings.Contains(err.Error(), "could not append audit entry") {
		t.Fatal("expected audit insert failure")
	}
	got, err := s.GetDataForSEOConnection(ctx, team, owner)
	if err != nil || got.Revision != current.Revision || got.EncryptedCredentials != current.EncryptedCredentials ||
		got.LastCheckedAt == nil || !got.LastCheckedAt.Equal(*current.LastCheckedAt) {
		t.Fatal("audit failure changed the connection")
	}
}
