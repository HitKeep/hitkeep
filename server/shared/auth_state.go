package shared

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"

	"hitkeep/database"
	"hitkeep/internal/ttlcache"
)

const (
	authStateCacheSize               = 4096
	pendingTOTPSetupTTL              = 10 * time.Minute
	passkeyRegistrationTTL           = 5 * time.Minute
	passkeyLoginChallengeTTL         = 5 * time.Minute
	googleSearchConsoleOAuthStateTTL = 10 * time.Minute
	ga4OAuthStateTTL                 = 10 * time.Minute
	ga4OAuthTokenTTL                 = time.Hour
	ssoOAuthStateTTL                 = 10 * time.Minute
	socialOAuthStateTTL              = 10 * time.Minute
	socialCompletionTTL              = 5 * time.Minute
)

type PendingTOTPSetup struct {
	Secret    string
	ExpiresAt time.Time
}

type PasskeyRegistrationChallenge struct {
	NativeManagement string

	Challenge     string
	RequestedName string
	ExpiresAt     time.Time
	Session       *webauthn.SessionData
}

type MFAEmailLink struct {
	ChallengeID uuid.UUID
	ReturnPath  string
	ExpiresAt   time.Time
}

type GoogleSearchConsoleOAuthState struct {
	NativeManagement string

	UserID     uuid.UUID
	TeamID     uuid.UUID
	ReturnPath string
	ExpiresAt  time.Time
}

type GA4OAuthState struct {
	UserID     uuid.UUID
	SiteID     uuid.UUID
	ReturnPath string
	ExpiresAt  time.Time
}

type GA4OAuthToken struct {
	UserID      uuid.UUID
	SiteID      uuid.UUID
	AccessToken string
	ExpiresAt   time.Time
}

type ga4TokenKey struct {
	userID uuid.UUID
	siteID uuid.UUID
}

type SSOOAuthState struct {
	ConfirmedUserID uuid.UUID
	Revision        int64
	UserID          uuid.UUID
	TeamID          uuid.UUID
	IssuerURL       string
	ClientID        string
	Email           string
	InviteToken     string
	Nonce           string
	CodeVerifier    string
	ReturnPath      string
	RememberMe      bool
	ExpiresAt       time.Time
}

type SocialOAuthState struct {
	NativeManagement string

	Provider       string
	Flow           string
	InviteToken    string
	ReturnPath     string
	RememberMe     bool
	UserID         uuid.UUID
	Nonce          string
	CodeVerifier   string
	AppleReceiptID string
	ExpiresAt      time.Time
}

type SocialCompletion struct {
	UserID                      uuid.UUID
	AppleClientID               string `json:"-"`
	AppleRefreshTokenCiphertext string `json:"-"`
	Provider                    string
	Subject                     string
	ObservedEmail               string
	EmailVerified               bool
	Flow                        string
	InviteToken                 string
	ReturnPath                  string
	RememberMe                  bool
	ExpiresAt                   time.Time
}

const (
	maxMFAFailures = 5
	mfaCooldown    = 30 * time.Second
)

type loginChallenge struct {
	database.LoginChallenge
	failedAttempts int
	inFlight       bool
	emailTokens    []uuid.UUID
}

type mfaThrottle struct {
	active    uuid.UUID
	failures  int
	retryAt   time.Time
	nextEmail time.Time
}

