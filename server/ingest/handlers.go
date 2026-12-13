package ingest

import (
	"context"
	stdjson "encoding/json/v2"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"
	stduuid "uuid"

	"github.com/google/uuid"
	"github.com/rs/cors"

	"hitkeep/aianalytics"
	"hitkeep/api"
	authcore "hitkeep/auth"
	"hitkeep/blocking"
	"hitkeep/database"
	queue "hitkeep/ingest"
	"hitkeep/ipmeta"
	json "hitkeep/jsonapi"
	"hitkeep/oauth"
	"hitkeep/server/shared"
)

type handler struct {
	visitors       visitorSessions
	serverSessions serverSessionResolver
	monthlyQuota   monthlyQuota
	ctx            *shared.Context
}

var (
	forwardedHostPattern   = regexp.MustCompile(`^(?i:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*)$`)
	leaderForwardTransport = newProxyTransport(5 * time.Second)
)

func Register(mux *http.ServeMux, ctx *shared.Context) {
	h := &handler{ctx: ctx}
	mux.HandleFunc("POST /api/ingest/server/pageview", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.IngestLimiter,
	}, h.handleServerPageviewIngest()))
	mux.HandleFunc("POST /api/ingest/server/event", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.IngestLimiter,
	}, h.handleServerEventIngest()))

	ingestRoutes := http.NewServeMux()
	ingestRoutes.HandleFunc("POST /ingest", dropSpeculativeBrowserIngest(ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.IngestLimiter,
	}, h.handleIngest())))
	ingestRoutes.HandleFunc("POST /ingest/event", dropSpeculativeBrowserIngest(ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.IngestLimiter,
	}, h.handleIngestEvent())))
	ingestRoutes.HandleFunc("POST /ingest/web-vitals", dropSpeculativeBrowserIngest(ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.IngestLimiter,
	}, h.handleIngestWebVitals())))

	ingestRoutes.HandleFunc("POST "+visibleTimePath, dropSpeculativeBrowserIngest(ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.IngestLimiter,
	}, h.handleVisibleTime(newVisibleTimeQuota()))))

	corsHandler := newIngestCORS().Handler(ingestRoutes)
	mux.Handle("/ingest", corsHandler)
	mux.Handle("/ingest/event", corsHandler)
	mux.Handle("/ingest/web-vitals", corsHandler)
	mux.Handle(visibleTimePath, corsHandler)
}

func dropSpeculativeBrowserIngest(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hasSpeculativeHeaders(r.Header) {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		next(w, r)
	}
}

func hasSpeculativePurpose(value string) bool {
	for _, token := range strings.FieldsFunc(value, func(r rune) bool {
		return r == ';' || r == ','
	}) {
		switch strings.ToLower(strings.TrimSpace(token)) {
		case "prefetch", "prerender", "preview":
			return true
		}
	}
	return false
}

func newIngestCORS() *cors.Cors {
	return cors.New(cors.Options{
		AllowOriginVaryRequestFunc: func(_ *http.Request, origin string) (bool, []string) {
			return strings.TrimSpace(origin) != "", nil
		},
		AllowedMethods:   []string{http.MethodPost, http.MethodOptions},
		AllowedHeaders:   []string{"Content-Type"},
		AllowCredentials: true,
		MaxAge:           86400,
	})
}

type serverIngestContext struct {
	site        *api.Site
	domain      string
	path        string
	timestamp   time.Time
	visitorIP   string
	visitorAddr netip.Addr
	userAgent   string
	rawQuery    url.Values
}

type browserIngestPayload struct {
	StatusCode     *int       `json:"sc"`
	Path           string     `json:"path"`
	Referrer       *string    `json:"referrer"`
	UserAgent      *string    `json:"ua"`
	VPWidth        *int       `json:"vp_w"`
	VPHeight       *int       `json:"vp_h"`
	SCWidth        *int       `json:"sc_w"`
	SCHeight       *int       `json:"sc_h"`
	Language       *string    `json:"lang"`
	UTMSource      *string    `json:"u_src"`
	UTMMedium      *string    `json:"u_med"`
	UTMCamp        *string    `json:"u_cmp"`
	UTMTerm        *string    `json:"u_trm"`
	UTMCont        *string    `json:"u_cnt"`
	QRCodeID       *uuid.UUID `json:"qr"`
	PaidClick      *bool      `json:"pc"`
	TrackerSource  string     `json:"tsrc"`
	TrackerVersion string     `json:"tv"`
	IsUnique       bool       `json:"unique"`
	SessionID      uuid.UUID  `json:"session_id"`
	PageID         uuid.UUID  `json:"page_id"`
}

type webVitalPayload struct {
	Name           string    `json:"n"`
	Value          float64   `json:"v"`
	Path           string    `json:"p"`
	NavigationType string    `json:"nt"`
	MetricID       string    `json:"mid"`
	SessionID      uuid.UUID `json:"sid"`
	PageID         uuid.UUID `json:"pid"`
	UserAgent      *string   `json:"ua"`
	TrackerSource  string    `json:"tsrc"`
	TrackerVersion string    `json:"tv"`
}

func (h *handler) handleServerPageviewIngest() http.HandlerFunc {
	leaderHandler := h.ctx.RequireIntegrationAuth("ingest:write", h.handleServerPageviewIngestLeader())
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.isLeader() {
			h.forwardToLeader(w, r, "/api/ingest/server/pageview")
			return
		}
		leaderHandler(w, r)
	}
}

