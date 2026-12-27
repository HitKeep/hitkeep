package config

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
)

type Config struct {
	HTTPAddr          string  `env:"HITKEEP_HTTP_ADDR"        default:":8080"                               desc:"HTTP listen address"                                    deprecated:"http"`
	DBPath            string  `env:"HITKEEP_DB_PATH"          default:"hitkeep.db"                          desc:"Database file path"                                     deprecated:"db"`
	BindAddr          string  `env:"HITKEEP_BIND_ADDR"        default:"0.0.0.0:7946"                       desc:"Address for cluster gossip"                             deprecated:"bind"`
	JoinAddr          string  `env:"HITKEEP_JOIN_ADDR"        default:""                                   desc:"Address of a peer to join"                              deprecated:"join"`
	IngestRateLimit   float64 `env:"HITKEEP_INGEST_RATE_LIMIT" default:"20"                                desc:"Ingest rate limit"                                      deprecated:"ingest-rate"`
	ApiRateLimit      float64 `env:"HITKEEP_API_RATE_LIMIT"    default:"10"                                desc:"API rate limit"                                         deprecated:"api-rate"`
	AuthRateLimit     float64 `env:"HITKEEP_AUTH_RATE_LIMIT"   default:"2"                                 desc:"Auth rate limit"                                        deprecated:"auth-rate"`
	WebhookRateLimit  float64 `env:"HITKEEP_WEBHOOK_RATE_LIMIT" default:"30"                               desc:"Webhook rate limit"                                     deprecated:"webhook-rate"`
	DataRetentionDays int     `env:"HITKEEP_DATA_RETENTION_DAYS" default:"365"                             desc:"Default data retention in days"                         deprecated:"retention-days"`
	NodeName          string  `env:"HITKEEP_NODE_NAME"         default:""                                  docdefault:"hostname-timestamp" desc:"Unique node name"                                       deprecated:"name"`

	DuckDBMemoryLimit           string `env:"HITKEEP_DUCKDB_MEMORY_LIMIT" default:"" docdefault:"derived" desc:"DuckDB memory limit per database (e.g. 2GB); empty derives a container-aware default, 'none' keeps the DuckDB default of 80% of system RAM"`
	DuckDBThreads               int    `env:"HITKEEP_DUCKDB_THREADS"      default:"0" docdefault:"GOMAXPROCS" desc:"DuckDB threads per database; 0 derives the default from GOMAXPROCS"`
	DBCompactOnStart            bool   `env:"HITKEEP_DB_COMPACT_ON_START" default:"true" desc:"Rewrite fragmented database files on startup and tenant open to return space freed by retention and deletes to the operating system"`
	DBAutoRecover               bool   `env:"HITKEEP_DB_AUTO_RECOVER" default:"true" desc:"Automatically recover recognized DuckDB non-unique index invalidations after creating a local recovery bundle"`
	DBAutoRecoverWAL            bool   `env:"HITKEEP_DB_AUTO_RECOVER_WAL" default:"false" desc:"After retaining a recovery bundle, automatically bypass a recognized non-migration WAL and accept loss of WAL-only changes"`
	DBCheckpointIntervalMinutes int    `env:"HITKEEP_DB_CHECKPOINT_INTERVAL" default:"5" desc:"Minutes between periodic DuckDB checkpoints; 0 disables periodic checkpoints"`
	DBRecoveryPath              string `env:"HITKEEP_DB_RECOVERY_PATH" default:"" docdefault:"<data-path>/recovery" desc:"Directory for permission-restricted DuckDB recovery bundles; defaults to <data-path>/recovery"`

	DataPath       string `env:"HITKEEP_DATA_PATH"          default:"data"           desc:"Local writable base directory for per-tenant database files"`
	ArchivePath    string `env:"HITKEEP_ARCHIVE_PATH"       default:"archive"        desc:"Data archive path"`
	PublicURL      string `env:"HITKEEP_PUBLIC_URL"         default:"http://localhost:8080" desc:"Public URL" sensitive:"url"`
	LogLevel       string `env:"HITKEEP_LOG_LEVEL"          default:"info"           desc:"Log level (debug/info/warn/error)"`
	JWTSecret      string `env:"HITKEEP_JWT_SECRET"         default:""               docdefault:"randomly generated" desc:"Secret key for JWT"                                                     sensitive:"redact"`
	Healthcheck    bool   `flag:"healthcheck"               default:"false"          desc:"Run as healthcheck client"`
	TrustedProxies string `env:"HITKEEP_TRUSTED_PROXIES"    default:""               desc:"Trusted proxy CIDRs for X-Forwarded-For (comma-separated, empty trusts none, * trusts all)"`

	NSQTCPAddress  string `env:"HITKEEP_NSQ_TCP_ADDRESS"  default:"127.0.0.1:4150" desc:"Internal NSQ TCP"`
	NSQHTTPAddress string `env:"HITKEEP_NSQ_HTTP_ADDRESS" default:"127.0.0.1:4151" desc:"Internal NSQ HTTP"`

	ApiBurst                  int `env:"HITKEEP_API_BURST"                  default:"20"    desc:"API burst"`
	AuthBurst                 int `env:"HITKEEP_AUTH_BURST"                 default:"5"     desc:"Auth burst"`
	IngestBurst               int `env:"HITKEEP_INGEST_BURST"               default:"40"    desc:"Ingest burst"`
	WebhookBurst              int `env:"HITKEEP_WEBHOOK_BURST"              default:"60"    desc:"Webhook burst"`
	AuthRememberMeDays        int `env:"HITKEEP_AUTH_REMEMBER_ME_DAYS"      default:"30"    desc:"Remember-me session lifetime in days"`
	AuthSessionMinutes        int `env:"HITKEEP_AUTH_SESSION_MINUTES"       default:"15"    desc:"Authenticated dashboard session lifetime in minutes"`
	AuthSessionWarningSeconds int `env:"HITKEEP_AUTH_SESSION_WARNING_SECONDS" default:"120" desc:"Seconds before session expiry to warn users"`

	PasskeyAndroidPackageName        string `env:"HITKEEP_PASSKEY_ANDROID_PACKAGE_NAME" default:"" desc:"Android release application ID associated with this instance for native passkeys; requires explicit certificate fingerprints and Digital Asset Links"`
	PasskeyAndroidSHA256Fingerprints string `env:"HITKEEP_PASSKEY_ANDROID_SHA256_FINGERPRINTS" default:"" desc:"Comma-separated Android release app-signing certificate SHA-256 fingerprints (32 colon-separated hexadecimal bytes); empty disables native Android passkeys"`

	SocialGoogleClientID          string `env:"HITKEEP_SOCIAL_GOOGLE_CLIENT_ID"       default:""       desc:"Google social sign-in OAuth client ID"`
	SocialGoogleClientSecret      string `env:"HITKEEP_SOCIAL_GOOGLE_CLIENT_SECRET"   default:""       desc:"Google social sign-in OAuth client secret" sensitive:"redact"`
	SocialGitHubClientID          string `env:"HITKEEP_SOCIAL_GITHUB_CLIENT_ID"       default:""       desc:"GitHub social sign-in OAuth client ID"`
	SocialGitHubClientSecret      string `env:"HITKEEP_SOCIAL_GITHUB_CLIENT_SECRET"   default:""       desc:"GitHub social sign-in OAuth client secret" sensitive:"redact"`
	SocialMicrosoftClientID       string `env:"HITKEEP_SOCIAL_MICROSOFT_CLIENT_ID"    default:""       desc:"Microsoft social sign-in OAuth client ID"`
	SocialMicrosoftClientSecret   string `env:"HITKEEP_SOCIAL_MICROSOFT_CLIENT_SECRET" default:""     desc:"Microsoft social sign-in OAuth client secret" sensitive:"redact"`
	SocialMicrosoftTenant         string `env:"HITKEEP_SOCIAL_MICROSOFT_TENANT"       default:"common" desc:"Microsoft tenant selector: common, organizations, consumers, or tenant UUID"`
	SocialAppleClientID           string `env:"HITKEEP_SOCIAL_APPLE_CLIENT_ID" default:"" desc:"Apple Sign in Services ID"`
	SocialAppleClientSecret       string `env:"HITKEEP_SOCIAL_APPLE_CLIENT_SECRET" default:"" desc:"Externally signed rotating Apple client-secret JWT" sensitive:"redact"`
	SocialAppleTokenEncryptionKey string `env:"HITKEEP_SOCIAL_APPLE_TOKEN_ENCRYPTION_KEY" default:"" desc:"Stable Apple refresh-token encryption secret of at least 32 bytes; retain across client-secret rotation" sensitive:"redact"`
	SocialSignupEnabled           bool   `env:"HITKEEP_SOCIAL_SIGNUP_ENABLED"         default:"false"  desc:"Enable managed-cloud account creation through configured social providers"`

	MailDriver             string `env:"HITKEEP_MAIL_DRIVER"              default:"smtp"     desc:"Mail driver"`
	MailEncryption         string `env:"HITKEEP_MAIL_ENCRYPTION"          default:"tls"      desc:"Mail encryption"`
	MailInsecureSkipVerify bool   `env:"HITKEEP_MAIL_INSECURE_SKIP_VERIFY" default:"false"   desc:"Disable Cert validation"`
	MailHost               string `env:"HITKEEP_MAIL_HOST"                default:""         desc:"SMTP Host"`
	MailPort               int    `env:"HITKEEP_MAIL_PORT"                default:"587"      desc:"SMTP Port"`
	MailUsername           string `env:"HITKEEP_MAIL_USERNAME"            default:""         desc:"SMTP Username"`
	MailPassword           string `env:"HITKEEP_MAIL_PASSWORD"            default:""         desc:"SMTP Password"                                            sensitive:"redact"`
	MailFromAddress        string `env:"HITKEEP_MAIL_FROM_ADDRESS"        default:"hitkeep@localhost" desc:"From Email"`
	MailFromName           string `env:"HITKEEP_MAIL_FROM_NAME"           default:"HitKeep"  desc:"From Name"`
	MailContactURL         string `env:"HITKEEP_MAIL_CONTACT_URL" default:"" desc:"Public HTTPS contact URL for the email footer" sensitive:"url"`
	MailImprintURL         string `env:"HITKEEP_MAIL_IMPRINT_URL" default:"" desc:"Public HTTPS imprint URL for the email footer" sensitive:"url"`
	MailPrivacyURL         string `env:"HITKEEP_MAIL_PRIVACY_URL" default:"" desc:"Public HTTPS privacy URL for the email footer" sensitive:"url"`

	SpamFilterAutoUpdate        bool   `env:"HITKEEP_SPAM_FILTER_AUTO_UPDATE"         default:"false" desc:"Automatically refresh OSS spam filter feeds on the leader node (disabled by default for airgapped/offline installs)"`
	SpamFilterPath              string `env:"HITKEEP_SPAM_FILTER_PATH"                 default:""     desc:"Path to cached spam filter data (defaults to <data-path>/spam-filter.json)"`
	SpamFilterUpdateIntervalMin int    `env:"HITKEEP_SPAM_FILTER_UPDATE_INTERVAL"      default:"1440" desc:"Minutes between OSS spam filter feed refreshes"`

	ImportMaxStageBytes      int    `env:"HITKEEP_IMPORT_MAX_STAGE_BYTES"        default:"107374182400" desc:"Maximum staged import upload size in bytes"`
	ImportStageRetentionDays int    `env:"HITKEEP_IMPORT_STAGE_RETENTION_DAYS" default:"7"            desc:"Days to keep stale staged import upload files; 0 disables import staging cleanup"`
	ImportAPIURL             string `env:"HITKEEP_API_URL"                      default:""             desc:"Base URL used by the offline import client; falls back to public-url" sensitive:"url" deprecatedenv:"HITKEEP_URL"`
	ImportAPIToken           string `env:"HITKEEP_API_TOKEN"                    default:""             desc:"API client token used by the offline import client" sensitive:"redact"`

	WebhookAllowDevelopmentTargets bool `env:"HITKEEP_WEBHOOK_ALLOW_DEVELOPMENT_TARGETS" default:"false" desc:"Allow HTTP and private webhook destinations for explicit development/self-host testing"`
	WebhookDeliveryTimeoutSeconds  int  `env:"HITKEEP_WEBHOOK_DELIVERY_TIMEOUT"           default:"10"    desc:"Outbound webhook request timeout in seconds"`
	WebhookDeliveryConcurrency     int  `env:"HITKEEP_WEBHOOK_DELIVERY_CONCURRENCY"       default:"8"     desc:"Maximum concurrent outbound webhook deliveries"`
	WebhookPerEndpointConcurrency  int  `env:"HITKEEP_WEBHOOK_PER_ENDPOINT_CONCURRENCY"   default:"1"     desc:"Maximum concurrent deliveries for one webhook"`
	WebhookMaxAttempts             int  `env:"HITKEEP_WEBHOOK_MAX_ATTEMPTS"               default:"6"     desc:"Maximum outbound webhook delivery attempts"`
	WebhookRetryBaseSeconds        int  `env:"HITKEEP_WEBHOOK_RETRY_BASE_SECONDS"          default:"30"    desc:"Initial outbound webhook retry delay in seconds"`
	WebhookRetryMaxSeconds         int  `env:"HITKEEP_WEBHOOK_RETRY_MAX_SECONDS"           default:"21600" desc:"Maximum outbound webhook retry delay in seconds"`
	WebhookRetentionDays           int  `env:"HITKEEP_WEBHOOK_RETENTION_DAYS"             default:"30"    desc:"Days to retain webhook delivery logs"`
	WebhookSweepSeconds            int  `env:"HITKEEP_WEBHOOK_SWEEP_SECONDS"              default:"30"    desc:"Seconds between pending webhook delivery recovery sweeps"`

	GoogleSearchConsoleClientID     string `env:"HITKEEP_GOOGLE_SEARCH_CONSOLE_CLIENT_ID"     default:"" desc:"Google Search Console OAuth client ID"`
	GoogleSearchConsoleClientSecret string `env:"HITKEEP_GOOGLE_SEARCH_CONSOLE_CLIENT_SECRET" default:"" desc:"Google Search Console OAuth client secret" sensitive:"redact"`
	GoogleSearchConsoleRedirectURL  string `env:"HITKEEP_GOOGLE_SEARCH_CONSOLE_REDIRECT_URL"  default:"" desc:"Google Search Console OAuth callback URL override" sensitive:"url"`

	GoogleAnalyticsClientID     string `env:"HITKEEP_GOOGLE_ANALYTICS_CLIENT_ID"     default:"" desc:"Google Analytics (GA4) OAuth client ID (defaults to Google Search Console OAuth client when unset)"`
	GoogleAnalyticsClientSecret string `env:"HITKEEP_GOOGLE_ANALYTICS_CLIENT_SECRET" default:"" desc:"Google Analytics (GA4) OAuth client secret (defaults to Google Search Console OAuth client when unset)" sensitive:"redact"`
	GoogleAnalyticsRedirectURL  string `env:"HITKEEP_GOOGLE_ANALYTICS_REDIRECT_URL"  default:"" desc:"Google Analytics (GA4) OAuth callback URL override" sensitive:"url"`

	BackupPath            string `env:"HITKEEP_BACKUP_PATH"      default:""   desc:"Backup snapshot destination (local directory or s3://); live databases remain on the local data path" sensitive:"url"`
	BackupIntervalMinutes int    `env:"HITKEEP_BACKUP_INTERVAL"  default:"60" desc:"Minutes between backups"`
	BackupRetentionCount  int    `env:"HITKEEP_BACKUP_RETENTION" default:"24" desc:"Number of backup snapshots to keep"`

	S3AccessKeyID     string `env:"HITKEEP_S3_ACCESS_KEY_ID"     default:""         desc:"S3 access key ID (static credentials)"                  sensitive:"mask"`
	S3SecretAccessKey string `env:"HITKEEP_S3_SECRET_ACCESS_KEY" default:""         desc:"S3 secret access key (static credentials)"              sensitive:"redact"`
	S3SessionToken    string `env:"HITKEEP_S3_SESSION_TOKEN"     default:""         desc:"S3 session token (STS temporary credentials)"           sensitive:"redact"`
	S3Region          string `env:"HITKEEP_S3_REGION"            default:"us-east-1" desc:"S3 region"`
	S3Endpoint        string `env:"HITKEEP_S3_ENDPOINT"          default:""         desc:"S3 custom endpoint (MinIO, R2, Spaces)" sensitive:"url"`
	S3URLStyle        string `env:"HITKEEP_S3_URL_STYLE"         default:""         desc:"S3 URL style: path or vhost"`
	S3UseSSL          bool   `env:"HITKEEP_S3_USE_SSL"           default:"true"     desc:"S3 use SSL (set false for local MinIO over HTTP)"`

	OAuthClients string `env:"HITKEEP_OAUTH_CLIENTS" default:"[]" desc:"Pre-registered public OAuth clients as a JSON array with exact redirect URIs; client secrets are not supported" sensitive:"redact"`

	MCPEnabled          bool   `env:"HITKEEP_MCP_ENABLED"            default:"false"  desc:"Enable the optional leader-only MCP server"`
	MCPPath             string `env:"HITKEEP_MCP_PATH"               default:"/mcp"   desc:"MCP server HTTP path on the main HitKeep HTTP server"`
	MCPMaxRangeDays     int    `env:"HITKEEP_MCP_MAX_RANGE_DAYS"     default:"366"    desc:"Maximum analytics date range in days for MCP tools"`
	MCPDocsEnabled      bool   `env:"HITKEEP_MCP_DOCS_ENABLED"       default:"true"   desc:"Enable MCP and Ask AI tools and resources that read official HitKeep docs"`
	MCPDocsURL          string `env:"HITKEEP_MCP_DOCS_URL"           default:"https://hitkeep.com" desc:"Base URL for official HitKeep docs used by MCP docs tools" sensitive:"url"`
	MCPDocsCacheMinutes int    `env:"HITKEEP_MCP_DOCS_CACHE_MINUTES" default:"60"     desc:"Minutes to cache fetched docs for MCP tools"`

	CustomTrackingDNSTarget string `env:"HITKEEP_CUSTOM_TRACKING_DNS_TARGET" default:""         desc:"DNS host or IP custom tracking domains must point at; defaults to public URL host"`
	CustomTrackingTLSMode   string `env:"HITKEEP_CUSTOM_TRACKING_TLS_MODE"   default:"external" desc:"TLS mode for custom tracking domains: external or caddy-on-demand"`
	CaddyTLSAskToken        string `env:"HITKEEP_CADDY_TLS_ASK_TOKEN"        default:""         desc:"Bearer-free path token for Caddy on-demand TLS ask endpoint" sensitive:"redact"`

	AIEnabled             bool   `env:"HITKEEP_AI_ENABLED"             default:"false" desc:"Enable optional AI-powered product features"`
	AskAIEnabled          bool   `env:"HITKEEP_ASK_AI_ENABLED"         default:"false" desc:"Enable the optional dashboard Ask AI assistant; requires HITKEEP_AI_ENABLED and a configured AI model"`
	AIProvider            string `env:"HITKEEP_AI_PROVIDER"            default:""      desc:"AI provider key supported by HitKeep's GoAI router"`
	AIModel               string `env:"HITKEEP_AI_MODEL"               default:""      desc:"AI model identifier for the configured provider"`
	AIBaseURL             string `env:"HITKEEP_AI_BASE_URL"            default:""      desc:"Optional explicit AI provider or gateway base URL" sensitive:"url"`
	AIRegion              string `env:"HITKEEP_AI_REGION"              default:""      desc:"Optional explicit AI provider region override"`
	AIAPIKey              string `env:"HITKEEP_AI_API_KEY"             default:""      desc:"Optional explicit AI provider API key, bearer token, or gateway key; provider-native goAI env vars are preferred" sensitive:"redact"`
	AITimeoutSeconds      int    `env:"HITKEEP_AI_TIMEOUT_SECONDS"     default:"30"    desc:"AI provider request timeout in seconds"`
	AIRequestLimit        int    `env:"HITKEEP_AI_REQUEST_LIMIT"       default:"100"   desc:"Maximum AI requests per budget window; 0 disables local request cap"`
	AITokenLimit          int    `env:"HITKEEP_AI_TOKEN_LIMIT"         default:"100000" desc:"Maximum AI tokens per budget window; 0 disables local token cap"`
	AIBudgetWindowMinutes int    `env:"HITKEEP_AI_BUDGET_WINDOW"       default:"1440"  desc:"AI local budget window in minutes"`

	CloudHosted                        bool   `env:"HITKEEP_CLOUD_HOSTED"                   default:"true"  desc:"Enable managed cloud runtime surfaces"                              cloud:"true"`
	CloudSignupEnabled                 bool   `env:"HITKEEP_CLOUD_SIGNUP_ENABLED"           default:"false" desc:"Enable hosted self-serve onboarding surfaces"                      cloud:"true"`
	CloudJurisdiction                  string `env:"HITKEEP_CLOUD_JURISDICTION"             default:""      desc:"Managed cloud jurisdiction label"                                   cloud:"true"`
	CloudRegion                        string `env:"HITKEEP_CLOUD_REGION"                   default:""      desc:"Managed cloud region label"                                        cloud:"true"`
	CloudDPAFile                       string `env:"HITKEEP_CLOUD_DPA_FILE" default:"" desc:"Private regional JSON file containing the version, edition date, processor details and localized Cloud DPA terms" cloud:"true"`
	CloudUpgradeURL                    string `env:"HITKEEP_CLOUD_UPGRADE_URL"              default:""      desc:"Managed cloud upgrade URL"                                         cloud:"true"`
	CloudSupportURL                    string `env:"HITKEEP_CLOUD_SUPPORT_URL"              default:""      desc:"Managed cloud support URL"                                         cloud:"true"`
	CloudPlanCode                      string `env:"HITKEEP_CLOUD_PLAN_CODE"                default:"free"  desc:"Managed cloud plan code"                                           cloud:"true"`
	CloudPlanName                      string `env:"HITKEEP_CLOUD_PLAN_NAME"                default:"Free"  desc:"Managed cloud plan name"                                           cloud:"true"`
	CloudMaxTeams                      int    `env:"HITKEEP_CLOUD_MAX_TEAMS"                default:"1"     desc:"Managed cloud max teams per user"                                  cloud:"true"`
	CloudMaxSitesPerTeam               int    `env:"HITKEEP_CLOUD_MAX_SITES_PER_TEAM"       default:"3"     desc:"Managed cloud max sites per team"                                  cloud:"true"`
	CloudMaxRetentionDays              int    `env:"HITKEEP_CLOUD_MAX_RETENTION_DAYS"       default:"60"    desc:"Managed cloud max retention days"                                  cloud:"true"`
	CloudMaxTeamMembers                int    `env:"HITKEEP_CLOUD_MAX_TEAM_MEMBERS"         default:"3"     desc:"Managed cloud max members per team"                                cloud:"true"`
	CloudAllowSSO                      bool   `env:"HITKEEP_CLOUD_ALLOW_SSO"                default:"false" desc:"Managed cloud SSO entitlement"                                     cloud:"true"`
	CloudAllowCustomBranding           bool   `env:"HITKEEP_CLOUD_ALLOW_CUSTOM_BRANDING"    default:"false" desc:"Managed cloud custom branding entitlement"                          cloud:"true"`
	StripeSecretKey                    string `env:"HITKEEP_STRIPE_SECRET_KEY"              default:""      desc:"Stripe secret key for managed cloud billing"                       cloud:"true" sensitive:"redact"`
	StripePublishableKey               string `env:"HITKEEP_STRIPE_PUBLISHABLE_KEY"         default:""      desc:"Stripe publishable key for managed cloud billing"                  cloud:"true" sensitive:"redact"`
	StripeWebhookSecret                string `env:"HITKEEP_STRIPE_WEBHOOK_SECRET"          default:""      desc:"Stripe webhook signing secret for managed cloud billing"           cloud:"true" sensitive:"redact"`
	StripePromotionCouponID            string `env:"HITKEEP_STRIPE_PROMOTION_COUPON_ID" default:"" desc:"Optional Stripe coupon for customer-entered, once-per-customer discounts" cloud:"true"`
	StripePaymentMethodConfigurationID string `env:"HITKEEP_STRIPE_PAYMENT_METHOD_CONFIGURATION_ID" default:"" desc:"Stripe payment method configuration for cloud checkout" cloud:"true"`
	StripePortalConfigurationID        string `env:"HITKEEP_STRIPE_PORTAL_CONFIGURATION_ID" default:""   desc:"Stripe customer portal configuration ID for managed cloud billing" cloud:"true"`
	StripePriceProMonthly              string `env:"HITKEEP_STRIPE_PRICE_PRO_MONTHLY"       default:""      desc:"Stripe monthly recurring price ID for the Pro plan"               cloud:"true"`
	StripePriceBusinessMonthly         string `env:"HITKEEP_STRIPE_PRICE_BUSINESS_MONTHLY" default:""     desc:"Stripe monthly recurring price ID for the Business plan"          cloud:"true"`
	StripePriceProAnnual               string `env:"HITKEEP_STRIPE_PRICE_PRO_ANNUAL"        default:""      desc:"Stripe annual recurring price ID for the Pro plan"                cloud:"true"`
	StripePriceBusinessAnnual          string `env:"HITKEEP_STRIPE_PRICE_BUSINESS_ANNUAL"   default:""      desc:"Stripe annual recurring price ID for the Business plan"           cloud:"true"`
	CloudCheckoutSuccessURL            string `env:"HITKEEP_CLOUD_CHECKOUT_SUCCESS_URL"     default:""      desc:"Managed cloud checkout success URL override"                      cloud:"true"`
	CloudCheckoutCancelURL             string `env:"HITKEEP_CLOUD_CHECKOUT_CANCEL_URL"      default:""      desc:"Managed cloud checkout cancel URL override"                       cloud:"true"`

	Version          string
	trustedProxyNets []netip.Prefix
	generatedJWTKey  bool
}