type AuthStateStore struct {
	nativeMu                sync.Mutex
	accountDeletionAttempts map[[32]byte]accountDeletionAttempt
	nativeEmailReturns      map[[32]byte]nativeEmailReturn
	nativeRequests          map[[32]byte]NativeAuthRequest
	nativeCodes             map[[32]byte][32]byte
	pendingTOTP             *ttlcache.Cache[uuid.UUID, PendingTOTPSetup]
	passkeyRegistrations    *ttlcache.Cache[uuid.UUID, PasskeyRegistrationChallenge]
	mfaEmailLinks           *ttlcache.Cache[uuid.UUID, MFAEmailLink]
	googleSearchConsole     *ttlcache.Cache[uuid.UUID, GoogleSearchConsoleOAuthState]
	ga4OAuthStates          *ttlcache.Cache[uuid.UUID, GA4OAuthState]
	ga4OAuthTokens          *ttlcache.Cache[ga4TokenKey, GA4OAuthToken]
	ga4OAuthMu              sync.Mutex
	ssoOAuth                *ttlcache.Cache[uuid.UUID, SSOOAuthState]
	socialOAuth             *ttlcache.Cache[uuid.UUID, SocialOAuthState]
	socialCompletions       *ttlcache.Cache[uuid.UUID, SocialCompletion]
	socialPOSTReceipts      *ttlcache.Cache[uuid.UUID, SocialPOSTReceipt]
	socialPOSTMu            sync.Mutex
	ssoOAuthMu              sync.Mutex
	socialOAuthMu           sync.Mutex
	googleSearchConsoleMu   sync.Mutex
	socialCompletionMu      sync.Mutex

	mfaResumes              map[uuid.UUID]mfaResume
	loginChallengesMu       sync.Mutex
	loginChallenges         *ttlcache.Cache[uuid.UUID, *loginChallenge]
	mfaThrottles            *ttlcache.Cache[uuid.UUID, mfaThrottle]
	loginChallengeIDsByUser *ttlcache.Cache[uuid.UUID, map[uuid.UUID]struct{}]
}

func NewAuthStateStore() *AuthStateStore {
	return &AuthStateStore{
		mfaResumes:              make(map[uuid.UUID]mfaResume),
		accountDeletionAttempts: make(map[[32]byte]accountDeletionAttempt),
		nativeEmailReturns:      make(map[[32]byte]nativeEmailReturn),
		nativeRequests:          make(map[[32]byte]NativeAuthRequest),
		nativeCodes:             make(map[[32]byte][32]byte),
		pendingTOTP:             ttlcache.New[uuid.UUID, PendingTOTPSetup](authStateCacheSize, pendingTOTPSetupTTL),
		passkeyRegistrations:    ttlcache.New[uuid.UUID, PasskeyRegistrationChallenge](authStateCacheSize, passkeyRegistrationTTL),
		mfaEmailLinks:           ttlcache.New[uuid.UUID, MFAEmailLink](authStateCacheSize, passkeyLoginChallengeTTL),
		googleSearchConsole:     ttlcache.New[uuid.UUID, GoogleSearchConsoleOAuthState](authStateCacheSize, googleSearchConsoleOAuthStateTTL),
		ga4OAuthStates:          ttlcache.New[uuid.UUID, GA4OAuthState](authStateCacheSize, ga4OAuthStateTTL),
		ga4OAuthTokens:          ttlcache.New[ga4TokenKey, GA4OAuthToken](authStateCacheSize, ga4OAuthTokenTTL),
		ssoOAuth:                ttlcache.New[uuid.UUID, SSOOAuthState](authStateCacheSize, ssoOAuthStateTTL),
		socialOAuth:             ttlcache.New[uuid.UUID, SocialOAuthState](authStateCacheSize, socialOAuthStateTTL),
		socialCompletions:       ttlcache.New[uuid.UUID, SocialCompletion](authStateCacheSize, socialCompletionTTL),
		socialPOSTReceipts:      ttlcache.New[uuid.UUID, SocialPOSTReceipt](authStateCacheSize, 90*time.Second),
		loginChallenges:         ttlcache.New[uuid.UUID, *loginChallenge](authStateCacheSize, passkeyLoginChallengeTTL),
		mfaThrottles:            ttlcache.New[uuid.UUID, mfaThrottle](authStateCacheSize, passkeyLoginChallengeTTL),
		loginChallengeIDsByUser: ttlcache.New[uuid.UUID, map[uuid.UUID]struct{}](
			authStateCacheSize,
			passkeyLoginChallengeTTL,
		),
	}
}

