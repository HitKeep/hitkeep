package ingest

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/auth"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
)

func TestNormalizeLanguageParsesRFC9110AndFallsBackToHeader(t *testing.T) {
	strPtr := func(s string) *string { return &s }
	tests := []struct {
		name   string
		raw    *string
		header string
		want   string
	}{
		{name: "weighted accept-language", raw: strPtr("fr;q=0.8, de-DE;q=0.9, en;q=0.7"), want: "de-DE"},
		{name: "default order list", raw: strPtr("de-DE,de;q=0.9,en-US;q=0.8"), want: "de-DE"},
		{name: "underscore tag", raw: strPtr("en_US"), want: "en-US"},
		{name: "header fallback", raw: nil, header: "es-ES,es;q=0.9", want: "es-ES"},
		{name: "wildcard ignored", raw: strPtr("*"), header: "", want: ""},
		{name: "zero q skipped", raw: strPtr("de;q=0, fr-FR;q=0.5"), want: "fr-FR"},
		{name: "sole q=0 stays empty", raw: strPtr("en;q=0"), want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := stringValue(normalizeLanguage(tc.raw, tc.header))
			if got != tc.want {
				t.Fatalf("normalizeLanguage(%v, %q) = %q, want %q", tc.raw, tc.header, got, tc.want)
			}
		})
	}
}

