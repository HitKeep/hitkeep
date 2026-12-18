package shared

import (
	"net/http"
	"sync"
	"time"

	"github.com/hashicorp/golang-lru/v2/simplelru"
	"golang.org/x/time/rate"
)

const (
	rateLimiterCacheSize = 10000
	rateLimiterShards    = 32
	rateLimiterShardCap  = (rateLimiterCacheSize + rateLimiterShards - 1) / rateLimiterShards
	rateLimiterEntryTTL  = 3 * time.Minute
)

// IPRateLimiter manages rate limiters for individual IPs across sharded
// bounded LRUs to avoid global lock contention under concurrent ingest.
type IPRateLimiter struct {
	shards   [rateLimiterShards]limiterShard
	rate     rate.Limit
	burst    int
	stop     chan struct{}
	stopOnce sync.Once
}

type limiterShard struct {
	mu      sync.Mutex
	entries *simplelru.LRU[string, limiterEntry]
}

type limiterEntry struct {
	limiter *rate.Limiter
	expires time.Time
}

// NewIPRateLimiter creates a limiter backed by sharded bounded expiring LRUs.
// r: requests per second
// b: burst size (allow short spikes of this many requests)
func NewIPRateLimiter(r rate.Limit, b int) *IPRateLimiter {
	rl := &IPRateLimiter{
		rate:  r,
		burst: b,
		stop:  make(chan struct{}),
	}
	for i := range rl.shards {
		rl.shards[i].entries, _ = simplelru.NewLRU[string, limiterEntry](rateLimiterShardCap, nil)
	}
	go rl.expireEntries()
	return rl
}

func rateLimiterShardIndex(key string) uint32 {
	const (
		offset32 = 2166136261
		prime32  = 16777619
	)
	var h uint32 = offset32
	for i := range len(key) {
		h ^= uint32(key[i])
		h *= prime32
	}
	return h & (rateLimiterShards - 1)
}

// GetLimiter returns the rate limiter for the provided IP.
func (i *IPRateLimiter) GetLimiter(ip string) *rate.Limiter {
	shard := &i.shards[rateLimiterShardIndex(ip)]
	shard.mu.Lock()
	defer shard.mu.Unlock()
	now := time.Now()
	if entry, ok := shard.entries.Get(ip); ok && now.Before(entry.expires) {
		return entry.limiter
	}

	limiter := rate.NewLimiter(i.rate, i.burst)
	shard.entries.Add(ip, limiterEntry{limiter: limiter, expires: now.Add(rateLimiterEntryTTL)})
	return limiter
}

func (i *IPRateLimiter) Len() int {
	if i == nil {
		return 0
	}
	total := 0
	for j := range i.shards {
		shard := &i.shards[j]
		shard.mu.Lock()
		if shard.entries != nil {
			total += shard.entries.Len()
		}
		shard.mu.Unlock()
	}
	return total
}

// Sweep idle IPs even when the server receives no further traffic.
func (i *IPRateLimiter) expireEntries() {
	ticker := time.NewTicker(rateLimiterEntryTTL / 100)
	defer ticker.Stop()
	for {
		select {
		case now := <-ticker.C:
			for n := range i.shards {
				shard := &i.shards[n]
				shard.mu.Lock()
				for _, ip := range shard.entries.Keys() {
					entry, _ := shard.entries.Peek(ip)
					if !now.Before(entry.expires) {
						shard.entries.Remove(ip)
					}
				}
				shard.mu.Unlock()
			}
		case <-i.stop:
			return
		}
	}
}

func (i *IPRateLimiter) Stop() {
	if i != nil && i.stop != nil {
		i.stopOnce.Do(func() { close(i.stop) })
	}
}

// WithRateLimit wraps a handler with IP-based rate limiting.
func (c *Context) WithRateLimit(limiter *IPRateLimiter, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ip := GetRealIP(r, c.Config.GetTrustedProxyNetworks())
		l := limiter.GetLimiter(ip)
		if !l.Allow() {
			http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
			return
		}
		next(w, r)
	}
}
