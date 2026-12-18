package shared

import (
	"net/http/httptest"
	"net/netip"
	"testing"

	"hitkeep/config"
)

func TestAuditIgnoresCountryHeadersAndPreservesOverrides(t *testing.T) {
	conf, err := config.LoadArgs(nil, []string{"--trusted-proxies=10.0.0.1/32"}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &Context{Config: conf}
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "10.0.0.1:443"
	req.Header.Set("X-Forwarded-For", "8.8.8.8")
	for _, name := range []string{"Cf-Ipcountry", "Fastly-Client-Ip-Country", "Cloudfront-Viewer-Country", "X-Country-Code", "X-Geoip-Country-Code", "X-Geo-Country"} {
		req.Header.Set(name, "DE")
	}
	req.Header.Set("X-Akamai-Edgescape", "country_code=DE")
	got := c.withAuditRequestMetadata(req, AuditEvent{})
	if got.IPAddress != "8.8.8.8" || got.IPCountryCode != "US" {
		t.Fatalf("wrong audit metadata: %+v", got)
	}
	override := AuditEvent{IPAddress: "192.0.2.1", IPCountryCode: "FR"}
	if got := c.withAuditRequestMetadata(req, override); got != override {
		t.Fatalf("lost override: %+v", got)
	}
	if CountryCodeFromAddr(netip.MustParseAddr("10.0.0.1")) != "" {
		t.Fatal("private IP resolved a country")
	}
}

func TestNormalizeCountryCodeRequiresKnownCountry(t *testing.T) {
	tests := map[string]string{
		"de":  "DE",
		"US":  "US",
		"zz":  "",
		"eu":  "",
		"deu": "",
		"1A":  "",
	}

	for input, want := range tests {
		if got := NormalizeCountryCode(input); got != want {
			t.Fatalf("NormalizeCountryCode(%q) = %q, want %q", input, got, want)
		}
	}
}
