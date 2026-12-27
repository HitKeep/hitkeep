package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"hitkeep/database"
)

func TestDatabaseUnavailableResponseDistinguishesRecoveryStates(t *testing.T) {
	tests := []struct {
		state   string
		code    string
		message string
	}{
		{
			state:   database.DatabaseStateRecovering,
			code:    "database_recovering",
			message: "Database recovery is in progress",
		},
		{
			state:   database.DatabaseStateNeedsAttention,
			code:    "database_needs_attention",
			message: "Database recovery requires operator attention",
		},
		{
			state:   database.DatabaseStateFailed,
			code:    "database_unavailable",
			message: "Database is unavailable",
		},
	}
	for _, test := range tests {
		code, message := databaseUnavailableResponse(test.state)
		if code != test.code || message != test.message {
			t.Fatalf("state %q: expected %q/%q, got %q/%q", test.state, test.code, test.message, code, message)
		}
	}
}

func TestDatabaseRecoveryAllowsBrowserIngestBackoffOnly(t *testing.T) {
	srv := &Server{publicBasePath: "/hk/"}
	recovery := srv.stripPublicBasePath(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveDatabaseUnavailable(w, r, database.DatabaseStateRecovering)
	}))
	const origin = "https://shop.example"
	for _, tc := range []struct {
		method, path string
		wantCORS     bool
	}{
		{http.MethodPost, "/ingest", true},
		{http.MethodPost, "/ingest/event", true},
		{http.MethodPost, "/ingest/web-vitals", true},
		{http.MethodPost, "/ingest/visible-time", true},
		{http.MethodOptions, "/ingest", true},
		{http.MethodPost, "/api/ingest/server/event", false},
		{http.MethodPost, "/api/sites", false},
		{http.MethodPost, "/ingest/other", false},
		{http.MethodPut, "/ingest", false},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/hk"+tc.path, nil)
			req.Header.Set("Origin", origin)
			if tc.method == http.MethodOptions {
				req.Header.Set("Access-Control-Request-Method", http.MethodPost)
				req.Header.Set("Access-Control-Request-Headers", "content-type")
			}
			w := httptest.NewRecorder()
			recovery.ServeHTTP(w, req)
			res := w.Result()
			defer res.Body.Close()
			headers := res.Header
			if got := headers.Get("Access-Control-Allow-Origin"); (tc.wantCORS && got != origin) || (!tc.wantCORS && got != "") {
				t.Fatalf("unexpected origin %q", got)
			}
			if tc.method == http.MethodOptions {
				if w.Code != http.StatusNoContent || w.Body.Len() != 0 || headers.Get("Access-Control-Allow-Methods") != http.MethodPost {
					t.Fatalf("preflight: %d %v", w.Code, headers)
				}
				return
			}
			if w.Code != http.StatusServiceUnavailable || headers.Get("Retry-After") != "5" {
				t.Fatalf("recovery: %d %v", w.Code, headers)
			}
			exposed := headers.Get("Access-Control-Expose-Headers")
			if (tc.wantCORS && exposed != "Retry-After") || (!tc.wantCORS && exposed != "") {
				t.Fatalf("unexpected exposed headers %q", exposed)
			}
		})
	}
}