// GoogleAnalyticsOAuthCredentials returns the configured GA4 OAuth client pair,
// falling back to the Google Search Console OAuth client when dedicated GA4
// credentials are not set.
func (c *Config) GoogleAnalyticsOAuthCredentials() (string, string) {
	if c == nil {
		return "", ""
	}
	if id, secret := strings.TrimSpace(c.GoogleAnalyticsClientID), strings.TrimSpace(c.GoogleAnalyticsClientSecret); id != "" && secret != "" {
		return id, secret
	}
	if id, secret := strings.TrimSpace(c.GoogleSearchConsoleClientID), strings.TrimSpace(c.GoogleSearchConsoleClientSecret); id != "" && secret != "" {
		return id, secret
	}
	return "", ""
}

// PersistentJWTSecret excludes startup-generated keys and short secrets from
// encryption of credentials that must remain readable after a restart.
func (c *Config) PersistentJWTSecret() string {
	if c == nil || c.generatedJWTKey || len(strings.TrimSpace(c.JWTSecret)) < 32 {
		return ""
	}
	return strings.TrimSpace(c.JWTSecret)
}

func (c *Config) GetTrustedProxyNetworks() []netip.Prefix {
	if c == nil {
		return nil
	}
	return c.trustedProxyNets
}

// ProxyTrust reports whether a CIDR trusts this peer and whether a wildcard
// applies to its address family, regardless of prefix order.
func ProxyTrust(ip netip.Addr, networks []netip.Prefix) (trusted, wildcard bool) {
	ip = ip.Unmap()
	for _, network := range networks {
		if network.Contains(ip) {
			if network.Bits() == 0 {
				return true, true
			}
			trusted = true
		}
	}
	return trusted, false
}

