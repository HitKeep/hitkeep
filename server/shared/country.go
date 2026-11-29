package shared

import (
	"net/http"
	"net/netip"
	"strings"
	"sync"

	"golang.org/x/text/language"

	"hitkeep/ipmeta"
)

type CountryCodeResolver func(netip.Addr) string

func DefaultCountryCodeResolver(ip netip.Addr) string {
	return ipmeta.LookupCountry(ip)
}

func CountryCodeFromRequest(r *http.Request, trustedProxies []netip.Prefix) string {
	return CountryCodeFromRequestWithResolver(r, trustedProxies, DefaultCountryCodeResolver)
}

// CountryCodeFromRequestWithIP avoids re-resolving GetRealIP when the caller
// already extracted the client IP for rate limiting or filtering.
func CountryCodeFromRequestWithIP(r *http.Request, trustedProxies []netip.Prefix, userIP string) string {
	return countryCodeFromRequest(r, trustedProxies, userIP, true, DefaultCountryCodeResolver)
}

func CountryCodeFromRequestWithResolver(r *http.Request, trustedProxies []netip.Prefix, resolver CountryCodeResolver) string {
	return countryCodeFromRequest(r, trustedProxies, "", false, resolver)
}

func countryCodeFromRequest(r *http.Request, trustedProxies []netip.Prefix, userIP string, hasUserIP bool, resolver CountryCodeResolver) string {
	if resolver == nil {
		resolver = DefaultCountryCodeResolver
	}

	if shouldTrustCountryHeaders(r, trustedProxies) {
		if code := validAuditCountryCode(countryCodeFromCDNHeaders(r)); code != "" {
			return code
		}
		if code := validAuditCountryCode(countryCodeFromProxyHeaders(r)); code != "" {
			return code
		}
	}

	if !hasUserIP {
		userIP = GetRealIP(r, trustedProxies)
	}
	parsedIP, ok := ParseAddr(userIP)
	if !ok || isPrivateCountryIP(parsedIP) {
		return ""
	}

	return validAuditCountryCode(resolver(parsedIP))
}

func shouldTrustCountryHeaders(r *http.Request, trustedProxies []netip.Prefix) bool {
	directIP := RemoteIPFromAddr(r.RemoteAddr)
	if directIP == "" {
		return false
	}
	parsedDirectIP, ok := ParseAddr(directIP)
	if !ok {
		return false
	}
	return IsTrustedProxy(parsedDirectIP, trustedProxies)
}

func countryCodeFromCDNHeaders(r *http.Request) string {
	if code := r.Header.Get("Cf-Ipcountry"); code != "" {
		return code
	}
	if code := r.Header.Get("Fastly-Client-Ip-Country"); code != "" {
		return code
	}
	if code := r.Header.Get("Cloudfront-Viewer-Country"); code != "" {
		return code
	}
	if code := r.Header.Get("X-Akamai-Edgescape"); code != "" {
		for part := range strings.SplitSeq(code, ",") {
			part = strings.TrimSpace(part)
			if after, ok := strings.CutPrefix(part, "country_code="); ok {
				return after
			}
		}
	}
	return ""
}

func countryCodeFromProxyHeaders(r *http.Request) string {
	if code := r.Header.Get("X-Country-Code"); code != "" {
		return code
	}
	if code := r.Header.Get("X-Geoip-Country-Code"); code != "" {
		return code
	}
	if code := r.Header.Get("X-Geo-Country"); code != "" {
		return code
	}
	return ""
}

func isPrivateCountryIP(ip netip.Addr) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

func validAuditCountryCode(code string) string {
	return NormalizeCountryCode(code)
}

var (
	validCountryCodesOnce sync.Once
	validCountryCodes     [26][26]string
)

func initValidCountryCodes() {
	var buf [2]byte
	for i := range 26 {
		buf[0] = byte('A' + i)
		for j := range 26 {
			buf[1] = byte('A' + j)
			if region, err := language.ParseRegion(string(buf[:])); err == nil && region.IsCountry() {
				validCountryCodes[i][j] = region.String()
			}
		}
	}
}

func NormalizeCountryCode(code string) string {
	code = strings.TrimSpace(code)
	if len(code) != 2 {
		return ""
	}
	c0, c1 := code[0], code[1]
	if c0 >= 'a' && c0 <= 'z' {
		c0 -= 'a' - 'A'
	}
	if c1 >= 'a' && c1 <= 'z' {
		c1 -= 'a' - 'A'
	}
	if c0 < 'A' || c0 > 'Z' || c1 < 'A' || c1 > 'Z' {
		return ""
	}
	validCountryCodesOnce.Do(initValidCountryCodes)
	return validCountryCodes[c0-'A'][c1-'A']
}
