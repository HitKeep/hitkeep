package api

import (
	"strconv"
	"time"

	"github.com/google/uuid"

	json "hitkeep/jsonapi"
)

type DateOnly time.Time

func NewDateOnly(value time.Time) DateOnly {
	return DateOnly(dateOnlyTime(value))
}

func NewDateOnlyPtr(value *time.Time) *DateOnly {
	if value == nil {
		return nil
	}
	date := NewDateOnly(*value)
	return &date
}

func (d DateOnly) MarshalJSON() ([]byte, error) {
	return []byte(strconv.Quote(time.Time(d).UTC().Format(time.DateOnly))), nil
}

func (d *DateOnly) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		return nil
	}
	value, err := strconv.Unquote(string(data))
	if err != nil {
		return err
	}
	parsed, err := time.Parse(time.DateOnly, value)
	if err != nil {
		return err
	}
	*d = DateOnly(parsed)
	return nil
}

func dateOnlyTime(value time.Time) time.Time {
	year, month, day := value.UTC().Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

type Hit struct {
	ID             uuid.UUID  `json:"id"`
	SiteID         uuid.UUID  `json:"site_id"`
	SessionID      uuid.UUID  `json:"session_id"`
	PageID         uuid.UUID  `json:"page_id"`
	Timestamp      time.Time  `json:"timestamp"`
	Path           string     `json:"path"`
	Hostname       *string    `json:"hostname"`
	Referrer       *string    `json:"referrer"`
	UserAgent      *string    `json:"user_agent"`
	DeviceType     *string    `json:"device_type,omitzero"`
	Browser        *string    `json:"browser,omitzero"`
	ViewportWidth  *int       `json:"viewport_width"`
	ViewportHeight *int       `json:"viewport_height"`
	ScreenWidth    *int       `json:"screen_width"`
	ScreenHeight   *int       `json:"screen_height"`
	Language       *string    `json:"language"`
	CountryCode    *string    `json:"country_code"`
	Region         *string    `json:"region"`
	City           *string    `json:"city"`
	Provider       *string    `json:"provider"`
	ASN            *int       `json:"asn"`
	ASNOrg         *string    `json:"asn_org"`
	UTMSource      *string    `json:"utm_source"`
	UTMMedium      *string    `json:"utm_medium"`
	UTMCampaign    *string    `json:"utm_campaign"`
	UTMTerm        *string    `json:"utm_term"`
	UTMContent     *string    `json:"utm_content"`
	QRCodeID       *uuid.UUID `json:"qr_code_id"`
	IsUnique       *bool      `json:"is_unique"`
	StatusCode     *int       `json:"status_code,omitzero"`
	PaidClick      *bool      `json:"paid_click,omitzero"`
	TrackerSource  string     `json:"-"`
	TrackerVersion string     `json:"-"`
}

type Site struct {
	ID                      uuid.UUID `json:"id"`
	UserID                  uuid.UUID `json:"user_id"`
	Domain                  string    `json:"domain"`
	OwnerEmail              string    `json:"owner_email,omitempty"`
	DataRetentionDays       int       `json:"data_retention_days"`
	RetentionSyncedFromPlan bool      `json:"retention_synced_from_plan"`
	CreatedAt               time.Time `json:"created_at"`
}

type CustomTrackingDomainStatus string

const (
	CustomTrackingDomainStatusPending  CustomTrackingDomainStatus = "pending"
	CustomTrackingDomainStatusVerified CustomTrackingDomainStatus = "verified"
	CustomTrackingDomainStatusFailed   CustomTrackingDomainStatus = "failed"
)

type CustomTrackingTLSMode string

const (
	CustomTrackingTLSModeExternal      CustomTrackingTLSMode = "external"
	CustomTrackingTLSModeCaddyOnDemand CustomTrackingTLSMode = "caddy-on-demand"
)

type CustomTrackingDomain struct {
	ID                 uuid.UUID                  `json:"id"`
	TeamID             uuid.UUID                  `json:"team_id"`
	Hostname           string                     `json:"hostname"`
	VerificationStatus CustomTrackingDomainStatus `json:"verification_status"`
	TargetStatus       CustomTrackingDomainStatus `json:"target_status"`
	TLSMode            CustomTrackingTLSMode      `json:"tls_mode"`
	TLSStatus          CustomTrackingDomainStatus `json:"tls_status"`
	Enabled            bool                       `json:"enabled"`
	Active             bool                       `json:"active"`
	DNSTXTName         string                     `json:"dns_txt_name"`
	DNSTXTValue        string                     `json:"dns_txt_value"`
	DNSTarget          string                     `json:"dns_target"`
	LastError          string                     `json:"last_error,omitempty"`
	VerifiedAt         *time.Time                 `json:"verified_at,omitempty"`
	LastCheckedAt      *time.Time                 `json:"last_checked_at,omitempty"`
	LastTLSAskAt       *time.Time                 `json:"last_tls_ask_at,omitempty"`
	CreatedAt          time.Time                  `json:"created_at"`
	UpdatedAt          time.Time                  `json:"updated_at"`
}

type CreateCustomTrackingDomainRequest struct {
	Hostname string `json:"hostname"`
}

type UpdateCustomTrackingDomainRequest struct {
	Enabled *bool `json:"enabled"`
}

type SiteTrackingDomainOptions struct {
	SiteID     uuid.UUID              `json:"site_id"`
	TeamID     uuid.UUID              `json:"team_id"`
	DefaultURL string                 `json:"default_url"`
	Domains    []CustomTrackingDomain `json:"domains"`
}

type ShareLink struct {
	ID        uuid.UUID `json:"id"`
	SiteID    uuid.UUID `json:"site_id"`
	TokenHint string    `json:"token_hint"`
	CreatedAt time.Time `json:"created_at"`
}

type QRCode struct {
	ID             uuid.UUID         `json:"id"`
	SiteID         uuid.UUID         `json:"site_id"`
	CreatedBy      uuid.UUID         `json:"created_by,omitempty"`
	Name           string            `json:"name"`
	DestinationURL string            `json:"destination_url"`
	UTMSource      string            `json:"utm_source,omitempty"`
	UTMMedium      string            `json:"utm_medium,omitempty"`
	UTMCampaign    string            `json:"utm_campaign,omitempty"`
	UTMTerm        string            `json:"utm_term,omitempty"`
	UTMContent     string            `json:"utm_content,omitempty"`
	CustomParams   map[string]string `json:"custom_params,omitempty"`
	Style          map[string]any    `json:"style,omitempty"`
	RedirectToken  string            `json:"-"`
	RedirectURL    string            `json:"redirect_url,omitempty"`
	TokenHint      string            `json:"token_hint,omitempty"`
	HasAsset       bool              `json:"has_asset"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
	ArchivedAt     *time.Time        `json:"archived_at,omitempty"`
}

type QRCodeCreateRequest struct {
	Name           string            `json:"name"`
	DestinationURL string            `json:"destination_url"`
	UTMSource      string            `json:"utm_source"`
	UTMMedium      string            `json:"utm_medium"`
	UTMCampaign    string            `json:"utm_campaign"`
	UTMTerm        string            `json:"utm_term"`
	UTMContent     string            `json:"utm_content"`
	CustomParams   map[string]string `json:"custom_params"`
	Style          map[string]any    `json:"style"`
}

type QRCodeUpdateRequest = QRCodeCreateRequest

type QRCodeAsset struct {
	QRCodeID    uuid.UUID `json:"qr_code_id"`
	SiteID      uuid.UUID `json:"site_id"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"content_type"`
	ByteSize    int64     `json:"byte_size"`
	Width       int       `json:"width,omitempty"`
	Height      int       `json:"height,omitempty"`
	Checksum    string    `json:"checksum"`
	StorageKey  string    `json:"-"`
	Data        []byte    `json:"-"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type QRCodeOpen struct {
	ID          uuid.UUID `json:"id"`
	SiteID      uuid.UUID `json:"site_id"`
	QRCodeID    uuid.UUID `json:"qr_code_id"`
	Timestamp   time.Time `json:"timestamp"`
	Referrer    *string   `json:"referrer"`
	UserAgent   *string   `json:"user_agent"`
	CountryCode *string   `json:"country_code"`
	Region      *string   `json:"region"`
	City        *string   `json:"city"`
	Provider    *string   `json:"provider"`
	ASN         *int      `json:"asn"`
	ASNOrg      *string   `json:"asn_org"`
}

type QRCodeSummary struct {
	QRCode       QRCode       `json:"qr_code"`
	OpenCount    int          `json:"open_count"`
	Pageviews    int          `json:"pageviews"`
	Visitors     int          `json:"visitors"`
	TopPages     []MetricStat `json:"top_pages"`
	TopReferrers []MetricStat `json:"top_referrers"`
	TopDevices   []MetricStat `json:"top_devices"`
	TopCountries []MetricStat `json:"top_countries"`
}

type QRCodeOpenSeriesPoint struct {
	Time  time.Time `json:"time"`
	Opens int       `json:"opens"`
}

type QRCodeShareLink struct {
	ID        uuid.UUID `json:"id"`
	SiteID    uuid.UUID `json:"site_id"`
	QRCodeID  uuid.UUID `json:"qr_code_id"`
	TokenHint string    `json:"token_hint"`
	URL       string    `json:"url,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type QRCodeStoredJSON struct {
	CustomParams json.RawMessage
	Style        json.RawMessage
}

type APIClient struct {
	ID           uuid.UUID           `json:"id"`
	UserID       *uuid.UUID          `json:"user_id,omitempty"`
	TenantID     *uuid.UUID          `json:"tenant_id,omitempty"`
	OwnerType    string              `json:"owner_type"`
	Name         string              `json:"name"`
	Description  string              `json:"description"`
	InstanceRole string              `json:"instance_role"`
	ExpiresAt    *time.Time          `json:"expires_at,omitempty"`
	LastUsedAt   *time.Time          `json:"last_used_at,omitempty"`
	RevokedAt    *time.Time          `json:"revoked_at,omitempty"`
	CreatedAt    time.Time           `json:"created_at"`
	UpdatedAt    time.Time           `json:"updated_at"`
	SiteRoles    []APIClientSiteRole `json:"site_roles"`
}

type APIClientSiteRole struct {
	SiteID uuid.UUID `json:"site_id"`
	Role   string    `json:"role"`
}

type Webhook struct {
	ID          uuid.UUID  `json:"id"`
	SiteID      *uuid.UUID `json:"site_id,omitempty"`
	Scope       string     `json:"scope"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	URL         string     `json:"url"`
	Enabled     bool       `json:"enabled"`
	Events      []string   `json:"events"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

type WebhookInput struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	URL         string   `json:"url"`
	Enabled     bool     `json:"enabled"`
	Events      []string `json:"events"`
}

type WebhookSecretResponse struct {
	Webhook Webhook `json:"webhook"`
	Secret  string  `json:"secret"`
}

type WebhookTestResponse struct {
	EventID     uuid.UUID   `json:"event_id"`
	DeliveryIDs []uuid.UUID `json:"delivery_ids"`
}

type WebhookDelivery struct {
	ID               uuid.UUID                `json:"id"`
	EventID          uuid.UUID                `json:"event_id"`
	WebhookID        uuid.UUID                `json:"webhook_id"`
	SiteID           *uuid.UUID               `json:"site_id,omitempty"`
	EventType        string                   `json:"event_type"`
	Status           string                   `json:"status"`
	AttemptCount     int                      `json:"attempt_count"`
	NextAttemptAt    *time.Time               `json:"next_attempt_at,omitempty"`
	LastAttemptAt    *time.Time               `json:"last_attempt_at,omitempty"`
	CompletedAt      *time.Time               `json:"completed_at,omitempty"`
	ResponseStatus   int                      `json:"response_status,omitempty"`
	LastErrorCode    string                   `json:"last_error_code,omitempty"`
	LastErrorMessage string                   `json:"last_error_message,omitempty"`
	CreatedAt        time.Time                `json:"created_at"`
	Attempts         []WebhookDeliveryAttempt `json:"attempts"`
}

type WebhookDeliveryAttempt struct {
	ID             uuid.UUID  `json:"id"`
	AttemptNumber  int        `json:"attempt_number"`
	Status         string     `json:"status"`
	ResponseStatus int        `json:"response_status,omitempty"`
	ErrorCode      string     `json:"error_code,omitempty"`
	ErrorMessage   string     `json:"error_message,omitempty"`
	StartedAt      time.Time  `json:"started_at"`
	CompletedAt    time.Time  `json:"completed_at"`
	NextAttemptAt  *time.Time `json:"next_attempt_at,omitempty"`
}

type GoogleSearchConsoleStatus struct {
	Status                 string     `json:"status"`
	Configured             bool       `json:"configured"`
	Connected              bool       `json:"connected"`
	CredentialStatus       string     `json:"credential_status"`
	ConnectedAccountLabel  string     `json:"connected_account_label,omitempty"`
	LastConnectedAt        *time.Time `json:"last_connected_at,omitempty"`
	LastDisconnectedAt     *time.Time `json:"last_disconnected_at,omitempty"`
	NeedsAdminAction       bool       `json:"needs_admin_action"`
	CanManage              bool       `json:"can_manage"`
	ManagedCredentialsMode string     `json:"managed_credentials_mode"`
}

type GoogleSearchConsoleConnectResponse struct {
	AuthURL string `json:"auth_url"`
}

type GoogleSearchConsoleProperty struct {
	URI             string `json:"uri"`
	PermissionLevel string `json:"permission_level"`
}

type GoogleSearchConsolePropertiesResponse struct {
	Properties []GoogleSearchConsoleProperty `json:"properties"`
}

type GoogleSearchConsoleSiteMappingResponse struct {
	SiteID                  uuid.UUID                      `json:"site_id"`
	TeamID                  uuid.UUID                      `json:"team_id"`
	Mapped                  bool                           `json:"mapped"`
	PropertyURI             string                         `json:"property_uri,omitempty"`
	PropertyPermissionLevel string                         `json:"property_permission_level,omitempty"`
	MappedAt                *time.Time                     `json:"mapped_at,omitempty"`
	MappingRevision         uuid.UUID                      `json:"mapping_revision,omitzero"`
	CanManage               bool                           `json:"can_manage"`
	SyncStatus              *GoogleSearchConsoleSyncStatus `json:"sync_status,omitempty"`
}

type GoogleSearchConsoleMapPropertyRequest struct {
	PropertyURI string `json:"property_uri"`
}

type GoogleSearchConsoleSyncStatus struct {
	State             string     `json:"state"`
	ImportedStartDate *DateOnly  `json:"imported_start_date,omitempty"`
	ImportedEndDate   *DateOnly  `json:"imported_end_date,omitempty"`
	LastSuccessAt     *time.Time `json:"last_success_at,omitempty"`
	LastAttemptAt     *time.Time `json:"last_attempt_at,omitempty"`
	LastErrorCategory string     `json:"last_error_category,omitempty"`
	LastErrorMessage  string     `json:"last_error_message,omitempty"`
	NextRetryAt       *time.Time `json:"next_retry_at,omitempty"`
	Manual            bool       `json:"manual"`
}

type SearchConsoleReportParams struct {
	MappingRevision uuid.UUID
	SiteID          uuid.UUID
	PropertyURI     string
	Start           time.Time
	End             time.Time
	Page            string
	Path            string
	Country         string
	Device          string
	Limit           int
}

type SearchConsoleOverview struct {
	DataSource      string  `json:"data_source"`
	Clicks          int     `json:"clicks"`
	Impressions     int     `json:"impressions"`
	CTR             float64 `json:"ctr"`
	AveragePosition float64 `json:"average_position"`
}

type SearchConsoleMetricPoint struct {
	Date            DateOnly `json:"date"`
	Clicks          int      `json:"clicks"`
	Impressions     int      `json:"impressions"`
	CTR             float64  `json:"ctr"`
	AveragePosition float64  `json:"average_position"`
}

type SearchConsoleSeriesResponse struct {
	DataSource string                     `json:"data_source"`
	Series     []SearchConsoleMetricPoint `json:"series"`
}

type SearchConsoleDimensionRow struct {
	Value           string  `json:"value"`
	Clicks          int     `json:"clicks"`
	Impressions     int     `json:"impressions"`
	CTR             float64 `json:"ctr"`
	AveragePosition float64 `json:"average_position"`
}

type SearchConsoleDimensionResponse struct {
	DataSource string                      `json:"data_source"`
	Dimension  string                      `json:"dimension"`
	Rows       []SearchConsoleDimensionRow `json:"rows"`
}

type Event struct {
	ID             uuid.UUID      `json:"id"`
	SiteID         uuid.UUID      `json:"site_id"`
	SessionID      uuid.UUID      `json:"session_id"`
	Name           string         `json:"name"`
	Properties     map[string]any `json:"properties"`
	Timestamp      time.Time      `json:"timestamp"`
	TrackerSource  string         `json:"-"`
	TrackerVersion string         `json:"-"`
}

type WebVitalMetric string

const (
	WebVitalLCP  WebVitalMetric = "LCP"
	WebVitalINP  WebVitalMetric = "INP"
	WebVitalCLS  WebVitalMetric = "CLS"
	WebVitalFCP  WebVitalMetric = "FCP"
	WebVitalTTFB WebVitalMetric = "TTFB"
)

type WebVitalRating string

const (
	WebVitalRatingGood             WebVitalRating = "good"
	WebVitalRatingNeedsImprovement WebVitalRating = "needs_improvement"
	WebVitalRatingPoor             WebVitalRating = "poor"
)

type WebVital struct {
	ID             uuid.UUID      `json:"id"`
	SiteID         uuid.UUID      `json:"site_id"`
	SessionID      uuid.UUID      `json:"session_id"`
	PageID         uuid.UUID      `json:"page_id"`
	Metric         WebVitalMetric `json:"metric"`
	MetricID       string         `json:"metric_id,omitempty"`
	Value          float64        `json:"value"`
	Rating         WebVitalRating `json:"rating"`
	Path           string         `json:"path"`
	NavigationType *string        `json:"navigation_type,omitempty"`
	Timestamp      time.Time      `json:"timestamp"`
	TrackerSource  string         `json:"tracker_source,omitempty"`
	TrackerVersion string         `json:"tracker_version,omitempty"`
}

type WebVitalsParams struct {
	SiteID uuid.UUID
	Start  time.Time
	End    time.Time
	Metric WebVitalMetric
	Path   string
	Rating WebVitalRating
	Limit  int
}

type WebVitalDimension string

const (
	WebVitalDimensionCountry  WebVitalDimension = "country"
	WebVitalDimensionLanguage WebVitalDimension = "language"
	WebVitalDimensionBrowser  WebVitalDimension = "browser"
	WebVitalDimensionDevice   WebVitalDimension = "device"
	WebVitalDimensionCity     WebVitalDimension = "city"
	WebVitalDimensionProvider WebVitalDimension = "provider"
	WebVitalDimensionASN      WebVitalDimension = "asn"
)

type WebVitalSummaryMetric struct {
	Metric       WebVitalMetric `json:"metric"`
	P75          float64        `json:"p75"`
	Samples      int64          `json:"samples"`
	Good         int64          `json:"good"`
	NeedsImprove int64          `json:"needs_improvement"`
	Poor         int64          `json:"poor"`
	Rating       WebVitalRating `json:"rating"`
}

type WebVitalSeriesPoint struct {
	Time         time.Time `json:"time"`
	P75          float64   `json:"p75"`
	Samples      int64     `json:"samples"`
	Good         int64     `json:"good"`
	NeedsImprove int64     `json:"needs_improvement"`
	Poor         int64     `json:"poor"`
}

type WebVitalPageRow struct {
	Path         string                                     `json:"path"`
	P75          float64                                    `json:"p75"`
	Samples      int64                                      `json:"samples"`
	Good         int64                                      `json:"good"`
	NeedsImprove int64                                      `json:"needs_improvement"`
	Poor         int64                                      `json:"poor"`
	Rating       WebVitalRating                             `json:"rating"`
	Metrics      map[WebVitalMetric]WebVitalMetricBreakdown `json:"metrics"`
}

type WebVitalMetricBreakdown struct {
	P75          float64        `json:"p75"`
	Samples      int64          `json:"samples"`
	Good         int64          `json:"good"`
	NeedsImprove int64          `json:"needs_improvement"`
	Poor         int64          `json:"poor"`
	Rating       WebVitalRating `json:"rating"`
}

type WebVitalDimensionRow struct {
	Name         string         `json:"name"`
	P75          float64        `json:"p75"`
	Samples      int64          `json:"samples"`
	Good         int64          `json:"good"`
	NeedsImprove int64          `json:"needs_improvement"`
	Poor         int64          `json:"poor"`
	Rating       WebVitalRating `json:"rating"`
}

type ServerPageviewIngestRequest struct {
	StatusCode *int      `json:"status_code,omitempty"`
	URL        string    `json:"url"`
	Timestamp  string    `json:"timestamp"`
	VisitorIP  string    `json:"visitor_ip"`
	UserAgent  string    `json:"user_agent"`
	Referrer   *string   `json:"referrer"`
	VPWidth    *int      `json:"viewport_width"`
	VPHeight   *int      `json:"viewport_height"`
	SCWidth    *int      `json:"screen_width"`
	SCHeight   *int      `json:"screen_height"`
	Language   *string   `json:"language"`
	DNT        bool      `json:"dnt"`
	SessionID  uuid.UUID `json:"session_id"`
	PageID     uuid.UUID `json:"page_id"`
}

type ServerEventIngestRequest struct {
	EventID    string         `json:"event_id,omitempty"`
	URL        string         `json:"url"`
	Timestamp  string         `json:"timestamp"`
	VisitorIP  string         `json:"visitor_ip"`
	UserAgent  string         `json:"user_agent"`
	Name       string         `json:"name"`
	Properties map[string]any `json:"properties"`
	Referrer   *string        `json:"referrer"`
	DNT        bool           `json:"dnt"`
	SessionID  uuid.UUID      `json:"session_id"`
}

type TrackingStatus string

const (
	TrackingStatusWaiting        TrackingStatus = "waiting"
	TrackingStatusLive           TrackingStatus = "live"
	TrackingStatusDormant        TrackingStatus = "dormant"
	TrackingStatusDomainMismatch TrackingStatus = "domain_mismatch"
)

type SiteTrackingStatus struct {
	SiteID                 uuid.UUID      `json:"site_id"`
	TenantID               uuid.UUID      `json:"tenant_id"`
	Status                 TrackingStatus `json:"status"`
	FirstHitAt             *time.Time     `json:"first_hit_at,omitempty"`
	LastHitAt              *time.Time     `json:"last_hit_at,omitempty"`
	LastEventAt            *time.Time     `json:"last_event_at,omitempty"`
	LastHostname           string         `json:"last_hostname,omitempty"`
	LastEventName          string         `json:"last_event_name,omitempty"`
	LastAutomaticEventAt   *time.Time     `json:"last_automatic_event_at,omitempty"`
	LastAutomaticEventName string         `json:"last_automatic_event_name,omitempty"`
	TrackerSource          string         `json:"tracker_source,omitempty"`
	TrackerVersion         string         `json:"tracker_version,omitempty"`
	ConfiguredDomain       string         `json:"configured_domain"`
	UpdatedAt              *time.Time     `json:"updated_at,omitempty"`
}

// SiteSetupState reports whether a site has ever recorded data for the optional
// dashboard surfaces, so the UI can show setup guidance instead of empty
// reports. The flags ignore date ranges.
type SiteSetupState struct {
	HasErrorHits       bool `json:"has_error_hits"`
	HasAIFetches       bool `json:"has_ai_fetches"`
	HasChatbotEvents   bool `json:"has_chatbot_events"`
	HasCustomEvents    bool `json:"has_custom_events"`
	HasEcommerceEvents bool `json:"has_ecommerce_events"`
	HasWebVitals       bool `json:"has_web_vitals"`
}

type Goal struct {
	ID        uuid.UUID `json:"id"`
	SiteID    uuid.UUID `json:"site_id"`
	Name      string    `json:"name"`
	Type      string    `json:"type"` // "event" or "path"
	Value     string    `json:"value"`
	CreatedAt time.Time `json:"created_at"`
}

type FunnelStep struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type Funnel struct {
	ID        uuid.UUID    `json:"id"`
	SiteID    uuid.UUID    `json:"site_id"`
	Name      string       `json:"name"`
	Steps     []FunnelStep `json:"steps"`
	CreatedAt time.Time    `json:"created_at"`
}

type User struct {
	ID                   uuid.UUID `json:"id"`
	Email                string    `json:"email"`
	GivenName            string    `json:"given_name,omitempty"`
	LastName             string    `json:"last_name,omitempty"`
	InstanceRole         string    `json:"instance_role,omitempty"`
	Password             string    `json:"-"`
	PasswordLoginEnabled bool      `json:"-"`
	CreatedAt            time.Time `json:"created_at"`
}

type UserProfile struct {
	ID          uuid.UUID `json:"id"`
	Email       string    `json:"email"`
	GivenName   string    `json:"given_name,omitempty"`
	LastName    string    `json:"last_name,omitempty"`
	DisplayName string    `json:"display_name"`
	AvatarURL   string    `json:"avatar_url"`
}

type UserPreferences struct {
	OnboardingIntent      *string                   `json:"onboarding_intent,omitempty"`
	DefaultLocale         string                    `json:"default_locale"`
	DismissedOnboardingAt *time.Time                `json:"dismissed_onboarding_at,omitempty"`
	MetricCardOrders      map[string][]string       `json:"metric_card_orders,omitempty"`
	MetricCardSpans       map[string]map[string]int `json:"metric_card_spans,omitempty"`
}

type UserTeamsResponse struct {
	ActiveTeamID  uuid.UUID   `json:"active_team_id"`
	RecentTeamIDs []uuid.UUID `json:"recent_team_ids"`
	Teams         []Team      `json:"teams"`
}

type PermissionContext struct {
	InstanceRole           string              `json:"instance_role"`
	Permissions            map[string]string   `json:"permissions"`
	InstancePermissions    []string            `json:"instance_permissions"`
	InstanceCapabilities   []string            `json:"instance_capabilities"`
	SiteCapabilities       map[string][]string `json:"site_capabilities"`
	ActiveTeamID           *uuid.UUID          `json:"active_team_id,omitempty"`
	ActiveTeamRole         string              `json:"active_team_role,omitempty"`
	ActiveTeamCapabilities []string            `json:"active_team_capabilities"`
	CanCreateTeams         bool                `json:"can_create_teams"`
}

type SystemStatus struct {
	RememberMeDurationDays int `json:"remember_me_duration_days,omitempty"`

	NativeAuth   *NativeAuthStatus   `json:"native_auth,omitempty"`
	AIEnabled    bool                `json:"ai_enabled"`
	NeedsSetup   bool                `json:"needs_setup"`
	Version      string              `json:"version"`
	Cloud        *CloudStatus        `json:"cloud,omitempty"`
	AskAI        *AskAIStatus        `json:"ask_ai,omitempty"`
	MailDelivery *MailDeliveryStatus `json:"mail_delivery,omitempty"`
}

type AskAIStatus struct {
	Enabled         bool       `json:"enabled"`
	Available       bool       `json:"available"`
	Status          string     `json:"status"`
	Provider        string     `json:"provider,omitempty"`
	Model           string     `json:"model,omitempty"`
	BudgetExhausted bool       `json:"budget_exhausted"`
	DailyLimit      *int       `json:"daily_limit,omitempty"`
	DailyUsed       *int       `json:"daily_used,omitempty"`
	DailyRemaining  *int       `json:"daily_remaining,omitempty"`
	DailyResetAt    *time.Time `json:"daily_reset_at,omitempty"`
}

type AssistantConnection struct {
	Enabled   bool   `json:"enabled"`
	Endpoint  string `json:"endpoint,omitempty"`
	Connected bool   `json:"connected,omitempty"`
}

type UserBootstrap struct {
	Session     AuthSession         `json:"session"`
	Profile     UserProfile         `json:"profile"`
	Preferences UserPreferences     `json:"preferences"`
	Teams       UserTeamsResponse   `json:"teams"`
	Permissions PermissionContext   `json:"permissions"`
	Sites       []Site              `json:"sites"`
	Status      SystemStatus        `json:"status"`
	Assistants  AssistantConnection `json:"assistants"`
}

type OnboardingStep struct {
	Key        string `json:"key"`
	Complete   bool   `json:"complete"`
	Current    int    `json:"current,omitempty"`
	Target     int    `json:"target,omitempty"`
	SiteID     string `json:"site_id,omitempty"`
	SiteDomain string `json:"site_domain,omitempty"`
}

type UserOnboarding struct {
	Intent    string           `json:"intent"`
	Dismissed bool             `json:"dismissed"`
	Complete  bool             `json:"complete"`
	Steps     []OnboardingStep `json:"steps"`
}

type AuthSession struct {
	ExpiresAt              time.Time  `json:"expires_at"`
	IssuedAt               time.Time  `json:"issued_at"`
	DurationSeconds        int        `json:"duration_seconds"`
	WarningSeconds         int        `json:"warning_seconds"`
	Extendable             bool       `json:"extendable"`
	TimingAdjustable       bool       `json:"timing_adjustable"`
	Remembered             bool       `json:"remembered"`
	RememberExpiresAt      *time.Time `json:"remember_expires_at,omitempty"`
	RememberMeDurationDays int        `json:"remember_me_duration_days"`
}

type UserPasskey struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type UserSocialIdentity struct {
	Provider      string     `json:"provider"`
	ObservedEmail string     `json:"observed_email,omitempty"`
	LinkedAt      time.Time  `json:"linked_at"`
	LastUsedAt    *time.Time `json:"last_used_at,omitempty"`
}

type UserSecurityStatus struct {
	TOTPEnabled            bool                 `json:"totp_enabled"`
	TOTPPending            bool                 `json:"totp_pending"`
	Passkeys               []UserPasskey        `json:"passkeys"`
	RecoveryCodesGenerated bool                 `json:"recovery_codes_generated"`
	RecoveryCodesRemaining int                  `json:"recovery_codes_remaining"`
	PasswordLoginEnabled   bool                 `json:"password_login_enabled"`
	SocialIdentities       []UserSocialIdentity `json:"social_identities"`
}

type UserTOTPSetup struct {
	//nolint:gosec // TOTP bootstrap secret is intentionally returned to the authenticated user during setup.
	Secret     string    `json:"secret"`
	OTPAuthURL string    `json:"otpauth_url"`
	ExpiresAt  time.Time `json:"expires_at"`
}

type UserRecoveryCodesResponse struct {
	Codes     []string `json:"codes"`
	Remaining int      `json:"remaining"`
}

type AnalyticsParams struct {
	// ChartSpan is the longer duration shared by both windows when comparing ranges of different lengths.
	ChartSpan    time.Duration `json:"-"`
	UTMOverview  bool
	SiteID       uuid.UUID
	UserID       uuid.UUID
	Start        time.Time
	End          time.Time
	Filters      []Filter
	GoalIDs      []uuid.UUID
	FunnelIDs    []uuid.UUID
	CompareStart time.Time
	CompareEnd   time.Time
}

type ComparisonStats struct {
	TotalPageviews     int              `json:"total_pageviews"`
	UniqueSessions     int              `json:"unique_sessions"`
	BounceRate         float64          `json:"bounce_rate"`
	AvgSessionDuration float64          `json:"avg_session_duration"`
	PagesPerSession    float64          `json:"pages_per_session"`
	ChartData          []ChartDataPoint `json:"chart_data"`
	AIBotHits          int              `json:"ai_bot_hits"`
	AISourceVisits     int              `json:"ai_source_visits"`
	UTMCampaignHits    int              `json:"utm_campaign_hits"`
	UTMContentHits     int              `json:"utm_content_hits"`
	UTMMediumHits      int              `json:"utm_medium_hits"`
	UTMSourceHits      int              `json:"utm_source_hits"`
	UTMTermHits        int              `json:"utm_term_hits"`
	Goals              []GoalStats      `json:"goals"`
	TotalConversions   int              `json:"total_conversions"`

	PaidSignalSessions         int `json:"paid_signal_sessions"`
	PaidSignalMeasuredSessions int `json:"paid_signal_measured_sessions"`
}

type ChartDataPoint struct {
	Time      time.Time `json:"time"`
	Pageviews int       `json:"pageviews"`
	Visitors  int       `json:"visitors"`
}

type SiteOverviewStatsStatus string

const (
	SiteOverviewStatsReady SiteOverviewStatsStatus = "ready"
	SiteOverviewStatsError SiteOverviewStatsStatus = "error"
)

type SiteOverviewStats struct {
	SiteID         uuid.UUID               `json:"site_id"`
	Status         SiteOverviewStatsStatus `json:"status"`
	TotalPageviews int                     `json:"total_pageviews"`
	UniqueSessions int                     `json:"unique_sessions"`
	BounceRate     float64                 `json:"bounce_rate"`
	ChartData      []ChartDataPoint        `json:"chart_data"`
	Error          string                  `json:"error,omitempty"`
}

type SitesOverviewStatsResponse struct {
	Sites []SiteOverviewStats `json:"sites"`
	// Teams is only set when the overview is requested with scope=teams. It lists
	// every team the user belongs to with the sites they can open there.
	Teams []TeamSites `json:"teams,omitempty"`
}

// TeamSites groups the sites a user can open in one team.
type TeamSites struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	LogoURL string    `json:"logo_url"`
	Sites   []Site    `json:"sites"`
}

type GoalSeriesPoint struct {
	Time        time.Time `json:"time"`
	Conversions int       `json:"conversions"`
}

type FunnelSeriesPoint struct {
	Time        time.Time `json:"time"`
	Entries     int       `json:"entries"`
	Completions int       `json:"completions"`
}

type MetricStat struct {
	Name  string `json:"name"`
	Value int    `json:"value"`
}

// DimensionStat is one value of a breakdown dimension.
type DimensionStat struct {
	Name      string `json:"name"`
	Pageviews int    `json:"pageviews"`
	Visitors  int    `json:"visitors"`
}

type DimensionBreakdownPage struct {
	Items []DimensionStat `json:"items"`
	Total int             `json:"total"`
}

type ImportExclusionReason struct {
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
}

type SiteStats struct {
	LiveVisitors int `json:"live_visitors"`

	TotalPageviews      int               `json:"total_pageviews"`
	UniqueSessions      int               `json:"unique_sessions"`
	BounceRate          float64           `json:"bounce_rate"`
	AvgSessionDuration  float64           `json:"avg_session_duration"`
	PagesPerSession     float64           `json:"pages_per_session"`
	ChartData           []ChartDataPoint  `json:"chart_data"`
	TopPages            []MetricStat      `json:"top_pages"`
	TopLandingPages     []MetricStat      `json:"top_landing_pages"`
	TopExitPages        []MetricStat      `json:"top_exit_pages"`
	TopVisibleTimePages []VisibleTimePage `json:"top_visible_time_pages,omitempty"`
	MedianVisibleMS     *float64          `json:"median_visible_ms,omitempty"`
	TopReferrers        []MetricStat      `json:"top_referrers"`
	TopDevices          []MetricStat      `json:"top_devices"`
	TopCountries        []MetricStat      `json:"top_countries"`
	TopCities           []MetricStat      `json:"top_cities"`
	TopProviders        []MetricStat      `json:"top_providers"`
	TopASNs             []MetricStat      `json:"top_asns"`
	TopBrowsers         []MetricStat      `json:"top_browsers"`
	TopAIBots           []MetricStat      `json:"top_ai_bots"`
	TopAIBotCategories  []MetricStat      `json:"top_ai_bot_categories"`
	// TopAIBotsByCategory lists the top AI agents within each category
	// (keys are the ai_bot_category identifiers).
	TopAIBotsByCategory map[string][]MetricStat `json:"top_ai_bots_by_category,omitempty"`
	TopAISources        []MetricStat            `json:"top_ai_sources"`
	TopLanguages        []MetricStat            `json:"top_languages"`
	TopUTMCampaigns     []MetricStat            `json:"top_utm_campaigns"`
	TopUTMContents      []MetricStat            `json:"top_utm_contents"`
	TopUTMMediums       []MetricStat            `json:"top_utm_mediums"`
	TopUTMSources       []MetricStat            `json:"top_utm_sources"`
	TopUTMTerms         []MetricStat            `json:"top_utm_terms"`
	AIBotHits           int                     `json:"ai_bot_hits"`
	AISourceVisits      int                     `json:"ai_source_visits"`
	UTMCampaignHits     int                     `json:"utm_campaign_hits"`
	UTMContentHits      int                     `json:"utm_content_hits"`
	UTMMediumHits       int                     `json:"utm_medium_hits"`
	UTMSourceHits       int                     `json:"utm_source_hits"`
	UTMTermHits         int                     `json:"utm_term_hits"`
	Goals               []GoalStats             `json:"goals"`
	Funnels             []Funnel                `json:"funnels"`
	Comparison          *ComparisonStats        `json:"comparison,omitempty"`
	ImportedExcluded    []ImportExclusionReason `json:"imported_excluded,omitempty"`

	PaidSignalSessions         int `json:"paid_signal_sessions"`
	PaidSignalMeasuredSessions int `json:"paid_signal_measured_sessions"`
}

type SiteStatsResetRequest struct {
	ConfirmDomain string `json:"confirm_domain"`
}

type SiteStatsResetResponse struct {
	Status               string   `json:"status"`
	RowsCleared          int64    `json:"rows_cleared"`
	ImportsMarkedDeleted int64    `json:"imports_marked_deleted"`
	FamiliesCleared      []string `json:"families_cleared"`
}

type EventNamesParams struct {
	SiteID uuid.UUID
	Start  time.Time
	End    time.Time
}

type EventBreakdownParams struct {
	SiteID      uuid.UUID
	Start       time.Time
	End         time.Time
	EventName   string
	PropertyKey string
}

type EventTimeseriesParams struct {
	SiteID         uuid.UUID
	Start          time.Time
	End            time.Time
	EventName      string
	PropertyKey    string // optional — filter to events with this property key
	PropertyValue  string // optional — requires PropertyKey; filter to events where key == value
	Filters        []Filter
	DimensionKey   string // deprecated optional single dimension filter
	DimensionValue string // optional — restrict to sessions where hits match this pre-processed dimension value
}

type EventAudienceParams struct {
	SiteID         uuid.UUID
	Start          time.Time
	End            time.Time
	EventName      string
	PropertyKey    string // optional — filter sessions by property
	PropertyValue  string // optional — requires PropertyKey
	Filters        []Filter
	DimensionKey   string // deprecated optional single dimension filter
	DimensionValue string // optional — filter hits to this pre-processed dimension value
}

type ChatbotExportParams struct {
	SiteID     uuid.UUID
	Start      time.Time
	End        time.Time
	ScopeKey   string // optional: "provider" | "bot_id" | "surface" | "model"
	ScopeValue string // optional — requires ScopeKey
	Filters    []Filter
}

type EventAudience struct {
	TopPages         []MetricStat            `json:"top_pages"`
	TopReferrers     []MetricStat            `json:"top_referrers"`
	TopDevices       []MetricStat            `json:"top_devices"`
	TopCountries     []MetricStat            `json:"top_countries"`
	TopCities        []MetricStat            `json:"top_cities"`
	TopProviders     []MetricStat            `json:"top_providers"`
	TopASNs          []MetricStat            `json:"top_asns"`
	ImportedExcluded []ImportExclusionReason `json:"imported_excluded,omitempty"`
}

type EventSeriesPoint struct {
	Time  time.Time `json:"time"`
	Count int       `json:"count"`
}

type ImportProviderDescriptor struct {
	Key                string   `json:"key"`
	Name               string   `json:"name"`
	AcceptedExtensions []string `json:"accepted_extensions"`
	Capabilities       []string `json:"capabilities"`
}

type ImportUploadFileInput struct {
	Filename  string `json:"filename"`
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256,omitempty"`
}

type ImportUploadCreateRequest struct {
	Files []ImportUploadFileInput `json:"files"`
}

type ImportUploadFile struct {
	ID            uuid.UUID `json:"id"`
	Filename      string    `json:"filename"`
	SizeBytes     int64     `json:"size_bytes"`
	BytesReceived int64     `json:"bytes_received"`
	SHA256        string    `json:"sha256,omitempty"`
	Status        string    `json:"status"`
}

type ImportUploadCreateResponse struct {
	ImportID  uuid.UUID          `json:"import_id"`
	Provider  string             `json:"provider"`
	Status    string             `json:"status"`
	ChunkSize int64              `json:"chunk_size"`
	Files     []ImportUploadFile `json:"files"`
}

type ImportChunkResponse struct {
	ImportID      uuid.UUID `json:"import_id"`
	FileID        uuid.UUID `json:"file_id"`
	BytesReceived int64     `json:"bytes_received"`
	Complete      bool      `json:"complete"`
}

type ImportWarning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	File    string `json:"file,omitempty"`
}

type ImportDatasetSummary struct {
	Key          string   `json:"key"`
	Name         string   `json:"name"`
	Files        []string `json:"files"`
	RowsScanned  int64    `json:"rows_scanned"`
	RowsAccepted int64    `json:"rows_accepted"`
	RowsSkipped  int64    `json:"rows_skipped"`
	Visitors     int64    `json:"visitors,omitempty"`
	Visits       int64    `json:"visits,omitempty"`
	Pageviews    int64    `json:"pageviews,omitempty"`
	Events       int64    `json:"events,omitempty"`
}

type ImportEventCoverage struct {
	RowsScanned  int64    `json:"rows_scanned"`
	RowsAccepted int64    `json:"rows_accepted"`
	Events       int64    `json:"events"`
	Visitors     int64    `json:"visitors"`
	EventNames   []string `json:"event_names"`
	PropertyKeys []string `json:"property_keys"`
}

type ImportEventPropertyCoverage struct {
	AttributedRows             int64    `json:"attributed_rows"`
	AttributedEvents           int64    `json:"attributed_events"`
	AttributedVisitors         int64    `json:"attributed_visitors"`
	AttributedPropertyKeys     []string `json:"attributed_property_keys"`
	UnattributedRows           int64    `json:"unattributed_rows"`
	UnattributedEvents         int64    `json:"unattributed_events"`
	UnattributedVisitors       int64    `json:"unattributed_visitors"`
	UnattributedPropertyKeys   []string `json:"unattributed_property_keys"`
	UnattributedRelationship   string   `json:"unattributed_relationship,omitempty"`
	UnavailableRelationshipMsg string   `json:"unavailable_relationship_message,omitempty"`
}

type ImportEventDimensionCoverage struct {
	Available   []string `json:"available"`
	Unavailable []string `json:"unavailable"`
	Reason      string   `json:"reason,omitempty"`
}

// GA4Views preserves exact counts even for clients using IEEE 754 numbers.
type GA4Views struct {
	TimeZone   string       `json:"time_zone"`
	TotalViews int64        `json:"total_views,string"`
	Days       []GA4ViewDay `json:"days"`
	Partial    bool         `json:"partial,omitzero"`
}

type GA4ViewDay struct {
	Date  string `json:"date"`
	Views int64  `json:"views,string"`
}

type ImportOverlapSummary struct {
	Policy                    string `json:"policy"`
	ImportedTrafficDays       int    `json:"imported_traffic_days,omitzero"`
	NativeTrafficDays         int    `json:"native_traffic_days"`
	NativeEventDays           int    `json:"native_event_days"`
	NativeEventKeys           int    `json:"native_event_keys"`
	EstimatedSkippedRows      int64  `json:"estimated_skipped_rows"`
	EstimatedSkippedPageviews int64  `json:"estimated_skipped_pageviews"`
	EstimatedSkippedEvents    int64  `json:"estimated_skipped_events"`
}

type ImportOverlapMetrics struct {
	Rows      int64
	Pageviews int64
	Events    int64
}

type ImportOverlapCandidates struct {
	TrafficByDate            map[string]ImportOverlapMetrics
	DimensionByDate          map[string]ImportOverlapMetrics
	EventByDateName          map[string]ImportOverlapMetrics
	EventDimensionByDateName map[string]ImportOverlapMetrics
	EventPropertyByDateName  map[string]ImportOverlapMetrics
}

type ImportManifest struct {
	TimeZone               string                       `json:"time_zone,omitempty"`
	Provider               string                       `json:"provider"`
	SourceHash             string                       `json:"source_hash"`
	DateStart              *time.Time                   `json:"date_start,omitempty"`
	DateEnd                *time.Time                   `json:"date_end,omitempty"`
	Files                  []string                     `json:"files"`
	IgnoredFiles           []string                     `json:"ignored_files"`
	MissingFiles           []string                     `json:"missing_files"`
	Datasets               []ImportDatasetSummary       `json:"datasets"`
	EventCoverage          ImportEventCoverage          `json:"event_coverage"`
	EventPropertyCoverage  ImportEventPropertyCoverage  `json:"event_property_coverage"`
	EventDimensionCoverage ImportEventDimensionCoverage `json:"event_dimension_coverage"`
	Overlap                ImportOverlapSummary         `json:"overlap"`
	Warnings               []ImportWarning              `json:"warnings"`
	RowsScanned            int64                        `json:"rows_scanned"`
	RowsAccepted           int64                        `json:"rows_accepted"`
	RowsSkipped            int64                        `json:"rows_skipped"`
	OverlapCandidates      *ImportOverlapCandidates     `json:"-"`
}

type ImportJob struct {
	ID            uuid.UUID          `json:"id"`
	SiteID        uuid.UUID          `json:"site_id"`
	Provider      string             `json:"provider"`
	Status        string             `json:"status"`
	SourceHash    string             `json:"source_hash,omitempty"`
	BytesTotal    int64              `json:"bytes_total"`
	BytesReceived int64              `json:"bytes_received"`
	RowsScanned   int64              `json:"rows_scanned"`
	RowsImported  int64              `json:"rows_imported"`
	Error         string             `json:"error,omitempty"`
	Manifest      *ImportManifest    `json:"manifest,omitempty"`
	Files         []ImportUploadFile `json:"files,omitempty"`
	CreatedBy     *uuid.UUID         `json:"-"`
	CreatedAt     time.Time          `json:"created_at"`
	UpdatedAt     time.Time          `json:"updated_at"`
	ValidatedAt   *time.Time         `json:"validated_at,omitempty"`
	StartedAt     *time.Time         `json:"started_at,omitempty"`
	FinishedAt    *time.Time         `json:"finished_at,omitempty"`
}

type ImportListResponse struct {
	Imports []ImportJob `json:"imports"`
}

type ImportStageCleanupEstimate struct {
	Imports int   `json:"imports"`
	Files   int   `json:"files"`
	Bytes   int64 `json:"bytes"`
}

type ImportStageCleanupRunResult struct {
	ImportsCleaned      int      `json:"imports_cleaned"`
	FilesCleaned        int      `json:"files_cleaned"`
	BytesCleaned        int64    `json:"bytes_cleaned"`
	ImportsMarkedFailed int      `json:"imports_marked_failed"`
	Errors              []string `json:"errors,omitempty"`
}

type SystemImportStageCleanupStatus struct {
	Enabled            bool       `json:"enabled"`
	RetentionDays      int        `json:"retention_days"`
	StaleImports       int        `json:"stale_imports"`
	StaleFiles         int        `json:"stale_files"`
	StaleBytes         int64      `json:"stale_bytes"`
	LastRun            *time.Time `json:"last_run,omitempty"`
	LastFailedAt       *time.Time `json:"last_failed_at,omitempty"`
	LastError          string     `json:"last_error,omitempty"`
	RecentFailures     int        `json:"recent_failures"`
	LastCleanedImports int        `json:"last_cleaned_imports"`
	LastCleanedFiles   int        `json:"last_cleaned_files"`
	LastCleanedBytes   int64      `json:"last_cleaned_bytes"`
	LastMarkedFailed   int        `json:"last_marked_failed"`
}

type SystemImportStageCleanupRunResponse struct {
	Status  string                      `json:"status"`
	Message string                      `json:"message,omitempty"`
	Result  ImportStageCleanupRunResult `json:"result"`
}

type AIFetch struct {
	ID              uuid.UUID `json:"id"`
	SiteID          uuid.UUID `json:"site_id"`
	Timestamp       time.Time `json:"timestamp"`
	AssistantName   string    `json:"assistant_name"`
	AssistantFamily string    `json:"assistant_family"`
	// AssistantCategory is empty for rows ingested before the category
	// dimension existed.
	AssistantCategory string  `json:"assistant_category,omitempty"`
	Path              string  `json:"path"`
	Hostname          *string `json:"hostname,omitempty"`
	StatusCode        int     `json:"status_code"`
	ContentType       *string `json:"content_type,omitempty"`
	ResourceType      string  `json:"resource_type"`
	ResponseMs        *int    `json:"response_ms,omitempty"`
	BytesServed       *int64  `json:"bytes_served,omitempty"`
	UserAgent         *string `json:"user_agent,omitempty"`
}

// AIAgentCatalog is the embedded AI agent master list as served to the
// dashboard: display metadata plus favicon-lookup hosts derived from each
// agent's documentation URL.
type AIAgentCatalog struct {
	GeneratedAt time.Time                `json:"generated_at"`
	Agents      []AIAgentCatalogAgent    `json:"agents"`
	AIReferrers []AIAgentCatalogReferrer `json:"ai_referrers"`
}

type AIAgentCatalogAgent struct {
	Name     string `json:"name"`
	Family   string `json:"family"`
	Category string `json:"category"`
	IconHost string `json:"icon_host,omitempty"`
}

type AIAgentCatalogReferrer struct {
	Name     string `json:"name"`
	IconHost string `json:"icon_host,omitempty"`
}

type AIFetchQueryParams struct {
	SiteID          uuid.UUID
	Start           time.Time
	End             time.Time
	AssistantName   string
	AssistantFamily string
	ResourceType    string
	Path            string
}

type AIFetchCorrelationParams struct {
	SiteID          uuid.UUID
	Start           time.Time
	End             time.Time
	AssistantName   string
	AssistantFamily string
	ResourceType    string
	Path            string
	WindowDays      int
}

type AIFetchOverview struct {
	TotalRequests     int64        `json:"total_requests"`
	UniquePaths       int64        `json:"unique_paths"`
	UniqueAssistants  int64        `json:"unique_assistants"`
	ErrorRate4xx      float64      `json:"error_rate_4xx"`
	ErrorRate5xx      float64      `json:"error_rate_5xx"`
	MedianResponseMs  int          `json:"median_response_ms"`
	TotalBytes        int64        `json:"total_bytes"`
	TopAssistants     []MetricStat `json:"top_assistants"`
	TopFamilies       []MetricStat `json:"top_families"`
	TopPaths          []MetricStat `json:"top_paths"`
	TopErrorPaths     []MetricStat `json:"top_error_paths"`
	ResourceTypeSplit []MetricStat `json:"resource_type_split"`
}

type AIFetchSeriesPoint struct {
	Time  time.Time `json:"time"`
	Count int       `json:"count"`
}

// AIActivityStat is one row of a merged AI activity top list. Value is always
// TrackedHits + FetchCount; the split is kept so the dashboard can show which
// side of the merge a row came from. Dimensions that only one source carries
// (families and resource types exist only in ai_fetches, referral sources only
// in hits) report zero on the side that cannot contribute.
type AIActivityStat struct {
	Name        string `json:"name"`
	Value       int    `json:"value"`
	TrackedHits int    `json:"tracked_hits"`
	FetchCount  int    `json:"fetch_count"`
}

// AIActivitySeriesPoint is one bucket of the merged AI activity series.
// ReferralVisits counts distinct sessions inside the bucket, so bucket values
// are intentionally non-additive across the range — the same session spanning
// two buckets counts in both.
type AIActivitySeriesPoint struct {
	Time           time.Time `json:"time"`
	AIRequests     int       `json:"ai_requests"`
	TrackedHits    int       `json:"tracked_hits"`
	FetchCount     int       `json:"fetch_count"`
	ReferralVisits int       `json:"referral_visits"`
}

// AIActivityScalars are the merged counters shared by the current range and the
// optional comparison range of an AI activity report.
type AIActivityScalars struct {
	AIRequests     int `json:"ai_requests"`
	TrackedHits    int `json:"tracked_hits"`
	FetchCount     int `json:"fetch_count"`
	ReferralVisits int `json:"referral_visits"`
	PathsCrawled   int `json:"paths_crawled"`
	UniqueAgents   int `json:"unique_agents"`
	Pageviews      int `json:"pageviews"`
}

// AIActivityReport is the unified AI activity report: one merged view over
// tracked AI hits (classified at query time from the user agent and referrer)
// and server-log AI fetch records. Every count follows the same rule —
// tracked hits plus fetch records.
type AIActivityReport struct {
	AIActivityScalars

	// Depth scalars describe the fetch side only: tracked hits carry no status
	// code, response time, or transferred bytes.
	ErrorRate4xx     float64 `json:"error_rate_4xx"`
	ErrorRate5xx     float64 `json:"error_rate_5xx"`
	MedianResponseMs int     `json:"median_response_ms"`
	TotalBytes       int64   `json:"total_bytes"`

	TopAgents        []AIActivityStat `json:"top_agents"`
	TopCategories    []AIActivityStat `json:"top_categories"`
	TopPaths         []AIActivityStat `json:"top_paths"`
	TopSources       []AIActivityStat `json:"top_sources"`
	TopFamilies      []AIActivityStat `json:"top_families"`
	TopResourceTypes []AIActivityStat `json:"top_resource_types"`
	TopErrorPaths    []AIActivityStat `json:"top_error_paths"`

	TopAgentsByCategory map[string][]AIActivityStat `json:"top_agents_by_category"`

	Series     []AIActivitySeriesPoint `json:"series"`
	Comparison *AIActivityScalars      `json:"comparison,omitempty"`
}

type AIFetchCorrelationSummary struct {
	TotalFetches        int64 `json:"total_fetches"`
	FetchedPaths        int64 `json:"fetched_paths"`
	CorrelatedPaths     int64 `json:"correlated_paths"`
	AIReferredVisits    int64 `json:"ai_referred_visits"`
	UncorrelatedFetches int64 `json:"uncorrelated_fetches"`
}

type AIFetchCitationYieldRow struct {
	Path             string  `json:"path"`
	AssistantName    string  `json:"assistant_name"`
	FetchCount       int64   `json:"fetch_count"`
	AIReferredVisits int64   `json:"ai_referred_visits"`
	CitationYieldPct float64 `json:"citation_yield_pct"`
}

// AIFetchCorrelationPathRow is one path of the citation list: the fetches the
// range recorded for it and the AI-referred sessions that later landed on it.
// Both are distinct counts over the fetch-to-visit join, so a path fetched by
// several agents is one row whose visits count each session once — which is why
// this cannot be reconstructed from the per-pair CitationYield rows.
type AIFetchCorrelationPathRow struct {
	Path             string `json:"path"`
	FetchCount       int64  `json:"fetch_count"`
	AIReferredVisits int64  `json:"ai_referred_visits"`
}

type AIFetchOpportunityRow struct {
	Path             string  `json:"path"`
	FetchCount       int64   `json:"fetch_count"`
	AIReferredVisits int64   `json:"ai_referred_visits"`
	ErrorRequests    int64   `json:"error_requests"`
	ErrorRatePct     float64 `json:"error_rate_pct"`
}

type AIFetchFailureHotspot struct {
	AssistantName string  `json:"assistant_name"`
	PathPrefix    string  `json:"path_prefix"`
	TotalRequests int64   `json:"total_requests"`
	ErrorRequests int64   `json:"error_requests"`
	ErrorRatePct  float64 `json:"error_rate_pct"`
}

type AIFetchCorrelationReport struct {
	Summary       AIFetchCorrelationSummary `json:"summary"`
	CitationYield []AIFetchCitationYieldRow `json:"citation_yield"`
	// CitationPaths is the per-path view of the same data. CitationYield stays
	// per (path, assistant) for API compatibility; only this section is safe to
	// read as a path-keyed list.
	CitationPaths    []AIFetchCorrelationPathRow `json:"citation_paths"`
	OpportunityPages []AIFetchOpportunityRow     `json:"opportunity_pages"`
	FailureHotspots  []AIFetchFailureHotspot     `json:"failure_hotspots"`
}

type EcommerceParams struct {
	SiteID   uuid.UUID
	Start    time.Time
	End      time.Time
	Filters  []Filter
	ItemID   string
	ItemName string
	Limit    int
}

type EcommerceSummary struct {
	Revenue                   float64      `json:"revenue"`
	Orders                    int          `json:"orders"`
	AverageOrderValue         float64      `json:"average_order_value"`
	CheckoutStarts            int          `json:"checkout_starts"`
	CheckoutConversionRate    float64      `json:"checkout_conversion_rate"` // Legacy order-event/start-event percentage, possibly over 100.
	CheckoutSessions          int          `json:"checkout_sessions"`
	CompletedCheckoutSessions int          `json:"completed_checkout_sessions"`
	LinkedOrders              int          `json:"linked_orders"`
	CheckoutCompletionRate    *float64     `json:"checkout_completion_rate"`
	OrderLinkageRate          *float64     `json:"order_linkage_rate"`
	Currency                  string       `json:"currency"`
	TopCities                 []MetricStat `json:"top_cities"`
	TopProviders              []MetricStat `json:"top_providers"`
	TopASNs                   []MetricStat `json:"top_asns"`
}

type EcommerceSeriesPoint struct {
	Time    time.Time `json:"time"`
	Revenue float64   `json:"revenue"`
	Orders  int       `json:"orders"`
}

type EcommerceProductStat struct {
	ItemID   string  `json:"item_id"`
	ItemName string  `json:"item_name"`
	Revenue  float64 `json:"revenue"`
	Orders   int     `json:"orders"`
	Quantity int     `json:"quantity"`
}

type EcommerceSourceStat struct {
	UTMSource   string  `json:"utm_source"`
	UTMMedium   string  `json:"utm_medium"`
	UTMCampaign string  `json:"utm_campaign"`
	Referrer    string  `json:"referrer"`
	Revenue     float64 `json:"revenue"`
	Orders      int     `json:"orders"`
}

type OpportunityEvidence struct {
	ID           string         `json:"id"`
	LabelKey     string         `json:"label_key"`
	Value        string         `json:"value"`
	DetailKey    string         `json:"detail_key,omitempty"`
	DetailParams map[string]any `json:"detail_params,omitempty"`
}

type OpportunityScoreBreakdown struct {
	Sample        int `json:"sample"`
	Impact        int `json:"impact"`
	Urgency       int `json:"urgency"`
	Effort        int `json:"effort"`
	Actionability int `json:"actionability"`
	EvidenceFit   int `json:"evidence_fit"`
	Freshness     int `json:"freshness"`
	Total         int `json:"total"`
}

type OpportunityWindow struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

type OpportunityComparison struct {
	From        time.Time `json:"from"`
	To          time.Time `json:"to"`
	ImpactValue int64     `json:"impact_value"`
}

type OpportunityObservation struct {
	State        string                 `json:"state"`
	From         time.Time              `json:"from"`
	To           time.Time              `json:"to"`
	LastObserved *OpportunityWindow     `json:"last_observed,omitempty"`
	Previous     *OpportunityComparison `json:"previous,omitempty"`
}

const (
	OpportunityObserved   = "observed"
	OpportunityNoSignal   = "no_signal"
	OpportunityIncomplete = "incomplete"
)

// Traffic ranges include both endpoints. Adjacent windows must be one timestamp tick apart.
func (o OpportunityObservation) Follows(from, to time.Time) bool {
	if from.IsZero() || !to.After(from) || to.Sub(from) != o.To.Sub(o.From) {
		return false
	}
	gap := o.From.Sub(to)
	adjacent := gap == time.Nanosecond || gap == time.Microsecond || gap == time.Millisecond || gap == time.Second
	return adjacent && o.From.Equal(o.From.Truncate(gap)) && from.Equal(from.Truncate(gap))
}

type Opportunity struct {
	ID               uuid.UUID                 `json:"id"`
	TeamID           uuid.UUID                 `json:"-"`
	SiteID           uuid.UUID                 `json:"site_id"`
	Kind             string                    `json:"kind"`
	TypeKey          string                    `json:"type_key"`
	TitleKey         string                    `json:"title_key"`
	SummaryKey       string                    `json:"summary_key"`
	ActionKey        string                    `json:"action_key"`
	DigestKey        string                    `json:"digest_key"`
	CopyParams       map[string]any            `json:"copy_params"`
	ImpactValue      string                    `json:"impact_value"`
	ImpactLabelKey   string                    `json:"impact_label_key"`
	Confidence       string                    `json:"confidence"`
	Score            int                       `json:"score"`
	ScoreBreakdown   OpportunityScoreBreakdown `json:"score_breakdown"`
	Status           string                    `json:"status"`
	RouteLabelKey    string                    `json:"route_label_key"`
	RouteParams      map[string]any            `json:"route_params"`
	RouteIcon        string                    `json:"route_icon"`
	DetectorVersion  string                    `json:"detector_version"`
	Evidence         []OpportunityEvidence     `json:"evidence"`
	CitedEvidenceIDs []string                  `json:"cited_evidence_ids"`
	Observation      *OpportunityObservation   `json:"observation,omitempty"`
	AIRunID          *uuid.UUID                `json:"-"`
	GeneratedAt      time.Time                 `json:"generated_at"`
	CreatedAt        time.Time                 `json:"created_at"`
	UpdatedAt        time.Time                 `json:"updated_at"`
}

type SharedOpportunity struct {
	ID               uuid.UUID                 `json:"id"`
	SiteID           uuid.UUID                 `json:"site_id"`
	Kind             string                    `json:"kind"`
	TypeKey          string                    `json:"type_key"`
	TitleKey         string                    `json:"title_key"`
	SummaryKey       string                    `json:"summary_key"`
	ActionKey        string                    `json:"action_key"`
	DigestKey        string                    `json:"digest_key"`
	CopyParams       map[string]any            `json:"copy_params"`
	ImpactValue      string                    `json:"impact_value"`
	ImpactLabelKey   string                    `json:"impact_label_key"`
	Confidence       string                    `json:"confidence"`
	Score            int                       `json:"score"`
	ScoreBreakdown   OpportunityScoreBreakdown `json:"score_breakdown"`
	Status           string                    `json:"status"`
	RouteLabelKey    string                    `json:"route_label_key"`
	RouteParams      map[string]any            `json:"route_params"`
	RouteIcon        string                    `json:"route_icon"`
	DetectorVersion  string                    `json:"detector_version"`
	Evidence         []OpportunityEvidence     `json:"evidence"`
	CitedEvidenceIDs []string                  `json:"cited_evidence_ids"`
	Observation      *OpportunityObservation   `json:"observation,omitempty"`
	GeneratedAt      time.Time                 `json:"generated_at"`
	CreatedAt        time.Time                 `json:"created_at"`
	UpdatedAt        time.Time                 `json:"updated_at"`
}

type OpportunityListResponse struct {
	Opportunities []Opportunity `json:"opportunities"`
}

type SharedOpportunityListResponse struct {
	Opportunities []SharedOpportunity `json:"opportunities"`
}

type OpportunityStatusUpdateRequest struct {
	Status string `json:"status"`
}

type OpportunityGenerateResponse struct {
	Opportunities []Opportunity `json:"opportunities"`
	AIRunID       *uuid.UUID    `json:"-"`
	AIStatus      string        `json:"ai_status"`
}

type OpportunityDigestPreviewResponse struct {
	Frequency  ReportFrequency                `json:"frequency"`
	ShouldSend bool                           `json:"should_send"`
	Reason     string                         `json:"reason"`
	Items      []OpportunityDigestPreviewItem `json:"items"`
}

type OpportunityDigestPreviewItem struct {
	ID               string                    `json:"id"`
	SiteID           string                    `json:"site_id"`
	Kind             string                    `json:"kind"`
	TypeKey          string                    `json:"type_key"`
	Category         string                    `json:"category"`
	TitleKey         string                    `json:"title_key"`
	ActionKey        string                    `json:"action_key"`
	DigestKey        string                    `json:"digest_key"`
	CopyParams       map[string]any            `json:"copy_params"`
	ImpactValue      string                    `json:"impact_value"`
	ImpactLabelKey   string                    `json:"impact_label_key"`
	Confidence       string                    `json:"confidence"`
	Score            int                       `json:"score"`
	ScoreBreakdown   OpportunityScoreBreakdown `json:"score_breakdown"`
	Status           string                    `json:"status"`
	RouteLabelKey    string                    `json:"route_label_key"`
	RouteParams      map[string]any            `json:"route_params"`
	RouteIcon        string                    `json:"route_icon"`
	Evidence         []OpportunityEvidence     `json:"evidence"`
	CitedEvidenceIDs []string                  `json:"cited_evidence_ids"`
	Observation      *OpportunityObservation   `json:"observation,omitempty"`
}

type GoalStats struct {
	GoalID         uuid.UUID `json:"goal_id"`
	Name           string    `json:"name"`
	Conversions    int       `json:"conversions"`
	ConversionRate float64   `json:"conversion_rate"`
}

type FunnelStepStats struct {
	StepIndex                 int      `json:"step_index"`
	Name                      string   `json:"name"`
	Visitors                  int      `json:"visitors"`
	Dropoff                   int      `json:"dropoff"`
	ConversionRate            float64  `json:"conversion_rate"`
	MedianSecondsFromPrevious *float64 `json:"median_seconds_from_previous,omitempty"`
	MedianDwellSeconds        *float64 `json:"median_dwell_seconds,omitempty"`
}

type FunnelBreakdownSegment struct {
	Value                 string            `json:"value"`
	IsOther               bool              `json:"is_other,omitempty"`
	Steps                 []FunnelStepStats `json:"steps"`
	TotalEntries          int               `json:"total_entries"`
	TotalCompletions      int               `json:"total_completions"`
	OverallConversionRate float64           `json:"overall_conversion_rate"`
	OverallMedianSeconds  *float64          `json:"overall_median_seconds,omitempty"`
}

type FunnelBreakdown struct {
	Dimension string                   `json:"dimension"`
	Limit     int                      `json:"limit"`
	Segments  []FunnelBreakdownSegment `json:"segments"`
}

type FunnelStats struct {
	FunnelID              uuid.UUID         `json:"funnel_id"`
	Name                  string            `json:"name"`
	Steps                 []FunnelStepStats `json:"steps"`
	TotalEntries          int               `json:"total_entries"`
	TotalCompletions      int               `json:"total_completions"`
	OverallConversionRate float64           `json:"overall_conversion_rate"`
	OverallMedianSeconds  *float64          `json:"overall_median_seconds,omitempty"`
	Breakdown             *FunnelBreakdown  `json:"breakdown,omitempty"`
}

type HitQueryParams struct {
	SiteID    uuid.UUID
	UserID    uuid.UUID
	Start     time.Time
	End       time.Time
	Query     string
	SortField string
	SortOrder string
	Limit     int
	Offset    int
	Filters   []Filter
	GoalIDs   []uuid.UUID
	FunnelIDs []uuid.UUID
}

type FilterOperator string

const (
	FilterEqual       FilterOperator = "eq"
	FilterNotEqual    FilterOperator = "neq"
	FilterContains    FilterOperator = "contains"
	FilterNotContains FilterOperator = "not_contains"
)

func (op FilterOperator) Effective() FilterOperator {
	if op == "" {
		return FilterEqual
	}
	return op
}

type Filter struct {
	Type     string         `json:"type"`
	Operator FilterOperator `json:"operator,omitempty"`
	Value    string         `json:"value"`
}

type PaginatedHits struct {
	Data  []Hit `json:"data"`
	Total int   `json:"total"`
}

type SiteMember struct {
	ID      uuid.UUID `json:"id"`
	UserID  uuid.UUID `json:"user_id"`
	Email   string    `json:"email"`
	Role    string    `json:"role"`
	AddedAt time.Time `json:"added_at"`
}

type Team struct {
	SSORequired  bool              `json:"sso_required,omitzero"`
	ID           uuid.UUID         `json:"id"`
	Name         string            `json:"name"`
	LogoURL      string            `json:"logo_url"`
	Role         string            `json:"role"`
	CreatedAt    time.Time         `json:"created_at"`
	Usage        *TeamUsageSummary `json:"usage,omitempty"`
	Entitlements *TeamEntitlements `json:"entitlements,omitempty"`
	Plan         *TeamPlan         `json:"plan,omitempty"`
}

type TeamUsageSummary struct {
	CurrentMonthlyHits    int64 `json:"current_monthly_hits,omitempty"`
	CurrentSites          int   `json:"current_sites"`
	CurrentMembers        int   `json:"current_members"`
	CurrentPendingInvites int   `json:"current_pending_invites"`
}

type TeamEntitlements struct {
	MaxMonthlyHits                int  `json:"max_monthly_hits"`
	MaxAskAIAnswersPerDay         int  `json:"max_ask_ai_answers_per_day"`
	MaxSitesPerTeam               int  `json:"max_sites_per_team"`
	MaxTeamMembers                int  `json:"max_team_members"`
	MaxRetentionDays              int  `json:"max_retention_days"`
	AllowSSO                      bool `json:"allow_sso"`
	AllowCustomBranding           bool `json:"allow_custom_branding"`
	AllowExternalReportRecipients bool `json:"allow_external_report_recipients"`
}

type TeamPlan struct {
	Code       string `json:"code"`
	Name       string `json:"name"`
	UpgradeURL string `json:"upgrade_url,omitempty"`
	SupportURL string `json:"support_url,omitempty"`
}

type TeamSSOConfig struct {
	RequiredFrom           *time.Time `json:"required_from,omitempty"`
	VerificationTXT        string     `json:"verification_txt,omitempty"`
	ProviderType           string     `json:"provider_type"`
	IssuerURL              string     `json:"issuer_url"`
	ClientID               string     `json:"client_id"`
	ClientSecretConfigured bool       `json:"client_secret_configured"`
	AllowedDomains         []string   `json:"allowed_domains"`
	EmailClaim             string     `json:"email_claim"`
	DisplayNameClaim       string     `json:"display_name_claim"`
	AutoProvision          bool       `json:"auto_provision"`
	Enabled                bool       `json:"enabled"`
	CallbackURL            string     `json:"callback_url"`
	UpdatedAt              time.Time  `json:"updated_at"`
}

type SSOAvailability struct {
	Enabled  bool `json:"enabled"`
	Required bool `json:"required,omitzero"`
}

type SSOStartResponse struct {
	AuthURL string `json:"auth_url"`
}

type SocialProvider struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

type SocialProvidersResponse struct {
	Providers     []SocialProvider `json:"providers"`
	SignupEnabled bool             `json:"signup_enabled"`
}

type CloudPlanPrice struct {
	AmountMinor       int64  `json:"amount_minor"`
	Currency          string `json:"currency"`
	PurchaseReviewURL string `json:"purchase_review_url,omitempty"`
}

type CloudPlanTier struct {
	Code         string                    `json:"code"`
	Name         string                    `json:"name"`
	Entitlements TeamEntitlements          `json:"entitlements"`
	Prices       map[string]CloudPlanPrice `json:"prices,omitempty"`
}

type CloudStatus struct {
	PromotionConfigured bool   `json:"promotion_configured,omitzero"`
	Hosted              bool   `json:"hosted"`
	SignupEnabled       bool   `json:"signup_enabled"`
	Jurisdiction        string `json:"jurisdiction,omitempty"`
	Region              string `json:"region,omitempty"`
	UpgradeURL          string `json:"upgrade_url,omitempty"`
	SupportURL          string `json:"support_url,omitempty"`
}

type TeamMember struct {
	SSOStatus string    `json:"sso_status,omitempty"`
	ID        uuid.UUID `json:"id"`
	UserID    uuid.UUID `json:"user_id"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	AddedAt   time.Time `json:"added_at"`
}

type TeamInvite struct {
	ID                    uuid.UUID  `json:"id"`
	TeamID                uuid.UUID  `json:"team_id"`
	Email                 string     `json:"email"`
	Role                  string     `json:"role"`
	InvitedUserID         *uuid.UUID `json:"invited_user_id,omitempty"`
	Status                string     `json:"status"`
	RequiresPasswordSetup bool       `json:"requires_password_setup"`
	CreatedBy             *uuid.UUID `json:"created_by,omitempty"`
	CreatedAt             time.Time  `json:"created_at"`
	ExpiresAt             time.Time  `json:"expires_at"`
	AcceptedAt            *time.Time `json:"accepted_at,omitempty"`
	RevokedAt             *time.Time `json:"revoked_at,omitempty"`
}

type TeamAuditEntry struct {
	ID                 uuid.UUID  `json:"id"`
	TeamID             uuid.UUID  `json:"team_id"`
	Action             string     `json:"action"`
	Details            string     `json:"details"`
	ActorUserID        *uuid.UUID `json:"actor_user_id,omitempty"`
	ActorEmail         string     `json:"actor_email,omitempty"`
	ActorEmailSnapshot string     `json:"actor_email_snapshot,omitempty"`
	ActorRoleSnapshot  string     `json:"actor_role_snapshot,omitempty"`
	TargetUserID       *uuid.UUID `json:"target_user_id,omitempty"`
	TargetEmail        string     `json:"target_email,omitempty"`
	TargetType         string     `json:"target_type,omitempty"`
	TargetID           string     `json:"target_id,omitempty"`
	TargetLabel        string     `json:"target_label,omitempty"`
	Outcome            string     `json:"outcome,omitempty"`
	IPAddress          string     `json:"ip_address,omitempty"`
	IPCountryCode      string     `json:"ip_country_code,omitempty"`
	UserAgent          string     `json:"user_agent,omitempty"`
	RequestID          string     `json:"request_id,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
}

type TeamAuditListResponse struct {
	Entries []TeamAuditEntry `json:"entries"`
	Total   int              `json:"total"`
	Limit   int              `json:"limit"`
	Offset  int              `json:"offset"`
	HasMore bool             `json:"has_more"`
	Action  string           `json:"action,omitempty"`
}

type AdminTeam struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	IsDefault   bool      `json:"is_default"`
	IsArchived  bool      `json:"is_archived"`
	MemberCount int       `json:"member_count"`
	SiteCount   int       `json:"site_count"`
	CreatedAt   time.Time `json:"created_at"`
}

