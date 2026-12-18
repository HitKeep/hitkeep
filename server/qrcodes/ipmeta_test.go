package qrcodes

import (
	"net/http/httptest"
	"net/netip"
	"testing"

	"hitkeep/config"
	"hitkeep/ipmeta"
	"hitkeep/server/shared"
)

func TestQROpenRequestContextLooksUpMetadataOnce(t *testing.T) {
	conf, err := config.LoadArgs(nil, []string{"--trusted-proxies=10.0.0.1/32"}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	lookups := 0
	h := &handler{
		ctx: &shared.Context{Config: conf},
		lookupIPMetadata: func(ip netip.Addr) ipmeta.Metadata {
			lookups++
			if got := ip.String(); got != "8.8.8.8" {
				t.Fatalf("expected lookup for 8.8.8.8, got %s", got)
			}
			return ipmeta.Metadata{
				CountryCode: "US",
				Region:      "California",
				City:        "Mountain View",
				Provider:    "Google LLC",
				ASN:         15169,
				ASNOrg:      "Google LLC",
			}
		},
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "10.0.0.1:443"
	req.Header.Set("X-Forwarded-For", "8.8.8.8")
	req.Header.Set("Cf-Ipcountry", "DE")
	req.Header.Set("CF-Connecting-IP", "1.1.1.1")

	userIP, countryCode, metadata := h.qrOpenRequestContext(req)

	if lookups != 1 {
		t.Fatalf("expected one metadata lookup, got %d", lookups)
	}
	if userIP != "8.8.8.8" || countryCode != "US" {
		t.Fatalf("unexpected request context: ip=%q country=%q", userIP, countryCode)
	}
	if metadata.City != "Mountain View" || metadata.ASN != 15169 {
		t.Fatalf("unexpected metadata: %+v", metadata)
	}
}
