package qrcodes

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/auth"
	"hitkeep/takeout"
	"hitkeep/testutil/testdb"
)

func TestQRCodeTakeoutPrivateAndShared(t *testing.T) {
	ctx := t.Context()
	store := testdb.Shared(t)
	owner, err := store.CreateUser(ctx, "qr-download@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, owner, "qr-download.test")
	if err != nil {
		t.Fatal(err)
	}
	qr, redirect, err := store.CreateQRCode(ctx, site.ID, owner, api.QRCodeCreateRequest{Name: "=campaign", DestinationURL: "https://example.test/offer"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.CreateQRCode(ctx, site.ID, owner, api.QRCodeCreateRequest{Name: "excluded", DestinationURL: "https://example.test/excluded"}); err != nil {
		t.Fatal(err)
	}
	session := uuid.New()
	const landingSource = "https://landing.example.test/page"
	if err := store.CreateHit(ctx, &api.Hit{SiteID: site.ID, SessionID: session, PageID: uuid.New(), QRCodeID: &qr.ID, Timestamp: time.Now(), Path: "/offer", Referrer: new(landingSource)}); err != nil {
		t.Fatal(err)
	}
	link, token, err := store.CreateQRCodeShareLink(ctx, site.ID, qr.ID, owner)
	if err != nil {
		t.Fatal(err)
	}
	siteLink, siteToken, err := store.CreateShareLink(ctx, site.ID, owner)
	if err != nil {
		t.Fatal(err)
	}
	_, client, err := store.CreateAPIClient(ctx, owner, "QR viewer", "test", auth.InstanceUser, map[uuid.UUID]auth.SiteRole{site.ID: auth.SiteViewer}, nil)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	mux := http.NewServeMux()
	app := newQRTestContext(t, store)
	app.Takeout = takeout.NewTakeoutService(store, dir)
	Register(mux, app)
	for _, tc := range []struct{ referrer, optOut string }{
		{"https://reader@Docs.Example.test:8443/source-detail?campaign=source-query#source-fragment", ""},
		{"about:blank", ""},
		{"https://example.test:80000/invalid", ""},
		{"", ""},
		{"https://example.test/", "DNT"},
		{"https://example.test/", "Sec-GPC"},
	} {
		req := httptest.NewRequest(http.MethodGet, "/q/"+redirect, nil)
		if tc.referrer != "" {
			req.Header.Set("Referer", tc.referrer)
		}
		if tc.optOut != "" {
			req.Header.Set(tc.optOut, "1")
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != qr.DestinationURL+"?hk_qr="+qr.ID.String() {
			t.Fatal("unexpected QR redirect")
		}
	}
	const origin = "https://docs.example.test:8443"
	var opens, sources int
	var source string
	err = store.DB().QueryRowContext(ctx,
		"SELECT count(*), count(referrer), min(referrer) FROM qr_code_opens WHERE site_id = ? AND qr_code_id = ?",
		site.ID, qr.ID).Scan(&opens, &sources, &source)
	if err != nil || opens != 4 || sources != 1 || source != origin {
		t.Fatalf("QR opens = %d, sources = %d, source = %q, err = %v", opens, sources, source, err)
	}

	private := "/api/sites/" + site.ID.String() + "/qr-codes/" + qr.ID.String() + "/takeout"
	sharedSite := "/api/share/" + siteToken + strings.TrimPrefix(private, "/api")
	sharedQR := "/api/qr-share/" + token + "/qr-code/takeout"

	request := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path+"?format=csv.gz", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		if path == private {
			req.Header.Set("X-Api-Key", client)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	// Simultaneous public and private requests must never share a file.
	paths := []string{private, sharedSite, sharedQR}
	responses := make([]chan *httptest.ResponseRecorder, len(paths))
	for i, path := range paths {
		responses[i] = make(chan *httptest.ResponseRecorder, 1)
		go func() { responses[i] <- request(path) }()
	}
	seen := make(map[string]bool)
	for i, path := range paths {
		rec := <-responses[i]
		name := rec.Header().Get("Content-Disposition")
		if rec.Code != 200 || rec.Header().Get("Cache-Control") != "private, no-store" || rec.Header().Get("Content-Encoding") != "" ||
			rec.Header().Get("Content-Type") != "application/gzip" || !strings.HasSuffix(name, `.csv.gz"`) || seen[name] || strings.Contains(name, qr.ID.String()) {
			t.Fatalf("invalid QR download %d (%d)", i, rec.Code)
		}
		seen[name] = true
		reader, err := gzip.NewReader(rec.Body)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		reader.Close()
		csv := string(raw)
		if !strings.Contains(csv, "'=campaign") || !strings.Contains(csv, "/offer") || !strings.Contains(csv, landingSource) {
			t.Fatal("QR export missing protected campaign or hit")
		}
		if strings.Count(csv, "qr_code_open") != 4 || !strings.Contains(csv, origin) {
			t.Fatalf("QR download %d missing opens or source origin", i)
		}
		forbidden := []string{"reader@", "source-detail", "source-query", "source-fragment", "excluded", "token", "created_by", owner.String(), redirect, qr.TokenHint, token, link.TokenHint, siteToken}
		if path != private {
			forbidden = append(forbidden, "qr_code_share_link", "session_id", "site_id", "qr_code_id", site.ID.String(), session.String(), qr.ID.String())
		}
		for _, value := range forbidden {
			if value != "" && strings.Contains(csv, value) {
				t.Fatalf("QR download %d contained private data", i)
			}
		}
	}
	if ok, err := store.RevokeQRCodeShareLink(ctx, site.ID, qr.ID, link.ID); err != nil || !ok {
		t.Fatalf("revoke QR share: %v", err)
	}
	if ok, err := store.RevokeShareLink(ctx, site.ID, siteLink.ID); err != nil || !ok {
		t.Fatalf("revoke site share: %v", err)
	}
	for _, path := range []string{sharedSite, sharedQR} {
		if rec := request(path); rec.Code != 404 || rec.Header().Get("Content-Disposition") != "" {
			t.Fatal("revoked link returned QR data")
		}
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("QR staging files left: %v, %v", files, err)
	}
}
