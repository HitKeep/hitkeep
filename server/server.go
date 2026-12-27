package server

import (
	"bytes"
	"context"
	"html"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/time/rate"

	hitai "hitkeep/ai"
	"hitkeep/appurl"
	"hitkeep/auth"
	"hitkeep/blocking"
	"hitkeep/cluster"
	"hitkeep/config"
	"hitkeep/database"
	"hitkeep/entitlements"
	"hitkeep/mailer"
	"hitkeep/mcpserver"
	"hitkeep/realtime"
	"hitkeep/searchconsole"
	"hitkeep/server/admin"
	"hitkeep/server/aifetch"
	"hitkeep/server/annotations"
	askaihandlers "hitkeep/server/askai"
	serverauth "hitkeep/server/auth"
	cloudhandlers "hitkeep/server/cloud"
	"hitkeep/server/events"
	"hitkeep/server/goals"
	importhandlers "hitkeep/server/imports"
	"hitkeep/server/ingest"
	"hitkeep/server/integrations"
	oauthhandlers "hitkeep/server/oauth"
	opportunityhandlers "hitkeep/server/opportunities"
	"hitkeep/server/permissions"
	qrcodehandlers "hitkeep/server/qrcodes"
	searchconsolereports "hitkeep/server/searchconsolereports"
	"hitkeep/server/segments"
	sharehandlers "hitkeep/server/share"
	"hitkeep/server/shared"
	"hitkeep/server/sites"
	"hitkeep/server/system"
	takeouthandlers "hitkeep/server/takeout"
	"hitkeep/server/user"
	webhookhandlers "hitkeep/server/webhooks"
	"hitkeep/socialauth"
	"hitkeep/sso"
	"hitkeep/takeout"
	"hitkeep/webhookdispatcher"
)

const (
	cacheControlImmutable = "public, max-age=31536000, immutable"
	cacheControlNoCache   = "no-cache, no-store, must-revalidate"
)

// Angular autoCsp emits these hashes for its bundled inline bootstrap scripts.
var dashboardScriptHashes = regexp.MustCompile(`'sha256-[A-Za-z0-9+/]{43}='`)

type Server struct {
	httpServer       *http.Server
	logger           *slog.Logger
	store            *database.Store
	cluster          *cluster.Manager
	mailer           *mailer.Mailer
	conf             *config.Config
	ingestLimiter    *shared.IPRateLimiter
	apiLimiter       *shared.IPRateLimiter
	authLimiter      *shared.IPRateLimiter
	webhookLimiter   *shared.IPRateLimiter
	ipFilter         *blocking.IPFilter
	ipFilterStop     context.CancelFunc
	spamFilter       *blocking.SpamFilter
	spamFilterStop   context.CancelFunc
	importRunnerStop func(context.Context) error
	migrationStop    func(context.Context) error
	takeout          *takeout.TakeoutService
	realtime         *realtime.Broker
	ctx              *shared.Context

	indexHTML              []byte
	indexScriptHashSources string
	scalarIndex            []byte

	publicBasePath string
}