func (s *AuthStateStore) CreateSocialOAuthState(state SocialOAuthState) string {
	stateID := uuid.New()
	if s == nil {
		return stateID.String()
	}
	s.socialOAuthMu.Lock()
	defer s.socialOAuthMu.Unlock()
	state.ExpiresAt = state.ExpiresAt.UTC()
	s.socialOAuth.Add(stateID, state)
	return stateID.String()
}

func (s *AuthStateStore) ConsumeSocialOAuthState(rawState string) (SocialOAuthState, bool) {
	if s == nil {
		return SocialOAuthState{}, false
	}
	s.socialOAuthMu.Lock()
	defer s.socialOAuthMu.Unlock()
	stateID, err := uuid.Parse(strings.TrimSpace(rawState))
	if err != nil || stateID == uuid.Nil {
		return SocialOAuthState{}, false
	}
	entry, ok := s.socialOAuth.Get(stateID)
	if !ok {
		return SocialOAuthState{}, false
	}
	s.socialOAuth.Remove(stateID)
	if isExpired(entry.ExpiresAt) {
		return SocialOAuthState{}, false
	}
	return entry, true
}

func (s *AuthStateStore) CreateSocialCompletion(entry SocialCompletion) string {
	tokenID := uuid.New()
	if s == nil {
		return tokenID.String()
	}
	s.socialCompletionMu.Lock()
	defer s.socialCompletionMu.Unlock()
	entry.ExpiresAt = entry.ExpiresAt.UTC()
	s.socialCompletions.Add(tokenID, entry)
	return tokenID.String()
}

func (s *AuthStateStore) GetSocialCompletion(rawToken string) (SocialCompletion, bool) {
	if s == nil {
		return SocialCompletion{}, false
	}
	s.socialCompletionMu.Lock()
	defer s.socialCompletionMu.Unlock()
	return s.getSocialCompletionLocked(rawToken)
}

func (s *AuthStateStore) getSocialCompletionLocked(rawToken string) (SocialCompletion, bool) {
	tokenID, err := uuid.Parse(strings.TrimSpace(rawToken))
	if err != nil || tokenID == uuid.Nil {
		return SocialCompletion{}, false
	}
	entry, ok := s.socialCompletions.Get(tokenID)
	if !ok || isExpired(entry.ExpiresAt) {
		if ok {
			s.socialCompletions.Remove(tokenID)
		}
		return SocialCompletion{}, false
	}
	return entry, true
}

func (s *AuthStateStore) ConsumeSocialCompletion(rawToken string) (SocialCompletion, bool) {
	if s == nil {
		return SocialCompletion{}, false
	}
	s.socialCompletionMu.Lock()
	defer s.socialCompletionMu.Unlock()
	entry, ok := s.getSocialCompletionLocked(rawToken)
	if !ok {
		return SocialCompletion{}, false
	}
	tokenID, _ := uuid.Parse(strings.TrimSpace(rawToken))
	s.socialCompletions.Remove(tokenID)
	return entry, true
}

func (s *AuthStateStore) CreateSSOOAuthState(state SSOOAuthState) string {
	stateID := uuid.New()
	if s == nil {
		return stateID.String()
	}
	s.ssoOAuthMu.Lock()
	defer s.ssoOAuthMu.Unlock()
	state.ExpiresAt = state.ExpiresAt.UTC()
	s.ssoOAuth.Add(stateID, state)
	return stateID.String()
}

func (s *AuthStateStore) ConsumeSSOOAuthState(rawState string) (SSOOAuthState, bool) {
	if s == nil {
		return SSOOAuthState{}, false
	}
	s.ssoOAuthMu.Lock()
	defer s.ssoOAuthMu.Unlock()
	stateID, err := uuid.Parse(strings.TrimSpace(rawState))
	if err != nil || stateID == uuid.Nil {
		return SSOOAuthState{}, false
	}
	entry, ok := s.ssoOAuth.Get(stateID)
	if !ok {
		return SSOOAuthState{}, false
	}
	s.ssoOAuth.Remove(stateID)
	if isExpired(entry.ExpiresAt) {
		return SSOOAuthState{}, false
	}
	return entry, true
}