func (h *handler) handleServerPageviewIngestLeader() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxServerIngestBodyBytes)
		var payload struct {
			api.ServerPageviewIngestRequest
			SiteID json.RawMessage `json:"site_id"`
		}
		if err := json.UnmarshalRead(r.Body, &payload); err != nil {
			h.recordRejection()
			http.Error(w, "Bad request body", http.StatusBadRequest)
			return
		}

		ingestCtx, ok := h.resolveServerIngestContext(w, r, payload.URL, payload.Timestamp, payload.VisitorIP, payload.UserAgent, payload.SiteID, false)
		if !ok {
			return
		}

		if payload.DNT {
			w.WriteHeader(http.StatusAccepted)
			return
		}

		referrer := sanitizeReferrer(payload.Referrer)
		if payload.StatusCode != nil {
			if !api.ValidHTTPStatus(*payload.StatusCode) {
				h.recordRejection()
				http.Error(w, "Invalid status_code", http.StatusBadRequest)
				return
			}
			if *payload.StatusCode >= 400 {
				ingestCtx.path = api.ReportedPath(ingestCtx.path)
				if ingestCtx.path == "" {
					h.recordRejection()
					http.Error(w, "Invalid reported path", http.StatusBadRequest)
					return
				}
				referrer = api.ReportedReferrer(payload.Referrer)
			}
		}
		countryCodePtr, metadata := geoNetworkFromVisitorAddr(ingestCtx.visitorAddr, ipmeta.Lookup)
		if h.ctx.IPFilter != nil && h.ctx.IPFilter.EvaluateTraffic(ingestCtx.site.ID, blocking.TrafficExclusionContext{
			IP:          ingestCtx.visitorIP,
			CountryCode: stringValue(countryCodePtr),
			UserAgent:   ingestCtx.userAgent,
			Path:        ingestCtx.path,
		}).Blocked {
			h.recordRejection()
			w.WriteHeader(http.StatusAccepted)
			return
		}

		if h.ctx.SpamFilter != nil {
			decision := h.ctx.SpamFilter.Evaluate(ingestCtx.site.Domain, ingestCtx.visitorIP, referrer)
			if decision.Blocked {
				shared.LoggerFromContext(r.Context()).Debug("Dropped spam server-side hit", "site_id", ingestCtx.site.ID, "reason", decision.Reason)
				h.recordSpamDrop()
				w.WriteHeader(http.StatusAccepted)
				return
			}
		}

		sessionID := payload.SessionID
		if sessionID == uuid.Nil {
			sessionID = h.serverSessions.resolve(ingestCtx.site.ID, ingestCtx.visitorAddr, ingestCtx.userAgent)
		}
		pageID := payload.PageID
		if pageID == uuid.Nil {
			pageID = uuid.New()
		}

		userAgent := ingestCtx.userAgent
		device, browser := database.ClassifyHitAgent(userAgent, "", "", payload.VPWidth)
		attribution := extractQueryAttribution(ingestCtx.rawQuery)
		hit := api.Hit{
			SiteID:         ingestCtx.site.ID,
			SessionID:      sessionID,
			PageID:         pageID,
			Timestamp:      ingestCtx.timestamp.UTC(),
			Path:           ingestCtx.path,
			StatusCode:     payload.StatusCode,
			Hostname:       &ingestCtx.domain,
			Referrer:       referrer,
			UserAgent:      &userAgent,
			DeviceType:     &device,
			Browser:        &browser,
			ViewportWidth:  payload.VPWidth,
			ViewportHeight: payload.VPHeight,
			ScreenWidth:    payload.SCWidth,
			ScreenHeight:   payload.SCHeight,
			Language:       normalizeLanguage(payload.Language, ""),
			CountryCode:    countryCodePtr,
			Region:         stringPtrIfNotEmpty(metadata.Region),
			City:           stringPtrIfNotEmpty(metadata.City),
			Provider:       stringPtrIfNotEmpty(metadata.Provider),
			ASN:            intPtrIfPositive(metadata.ASN),
			ASNOrg:         stringPtrIfNotEmpty(metadata.ASNOrg),
			UTMSource:      attribution.utmSource,
			UTMMedium:      attribution.utmMedium,
			UTMCampaign:    attribution.utmCampaign,
			UTMTerm:        attribution.utmTerm,
			UTMContent:     attribution.utmContent,
			QRCodeID:       attribution.qrCodeID,
		}
		if h.dropMonthlyHit(r.Context(), ingestCtx.site.ID) {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if err := h.publishJSON("hits", queue.NewHitMessage(&hit)); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to publish server-side hit to NSQ", "error", err, "site_id", ingestCtx.site.ID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		w.WriteHeader(http.StatusAccepted)
	}
}

func (h *handler) handleServerEventIngest() http.HandlerFunc {
	leaderHandler := h.ctx.RequireIntegrationAuth("ingest:write", h.handleServerEventIngestLeader())
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.isLeader() {
			h.forwardToLeader(w, r, "/api/ingest/server/event")
			return
		}
		leaderHandler(w, r)
	}
}

