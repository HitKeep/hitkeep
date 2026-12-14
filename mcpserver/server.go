package mcpserver

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/duckdb/duckdb-go/v2"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"hitkeep/analyticstools"
	"hitkeep/config"
	"hitkeep/database"
	"hitkeep/oauth"
	"hitkeep/server/shared"
)

const (
	serverName           = "io.github.HitKeep/hitkeep"
	mcpListCacheTTL      = 5 * time.Minute
	mcpStaticResourceTTL = time.Hour
)

type authContextKey struct{}

type service struct {
	conf          *config.Config
	store         *database.Store
	tenantStores  *database.TenantStoreManager
	docs          *analyticstools.Docs
	apiLimiter    *shared.IPRateLimiter
	logger        *slog.Logger
	mcp           *mcp.Server
	oauthProvider *oauth.Provider
	toolNames     map[string]bool
	skills        []skillManifest
}

func Register(mux *http.ServeMux, ctx *shared.Context, logger *slog.Logger) {
	mux.Handle(ctx.Config.MCPPath, NewHandler(ctx.Config, ctx.Store, ctx.TenantStores, ctx.ApiLimiter, logger, ctx.OAuthProvider))
}

func NewHandler(conf *config.Config, store *database.Store, tenantStores *database.TenantStoreManager, apiLimiter *shared.IPRateLimiter, logger *slog.Logger, providers ...*oauth.Provider) http.Handler {
	if logger == nil {
		panic("mcpserver: logger is required")
	}
	svc := &service{
		conf:         conf,
		store:        store,
		tenantStores: tenantStores,
		logger:       logger,
	}
	if len(providers) > 0 {
		svc.oauthProvider = providers[0]
	}
	if conf.MCPDocsEnabled {
		svc.docs = analyticstools.NewDocs(conf.MCPDocsURL, time.Duration(conf.MCPDocsCacheMinutes)*time.Minute)
	}
	svc.apiLimiter = apiLimiter
	svc.mcp = svc.newMCPServer()

	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return svc.mcp
	}, &mcp.StreamableHTTPOptions{
		Stateless:                  true,
		JSONResponse:               true,
		Logger:                     logger,
		DisableLocalhostProtection: true,
	})
	return svc.hostValidationMiddleware(svc.authMiddleware(handler))
}

func (s *service) newMCPServer() *mcp.Server {
	server := mcp.NewServer(ServerInfo(s.conf.Version), &mcp.ServerOptions{
		Instructions: mcpInstructions,
		SetCacheable: s.setCacheable,
		Capabilities: &mcp.ServerCapabilities{
			Tools:     &mcp.ToolCapabilities{ListChanged: false},
			Prompts:   &mcp.PromptCapabilities{ListChanged: false},
			Resources: &mcp.ResourceCapabilities{ListChanged: false, Subscribe: false},
		},
	})
	server.AddReceivingMiddleware(s.descriptorMiddleware(), s.logMiddleware())
	s.registerTools(server)
	s.registerResources(server)
	registerPrompts(server)
	if err := s.registerSkills(server); err != nil {
		s.logger.Error("MCP skills unavailable", "error", err)
	}
	return server
}

type oauthToolSecurity struct {
	Type   string   `json:"type"`
	Scopes []string `json:"scopes"`
}

type oauthTool struct {
	*mcp.Tool
	SecuritySchemes []oauthToolSecurity `json:"securitySchemes,omitempty"`
}

type oauthToolsResult struct {
	*mcp.ListToolsResult
	Tools []oauthTool `json:"tools"`
}

