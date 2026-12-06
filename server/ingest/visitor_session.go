package ingest

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/hashicorp/golang-lru/v2/simplelru"
)

const (
	visitorSessionShards   = 32
	visitorSessionMaxTotal = 100_000
	visitorSessionShardCap = (visitorSessionMaxTotal + visitorSessionShards - 1) / visitorSessionShards
)

type visitorSession struct {
	id       uuid.UUID
	lastSeen time.Time
}

type visitorSessionShard struct {
	mu     sync.Mutex
	recent *simplelru.LRU[[sha256.Size]byte, visitorSession]
}

type visitorDayState struct {
	day    time.Time
	salts  sync.Map // map[uuid.UUID][32]byte
	shards [visitorSessionShards]visitorSessionShard
}

func newVisitorDayState(day time.Time) *visitorDayState {
	state := &visitorDayState{day: day}
	for i := range state.shards {
		state.shards[i].recent, _ = simplelru.NewLRU[[sha256.Size]byte, visitorSession](visitorSessionShardCap, nil)
	}
	return state
}

func (s *visitorDayState) saltForSite(site uuid.UUID) [32]byte {
	if existing, ok := s.salts.Load(site); ok {
		return existing.([32]byte)
	}
	var salt [32]byte
	_, _ = rand.Read(salt[:])
	actual, _ := s.salts.LoadOrStore(site, salt)
	return actual.([32]byte)
}

// Only salted digests and ephemeral session IDs survive the request.
type visitorSessions struct {
	rolloverMu sync.Mutex
	current    atomic.Pointer[visitorDayState]
}

func (v *visitorSessions) stateForDay(day time.Time) (*visitorDayState, bool) {
	if state := v.current.Load(); state != nil {
		if state.day.Equal(day) {
			return state, true
		}
		if day.Before(state.day) {
			return nil, false
		}
	}

	v.rolloverMu.Lock()
	defer v.rolloverMu.Unlock()
	if state := v.current.Load(); state != nil {
		if state.day.Equal(day) {
			return state, true
		}
		if day.Before(state.day) {
			return nil, false
		}
	}
	next := newVisitorDayState(day)
	v.current.Store(next)
	return next, true
}

func (v *visitorSessions) resolve(site uuid.UUID, ip, ua string, fallback uuid.UUID, now time.Time) uuid.UUID {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return fallback
	}
	return v.resolveAddr(site, addr, ua, fallback, now)
}

func (v *visitorSessions) resolveAddr(site uuid.UUID, addr netip.Addr, ua string, fallback uuid.UUID, now time.Time) uuid.UUID {
	ua = strings.ToLower(strings.TrimSpace(ua))
	if !addr.IsValid() || ua == "" {
		return fallback
	}

	day := now.UTC().Truncate(24 * time.Hour)
	state, ok := v.stateForDay(day)
	if !ok {
		// A request from yesterday may have waited across UTC midnight.
		return uuid.New()
	}

	salt := state.saltForSite(site)
	addr = addr.Unmap()
	var addrBuf [16]byte
	var addrSlice []byte
	if addr.Is4() {
		a4 := addr.As4()
		copy(addrBuf[:4], a4[:])
		addrSlice = addrBuf[:4]
	} else {
		addrBuf = addr.As16()
		addrSlice = addrBuf[:]
	}

	var sep [1]byte
	sep[0] = '|'
	mac := hmac.New(sha256.New, salt[:])
	_, _ = mac.Write(site[:])
	_, _ = mac.Write(sep[:])
	_, _ = mac.Write(addrSlice)
	_, _ = mac.Write(sep[:])
	_, _ = mac.Write([]byte(ua))
	var key [sha256.Size]byte
	mac.Sum(key[:0])

	shard := &state.shards[key[0]%visitorSessionShards]
	shard.mu.Lock()
	session, found := shard.recent.Get(key)
	if !found || now.Sub(session.lastSeen) >= 30*time.Minute {
		session.id = uuid.New()
	}
	if now.After(session.lastSeen) {
		session.lastSeen = now
	}
	shard.recent.Add(key, session)
	shard.mu.Unlock()
	return session.id
}
