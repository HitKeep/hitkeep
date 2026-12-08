package shared

import (
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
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

// ParseForwardedVisitorIP accepts one bare visitor address supplied by an authenticated proxy.
func ParseForwardedVisitorIP(r *http.Request) (netip.Addr, bool) {
	values := r.Header.Values("X-Hitkeep-Visitor-Ip")
	if len(values) != 1 {
		return netip.Addr{}, false
	}
	addr, err := netip.ParseAddr(values[0])
	if err != nil || addr.Zone() != "" {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

// GetRealIP extracts the real client IP using trusted proxy configuration.
func GetRealIP(r *http.Request, trustedProxies []netip.Prefix) string {
	directIP := RemoteIPFromAddr(r.RemoteAddr)
	parsedDirectIP, ok := ParseAddr(directIP)
	if !ok {
		if directIP != "" {
			return directIP
		}
		return r.RemoteAddr
	}

	if !IsTrustedProxy(parsedDirectIP, trustedProxies) {
		return parsedDirectIP.String()
	}

	if ip, ok := firstValidHeaderIP(r.Header, "CF-Connecting-IP"); ok {
		return ip.String()
	}
	if ip, ok := firstValidHeaderIP(r.Header, "Fastly-Client-IP"); ok {
		return ip.String()
	}
	if ip, ok := firstValidHeaderIP(r.Header, "CloudFront-Viewer-Address"); ok {
		return ip.String()
	}

	if ip, ok := firstValidHeaderIP(r.Header, "X-Real-IP"); ok {
		return ip.String()
	}

	if len(trustedProxies) > 0 {
		parts := allHeaderTokens(r.Header.Values("X-Forwarded-For"))
		for _, part := range slices.Backward(parts) {
			parsedIP, ok := ParseAddr(part)
			if !ok {
				continue
			}
			if !isAddrInNetworks(parsedIP, trustedProxies) {
				return parsedIP.String()
			}
		}
	}

	return parsedDirectIP.String()
}

// RemoteIPFromAddr extracts the IP portion of a host:port address.
func RemoteIPFromAddr(addr string) string {
	trimmed := strings.TrimSpace(addr)
	if trimmed == "" {
		return ""
	}
	host, _, err := net.SplitHostPort(trimmed)
	if err != nil {
		if parsed, ok := ParseAddr(trimmed); ok {
			return parsed.String()
		}
		return trimmed
	}
	if parsed, ok := ParseAddr(host); ok {
		return parsed.String()
	}
	return host
}

// ParseAddr parses an IP address value and canonicalizes it with IPv4 unmapping.
func ParseAddr(value string) (netip.Addr, bool) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return netip.Addr{}, false
	}

	if addr, err := netip.ParseAddr(trimmed); err == nil {
		return addr.Unmap(), true
	}

	if host, _, err := net.SplitHostPort(trimmed); err == nil {
		if addr, err := netip.ParseAddr(host); err == nil {
			return addr.Unmap(), true
		}
	}

	return netip.Addr{}, false
}

// IsTrustedProxy reports if an IP belongs to any of the provided networks.
func IsTrustedProxy(ip netip.Addr, trustedProxies []netip.Prefix) bool {
	if len(trustedProxies) == 0 {
		return false
	}
	return isAddrInNetworks(ip, trustedProxies)
}

func firstValidHeaderIP(header http.Header, name string) (netip.Addr, bool) {
	values := header.Values(name)
	for _, value := range slices.Backward(values) {
		for _, token := range reverseTokens(allHeaderTokens([]string{value})) {
			if parsed, ok := ParseAddr(token); ok {
				return parsed, true
			}
		}
	}
	return netip.Addr{}, false
}

func allHeaderTokens(values []string) []string {
	tokens := make([]string, 0, len(values))
	for _, value := range values {
		for token := range strings.SplitSeq(value, ",") {
			token = strings.TrimSpace(token)
			if token != "" {
				tokens = append(tokens, token)
			}
		}
	}
	return tokens
}

func reverseTokens(tokens []string) []string {
	for left, right := 0, len(tokens)-1; left < right; left, right = left+1, right-1 {
		tokens[left], tokens[right] = tokens[right], tokens[left]
	}
	return tokens
}

// isAddrInNetworks checks if an IP belongs to any of the provided networks.
func isAddrInNetworks(ip netip.Addr, networks []netip.Prefix) bool {
	for _, network := range networks {
		if network.Contains(ip.Unmap()) {
			return true
		}
	}
	return false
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
