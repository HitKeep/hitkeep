package user

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/auth"
	"hitkeep/database"
	"hitkeep/dataforseo"
	json "hitkeep/jsonapi"
)

const dataForSEOTestCatalog = `{"status_code":20000,"status_message":"private-marker","cost":0,"tasks_count":1,"tasks_error":0,
	"tasks":[{"status_code":20000,"cost":0,"id":"private-marker","result_count":1,"result":[{"location_code":2276,
	"location_name":"Germany","available_languages":[{"language_code":"de","language_name":"private-marker",
	"responses_count":123,"available_platforms":["google","chat_gpt"]}]}]}]}`

type dataForSEOFixture struct {
	t            *testing.T
	h            *handler
	mux          *http.ServeMux
	actor, team  uuid.UUID
	logs         bytes.Buffer
	response     string
	wantPassword string
	calls        int
	duringCheck  func()
	extraHeaders http.Header
}

func newDataForSEOFixture(t *testing.T) *dataForSEOFixture {
	t.Helper()
	h, store, owner := setupUserSecurityTestEnv(t)
	team, err := store.GetActiveTenantID(t.Context(), owner)
	if err != nil {
		t.Fatal(err)
	}
	f := &dataForSEOFixture{
		t: t, h: h, mux: http.NewServeMux(), actor: owner, team: team,
		response: dataForSEOTestCatalog, extraHeaders: make(http.Header),
	}
	h.ctx.Logger = slog.New(slog.NewTextHandler(&f.logs, nil))
	h.ctx.Config.JWTSecret = strings.Repeat("k", 32)
	h.registerDataForSEO(f.mux, f)
	return f
}

func (f *dataForSEOFixture) RoundTrip(r *http.Request) (*http.Response, error) {
	f.t.Helper()
	f.calls++
	login, password, ok := r.BasicAuth()
	if !ok || login != "test-api-login" || (password != "first-marker" && password != "second-marker") ||
		(f.wantPassword != "" && password != f.wantPassword) ||
		r.Method != "GET" || r.URL.String() != "https://api.dataforseo.com/v3/ai_optimization/llm_mentions/locations_and_languages" ||
		r.Body != nil || len(r.Header) != 2 || r.Header.Get("Accept") != "application/json" {
		f.t.Fatal("expected only a Basic-authenticated free market lookup")
	}
	if hook := f.duringCheck; hook != nil {
		f.duringCheck = nil
		hook()
	}
	if f.response == "" {
		return nil, errors.New("private-marker " + r.Header.Get("Authorization"))
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(f.response))}, nil
}

func (f *dataForSEOFixture) assertRedacted(value string) {
	f.t.Helper()
	for _, marker := range []string{
		"test-api-login", "first-marker", "second-marker", "private-marker", "Basic ",
		base64.StdEncoding.EncodeToString([]byte("test-api-login:first-marker")),
		base64.StdEncoding.EncodeToString([]byte("test-api-login:second-marker")),
	} {
		if strings.Contains(value, marker) {
			f.t.Fatal("sensitive value escaped its boundary")
		}
	}
}

func (f *dataForSEOFixture) request(method, suffix, body string, want int) string {
	f.t.Helper()
	path := "/api/user/teams/" + f.team.String() + "/integrations/dataforseo" + suffix
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header = f.extraHeaders.Clone()
	r.Header.Set("Content-Type", "application/json")
	if f.actor != uuid.Nil {
		cfg := f.h.ctx.Config
		token, err := auth.GenerateToken(cfg.JWTSecret, cfg.PublicURL, f.actor)
		if err != nil {
			f.t.Fatal(err)
		}
		r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	}
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	f.assertRedacted(w.Body.String() + f.logs.String())
	for _, values := range w.Header() {
		f.assertRedacted(strings.Join(values, " "))
	}
	if w.Code != want {
		f.t.Fatalf("%s: got HTTP %d, want %d", method, w.Code, want)
	}
	if want == 200 && w.Header().Get("Cache-Control") != "no-store" {
		f.t.Fatal("expected non-cacheable response")
	}
	return w.Body.String()
}

func (f *dataForSEOFixture) status() dataForSEOStatus {
	f.t.Helper()
	return f.decodeStatus(f.request("GET", "/status", "", 200))
}