func (s *service) descriptorMiddleware() mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			result, err := next(ctx, method, req)
			if err != nil {
				return result, err
			}
			// The Skills extension is sessionless. Keep legacy initialize unchanged.
			if discovery, ok := result.(*mcp.DiscoverResult); ok && len(s.skills) > 0 {
				discovery.Capabilities.AddExtension(skillsExtension, nil)
			}
			listed, ok := result.(*mcp.ListToolsResult)
			if !ok || listed == nil || s.oauthAudience() == "" {
				return result, nil
			}
			// The SDK has no top-level securitySchemes field; preserve its typed descriptors.
			protected := &oauthToolsResult{ListToolsResult: listed, Tools: make([]oauthTool, 0, len(listed.Tools))}
			for _, tool := range listed.Tools {
				descriptor := *tool
				// The analytics OAuth scope cannot unlock import history.
				if tool.Name == analyticstools.ToolGA4Views {
					if oauthGrantFromContext(ctx) == nil {
						protected.Tools = append(protected.Tools, oauthTool{Tool: &descriptor})
					}
					continue
				}
				descriptor.Meta = maps.Clone(tool.Meta)
				if descriptor.Meta == nil {
					descriptor.Meta = mcp.Meta{}
				}
				schemes := []oauthToolSecurity{{Type: "oauth2", Scopes: []string{oauth.ScopeSitesRead, oauth.ScopeAnalyticsRead}}}
				descriptor.Meta["securitySchemes"] = schemes
				protected.Tools = append(protected.Tools, oauthTool{Tool: &descriptor, SecuritySchemes: schemes})
			}
			return protected, nil
		}
	}
}

func privateCache(ttl time.Duration) mcp.Cacheable {
	return mcp.Cacheable{TTLMs: int(max(0, ttl.Milliseconds())), CacheScope: "private"}
}

func (s *service) setCacheable(_ context.Context, req mcp.Request, cache *mcp.Cacheable) {
	ttl := mcpListCacheTTL
	if read, ok := req.(*mcp.ReadResourceRequest); ok {
		uri := read.Params.URI
		switch {
		case uri == helpMCPURI, uri == helpMetricsURI, strings.HasPrefix(uri, "skill://"):
			ttl = mcpStaticResourceTTL
		case s.docs != nil:
			ttl = time.Duration(s.conf.MCPDocsCacheMinutes) * time.Minute
		default:
			ttl = 0
		}
	}
	*cache = privateCache(ttl)
}

func (s *service) hostValidationMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestHost, allowLoopbackHost := mcpRequestHost(r, s.conf.GetTrustedProxyNetworks())
		if !isAllowedMCPHost(requestHost, s.conf.PublicURL, allowLoopbackHost) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if origins := r.Header.Values("Origin"); len(origins) > 1 || (len(origins) == 1 && !isAllowedMCPOrigin(origins[0], s.conf.PublicURL)) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isAllowedMCPOrigin(raw, publicURL string) bool {
	origin, err := url.Parse(raw)
	if err != nil || origin.Hostname() == "" || origin.User != nil || origin.Opaque != "" || origin.Path != "" || origin.RawQuery != "" || origin.ForceQuery || strings.ContainsAny(raw, "#\\ \t\r\n") || strings.HasSuffix(origin.Host, ":") {
		return false
	}
	public, err := url.Parse(publicURL)
	if err != nil || origin.Scheme != public.Scheme || !strings.EqualFold(origin.Hostname(), public.Hostname()) || defaultMCPPort(origin.Scheme) == "" {
		return false
	}
	originPort, publicPort := origin.Port(), public.Port()
	if originPort == "" {
		originPort = defaultMCPPort(origin.Scheme)
	}
	if publicPort == "" {
		publicPort = defaultMCPPort(public.Scheme)
	}
	return originPort == publicPort
}

