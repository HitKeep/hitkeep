package takeout

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/auth"
	"hitkeep/config"
	"hitkeep/database"
	"hitkeep/server/aifetch"
	"hitkeep/server/events"
	"hitkeep/server/qrcodes"
	"hitkeep/server/shared"
	"hitkeep/server/sites"
)

func TestRegisteredOrdinaryExportAccess(t *testing.T) {
	ctx := t.Context()
	h, store, owner, site := setupTakeoutHandlerTestEnv(t)
	manager := database.NewTenantStoreManager(store, t.TempDir(), database.WithTenantDataPlane(false))
	t.Cleanup(func() { _ = manager.Close() })
	cfg := &config.Config{JWTSecret: "export-fixture", PublicURL: "https://exports.test"}
	app := &shared.Context{Store: store, Takeout: h.service, Config: cfg, TenantStores: manager}
	mux := http.NewServeMux()
	Register(mux, app)
	sites.Register(mux, app)
	events.Register(mux, app)
	aifetch.Register(mux, app)
	qrcodes.Register(mux, app)
	cookie, err := auth.GenerateToken(cfg.JWTSecret, cfg.PublicURL, owner)
	if err != nil {
		t.Fatal(err)
	}
	_, key, err := store.CreateAPIClient(ctx, owner, "Viewer", "test", auth.InstanceUser, map[uuid.UUID]auth.SiteRole{site: auth.SiteViewer}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, share, err := store.CreateShareLink(ctx, site, owner)
	if err != nil {
		t.Fatal(err)
	}
	qr, _, err := store.CreateQRCode(ctx, site, owner, api.QRCodeCreateRequest{Name: "Campaign", DestinationURL: "https://example.test/offer"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"selected", "excluded"} {
		if err := store.CreateAIFetch(ctx, &api.AIFetch{SiteID: site, Timestamp: time.Now(), AssistantName: name, AssistantFamily: "bot", Path: "/" + name, ResourceType: "html", StatusCode: 200}); err != nil {
			t.Fatal(err)
		}
		if err := store.CreateEvent(ctx, &api.Event{SiteID: site, Timestamp: time.Now(), SessionID: uuid.New(), Name: "assistant.chat_started", Properties: map[string]any{"provider": name, "model": "=formula"}}); err != nil {
			t.Fatal(err)
		}
	}
	for i, path := range []string{"/first", "/second"} {
		if err := store.CreateHit(ctx, &api.Hit{SiteID: site, SessionID: uuid.New(), PageID: uuid.New(), Timestamp: time.Now().Add(time.Duration(i-3) * time.Minute), Path: path}); err != nil {
			t.Fatal(err)
		}
	}
	base := "/api/sites/" + site.String()
	for _, path := range []string{
		"/api/user/takeout?", base + "/takeout?", base + "/hits/export?sort=path&order=asc&",
		base + "/ai-fetch/export?assistant_name=selected&", base + "/ai-chatbots/export?scope_key=provider&scope_value=selected&",
		base + "/qr-codes/" + qr.ID.String() + "/takeout?",
	} {
		t.Run(path, func(t *testing.T) {
			for _, query := range []string{"format=xml", "format=json&format=csv", "from=bad", "to=bad"} {
				req := httptest.NewRequest(http.MethodGet, path+query, nil)
				req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: cookie})
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, req)
				if w.Code != http.StatusBadRequest || w.Header().Get("Content-Disposition") != "" {
					t.Fatalf("invalid query %s received status %d", query, w.Code)
				}
			}
			for _, credential := range []string{"session", "client", "oauth", "share"} {
				req := httptest.NewRequest(http.MethodGet, path+"format=csv.gz", nil)
				req.Header.Set("Accept-Encoding", "gzip")
				expected := http.StatusOK
				switch credential {
				case "session":
					req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: cookie})
				case "client":
					req.Header.Set("X-Api-Key", key)
					if strings.HasPrefix(path, "/api/user/") {
						expected = http.StatusUnauthorized
					}
				case "oauth":
					req.Header.Set("Authorization", "Bearer hk_oauth_at_fixture")
					req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: cookie})
					expected = http.StatusUnauthorized
				case "share":
					req.Header.Set("Authorization", "Bearer "+share)
					expected = http.StatusUnauthorized
				}
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, req)
				if w.Code != expected {
					t.Fatalf("%s status %d, want %d", credential, w.Code, expected)
				}
				if expected != http.StatusOK {
					if w.Header().Get("Content-Disposition") != "" {
						t.Fatal("attachment on access denial")
					}
					continue
				}
				if w.Header().Get("Content-Encoding") != "" || w.Header().Get("Content-Type") != "application/gzip" || w.Header().Get("Cache-Control") != "private, no-store" {
					t.Fatal("expected an uncached gzip attachment")
				}
				reader, err := gzip.NewReader(w.Body)
				if err != nil {
					t.Fatal(err)
				}
				raw, err := io.ReadAll(reader)
				reader.Close()
				if err != nil || len(raw) == 0 {
					t.Fatalf("empty or invalid gzip download: %v", err)
				}
				if strings.Contains(path, "/hits/export") {
					a, b := strings.Index(string(raw), "/first"), strings.Index(string(raw), "/second")
					if a < 0 || b <= a {
						t.Fatal("download did not honor ascending path order")
					}
				}
				if strings.Contains(path, "/ai-") && (!strings.Contains(string(raw), "selected") || strings.Contains(string(raw), "excluded")) {
					t.Fatal("AI filters changed during export")
				}
				if strings.Contains(path, "/ai-chatbots/") && !strings.Contains(string(raw), "'=formula") {
					t.Fatal("unprotected model label")
				}
			}
		})
	}
}
