package events

import (
	"bytes"
	"context"
	"encoding/csv"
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
	"hitkeep/exportfmt"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
	"hitkeep/testutil/testdb"
)

func setupEventHandlerTestEnv(t *testing.T) (*database.Store, *shared.Context, uuid.UUID, uuid.UUID, string) {
	t.Helper()

	store := testdb.Shared(t)
	t.Cleanup(func() { _ = store.Close() })

	userID, err := store.CreateUser(context.Background(), "events@example.com", "hashed")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	site, err := store.CreateSite(context.Background(), userID, "events.example.com")
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	_, token, err := store.CreateAPIClient(context.Background(), userID, "Events", "test", auth.InstanceUser, map[uuid.UUID]auth.SiteRole{
		site.ID: auth.SiteOwner,
	}, nil)
	if err != nil {
		t.Fatalf("CreateAPIClient: %v", err)
	}
	tenantStores := database.NewTenantStoreManager(store, t.TempDir(), database.WithTenantDataPlane(false))
	t.Cleanup(func() { _ = tenantStores.Close() })

	ctx := &shared.Context{
		Store:        store,
		TenantStores: tenantStores,
		Config:       &config.Config{},
	}

	return store, ctx, userID, site.ID, token
}

func TestHandleExportAIChatbotsCSV(t *testing.T) {
	store, ctx, userID, siteID, _ := setupEventHandlerTestEnv(t)

	base := time.Now().UTC()
	sessionID := uuid.New()
	for _, event := range []*api.Event{
		{
			SiteID:    siteID,
			SessionID: sessionID,
			Name:      "assistant.chat_started",
			Properties: map[string]any{
				"provider": "OpenAI",
				"bot_id":   "support-bot",
				"surface":  "pricing",
				"model":    "gpt-4.1-mini",
			},
			Timestamp: base.Add(-2 * time.Hour),
		},
		{
			SiteID:    siteID,
			SessionID: sessionID,
			Name:      "assistant.message_sent",
			Properties: map[string]any{
				"provider": "OpenAI",
				"bot_id":   "support-bot",
				"surface":  "pricing",
				"model":    "gpt-4.1-mini",
				"intent":   "pricing",
			},
			Timestamp: base.Add(-90 * time.Minute),
		},
	} {
		if err := store.CreateEvent(context.Background(), event); err != nil {
			t.Fatalf("CreateEvent: %v", err)
		}
	}

	h := &handler{ctx: ctx}
	req := httptest.NewRequest(http.MethodGet, "/api/sites/"+siteID.String()+"/ai-chatbots/export?from="+base.Add(-24*time.Hour).Format(time.RFC3339)+"&to="+base.Format(time.RFC3339)+"&scope_key=provider&scope_value=OpenAI&format=csv", nil)
	req = req.WithContext(context.WithValue(req.Context(), shared.UserIDKey, userID))
	req.SetPathValue("id", siteID.String())
	rec := httptest.NewRecorder()
	h.handleExportAIChatbots().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected %d, got %d body=%s", http.StatusOK, rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != exportfmt.ContentType(exportfmt.FormatCSV) {
		t.Fatalf("expected csv content type, got %q", got)
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.Contains(got, "attachment; filename=ai-chatbots_") {
		t.Fatalf("expected content-disposition attachment, got %q", got)
	}

	rows, err := csv.NewReader(bytes.NewReader(rec.Body.Bytes())).ReadAll()
	if err != nil {
		t.Fatalf("read csv: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("expected header plus two rows, got %d", len(rows))
	}
}

func TestHandleExportAIChatbotsCSVAcceptsAudienceFilters(t *testing.T) {
	store, ctx, userID, siteID, _ := setupEventHandlerTestEnv(t)

	base := time.Now().UTC()
	berlinSessionID := uuid.New()
	munichSessionID := uuid.New()
	asn := 3320
	berlin := "Berlin"
	munich := "Munich"
	deutscheTelekom := "Deutsche Telekom AG"
	vodafone := "Vodafone GmbH"
	for _, hit := range []*api.Hit{
		{
			SiteID:    siteID,
			SessionID: berlinSessionID,
			PageID:    uuid.New(),
			Timestamp: base.Add(-2 * time.Hour),
			Path:      "/pricing",
			City:      &berlin,
			Provider:  &deutscheTelekom,
			ASN:       &asn,
			ASNOrg:    &deutscheTelekom,
		},
		{
			SiteID:    siteID,
			SessionID: munichSessionID,
			PageID:    uuid.New(),
			Timestamp: base.Add(-2 * time.Hour),
			Path:      "/pricing",
			City:      &munich,
			Provider:  &vodafone,
			ASN:       &asn,
			ASNOrg:    &deutscheTelekom,
		},
	} {
		if err := store.CreateHit(context.Background(), hit); err != nil {
			t.Fatalf("CreateHit: %v", err)
		}
	}

	for _, event := range []*api.Event{
		{
			SiteID:    siteID,
			SessionID: berlinSessionID,
			Name:      "assistant.chat_started",
			Properties: map[string]any{
				"provider": "OpenAI",
				"bot_id":   "support-bot",
			},
			Timestamp: base.Add(-90 * time.Minute),
		},
		{
			SiteID:    siteID,
			SessionID: munichSessionID,
			Name:      "assistant.chat_started",
			Properties: map[string]any{
				"provider": "OpenAI",
				"bot_id":   "sales-bot",
			},
			Timestamp: base.Add(-80 * time.Minute),
		},
	} {
		if err := store.CreateEvent(context.Background(), event); err != nil {
			t.Fatalf("CreateEvent: %v", err)
		}
	}

	h := &handler{ctx: ctx}
	req := httptest.NewRequest(
		http.MethodGet,
		"/api/sites/"+siteID.String()+"/ai-chatbots/export?from="+base.Add(-24*time.Hour).Format(time.RFC3339)+"&to="+base.Format(time.RFC3339)+"&filter=city:Berlin&filter=provider:Deutsche+Telekom+AG&filter=asn:AS3320+Deutsche+Telekom+AG&format=csv",
		nil,
	)
	req = req.WithContext(context.WithValue(req.Context(), shared.UserIDKey, userID))
	req.SetPathValue("id", siteID.String())
	rec := httptest.NewRecorder()
	h.handleExportAIChatbots().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected %d, got %d body=%s", http.StatusOK, rec.Code, rec.Body.String())
	}

	rows, err := csv.NewReader(bytes.NewReader(rec.Body.Bytes())).ReadAll()
	if err != nil {
		t.Fatalf("read csv: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected header plus one matching row, got %d: %v", len(rows), rows)
	}

	header := rows[0]
	index := make(map[string]int, len(header))
	for i, name := range header {
		index[name] = i
	}
	if got := rows[1][index["session_id"]]; got != berlinSessionID.String() {
		t.Fatalf("expected filtered Berlin session %s, got %s", berlinSessionID, got)
	}
}

