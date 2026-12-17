package database

import (
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/singleflight"

	"hitkeep/api"
	"hitkeep/auth"
	"hitkeep/internal/ttlcache"
)

const (
	passwordResetCacheSize = 4096
	passwordResetTTL       = time.Hour

	apiClientAuthCacheSize = 4096
	apiClientAuthTTL       = 5 * time.Minute

	instanceRoleCacheSize = 8192
	instanceRoleTTL       = 30 * time.Second

	siteTenantCacheSize = 16384
	siteTenantTTL       = 30 * time.Second

	// Sized above the site count so junk-domain negative entries do not
	// evict live sites.
	siteDomainCacheSize = 16384
	siteDomainTTL       = 30 * time.Second

	customTrackingDomainCacheSize = 4096
	customTrackingDomainTTL       = 30 * time.Second

	webhookSubscriberCacheSize = 8192
	webhookSubscriberTTL       = 30 * time.Second

	cloudConversionMilestoneCacheSize = 32768
	cloudConversionMilestoneTTL       = 24 * time.Hour
)

type webhookSubscriberCacheKey struct {
	siteID    uuid.UUID
	eventType string
}

type passwordResetEntry struct {
	Email     string
	ExpiresAt time.Time
}

type PendingSignupEntry struct {
	Email           string
	HashedPassword  string
	GivenName       string
	LastName        string
	TeamName        string
	Jurisdiction    string
	Locale          string
	PlanCode        string
	BillingInterval string
	CampaignClickID string
	AcceptedTosAt   time.Time
	ExpiresAt       time.Time
}

type apiClientAuthCacheEntry struct {
	ClientID  uuid.UUID
	ExpiresAt time.Time
}

type runtimeCache struct {
	passwordResetMu         sync.Mutex
	passwordResetsByToken   *ttlcache.Cache[string, passwordResetEntry]
	passwordResetTokenIndex *ttlcache.Cache[string, string]

	apiClientAuthMu        sync.Mutex
	apiClientAuthByToken   *ttlcache.Cache[string, apiClientAuthCacheEntry]
	apiClientTokenByClient *ttlcache.Cache[uuid.UUID, string]

	instanceRoles *ttlcache.Cache[uuid.UUID, auth.InstanceRole]

	siteTenantMu  sync.RWMutex
	siteTenantIDs *ttlcache.Cache[uuid.UUID, uuid.UUID]
	siteTenantSF  singleflight.Group

	// A nil value is a cached negative lookup.
	sitesByDomain *ttlcache.Cache[string, *api.Site]
	siteDomainSF  singleflight.Group

	// A nil value is a cached negative lookup.
	customTrackingByHost *ttlcache.Cache[string, *api.CustomTrackingDomain]
	customTrackingSF     singleflight.Group

	webhookSubscribersMu sync.RWMutex
	webhookSubscribers   *ttlcache.Cache[webhookSubscriberCacheKey, bool]
	webhookSubscribersSF singleflight.Group

	cloudConversionMilestones *ttlcache.Cache[string, bool]
}

func newRuntimeCache() *runtimeCache {
	return &runtimeCache{
		passwordResetsByToken:     ttlcache.New[string, passwordResetEntry](passwordResetCacheSize, passwordResetTTL),
		passwordResetTokenIndex:   ttlcache.New[string, string](passwordResetCacheSize, passwordResetTTL),
		apiClientAuthByToken:      ttlcache.New[string, apiClientAuthCacheEntry](apiClientAuthCacheSize, apiClientAuthTTL),
		apiClientTokenByClient:    ttlcache.New[uuid.UUID, string](apiClientAuthCacheSize, apiClientAuthTTL),
		instanceRoles:             ttlcache.New[uuid.UUID, auth.InstanceRole](instanceRoleCacheSize, instanceRoleTTL),
		siteTenantIDs:             ttlcache.New[uuid.UUID, uuid.UUID](siteTenantCacheSize, siteTenantTTL),
		sitesByDomain:             ttlcache.New[string, *api.Site](siteDomainCacheSize, siteDomainTTL),
		customTrackingByHost:      ttlcache.New[string, *api.CustomTrackingDomain](customTrackingDomainCacheSize, customTrackingDomainTTL),
		webhookSubscribers:        ttlcache.New[webhookSubscriberCacheKey, bool](webhookSubscriberCacheSize, webhookSubscriberTTL),
		cloudConversionMilestones: ttlcache.New[string, bool](cloudConversionMilestoneCacheSize, cloudConversionMilestoneTTL),
	}
}

