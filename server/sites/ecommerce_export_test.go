package sites

import (
	"context"
	"encoding/csv"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/server/shared"
)

func TestExportTransactions(t *testing.T) {
	h, store, _ := setupTestEnv(t)
	defer store.Close()
	user, err := store.CreateUser(t.Context(), "report-export@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(t.Context(), user, "report-export.example.com")
	if err != nil {
		t.Fatal(err)
	}
	session := uuid.New()
	now := time.Now().UTC().Truncate(time.Second)
	for i, name := range []string{"order_completed", "refund", "refund", "purchase"} {
		sku := "a"
		if i == 3 {
			sku = "b"
		}
		props := map[string]any{"transaction_id": "=SUM(1)", "refund_id": "r1", "currency": "EUR", "value": 12.3456, "items": []map[string]any{{"item_id": sku, "quantity": 1, "price": 12.3456}}}
		if err := store.CreateEvent(t.Context(), &api.Event{SiteID: site.ID, SessionID: session, Timestamp: now.Add(time.Duration(i) * time.Second), Name: name, Properties: props}); err != nil {
			t.Fatal(err)
		}
	}
	request := func(query string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/api/sites/"+site.ID.String()+"/ecommerce/transactions/export?"+query, nil)
		r.SetPathValue("id", site.ID.String())
		r = r.WithContext(context.WithValue(r.Context(), shared.UserIDKey, user))
		w := httptest.NewRecorder()
		h.handleExportTransactions().ServeHTTP(w, r)
		return w
	}
	rec := request("item_id=a&format=tsv")
	if rec.Code != http.StatusOK || !strings.HasSuffix(rec.Header().Get("Content-Disposition"), ".tsv") {
		t.Fatalf("failed export: %d %s", rec.Code, rec.Body.String())
	}
	reader := csv.NewReader(rec.Body)
	reader.Comma = '\t'
	rows, err := reader.ReadAll()
	if err != nil || len(rows) != 3 || rows[1][1] != "'=SUM(1)" || rows[1][4] != "12.3456" || rows[2][2] != "refund" || rows[2][3] != "r1" || rows[2][4] != "-12.3456" || rows[2][5] != "EUR" {
		t.Fatalf("incorrect filtered transactions: %v, err %v", rows, err)
	}
	for _, query := range []string{"format=json", "limit=1", "from=bad", "filter=invalid:none"} {
		if got := request(query).Code; got != http.StatusBadRequest {
			t.Errorf("unexpected status %d for %s", got, query)
		}
	}
}