func (s *AuthStateStore) CreatePendingTOTPSetup(userID uuid.UUID, secret string, expiresAt time.Time) {
	if s == nil {
		return
	}
	s.pendingTOTP.Add(userID, PendingTOTPSetup{
		Secret:    strings.TrimSpace(secret),
		ExpiresAt: expiresAt.UTC(),
	})
}

func (s *AuthStateStore) GetPendingTOTPSetup(userID uuid.UUID) (secret string, expiresAt time.Time, found bool) {
	if s == nil {
		return "", time.Time{}, false
	}

	entry, ok := s.pendingTOTP.Get(userID)
	if !ok || strings.TrimSpace(entry.Secret) == "" {
		return "", time.Time{}, false
	}
	if isExpired(entry.ExpiresAt) {
		s.pendingTOTP.Remove(userID)
		return "", time.Time{}, false
	}

	return entry.Secret, entry.ExpiresAt, true
}

func (s *AuthStateStore) HasPendingTOTPSetup(userID uuid.UUID) bool {
	_, _, found := s.GetPendingTOTPSetup(userID)
	return found
}

func (s *AuthStateStore) DeletePendingTOTPSetup(userID uuid.UUID) {
	if s == nil {
		return
	}
	s.pendingTOTP.Remove(userID)
}

func (s *AuthStateStore) CreatePasskeyChallenge(userID uuid.UUID, challenge string, requestedName string, expiresAt time.Time, session *webauthn.SessionData) {
	if s == nil {
		return
	}
	s.passkeyRegistrations.Add(userID, PasskeyRegistrationChallenge{
		Challenge:     strings.TrimSpace(challenge),
		RequestedName: strings.TrimSpace(requestedName),
		ExpiresAt:     expiresAt.UTC(),
		Session:       session,
	})
}

func (s *AuthStateStore) GetPasskeyChallenge(userID uuid.UUID) (challenge string, requestedName string, expiresAt time.Time, session *webauthn.SessionData, found bool) {
	if s == nil {
		return "", "", time.Time{}, nil, false
	}

	entry, ok := s.passkeyRegistrations.Get(userID)
	if !ok || strings.TrimSpace(entry.Challenge) == "" {
		return "", "", time.Time{}, nil, false
	}
	if isExpired(entry.ExpiresAt) {
		s.passkeyRegistrations.Remove(userID)
		return "", "", time.Time{}, nil, false
	}

	return entry.Challenge, entry.RequestedName, entry.ExpiresAt, entry.Session, true
}

func (s *AuthStateStore) DeletePasskeyChallenge(userID uuid.UUID) {
	if s == nil {
		return
	}
	s.passkeyRegistrations.Remove(userID)
}

func (s *AuthStateStore) CreateMFAEmailLink(challengeID uuid.UUID, returnPath string) (uuid.UUID, int) {
	s.loginChallengesMu.Lock()
	defer s.loginChallengesMu.Unlock()
	entry := s.loginChallengeLocked(challengeID)
	if entry == nil || entry.Flow != "mfa" || !entry.HasUserID || entry.inFlight {
		return uuid.Nil, http.StatusConflict
	}
	throttle, _ := s.mfaThrottles.Get(entry.UserID)
	now := time.Now()
	if now.Before(throttle.nextEmail) || now.Before(throttle.retryAt) {
		return uuid.Nil, http.StatusTooManyRequests
	}
	throttle.nextEmail = now.Add(mfaCooldown)
	s.mfaThrottles.Add(entry.UserID, throttle)
	tokenID := uuid.New()
	entry.emailTokens = append(entry.emailTokens, tokenID)
	s.mfaEmailLinks.Add(tokenID, MFAEmailLink{
		ChallengeID: challengeID,
		ReturnPath:  strings.TrimSpace(returnPath),
		ExpiresAt:   entry.ExpiresAt,
	})
	return tokenID, http.StatusOK
}