func New(conf *config.Config, publicFS fs.FS, store *database.Store, tenantStores *database.TenantStoreManager, ent entitlements.Provider, cluster *cluster.Manager, producer shared.MessageProducer, mailService *mailer.Mailer, realtimeBroker *realtime.Broker, logger *slog.Logger) *Server {
	if logger == nil {
		panic("server: logger is required")
	}
	config.NormalizeMCPConfig(conf, logger)

	ingestLim := shared.NewIPRateLimiter(rate.Limit(conf.IngestRateLimit), conf.IngestBurst)
	apiLim := shared.NewIPRateLimiter(rate.Limit(conf.ApiRateLimit), conf.ApiBurst)
	authLim := shared.NewIPRateLimiter(rate.Limit(conf.AuthRateLimit), conf.AuthBurst)
	webhookLim := shared.NewIPRateLimiter(rate.Limit(conf.WebhookRateLimit), conf.WebhookBurst)
	var authState *shared.AuthStateStore
	if store != nil {
		authState = shared.NewAuthStateStore()
	}

	takeoutService := takeout.NewTakeoutServiceWithTenantStores(store, tenantStores, "archive/takeout")
	if realtimeBroker == nil {
		realtimeBroker = realtime.NewBroker()
	}

	var ipFilter *blocking.IPFilter
	var ipFilterStop context.CancelFunc
	if store != nil {
		ipFilter = blocking.NewIPFilter(store, logger)
		filterCtx, cancel := context.WithCancel(context.Background())
		ipFilter.StartRefreshLoop(filterCtx)
		ipFilterStop = cancel
	}

	spamFilterPath := conf.SpamFilterCachePath()
	spamFilter := blocking.NewSpamFilter(spamFilterPath, logger)
	if err := spamFilter.RefreshFromDisk(); err != nil {
		logger.Warn("Failed to load cached spam filter data; embedded defaults will be used", "error", err, "path", spamFilterPath)
	}

	isLeader := func() bool {
		return cluster != nil && cluster.IsLeader()
	}

	filterCtx, spamFilterCancel := context.WithCancel(context.Background())
	spamFilter.StartRefreshLoop(filterCtx, conf.SpamFilterAutoUpdate, time.Duration(conf.SpamFilterUpdateIntervalMin)*time.Minute, isLeader)
	spamFilterStop := spamFilterCancel

	s := &Server{
		logger:         logger,
		store:          store,
		cluster:        cluster,
		mailer:         mailService,
		conf:           conf,
		ingestLimiter:  ingestLim,
		apiLimiter:     apiLim,
		authLimiter:    authLim,
		webhookLimiter: webhookLim,
		ipFilter:       ipFilter,
		ipFilterStop:   ipFilterStop,
		spamFilter:     spamFilter,
		spamFilterStop: spamFilterStop,
		takeout:        takeoutService,
		realtime:       realtimeBroker,
		publicBasePath: normalizePublicBasePath(conf.PublicURL),
	}

	systemCounters := &database.SystemCounter{}
	backupStatus := &database.BackupStatusTracker{}
	backupStatus.SetConfig(
		strings.TrimSpace(conf.BackupPath) != "",
		conf.BackupPath,
		conf.BackupIntervalMinutes,
		conf.BackupRetentionCount,
	)
	importStageCleanupStatus := &database.ImportStageCleanupStatusTracker{}
	importStageCleanupStatus.SetConfig(conf.ImportStageRetentionDays > 0, conf.ImportStageRetentionDays)
	mailTestTracker := &database.MailTestTracker{}
	aiService, err := hitai.NewService(hitai.Config{
		Enabled:             conf.AIEnabled,
		Provider:            conf.AIProvider,
		Model:               conf.AIModel,
		BaseURL:             conf.AIBaseURL,
		Region:              conf.AIRegion,
		APIKey:              conf.AIAPIKey,
		Timeout:             time.Duration(conf.AITimeoutSeconds) * time.Second,
		RequestLimit:        conf.AIRequestLimit,
		TokenLimit:          conf.AITokenLimit,
		BudgetWindowMinutes: conf.AIBudgetWindowMinutes,
		ConfigMode:          aiConfigMode(conf),
	}, hitai.StoreRecorder{Store: store})
	if err != nil {
		logger.Warn("AI provider configuration rejected",
			"error_category", hitai.ClassifyError(err),
			slog.Group("ai",
				slog.Bool("enabled", conf.AIEnabled),
				slog.Bool("provider_configured", strings.TrimSpace(conf.AIProvider) != ""),
				slog.Bool("model_configured", strings.TrimSpace(conf.AIModel) != ""),
				slog.Bool("base_url_configured", strings.TrimSpace(conf.AIBaseURL) != ""),
				slog.Bool("api_key_configured", strings.TrimSpace(conf.AIAPIKey) != ""),
				slog.Bool("region_configured", strings.TrimSpace(conf.AIRegion) != ""),
			),
		)
		if aiService == nil {
			logger.Warn("AI service disabled because provider setup returned no service")
		}
	}

	var clusterState shared.ClusterState
	if cluster != nil {
		clusterState = cluster
	}

	s.ctx = &shared.Context{
		Logger:         logger,
		Store:          store,
		TenantStores:   tenantStores,
		Cluster:        clusterState,
		Producer:       producer,
		Mailer:         mailService,
		Config:         conf,
		Takeout:        takeoutService,
		Entitlements:   ent,
		IngestLimiter:  ingestLim,
		ApiLimiter:     apiLim,
		AuthLimiter:    authLim,
		WebhookLimiter: webhookLim,
		AuthState:      authState,
		SearchConsole: searchconsole.NewGoogleClient(searchconsole.OAuthConfig{
			ClientID:     conf.GoogleSearchConsoleClientID,
			ClientSecret: conf.GoogleSearchConsoleClientSecret,
		}),
		SSO:                      sso.NewRuntimeClient(conf.CloudHosted),
		AI:                       aiService,
		Realtime:                 realtimeBroker,
		IPFilter:                 ipFilter,
		SpamFilter:               spamFilter,
		Webhooks:                 webhookdispatcher.NewEmitter(store, producer, conf.Version, logger),
		StartedAt:                time.Now().UTC(),
		SystemCounters:           systemCounters,
		BackupStatus:             backupStatus,
		ImportStageCleanupStatus: importStageCleanupStatus,
		MailTestTracker:          mailTestTracker,
	}
	s.ctx.SocialAuth = socialauth.NewClient(s.ctx.SSO)
	if store != nil {
		provider, oauthErr := newOAuthProvider(conf, store, func() bool { return cluster == nil || cluster.IsLeader() })
		if oauthErr != nil {
			logger.Warn("OAuth unavailable: public HTTPS issuer, client registry, or browser signing configuration is invalid")
		} else {
			s.ctx.OAuthProvider = provider
		}
	}

	// Load static HTML into memory
	s.loadStaticAssets(publicFS)

	mux := http.NewServeMux()
	s.setupRoutes(mux, publicFS)
	protected := newCrossOriginProtection().Handler(mux)
	var muxHandler http.Handler = protected
	if conf.MCPEnabled {
		muxHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, pattern := mux.Handler(r); pattern == conf.MCPPath {
				// Only the actual bearer-only MCP handler owns its Origin policy.
				mux.ServeHTTP(w, r)
				return
			}
			protected.ServeHTTP(w, r)
		})
	}
	rootHandler := s.databaseAvailabilityMiddleware(muxHandler)
	handler := rootHandler
	if s.publicBasePath != "/" {
		handler = s.stripPublicBasePath(rootHandler)
	}
	handler = s.customTrackingHostMiddleware(publicFS, rootHandler, handler)
	handler = s.agentRequestMiddleware(handler)
	handler = s.requestLoggingMiddleware(handler)

	s.httpServer = &http.Server{
		Addr:              conf.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	return s
}