func (c *Config) IsTrustedProxy(ip netip.Addr) bool {
	trusted, _ := ProxyTrust(ip, c.GetTrustedProxyNetworks())
	return trusted
}

func (c *Config) IsExplicitTrustedProxy(ip netip.Addr) bool {
	trusted, wildcard := ProxyTrust(ip, c.GetTrustedProxyNetworks())
	return trusted && !wildcard
}

func (c *Config) AuthSessionDuration() time.Duration {
	if c.AuthSessionMinutes <= 0 {
		return 15 * time.Minute
	}
	return time.Duration(c.AuthSessionMinutes) * time.Minute
}

func (c *Config) AuthSessionWarningDuration() time.Duration {
	if c.AuthSessionWarningSeconds <= 0 {
		return 2 * time.Minute
	}
	return time.Duration(c.AuthSessionWarningSeconds) * time.Second
}

func (c *Config) AuthRememberMeDuration() time.Duration {
	if c.AuthRememberMeDays <= 0 {
		return 30 * 24 * time.Hour
	}
	return time.Duration(c.AuthRememberMeDays) * 24 * time.Hour
}

func flagName(envKey string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(envKey, "HITKEEP_")), "_", "-")
}

func normalizeConfig(conf *Config, logger *slog.Logger) {
	if conf.JWTSecret == "" {
		conf.generatedJWTKey = true
		bytes := make([]byte, 32)
		if _, err := rand.Read(bytes); err == nil {
			conf.JWTSecret = hex.EncodeToString(bytes)
		} else {
			conf.JWTSecret = fmt.Sprintf("fallback-secret-%d", time.Now().UnixNano())
		}
	}

	if conf.NodeName == "" {
		hostname, _ := os.Hostname()
		conf.NodeName = fmt.Sprintf("%s-%d", hostname, time.Now().UnixNano())
	}

	if conf.TrustedProxies != "" {
		conf.trustedProxyNets = parseTrustedProxies(conf.TrustedProxies, logger)
		if len(conf.trustedProxyNets) > 0 {
			logger.Debug("Loaded trusted proxy networks", "count", len(conf.trustedProxyNets))
		}
	}

	resolveDuckDBDefaults(conf)
	normalizeDatabaseRecoveryConfig(conf)

	NormalizeMCPConfig(conf, logger)
	normalizeAuthSessionConfig(conf)
	normalizeCustomTrackingConfig(conf)
}