func (h *handler) handleServerEventIngestLeader() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxServerIngestBodyBytes)
		var payload struct {
			api.ServerEventIngestRequest
			SiteID json.RawMessage `json:"site_id"`
		}
		if err := json.UnmarshalRead(r.Body, &payload); err != nil {
			h.recordRejection()
			http.Error(w, "Bad request body", http.StatusBadRequest)
			return
		}

		ingestCtx, ok := h.resolveServerIngestContext(w, r, payload.URL, payload.Timestamp, payload.VisitorIP, payload.UserAgent, payload.SiteID, true)
		if !ok {
			return
		}
		eventID, err := serverEventID(ingestCtx.site.ID, payload.EventID)
		if err != nil {
			h.recordRejection()
			http.Error(w, "event_id must be at most 128 ASCII letters, digits, dots, underscores, colons or hyphens", http.StatusBadRequest)
			return
		}

		name := strings.TrimSpace(payload.Name)
		if name == "" {
			h.recordRejection()
			http.Error(w, "name is required", http.StatusBadRequest)
			return
		}

		if payload.DNT {
			w.WriteHeader(http.StatusAccepted)
			return
		}

		countryCode := countryCodeFromVisitorAddr(ingestCtx.visitorAddr)
		if h.ctx.IPFilter != nil && h.ctx.IPFilter.EvaluateTraffic(ingestCtx.site.ID, blocking.TrafficExclusionContext{
			IP:          ingestCtx.visitorIP,
			CountryCode: countryCode,
			UserAgent:   ingestCtx.userAgent,
			Path:        ingestCtx.path,
		}).Blocked {
			h.recordRejection()
			w.WriteHeader(http.StatusAccepted)
			return
		}
		referrer := sanitizeReferrer(payload.Referrer)
		if h.ctx.SpamFilter != nil {
			decision := h.ctx.SpamFilter.Evaluate(ingestCtx.site.Domain, ingestCtx.visitorIP, referrer)
			if decision.Blocked {
				shared.LoggerFromContext(r.Context()).Debug("Dropped spam server-side event", "site_id", ingestCtx.site.ID, "reason", decision.Reason)
				h.recordSpamDrop()
				w.WriteHeader(http.StatusAccepted)
				return
			}
		}

		sessionID := payload.SessionID
		if sessionID == uuid.Nil {
			sessionID = h.serverSessions.resolve(ingestCtx.site.ID, ingestCtx.visitorAddr, ingestCtx.userAgent)
		}
		if payload.Properties == nil {
			payload.Properties = map[string]any{}
		}

		event := api.Event{
			ID:         eventID,
			SiteID:     ingestCtx.site.ID,
			SessionID:  sessionID,
			Name:       name,
			Properties: payload.Properties,
			Timestamp:  ingestCtx.timestamp.UTC(),
		}
		if h.dropMonthlyHit(r.Context(), ingestCtx.site.ID) {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if err := h.publishJSON("events", queue.NewEventMessage(&event)); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to publish server-side event to NSQ", "error", err, "site_id", ingestCtx.site.ID)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		w.WriteHeader(http.StatusAccepted)
	}
}

func (h *handler) handleIngest() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.isLeader() {
			h.handleIngestLeader(w, r)
		} else {
			h.handleIngestFollower(w, r)
		}
	}
}

func (h *handler) isLeader() bool {
	return h.ctx.Cluster == nil || h.ctx.Cluster.IsLeader()
}

func parseServerIngestURL(rawURL string) (*url.URL, string, string, bool) {
	parsedURL, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsedURL == nil {
		return nil, "", "", false
	}
	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return nil, "", "", false
	}
	domain := normalizeOriginHostname(parsedURL.Hostname())
	if domain == "" {
		return nil, "", "", false
	}

	path := parsedURL.EscapedPath()
	if path == "" {
		path = "/"
	}
	if parsedURL.RawQuery != "" {
		path += "?" + parsedURL.RawQuery
	}
	return parsedURL, domain, path, true
}

