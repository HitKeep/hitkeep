package blocking

import (
	"context"
	"encoding/binary"
	"errors"
	"hash/maphash"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/hashicorp/golang-lru/v2/simplelru"

	"hitkeep/api"
)

const defaultSpamRefreshInterval = 24 * time.Hour

type SpamDecision struct {
	Blocked bool
	Reason  string
}

type ipv4Range struct {
	start uint32
	end   uint32
}

type ipv6Range struct {
	startHi uint64
	startLo uint64
	endHi   uint64
	endLo   uint64
}

type spamSnapshot struct {
	data          SpamFeedData
	referrerHosts map[string]struct{}
	v4Ranges      []ipv4Range
	v6Ranges      []ipv6Range
	networkCount  int
}

type SpamFilter struct {
	path       string
	logger     *slog.Logger
	fetch      func(context.Context) (SpamFeedData, error)
	transition chan struct{}

	snap atomic.Pointer[spamSnapshot]

	sweepMu  sync.Mutex
	seed     maphash.Seed
	sweeps   *simplelru.LRU[uint64, *pageSweep]
	landings *simplelru.LRU[[2]uint64, [2]landing]
}

func NewSpamFilter(path string, logger *slog.Logger) *SpamFilter {
	if logger == nil {
		panic("blocking: logger is required")
	}
	filter := &SpamFilter{
		path:       path,
		logger:     logger,
		transition: make(chan struct{}, 1),
		seed:       maphash.MakeSeed(),
	}
	filter.sweeps, _ = simplelru.NewLRU[uint64, *pageSweep](2048, nil)
	filter.landings, _ = simplelru.NewLRU[[2]uint64, [2]landing](8192, nil)
	filter.transition <- struct{}{}
	if embedded, err := LoadEmbeddedSpamFeedData(); err == nil {
		filter.apply(embedded)
	}
	return filter
}

func (f *SpamFilter) acquireTransition(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-f.transition:
		return nil
	}
}

func (f *SpamFilter) RefreshFromDisk() error {
	return f.refreshFromDisk(context.Background())
}

func (f *SpamFilter) refreshFromDisk(ctx context.Context) error {
	if strings.TrimSpace(f.path) == "" {
		return nil
	}
	if err := f.acquireTransition(ctx); err != nil {
		return err
	}
	defer func() { f.transition <- struct{}{} }()
	if err := ctx.Err(); err != nil {
		return err
	}

	data, err := LoadSpamFeedData(f.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	f.apply(data)
	return nil
}

func (f *SpamFilter) StartRefreshLoop(ctx context.Context, autoUpdate bool, interval time.Duration, isLeader func() bool) {
	if !autoUpdate {
		return
	}
	if interval <= 0 {
		interval = defaultSpamRefreshInterval
	}

	go func() {
		if ctx.Err() != nil {
			return
		}
		if isLeader() {
			if err := f.Update(ctx); err != nil && !errors.Is(err, context.Canceled) {
				f.logger.Warn("Failed initial spam filter update", "error", err)
			}
		}

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if isLeader() {
					if err := f.Update(ctx); err != nil && !errors.Is(err, context.Canceled) {
						f.logger.Warn("Failed to refresh spam filter feeds", "error", err)
					}
				} else if err := f.refreshFromDisk(ctx); err != nil && !errors.Is(err, context.Canceled) {
					f.logger.Warn("Failed to reload spam filter cache from disk", "error", err, "path", f.path)
				}
			}
		}
	}()
}

func (f *SpamFilter) Update(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := f.acquireTransition(ctx); err != nil {
		return err
	}
	defer func() { f.transition <- struct{}{} }()
	if err := ctx.Err(); err != nil {
		return err
	}

	fetch := f.fetch
	if fetch == nil {
		fetch = func(ctx context.Context) (SpamFeedData, error) {
			return FetchSpamFeedData(ctx, nil, f.logger)
		}
	}
	data, err := fetch(ctx)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	return f.saveAndApply(ctx, data)
}

func (f *SpamFilter) saveAndApply(ctx context.Context, data SpamFeedData) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	data.Normalize()
	if strings.TrimSpace(f.path) != "" {
		if err := SaveSpamFeedData(f.path, data); err != nil {
			return err
		}
	}
	f.apply(data)
	return nil
}

func (f *SpamFilter) Evaluate(siteDomain, userIP string, referrer *string) SpamDecision {
	snap := f.snap.Load()
	if snap == nil {
		return SpamDecision{}
	}
	if snap.isBlockedIP(userIP) {
		return SpamDecision{Blocked: true, Reason: "spamhaus_drop"}
	}

	referrerHost := normalizeReferrerHost(referrer)
	if referrerHost == "" || isSameSiteHost(referrerHost, siteDomain) {
		return SpamDecision{}
	}

	if _, blocked := snap.referrerHosts[referrerHost]; blocked {
		return SpamDecision{Blocked: true, Reason: "matomo_referrer_spam"}
	}

	return SpamDecision{}
}