func normalizeDatabaseRecoveryConfig(conf *Config) {
	if conf.DBCheckpointIntervalMinutes < 0 {
		conf.DBCheckpointIntervalMinutes = 0
	}
	conf.DBRecoveryPath = strings.TrimSpace(conf.DBRecoveryPath)
	if conf.DBRecoveryPath == "" {
		conf.DBRecoveryPath = filepath.Join(conf.DataPath, "recovery")
	}
}

func normalizeAuthSessionConfig(conf *Config) {
	if conf.AuthSessionMinutes <= 0 {
		conf.AuthSessionMinutes = 15
	}
	if conf.AuthRememberMeDays <= 0 {
		conf.AuthRememberMeDays = 30
	}
	if conf.AuthSessionWarningSeconds < 20 {
		conf.AuthSessionWarningSeconds = 20
	}

	maxWarningSeconds := max(int((time.Duration(conf.AuthSessionMinutes) * time.Minute / 2).Seconds()), 20)
	if conf.AuthSessionWarningSeconds >= conf.AuthSessionMinutes*60 {
		conf.AuthSessionWarningSeconds = maxWarningSeconds
	}
}

func NormalizeMCPConfig(conf *Config, logger *slog.Logger) {
	conf.MCPPath = strings.TrimSpace(conf.MCPPath)
	if conf.MCPPath == "" || conf.MCPPath == "/" {
		conf.MCPPath = "/mcp"
	}
	if !strings.HasPrefix(conf.MCPPath, "/") {
		conf.MCPPath = "/" + conf.MCPPath
	}

	if conf.MCPMaxRangeDays <= 0 {
		conf.MCPMaxRangeDays = 366
	}
	if conf.MCPDocsCacheMinutes <= 0 {
		conf.MCPDocsCacheMinutes = 60
	}

	docsURL := strings.TrimRight(strings.TrimSpace(conf.MCPDocsURL), "/")
	parsed, err := url.Parse(docsURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		logger.Warn("Invalid MCP docs URL, using default")
		docsURL = "https://hitkeep.com"
	}
	conf.MCPDocsURL = docsURL
}