func (s *Server) ListenAndServe() error {
	s.logger.Info("HTTP server starting", "addr", s.httpServer.Addr)
	var config net.ListenConfig
	listener, err := config.Listen(context.Background(), "tcp", s.httpServer.Addr)
	if err != nil {
		return err
	}
	s.logger.Info("Application is running. Press Ctrl+C to exit.", "addr", listener.Addr().String())
	return s.httpServer.Serve(listener)
}

// BackupStatus returns the runtime backup tracker shared with background workers.
func (s *Server) BackupStatus() *database.BackupStatusTracker {
	if s == nil || s.ctx == nil {
		return nil
	}
	return s.ctx.BackupStatus
}

// ImportStageCleanupStatus returns the runtime tracker shared with import cleanup workers.
func (s *Server) ImportStageCleanupStatus() *database.ImportStageCleanupStatusTracker {
	if s == nil || s.ctx == nil {
		return nil
	}
	return s.ctx.ImportStageCleanupStatus
}

func (s *Server) Shutdown(ctx context.Context) error {
	s.logger.Info("HTTP server shutting down.")
	if s.ctx.Realtime != nil {
		s.ctx.Realtime.Close()
	}

	// Stop accepting traffic before waiting on background imports.
	shutdownErr := s.httpServer.Shutdown(ctx)
	if shutdownErr != nil {
		_ = s.httpServer.Close()
	}

	if s.migrationStop != nil {
		if err := s.migrationStop(ctx); err != nil {
			s.logger.Warn("Migration runner did not stop cleanly", "error", err)
		}
	}
	if s.importRunnerStop != nil {
		if err := s.importRunnerStop(ctx); err != nil {
			s.logger.Warn("Import runner did not stop cleanly", "error", err)
		}
	}

	if s.ipFilterStop != nil {
		s.ipFilterStop()
	}
	if s.spamFilterStop != nil {
		s.spamFilterStop()
	}

	s.ingestLimiter.Stop()
	s.apiLimiter.Stop()
	s.authLimiter.Stop()
	s.webhookLimiter.Stop()

	return shutdownErr
}