func (s *AuthStateStore) ConsumeMFAEmailLink(tokenID uuid.UUID) (MFAEmailLink, database.LoginChallenge, int) {
	s.loginChallengesMu.Lock()
	defer s.loginChallengesMu.Unlock()
	link, ok := s.mfaEmailLinks.Get(tokenID)
	if !ok || isExpired(link.ExpiresAt) {
		return MFAEmailLink{}, database.LoginChallenge{}, http.StatusGone
	}
	entry := s.loginChallengeLocked(link.ChallengeID)
	if entry == nil {
		s.mfaEmailLinks.Remove(tokenID)
		return MFAEmailLink{}, database.LoginChallenge{}, http.StatusGone
	}
	if status := s.beginLoginChallengeLocked(entry); status != http.StatusOK {
		return MFAEmailLink{}, database.LoginChallenge{}, status
	}
	s.completeLoginChallengeLocked(entry)
	return link, entry.LoginChallenge, http.StatusOK
}

func (s *AuthStateStore) CreateGoogleSearchConsoleOAuthState(userID, teamID uuid.UUID, returnPath string, expiresAt time.Time) string {
	stateID := uuid.New()
	if s == nil {
		return stateID.String()
	}
	s.googleSearchConsole.Add(stateID, GoogleSearchConsoleOAuthState{
		UserID:     userID,
		TeamID:     teamID,
		ReturnPath: strings.TrimSpace(returnPath),
		ExpiresAt:  expiresAt.UTC(),
	})
	return stateID.String()
}

func (s *AuthStateStore) ConsumeGoogleSearchConsoleOAuthState(rawState string) (GoogleSearchConsoleOAuthState, bool) {
	if s == nil {
		return GoogleSearchConsoleOAuthState{}, false
	}
	stateID, err := uuid.Parse(strings.TrimSpace(rawState))
	if err != nil || stateID == uuid.Nil {
		return GoogleSearchConsoleOAuthState{}, false
	}
	s.googleSearchConsoleMu.Lock()
	defer s.googleSearchConsoleMu.Unlock()
	entry, ok := s.googleSearchConsole.Get(stateID)
	if !ok {
		return GoogleSearchConsoleOAuthState{}, false
	}
	s.googleSearchConsole.Remove(stateID)
	if isExpired(entry.ExpiresAt) {
		return GoogleSearchConsoleOAuthState{}, false
	}
	return entry, true
}

func (s *AuthStateStore) CreatePasskeyLoginChallenge(challenge string, input database.CreateLoginChallengeInput, expiresAt time.Time, session *webauthn.SessionData) uuid.UUID {
	challengeID := uuid.New()
	if s == nil {
		return challengeID
	}

	flow := strings.TrimSpace(input.Flow)
	if flow == "" {
		flow = "passwordless"
	}

	entry := database.LoginChallenge{
		ID:               challengeID,
		NativeReturnPath: input.NativeReturnPath,
		RememberMe:       input.RememberMe,
		Flow:             flow,
		AuthProvider:     strings.TrimSpace(input.AuthProvider),
		Challenge:        strings.TrimSpace(challenge),
		Session:          session,
		ExpiresAt:        expiresAt.UTC(),
	}
	if input.UserID != nil && *input.UserID != uuid.Nil {
		entry.UserID = *input.UserID
		entry.HasUserID = true
	}

	s.loginChallengesMu.Lock()
	defer s.loginChallengesMu.Unlock()

	s.loginChallenges.Add(challengeID, &loginChallenge{LoginChallenge: entry})
	if entry.HasUserID {
		ids, _ := s.loginChallengeIDsByUser.Peek(entry.UserID)
		if ids == nil {
			ids = make(map[uuid.UUID]struct{})
		}
		for id := range ids {
			if _, ok := s.loginChallenges.Peek(id); !ok {
				delete(ids, id)
			}
		}
		ids[challengeID] = struct{}{}
		s.loginChallengeIDsByUser.Add(entry.UserID, ids)
	}
	return challengeID
}

