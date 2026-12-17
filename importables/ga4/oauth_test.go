package ga4

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	json "hitkeep/jsonapi"
)

func TestOAuthClientFlowAndImport(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/token":
			_, _ = w.Write([]byte(`{"access_token":"tok-123","expires_in":3600,"token_type":"Bearer","scope":"https://www.googleapis.com/auth/analytics.readonly"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/admin/accountSummaries":
			if r.Header.Get("Authorization") != "Bearer tok-123" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"accountSummaries":[{"displayName":"Acme","propertySummaries":[{"property":"properties/987654","displayName":"Acme Web"}]}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/admin/properties/987654":
			_, _ = w.Write([]byte(`{"displayName":"Acme Web","timeZone":"Europe/Berlin"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/admin/properties/987654/dataStreams":
			_, _ = w.Write([]byte(`{"dataStreams":[{"name":"properties/987654/dataStreams/123456","type":"WEB_DATA_STREAM","displayName":"Main Site","webStreamData":{"defaultUri":"https://acme.example"}}],"nextPageToken":""}`))
		case r.Method == http.MethodPost && r.URL.Path == "/data/properties/987654:runReport":
			var body struct {
				Dimensions []struct {
					Name string `json:"name"`
				} `json:"dimensions"`
			}
			if err := json.UnmarshalRead(r.Body, &body); err != nil || len(body.Dimensions) == 0 {
				http.Error(w, "invalid report", http.StatusBadRequest)
				return
			}
			switch body.Dimensions[len(body.Dimensions)-1].Name {
			case "pagePath":
				_, _ = w.Write([]byte(`{"rows":[{"dimensionValues":[{"value":"20260401"},{"value":"/pricing"}],"metricValues":[{"value":"10"},{"value":"12"},{"value":"25"},{"value":"0.25"},{"value":"120"}]}],"rowCount":1}`))
			case "sessionSource":
				_, _ = w.Write([]byte(`{"rows":[{"dimensionValues":[{"value":"20260401"},{"value":"(direct)"}],"metricValues":[{"value":"5"},{"value":"5"},{"value":"5"},{"value":"0"},{"value":"10"}]},{"dimensionValues":[{"value":"20260401"},{"value":"google"}],"metricValues":[{"value":"7"},{"value":"8"},{"value":"15"},{"value":"0.5"},{"value":"60"}]}],"rowCount":2}`))
			case "deviceCategory":
				_, _ = w.Write([]byte(`{"rows":[{"dimensionValues":[{"value":"20260401"},{"value":"Desktop"}],"metricValues":[{"value":"10"},{"value":"12"},{"value":"25"},{"value":"0.25"},{"value":"120"}]}],"rowCount":1}`))
			case "date":
				_, _ = w.Write([]byte(`{"rows":[{"dimensionValues":[{"value":"20260401"}],"metricValues":[{"value":"15"},{"value":"20"},{"value":"45"},{"value":"0.3"},{"value":"300"}]}],"rowCount":1}`))
			case "landingPage":
				_, _ = w.Write([]byte(`{"rows":[{}],"rowCount":50001}`))
			case "country":
				_, _ = w.Write([]byte(`{"rows":[{}],"rowCount":2}`))
			default:
				_, _ = w.Write([]byte(`{"rows":[],"rowCount":0}`))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewOAuthClient(OAuthConfig{
		ClientID:     "cid",
		ClientSecret: "csec",
		AuthURL:      srv.URL + "/auth",
		TokenURL:     srv.URL + "/token",
		AdminBaseURL: srv.URL + "/admin",
		DataBaseURL:  srv.URL + "/data",
		HTTPClient:   srv.Client(),
	})

	authURL, err := client.AuthCodeURL("state-1", "https://app.example/cb")
	if err != nil || !strings.Contains(authURL, "analytics.readonly") || !strings.Contains(authURL, "access_type=online") {
		t.Fatalf("unexpected auth URL: %q err=%v", authURL, err)
	}

	tok, err := client.ExchangeCode(context.Background(), "code-1", "https://app.example/cb")
	if err != nil || tok.AccessToken != "tok-123" || tok.ExpiresAt.Before(time.Now()) {
		t.Fatalf("unexpected token: %+v err=%v", tok, err)
	}

	props, err := client.ListProperties(context.Background(), tok.AccessToken)
	if err != nil || len(props) != 1 || props[0].PropertyID != "987654" {
		t.Fatalf("unexpected properties: %+v err=%v", props, err)
	}

	details, err := client.GetPropertyDetails(context.Background(), tok.AccessToken, "987654")
	if err != nil || details.TimeZone != "Europe/Berlin" || len(details.Streams) != 1 || details.Streams[0].Host != "acme.example" {
		t.Fatalf("unexpected property details: %+v err=%v", details, err)
	}

	data, err := client.FetchAnalytics(context.Background(), tok.AccessToken, ImportParams{
		PropertyID: "987654",
		Host:       "acme.example",
		From:       "2026-04-01",
		To:         "2026-04-07",
	})
	if err != nil {
		t.Fatalf("FetchAnalytics failed: %v", err)
	}
	if len(data.Traffic) != 1 || data.Traffic[0].Pageviews != 45 || data.Traffic[0].Bounces != 6 {
		t.Fatalf("unexpected traffic: %+v", data.Traffic)
	}
	if len(data.Warnings) != 2 || !strings.Contains(data.Warnings[0], "entry_page breakdown: more than 50000 rows") || !strings.Contains(data.Warnings[1], "country breakdown: incomplete") {
		t.Fatalf("expected warnings for skipped reports, got %v", data.Warnings)
	}
	// Expect /pricing (page), google (source, skipping direct), desktop (device lowercased)
	if len(data.Dimensions) != 3 {
		t.Fatalf("expected 3 dimension rows, got %+v", data.Dimensions)
	}
}