const sweepPages = 24

type pageSweep struct {
	paths [sweepPages]uint64
	times [sweepPages]time.Time
	next  int
}

type landing struct {
	path uint64
	at   time.Time
}

// IsPageSweep requires both a rapid run of distinct paths and repeated external
// landings in the current session. Other visitors cannot trigger a drop alone.
func (f *SpamFilter) IsPageSweep(siteDomain string, hit *api.Hit) bool {
	if hit.SessionID == uuid.Nil || hit.Referrer == nil || hit.Path == "" || hit.ASN == nil || hit.City == nil || hit.Browser == nil || hit.DeviceType == nil {
		return false
	}
	if hit.QRCodeID != nil || (hit.PaidClick != nil && *hit.PaidClick) ||
		hit.UTMSource != nil || hit.UTMMedium != nil || hit.UTMCampaign != nil || hit.UTMTerm != nil || hit.UTMContent != nil {
		return false
	}
	host := normalizeReferrerHost(hit.Referrer)
	if host == "" || isSameSiteHost(host, siteDomain) {
		return false
	}
	key := maphash.Comparable(f.seed, struct {
		site                        uuid.UUID
		asn                         int
		city, browser, device, host string
	}{hit.SiteID, *hit.ASN, *hit.City, *hit.Browser, *hit.DeviceType, host})
	path := maphash.String(f.seed, hit.Path)
	visitor := [2]uint64{key, maphash.Comparable(f.seed, hit.SessionID)}

	f.sweepMu.Lock()
	defer f.sweepMu.Unlock()
	// Keep only process-local hashes and timestamps, including suppressed hits.
	prev, _ := f.landings.Get(visitor)
	f.landings.Add(visitor, [2]landing{prev[1], {path, hit.Timestamp}})
	window, ok := f.sweeps.Get(key)
	if !ok {
		window = &pageSweep{}
		f.sweeps.Add(key, window)
	}
	if slices.Contains(window.paths[:], path) {
		*window = pageSweep{}
	}
	window.paths[window.next] = path
	window.times[window.next] = hit.Timestamp
	window.next = (window.next + 1) % sweepPages
	oldest := window.times[window.next]
	return !oldest.IsZero() && hit.Timestamp.Sub(oldest) <= 20*time.Second &&
		!prev[0].at.IsZero() && hit.Timestamp.Sub(prev[0].at) <= 90*time.Second &&
		prev[0].path != prev[1].path && prev[0].path != path && prev[1].path != path
}

func (s *spamSnapshot) isBlockedIP(value string) bool {
	if s == nil || (len(s.v4Ranges) == 0 && len(s.v6Ranges) == 0) {
		return false
	}
	addr := parseIP(value)
	if !addr.IsValid() {
		return false
	}
	if addr.Is4() {
		if len(s.v4Ranges) == 0 {
			return false
		}
		raw := addr.As4()
		v := binary.BigEndian.Uint32(raw[:])
		idx := sort.Search(len(s.v4Ranges), func(i int) bool {
			return s.v4Ranges[i].start > v
		}) - 1
		return idx >= 0 && v <= s.v4Ranges[idx].end
	}
	if len(s.v6Ranges) == 0 {
		return false
	}
	raw := addr.As16()
	hi := binary.BigEndian.Uint64(raw[:8])
	lo := binary.BigEndian.Uint64(raw[8:])
	idx := sort.Search(len(s.v6Ranges), func(i int) bool {
		r := s.v6Ranges[i]
		return r.startHi > hi || (r.startHi == hi && r.startLo > lo)
	}) - 1
	if idx < 0 {
		return false
	}
	r := s.v6Ranges[idx]
	return hi < r.endHi || (hi == r.endHi && lo <= r.endLo)
}

func (f *SpamFilter) RuleCount() int {
	snap := f.snap.Load()
	if snap == nil {
		return 0
	}
	return len(snap.referrerHosts) + snap.networkCount
}

func (f *SpamFilter) LastRefresh() *time.Time {
	snap := f.snap.Load()
	if snap == nil || snap.data.GeneratedAt.IsZero() {
		return nil
	}
	lastRefresh := snap.data.GeneratedAt
	return &lastRefresh
}