func (s *AuthStateStore) loginChallengeLocked(id uuid.UUID) *loginChallenge {
	// Keep eviction in creation order so a challenge cannot outlive its user index.
	entry, ok := s.loginChallenges.Peek(id)
	if !ok {
		return nil
	}
	if entry.Challenge == "" || !time.Now().Before(entry.ExpiresAt) {
		s.deleteLoginChallengeLocked(entry)
		return nil
	}
	return entry
}

func (s *AuthStateStore) GetPasskeyLoginChallenge(id uuid.UUID) (database.LoginChallenge, bool) {
	if s == nil {
		return database.LoginChallenge{}, false
	}
	s.loginChallengesMu.Lock()
	defer s.loginChallengesMu.Unlock()
	entry := s.loginChallengeLocked(id)
	if entry == nil {
		return database.LoginChallenge{}, false
	}
	return entry.LoginChallenge, true
}

func (s *AuthStateStore) BeginLoginChallengeVerification(id uuid.UUID) (database.LoginChallenge, int) {
	s.loginChallengesMu.Lock()
	defer s.loginChallengesMu.Unlock()
	entry := s.loginChallengeLocked(id)
	if entry == nil {
		return database.LoginChallenge{}, http.StatusConflict
	}
	if status := s.beginLoginChallengeLocked(entry); status != http.StatusOK {
		return database.LoginChallenge{}, status
	}
	return entry.LoginChallenge, http.StatusOK
}

func (s *AuthStateStore) beginLoginChallengeLocked(entry *loginChallenge) int {
	if entry.inFlight {
		return http.StatusConflict
	}
	switch entry.Flow {
	case "mfa":
		if !entry.HasUserID {
			return http.StatusForbidden
		}
		throttle, _ := s.mfaThrottles.Get(entry.UserID)
		if time.Now().Before(throttle.retryAt) {
			return http.StatusTooManyRequests
		}
		// A fresh password login must not bypass the limit with parallel guesses.
		if active, ok := s.loginChallenges.Peek(throttle.active); ok && active.inFlight && !isExpired(active.ExpiresAt) {
			return http.StatusConflict
		}
		throttle.active = entry.ID
		s.mfaThrottles.Add(entry.UserID, throttle)
	case "passwordless":
	default:
		return http.StatusForbidden
	}
	entry.inFlight = true
	return http.StatusOK
}

func (s *AuthStateStore) FinishLoginChallengeAttempt(id uuid.UUID, invalidCode bool) (invalidated bool) {
	s.loginChallengesMu.Lock()
	defer s.loginChallengesMu.Unlock()
	entry := s.loginChallengeLocked(id)
	if entry == nil || !entry.inFlight {
		return entry == nil
	}
	entry.inFlight = false
	if !invalidCode || entry.Flow != "mfa" {
		return false
	}
	throttle, _ := s.mfaThrottles.Get(entry.UserID)
	throttle.failures++
	if throttle.failures >= maxMFAFailures {
		throttle.retryAt = time.Now().Add(mfaCooldown)
		throttle.failures = 0
	}
	s.mfaThrottles.Add(entry.UserID, throttle)
	entry.failedAttempts++
	if entry.failedAttempts < maxMFAFailures {
		return false
	}
	s.deleteLoginChallengeLocked(entry)
	return true
}

func (s *AuthStateStore) CompleteLoginChallenge(id uuid.UUID) bool {
	s.loginChallengesMu.Lock()
	defer s.loginChallengesMu.Unlock()
	entry := s.loginChallengeLocked(id)
	if entry == nil || !entry.inFlight {
		return false
	}
	s.completeLoginChallengeLocked(entry)
	return true
}

func (s *AuthStateStore) completeLoginChallengeLocked(entry *loginChallenge) {
	if entry.Flow == "mfa" {
		throttle, _ := s.mfaThrottles.Get(entry.UserID)
		s.mfaThrottles.Add(entry.UserID, mfaThrottle{nextEmail: throttle.nextEmail})
	}
	s.deleteLoginChallengeLocked(entry)
}

