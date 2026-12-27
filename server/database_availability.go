package server

import (
	"context"
	"net/http"
	"strings"

	"hitkeep/database"
	"hitkeep/server/ingest"
	"hitkeep/server/shared"
)

func (s *Server) databaseAvailabilityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s == nil || s.store == nil || databaseIndependentRoute(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if status := s.databaseAvailabilityStatus(); status.State != database.DatabaseStateHealthy {
			serveDatabaseUnavailable(w, r, status.State)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) databaseAvailabilityStatus() database.DatabaseStatus {
	if s == nil || s.store == nil {
		return database.DatabaseStatus{State: database.DatabaseStateFailed}
	}
	if !s.store.IsDatabaseHealthy() {
		return s.store.DatabaseStatus()
	}
	if s.ctx != nil && s.ctx.TenantStores != nil {
		if tenantStatus, unavailable := s.ctx.TenantStores.UnavailableDatabaseStatus(); unavailable {
			return tenantStatus
		}
	}
	return database.DatabaseStatus{State: database.DatabaseStateHealthy}
}

func databaseIndependentRoute(path string) bool {
	switch path {
	case "/healthz", "/readyz":
		return true
	}
	if strings.HasPrefix(path, "/api/docs/") || path == "/api/docs/versions" {
		return true
	}
	return !strings.HasPrefix(path, "/api/") && !isBrowserIngestPath(path)
}

// Host authorization already ran, but recovery short-circuits the route's CORS handler.
func serveDatabaseUnavailable(w http.ResponseWriter, r *http.Request, state string) {
	if isBrowserIngestRoute(r) {
		ingest.WithBrowserCORS(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeDatabaseUnavailable(r.Context(), w, state)
		})).ServeHTTP(w, r)
		return
	}
	writeDatabaseUnavailable(r.Context(), w, state)
}

func writeDatabaseUnavailable(ctx context.Context, w http.ResponseWriter, state string) {
	code, message := databaseUnavailableResponse(state)
	w.Header().Set("Retry-After", "5")
	shared.WriteJSON(ctx, w, http.StatusServiceUnavailable, map[string]any{
		"status":              "error",
		"code":                code,
		"message":             message,
		"retry_after_seconds": 5,
	})
}

func databaseUnavailableResponse(state string) (string, string) {
	switch state {
	case database.DatabaseStateRecovering:
		return "database_recovering", "Database recovery is in progress"
	case database.DatabaseStateNeedsAttention:
		return "database_needs_attention", "Database recovery requires operator attention"
	default:
		return "database_unavailable", "Database is unavailable"
	}
}
