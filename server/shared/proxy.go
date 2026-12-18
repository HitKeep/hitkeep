package shared

import (
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"hitkeep/appurl"
	"hitkeep/config"
	"hitkeep/database"
)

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

// ParseAddr accepts bare addresses and numeric endpoints, never scoped addresses.
func ParseAddr(raw string) (netip.Addr, bool) {
	raw = strings.TrimSpace(raw)
	var addr netip.Addr
	var err error
	if strings.HasPrefix(raw, "[") || strings.Count(raw, ":") == 1 {
		var endpoint netip.AddrPort
		endpoint, err = netip.ParseAddrPort(raw)
		addr = endpoint.Addr()
	} else {
		addr, err = netip.ParseAddr(raw)
	}
	if err != nil || addr.Zone() != "" {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

func IsTrustedProxy(ip netip.Addr, proxies []netip.Prefix) bool {
	trusted, _ := config.ProxyTrust(ip, proxies)
	return trusted
}

func ClientIP(r *http.Request, proxies []netip.Prefix) (netip.Addr, bool) {
	peer, ok := ParseAddr(r.RemoteAddr)
	if !ok || !IsTrustedProxy(peer, proxies) {
		return peer, ok
	}
	for _, line := range slices.Backward(r.Header.Values("X-Forwarded-For")) {
		for {
			i := strings.LastIndexByte(line, ',')
			ip, valid := ParseAddr(line[i+1:])
			if !valid {
				// Never walk past a missing or malformed trust boundary.
				return peer, true
			}
			if trusted, wildcard := config.ProxyTrust(ip, proxies); !trusted || wildcard {
				return ip, true
			}
			if i < 0 {
				break
			}
			line = line[:i]
		}
	}
	return peer, true
}

func GetRealIP(r *http.Request, proxies []netip.Prefix) string {
	if addr, ok := ClientIP(r, proxies); ok {
		return addr.String()
	}
	return ""
}

func IsExplicitTrustedProxyRequest(r *http.Request, proxies []netip.Prefix) bool {
	peer, ok := ParseAddr(r.RemoteAddr)
	trusted, wildcard := config.ProxyTrust(peer, proxies)
	return ok && trusted && !wildcard
}

func ValidatedForwardedHost(r *http.Request, proxies []netip.Prefix) (host string, present, valid bool) {
	values := r.Header.Values("X-Forwarded-Host")
	if len(values) == 0 || !IsExplicitTrustedProxyRequest(r, proxies) {
		return "", false, false
	}
	if len(values) != 1 || appurl.AuthorityHostname(values[0]) == "" {
		return "", true, false
	}
	return values[0], true, true
}

// RequestHost returns an empty authority on ambiguous or malformed input.
func RequestHost(r *http.Request, proxies []netip.Prefix) string {
	if host, present, _ := ValidatedForwardedHost(r, proxies); present {
		return host
	}
	if appurl.AuthorityHostname(r.Host) == "" {
		return ""
	}
	return r.Host
}

func TrackingHostname(r *http.Request, proxies []netip.Prefix) string {
	host := RequestHost(r, proxies)
	return database.NormalizeCustomTrackingHostname((&url.URL{Host: host}).Hostname())
}