func (f *dataForSEOFixture) decodeStatus(body string) dataForSEOStatus {
	f.t.Helper()
	var status dataForSEOStatus
	if json.UnmarshalStrict([]byte(body), &status) != nil || status.TeamID != f.team || status.Revision == uuid.Nil ||
		status.Connected != (status.LastCheckedAt != nil) || !strings.Contains(body, `"last_checked_at":`) {
		f.t.Fatal("invalid connection status")
	}
	return status
}

func dataForSEOBody(revision uuid.UUID, password string) string {
	return `{"login":"test-api-login","password":"` + password + `","revision":"` + revision.String() + `"}`
}

func dataForSEOMarketsBody(revision uuid.UUID) string {
	return `{"revision":"` + revision.String() + `"}`
}

func (f *dataForSEOFixture) stored(status dataForSEOStatus, password string) string {
	f.t.Helper()
	conn, err := f.h.ctx.Store.GetDataForSEOConnection(f.t.Context(), f.team, f.actor)
	if err != nil || conn.Revision != status.Revision {
		f.t.Fatal("unexpected stored revision")
	}
	f.assertRedacted(conn.EncryptedCredentials)
	if password == "" {
		if conn.EncryptedCredentials != "" || conn.LastCheckedAt != nil {
			f.t.Fatal("disconnect retained credentials or check time")
		}
		return ""
	}
	want, err := dataforseo.NewCredentials("test-api-login", password)
	if err != nil {
		f.t.Fatal(err)
	}
	got, err := dataforseo.OpenCredentials(f.h.ctx.Config.JWTSecret, f.team, status.Revision, conn.EncryptedCredentials)
	if err != nil || got != want || conn.LastCheckedAt == nil || !conn.LastCheckedAt.Equal(*status.LastCheckedAt) {
		f.t.Fatal("stored pair or check time did not match the successful save")
	}
	return conn.EncryptedCredentials
}

func TestDataForSEOTeamConnectionLifecycle(t *testing.T) {
	t.Parallel()
	f := newDataForSEOFixture(t)
	start := f.status()
	if !start.Available || start.Connected || f.calls != 0 {
		t.Fatal("expected local, disconnected status")
	}
	first := dataForSEOBody(start.Revision, "first-marker")
	test := f.request("POST", "/test", first, 200)
	var result struct {
		TeamID    uuid.UUID `json:"team_id"`
		Revision  uuid.UUID `json:"revision"`
		CheckedAt time.Time `json:"checked_at"`
	}
	if json.UnmarshalStrict([]byte(test), &result) != nil || result.TeamID != f.team || result.Revision != start.Revision ||
		result.CheckedAt.IsZero() || f.status() != start || f.calls != 1 {
		t.Fatal("testing must not save credentials or change status")
	}
	saved := f.decodeStatus(f.request("PUT", "", first, 200))
	if !saved.Connected || !saved.Available || saved.Revision == start.Revision || f.calls != 2 {
		t.Fatal("save must independently validate and advance the revision")
	}
	original := f.stored(saved, "first-marker")
	second := dataForSEOBody(saved.Revision, "second-marker")
	f.request("PUT", "", first, 409)
	f.request("DELETE", "?revision="+start.Revision.String(), "", 409)
	if f.calls != 2 {
		t.Fatal("stale operations performed lookups")
	}

	for _, tc := range []struct {
		response string
		status   int
		code     string
	}{
		{`{"status_code":20000,"tasks":[{"status_code":40100,"status_message":"private-marker"}]}`, 422, "credentials_rejected"},
		{strings.Replace(dataForSEOTestCatalog, `"status_code":20000,"cost"`, `"status_code":40202,"cost"`, 1), 502, "provider_unavailable"},
		{dataForSEOTestCatalog + strings.Repeat(" ", 512<<10), 502, "provider_unavailable"},
		{"", 502, "provider_unavailable"},
	} {
		f.response = tc.response
		for _, req := range [][2]string{{"POST", "/test"}, {"PUT", ""}} {
			body := f.request(req[0], req[1], second, tc.status)
			if !strings.Contains(body, tc.code) || f.stored(saved, "first-marker") != original {
				t.Fatal("failed check must leave the previous pair intact")
			}
		}
	}
	f.response = dataForSEOTestCatalog
	f.h.ctx.Config.CloudHosted = true
	rotated := f.decodeStatus(f.request("PUT", "", second, 200))
	if !rotated.Connected || rotated.Revision == saved.Revision || f.stored(rotated, "second-marker") == original {
		t.Fatal("expected an encrypted replacement in hosted mode")
	}
	calls := f.calls
	removed := f.decodeStatus(f.request("DELETE", "?revision="+rotated.Revision.String(), "", 200))
	if removed.Connected || removed.Revision == start.Revision || removed.Revision == rotated.Revision || f.status() != removed {
		t.Fatal("expected a fresh disconnected revision")
	}
	f.stored(removed, "")
	f.request("PUT", "", first, 409)
	if f.calls != calls {
		t.Fatal("disconnect, status or stale form contacted provider")
	}
	audit, total, err := f.h.ctx.Store.ListTeamAuditEntries(t.Context(), f.team, "", 10, 0)
	if err != nil || total != 3 {
		t.Fatal("expected one audit per committed change")
	}
	for _, entry := range audit {
		if entry.Action != "dataforseo.connected" && entry.Action != "dataforseo.replaced" && entry.Action != "dataforseo.disconnected" {
			t.Fatal("unexpected audit action")
		}
	}
	raw, err := json.Marshal(audit)
	if err != nil {
		t.Fatal(err)
	}
	f.assertRedacted(string(raw))
}