// loadStaticAssets reads index.html and scalar/index.html once at startup.
func (s *Server) loadStaticAssets(publicFS fs.FS) {
	// 1. Load Main SPA Index
	indexData, err := fs.ReadFile(publicFS, "index.html")
	if err != nil {
		s.logger.Warn("Frontend index.html not found. Dashboard will not be available.")
	} else {
		s.indexHTML = injectDashboardBasePath(indexData, s.publicBasePath)
		if hashes := dashboardScriptHashes.FindAllString(string(s.indexHTML), -1); len(hashes) != 0 {
			s.indexScriptHashSources = " " + strings.Join(hashes, " ")
		}
	}

	// 2. Load Scalar Index (API Docs)
	scalarData, err := fs.ReadFile(publicFS, "scalar/index.html")
	if err != nil {
		s.logger.Warn("Scalar index.html not found. API docs will not render.")
	} else {
		s.scalarIndex = scalarData
	}
}

func normalizePublicBasePath(publicURL string) string {
	raw := strings.TrimSpace(publicURL)
	if raw == "" {
		return "/"
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if !parsed.IsAbs() || parsed.Host == "" {
		return "/"
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || strings.ContainsAny(raw, "#\\") {
		return ""
	}
	_, escaped, ok := appurl.Prefix(parsed.EscapedPath())
	if !ok {
		return ""
	}
	return escaped + "/"
}

func injectDashboardBasePath(indexHTML []byte, basePath string) []byte {
	baseTag := []byte(`<base href="/" />`)
	nextTag := []byte(`<base href="` + html.EscapeString(basePath) + `" />`)
	if bytes.Contains(indexHTML, baseTag) {
		return bytes.Replace(indexHTML, baseTag, nextTag, 1)
	}

	compactBaseTag := []byte(`<base href="/">`)
	compactNextTag := []byte(`<base href="` + html.EscapeString(basePath) + `">`)
	return bytes.Replace(indexHTML, compactBaseTag, compactNextTag, 1)
}

func (s *Server) stripPublicBasePath(next http.Handler) http.Handler {
	basePath, _, valid := appurl.Prefix(strings.TrimSuffix(s.publicBasePath, "/"))
	valid = valid && s.publicBasePath != ""
	if valid && basePath == "" {
		return next
	}
	depth := strings.Count(basePath, "/")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if valid && (r.URL.Path == basePath || strings.HasPrefix(r.URL.Path, basePath+"/")) {
			parts := strings.SplitN(strings.TrimPrefix(r.URL.EscapedPath(), "/"), "/", depth+1)
			if len(parts) < depth {
				http.NotFound(w, r)
				return
			}
			rawPrefix := "/" + strings.Join(parts[:depth], "/")
			decoded, _, ok := appurl.Prefix(rawPrefix)
			if !ok || decoded != basePath {
				http.NotFound(w, r)
				return
			}
			strippedPath := strings.TrimPrefix(r.URL.Path, basePath)
			strippedRaw := strings.TrimPrefix(r.URL.EscapedPath(), rawPrefix)
			if strippedPath == "" {
				strippedPath = "/"
				strippedRaw = "/"
			}
			r = cloneRequestWithPath(r, strippedPath, strippedRaw)
		} else if r.URL.Path != "/healthz" && r.URL.Path != "/readyz" && !isCaddyTLSAskPath(r.URL.Path) && !s.isOAuthDiscoveryPath(r.URL.Path) && !s.isDiscoveryRoot(r.URL.Path) {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) isOAuthDiscoveryPath(requestPath string) bool {
	return s.ctx != nil && s.ctx.OAuthProvider != nil && slices.Contains(s.ctx.OAuthProvider.DiscoveryPaths(), requestPath)
}

func cloneRequestWithPath(r *http.Request, nextPath, nextRawPath string) *http.Request {
	clone := r.Clone(r.Context())
	nextURL := r.URL.Clone()
	nextURL.Path = nextPath
	nextURL.RawPath = nextRawPath
	clone.URL = nextURL
	return clone
}

func (s *Server) setupRoutes(mux *http.ServeMux, publicFS fs.FS) {
	ctx := s.ctx
	system.Register(mux, ctx)
	s.registerDiscoveryRoutes(mux)
	s.registerA2ARoutes(mux)
	mux.HandleFunc("GET /internal/caddy/on-demand-tls/{token}", s.handleCaddyOnDemandTLSAsk())
	ingest.Register(mux, ctx)
	serverauth.Register(mux, ctx)
	oauthhandlers.Register(mux, ctx)
	integrations.Register(mux, ctx)
	cloudhandlers.Register(mux, ctx)
	user.Register(mux, ctx)
	permissions.Register(mux, ctx)
	admin.Register(mux, ctx)
	sites.Register(mux, ctx)
	goals.Register(mux, ctx)
	annotations.Register(mux, ctx)
	segments.Register(mux, ctx)
	webhookhandlers.Register(mux, ctx)
	s.importRunnerStop = importhandlers.Register(mux, ctx)
	s.migrationStop = sites.RegisterMigrations(mux, ctx)
	events.Register(mux, ctx)
	askaihandlers.Register(mux, ctx)
	opportunityhandlers.Register(mux, ctx)
	aifetch.Register(mux, ctx)
	searchconsolereports.Register(mux, ctx)
	qrcodehandlers.Register(mux, ctx)
	takeouthandlers.Register(mux, ctx)
	sharehandlers.Register(mux, ctx)
	if s.mcpAvailable() {
		s.logger.Info("MCP server route enabled", "path", s.conf.MCPPath)
		mcpserver.Register(mux, ctx, s.logger)
	}

	// Static & SPA Handling
	mux.Handle("/", s.spaHandler(publicFS))
}

func aiConfigMode(conf *config.Config) string {
	if conf.CloudHosted {
		return "cloud_managed"
	}
	return "self_hosted"
}

func (s *Server) spaHandler(publicFS fs.FS) http.HandlerFunc {
	fileServer := http.FileServer(http.FS(publicFS))

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/")

		if path == "scalar" || strings.HasPrefix(path, "scalar/") {
			if path == "scalar" || path == "scalar/" || path == "scalar/index.html" {
				s.serveScalarIndex(w)
				return
			}
			// Static scalar assets
			w.Header().Set("Cache-Control", cacheControlImmutable)
			fileServer.ServeHTTP(w, r)
			return
		}

		// 2. Handle Root (Explicit request for index)
		if path == "" || path == "index.html" {
			if path == "" && s.agentAvailable() && s.discoveryBase() != nil {
				w.Header().Add("Vary", "Accept")
				if prefersPublicMarkdown(r.Header.Get("Accept")) {
					w.Header().Set("Content-Signal", "search=yes, ai-input=yes, ai-train=no")
					s.discoveryMarkdown(s.llmsMarkdown)(w, r)
					return
				}
			}
			if links := s.discoveryLinks(); links != "" {
				w.Header().Set("Link", links)
			}
			s.serveIndex(w, r)
			return
		}

		f, err := publicFS.Open(path)
		if err != nil {
			s.serveSPAFallback(w, r)
			return
		}
		defer f.Close()

		stat, err := f.Stat()
		if err == nil && stat.IsDir() {
			s.serveSPAFallback(w, r)
			return
		}

		// 4. Intelligent Caching for Static Assets
		// Angular/Webpack build artifacts contain hashes (e.g., main.7a2b9c.js).
		// We can tell browsers to cache these forever.
		if isImmutableAsset(path) {
			w.Header().Set("Cache-Control", cacheControlImmutable)
		} else {
			// Mutable assets (favicon.ico, manifest.json) must check ETag/Last-Modified
			w.Header().Set("Cache-Control", cacheControlNoCache)
		}

		fileServer.ServeHTTP(w, r)
	}
}

// serveSPAFallback serves the Angular shell only for document navigations. Asset
// and API clients must receive a real 404 instead of an HTML document that the
// browser then tries to parse as JavaScript, CSS, or JSON.
func (s *Server) serveSPAFallback(w http.ResponseWriter, r *http.Request) {
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && !s.isNonDashboardPath(r.URL.Path) && acceptsSPADocument(r) {
		s.serveIndex(w, r)
		return
	}
	http.NotFound(w, r)
}

func (s *Server) isNonDashboardPath(requestPath string) bool {
	requestPath = "/" + strings.TrimPrefix(requestPath, "/")
	prefixes := []string{"/api", "/ingest", "/internal", "/.well-known", "/skills", "/q", "/healthz", "/readyz", "/scalar", "/agent", "/oauth/agent-claim", "/oauth/authorize", "/oauth/token", "/oauth/revoke"}
	if s.conf != nil {
		mcpPath := strings.TrimRight(strings.TrimSpace(s.conf.MCPPath), "/")
		if mcpPath != "" {
			prefixes = append(prefixes, mcpPath)
		}
	}
	for _, prefix := range prefixes {
		if requestPath == prefix || strings.HasPrefix(requestPath, prefix+"/") {
			return true
		}
	}
	return false
}

func acceptsSPADocument(r *http.Request) bool {
	if path.Ext(r.URL.Path) != "" {
		return false
	}
	accept := strings.TrimSpace(strings.ToLower(r.Header.Get("Accept")))
	documentFetch := strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Dest")), "document")
	if accept == "" {
		return documentFetch
	}

	var htmlQuality float64
	htmlSpecified := false
	var textWildcardQuality float64
	textWildcardSpecified := false
	var anyQuality float64
	anySpecified := false
	for mediaRange := range strings.SplitSeq(accept, ",") {
		parts := strings.Split(mediaRange, ";")
		mediaType := strings.TrimSpace(parts[0])
		quality := 1.0
		for _, parameter := range parts[1:] {
			name, value, ok := strings.Cut(strings.TrimSpace(parameter), "=")
			if !ok || !strings.EqualFold(strings.TrimSpace(name), "q") {
				continue
			}
			parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
			if err != nil {
				quality = 0
			} else {
				quality = parsed
			}
		}
		switch mediaType {
		case "text/html":
			htmlSpecified = true
			htmlQuality = quality
		case "text/*":
			textWildcardSpecified = true
			textWildcardQuality = quality
		case "*/*":
			anySpecified = true
			anyQuality = quality
		}
	}
	if htmlSpecified {
		return htmlQuality > 0
	}
	if textWildcardSpecified {
		return textWildcardQuality > 0
	}
	if anySpecified && anyQuality <= 0 {
		return false
	}
	if documentFetch {
		return true
	}
	return false
}

// serveIndex serves the Angular index.html from memory.
func (s *Server) serveIndex(w http.ResponseWriter, r *http.Request) {
	if len(s.indexHTML) == 0 {
		http.Error(w, "Frontend index missing", http.StatusNotFound)
		return
	}

	if strings.HasPrefix(r.URL.Path, "/embed/") {
		if s.ctx == nil || s.ctx.Config == nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		claims, err := auth.ValidateEmbedLaunch(r.URL.Query().Get("launch"), s.ctx.Config.JWTSecret, s.ctx.Config.PublicURL)
		if err != nil || !strings.HasPrefix(r.URL.Path, "/embed/"+claims.SiteID.String()) || (r.URL.Path != "/embed/"+claims.SiteID.String() && !strings.HasPrefix(r.URL.Path, "/embed/"+claims.SiteID.String()+"/")) {
			w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
			w.Header().Set("X-Frame-Options", "DENY")
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "frame-ancestors "+claims.ParentOrigin)
		w.Header().Set("Referrer-Policy", "no-referrer")
		_, _ = w.Write(s.indexHTML)
		return
	}
	w.Header().Set("Cache-Control", cacheControlNoCache)
	if strings.HasPrefix(r.URL.Path, "/auth/native/") || strings.HasPrefix(r.URL.Path, "/login") || strings.HasPrefix(r.URL.Path, "/signup") || strings.HasPrefix(r.URL.Path, "/reset-password") || strings.HasPrefix(r.URL.Path, "/forgot-password") || strings.HasPrefix(r.URL.Path, "/accept-invite") {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		formAction := "'self'"
		if r.URL.Path == "/auth/native/consent" || r.URL.Path == "/auth/native/manage" {
			// HTML form navigations need their real Origin; cross-origin callbacks still receive no Referer.
			w.Header().Set("Referrer-Policy", "same-origin")
			formAction += " " + shared.NativeIOSCallback + " " + shared.NativeAndroidCallback
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'"+s.indexScriptHashSources+"; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; font-src 'self'; base-uri 'self'; form-action "+formAction+"; frame-ancestors 'none'")
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if !strings.HasPrefix(r.URL.Path, "/share/") && !strings.HasPrefix(r.URL.Path, "/qr-share/") {
		if w.Header().Get("Content-Security-Policy") == "" {
			w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		}
		w.Header().Set("X-Frame-Options", "DENY")
	}
	_, _ = w.Write(s.indexHTML)
}

func (s *Server) serveScalarIndex(w http.ResponseWriter) {
	if len(s.scalarIndex) == 0 {
		http.Error(w, "API docs missing", http.StatusNotFound)
		return
	}

	w.Header().Set("Cache-Control", cacheControlNoCache)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(s.scalarIndex)
}

// isImmutableAsset uses heuristics to determine if a file is an immutable build artifact.
func isImmutableAsset(path string) bool {
	if strings.HasPrefix(path, "flags/") && strings.HasSuffix(path, ".svg") {
		return true
	}
	if strings.HasPrefix(path, "browsers/") && strings.HasSuffix(path, ".avif") {
		return true
	}

	return strings.HasSuffix(path, ".js") ||
		strings.HasSuffix(path, ".css") ||
		strings.HasSuffix(path, ".woff2") ||
		strings.HasSuffix(path, ".woff") ||
		strings.HasSuffix(path, ".ttf")
}
