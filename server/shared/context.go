package shared

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	hitai "hitkeep/ai"
	"hitkeep/auth"
	"hitkeep/blocking"
	"hitkeep/config"
	"hitkeep/database"
	"hitkeep/entitlements"
	"hitkeep/mailer"
	"hitkeep/oauth"
	"hitkeep/realtime"
	"hitkeep/searchconsole"
	"hitkeep/socialauth"
	"hitkeep/sso"
	"hitkeep/takeout"
	"hitkeep/webhooks"
)

type contextKey string

const UserIDKey contextKey = "user_id"
const PermissionKey contextKey = "permissions"
const APIClientAuthKey contextKey = "api_client_auth"
const AuthSessionKey contextKey = "auth_session"

type HandlerConfig struct {
	RequireAuth   bool
	InstancePerm  auth.Permission
	SitePerm      auth.Permission
	TeamCap       auth.Capability
	ActiveTeamCap auth.Capability
	AllowAPIKey   bool
	APIClientOnly bool
	HumanOnly     bool
	OAuthScope    string
	RateLimiter   *IPRateLimiter
}

type MessageProducer interface {
	// Publish takes ownership of body. Callers must not reuse its buffer.
	Publish(topic string, body []byte) error
	Ping() error
}

type WebhookEventEmitter interface {
	Emit(ctx context.Context, event webhooks.Event) (webhooks.Emission, error)
}

type ClusterState interface {
	IsLeader() bool
	GetLeaderAddr() string
}

// Context carries the server's shared dependencies. It is a plain container:
// policy and behavior belong to the packages the dependencies come from
// (see Limits), and request middleware lives in authn.go and authz.go.
type Context struct {
	Logger         *slog.Logger
	Store          *database.Store
	TenantStores   *database.TenantStoreManager
	Cluster        ClusterState
	Producer       MessageProducer
	Mailer         *mailer.Mailer
	Config         *config.Config
	Takeout        *takeout.TakeoutService
	Entitlements   entitlements.Provider
	IngestLimiter  *IPRateLimiter
	ApiLimiter     *IPRateLimiter
	AuthLimiter    *IPRateLimiter
	WebhookLimiter *IPRateLimiter
	AuthState      *AuthStateStore
	SearchConsole  searchconsole.Client
	SocialAuth     *socialauth.Client
	SSO            *sso.Client
	OAuthProvider  *oauth.Provider
	AI             hitai.Client
	Realtime       *realtime.Broker
	IPFilter       *blocking.IPFilter
	SpamFilter     *blocking.SpamFilter
	Webhooks       WebhookEventEmitter

	// Runtime system monitoring
	StartedAt                time.Time
	SystemCounters           *database.SystemCounter
	BackupStatus             *database.BackupStatusTracker
	ImportStageCleanupStatus *database.ImportStageCleanupStatusTracker
	MailTestTracker          *database.MailTestTracker
}

// A2AAvailable is shared by protocol execution and runtime discovery.
func (c *Context) A2AAvailable() bool {
	return c != nil && c.Config != nil && c.Config.AIEnabled && c.Store != nil && c.TenantStores != nil && c.OAuthProvider != nil && c.OAuthProvider.Ready() && (c.Cluster == nil || c.Cluster.IsLeader())
}

// AnalyticsStore resolves the tenant-specific store that holds analytics data for the given site.
// Analytics must never fall back to the control store: followers are expected to
// proxy stateful requests to the leader and an unavailable tenant data plane must
// fail closed.
func (c *Context) AnalyticsStore(ctx context.Context, siteID uuid.UUID) (*database.Store, error) {
	if c.TenantStores == nil {
		return nil, fmt.Errorf("tenant analytics data plane is unavailable")
	}

	store, _, err := c.TenantStores.ResolveSiteStore(ctx, siteID)
	if err != nil {
		return nil, fmt.Errorf("resolve analytics store for site %s: %w", siteID, err)
	}

	return store, nil
}

// Limits returns the managed-cloud limits policy service assembled from the
// context's live dependencies. Policy decisions live in the entitlements
// package; the context only carries the dependencies.
func (c *Context) Limits() *entitlements.Service {
	return entitlements.NewService(c.Store, c.Entitlements, c.Config)
}

// GetUserIDFromContext extracts the user ID from context (set by auth middleware).
func GetUserIDFromContext(r *http.Request) uuid.UUID {
	// First check PermissionContext (new RBAC).
	if val := r.Context().Value(PermissionKey); val != nil {
		if perms, ok := val.(PermissionContext); ok {
			return perms.UserID
		}
	}

	// Fallback to legacy UserIDKey.
	val := r.Context().Value(UserIDKey)
	if val == nil {
		return uuid.Nil
	}
	id, ok := val.(uuid.UUID)
	if !ok {
		return uuid.Nil
	}
	return id
}

// Handler wraps common middleware patterns.
func (c *Context) Handler(config HandlerConfig, fn http.HandlerFunc) http.HandlerFunc {
	handler := c.applyAccessChecks(config, fn)
	handler = c.applyAuthentication(config, handler)

	// Apply rate limiting.
	if config.RateLimiter != nil {
		handler = c.WithRateLimit(config.RateLimiter, handler)
	}

	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if c != nil {
			ctx = withLoggerIfAbsent(ctx, c.Logger)
		}
		handler(w, r.WithContext(ctx))
	}
}

func (c *Context) applyAccessChecks(config HandlerConfig, handler http.HandlerFunc) http.HandlerFunc {
	if config.SitePerm != "" {
		handler = c.RequirePermission(config.SitePerm)(handler)
	}

	if config.TeamCap != "" {
		handler = c.RequireTeamCapability(config.TeamCap)(handler)
	}
	if config.ActiveTeamCap != "" {
		handler = c.RequireActiveTeamCapability(config.ActiveTeamCap)(handler)
	}

	// Apply instance permission check if needed.
	if config.InstancePerm != "" {
		handler = c.RequirePermission(config.InstancePerm)(handler)
	}

	return handler
}

func (c *Context) applyAuthentication(config HandlerConfig, handler http.HandlerFunc) http.HandlerFunc {
	if config.HumanOnly {
		ordinary := c.RequireHumanAuth(handler)
		if config.OAuthScope != "" {
			return c.RequireActionOAuth(config.OAuthScope, handler, ordinary)
		}
		return ordinary
	}
	if config.APIClientOnly {
		return c.RequireAPIClientAuth(handler)
	}
	if config.requiresUserAuth() {
		ordinary := c.RequireAuth(config.allowsAPIKey(), handler)
		if config.OAuthScope != "" {
			return c.RequireActionOAuth(config.OAuthScope, handler, ordinary)
		}
		return ordinary
	}
	return handler
}

func (config HandlerConfig) requiresUserAuth() bool {
	return config.RequireAuth || config.InstancePerm != "" || config.SitePerm != "" || config.TeamCap != "" || config.ActiveTeamCap != "" || config.OAuthScope != ""
}

func (config HandlerConfig) allowsAPIKey() bool {
	if config.HumanOnly {
		return false
	}
	return config.AllowAPIKey || config.InstancePerm != "" || config.SitePerm != ""
}