func TestDataForSEORejectsMalformedInputAndUnavailableKeys(t *testing.T) {
	t.Parallel()
	f := newDataForSEOFixture(t)
	start := f.status()
	body := dataForSEOBody(start.Revision, "first-marker")
	for _, invalid := range []string{
		"{}", body + "{}", body + strings.Repeat(" ", 8<<10),
		strings.Replace(body, "test-api-login", "bad:login", 1),
		strings.Replace(body, "first-marker", "", 1),
		strings.Replace(body, "first-marker", `a\nb`, 1),
		strings.Replace(body, "{", `{"password":"duplicate",`, 1),
		strings.Replace(body, "{", `{"url":"https://example.test",`, 1),
	} {
		f.request("PUT", "", invalid, 400)
	}
	f.request("POST", "/test?extra=1", body, 400)
	f.request("DELETE", "", "", 400)
	f.request("DELETE", "?revision="+start.Revision.String()+"&revision="+start.Revision.String(), "", 400)
	f.request("DELETE", "?revision="+start.Revision.String(), body, 400)
	if f.calls != 0 {
		t.Fatal("invalid input reached provider")
	}
	key := f.h.ctx.Config.JWTSecret
	f.h.ctx.Config.JWTSecret = "too-short"
	if f.status().Available {
		t.Fatal("short key enabled credential storage")
	}
	f.request("POST", "/test", body, 503)
	f.request("PUT", "", body, 503)
	f.request("DELETE", "?revision="+start.Revision.String(), "", 409)
	if current := f.status(); current.Connected || current.Available || current.Revision != start.Revision {
		t.Fatal("disconnect without a saved connection changed state")
	}
	f.h.ctx.Config.JWTSecret = key
	saved := f.decodeStatus(f.request("PUT", "", body, 200))
	before := f.stored(saved, "first-marker")
	f.h.ctx.Config.JWTSecret = strings.Repeat("b", 32)
	if current := f.status(); current.Available || !current.Connected {
		t.Fatal("wrong key must not silently lose or replace the connection")
	}
	replacement := dataForSEOBody(saved.Revision, "second-marker")
	f.request("PUT", "", replacement, 503)
	f.request("POST", "/test", replacement, 503)
	f.request("DELETE", "?revision="+start.Revision.String(), "", 409)
	f.h.ctx.Config.JWTSecret = key
	if f.calls != 1 || f.stored(saved, "first-marker") != before || !f.status().Available {
		t.Fatal("unavailable encryption must block requests and preserve stored pair")
	}
}