func normalizeEmailCacheKey(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func (s *Store) storePasswordResetToken(email, token string, expiresAt time.Time) {
	if s == nil || s.runtime == nil {
		return
	}

	emailKey := normalizeEmailCacheKey(email)
	token = strings.TrimSpace(token)
	if emailKey == "" || token == "" {
		return
	}

	s.runtime.passwordResetMu.Lock()
	defer s.runtime.passwordResetMu.Unlock()

	if previousToken, ok := s.runtime.passwordResetTokenIndex.Peek(emailKey); ok && strings.TrimSpace(previousToken) != "" {
		s.runtime.passwordResetsByToken.Remove(previousToken)
	}

	entry := passwordResetEntry{
		Email:     strings.TrimSpace(email),
		ExpiresAt: expiresAt.UTC(),
	}
	s.runtime.passwordResetsByToken.Add(token, entry)
	s.runtime.passwordResetTokenIndex.Add(emailKey, token)
}

func (s *Store) lookupPasswordResetToken(token string, consume bool) (passwordResetEntry, bool, error) {
	if s == nil || s.runtime == nil {
		return passwordResetEntry{}, false, ErrPasswordResetInvalid
	}

	token = strings.TrimSpace(token)
	if token == "" {
		return passwordResetEntry{}, false, ErrPasswordResetInvalid
	}

	s.runtime.passwordResetMu.Lock()
	defer s.runtime.passwordResetMu.Unlock()

	entry, ok := s.runtime.passwordResetsByToken.Get(token)
	if !ok || strings.TrimSpace(entry.Email) == "" {
		return passwordResetEntry{}, false, ErrPasswordResetInvalid
	}
	if !entry.ExpiresAt.IsZero() && time.Now().UTC().After(entry.ExpiresAt.UTC()) {
		s.runtime.passwordResetsByToken.Remove(token)
		s.runtime.passwordResetTokenIndex.Remove(normalizeEmailCacheKey(entry.Email))
		return passwordResetEntry{}, false, ErrPasswordResetExpired
	}
	if consume {
		s.runtime.passwordResetsByToken.Remove(token)
		s.runtime.passwordResetTokenIndex.Remove(normalizeEmailCacheKey(entry.Email))
	}
	return entry, true, nil
}

func (s *Store) deletePasswordResetTokenForEmail(email string) {
	if s == nil || s.runtime == nil {
		return
	}

	emailKey := normalizeEmailCacheKey(email)
	if emailKey == "" {
		return
	}
	s.runtime.passwordResetMu.Lock()
	defer s.runtime.passwordResetMu.Unlock()

	if token, ok := s.runtime.passwordResetTokenIndex.Peek(emailKey); ok {
		s.runtime.passwordResetsByToken.Remove(strings.TrimSpace(token))
	}
	s.runtime.passwordResetTokenIndex.Remove(emailKey)
}

func (s *Store) cacheAPIClientUsage(tokenHash string, clientID uuid.UUID, expiresAt time.Time) {
	if s == nil || s.runtime == nil || strings.TrimSpace(tokenHash) == "" {
		return
	}

	s.runtime.apiClientAuthMu.Lock()
	defer s.runtime.apiClientAuthMu.Unlock()

	s.runtime.apiClientAuthByToken.Add(strings.TrimSpace(tokenHash), apiClientAuthCacheEntry{
		ClientID:  clientID,
		ExpiresAt: expiresAt.UTC(),
	})
	s.runtime.apiClientTokenByClient.Add(clientID, strings.TrimSpace(tokenHash))
}

func (s *Store) apiClientRecentlyUsed(tokenHash string) bool {
	if s == nil || s.runtime == nil || strings.TrimSpace(tokenHash) == "" {
		return false
	}

	s.runtime.apiClientAuthMu.Lock()
	defer s.runtime.apiClientAuthMu.Unlock()

	entry, ok := s.runtime.apiClientAuthByToken.Get(strings.TrimSpace(tokenHash))
	if !ok {
		return false
	}
	if !entry.ExpiresAt.IsZero() && time.Now().UTC().After(entry.ExpiresAt.UTC()) {
		s.runtime.apiClientAuthByToken.Remove(strings.TrimSpace(tokenHash))
		s.runtime.apiClientTokenByClient.Remove(entry.ClientID)
		return false
	}
	return true
}

func (s *Store) invalidateAPIClientAuthCache(clientID uuid.UUID) {
	if s == nil || s.runtime == nil || clientID == uuid.Nil {
		return
	}

	s.runtime.apiClientAuthMu.Lock()
	defer s.runtime.apiClientAuthMu.Unlock()

	if tokenHash, ok := s.runtime.apiClientTokenByClient.Peek(clientID); ok && strings.TrimSpace(tokenHash) != "" {
		s.runtime.apiClientAuthByToken.Remove(tokenHash)
	}
	s.runtime.apiClientTokenByClient.Remove(clientID)
}

func (s *Store) cacheInstanceRole(userID uuid.UUID, role auth.InstanceRole) {
	if s == nil || s.runtime == nil || userID == uuid.Nil {
		return
	}
	s.runtime.instanceRoles.Add(userID, role)
}

func (s *Store) invalidateInstanceRole(userID uuid.UUID) {
	if s == nil || s.runtime == nil || userID == uuid.Nil {
		return
	}
	s.runtime.instanceRoles.Remove(userID)
}

func (s *Store) getCachedSiteTenantID(siteID uuid.UUID) (uuid.UUID, bool) {
	if s == nil || s.runtime == nil || siteID == uuid.Nil {
		return uuid.Nil, false
	}
	return s.runtime.siteTenantIDs.Get(siteID)
}

func (s *Store) cacheSiteTenantID(siteID, tenantID uuid.UUID) {
	if s == nil || s.runtime == nil || siteID == uuid.Nil || tenantID == uuid.Nil {
		return
	}
	s.runtime.siteTenantIDs.Add(siteID, tenantID)
}

func (s *Store) invalidateSiteTenantID(siteID uuid.UUID) {
	if s == nil || s.runtime == nil || siteID == uuid.Nil {
		return
	}
	s.runtime.siteTenantMu.Lock()
	defer s.runtime.siteTenantMu.Unlock()
	s.runtime.siteTenantIDs.Remove(siteID)
}

func cloneSite(input *api.Site) *api.Site {
	if input == nil {
		return nil
	}
	cloned := *input
	return &cloned
}

func cloneCustomTrackingDomain(input *api.CustomTrackingDomain) *api.CustomTrackingDomain {
	if input == nil {
		return nil
	}
	cloned := *input
	cloned.VerifiedAt = cloneTimePtr(input.VerifiedAt)
	cloned.LastCheckedAt = cloneTimePtr(input.LastCheckedAt)
	cloned.LastTLSAskAt = cloneTimePtr(input.LastTLSAskAt)
	return &cloned
}

func cloneTimePtr(input *time.Time) *time.Time {
	if input == nil {
		return nil
	}
	cloned := *input
	return &cloned
}

func (s *Store) getCachedSiteByDomain(domain string) (*api.Site, bool) {
	if s == nil || s.runtime == nil || domain == "" {
		return nil, false
	}
	site, ok := s.runtime.sitesByDomain.Get(domain)
	if !ok {
		return nil, false
	}
	return cloneSite(site), true
}

func (s *Store) cacheSiteByDomain(domain string, site *api.Site) {
	if s == nil || s.runtime == nil || domain == "" {
		return
	}
	s.runtime.sitesByDomain.Add(domain, cloneSite(site))
}

func (s *Store) invalidateSiteDomain(domain string) {
	if s == nil || s.runtime == nil || domain == "" {
		return
	}
	s.runtime.sitesByDomain.Remove(domain)
}

func (s *Store) getCachedCustomTrackingDomain(hostname string) (*api.CustomTrackingDomain, bool) {
	if s == nil || s.runtime == nil || hostname == "" {
		return nil, false
	}
	domain, ok := s.runtime.customTrackingByHost.Get(hostname)
	if !ok {
		return nil, false
	}
	return cloneCustomTrackingDomain(domain), true
}

func (s *Store) cacheCustomTrackingDomain(hostname string, domain *api.CustomTrackingDomain) {
	if s == nil || s.runtime == nil || hostname == "" {
		return
	}
	s.runtime.customTrackingByHost.Add(hostname, cloneCustomTrackingDomain(domain))
}

func (s *Store) invalidateCustomTrackingDomainHost(hostname string) {
	if s == nil || s.runtime == nil || hostname == "" {
		return
	}
	s.runtime.customTrackingByHost.Remove(hostname)
}

func (s *Store) getCachedWebhookSubscribers(key webhookSubscriberCacheKey) (bool, bool) {
	if s == nil || s.runtime == nil || s.runtime.webhookSubscribers == nil {
		return false, false
	}
	return s.runtime.webhookSubscribers.Get(key)
}

func (s *Store) cacheWebhookSubscribers(key webhookSubscriberCacheKey, has bool) {
	if s == nil || s.runtime == nil || s.runtime.webhookSubscribers == nil {
		return
	}
	s.runtime.webhookSubscribers.Add(key, has)
}

func (s *Store) invalidateWebhookSubscribers() {
	if s == nil || s.runtime == nil || s.runtime.webhookSubscribers == nil {
		return
	}
	s.runtime.webhookSubscribersMu.Lock()
	defer s.runtime.webhookSubscribersMu.Unlock()
	s.runtime.webhookSubscribers.Purge()
}

func (s *Store) CacheInstanceRoleSize() int {
	if s == nil || s.runtime == nil || s.runtime.instanceRoles == nil {
		return 0
	}
	return s.runtime.instanceRoles.Len()
}

func (s *Store) CacheAPIClientAuthSize() int {
	if s == nil || s.runtime == nil || s.runtime.apiClientAuthByToken == nil {
		return 0
	}
	s.runtime.apiClientAuthMu.Lock()
	defer s.runtime.apiClientAuthMu.Unlock()
	return s.runtime.apiClientAuthByToken.Len()
}
