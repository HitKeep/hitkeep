package ingest

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"net/netip"
	"sync"
	"time"
	stduuid "uuid"

	"github.com/google/uuid"
	"github.com/hashicorp/golang-lru/v2/simplelru"
)

const sessionTTL = 30 * time.Minute

// Server traffic has a separate budget so it cannot evict browser sessions.
type serverSessionResolver struct {
	mu     sync.Mutex
	now    func() time.Time
	day    time.Time
	salt   [32]byte
	recent *simplelru.LRU[[sha256.Size]byte, visitorSession]
}

func (s *serverSessionResolver) resolve(siteID uuid.UUID, addr netip.Addr, ua string) uuid.UUID {
	if !addr.IsValid() || ua == "" {
		// Anonymous events have no visitor context to group by.
		return uuid.UUID(stduuid.NewV7())
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.now == nil {
		s.now = time.Now
	}
	now := s.now().UTC()
	if day := now.Truncate(24 * time.Hour); day != s.day || s.recent == nil {
		s.day = day
		_, _ = rand.Read(s.salt[:])
		s.recent, _ = simplelru.NewLRU[[sha256.Size]byte, visitorSession](visitorSessionMaxTotal, nil)
	}

	mac := hmac.New(sha256.New, s.salt[:])
	_, _ = mac.Write(siteID[:])
	_, _ = mac.Write([]byte("\x00" + addr.WithZone("").Unmap().String() + "\x00" + ua))
	var key [sha256.Size]byte
	mac.Sum(key[:0])

	session, found := s.recent.Get(key)
	if !found || now.Sub(session.lastSeen) >= sessionTTL {
		session.id = uuid.UUID(stduuid.NewV7())
	}
	session.lastSeen = now
	// At capacity Add evicts the least recently seen entry, including expired entries first.
	s.recent.Add(key, session)
	return session.id
}