func (s *AuthStateStore) DeletePasskeyLoginChallenge(id uuid.UUID) {
	if s == nil {
		return
	}
	s.loginChallengesMu.Lock()
	defer s.loginChallengesMu.Unlock()
	if entry, ok := s.loginChallenges.Peek(id); ok {
		s.deleteLoginChallengeLocked(entry)
	}
}

func (s *AuthStateStore) deleteLoginChallengeLocked(entry *loginChallenge) {
	s.loginChallenges.Remove(entry.ID)
	delete(s.mfaResumes, entry.ID)
	for _, token := range entry.emailTokens {
		s.mfaEmailLinks.Remove(token)
	}
	if ids, ok := s.loginChallengeIDsByUser.Peek(entry.UserID); ok {
		delete(ids, entry.ID)
		if len(ids) == 0 {
			s.loginChallengeIDsByUser.Remove(entry.UserID)
		}
	}
}

func (s *AuthStateStore) ClearUser(userID uuid.UUID) {
	if s == nil || userID == uuid.Nil {
		return
	}

	s.InvalidateNativeAuth(userID)

	s.DeletePendingTOTPSetup(userID)
	s.DeletePasskeyChallenge(userID)
	s.ssoOAuthMu.Lock()
	for _, key := range s.ssoOAuth.Keys() {
		if entry, ok := s.ssoOAuth.Peek(key); ok && entry.UserID == userID {
			s.ssoOAuth.Remove(key)
		}
	}
	s.ssoOAuthMu.Unlock()
	s.socialOAuthMu.Lock()
	for _, key := range s.socialOAuth.Keys() {
		if entry, ok := s.socialOAuth.Peek(key); ok && entry.UserID == userID {
			// Receipt creation uses this same OAuth -> POST lock order.
			if receiptID, err := uuid.Parse(entry.AppleReceiptID); err == nil {
				s.socialPOSTMu.Lock()
				s.socialPOSTReceipts.Remove(receiptID)
				s.socialPOSTMu.Unlock()
			}
			s.socialOAuth.Remove(key)
		}
	}
	s.socialOAuthMu.Unlock()
	s.socialCompletionMu.Lock()
	for _, key := range s.socialCompletions.Keys() {
		if entry, ok := s.socialCompletions.Peek(key); ok && entry.UserID == userID {
			s.socialCompletions.Remove(key)
		}
	}
	s.socialCompletionMu.Unlock()
	s.googleSearchConsoleMu.Lock()
	for _, key := range s.googleSearchConsole.Keys() {
		if entry, ok := s.googleSearchConsole.Peek(key); ok && entry.UserID == userID {
			s.googleSearchConsole.Remove(key)
		}
	}

	s.googleSearchConsoleMu.Unlock()
	s.ga4OAuthMu.Lock()
	for _, key := range s.ga4OAuthStates.Keys() {
		if entry, ok := s.ga4OAuthStates.Peek(key); ok && entry.UserID == userID {
			s.ga4OAuthStates.Remove(key)
		}
	}
	for _, key := range s.ga4OAuthTokens.Keys() {
		if key.userID == userID {
			s.ga4OAuthTokens.Remove(key)
		}
	}
	s.ga4OAuthMu.Unlock()

	s.loginChallengesMu.Lock()
	defer s.loginChallengesMu.Unlock()

	s.mfaThrottles.Remove(userID)
	challengeIDs, _ := s.loginChallengeIDsByUser.Peek(userID)
	for id := range challengeIDs {
		if entry, ok := s.loginChallenges.Peek(id); ok {
			s.deleteLoginChallengeLocked(entry)
		}
	}
	s.loginChallengeIDsByUser.Remove(userID)
}

func isExpired(expiresAt time.Time) bool {
	return !expiresAt.IsZero() && time.Now().UTC().After(expiresAt.UTC())
}