func TestDataForSEODisconnectUnreadableConnection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		key       string
		available bool
	}{
		{"no durable key", "too-short", false},
		{"rotated key", strings.Repeat("b", 32), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDataForSEOFixture(t)
			body := dataForSEOBody(f.status().Revision, "first-marker")
			saved := f.decodeStatus(f.request("PUT", "", body, 200))
			f.h.ctx.Config.JWTSecret = tc.key
			current := f.status()
			if current.Available || !current.Connected || current.Revision != saved.Revision {
				t.Fatal("expected an unreadable stored pair")
			}
			replacement := dataForSEOBody(current.Revision, "second-marker")
			f.request("POST", "/test", replacement, 503)
			if body := f.request("POST", "/markets", dataForSEOMarketsBody(current.Revision), 503); !strings.Contains(body, "encryption_unavailable") {
				t.Fatal("unreadable connection must block market access")
			}
			f.request("PUT", "", replacement, 503)
			suffix := "?revision=" + current.Revision.String()
			f.h.ctx.Cluster = bootstrapClusterState(false)
			f.request("DELETE", suffix, "", 503)
			f.h.ctx.Cluster = nil
			f.extraHeaders.Set("Authorization", "Bearer fixture")
			f.request("DELETE", suffix, "", 401)
			f.extraHeaders.Del("Authorization")

			removed := f.decodeStatus(f.request("DELETE", suffix, "", 200))
			if removed.Connected || removed.Available != tc.available || removed.Revision == current.Revision || f.status() != removed {
				t.Fatal("unexpected status after removing unreadable credentials")
			}
			f.stored(removed, "")
			f.request("DELETE", suffix, "", 409)
			f.request("DELETE", "?revision="+removed.Revision.String(), "", 409)
			audit, total, err := f.h.ctx.Store.ListTeamAuditEntries(t.Context(), f.team, "dataforseo.disconnected", 10, 0)
			if err != nil || total != 1 || len(audit) != 1 || audit[0].ActorUserID == nil || *audit[0].ActorUserID != f.actor {
				t.Fatal("expected one audited disconnect by the active manager")
			}
			if f.calls != 1 {
				t.Fatal("only the initial save should reach DataForSEO")
			}
			fresh := dataForSEOBody(removed.Revision, "second-marker")
			if tc.available {
				reconnected := f.decodeStatus(f.request("PUT", "", fresh, 200))
				f.stored(reconnected, "second-marker")
			} else {
				f.request("PUT", "", fresh, 503)
				if f.calls != 1 {
					t.Fatal("save without a durable key reached DataForSEO")
				}
			}
		})
	}
}