func (h *handler) resolveServerIngestContext(w http.ResponseWriter, r *http.Request, rawURL, rawTimestamp, rawVisitorIP, rawUserAgent string, rawSiteID json.RawMessage, allowAnonymous bool) (serverIngestContext, bool) {
	apiClientAuth, _ := r.Context().Value(shared.APIClientAuthKey).(*database.APIClientAuth)
	oauthGrant, _ := r.Context().Value(shared.OAuthGrantKey).(*authcore.OAuthGrant)
	if apiClientAuth == nil && oauthGrant == nil {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return serverIngestContext{}, false
	}

	var selectedSiteID stduuid.UUID
	if oauthGrant != nil {
		var selected string
		if err := stdjson.Unmarshal(rawSiteID, &selected); err != nil {
			http.Error(w, "site_id must be a UUID", http.StatusBadRequest)
			return serverIngestContext{}, false
		}
		var err error
		selectedSiteID, err = stduuid.Parse(selected)
		if err != nil || selectedSiteID == stduuid.Nil() {
			http.Error(w, "site_id must be a UUID", http.StatusBadRequest)
			return serverIngestContext{}, false
		}
	}

	if h.ctx.Store == nil || h.ctx.Producer == nil {
		http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
		return serverIngestContext{}, false
	}

	parsedURL, domain, path, ok := parseServerIngestURL(rawURL)
	if !ok {
		h.recordRejection()
		http.Error(w, "url must be an absolute http or https URL", http.StatusBadRequest)
		return serverIngestContext{}, false
	}

	timestamp, err := time.Parse(time.RFC3339, strings.TrimSpace(rawTimestamp))
	if err != nil {
		h.recordRejection()
		http.Error(w, "timestamp must be RFC3339", http.StatusBadRequest)
		return serverIngestContext{}, false
	}

	visitorIP := strings.TrimSpace(rawVisitorIP)
	userAgent := strings.TrimSpace(rawUserAgent)
	anonymous := allowAnonymous && visitorIP == "" && userAgent == ""
	var visitorAddr netip.Addr
	if !anonymous {
		parsedIP, err := netip.ParseAddr(visitorIP)
		if err != nil || !parsedIP.IsValid() {
			h.recordRejection()
			http.Error(w, "visitor_ip must be a valid IP address", http.StatusBadRequest)
			return serverIngestContext{}, false
		}
		visitorAddr = parsedIP.Unmap()
	}

	if !anonymous && userAgent == "" {
		h.recordRejection()
		http.Error(w, "user_agent is required", http.StatusBadRequest)
		return serverIngestContext{}, false
	}

	site, err := h.ctx.Store.FindSiteByDomain(r.Context(), domain)
	if err != nil {
		shared.LoggerFromContext(r.Context()).Error("Failed to find site", "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return serverIngestContext{}, false
	}
	if site == nil {
		h.recordRejection()
		http.Error(w, "Site not found", http.StatusNotFound)
		return serverIngestContext{}, false
	}

	if oauthGrant != nil {
		if selectedSiteID != stduuid.UUID(site.ID) {
			http.Error(w, "Access denied", http.StatusForbidden)
			return serverIngestContext{}, false
		}
		if h.ctx.OAuthProvider == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return serverIngestContext{}, false
		}
		audience := h.ctx.OAuthProvider.Resource("api")
		if err := h.ctx.AuthorizeOAuthSite(r.Context(), oauthGrant, stduuid.UUID(site.ID), audience, "ingest:write", authcore.PermSiteManageData); err != nil {
			http.Error(w, "Access denied", http.StatusForbidden)
			return serverIngestContext{}, false
		}
	} else if !apiClientAuth.CanIngest(site.ID) {
		http.Error(w, "Access denied", http.StatusForbidden)
		return serverIngestContext{}, false
	}

	var rawQuery url.Values
	if !allowAnonymous && parsedURL.RawQuery != "" {
		rawQuery = parsedURL.Query()
	}

	return serverIngestContext{
		site:        site,
		domain:      domain,
		path:        path,
		timestamp:   timestamp,
		visitorIP:   visitorIP,
		visitorAddr: visitorAddr,
		userAgent:   userAgent,
		rawQuery:    rawQuery,
	}, true
}

// publishJSON publishes synchronously on purpose: the 202 response must not
// be sent before nsqd has accepted the message, and against the embedded
// loopback nsqd the round-trip costs microseconds.
func (h *handler) publishJSON(topic string, value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("marshal %s payload: %w", topic, err)
	}
	if h.ctx.Producer == nil {
		return fmt.Errorf("producer unavailable")
	}
	if err := h.ctx.Producer.Publish(topic, body); err != nil {
		return fmt.Errorf("publish %s payload: %w", topic, err)
	}
	return nil
}

func countryCodeFromVisitorAddr(addr netip.Addr) string {
	if !addr.IsValid() {
		return ""
	}
	return shared.NormalizeCountryCode(ipmeta.LookupCountry(addr))
}

func geoNetworkFromVisitorAddr(addr netip.Addr, lookup func(netip.Addr) ipmeta.Metadata) (*string, ipmeta.Metadata) {
	if !addr.IsValid() {
		return nil, ipmeta.Metadata{}
	}
	if lookup == nil {
		lookup = ipmeta.Lookup
	}
	metadata := lookup(addr)
	countryCode := shared.NormalizeCountryCode(metadata.CountryCode)
	return stringPtrIfNotEmpty(countryCode), metadata
}

func metadataFromAddrWithCountry(addr netip.Addr, countryCode string, lookup func(netip.Addr, string) ipmeta.Metadata) ipmeta.Metadata {
	if !addr.IsValid() {
		return ipmeta.Metadata{}
	}
	if lookup == nil {
		lookup = ipmeta.LookupWithCountry
	}
	return lookup(addr, countryCode)
}

