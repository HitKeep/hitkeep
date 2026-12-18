package shared

import (
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestParseAddr(t *testing.T) {
	for raw, want := range map[string]string{
		"192.0.2.1:0": "192.0.2.1", "[::ffff:192.0.2.1]:65535": "192.0.2.1",
		"2001:db8::1:443": "2001:db8::1:443", "[2001:db8::1]:42": "2001:db8::1",
		"[::1]": "", "[192.0.2.1]:80": "", "192.0.2.1:65536": "", "192.0.2.1:": "",
		"[::1]:http": "", "::ffff:192.0.2.1%zone": "", "[fe80::1%lo0]:80": "",
	} {
		if got, ok := ParseAddr(raw); ok != (want != "") || (ok && got.String() != want) {
			t.Errorf("ParseAddr(%q) = %v, %t, want %q", raw, got, ok, want)
		}
	}
}

func TestClientIPTrustBoundary(t *testing.T) {
	lan := netip.MustParsePrefix("10.0.0.0/8")
	v4 := netip.MustParsePrefix("0.0.0.0/0")
	v6 := netip.MustParsePrefix("::/0")
	for _, tc := range []struct {
		peer, xff, want string
		trust           []netip.Prefix
	}{
		{"invalid", "8.8.8.8", "", []netip.Prefix{v4, v6}},
		{"10.0.0.1", "", "10.0.0.1", []netip.Prefix{lan}},
		{"10.0.0.1", "8.8.8.8, unknown, 10.0.0.2", "10.0.0.1", []netip.Prefix{lan}},
		{"10.0.0.1", "8.8.8.8, ,10.0.0.2", "10.0.0.1", []netip.Prefix{lan}},
		{"10.0.0.1", "8.8.8.8, 1.1.1.1:bad", "10.0.0.1", []netip.Prefix{lan}},
		{"10.0.0.1", "10.0.0.2,10.0.0.3", "10.0.0.1", []netip.Prefix{lan}},
		{"10.0.0.1", "8.8.8.8, 10.0.0.2", "10.0.0.2", []netip.Prefix{lan, v4}},
		{"10.0.0.1", "8.8.8.8, 10.0.0.2", "8.8.8.8", []netip.Prefix{lan, v6}},
		{"10.0.0.1", "8.8.8.8, [::1]:443", "::1", []netip.Prefix{v4, v6}},
		{"[::1]:80", "8.8.8.8, 10.0.0.2", "8.8.8.8", []netip.Prefix{lan, v6}},
		{"[::1]:80", "8.8.8.8", "::1", []netip.Prefix{v4}},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tc.peer
		for _, name := range []string{"CF-Connecting-IP", "Fastly-Client-IP", "CloudFront-Viewer-Address", "X-Real-IP", "X-HitKeep-Visitor-IP"} {
			r.Header.Set(name, "192.0.2.1")
		}
		r.Header.Add("X-Forwarded-For", "10.0.0.5")
		r.Header.Add("X-Forwarded-For", tc.xff)
		if got := GetRealIP(r, tc.trust); got != tc.want {
			t.Errorf("%s via %s got %q, want %q", tc.xff, tc.peer, got, tc.want)
		}
	}
}

func TestRequestHost(t *testing.T) {
	r := httptest.NewRequest("GET", "http://internal/", nil)
	r.RemoteAddr = "127.0.0.1:80"
	trust := []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("::/0")}
	for _, bad := range []string{"", "a,b", "a b", "a:", "a:65536", "a:http", "https://a", "a/path", "a@b", "a#b", "a?b", "[abc]", "::1", "a..b"} {
		r.Header.Set("X-Forwarded-Host", bad)
		if got := RequestHost(r, trust); got != "" {
			t.Errorf("accepted %q as %q", bad, got)
		}
	}
	for _, good := range []string{"track.example.org:8080", "[2001:db8::1]:443", "[::1]", "example.org."} {
		r.Header.Set("X-Forwarded-Host", good)
		if got := RequestHost(r, trust); got != good {
			t.Errorf("rejected %q", good)
		}
	}
	r.Header.Add("X-Forwarded-Host", "another.example.org")
	if RequestHost(r, trust) != "" || RequestHost(r, nil) != r.Host || RequestHost(r, append(trust, netip.MustParsePrefix("0.0.0.0/0"))) != r.Host {
		t.Fatal("incorrect handling of duplicate hosts")
	}
}

func BenchmarkClientIP(b *testing.B) {
	for _, xff := range []string{"", "8.8.8.8", "8.8.8.8, 10.0.0.2, 10.0.0.3"} {
		b.Run("xff="+xff, func(b *testing.B) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = "10.0.0.1:1234"
			trust := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
			if xff != "" {
				r.Header.Set("X-Forwarded-For", xff)
			}
			b.ReportAllocs()
			for b.Loop() {
				ClientIP(r, trust)
			}
		})
	}
}