func TestHandleExportAIChatbotsRejectsInvalidScopeKey(t *testing.T) {
	_, ctx, userID, siteID, _ := setupEventHandlerTestEnv(t)

	h := &handler{ctx: ctx}
	req := httptest.NewRequest(http.MethodGet, "/api/sites/"+siteID.String()+"/ai-chatbots/export?scope_key=unknown&scope_value=test", nil)
	req = req.WithContext(context.WithValue(req.Context(), shared.UserIDKey, userID))
	req.SetPathValue("id", siteID.String())
	rec := httptest.NewRecorder()
	h.handleExportAIChatbots().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected %d, got %d body=%s", http.StatusBadRequest, rec.Code, rec.Body.String())
	}
}

func TestEventPropertyBreakdownExcludesImportedSessions(t *testing.T) {
	store, ctx, _, siteID, _ := setupEventHandlerTestEnv(t)
	if err := store.Exec(t.Context(), `
		INSERT INTO imported_event_properties_daily (site_id, import_id, date, event_name, property_key, property_value, visitors, events, source_file)
		VALUES (?, ?, '2026-04-08', 'signup', 'plan', 'pro', 2, 10, 'fixture.csv')
	`, siteID, uuid.New()); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/sites/"+siteID.String()+"/events/breakdown?from=2026-04-08T00:00:00Z&to=2026-04-08T01:00:00Z&event_name=signup&property_key=plan", nil)
	req.SetPathValue("id", siteID.String())
	rec := httptest.NewRecorder()
	(&handler{ctx: ctx}).handleGetEventPropertyBreakdown().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("imported-only breakdown = %d %s", rec.Code, rec.Body.String())
	}
}

func TestHandleGetEventTimeseriesAcceptsMultipleFilters(t *testing.T) {
	store, ctx, _, siteID, _ := setupEventHandlerTestEnv(t)

	now := time.Now().UTC()
	for _, tc := range []struct {
		session uuid.UUID
		path    string
		width   int
	}{
		{session: uuid.New(), path: "/pricing", width: 1200},
		{session: uuid.New(), path: "/pricing", width: 390},
		{session: uuid.New(), path: "/docs", width: 1200},
	} {
		width := tc.width
		if err := store.CreateHit(context.Background(), &api.Hit{
			SiteID:        siteID,
			SessionID:     tc.session,
			PageID:        uuid.New(),
			Timestamp:     now.Add(-time.Hour),
			Path:          tc.path,
			ViewportWidth: &width,
		}); err != nil {
			t.Fatalf("CreateHit: %v", err)
		}
		if err := store.CreateEvent(context.Background(), &api.Event{
			SiteID:     siteID,
			SessionID:  tc.session,
			Name:       "signup",
			Properties: map[string]any{},
			Timestamp:  now.Add(-time.Hour),
		}); err != nil {
			t.Fatalf("CreateEvent: %v", err)
		}
	}

	h := &handler{ctx: ctx}
	req := httptest.NewRequest(
		http.MethodGet,
		"/api/sites/"+siteID.String()+"/events/timeseries?from="+now.Add(-24*time.Hour).Format(time.RFC3339)+"&to="+now.Format(time.RFC3339)+"&event_name=signup&filter=path:/pricing&filter=device:Desktop",
		nil,
	)
	req.SetPathValue("id", siteID.String())
	rec := httptest.NewRecorder()
	h.handleGetEventTimeseries().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected %d, got %d body=%s", http.StatusOK, rec.Code, rec.Body.String())
	}

	var series []api.EventSeriesPoint
	if err := json.UnmarshalRead(rec.Body, &series); err != nil {
		t.Fatalf("decode series: %v", err)
	}
	total := 0
	for _, point := range series {
		total += point.Count
	}
	if total != 1 {
		t.Fatalf("expected one matching event for combined filters, got %d from %+v", total, series)
	}
}
