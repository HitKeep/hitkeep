package api

import (
	"strings"
	"testing"
)

func TestReportedPathsAndReferrers(t *testing.T) {
	for raw, want := range map[string]string{"/a%2Fb?key=private#frag": "/a%2Fb", "/a b": "/a%20b", "/": "/", "//host/path": "", "https://host/path": "", "/bad%xx": "", "/%2Fhost": "", "/%5Csecret": "", "/%0aheader": "", "mailto:a": "", "/a#q?x": "/a", "/" + strings.Repeat("a", 2048): ""} {
		if got := ReportedPath(raw); got != want {
			t.Errorf("ReportedPath(%q) = %q, want %q", raw, got, want)
		}
	}
	for raw, want := range map[string]string{"https://User:private@WWW.Example.com/a%2Fb?q=secret#frag": "https://www.example.com/a%2Fb", "https://example.com": "https://example.com", "/relative": "", "//example.com/path": "", "mailto:user@example.com": "", "https://example.com/%5cfoo": "", "https://[bad]/": "", "https://example.com:80000/": "", "https://münchen.example/": "https://xn--mnchen-3ya.example/"} {
		got := ReportedReferrer(&raw)
		if got == nil && want != "" || got != nil && *got != want {
			t.Errorf("ReportedReferrer(%q) = %v", raw, got)
		}
	}
}