func stringPtrIfNotEmpty(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return &value
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func intPtrIfPositive(value int) *int {
	if value <= 0 {
		return nil
	}
	return &value
}

func stripQueryAndFragment(value string) string {
	if end := strings.IndexAny(value, "?#"); end >= 0 {
		return value[:end]
	}
	return value
}

type browserIngestContext struct {
	site   *api.Site
	domain string
	browserVisitor
}

type browserVisitor struct {
	ip      string
	country string
	addr    netip.Addr
}

func (h *handler) browserVisitor(r *http.Request, siteID uuid.UUID) browserVisitor {
	proxies := h.ctx.Config.GetTrustedProxyNetworks()
	ip := shared.GetRealIP(r, proxies)
	addr, _ := shared.ParseAddr(ip)
	if token := shared.BearerToken(r); token != "" {
		if forwarded, ok := shared.ParseForwardedVisitorIP(r); ok && h.canForwardVisitorIP(r.Context(), token, siteID) {
			return browserVisitor{ip: forwarded.String(), country: countryCodeFromVisitorAddr(forwarded), addr: forwarded}
		}
	}
	return browserVisitor{ip: ip, country: shared.CountryCodeFromRequestWithIP(r, proxies, ip), addr: addr}
}

func (h *handler) canForwardVisitorIP(ctx context.Context, token string, siteID uuid.UUID) bool {
	if oauth.IsOAuthToken(token) {
		p := h.ctx.OAuthProvider
		if p == nil {
			return false
		}
		audience := p.Resource("api")
		grant, err := p.Authenticate(ctx, token, audience)
		return err == nil && h.ctx.AuthorizeOAuthSite(ctx, grant, stduuid.UUID(siteID), audience, oauth.ScopeIngestWrite, authcore.PermSiteManageData) == nil
	}
	client, err := h.ctx.Store.GetIngestAPIClientAuth(ctx, token)
	return err == nil && client.CanIngest(siteID)
}

func (h *handler) browserSite(w http.ResponseWriter, r *http.Request, domain string) *api.Site {
	site, err := h.ctx.Store.FindSiteByDomain(r.Context(), domain)
	if err != nil {
		shared.LoggerFromContext(r.Context()).Error("Failed to find ingest site", "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return nil
	}
	if site == nil {
		shared.LoggerFromContext(r.Context()).Warn("Dropped browser ingest for unknown site")
		h.recordRejection()
		w.WriteHeader(http.StatusAccepted)
	}
	return site
}

func (h *handler) resolveBrowserIngest(w http.ResponseWriter, r *http.Request) (browserIngestContext, bool) {
	origin := r.Header.Get("Origin")
	if origin == "" {
		h.recordRejection()
		http.Error(w, "Origin header is required", http.StatusBadRequest)
		return browserIngestContext{}, false
	}

	parsedURL, err := url.Parse(origin)
	if err != nil {
		h.recordRejection()
		http.Error(w, "Invalid Origin header", http.StatusBadRequest)
		return browserIngestContext{}, false
	}
	domain := normalizeOriginHostname(parsedURL.Hostname())

	site := h.browserSite(w, r, domain)
	if site == nil {
		return browserIngestContext{}, false
	}
	if !h.allowCustomTrackingHostForSite(r, site.ID) {
		h.recordRejection()
		w.WriteHeader(http.StatusAccepted)
		return browserIngestContext{}, false
	}
	visitor := h.browserVisitor(r, site.ID)
	if h.ctx.IPFilter != nil && h.ctx.IPFilter.Evaluate(site.ID, visitor.ip, visitor.country).Blocked {
		h.recordRejection()
		w.WriteHeader(http.StatusAccepted)
		return browserIngestContext{}, false
	}
	return browserIngestContext{site: site, domain: domain, browserVisitor: visitor}, true
}

func (h *handler) decodeBrowserPayload(w http.ResponseWriter, r *http.Request, payload any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBrowserIngestBodyBytes)
	if err := json.UnmarshalRead(r.Body, payload); err != nil {
		h.recordRejection()
		http.Error(w, "Bad request body", http.StatusBadRequest)
		return false
	}
	return true
}

func (h *handler) allowBrowserTraffic(w http.ResponseWriter, r *http.Request, siteID uuid.UUID, signal database.ExcludedCrawlerSignal, traffic blocking.TrafficExclusionContext) bool {
	// A crawler can run the tracker with a generic navigator.userAgent while
	// declaring its identity in the HTTP header (or vice versa).
	header := r.UserAgent()
	product := aianalytics.DeclaredCrawlerProduct(header)
	if product == "" && traffic.UserAgent != header {
		product = aianalytics.DeclaredCrawlerProduct(traffic.UserAgent)
	}
	if product != "" || (h.ctx.IPFilter != nil && h.ctx.IPFilter.EvaluateTraffic(siteID, traffic).Blocked) {
		h.recordRejection()
		if product != "" && h.ctx.Store != nil {
			if err := h.ctx.Store.RecordExcludedCrawler(r.Context(), siteID, product, signal); err != nil && r.Context().Err() == nil {
				shared.LoggerFromContext(r.Context()).Warn("Could not record excluded crawler count", "error", err)
			}
		}
		w.WriteHeader(http.StatusAccepted)
		return false
	}
	return true
}

func (h *handler) allowBrowserReferrer(w http.ResponseWriter, r *http.Request, site *api.Site, ip string, referrer *string) bool {
	if h.ctx.SpamFilter == nil {
		return true
	}
	if decision := h.ctx.SpamFilter.Evaluate(site.Domain, ip, referrer); decision.Blocked {
		shared.LoggerFromContext(r.Context()).Debug("Dropped spam browser ingest", "site_id", site.ID, "reason", decision.Reason)
		h.recordSpamDrop()
		w.WriteHeader(http.StatusAccepted)
		return false
	}
	return true
}

func (h *handler) handleIngestLeader(w http.ResponseWriter, r *http.Request) {
	ingest, ok := h.resolveBrowserIngest(w, r)
	if !ok {
		return
	}
	site := ingest.site
	var payload browserIngestPayload
	if !h.decodeBrowserPayload(w, r, &payload) {
		return
	}
	if payload.StatusCode != nil && !api.ValidHTTPStatus(*payload.StatusCode) {
		h.recordRejection()
		http.Error(w, "Invalid sc", http.StatusBadRequest)
		return
	}
	if payload.StatusCode != nil && *payload.StatusCode >= 400 {
		payload.Path = api.ReportedPath(payload.Path)
		if payload.Path == "" {
			h.recordRejection()
			http.Error(w, "Invalid reported path", http.StatusBadRequest)
			return
		}
		payload.Referrer = api.ReportedReferrer(payload.Referrer)
	} else {
		payload.Path = stripQueryAndFragment(payload.Path)
		payload.Referrer = sanitizeReferrer(payload.Referrer)
	}
	resolvedUA := trafficUserAgent(payload.UserAgent, r.UserAgent())
	if !h.allowBrowserTraffic(w, r, site.ID, database.ExcludedPageview, blocking.TrafficExclusionContext{UserAgent: resolvedUA, Path: payload.Path}) {
		return
	}

	if !h.allowBrowserReferrer(w, r, site, ingest.ip, payload.Referrer) {
		return
	}

	metadata := metadataFromAddrWithCountry(ingest.addr, ingest.country, ipmeta.LookupWithCountry)
	countryCode := ingest.country
	if countryCode == "" {
		countryCode = metadata.CountryCode
	}
	countryCodePtr := stringPtrIfNotEmpty(countryCode)

	now := time.Now().UTC()
	device, browser := database.ClassifyHitAgent(resolvedUA, r.Header.Get("Sec-Ch-Ua-Mobile"), r.Header.Get("Sec-Ch-Ua-Platform"), payload.VPWidth)
	hit := api.Hit{
		SiteID:         site.ID,
		SessionID:      h.visitors.resolveAddr(site.ID, ingest.addr, resolvedUA, payload.SessionID, now),
		PageID:         payload.PageID,
		Timestamp:      now,
		Path:           payload.Path,
		Hostname:       &ingest.domain,
		Referrer:       payload.Referrer,
		UserAgent:      stringPtrIfNotEmpty(resolvedUA),
		DeviceType:     &device,
		Browser:        &browser,
		ViewportWidth:  payload.VPWidth,
		ViewportHeight: payload.VPHeight,
		ScreenWidth:    payload.SCWidth,
		ScreenHeight:   payload.SCHeight,
		Language:       normalizeLanguage(payload.Language, r.Header.Get("Accept-Language")),
		CountryCode:    countryCodePtr,
		Region:         stringPtrIfNotEmpty(metadata.Region),
		City:           stringPtrIfNotEmpty(metadata.City),
		Provider:       stringPtrIfNotEmpty(metadata.Provider),
		ASN:            intPtrIfPositive(metadata.ASN),
		ASNOrg:         stringPtrIfNotEmpty(metadata.ASNOrg),
		UTMSource:      payload.UTMSource,
		UTMMedium:      payload.UTMMedium,
		UTMCampaign:    payload.UTMCamp,
		UTMTerm:        payload.UTMTerm,
		UTMContent:     payload.UTMCont,
		QRCodeID:       payload.QRCodeID,
		PaidClick:      payload.PaidClick,
		StatusCode:     payload.StatusCode,
		IsUnique:       &payload.IsUnique,
		TrackerSource:  payload.TrackerSource,
		TrackerVersion: payload.TrackerVersion,
	}

	if h.dropMonthlyHit(r.Context(), site.ID) {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if err := h.publishJSON("hits", queue.NewHitMessage(&hit)); err != nil {
		shared.LoggerFromContext(r.Context()).Error("Failed to publish hit to NSQ", "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (h *handler) forwardToLeader(w http.ResponseWriter, r *http.Request, targetPath string) {
	forwardURL, err := buildForwardURL(h.ctx.Cluster.GetLeaderAddr(), h.ctx.Config.HTTPAddr, targetPath)
	if err != nil {
		http.Error(w, "No leader available", http.StatusServiceUnavailable)
		return
	}

	proxy := &httputil.ReverseProxy{
		Rewrite: func(proxyReq *httputil.ProxyRequest) {
			proxyReq.SetURL(forwardURL)
			proxyReq.Out.URL.Path = targetPath
			proxyReq.Out.URL.RawPath = ""
			proxyReq.Out.Header.Set("Content-Type", "application/json")
			if forwardedFor, ok := proxyReq.In.Header["X-Forwarded-For"]; ok {
				proxyReq.Out.Header["X-Forwarded-For"] = append([]string(nil), forwardedFor...)
			}
			proxyReq.SetXForwarded()
			proxyReq.Out.Host = proxyReq.In.Host
			proxyReq.Out.Header.Set("X-Forwarded-Host", proxyReq.In.Host)
		},
		ModifyResponse: func(response *http.Response) error {
			// The follower already handled CORS before forwarding the POST.
			for _, name := range []string{"Access-Control-Allow-Origin", "Access-Control-Allow-Credentials"} {
				if w.Header().Get(name) != "" {
					response.Header.Del(name)
				}
			}
			return nil
		},
		Transport: leaderForwardTransport,
		ErrorHandler: func(rw http.ResponseWriter, req *http.Request, proxyErr error) {
			shared.LoggerFromContext(r.Context()).Error("Follower failed to forward request", "error_kind", leaderForwardErrorKind(proxyErr), "target_path", targetPath)
			http.Error(rw, "Failed to forward request", http.StatusBadGateway)
		},
	}

	proxy.ServeHTTP(w, r)
}

func leaderForwardErrorKind(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	default:
		return "leader_request_failed"
	}
}

func (h *handler) handleIngestFollower(w http.ResponseWriter, r *http.Request) {
	h.forwardToLeader(w, r, "/ingest")
}

func (h *handler) handleIngestWebVitals() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.isLeader() {
			h.handleIngestWebVitalsLeader(w, r)
		} else {
			h.forwardToLeader(w, r, "/ingest/web-vitals")
		}
	}
}

func (h *handler) handleIngestWebVitalsLeader(w http.ResponseWriter, r *http.Request) {
	ingest, ok := h.resolveBrowserIngest(w, r)
	if !ok {
		return
	}
	site := ingest.site
	if !h.allowBrowserReferrer(w, r, site, ingest.ip, nil) {
		return
	}
	var payload webVitalPayload
	if !h.decodeBrowserPayload(w, r, &payload) {
		return
	}
	resolvedUA := trafficUserAgent(payload.UserAgent, r.UserAgent())
	if !h.allowBrowserTraffic(w, r, site.ID, database.ExcludedWebVitals, blocking.TrafficExclusionContext{UserAgent: resolvedUA, Path: payload.Path}) {
		return
	}

	vital, validationMessage, ok := webVitalFromPayload(site.ID, payload, time.Now().UTC())
	if !ok {
		h.recordRejection()
		http.Error(w, validationMessage, http.StatusBadRequest)
		return
	}

	vital.SessionID = h.visitors.resolveAddr(site.ID, ingest.addr, resolvedUA, vital.SessionID, vital.Timestamp)
	if err := h.publishJSON("web_vitals", vital); err != nil {
		shared.LoggerFromContext(r.Context()).Error("Failed to publish web vital to NSQ", "error", err, "site_id", site.ID)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func webVitalFromPayload(siteID uuid.UUID, payload webVitalPayload, timestamp time.Time) (api.WebVital, string, bool) {
	metric := api.WebVitalMetric(strings.TrimSpace(payload.Name))
	if _, err := database.WebVitalRatingForValue(metric, payload.Value); err != nil {
		return api.WebVital{}, "Invalid web vital metric or value", false
	}
	path := sanitizeBrowserPath(payload.Path)
	if path == "" {
		return api.WebVital{}, "path is required", false
	}
	if payload.SessionID == uuid.Nil || payload.PageID == uuid.Nil {
		return api.WebVital{}, "session and page identifiers are required", false
	}

	return api.WebVital{
		SiteID:         siteID,
		SessionID:      payload.SessionID,
		PageID:         payload.PageID,
		Metric:         metric,
		MetricID:       trimWebVitalMetricID(payload.MetricID),
		Value:          payload.Value,
		Path:           path,
		NavigationType: normalizeWebVitalNavigationType(payload.NavigationType),
		Timestamp:      timestamp,
		TrackerSource:  api.TrimTrackerField(payload.TrackerSource),
		TrackerVersion: api.TrimTrackerField(payload.TrackerVersion),
	}, "", true
}

func trimWebVitalMetricID(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 128 {
		return value[:128]
	}
	return value
}

func normalizeWebVitalNavigationType(value string) *string {
	value = api.TrimTrackerField(value)
	if value == "" {
		return nil
	}
	return &value
}

func sanitizeBrowserPath(rawPath string) string {
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		return ""
	}
	parsed, err := url.Parse(rawPath)
	if err != nil {
		return ""
	}
	path := parsed.EscapedPath()
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		return ""
	}
	return path
}

func (h *handler) handleIngestEvent() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.isLeader() {
			h.handleIngestEventLeader(w, r)
		} else {
			h.handleIngestEventFollower(w, r)
		}
	}
}