func normalizeCustomTrackingConfig(conf *Config) {
	mode := strings.ToLower(strings.TrimSpace(conf.CustomTrackingTLSMode))
	switch mode {
	case "caddy-on-demand":
		conf.CustomTrackingTLSMode = mode
	default:
		conf.CustomTrackingTLSMode = "external"
	}
}

// SpamFilterCachePath returns the configured spam filter cache or its data-path default.
func (c *Config) SpamFilterCachePath() string {
	if c.SpamFilterPath != "" {
		return c.SpamFilterPath
	}
	return c.DataPath + "/spam-filter.json"
}

func (c *Config) CustomTrackingDNSTargetValue() string {
	if target := normalizeCustomTrackingDNSTarget(c.CustomTrackingDNSTarget); target != "" {
		return target
	}
	if publicHost := publicURLHost(c.PublicURL); publicHost != "" {
		return publicHost
	}
	return ""
}

func normalizeCustomTrackingDNSTarget(value string) string {
	raw := strings.TrimSpace(value)
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "://") {
		if parsed, err := url.Parse(raw); err == nil {
			raw = parsed.Hostname()
		}
	}
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
}

func publicURLHost(value string) string {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(parsed.Hostname())), ".")
}

func parseTrustedProxies(cidrs string, logger *slog.Logger) []netip.Prefix {
	if cidrs == "" {
		return nil
	}
	parts := strings.Split(cidrs, ",")
	networks := make([]netip.Prefix, 0, len(parts))
	for _, cidr := range parts {
		cidr = strings.TrimSpace(cidr)
		if cidr == "" {
			continue
		}
		if cidr == "*" {
			networks = []netip.Prefix{netip.PrefixFrom(netip.IPv4Unspecified(), 0), netip.PrefixFrom(netip.IPv6Unspecified(), 0)}
			break
		}
		network, err := netip.ParsePrefix(cidr)
		if err != nil {
			logger.Warn("Invalid trusted proxy CIDR, skipping", "cidr", cidr, "error", err)
			continue
		}
		networks = append(networks, network.Masked())
	}
	if slices.ContainsFunc(networks, func(p netip.Prefix) bool { return p.Bits() == 0 }) {
		logger.Warn("Wildcard trusted proxy CIDR allows any peer in that address family to supply X-Forwarded-For")
	}
	return networks
}

