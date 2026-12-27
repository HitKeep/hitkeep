package server

import (
	"crypto/subtle"
	"io/fs"
	"net/http"
	"regexp"
	"strings"
	"time"

	"hitkeep/api"
	"hitkeep/database"
	"hitkeep/server/shared"
)

var serverCustomTrackingHostnameRegex = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,}$`)

func (s *Server) customTrackingHostMiddleware(publicFS fs.FS, rootHandler, normalHandler http.Handler) http.Handler {
	fileServer := http.FileServer(http.FS(publicFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		domain, known, err := s.customTrackingDomainForRequest(r)
		if err != nil {
			s.writeDatabaseQueryFailure(w, r, "tracking_host", err)
			return
		}
		if !known {
			normalHandler.ServeHTTP(w, r)
			return
		}
		if domain == nil || !customTrackingDomainCanRoute(*domain) {
			http.NotFound(w, r)
			return
		}

		switch {
		case isCustomTrackingAssetRoute(r):
			s.serveCustomTrackingAsset(publicFS, fileServer, w, r)
		case isBrowserIngestRoute(r):
			rootHandler.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

func (s *Server) customTrackingDomainForRequest(r *http.Request) (*api.CustomTrackingDomain, bool, error) {
	if s == nil || s.store == nil || r == nil {
		return nil, false, nil
	}
	hostname := shared.TrackingHostname(r, s.conf.GetTrustedProxyNetworks())
	if hostname == "" {
		return nil, true, nil
	}
	directHostname := shared.TrackingHostname(r, nil)
	if directHostname != "" && directHostname != hostname && isValidServerCustomTrackingHostname(directHostname) {
		directDomain, err := s.store.FindCustomTrackingDomainByHostname(r.Context(), directHostname)
		if err != nil {
			return nil, true, err
		}
		if directDomain != nil {
			return nil, true, nil
		}
	}
	if !isValidServerCustomTrackingHostname(hostname) {
		return nil, false, nil
	}
	domain, err := s.store.FindCustomTrackingDomainByHostname(r.Context(), hostname)
	if err != nil {
		return nil, true, err
	}
	return domain, domain != nil, nil
}

func isValidServerCustomTrackingHostname(hostname string) bool {
	if len(hostname) > 253 || strings.Contains(hostname, "://") {
		return false
	}
	return serverCustomTrackingHostnameRegex.MatchString(hostname)
}

func customTrackingDomainCanRoute(domain api.CustomTrackingDomain) bool {
	return domain.Enabled &&
		domain.VerificationStatus == api.CustomTrackingDomainStatusVerified &&
		domain.TargetStatus == api.CustomTrackingDomainStatusVerified
}

func isCustomTrackingAssetRoute(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	return r.URL.Path == "/hk.js" || r.URL.Path == "/hk-vitals.js"
}

func isBrowserIngestRoute(r *http.Request) bool {
	return (r.Method == http.MethodPost || r.Method == http.MethodOptions) && isBrowserIngestPath(r.URL.Path)
}
func isBrowserIngestPath(path string) bool {
	switch path {
	case "/ingest", "/ingest/event", "/ingest/web-vitals", "/ingest/visible-time":
		return true
	default:
		return false
	}
}

func (s *Server) serveCustomTrackingAsset(publicFS fs.FS, fileServer http.Handler, w http.ResponseWriter, r *http.Request) {
	assetPath := strings.TrimPrefix(r.URL.Path, "/")
	f, err := publicFS.Open(assetPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	stat, err := f.Stat()
	if err != nil || stat.IsDir() {
		http.NotFound(w, r)
		return
	}

	if isImmutableAsset(assetPath) {
		w.Header().Set("Cache-Control", cacheControlImmutable)
	} else {
		w.Header().Set("Cache-Control", cacheControlNoCache)
	}
	fileServer.ServeHTTP(w, r)
}

func isCaddyTLSAskPath(requestPath string) bool {
	return strings.HasPrefix(requestPath, "/internal/caddy/on-demand-tls/")
}

func (s *Server) handleCaddyOnDemandTLSAsk() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s == nil || s.conf == nil || s.store == nil {
			http.Error(w, "Service unavailable", http.StatusServiceUnavailable)
			return
		}
		expectedToken := strings.TrimSpace(s.conf.CaddyTLSAskToken)
		token := strings.TrimSpace(r.PathValue("token"))
		if expectedToken == "" || token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(expectedToken)) != 1 {
			http.NotFound(w, r)
			return
		}

		hostname := database.NormalizeCustomTrackingHostname(r.URL.Query().Get("domain"))
		if !isValidServerCustomTrackingHostname(hostname) {
			http.Error(w, "Invalid domain", http.StatusBadRequest)
			return
		}

		domain, err := s.store.FindCustomTrackingDomainByHostname(r.Context(), hostname)
		if err != nil {
			s.writeDatabaseQueryFailure(w, r, "tls_domain", err)
			return
		}
		if domain == nil || !customTrackingDomainCanRoute(*domain) {
			http.Error(w, "Domain is not allowed", http.StatusForbidden)
			return
		}

		if err := s.store.RecordCustomTrackingDomainTLSAsk(r.Context(), hostname, time.Now().UTC()); err != nil {
			shared.LoggerFromContext(r.Context()).Warn("Failed to record Caddy on-demand TLS ask", "error", err, "hostname", hostname)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) writeDatabaseQueryFailure(w http.ResponseWriter, r *http.Request, stage string, err error) {
	if shared.RequestCanceled(r, err) {
		return
	}
	if s != nil && s.store != nil {
		if status := s.store.DatabaseStatus(); status.State != database.DatabaseStateHealthy {
			writeDatabaseUnavailable(r.Context(), w, status.State)
			return
		}
	}
	shared.InternalError(w, r, stage, err)
}