type AdminDeleteUserSite struct {
	ID     uuid.UUID `json:"id"`
	TeamID uuid.UUID `json:"team_id"`
	UserID uuid.UUID `json:"user_id"`
	Domain string    `json:"domain"`
}

type AdminDeleteUserBlockedResponse struct {
	ConsequenceHash string                `json:"consequence_hash"`
	CanForce        bool                  `json:"can_force"`
	Sites           []AdminDeleteUserSite `json:"sites"`
	Status          string                `json:"status"`
	Code            string                `json:"code"`
	Message         string                `json:"message"`
	Teams           []Team                `json:"teams"`
}

type AdminDeleteTeamResponse struct {
	Status string    `json:"status"`
	TeamID uuid.UUID `json:"team_id"`
	Name   string    `json:"name"`
}

type AdminDisableUserMFAResponse struct {
	Status              string `json:"status"`
	TOTPDisabled        bool   `json:"totp_disabled"`
	PasskeysDeleted     int    `json:"passkeys_deleted"`
	SessionsInvalidated int    `json:"sessions_invalidated"`
}

type IPExclusion struct {
	ID          uuid.UUID  `json:"id"`
	Scope       string     `json:"scope,omitempty"`
	TeamID      *uuid.UUID `json:"team_id,omitempty"`
	SiteID      *uuid.UUID `json:"site_id,omitempty"`
	Type        string     `json:"type"`
	CIDR        string     `json:"cidr,omitempty"`
	CountryCode string     `json:"country_code,omitempty"`
	UserAgent   string     `json:"user_agent,omitempty"`
	Path        string     `json:"path,omitempty"`
	Description string     `json:"description,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	CreatedBy   *uuid.UUID `json:"created_by,omitempty"`
	Inherited   bool       `json:"inherited"`
}

// Annotation is a team-visible note on a site's timeline. EndsAt is nil for a
// single point in time.
type Annotation struct {
	ID        uuid.UUID  `json:"id"`
	SiteID    uuid.UUID  `json:"site_id"`
	StartsAt  time.Time  `json:"starts_at"`
	EndsAt    *time.Time `json:"ends_at,omitempty"`
	Body      string     `json:"body"`
	CreatedAt time.Time  `json:"created_at"`
}

// AnnotationInput is the writable part of an Annotation.
type AnnotationInput struct {
	StartsAt time.Time  `json:"starts_at"`
	EndsAt   *time.Time `json:"ends_at,omitempty"`
	Body     string     `json:"body"`
}

// ReportFrequency is the cadence for scheduled analytics emails.
type ReportFrequency string

const (
	ReportFrequencyDaily   ReportFrequency = "daily"
	ReportFrequencyWeekly  ReportFrequency = "weekly"
	ReportFrequencyMonthly ReportFrequency = "monthly"
)

// Instance audit log types
type InstanceAuditEntry struct {
	ID                 uuid.UUID  `json:"id"`
	CreatedAt          time.Time  `json:"created_at"`
	ActorID            *uuid.UUID `json:"actor_id,omitempty"`
	TeamID             *uuid.UUID `json:"team_id,omitempty"`
	TargetUserID       *uuid.UUID `json:"target_user_id,omitempty"`
	ActorEmailSnapshot string     `json:"actor_email_snapshot"`
	ActorRoleSnapshot  string     `json:"actor_role_snapshot"`
	Action             string     `json:"action"`
	TargetType         string     `json:"target_type,omitempty"`
	TargetID           string     `json:"target_id,omitempty"`
	TargetLabel        string     `json:"target_label,omitempty"`
	Outcome            string     `json:"outcome"`
	IPAddress          string     `json:"ip_address,omitempty"`
	IPCountryCode      string     `json:"ip_country_code,omitempty"`
	UserAgent          string     `json:"user_agent,omitempty"`
	RequestID          string     `json:"request_id,omitempty"`
	Details            string     `json:"details,omitempty"`
}

type InstanceAuditListResponse struct {
	Entries []InstanceAuditEntry `json:"entries"`
	Total   int                  `json:"total"`
	Limit   int                  `json:"limit"`
	Offset  int                  `json:"offset"`
	HasMore bool                 `json:"has_more"`
}

// System health types
type SystemFeatureStatus struct {
	Key     string `json:"key"`
	Enabled bool   `json:"enabled"`
	Detail  string `json:"detail,omitempty"`
}

type SystemInfo struct {
	Version         string                `json:"version"`
	RuntimeMode     string                `json:"runtime_mode"`
	Uptime          string                `json:"uptime"`
	PublicURL       string                `json:"public_url"`
	EnabledFeatures []SystemFeatureStatus `json:"enabled_features"`
	ConfigFlags     map[string]any        `json:"config_flags"`
}

type SystemAIStatus struct {
	Status              string     `json:"status"`
	Enabled             bool       `json:"enabled"`
	Configured          bool       `json:"configured"`
	AskAIEnabled        bool       `json:"ask_ai_enabled"`
	AskAIAvailable      bool       `json:"ask_ai_available"`
	ConfigMode          string     `json:"config_mode"`
	Provider            string     `json:"provider,omitempty"`
	Model               string     `json:"model,omitempty"`
	BaseURLConfigured   bool       `json:"base_url_configured"`
	Region              string     `json:"region,omitempty"`
	LastSuccessAt       *time.Time `json:"last_success_at,omitempty"`
	LastAttemptAt       *time.Time `json:"last_attempt_at,omitempty"`
	LastErrorCategory   string     `json:"last_error_category,omitempty"`
	RequestsUsed        int        `json:"requests_used"`
	RequestLimit        int        `json:"request_limit"`
	TokensUsed          int        `json:"tokens_used"`
	TokenLimit          int        `json:"token_limit"`
	BudgetWindowMinutes int        `json:"budget_window_minutes"`
	BudgetExhausted     bool       `json:"budget_exhausted"`
}

type AskAIRequest struct {
	Query   string         `json:"query"`
	From    string         `json:"from,omitempty"`
	To      string         `json:"to,omitempty"`
	Route   string         `json:"route,omitempty"`
	Filters []AskAIFilter  `json:"filters,omitempty"`
	History []AskAIMessage `json:"history,omitempty"`
}

type AskAIFilter = Filter

type AskAIMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type AskAIResponse struct {
	RunID          string          `json:"run_id"`
	AnswerMarkdown string          `json:"answer_markdown"`
	Citations      []AskAICitation `json:"citations"`
	FailedReads    []AskAICitation `json:"failed_reads,omitempty"`
	Charts         []AskAIChart    `json:"charts"`
	Actions        []AskAIAction   `json:"actions"`
}

type AskAIStreamEvent struct {
	Type          string         `json:"type"`
	Status        string         `json:"status,omitempty"`
	MessageKey    string         `json:"message_key,omitempty"`
	ToolCallID    string         `json:"tool_call_id,omitempty"`
	ToolName      string         `json:"tool_name,omitempty"`
	DeltaMarkdown string         `json:"delta_markdown,omitempty"`
	Response      *AskAIResponse `json:"response,omitempty"`
	Error         string         `json:"error,omitempty"`
}

type AskAIHistoryResponse struct {
	Entries []AskAIHistoryEntry `json:"entries"`
	Total   int                 `json:"total"`
	Limit   int                 `json:"limit"`
	Offset  int                 `json:"offset"`
	HasMore bool                `json:"has_more"`
}

type AskAIHistoryEntry struct {
	RunID               string    `json:"run_id"`
	CreatedAt           time.Time `json:"created_at"`
	Status              string    `json:"status"`
	ErrorCategory       string    `json:"error_category,omitempty"`
	Provider            string    `json:"provider,omitempty"`
	Model               string    `json:"model,omitempty"`
	TemplateVersion     string    `json:"template_version,omitempty"`
	InputHash           string    `json:"input_hash,omitempty"`
	OutputHash          string    `json:"output_hash,omitempty"`
	AnswerChars         int       `json:"answer_chars"`
	CitationCount       int       `json:"citation_count"`
	ChartCount          int       `json:"chart_count"`
	ActionCount         int       `json:"action_count"`
	ChartTypes          []string  `json:"chart_types"`
	ActionTypes         []string  `json:"action_types"`
	InputTokens         int       `json:"input_tokens"`
	OutputTokens        int       `json:"output_tokens"`
	TotalTokens         int       `json:"total_tokens"`
	ToolCallCount       int       `json:"tool_call_count"`
	LifecycleEventCount int       `json:"lifecycle_event_count"`
	ToolNames           []string  `json:"tool_names"`
}

type AskAICitation struct {
	Label       string `json:"label"`
	ToolCallID  string `json:"tool_call_id"`
	ToolName    string `json:"tool_name,omitempty"`
	From        string `json:"from,omitempty"`
	To          string `json:"to,omitempty"`
	CompareFrom string `json:"compare_from,omitempty"`
	CompareTo   string `json:"compare_to,omitempty"`
}

type AskAIChart struct {
	SourceID string             `json:"source_id,omitempty"`
	Type     string             `json:"type"`
	Title    string             `json:"title"`
	XKey     string             `json:"x_key,omitempty"`
	Series   []AskAIChartSeries `json:"series,omitempty"`
	Rows     []map[string]any   `json:"rows"`
}

type AskAIChartSeries struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

type AskAIAction struct {
	Type   string `json:"type"`
	Label  string `json:"label"`
	Target string `json:"target"`
	Format string `json:"format,omitempty"`
}

type SystemHealth struct {
	Status   string `json:"status"`
	Database string `json:"database"`
	Workers  string `json:"workers"`
	IsLeader bool   `json:"is_leader"`
}

type SystemSearchConsoleStatus struct {
	Status              string     `json:"status"`
	CredentialsStatus   string     `json:"credentials_status"`
	WorkerStatus        string     `json:"worker_status"`
	SyncStatus          string     `json:"sync_status"`
	ConnectedTeams      int        `json:"connected_teams"`
	MappedSites         int        `json:"mapped_sites"`
	PendingSyncs        int        `json:"pending_syncs"`
	RunningSyncs        int        `json:"running_syncs"`
	FailedSyncs         int        `json:"failed_syncs"`
	NeedsAttentionSyncs int        `json:"needs_attention_syncs"`
	LastSuccessAt       *time.Time `json:"last_success_at,omitempty"`
	LastAttemptAt       *time.Time `json:"last_attempt_at,omitempty"`
	NextRetryAt         *time.Time `json:"next_retry_at,omitempty"`
}

type TenantDBInfo struct {
	TenantID  uuid.UUID `json:"tenant_id"`
	Name      string    `json:"name"`
	IsDefault bool      `json:"is_default"`
	Bytes     int64     `json:"bytes"`
	Path      string    `json:"path"`
}

type SystemStorage struct {
	SharedDBPath  string             `json:"shared_db_path"`
	SharedDBBytes int64              `json:"shared_db_bytes"`
	DataPath      string             `json:"data_path"`
	TenantDBCount int                `json:"tenant_db_count"`
	TenantDBs     []TenantDBInfo     `json:"tenant_dbs,omitempty"`
	SpamCachePath string             `json:"spam_cache_path"`
	BackupPath    string             `json:"backup_path"`
	DiskAvailable int64              `json:"disk_available_bytes"`
	DiskTotal     int64              `json:"disk_total_bytes"`
	DuckDBMemory  []DuckDBMemoryStat `json:"duckdb_memory,omitempty"`
}

// DuckDBMemoryStat is one row of DuckDB's duckdb_memory() breakdown for the
// shared database, e.g. buffer-managed table data or in-memory ART indexes.
type DuckDBMemoryStat struct {
	Tag              string `json:"tag"`
	MemoryBytes      int64  `json:"memory_bytes"`
	TempStorageBytes int64  `json:"temporary_storage_bytes"`
}

type SystemIngestStats struct {
	CountsAvailable  bool    `json:"counts_available"`
	RecentHits       int     `json:"recent_hits"`
	RecentEvents     int     `json:"recent_events"`
	RecentRejections int     `json:"recent_rejections"`
	RecentSpam       int     `json:"recent_spam"`
	HitsPerSecond    float64 `json:"hits_per_second"`
}

type SystemActivationRow struct {
	TeamID         uuid.UUID      `json:"team_id"`
	TeamName       string         `json:"team_name"`
	OwnerEmail     string         `json:"owner_email"`
	PlanCode       string         `json:"plan_code,omitempty"`
	PlanName       string         `json:"plan_name,omitempty"`
	CloudRegion    string         `json:"cloud_region,omitempty"`
	SiteID         uuid.UUID      `json:"site_id"`
	SiteDomain     string         `json:"site_domain"`
	SitesCount     int            `json:"sites_count"`
	ActiveSites    int            `json:"active_sites"`
	Status         TrackingStatus `json:"status"`
	FirstHitAt     *time.Time     `json:"first_hit_at,omitempty"`
	LastHitAt      *time.Time     `json:"last_hit_at,omitempty"`
	LastEventAt    *time.Time     `json:"last_event_at,omitempty"`
	LastEventName  string         `json:"last_event_name,omitempty"`
	HitsLast24h    int            `json:"hits_last_24h"`
	HitsLast7d     int            `json:"hits_last_7d"`
	EventsLast7d   int            `json:"events_last_7d"`
	TrackerSource  string         `json:"tracker_source,omitempty"`
	TrackerVersion string         `json:"tracker_version,omitempty"`
}

type SystemActivationResponse struct {
	Rows    []SystemActivationRow `json:"rows"`
	Total   int                   `json:"total"`
	Limit   int                   `json:"limit"`
	Offset  int                   `json:"offset"`
	HasMore bool                  `json:"has_more"`
}

type SystemBackupStatus struct {
	Enabled        bool       `json:"enabled"`
	Freshness      string     `json:"freshness"`
	ConfigPath     string     `json:"config_path"`
	IntervalMin    int        `json:"interval_min"`
	Retention      int        `json:"retention"`
	LastBackup     *time.Time `json:"last_backup,omitempty"`
	NextBackup     *time.Time `json:"next_backup,omitempty"`
	LastFailedAt   *time.Time `json:"last_failed_at,omitempty"`
	LastError      string     `json:"last_error,omitempty"`
	RecentFailures int        `json:"recent_failures"`
}

type SystemDatabaseStatus struct {
	RecoveryEnabled             bool       `json:"recovery_enabled"`
	AutomaticWALRecoveryEnabled bool       `json:"automatic_wal_recovery_enabled"`
	RecoveryBundleAvailable     bool       `json:"recovery_bundle_available"`
	RemovedUnsafeIndexes        int        `json:"removed_unsafe_indexes"`
	CheckpointIntervalMinutes   int        `json:"checkpoint_interval_min"`
	LastCheckpointAt            *time.Time `json:"last_checkpoint_at,omitempty"`
	LastCheckpointError         string     `json:"last_checkpoint_error,omitempty"`
	LastRecoveryAt              *time.Time `json:"last_recovery_at,omitempty"`
}

type SystemSpamStatus struct {
	DBPath      string     `json:"db_path"`
	LastRefresh *time.Time `json:"last_refresh,omitempty"`
	RuleCount   int        `json:"rule_count"`
	AutoUpdate  bool       `json:"auto_update"`
	LastError   string     `json:"last_error,omitempty"`
}

type SystemCacheEntry struct {
	Size    int    `json:"size"`
	MaxSize int    `json:"max_size"`
	TTL     string `json:"ttl"`
}

type SystemCacheStatus struct {
	PermissionsCache SystemCacheEntry `json:"permissions_cache"`
	APIClientCache   SystemCacheEntry `json:"api_client_cache"`
	RateLimiterCache SystemCacheEntry `json:"rate_limiter_cache"`
	Status           string           `json:"status"`
}

type SystemMailStatus struct {
	Configured  bool       `json:"configured"`
	Driver      string     `json:"driver"`
	Host        string     `json:"host"`
	Port        int        `json:"port"`
	Encryption  string     `json:"encryption"`
	FromAddress string     `json:"from_address"`
	FromName    string     `json:"from_name"`
	Username    string     `json:"username"`
	PasswordSet bool       `json:"password_set"`
	LastTestAt  *time.Time `json:"last_test_at,omitempty"`
	LastTestOK  *bool      `json:"last_test_ok,omitempty"`
}

type SystemActionResponse struct {
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

type EntryJourney struct {
	EntrySource           string   `json:"entry_source"`
	LandingPath           string   `json:"landing_path"`
	NextPath              *string  `json:"next_path"`
	Sessions              int      `json:"sessions"`
	Completions           int      `json:"completions"`
	Rate                  float64  `json:"conversion_rate"`
	MedianDurationSeconds *float64 `json:"median_duration_seconds,omitempty"`
}
type EntryJourneysResponse struct {
	Rows []EntryJourney `json:"rows"`
}
