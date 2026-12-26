package ingest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"uuid"

	"hitkeep/api"
	"hitkeep/auth"
	json "hitkeep/jsonapi"
	"hitkeep/oauth"
	"hitkeep/server/shared"
)

func TestWooCommerceServerEventReplayThroughProductReport(t *testing.T) {
	producer := &capturingProducer{}
	store, app, userID, siteID, _ := setupServerIngestTestEnv(t, auth.SiteOwner, func(ctx *shared.Context) {
		ctx.Producer = producer
	})
	provider, err := oauth.New(store, oauth.Options{Issuer: "https://example.test", MCPPath: "/mcp", BrowserSigningKey: []byte(strings.Repeat("k", 32)), IsLeader: func() bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	app.OAuthProvider = provider
	teamID, err := store.GetSiteTenantID(t.Context(), siteID)
	if err != nil {
		t.Fatal(err)
	}
	grant := &auth.OAuthGrant{
		ID: uuid.NewV7(), UserID: uuid.UUID(userID), TeamID: uuid.UUID(teamID),
		SiteIDs: []uuid.UUID{uuid.UUID(siteID)}, Scopes: []string{"ingest:write"}, Audience: provider.Resource("api"),
	}
	ctx := context.WithValue(t.Context(), shared.OAuthGrantKey, grant)
	serve := (&handler{ctx: app}).handleServerEventIngestLeader()
	post := func(body string, want int) {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/ingest/server/event", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		serve(rec, req)
		if rec.Code != want {
			t.Fatalf("ingest status %d, want %d: %s", rec.Code, want, rec.Body.String())
		}
	}

	// Classic checkout and Blocks can place separate orders in the same
	// session at the same time. Each includes two lines of variation 77.
	const fixtureSite = "10000000-0000-4000-8000-000000000001"
	const classic = `{"event_id":"wc:100680ad546ce6a5:purchase:601","site_id":"10000000-0000-4000-8000-000000000001","url":"https://example.com/","timestamp":"2026-10-20T10:00:00+00:00","name":"purchase","properties":{"transaction_id":"wc:100680ad546ce6a5:601","value":45,"currency":"EUR","items":[{"item_id":"77","quantity":2,"price":10},{"item_id":"77","quantity":1,"price":25}]},"dnt":false,"session_id":"123e4567-e89b-42d3-a456-426614174000"}`
	const refund = `{"event_id":"wc:100680ad546ce6a5:refund_701:601","site_id":"10000000-0000-4000-8000-000000000001","url":"https://example.com/","timestamp":"2026-10-22T10:00:00+00:00","name":"refund","properties":{"transaction_id":"wc:100680ad546ce6a5:601","value":10,"currency":"EUR","items":[{"item_id":"77","quantity":1,"price":10}],"refund_id":"701"},"dnt":false,"session_id":"123e4567-e89b-42d3-a456-426614174000"}`
	secondRefund := strings.ReplaceAll(refund, "701", "702")
	blocks := strings.ReplaceAll(classic, ":601", ":602")

	post(classic, http.StatusForbidden) // Wrong selected site.
	selected := strings.Replace(classic, fixtureSite, siteID.String(), 1)
	post(strings.Replace(selected, `"dnt":false`, `"dnt":true`, 1), http.StatusAccepted)
	if producer.messageCount("events") != 0 {
		t.Fatal("wrong site or DNT published an event")
	}

	start := time.Date(2026, 10, 20, 10, 0, 0, 0, time.UTC)
	params := api.EcommerceParams{SiteID: siteID, Start: start, End: start.Add(72 * time.Hour)}
	for _, step := range []struct {
		label, payload string
		orders, units  int
		revenue        float64
	}{
		{"classic paid", classic, 1, 3, 45},
		{"one unit refunded", refund, 1, 2, 35},
		{"second refund on same order", secondRefund, 1, 1, 25},
		{"distinct Blocks order", blocks, 2, 4, 70},
	} {
		body := strings.Replace(step.payload, fixtureSite, siteID.String(), 1)
		// The receiver commits the original before the sender retries a lost
		// acknowledgement. A later replay of a completed event must also be inert.
		for attempt, want := range []int{1, 0, 0} {
			before := producer.messageCount("events")
			post(body, http.StatusAccepted)
			messages := producer.messagesForTopic("events")
			if len(messages) != before+1 {
				t.Fatalf("%s attempt %d: expected one queue publication", step.label, attempt)
			}
			var event api.Event
			if err := json.Unmarshal(messages[before], &event); err != nil {
				t.Fatal(err)
			}
			if event.SiteID != siteID || uuid.UUID(event.ID) == uuid.Nil() || event.SessionID.String() != "123e4567-e89b-42d3-a456-426614174000" {
				t.Fatalf("%s attempt %d: missing identity or wrong attribution", step.label, attempt)
			}
			// The consumer sends caller-supplied IDs through the unbounded
			// deduplication branch, including on the first queue attempt.
			inserted, err := store.CreateEventsBulkIngest(t.Context(), nil, []*api.Event{&event}, false)
			if err != nil || len(inserted) != want {
				t.Fatalf("%s attempt %d: inserted %d, want %d: %v", step.label, attempt, len(inserted), want, err)
			}
		}
		summary, err := store.GetEcommerceSummary(t.Context(), params)
		if err != nil {
			t.Fatal(err)
		}
		if summary.Orders != step.orders || summary.Revenue != step.revenue || summary.Currency != "EUR" {
			t.Fatalf("%s: unexpected summary %+v", step.label, summary)
		}
		products, err := store.GetEcommerceTopProducts(t.Context(), params)
		if err != nil {
			t.Fatal(err)
		}
		if len(products) != 1 || products[0].ItemID != "77" || products[0].Orders != step.orders || products[0].Quantity != step.units || products[0].Revenue != step.revenue {
			t.Fatalf("%s: unexpected products %+v", step.label, products)
		}
	}
}
