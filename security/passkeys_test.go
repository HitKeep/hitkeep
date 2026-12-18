package security_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	webauthnlib "github.com/go-webauthn/webauthn/webauthn"

	"hitkeep/config"
	"hitkeep/security"
	"hitkeep/testutil"
)

func TestAndroidPasskeySignedAssertionTrustBoundary(t *testing.T) {
	fingerprint := strings.TrimSuffix(strings.Repeat("AB:", 32), ":")
	androidOrigin := "android:apk-key-hash:" + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0xab}, 32))
	wrongOrigin := "android:apk-key-hash:" + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0xcd}, 32))
	for _, tc := range []struct {
		name, origin, rpID                                        string
		configured, uv, badChallenge, badSignature, expired, want bool
	}{
		{name: "configured release", origin: androidOrigin, rpID: "example.test", configured: true, uv: true, want: true},
		{name: "default disabled", origin: androidOrigin, rpID: "example.test", uv: true},
		{name: "different certificate", origin: wrongOrigin, rpID: "example.test", configured: true, uv: true},
		{name: "web preserved", origin: "https://example.test", rpID: "example.test", configured: true, uv: true, want: true},
		{name: "other web origin", origin: "https://other.test", rpID: "example.test", configured: true, uv: true},
		{name: "wrong RP", origin: androidOrigin, rpID: "other.test", configured: true, uv: true},
		{name: "missing UV", origin: androidOrigin, rpID: "example.test", configured: true},
		{name: "wrong challenge", origin: androidOrigin, rpID: "example.test", configured: true, uv: true, badChallenge: true},
		{name: "invalid signature", origin: androidOrigin, rpID: "example.test", configured: true, uv: true, badSignature: true},
		{name: "expired challenge", origin: androidOrigin, rpID: "example.test", configured: true, uv: true, expired: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conf := &config.Config{PublicURL: "https://example.test"}
			if tc.configured {
				conf.PasskeyAndroidPackageName = "test.example.release"
				conf.PasskeyAndroidSHA256Fingerprints = fingerprint
			}
			webAuthn, err := security.NewWebAuthn(conf, nil)
			if err != nil {
				t.Fatal(err)
			}
			fixture, err := testutil.NewPasskeyFixture()
			if err != nil {
				t.Fatal(err)
			}
			user := &security.WebAuthnUser{UserID: [16]byte{1}, Name: "user@example.test", Credentials: []webauthnlib.Credential{fixture.Credential()}}
			options, session, err := webAuthn.BeginLogin(user)
			if err != nil {
				t.Fatal(err)
			}
			if options.Response.UserVerification != protocol.VerificationRequired || options.Response.RelyingPartyID != "example.test" {
				t.Fatal("RP/UV requirements changed")
			}
			challenge := options.Response.Challenge
			if tc.badChallenge {
				challenge = protocol.URLEncodedBase64([]byte("different challenge"))
			}
			assertion, err := fixture.AssertionResponse(challenge, tc.origin, tc.rpID, user.WebAuthnID(), 1, tc.uv)
			if err != nil {
				t.Fatal(err)
			}
			if tc.badSignature {
				assertion.AssertionResponse.Signature[0] ^= 0xff
			}
			if tc.expired {
				session.Expires = time.Now().Add(-time.Minute)
			}
			body, err := json.Marshal(assertion)
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest(http.MethodPost, "https://example.test/api/auth/passkey/login/finish", bytes.NewReader(body))
			_, err = webAuthn.FinishLogin(user, *session, r)
			if (err == nil) != tc.want {
				t.Fatalf("signed assertion accepted=%v, want=%v: %v", err == nil, tc.want, err)
			}
		})
	}
}

func TestWebAuthnRejectsInvalidAndroidConfiguration(t *testing.T) {
	conf := &config.Config{PublicURL: "https://example.test", PasskeyAndroidPackageName: "test.example.release", PasskeyAndroidSHA256Fingerprints: "*"}
	if webAuthn, err := security.NewWebAuthn(conf, nil); err == nil || webAuthn != nil {
		t.Fatal("invalid Android trust configuration must not construct WebAuthn")
	}
}

func TestPasskeyOriginFallback(t *testing.T) {
	for _, tc := range []struct {
		public, trust, target string
		proto                 []string
		want                  string
	}{
		{"https://public.example/path", "127.0.0.1/32", "http://local.example", []string{"http"}, "https://public.example"},
		{"ftp://public.example", "", "http://local.example", []string{"https"}, "http://local.example"},
		{"https://a@b", "*", "https://local.example", []string{"http"}, "https://local.example"},
		{"https://a:99999", "127.0.0.1/32,::/0", "http://local.example:80", []string{"HTTPS"}, "https://local.example:80"},
		{"", "127.0.0.1/32,0.0.0.0/0", "http://local.example", []string{"https"}, "http://local.example"},
		{"", "127.0.0.1/32", "https://local.example", []string{"http", "http"}, "https://local.example"},
		{"", "127.0.0.1/32", "http://local.example", []string{"https,http"}, "http://local.example"},
		{"", "127.0.0.1/32", "http://local.example", []string{"ftp"}, "http://local.example"},
	} {
		conf, err := config.LoadArgs(nil, []string{"--trusted-proxies=" + tc.trust}, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		conf.PublicURL = tc.public
		r := httptest.NewRequest(http.MethodGet, tc.target, nil)
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header["X-Forwarded-Proto"] = tc.proto
		wa, err := security.NewWebAuthn(conf, r)
		if err != nil || wa.Config.RPOrigins[0] != tc.want {
			t.Errorf("origin for %+v: %v, %v", tc, wa, err)
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Host = "attacker.example/path"
	if _, err := security.NewWebAuthn(&config.Config{}, r); err == nil {
		t.Fatal("malformed fallback host accepted")
	}
}