func TestSanitizeReferrerStripsSecretsUserinfoAndUnsafeSchemes(t *testing.T) {
	strPtr := func(s string) *string { return &s }
	tests := []struct {
		name string
		in   *string
		want string
	}{
		{name: "strips query and fragment", in: strPtr("https://news.ycombinator.com/item?id=123#top"), want: "https://news.ycombinator.com/item"},
		{name: "strips userinfo", in: strPtr("https://alice:secret@example.com/path?x=1"), want: "https://example.com/path"},
		{name: "keeps scheme-relative with port", in: strPtr("//example.com:8080/page?secret=1"), want: "//example.com:8080/page"},
		{name: "keeps bare host with port", in: strPtr("example.com:8080/page?secret=1"), want: "example.com:8080/page"},
		{name: "drops javascript scheme", in: strPtr("javascript:alert(1)"), want: ""},
		{name: "drops about blank", in: strPtr("about:blank"), want: ""},
		{name: "keeps bare domain", in: strPtr("  google.com  "), want: "google.com"},
		{name: "nil stays nil", in: nil, want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := stringValue(sanitizeReferrer(tc.in)); got != tc.want {
				t.Fatalf("sanitizeReferrer(%v) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestExtractQueryAttributionDeterministicAndUTF8Safe(t *testing.T) {
	values := url.Values{
		"UTM_Source":   {"mixed"},
		"utm_source":   {"lowercase-wins"},
		"UTM_Campaign": {strings.Repeat("a", maxUTMFieldLen-1) + "é"},
	}
	attr := extractQueryAttribution(values)
	if stringValue(attr.utmSource) != "lowercase-wins" {
		t.Fatalf("utm_source = %q, want lowercase-wins", stringValue(attr.utmSource))
	}
	gotCamp := stringValue(attr.utmCampaign)
	if !utf8.ValidString(gotCamp) || len(gotCamp) > maxUTMFieldLen {
		t.Fatalf("expected valid UTF-8 truncated campaign <= %d bytes, got len=%d valid=%t", maxUTMFieldLen, len(gotCamp), utf8.ValidString(gotCamp))
	}
}

func TestServerIngestNormalizesPathReferrerLanguageAndKeepsStandaloneSession(t *testing.T) {
	producer := &capturingProducer{}
	_, ctx, _, _, token := setupServerIngestTestEnv(t, auth.SiteOwner, func(ctx *shared.Context) {
		ctx.Producer = producer
	})

	mux := http.NewServeMux()
	Register(mux, ctx)

	ts := time.Date(2026, 4, 3, 12, 30, 0, 0, time.UTC)
	pvBody, _ := json.Marshal(map[string]any{
		"url":        "https://example.com/pricing?UTM_Source=google&utm_medium=cpc&token=secret",
		"timestamp":  ts.Format(time.RFC3339),
		"visitor_ip": "198.51.100.44",
		"user_agent": "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1",
		"referrer":   "https://user:pass@www.google.com/search?q=private-query",
		"language":   "fr;q=0.7, de-DE;q=0.9, en;q=0.8",
	})
	pvReq := httptest.NewRequest(http.MethodPost, "/api/ingest/server/pageview", bytes.NewReader(pvBody))
	pvReq.Header.Set("Content-Type", "application/json")
	pvReq.Header.Set("X-API-Key", token)
	pvRec := httptest.NewRecorder()
	mux.ServeHTTP(pvRec, pvReq)
	if pvRec.Code != http.StatusAccepted {
		t.Fatalf("pageview status = %d, body = %s", pvRec.Code, pvRec.Body.String())
	}

	var hit api.Hit
	if err := json.Unmarshal(producer.onlyMessage(t, "hits"), &hit); err != nil {
		t.Fatalf("unmarshal hit: %v", err)
	}
	if hit.Path != "/pricing?UTM_Source=google&utm_medium=cpc&token=secret" || stringValue(hit.DeviceType) != "Mobile" || stringValue(hit.Browser) != "Mobile Safari" {
		t.Fatalf("unexpected server hit classification or path: %+v", hit)
	}
	if stringValue(hit.Referrer) != "https://www.google.com/search" {
		t.Fatalf("referrer = %q, want stripped referrer without userinfo", stringValue(hit.Referrer))
	}
	if stringValue(hit.Language) != "de-DE" {
		t.Fatalf("language = %q, want de-DE", stringValue(hit.Language))
	}
	if stringValue(hit.UTMSource) != "google" || stringValue(hit.UTMMedium) != "cpc" {
		t.Fatalf("unexpected UTMs: source=%q medium=%q", stringValue(hit.UTMSource), stringValue(hit.UTMMedium))
	}
	if hit.PaidClick != nil {
		t.Fatalf("expected server ingest to leave paid_click unmeasured, got %v", *hit.PaidClick)
	}
}

func TestBrowserIngestFallbacksSpeculativeDropAndBodyCap(t *testing.T) {
	producer := &capturingProducer{}
	h, cleanup := setupIngestHandler(t, func(ctx *shared.Context) {
		ctx.Producer = producer
	})
	defer cleanup()

	mux := http.NewServeMux()
	Register(mux, h.ctx)

	body := `{"path":"/guide","session_id":"` + uuid.New().String() + `","page_id":"` + uuid.New().String() + `"}`
	req := httptest.NewRequest(http.MethodPost, "/ingest", strings.NewReader(body))
	req.Header.Set("Origin", "https://example.com")
	req.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) Mobile/15E148")
	req.Header.Set("Sec-Ch-Ua-Mobile", "?0")
	req.Header.Set("Sec-Ch-Ua-Platform", `"macOS"`)
	req.Header.Set("Accept-Language", "en;q=0.6, de-AT;q=0.9")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", rec.Code)
	}
	var hit api.Hit
	if err := json.Unmarshal(producer.onlyMessage(t, "hits"), &hit); err != nil {
		t.Fatalf("unmarshal hit: %v", err)
	}
	if !strings.Contains(stringValue(hit.UserAgent), "iPhone") {
		t.Fatalf("expected fallback HTTP User-Agent stored, got %q", stringValue(hit.UserAgent))
	}
	if stringValue(hit.DeviceType) != "Desktop" {
		t.Fatalf("expected desktop client hint, got %v", hit.DeviceType)
	}
	if stringValue(hit.Language) != "de-AT" {
		t.Fatalf("expected fallback Accept-Language de-AT, got %q", stringValue(hit.Language))
	}

	for _, hdr := range [][2]string{{"X-Purpose", "preview"}, {"X-Moz", "prefetch"}} {
		specReq := httptest.NewRequest(http.MethodPost, "/ingest", strings.NewReader(body))
		specReq.Header.Set("Origin", "https://example.com")
		specReq.Header.Set(hdr[0], hdr[1])
		specRec := httptest.NewRecorder()
		mux.ServeHTTP(specRec, specReq)
		if specRec.Code != http.StatusAccepted {
			t.Fatalf("%s status = %d, want 202", hdr[0], specRec.Code)
		}
	}
	if producer.messageCount("hits") != 1 {
		t.Fatalf("expected speculative requests to be dropped, hits = %d", producer.messageCount("hits"))
	}

	huge := `{"path":"/` + strings.Repeat("a", maxBrowserIngestBodyBytes+1024) + `"}`
	hugeReq := httptest.NewRequest(http.MethodPost, "/ingest", strings.NewReader(huge))
	hugeReq.Header.Set("Origin", "https://example.com")
	hugeRec := httptest.NewRecorder()
	mux.ServeHTTP(hugeRec, hugeReq)
	if hugeRec.Code != http.StatusBadRequest {
		t.Fatalf("oversized status = %d, want 400", hugeRec.Code)
	}
}

func TestErrorPageQueuePrivacy(t *testing.T) {
	producer := &capturingProducer{}
	h, cleanup := setupIngestHandler(t, func(ctx *shared.Context) { ctx.Producer = producer })
	defer cleanup()
	req := newIngestRequest(t, "https://example.com", "192.0.2.7:1200", map[string]any{
		"session_id": uuid.New(), "page_id": uuid.New(), "sc": 410, "path": "/gone%2Fpage?q=secret#private", "referrer": "https://u:secret@WWW.Example.com/from?q=private",
	})
	w := httptest.NewRecorder()
	h.handleIngestLeader(w, req)
	assertPrivateErrorHit(t, w, producer, 410)
	for _, invalid := range []any{0, 99, 600, 404.5, "500"} {
		req = newIngestRequest(t, "https://example.com", "192.0.2.7:1200", map[string]any{"sc": invalid, "path": "/wrong"})
		w = httptest.NewRecorder()
		h.handleIngestLeader(w, req)
		if w.Code != 400 || len(producer.messages) != 1 {
			t.Fatalf("invalid browser status %v accepted: %d", invalid, w.Code)
		}
	}
	req = newIngestRequest(t, "https://example.com", "192.0.2.7:1200", map[string]any{"sc": 410, "path": "//invalid.example"})
	w = httptest.NewRecorder()
	h.handleIngestLeader(w, req)
	if w.Code != 400 || len(producer.messages) != 1 {
		t.Fatalf("ambiguous browser path accepted: %d", w.Code)
	}
}

func TestServerStatusCodeAtQueueBoundary(t *testing.T) {
	producer := &capturingProducer{}
	_, ctx, _, _, token := setupServerIngestTestEnv(t, auth.SiteOwner, func(ctx *shared.Context) { ctx.Producer = producer })
	mux := http.NewServeMux()
	Register(mux, ctx)
	for _, status := range []int{404, 200, 599, 100, 99, 600} {
		producer.messages = nil
		body, err := json.Marshal(map[string]any{"url": "https://example.com/gone%2Fpage?q=secret", "status_code": status, "timestamp": time.Now().UTC().Format(time.RFC3339), "visitor_ip": "198.51.100.44", "user_agent": "ExampleBrowser", "referrer": "https://u:secret@WWW.Example.com/from?q=private"})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/ingest/server/pageview", bytes.NewReader(body))
		req.Header.Set("X-API-Key", token)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		switch {
		case status >= 400 && status <= 599:
			assertPrivateErrorHit(t, w, producer, status)
		case status < 100 || status > 599:
			if w.Code != 400 || len(producer.messages) != 0 {
				t.Fatalf("invalid %d accepted: %d", status, w.Code)
			}
		default:
			var hit api.Hit
			if err := json.Unmarshal(producer.onlyMessage(t, "hits"), &hit); err != nil || hit.StatusCode == nil || *hit.StatusCode != status || hit.Path != "/gone%2Fpage?q=secret" {
				t.Fatalf("explicit non-error status %d: %+v, %v", status, hit, err)
			}
		}
	}
}

func assertPrivateErrorHit(t *testing.T, w *httptest.ResponseRecorder, p *capturingProducer, status int) {
	t.Helper()
	if w.Code != 202 {
		t.Fatalf("ingest status %d: %s", w.Code, w.Body.String())
	}
	raw := p.onlyMessage(t, "hits")
	var hit api.Hit
	if err := json.Unmarshal(raw, &hit); err != nil || hit.StatusCode == nil || *hit.StatusCode != status || hit.Path != "/gone%2Fpage" || stringValue(hit.Referrer) != "https://www.example.com/from" || bytes.Contains(raw, []byte("secret")) || bytes.Contains(raw, []byte("private")) {
		t.Fatalf("queued reported hit = %s, %v", raw, err)
	}
}
