package api

import (
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/net/idna"
)

const MaxReportedPathBytes = 2048

// ReportedPath keeps the escaped pathname (including encoded slashes) and
// drops the query and fragment before an error pageview reaches the queue.
func ReportedPath(raw string) string {
	raw, _, _ = strings.Cut(raw, "?")
	raw, _, _ = strings.Cut(raw, "#")
	if !strings.HasPrefix(raw, "/") || len(raw) > MaxReportedPathBytes {
		return ""
	}
	u, err := url.ParseRequestURI(raw)
	if err != nil || strings.HasPrefix(u.Path, "//") || strings.Contains(u.Path, "\\") || strings.IndexFunc(u.Path, unicode.IsControl) >= 0 {
		return ""
	}
	path := u.EscapedPath()
	if len(path) > MaxReportedPathBytes {
		return ""
	}
	return path
}

// ReportedReferrer accepts only absolute HTTP(S) sources. Keep origin-only
// referrers distinct from referring pages and discard all user information.
func ReportedReferrer(raw *string) *string {
	return reportedReferrer(raw, true)
}

// ReportedReferrerOrigin applies the same validation but omits the referring page.
func ReportedReferrerOrigin(raw *string) *string {
	return reportedReferrer(raw, false)
}

func reportedReferrer(raw *string, includePath bool) *string {
	if raw == nil {
		return nil
	}
	u, err := url.Parse(*raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || strings.ContainsAny(u.Host, "\\%") {
		return nil
	}
	path := u.EscapedPath()
	if path != "" && ReportedPath(path) == "" {
		return nil
	}
	host := strings.ToLower(u.Hostname())
	if strings.HasPrefix(u.Host, "[") {
		addr, err := netip.ParseAddr(host)
		if err != nil || !addr.Is6() {
			return nil
		}
		host = "[" + addr.String() + "]"
	} else {
		host, err = idna.Lookup.ToASCII(host)
		if err != nil || strings.Contains(host, "..") || strings.HasPrefix(host, ".") {
			return nil
		}
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return nil
		}
		host += ":" + port
	} else if strings.HasSuffix(u.Host, ":") {
		return nil
	}
	clean := u.Scheme + "://" + host + path
	if len(clean) > MaxReportedPathBytes {
		return nil
	}
	if !includePath {
		clean = strings.TrimSuffix(clean, path)
	}
	return &clean
}

type BrokenLinkSource struct {
	Kind      string `json:"kind"`
	Page      string `json:"page"`
	Hits      int64  `json:"hits"`
	ClassHits int64  `json:"class_hits"`
}

type BrokenLink struct {
	StatusCode   int                `json:"status_code"`
	Path         string             `json:"path"`
	Hits         int64              `json:"hits"`
	Visitors     int64              `json:"visitors"`
	FirstSeen    string             `json:"first_seen"`
	LastSeen     string             `json:"last_seen"`
	PreviousHits *int64             `json:"previous_hits"`
	Delta        *int64             `json:"delta"`
	Percent      *float64           `json:"percent"`
	Sources      []BrokenLinkSource `json:"sources"`
}

type BrokenLinksReport struct {
	Items []BrokenLink `json:"items"`
	Total int          `json:"total"`
}

func ValidHTTPStatus(code int) bool { return code >= 100 && code <= 599 }

type BrokenLinkFilters struct {
	Path        string `json:"path,omitempty" jsonschema:"Exact escaped pathname to show up to five referring pages per source kind."`
	SourceKind  string `json:"source_kind,omitempty" jsonschema:"Filter sources to internal, external, or unknown."`
	StatusClass string `json:"status_class,omitempty" jsonschema:"HTTP status class: all, 4xx, or 5xx."`
	StatusCode  *int   `json:"status_code,omitempty" jsonschema:"Exact HTTP error status code."`
}

func (f BrokenLinkFilters) Valid() bool {
	return (f.Path == "" || ReportedPath(f.Path) == f.Path) &&
		(f.SourceKind == "" || f.SourceKind == "internal" || f.SourceKind == "external" || f.SourceKind == "unknown") &&
		(f.StatusClass == "" || f.StatusClass == "all" || f.StatusClass == "4xx" || f.StatusClass == "5xx") &&
		(f.StatusCode == nil || (*f.StatusCode >= 400 && *f.StatusCode <= 599))
}