func (h *handler) handleIngestEventLeader(w http.ResponseWriter, r *http.Request) {
	ingest, ok := h.resolveBrowserIngest(w, r)
	if !ok {
		return
	}
	site := ingest.site
	type eventPayload struct {
		Name           string         `json:"n"`
		Properties     map[string]any `json:"p"`
		Referrer       *string        `json:"r"`
		SessionID      uuid.UUID      `json:"sid"`
		Path           string         `json:"path"`
		UserAgent      *string        `json:"ua"`
		TrackerSource  string         `json:"tsrc"`
		TrackerVersion string         `json:"tv"`
	}

	var payload eventPayload
	if !h.decodeBrowserPayload(w, r, &payload) {
		return
	}
	payload.Referrer = sanitizeReferrer(payload.Referrer)
	resolvedUA := trafficUserAgent(payload.UserAgent, r.UserAgent())
	if !h.allowBrowserTraffic(w, r, site.ID, database.ExcludedEvent, blocking.TrafficExclusionContext{UserAgent: resolvedUA, Path: payload.Path}) {
		return
	}

	if !h.allowBrowserReferrer(w, r, site, ingest.ip, payload.Referrer) {
		return
	}

	now := time.Now().UTC()
	event := api.Event{
		SiteID:         site.ID,
		SessionID:      h.visitors.resolveAddr(site.ID, ingest.addr, resolvedUA, payload.SessionID, now),
		Name:           payload.Name,
		Properties:     payload.Properties,
		Timestamp:      now,
		TrackerSource:  payload.TrackerSource,
		TrackerVersion: payload.TrackerVersion,
	}

	if h.dropMonthlyHit(r.Context(), site.ID) {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if err := h.publishJSON("events", queue.NewEventMessage(&event)); err != nil {
		shared.LoggerFromContext(r.Context()).Error("Failed to publish event to NSQ", "error", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func trafficUserAgent(payloadUserAgent *string, fallback string) string {
	if payloadUserAgent != nil {
		if userAgent := strings.TrimSpace(*payloadUserAgent); userAgent != "" {
			return userAgent
		}
	}
	return strings.TrimSpace(fallback)
}

func (h *handler) handleIngestEventFollower(w http.ResponseWriter, r *http.Request) {
	h.forwardToLeader(w, r, "/ingest/event")
}

func normalizeLeaderHost(addr string) string {
	if addr == "" {
		return ""
	}

	host, _, err := net.SplitHostPort(addr)
	if err == nil {
		return host
	}

	return addr
}

func (h *handler) recordSpamDrop() {
	if h.ctx.SystemCounters != nil {
		h.ctx.SystemCounters.Spam.Add(1)
	}
}

func (h *handler) recordRejection() {
	if h.ctx.SystemCounters != nil {
		h.ctx.SystemCounters.Rejections.Add(1)
	}
}

func buildForwardURL(leaderAddr, httpAddr, targetPath string) (*url.URL, error) {
	switch targetPath {
	case "/ingest", "/ingest/event", "/ingest/web-vitals", visibleTimePath, "/api/ingest/server/pageview", "/api/ingest/server/event":
	default:
		return nil, fmt.Errorf("invalid forward target")
	}

	leaderHost := normalizeLeaderHost(leaderAddr)
	if !isValidForwardHost(leaderHost) {
		return nil, fmt.Errorf("invalid leader address")
	}

	_, port, err := net.SplitHostPort(httpAddr)
	if err != nil || port == "" {
		port = "8080"
	}

	return &url.URL{
		Scheme: "http",
		Host:   net.JoinHostPort(leaderHost, port),
		Path:   targetPath,
	}, nil
}

func isValidForwardHost(host string) bool {
	trimmed := strings.TrimSpace(host)
	if trimmed == "" {
		return false
	}
	if strings.ContainsAny(trimmed, `/\?#`) {
		return false
	}
	if _, err := netip.ParseAddr(trimmed); err == nil {
		return true
	}
	return forwardedHostPattern.MatchString(trimmed)
}

func newProxyTransport(timeout time.Duration) http.RoundTripper {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = timeout
	return transport
}

func (h *handler) allowCustomTrackingHostForSite(r *http.Request, siteID uuid.UUID) bool {
	if h.ctx.Store == nil {
		return true
	}
	hasDomains, err := h.ctx.Store.HasCustomTrackingDomains(r.Context())
	if err != nil {
		shared.LoggerFromContext(r.Context()).Error("Failed to check custom tracking domains", "error", err)
		return false
	}
	if !hasDomains {
		return true
	}
	trustedProxyNets := []netip.Prefix(nil)
	if h.ctx.Config != nil {
		trustedProxyNets = h.ctx.Config.GetTrustedProxyNetworks()
	}
	hostname := trackingRequestHostname(r, trustedProxyNets)
	if hostname == "" {
		return true
	}

	domain, err := h.ctx.Store.FindCustomTrackingDomainByHostname(r.Context(), hostname)
	if err != nil {
		shared.LoggerFromContext(r.Context()).Error("Failed to resolve custom tracking ingest host", "error", err, "hostname", hostname, "site_id", siteID)
		return false
	}
	if domain == nil {
		return true
	}
	if !database.CustomTrackingDomainIsActive(*domain) {
		shared.LoggerFromContext(r.Context()).Warn("Dropped ingest through inactive custom tracking domain", "hostname", hostname, "site_id", siteID)
		return false
	}

	teamID, err := h.ctx.Store.GetSiteTenantID(r.Context(), siteID)
	if err != nil {
		shared.LoggerFromContext(r.Context()).Error("Failed to resolve ingest site team for custom tracking host guard", "error", err, "hostname", hostname, "site_id", siteID)
		return false
	}
	if domain.TeamID != teamID {
		shared.LoggerFromContext(r.Context()).Warn("Dropped cross-team custom tracking domain ingest", "hostname", hostname, "site_id", siteID, "site_team_id", teamID, "domain_team_id", domain.TeamID)
		return false
	}
	return true
}

func trackingRequestHostname(r *http.Request, trustedProxies []netip.Prefix) string {
	if r == nil {
		return ""
	}
	if isTrustedTrackingProxyRequest(r, trustedProxies) && !trustsAllTrackingProxies(trustedProxies) {
		if host := forwardedTrackingHost(r.Header); host != "" {
			return normalizeTrackingRequestHost(host)
		}
	}
	return normalizeTrackingRequestHost(r.Host)
}

func normalizeTrackingRequestHost(host string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return ""
	}
	if parsedHost, _, err := net.SplitHostPort(host); err == nil {
		host = parsedHost
	}
	host = strings.Trim(host, "[]")
	return database.NormalizeCustomTrackingHostname(host)
}

func isTrustedTrackingProxyRequest(r *http.Request, trustedProxies []netip.Prefix) bool {
	directIP := shared.RemoteIPFromAddr(r.RemoteAddr)
	parsedDirectIP, ok := shared.ParseAddr(directIP)
	return ok && shared.IsTrustedProxy(parsedDirectIP, trustedProxies)
}

func trustsAllTrackingProxies(trustedProxies []netip.Prefix) bool {
	for _, prefix := range trustedProxies {
		if prefix.Bits() == 0 {
			return true
		}
	}
	return false
}

func forwardedTrackingHost(header http.Header) string {
	if host := firstTrackingHeaderToken(header.Values("X-Forwarded-Host")); host != "" {
		return host
	}

	for _, entry := range trackingHeaderTokens(header.Values("Forwarded")) {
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

func firstTrackingHeaderToken(values []string) string {
	tokens := trackingHeaderTokens(values)
	if len(tokens) == 0 {
		return ""
	}
	return tokens[0]
}

func trackingHeaderTokens(values []string) []string {
	tokens := make([]string, 0, len(values))
	for _, value := range values {
		for token := range strings.SplitSeq(value, ",") {
			token = strings.TrimSpace(token)
			if token != "" {
				tokens = append(tokens, token)
			}
		}
	}
	return tokens
}

func normalizeOriginHostname(host string) string {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(host)), "www.")
}