func (s *AuthStateStore) BindGoogleSearchConsoleManagement(state, handle string) {
	id, err := uuid.Parse(state)
	if s == nil || err != nil {
		return
	}
	s.googleSearchConsoleMu.Lock()
	defer s.googleSearchConsoleMu.Unlock()
	entry, ok := s.googleSearchConsole.Get(id)
	if ok {
		entry.NativeManagement = handle
		s.googleSearchConsole.Add(id, entry)
	}
}

func (s *AuthStateStore) BindPasskeyManagement(userID uuid.UUID, challenge, handle string) bool {
	if s == nil {
		return false
	}
	entry, ok := s.passkeyRegistrations.Get(userID)
	if !ok || entry.Challenge != challenge {
		return false
	}
	entry.NativeManagement = handle
	s.passkeyRegistrations.Add(userID, entry)
	return true
}
func (s *AuthStateStore) PasskeyManagement(userID uuid.UUID) string {
	if s == nil {
		return ""
	}
	entry, _ := s.passkeyRegistrations.Get(userID)
	return entry.NativeManagement
}

func (s *AuthStateStore) CreateGA4OAuthState(userID, siteID uuid.UUID, returnPath string, expiresAt time.Time) string {
	stateID := uuid.New()
	if s == nil {
		return stateID.String()
	}
	s.ga4OAuthMu.Lock()
	defer s.ga4OAuthMu.Unlock()
	s.ga4OAuthStates.Add(stateID, GA4OAuthState{
		UserID:     userID,
		SiteID:     siteID,
		ReturnPath: returnPath,
		ExpiresAt:  expiresAt.UTC(),
	})
	return stateID.String()
}

func (s *AuthStateStore) ConsumeGA4OAuthState(rawState string) (GA4OAuthState, bool) {
	if s == nil {
		return GA4OAuthState{}, false
	}
	s.ga4OAuthMu.Lock()
	defer s.ga4OAuthMu.Unlock()
	stateID, err := uuid.Parse(strings.TrimSpace(rawState))
	if err != nil || stateID == uuid.Nil {
		return GA4OAuthState{}, false
	}
	entry, ok := s.ga4OAuthStates.Get(stateID)
	if !ok {
		return GA4OAuthState{}, false
	}
	s.ga4OAuthStates.Remove(stateID)
	if isExpired(entry.ExpiresAt) {
		return GA4OAuthState{}, false
	}
	return entry, true
}

func (s *AuthStateStore) PutGA4OAuthToken(userID, siteID uuid.UUID, accessToken string, expiresAt time.Time) {
	if s == nil || userID == uuid.Nil || siteID == uuid.Nil || strings.TrimSpace(accessToken) == "" {
		return
	}
	s.ga4OAuthMu.Lock()
	defer s.ga4OAuthMu.Unlock()
	s.ga4OAuthTokens.Add(ga4TokenKey{userID: userID, siteID: siteID}, GA4OAuthToken{
		UserID:      userID,
		SiteID:      siteID,
		AccessToken: accessToken,
		ExpiresAt:   expiresAt.UTC(),
	})
}

func (s *AuthStateStore) GetGA4OAuthToken(userID, siteID uuid.UUID) (GA4OAuthToken, bool) {
	if s == nil || userID == uuid.Nil || siteID == uuid.Nil {
		return GA4OAuthToken{}, false
	}
	s.ga4OAuthMu.Lock()
	defer s.ga4OAuthMu.Unlock()
	key := ga4TokenKey{userID: userID, siteID: siteID}
	entry, ok := s.ga4OAuthTokens.Get(key)
	if !ok || isExpired(entry.ExpiresAt) {
		if ok {
			s.ga4OAuthTokens.Remove(key)
		}
		return GA4OAuthToken{}, false
	}
	return entry, true
}

func (s *AuthStateStore) DeleteGA4OAuthToken(userID, siteID uuid.UUID) {
	if s == nil || userID == uuid.Nil || siteID == uuid.Nil {
		return
	}
	s.ga4OAuthMu.Lock()
	defer s.ga4OAuthMu.Unlock()
	s.ga4OAuthTokens.Remove(ga4TokenKey{userID: userID, siteID: siteID})
}
