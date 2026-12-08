package ingest

import (
	"net/netip"
	"sync"
	"testing"
	"time"
	"uuid"

	legacyuuid "github.com/google/uuid"
)

func TestServerSessionLifetime(t *testing.T) {
	// Start before UTC midnight, after local midnight.
	now := time.Date(2026, 12, 9, 0, 1, 0, 0, time.FixedZone("UTC+2", 7200))
	s := serverSessionResolver{now: func() time.Time { return now }}
	site := legacyuuid.UUID(uuid.NewV7())
	addr := netip.MustParseAddr("192.0.2.1")
	first := s.resolve(site, addr, "Agent")
	salt := s.salt
	if first.Version() != 7 {
		t.Fatal("generated session must be UUIDv7")
	}
	for range 2 {
		now = now.Add(29 * time.Minute)
		if s.resolve(site, netip.MustParseAddr("::ffff:192.0.2.1"), "Agent") != first {
			t.Fatal("sliding session expired")
		}
	}
	if s.resolve(site, addr.Next(), "Agent") == first || s.resolve(site, addr, "agent") == first || s.resolve(legacyuuid.UUID(uuid.NewV7()), addr, "Agent") == first {
		t.Fatal("unrelated visitors shared a session")
	}
	now = now.Add(31 * time.Minute)
	next := s.resolve(site, addr, "Agent")
	if next == first || salt != s.salt {
		t.Fatal("inactivity must start a new session within the same salt day")
	}
	now = now.Add(29 * time.Minute)
	if s.resolve(site, addr, "Agent") != next {
		t.Fatal("early midnight rollover")
	}
	now = now.Add(time.Minute)
	if s.resolve(site, addr, "Agent") == next || s.salt == salt || s.recent.Len() != 1 {
		t.Fatal("UTC midnight must replace salt and cached sessions")
	}
	anonymous := s.resolve(site, netip.Addr{}, "")
	if s.resolve(site, netip.Addr{}, "") == anonymous {
		t.Fatal("anonymous events shared a session")
	}
}

func TestServerSessionConcurrentAndBounded(t *testing.T) {
	now := time.Now().UTC().Truncate(24 * time.Hour)
	s := serverSessionResolver{now: func() time.Time { return now }}
	site := legacyuuid.UUID(uuid.NewV7())
	addr := netip.MustParseAddr("2001:db8::1")
	ids := make([]legacyuuid.UUID, 64)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Go(func() { ids[i] = s.resolve(site, addr, "Agent") })
	}
	wg.Wait()
	for _, id := range ids {
		if id != ids[0] {
			t.Fatal("concurrent requests split a session")
		}
	}
	// Only the first visitor is expired when the cache fills.
	now = now.Add(sessionTTL)
	activeAddr := addr.Next()
	active := s.resolve(site, activeAddr, "Agent")
	cursor := activeAddr
	for range visitorSessionMaxTotal - 1 {
		cursor = cursor.Next()
		s.resolve(site, cursor, "Agent")
	}
	if s.recent.Len() != visitorSessionMaxTotal || s.resolve(site, activeAddr, "Agent") != active || s.resolve(site, addr, "Agent") == ids[0] {
		t.Fatal("bounded cache did not retain the active visitor")
	}
	// At capacity, the oldest active visitor also makes room for a new one.
	if s.recent.Len() != visitorSessionMaxTotal {
		t.Fatal("cache exceeded its limit")
	}
}
