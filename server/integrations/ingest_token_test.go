package integrations

import (
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"uuid"

	googleuuid "github.com/google/uuid"
	"hitkeep/auth"
	"hitkeep/database"
	"hitkeep/oauth"
	"hitkeep/server/aifetch"
	"hitkeep/server/ingest"
)

type ingestProducer struct{ published int }

func (p *ingestProducer) Publish(string, []byte) error { p.published++; return nil }
func (*ingestProducer) Ping() error                    { return nil }

func TestProvisionIngestClient(t *testing.T) {
	h, grant, site := integrationFixture(t)
	grant.Scopes = []string{oauth.ScopeIngestWrite}
	owner := googleuuid.UUID(grant.UserID)
	other, err := h.ctx.Store.CreateSite(t.Context(), owner, "other.example")
	if err != nil {
		t.Fatal(err)
	}
	mint := func(g *auth.OAuthGrant, site uuid.UUID, body string) *httptest.ResponseRecorder {
		req := integrationRequest(h, g, "/api/integrations/sites/"+site.String()+"/ingest-token", site)
		req.Method = http.MethodPost
		req.Body = io.NopCloser(strings.NewReader(body))
		rec := httptest.NewRecorder()
		h.ingestToken(rec, req)
		return rec
	}
	noScope := *grant
	noScope.Scopes = []string{oauth.ScopeSitesRead}
	for _, tc := range []struct {
		name, body string
		grant      *auth.OAuthGrant
		site       uuid.UUID
		want       int
	}{
		{"missing consent", "", grant, uuid.UUID(other.ID), 403},
		{"missing scope", "", &noScope, site, 403},
		{"missing oauth", "", nil, site, 401},
		{"unknown member", `{"instance_role":"owner"}`, grant, site, 400},
		{"invalid type", "[]", grant, site, 400},
		{"overlong name", `{"name":"` + strings.Repeat("a", 121) + `"}`, grant, site, 400},
		{"control in name", `{"name":"one\ntwo"}`, grant, site, 400},
		{"custom name", `{"name":"  Pages  "}`, grant, site, 201},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := mint(tc.grant, tc.site, tc.body)
			if rec.Code != tc.want {
				t.Fatalf("status %d, want %d", rec.Code, tc.want)
			}
			if tc.want == 201 && !strings.Contains(rec.Body.String(), `"name":"Pages"`) {
				t.Fatal("custom name missing")
			}
		})
	}
	rec := mint(grant, site, "")
	var result struct {
		ID     googleuuid.UUID `json:"id"`
		SiteID uuid.UUID       `json:"site_id"`
		Name   string          `json:"name"`
		Token  string          `json:"token"`
	}
	if rec.Code != 201 || rec.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(rec.Body.Bytes(), &result) != nil || result.SiteID != site || result.Name != "Cloudflare Worker (integration.example)" || result.Token == "" {
		t.Fatalf("invalid creation response (status %d)", rec.Code)
	}
	client, err := h.ctx.Store.GetAPIClient(t.Context(), owner, result.ID)
	if err != nil || client == nil || client.InstanceRole != "user" || len(client.SiteRoles) != 1 || client.SiteRoles[0].SiteID != googleuuid.UUID(site) || client.SiteRoles[0].Role != "editor" || client.ExpiresAt != nil {
		t.Fatalf("invalid dashboard grant: %v", err)
	}
	h.ctx.TenantStores = database.NewTenantStoreManager(h.ctx.Store, t.TempDir(), database.WithTenantDataPlane(false))
	t.Cleanup(func() { _ = h.ctx.TenantStores.Close() })
	producer := &ingestProducer{}
	h.ctx.Producer = producer
	mux := http.NewServeMux()
	aifetch.Register(mux, h.ctx)
	ingest.Register(mux, h.ctx)
	Register(mux, h.ctx)
	request := func(method, path, body string, want int) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+result.Token)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: status %d want %d", method, path, w.Code, want)
		}
	}
	ai := "/api/sites/" + site.String() + "/ingest/ai-fetch"
	const bot = `{"path":"/","status_code":200,"user_agent":"GPTBot/1.0"}`
	const hit = `{"url":"https://integration.example/page","timestamp":"2026-04-03T12:30:45Z","visitor_ip":"198.51.100.22","user_agent":"Mozilla/5.0","name":"signup"}`
	request("POST", ai, bot, 202)
	for _, path := range []string{"/api/ingest/server/pageview", "/api/ingest/server/event"} {
		request("POST", path, hit, 202)
		request("POST", path, strings.ReplaceAll(hit, "integration.example", "other.example"), 403)
	}
	if producer.published != 2 {
		t.Fatalf("published %d messages", producer.published)
	}
	request("POST", "/api/sites/"+other.ID.String()+"/ingest/ai-fetch", bot, 403)
	request("GET", "/api/sites/"+site.String()+"/ai-fetch/overview", "", 401)
	request("POST", "/api/integrations/sites/"+site.String()+"/ingest-token", "", 401)
	if ordinary, err := h.ctx.Store.GetAPIClientAuth(t.Context(), result.Token); ordinary != nil || err != nil {
		t.Fatal("usable as ordinary API client")
	}
	roles := map[googleuuid.UUID]auth.SiteRole{googleuuid.UUID(site): auth.SiteEditor}
	if _, err := h.ctx.Store.UpdateAPIClient(t.Context(), owner, result.ID, result.Name, "", auth.InstanceUser, map[googleuuid.UUID]auth.SiteRole{other.ID: auth.SiteEditor}, nil, false); !errors.Is(err, database.ErrIngestClientRoles) {
		t.Fatalf("rebind: %v", err)
	}
	_, rotated, err := h.ctx.Store.RotateAPIClient(t.Context(), owner, result.ID)
	if err != nil {
		t.Fatal(err)
	}
	request("POST", ai, bot, 401)
	result.Token = rotated
	request("POST", ai, bot, 202)
	request("GET", "/api/sites/"+site.String()+"/ai-fetch/overview", "", 401)
	if err := h.ctx.Store.Exec(t.Context(), "UPDATE site_members SET role='editor' WHERE site_id=? AND user_id=?", googleuuid.UUID(site), owner); err != nil {
		t.Fatal(err)
	}
	request("POST", ai, bot, 403)
	request("POST", "/api/ingest/server/pageview", hit, 403)
	if w := mint(grant, site, ""); w.Code != 403 {
		t.Fatalf("demoted actor minted: %d", w.Code)
	}
	if _, err := h.ctx.Store.UpdateAPIClient(t.Context(), owner, result.ID, result.Name, "", auth.InstanceUser, roles, nil, true); err != nil {
		t.Fatal(err)
	}
	request("POST", ai, bot, 401)
}