func (s *service) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.store == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}
		if s.apiLimiter != nil {
			ip := shared.GetRealIP(r, s.conf.GetTrustedProxyNetworks())
			limiter := s.apiLimiter.GetLimiter(ip)
			if !limiter.Allow() {
				http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
				return
			}
		}

		token := extractBearerToken(r)
		if token == "" {
			w.Header().Set("WWW-Authenticate", s.oauthChallenge())
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		if s.authenticateOAuth(w, r, next) {
			return
		}
		authz, err := s.store.GetAPIClientAuth(r.Context(), token)
		if err != nil {
			s.logger.Error("Failed to validate MCP API client token", "error", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if authz == nil {
			s.oauthError(w, http.StatusUnauthorized)
			return
		}

		ctx := context.WithValue(r.Context(), authContextKey{}, authz)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func mcpRequestHost(r *http.Request, trustedProxies []netip.Prefix) (string, bool) {
	if isTrustedMCPProxyRequest(r, trustedProxies) && !trustsAllMCPProxies(trustedProxies) {
		if host := forwardedMCPHost(r.Header); host != "" {
			return host, false
		}
		return r.Host, false
	}
	return r.Host, isLoopbackMCPRemote(r.RemoteAddr)
}

func isTrustedMCPProxyRequest(r *http.Request, trustedProxies []netip.Prefix) bool {
	directIP := shared.RemoteIPFromAddr(r.RemoteAddr)
	parsedDirectIP, ok := shared.ParseAddr(directIP)
	return ok && shared.IsTrustedProxy(parsedDirectIP, trustedProxies)
}

func trustsAllMCPProxies(trustedProxies []netip.Prefix) bool {
	for _, prefix := range trustedProxies {
		if prefix.Bits() == 0 {
			return true
		}
	}
	return false
}

func isLoopbackMCPRemote(remoteAddr string) bool {
	directIP := shared.RemoteIPFromAddr(remoteAddr)
	parsedDirectIP, ok := shared.ParseAddr(directIP)
	return ok && parsedDirectIP.IsLoopback()
}

func forwardedMCPHost(header http.Header) string {
	if host := firstMCPHeaderToken(header.Values("X-Forwarded-Host")); host != "" {
		return host
	}

	for _, entry := range mcpHeaderTokens(header.Values("Forwarded")) {
		for part := range strings.SplitSeq(entry, ";") {
			key, value, ok := strings.Cut(part, "=")
			if !ok || !strings.EqualFold(strings.TrimSpace(key), "host") {
				continue
			}
			return strings.Trim(strings.TrimSpace(value), `"`)
		}
	}
	return ""
}

func firstMCPHeaderToken(values []string) string {
	tokens := mcpHeaderTokens(values)
	if len(tokens) == 0 {
		return ""
	}
	return tokens[0]
}

func mcpHeaderTokens(values []string) []string {
	var tokens []string
	for _, value := range values {
		for part := range strings.SplitSeq(value, ",") {
			token := strings.TrimSpace(part)
			if token != "" {
				tokens = append(tokens, token)
			}
		}
	}
	return tokens
}

type mcpHost struct {
	name string
	port string
}

func isAllowedMCPHost(requestHost, publicURL string, allowLoopbackHost bool) bool {
	requested, ok := parseMCPHost(requestHost)
	if !ok {
		return false
	}
	if allowLoopbackHost && isLoopbackMCPHost(requested.name) {
		return true
	}

	public, defaultPort, ok := publicMCPHost(publicURL)
	if !ok || requested.name != public.name {
		return false
	}
	if requested.port == "" {
		return public.port == defaultPort
	}
	return requested.port == public.port
}

func parseMCPHost(raw string) (mcpHost, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return mcpHost{}, false
	}
	parsed, err := url.Parse("//" + trimmed)
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return mcpHost{}, false
	}
	host := normalizeMCPHost(parsed.Hostname())
	if host == "" {
		return mcpHost{}, false
	}
	return mcpHost{name: host, port: parsed.Port()}, true
}

func publicMCPHost(publicURL string) (mcpHost, string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(publicURL))
	if err != nil || parsed.Hostname() == "" {
		return mcpHost{}, "", false
	}
	defaultPort := defaultMCPPort(parsed.Scheme)
	if defaultPort == "" {
		return mcpHost{}, "", false
	}
	port := parsed.Port()
	if port == "" {
		port = defaultPort
	}
	host := normalizeMCPHost(parsed.Hostname())
	return mcpHost{name: host, port: port}, defaultPort, host != ""
}

