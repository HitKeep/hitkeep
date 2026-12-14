package events

import (
	"bytes"
	"encoding/csv"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

func TestExportEventsMatchesSeriesScopeAcrossPages(t *testing.T) {
	store, ctx, userID, siteID, token := setupEventHandlerTestEnv(t)
	other, err := store.CreateSite(t.Context(), userID, "second-events.example.com")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	sessionID := uuid.New()
	width := 1200
	for range 2 {
		if err := store.CreateHit(t.Context(), &api.Hit{SiteID: siteID, SessionID: sessionID, PageID: uuid.New(), Timestamp: now, Path: "/pricing", ViewportWidth: &width}); err != nil {
			t.Fatal(err)
		}
	}
	add := func(site, session uuid.UUID, event, tier string, timestamp time.Time) {
		t.Helper()
		if err := store.CreateEvent(t.Context(), &api.Event{SiteID: site, SessionID: session, Name: event, Timestamp: timestamp, Properties: map[string]any{"tier": tier}}); err != nil {
			t.Fatal(err)
		}
	}
	for range 57 {
		add(siteID, sessionID, "signup", "pro", now)
	}
	add(siteID, uuid.New(), "signup", "pro", now)
	add(siteID, sessionID, "signup", "team", now)
	add(siteID, sessionID, "logout", "pro", now)
	add(siteID, sessionID, "signup", "pro", now.Add(time.Hour))
	add(other.ID, sessionID, "signup", "pro", now)

	mux := http.NewServeMux()
	Register(mux, ctx)
	request := func(method string, id uuid.UUID, query, credential string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/api/sites/"+id.String()+"/events/export?"+query, nil)
		if credential != "" {
			r.Header.Set("Authorization", "Bearer "+credential)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		return rec
	}
	params := "event_name=signup&property_key=tier&property_value=pro&filter=path:/pricing&filter=device:Desktop&from=" + now.Add(-time.Hour).Format(time.RFC3339) + "&to=" + now.Format(time.RFC3339)
	count := request(http.MethodHead, siteID, params, token)
	if count.Code != http.StatusOK || count.Header().Get("X-Total-Count") != "57" || count.Body.Len() != 0 {
		t.Fatalf("count returned status %d, headers %v", count.Code, count.Header())
	}
	rec := request(http.MethodGet, siteID, params+"&dataset=records&format=tsv", token)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") || !strings.HasSuffix(rec.Header().Get("Content-Disposition"), ".tsv") {
		t.Fatalf("download returned status %d, headers %v", rec.Code, rec.Header())
	}
	reader := csv.NewReader(bytes.NewReader(rec.Body.Bytes()))
	reader.Comma = '\t'
	rows, err := reader.ReadAll()
	if err != nil || len(rows) != 58 {
		t.Fatalf("expected header plus 57 matches, got %d rows, err %v", len(rows), err)
	}
	seen := make(map[string]bool)
	for _, row := range rows[1:] {
		if seen[row[0]] || row[1] != siteID.String() || row[2] != sessionID.String() || row[4] != "signup" || !strings.Contains(row[5], "pro") {
			t.Fatalf("duplicate or unrelated record %v", row)
		}
		seen[row[0]] = true
	}
	for _, query := range []string{"", "event_name=x&format=bad", "event_name=x&dataset=bad", "event_name=x&from=bad", "event_name=x&property_key=tier", "event_name=x&filter=unknown:value", "event_name=x&limit=10"} {
		if got := request(http.MethodGet, siteID, query, token).Code; got != http.StatusBadRequest {
			t.Errorf("query %q: got %d, want 400", query, got)
		}
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		if got := request(method, siteID, params, "").Code; got != http.StatusUnauthorized {
			t.Errorf("unauthenticated %s: got %d", method, got)
		}
		if got := request(method, other.ID, params, token).Code; got != http.StatusForbidden {
			t.Errorf("unscoped %s: got %d", method, got)
		}
	}
}