func (f *SpamFilter) apply(data SpamFeedData) {
	referrerHosts := make(map[string]struct{}, len(data.ReferrerHostDenylist))
	for _, host := range data.ReferrerHostDenylist {
		referrerHosts[host] = struct{}{}
	}

	var v4 []ipv4Range
	var v6 []ipv6Range
	networkCount := 0
	for _, cidr := range data.NetworkDenylist {
		prefix, err := netip.ParsePrefix(cidr)
		if err != nil {
			f.logger.Warn("Skipping invalid spam network prefix", "cidr", cidr, "error", err)
			continue
		}
		prefix = prefix.Masked()
		addr := prefix.Addr()
		networkCount++
		if addr.Is4() {
			raw := addr.As4()
			start := binary.BigEndian.Uint32(raw[:])
			bits := prefix.Bits()
			var mask uint32
			if bits < 32 {
				mask = (uint32(1) << (32 - bits)) - 1
			}
			v4 = append(v4, ipv4Range{start: start, end: start | mask})
		} else {
			raw := addr.As16()
			startHi := binary.BigEndian.Uint64(raw[:8])
			startLo := binary.BigEndian.Uint64(raw[8:])
			bits := prefix.Bits()
			endHi, endLo := startHi, startLo
			switch {
			case bits == 0:
				endHi, endLo = ^uint64(0), ^uint64(0)
			case bits < 64:
				endHi = startHi | ((uint64(1) << (64 - bits)) - 1)
				endLo = ^uint64(0)
			case bits < 128:
				endLo = startLo | ((uint64(1) << (128 - bits)) - 1)
			}
			v6 = append(v6, ipv6Range{startHi: startHi, startLo: startLo, endHi: endHi, endLo: endLo})
		}
	}

	f.snap.Store(&spamSnapshot{
		data:          data,
		referrerHosts: referrerHosts,
		v4Ranges:      mergeIPv4Ranges(v4),
		v6Ranges:      mergeIPv6Ranges(v6),
		networkCount:  networkCount,
	})
}

func mergeIPv4Ranges(ranges []ipv4Range) []ipv4Range {
	if len(ranges) <= 1 {
		return ranges
	}
	slices.SortFunc(ranges, func(a, b ipv4Range) int {
		if a.start != b.start {
			if a.start < b.start {
				return -1
			}
			return 1
		}
		if a.end < b.end {
			return -1
		}
		if a.end > b.end {
			return 1
		}
		return 0
	})
	merged := ranges[:1]
	for _, r := range ranges[1:] {
		last := &merged[len(merged)-1]
		if r.start <= last.end || (last.end < ^uint32(0) && r.start == last.end+1) {
			if r.end > last.end {
				last.end = r.end
			}
			continue
		}
		merged = append(merged, r)
	}
	return merged
}

func mergeIPv6Ranges(ranges []ipv6Range) []ipv6Range {
	if len(ranges) <= 1 {
		return ranges
	}
	cmp128 := func(aHi, aLo, bHi, bLo uint64) int {
		if aHi < bHi {
			return -1
		}
		if aHi > bHi {
			return 1
		}
		if aLo < bLo {
			return -1
		}
		if aLo > bLo {
			return 1
		}
		return 0
	}
	slices.SortFunc(ranges, func(a, b ipv6Range) int {
		if c := cmp128(a.startHi, a.startLo, b.startHi, b.startLo); c != 0 {
			return c
		}
		return cmp128(a.endHi, a.endLo, b.endHi, b.endLo)
	})
	merged := ranges[:1]
	for _, r := range ranges[1:] {
		last := &merged[len(merged)-1]
		if cmp128(r.startHi, r.startLo, last.endHi, last.endLo) <= 0 {
			if cmp128(r.endHi, r.endLo, last.endHi, last.endLo) > 0 {
				last.endHi, last.endLo = r.endHi, r.endLo
			}
			continue
		}
		merged = append(merged, r)
	}
	return merged
}

func normalizeReferrerHost(referrer *string) string {
	if referrer == nil {
		return ""
	}
	value := strings.TrimSpace(strings.ToLower(*referrer))
	if value == "" {
		return ""
	}

	if rest, ok := strings.CutPrefix(value, "https://"); ok {
		if host, fast := fastExtractURLHost(rest); fast {
			return stripWWW(host)
		}
		if u, err := url.Parse(value); err == nil {
			return stripWWW(strings.ToLower(u.Hostname()))
		}
	} else if rest, ok := strings.CutPrefix(value, "http://"); ok {
		if host, fast := fastExtractURLHost(rest); fast {
			return stripWWW(host)
		}
		if u, err := url.Parse(value); err == nil {
			return stripWWW(strings.ToLower(u.Hostname()))
		}
	}

	return stripWWW(strings.Trim(value, "/"))
}

func fastExtractURLHost(rest string) (string, bool) {
	if end := strings.IndexAny(rest, "/?#"); end >= 0 {
		rest = rest[:end]
	}
	if rest == "" {
		return "", false
	}
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if c <= 0x20 || c == 0x7f || c == '@' || c == ':' || c == '[' || c == '%' || c == '\\' {
			return "", false
		}
	}
	return rest, true
}

func normalizeHostname(value string) string {
	return stripWWW(strings.ToLower(strings.TrimSpace(value)))
}

func stripWWW(value string) string {
	return strings.TrimPrefix(value, "www.")
}

func isSameSiteHost(referrerHost, siteDomain string) bool {
	normalizedSite := normalizeHostname(siteDomain)
	if normalizedSite == "" || referrerHost == "" {
		return false
	}
	return referrerHost == normalizedSite || strings.HasSuffix(referrerHost, "."+normalizedSite)
}
