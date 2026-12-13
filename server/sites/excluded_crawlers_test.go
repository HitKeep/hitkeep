package sites

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/auth"
	"hitkeep/database"
	json "hitkeep/jsonapi"
)

func TestExcludedCrawlersRoute(t *testing.T) {
	h, store, userID := setupTestEnv(t)
	defer store.Close()
	ctx := t.Context()
	h.ctx.Config.JWTSecret = "test-excluded-crawlers"
	h.ctx.Config.PublicURL = "https://hitkeep.example"
	site, err := store.CreateSite(ctx, userID, "crawler.example")
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.CreateUser(ctx, "other@example.com", "hashed")
	if err != nil {
		t.Fatal(err)
	}

	from := time.Now().UTC().Format(time.DateOnly)
	if err := store.RecordExcludedCrawler(ctx, site.ID, "OAI-SearchBot", database.ExcludedPageview); err != nil {
		t.Fatal(err)
	}
	to := time.Now().UTC().Format(time.DateOnly)
	path := "/api/sites/" + site.ID.String() + "/excluded-crawlers"
	valid := path + "?from=" + from + "&to=" + to
	mux := http.NewServeMux()
	Register(mux, h.ctx)
	for _, tc := range []struct {
		name string
		url  string
		user uuid.UUID
		want int
	}{
		{"anonymous", valid, uuid.Nil, http.StatusUnauthorized},
		{"other user", valid, other, http.StatusForbidden},
		{"share link", "/api/share/token/sites/" + site.ID.String() + "/excluded-crawlers", uuid.Nil, http.StatusNotFound},
		{"missing dates", path, userID, http.StatusBadRequest},
		{"invalid date", path + "?from=2025-02-29&to=2025-03-01", userID, http.StatusBadRequest},
		{"extra filter", valid + "&filter=country", userID, http.StatusBadRequest},
		{"duplicate", valid + "&from=" + from, userID, http.StatusBadRequest},
		{"reversed", path + "?from=2026-01-02&to=2026-01-01", userID, http.StatusBadRequest},
		{"91 days", path + "?from=2026-01-01&to=2026-04-01", userID, http.StatusBadRequest},
		{"owner", valid, userID, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, tc.url, nil)
			if tc.user != uuid.Nil {
				token, err := auth.GenerateToken(h.ctx.Config.JWTSecret, h.ctx.Config.PublicURL, tc.user)
				if err != nil {
					t.Fatal(err)
				}
				r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("got %d, want %d: %s", w.Code, tc.want, w.Body)
			}
			if tc.want == http.StatusOK {
				var report database.ExcludedCrawlerReport
				if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil {
					t.Fatal(err)
				}
				if w.Header().Get("Cache-Control") != "private, no-store" || report.From != from || report.To != to ||
					len(report.Rows) != 1 || report.Rows[0].Product != "OAI-SearchBot" || report.Rows[0].Pageviews != 1 {
					t.Fatalf("unexpected crawler report: %s", w.Body)
				}
			}
		})
	}
}