func normalizeMCPHost(host string) string {
	host = strings.TrimSpace(strings.ToLower(host))
	return strings.TrimSuffix(host, ".")
}

func defaultMCPPort(scheme string) string {
	switch strings.ToLower(strings.TrimSpace(scheme)) {
	case "http":
		return "80"
	case "https":
		return "443"
	default:
		return ""
	}
}

func isLoopbackMCPHost(host string) bool {
	host = normalizeMCPHost(host)
	if host == "localhost" {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.IsLoopback()
}

func extractBearerToken(r *http.Request) string {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	if header == "" {
		return ""
	}
	parts := strings.SplitN(header, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}
	return strings.TrimSpace(parts[1])
}

func apiAuth(ctx context.Context) (*database.APIClientAuth, error) {
	authz, _ := ctx.Value(authContextKey{}).(*database.APIClientAuth)
	if authz == nil {
		return nil, errUnauthorized
	}
	return authz, nil
}

func (s *service) logMiddleware() mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			start := time.Now()
			result, err := next(ctx, method, req)
			switch method {
			case "initialize", "notifications/initialized", "notifications/cancelled", "ping", "tools/call", "tools/list",
				"resources/read", "resources/list", "resources/templates/list", "prompts/get", "prompts/list",
				"server/discover", "skills/list", "skills/get":
			default:
				method = "unknown"
			}
			attrs := []any{"method", method, "duration_ms", time.Since(start).Milliseconds()}
			if call, ok := req.(*mcp.CallToolRequest); ok && call.Params != nil {
				name := call.Params.Name
				if !s.toolNames[name] {
					name = "unknown"
				}
				attrs = append(attrs, "tool", name)
			}
			if err != nil {
				attrs = append(attrs, "outcome", "protocol_error", "error_kind", mcpErrorKind(err, "protocol_error"))
				s.logger.Warn("MCP request failed", slog.Group("mcp", attrs...))
				return result, err
			}
			if toolResult, ok := result.(*mcp.CallToolResult); ok && toolResult.IsError {
				attrs = append(attrs, "outcome", "tool_error", "error_kind", mcpErrorKind(toolResult.GetError(), "tool_error"))
				s.logger.Warn("MCP request completed with tool error", slog.Group("mcp", attrs...))
				return result, nil
			}
			attrs = append(attrs, "outcome", "success")
			s.logger.Debug("MCP request completed", slog.Group("mcp", attrs...))
			return result, nil
		}
	}
}

func mcpErrorKind(err error, fallback string) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case analyticstools.IsInvalidInput(err):
		return "invalid_input"
	case errors.Is(err, errForbidden), errors.Is(err, errUnauthorized), errors.Is(err, shared.ErrOAuthAccessDenied):
		return "access_denied"
	case errors.Is(err, analyticstools.ErrDocsFetch), errors.Is(err, analyticstools.ErrDocsStatus):
		return "upstream"
	}
	if _, ok := errors.AsType[*duckdb.Error](err); ok || errors.Is(err, errSiteUnavailable) {
		return "storage"
	}
	if rpc, ok := errors.AsType[*jsonrpc.Error](err); ok {
		switch rpc.Code {
		case jsonrpc.CodeInvalidParams, jsonrpc.CodeInvalidRequest, jsonrpc.CodeParseError:
			return "invalid_input"
		case jsonrpc.CodeMethodNotFound:
			return "unsupported_method"
		case jsonrpc.CodeInternalError:
			return "internal"
		}
	}
	return fallback
}

// ServerInfo is the shared protocol identity used by runtime discovery and its public card.
func ServerInfo(version string) *mcp.Implementation {
	return &mcp.Implementation{Name: serverName, Title: "HitKeep Analytics MCP", Description: "Read-only aggregate HitKeep analytics and official documentation.", Version: version}
}
