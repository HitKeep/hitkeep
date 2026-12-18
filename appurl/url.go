package appurl

import (
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Path joins the configured public URL with an app-owned absolute path.
func Path(publicURL, appPath string) string {
	reference, err := url.Parse("/" + strings.TrimLeft(strings.TrimSpace(appPath), "/"))
	if err != nil {
		return ""
	}
	if strings.TrimSpace(publicURL) == "" {
		return reference.String()
	}
	base, err := url.Parse(strings.TrimSpace(publicURL))
	if err != nil {
		return ""
	}
	decoded, escaped, ok := Prefix(base.EscapedPath())
	if !ok {
		return ""
	}
	base.Path = decoded + reference.Path
	base.RawPath = escaped + reference.EscapedPath()
	base.RawQuery = reference.RawQuery
	base.ForceQuery = reference.ForceQuery
	base.Fragment = reference.Fragment
	base.RawFragment = reference.RawFragment
	return base.String()
}

var hostLabel = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

// AuthorityHostname accepts a DNS name, IPv4 or bracketed IPv6 with an optional numeric port.
func AuthorityHostname(raw string) string {
	u := url.URL{Host: raw}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return ""
		}
		raw = strings.TrimSuffix(raw, ":"+port)
	}
	if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
		host := raw[1 : len(raw)-1]
		if addr, err := netip.ParseAddr(host); err == nil && addr.Is6() && addr.Zone() == "" {
			return host
		}
		return ""
	}
	name := strings.TrimSuffix(raw, ".")
	if len(name) > 253 {
		return ""
	}
	for label := range strings.SplitSeq(name, ".") {
		if !hostLabel.MatchString(label) {
			return ""
		}
	}
	return raw
}