func maskKey(s string) string {
	if len(s) <= 4 {
		return "****"
	}
	return s[:4] + "****"
}

func (c *Config) LogValue() slog.Value {
	v := reflect.ValueOf(c).Elem()
	t := v.Type()
	attrs := make([]slog.Attr, 0, t.NumField())
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() || f.Tag.Get("cloud") == "true" {
			continue
		}
		kind := f.Tag.Get("sensitive")
		name := f.Name
		fv := v.Field(i)
		switch fv.Kind() { //nolint:exhaustive // only handling config-relevant kinds
		case reflect.String:
			s := fv.String()
			switch kind {
			case "redact":
				if s == "" {
					attrs = append(attrs, slog.String(name, ""))
				} else {
					attrs = append(attrs, slog.String(name, "[redacted]"))
				}
			case "mask":
				attrs = append(attrs, slog.String(name, maskKey(s)))
			case "url":
				attrs = append(attrs, slog.String(name, redactURLForLog(s)))
			default:
				attrs = append(attrs, slog.String(name, s))
			}
		case reflect.Int:
			attrs = append(attrs, slog.Int64(name, fv.Int()))
		case reflect.Bool:
			attrs = append(attrs, slog.Bool(name, fv.Bool()))
		case reflect.Float64:
			attrs = append(attrs, slog.Float64(name, fv.Float()))
		}
	}
	return slog.GroupValue(attrs...)
}

// BackupPathForDisplay removes private URL fields without escaping local paths.
func BackupPathForDisplay(value string) string {
	if !strings.Contains(value, "://") {
		return value
	}
	return redactURLForLog(strings.TrimSpace(value))
}

func redactURLForLog(value string) string {
	if strings.TrimSpace(value) == "" {
		return ""
	}
	u, err := url.Parse(value)
	if err != nil {
		return "[redacted]"
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}