func TestDataForSEORequiresHumanManagerThroughoutLookup(t *testing.T) {
	t.Parallel()
	f := newDataForSEOFixture(t)
	s := f.h.ctx.Store
	owner := f.actor
	body := dataForSEOBody(f.status().Revision, "first-marker")
	f.actor = uuid.Nil
	f.request("GET", "/status", "", 401)
	f.request("POST", "/markets", dataForSEOMarketsBody(f.team), 401)
	f.actor = owner
	f.extraHeaders.Set("Authorization", "Bearer fixture")
	f.request("GET", "/status", "", 401)
	f.request("POST", "/markets", dataForSEOMarketsBody(f.team), 401)
	f.extraHeaders.Del("Authorization")
	f.extraHeaders.Set("X-Api-Key", "fixture")
	f.request("PUT", "", body, 401)
	f.request("POST", "/markets", dataForSEOMarketsBody(f.team), 401)
	f.extraHeaders.Del("X-Api-Key")
	f.h.ctx.Cluster = bootstrapClusterState(false)
	f.request("PUT", "", body, 503)
	f.request("POST", "/markets", dataForSEOMarketsBody(f.team), 503)
	f.h.ctx.Cluster = nil
	member, err := s.CreateUser(t.Context(), "member@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	f.actor = member
	for _, tc := range [][3]string{
		{"GET", "/status", ""}, {"POST", "/test", body}, {"PUT", "", body}, {"DELETE", "?revision=" + f.team.String(), ""},
		{"POST", "/markets", dataForSEOMarketsBody(f.team)},
	} {
		if got := f.request(tc[0], tc[1], tc[2], 403); strings.Contains(got, "connected") || strings.Contains(got, "revision") {
			t.Fatal("status leaked to member")
		}
	}
	if f.calls != 0 {
		t.Fatal("denied request performed lookup")
	}
	if err := s.AddTeamMember(t.Context(), f.team, member, database.TenantRoleAdmin, owner); err != nil {
		t.Fatal(err)
	}
	f.duringCheck = func() {
		if _, err := s.UpdateTeamMemberRole(t.Context(), f.team, owner, member, database.TenantRoleMember); err != nil {
			t.Fatal(err)
		}
	}
	f.request("PUT", "", body, 403)
	f.actor = owner
	if f.status().Connected || f.calls != 1 {
		t.Fatal("save survived role loss")
	}
	if err := s.AddTeamMember(t.Context(), f.team, member, database.TenantRoleAdmin, owner); err != nil {
		t.Fatal(err)
	}
	f.actor = member
	saved := f.decodeStatus(f.request("PUT", "", body, 200))
	if !saved.Connected {
		t.Fatal("active admin could not save")
	}
	markets := dataForSEOMarketsBody(saved.Revision)
	f.request("POST", "/markets", markets, 200)
	f.duringCheck = func() {
		if _, err := s.UpdateTeamMemberRole(t.Context(), f.team, owner, member, database.TenantRoleMember); err != nil {
			t.Fatal(err)
		}
	}
	f.request("POST", "/markets", markets, 403)
	f.request("POST", "/markets", markets, 403)
	if f.calls != 4 {
		t.Fatal("revoked admin performed another lookup")
	}
	f.actor = owner
	f.h.ctx.Store = nil
	f.request("GET", "/status", "", 503)
}

func TestDataForSEOIsolationAndLateEdits(t *testing.T) {
	t.Parallel()
	f := newDataForSEOFixture(t)
	s := f.h.ctx.Store
	teamA := f.team
	teamB, err := s.CreateTenant(t.Context(), f.actor, "Another team", "")
	if err != nil {
		t.Fatal(err)
	}
	activate := func(team uuid.UUID) {
		t.Helper()
		if err := s.SetActiveTenantID(t.Context(), f.actor, team); err != nil {
			t.Fatal(err)
		}
		f.team = team
	}
	initial := f.status()
	first := dataForSEOBody(initial.Revision, "first-marker")
	saved := f.decodeStatus(f.request("PUT", "", first, 200))
	second := dataForSEOBody(saved.Revision, "second-marker")
	markets := dataForSEOMarketsBody(saved.Revision)
	lookups := [][3]string{{"POST", "/test", second}, {"PUT", "", second}, {"POST", "/markets", markets}}
	for _, tc := range lookups {
		f.duringCheck = func() { activate(teamB.ID) }
		f.request(tc[0], tc[1], tc[2], 403)
		if other := f.status(); other.Connected || other.Revision == initial.Revision {
			t.Fatal("second team inherited the first team's connection")
		}
		f.request("PUT", "", first, 409)
		f.team = teamA
		f.request("GET", "/status", "", 403)
		f.request("POST", "/markets", markets, 403)
		f.request("DELETE", "?revision="+saved.Revision.String(), "", 403)
		activate(teamA)
		f.stored(saved, "first-marker")
	}
	if f.calls != 4 {
		t.Fatal("unexpected requests across teams")
	}
	for _, tc := range lookups {
		f.duringCheck = func() {
			activate(teamB.ID)
			activate(teamA)
		}
		f.request(tc[0], tc[1], tc[2], 409)
		f.stored(saved, "first-marker")
	}
	// A rejected or unavailable provider must not mask a change of team,
	// even if the user returns to their original team during validation.
	for _, response := range []string{`{"status_code":40100,"status_message":"private-marker"}`, ""} {
		f.response = response
		for _, tc := range lookups {
			f.duringCheck = func() { activate(teamB.ID) }
			f.request(tc[0], tc[1], tc[2], 403)
			activate(teamA)
			f.duringCheck = func() {
				activate(teamB.ID)
				activate(teamA)
			}
			f.request(tc[0], tc[1], tc[2], 409)
			f.stored(saved, "first-marker")
		}
	}
	if _, total, err := s.ListTeamAuditEntries(t.Context(), teamA, "dataforseo.replaced", 10, 0); err != nil || total != 0 {
		t.Fatal("stale lookup recorded a replacement")
	}
	f.response = dataForSEOTestCatalog
	// Commit a disconnect before the pending replacement receives its result.
	f.duringCheck = func() {
		f.request("DELETE", "?revision="+saved.Revision.String(), "", 200)
	}
	f.request("PUT", "", second, 409)
	if f.status().Connected {
		t.Fatal("late replacement restored a disconnected pair")
	}
}

func TestDataForSEOMarketsRequireExplicitRequestAndSavedRevision(t *testing.T) {
	t.Parallel()
	f := newDataForSEOFixture(t)
	start := f.status()
	old := dataForSEOMarketsBody(start.Revision)
	if body := f.request("POST", "/markets", old, 409); !strings.Contains(body, "stale_revision") {
		t.Fatal("missing connection must require a fresh status")
	}
	saved := f.decodeStatus(f.request("PUT", "", dataForSEOBody(start.Revision, "first-marker"), 200))
	before := f.stored(saved, "first-marker")
	body := dataForSEOMarketsBody(saved.Revision)
	f.request("GET", "/markets", "", 405)
	f.request("POST", "/markets", old, 409)
	f.request("POST", "/markets?extra=1", body, 400)
	for _, invalid := range []string{
		"", "{}", dataForSEOMarketsBody(uuid.Nil), `{"revision":"invalid"}`, body + "{}", body + strings.Repeat(" ", 8<<10),
		dataForSEOBody(saved.Revision, "second-marker"),
		strings.Replace(body, "{", `{"login":"",`, 1),
		strings.Replace(body, "{", `{"domain":"example.com",`, 1),
		strings.Replace(body, "{", `{"revision":null,`, 1),
	} {
		f.request("POST", "/markets", invalid, 400)
	}
	if f.calls != 1 {
		t.Fatal("only the save should have used the provider")
	}
	f.wantPassword = "first-marker"
	result := f.request("POST", "/markets", body, 200)
	var got struct {
		TeamID   uuid.UUID           `json:"team_id"`
		Revision uuid.UUID           `json:"revision"`
		Markets  []dataforseo.Market `json:"markets"`
	}
	if json.UnmarshalStrict([]byte(result), &got) != nil || got.TeamID != f.team || got.Revision != saved.Revision ||
		len(got.Markets) != 1 || got.Markets[0].LocationCode != 2276 || got.Markets[0].LocationName != "Germany" ||
		got.Markets[0].LanguageCode != "de" || !slices.Equal(got.Markets[0].Platforms, []string{"google", "chat_gpt"}) || f.calls != 2 {
		t.Fatal("expected one free lookup with only the requested team's supported choices")
	}

	for _, tc := range []struct {
		response string
		status   int
		code     string
	}{
		{`{"status_code":40100,"status_message":"private-marker"}`, 422, "credentials_rejected"},
		{strings.Replace(dataForSEOTestCatalog, "Germany", "<private-marker>", 1), 502, "provider_unavailable"},
		{"", 502, "provider_unavailable"},
	} {
		f.response = tc.response
		failure := f.request("POST", "/markets", body, tc.status)
		if !strings.Contains(failure, tc.code) || strings.Contains(failure, "markets") {
			t.Fatal("unexpected provider error or partial results")
		}
	}
	_, total, err := f.h.ctx.Store.ListTeamAuditEntries(t.Context(), f.team, "", 10, 0)
	if err != nil || total != 1 || f.stored(saved, "first-marker") != before || f.calls != 5 {
		t.Fatal("market lookup changed the saved connection, audit or request count")
	}
}

func TestDataForSEOMarketsDiscardLateResults(t *testing.T) {
	t.Parallel()
	f := newDataForSEOFixture(t)
	saved := f.decodeStatus(f.request("PUT", "", dataForSEOBody(f.status().Revision, "first-marker"), 200))
	body := dataForSEOMarketsBody(saved.Revision)
	f.duringCheck = func() { f.h.ctx.Cluster = bootstrapClusterState(false) }
	f.request("POST", "/markets", body, 503)
	f.h.ctx.Cluster = nil

	f.duringCheck = func() {
		f.request("PUT", "", dataForSEOBody(saved.Revision, "second-marker"), 200)
	}
	if failure := f.request("POST", "/markets", body, 409); !strings.Contains(failure, "stale_revision") || strings.Contains(failure, "Germany") {
		t.Fatal("late lookup survived credential rotation")
	}
	f.request("POST", "/markets", body, 409)
	revision := f.status().Revision
	f.wantPassword = "second-marker"
	f.request("POST", "/markets", dataForSEOMarketsBody(revision), 200)
	f.duringCheck = func() {
		f.request("DELETE", "?revision="+revision.String(), "", 200)
	}
	f.request("POST", "/markets", dataForSEOMarketsBody(revision), 409)
	if f.status().Connected || f.calls != 6 {
		t.Fatal("disconnect or stale revision allowed another lookup")
	}
}
