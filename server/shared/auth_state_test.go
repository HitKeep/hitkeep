package shared

import (
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"

	"hitkeep/database"
)

func TestAuthStateClearUserRemovesOnlyIndexedLoginChallenges(t *testing.T) {
	state := NewAuthStateStore()

	targetUserID := uuid.New()
	otherUserID := uuid.New()
	expiresAt := time.Now().UTC().Add(time.Minute)

	targetChallengeID := state.CreatePasskeyLoginChallenge("target", database.CreateLoginChallengeInput{
		UserID: &targetUserID,
		Flow:   "mfa",
	}, expiresAt, nil)
	otherChallengeID := state.CreatePasskeyLoginChallenge("other", database.CreateLoginChallengeInput{
		UserID: &otherUserID,
		Flow:   "mfa",
	}, expiresAt, nil)
	anonymousChallengeID := state.CreatePasskeyLoginChallenge("anonymous", database.CreateLoginChallengeInput{
		Flow: "passwordless",
	}, expiresAt, nil)

	state.ClearUser(targetUserID)

	if _, found := state.GetPasskeyLoginChallenge(targetChallengeID); found {
		t.Fatal("expected target user's challenge to be cleared")
	}
	if _, found := state.GetPasskeyLoginChallenge(otherChallengeID); !found {
		t.Fatal("expected other user's challenge to remain")
	}
	if _, found := state.GetPasskeyLoginChallenge(anonymousChallengeID); !found {
		t.Fatal("expected anonymous challenge to remain")
	}
}

func TestDeletePasskeyLoginChallengeRemovesIndexedChallenge(t *testing.T) {
	state := NewAuthStateStore()

	userID := uuid.New()
	expiresAt := time.Now().UTC().Add(time.Minute)
	challengeID := state.CreatePasskeyLoginChallenge("challenge", database.CreateLoginChallengeInput{
		UserID: &userID,
		Flow:   "mfa",
	}, expiresAt, nil)

	state.DeletePasskeyLoginChallenge(challengeID)

	if _, found := state.GetPasskeyLoginChallenge(challengeID); found {
		t.Fatal("expected deleted challenge to be removed")
	}

	state.ClearUser(userID)
}

func TestSSOOAuthStateIsOneTimeAndExpires(t *testing.T) {
	stateStore := NewAuthStateStore()
	stateID := stateStore.CreateSSOOAuthState(SSOOAuthState{
		TeamID:       uuid.New(),
		IssuerURL:    "https://id.example.com",
		ClientID:     "hitkeep",
		Email:        "user@example.com",
		InviteToken:  "invite-token",
		Nonce:        "nonce",
		CodeVerifier: "verifier",
		ExpiresAt:    time.Now().UTC().Add(time.Minute),
	})

	state, ok := stateStore.ConsumeSSOOAuthState(stateID)
	if !ok || state.Email != "user@example.com" || state.InviteToken != "invite-token" || state.CodeVerifier != "verifier" {
		t.Fatalf("unexpected SSO state: state=%+v ok=%v", state, ok)
	}
	if _, ok := stateStore.ConsumeSSOOAuthState(stateID); ok {
		t.Fatal("expected SSO state to be one-time")
	}

	expiredID := stateStore.CreateSSOOAuthState(SSOOAuthState{
		TeamID:    uuid.New(),
		ExpiresAt: time.Now().UTC().Add(-time.Second),
	})
	if _, ok := stateStore.ConsumeSSOOAuthState(expiredID); ok {
		t.Fatal("expected expired SSO state to be rejected")
	}
}

func TestSocialOAuthStateAndCompletionAreBoundExpiringAndOneTime(t *testing.T) {
	stateStore := NewAuthStateStore()
	stateID := stateStore.CreateSocialOAuthState(SocialOAuthState{
		Provider: "google", Flow: "login", ReturnPath: "/dashboard", Nonce: "nonce", CodeVerifier: "verifier",
		ExpiresAt: time.Now().Add(time.Minute),
	})
	state, ok := stateStore.ConsumeSocialOAuthState(stateID)
	if !ok || state.Provider != "google" || state.Nonce != "nonce" || state.CodeVerifier != "verifier" {
		t.Fatalf("unexpected social OAuth state: state=%+v ok=%v", state, ok)
	}
	if _, ok := stateStore.ConsumeSocialOAuthState(stateID); ok {
		t.Fatal("social OAuth state should reject replay")
	}
	expiredState := stateStore.CreateSocialOAuthState(SocialOAuthState{ExpiresAt: time.Now().Add(-time.Second)})
	if _, ok := stateStore.ConsumeSocialOAuthState(expiredState); ok {
		t.Fatal("expired social OAuth state should be rejected")
	}

	completionToken := stateStore.CreateSocialCompletion(SocialCompletion{
		Provider: "github", Subject: "immutable-subject", Flow: "login", ExpiresAt: time.Now().Add(time.Minute),
	})
	if completion, ok := stateStore.GetSocialCompletion(completionToken); !ok || completion.Subject != "immutable-subject" {
		t.Fatalf("unexpected social completion preview: completion=%+v ok=%v", completion, ok)
	}
	if _, ok := stateStore.ConsumeSocialCompletion(completionToken); !ok {
		t.Fatal("expected social completion consumption")
	}
	if _, ok := stateStore.GetSocialCompletion(completionToken); ok {
		t.Fatal("social completion should reject replay")
	}
	expiredCompletion := stateStore.CreateSocialCompletion(SocialCompletion{ExpiresAt: time.Now().Add(-time.Second)})
	if _, ok := stateStore.GetSocialCompletion(expiredCompletion); ok {
		t.Fatal("expired social completion should be rejected")
	}

	concurrentToken := stateStore.CreateSocialCompletion(SocialCompletion{ExpiresAt: time.Now().Add(time.Minute)})
	results := make(chan bool, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			_, consumed := stateStore.ConsumeSocialCompletion(concurrentToken)
			results <- consumed
		}()
	}
	close(start)
	consumedCount := 0
	for range 2 {
		if <-results {
			consumedCount++
		}
	}
	if consumedCount != 1 {
		t.Fatalf("expected exactly one concurrent completion consumer, got %d", consumedCount)
	}
}

func TestClearUserRemovesBoundProviderStateOnly(t *testing.T) {
	state := NewAuthStateStore()
	target, other := uuid.New(), uuid.New()
	expiry := time.Now().Add(time.Minute)
	type handles struct{ sso, oauth, completion, console string }
	entries := make(map[uuid.UUID]handles)
	for _, id := range []uuid.UUID{target, other, uuid.Nil} {
		entries[id] = handles{
			sso:        state.CreateSSOOAuthState(SSOOAuthState{UserID: id, ExpiresAt: expiry}),
			oauth:      state.CreateSocialOAuthState(SocialOAuthState{UserID: id, ExpiresAt: expiry}),
			completion: state.CreateSocialCompletion(SocialCompletion{UserID: id, ExpiresAt: expiry}),
			console:    state.CreateGoogleSearchConsoleOAuthState(id, uuid.New(), "/settings", expiry),
		}
	}
	state.ClearUser(target)
	for id, h := range entries {
		want := id != target
		if _, ok := state.ConsumeSSOOAuthState(h.sso); ok != want {
			t.Fatal("SSO cleanup crossed account boundary")
		}
		if _, ok := state.ConsumeSocialOAuthState(h.oauth); ok != want {
			t.Fatal("social OAuth cleanup crossed account boundary")
		}
		if _, ok := state.ConsumeSocialCompletion(h.completion); ok != want {
			t.Fatal("social completion cleanup crossed account boundary")
		}
		if _, ok := state.ConsumeGoogleSearchConsoleOAuthState(h.console); ok != want {
			t.Fatal("Search Console cleanup crossed account boundary")
		}
	}
}

func TestSSOOAuthStateHasOneConcurrentConsumer(t *testing.T) {
	state := NewAuthStateStore()
	handle := state.CreateSSOOAuthState(SSOOAuthState{ExpiresAt: time.Now().Add(time.Minute)})
	results := make(chan bool, 2)
	for range 2 {
		go func() { _, ok := state.ConsumeSSOOAuthState(handle); results <- ok }()
	}
	winners := 0
	for range 2 {
		if <-results {
			winners++
		}
	}
	if winners != 1 {
		t.Fatalf("SSO state consumers=%d", winners)
	}
}

func TestMFAAttemptLimitsAndCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		state := NewAuthStateStore()
		user := uuid.New()
		create := func() uuid.UUID {
			return state.CreatePasskeyLoginChallenge("challenge", database.CreateLoginChallengeInput{Flow: "mfa", UserID: &user}, time.Now().Add(time.Minute), nil)
		}
		begin := func(id uuid.UUID, want int) {
			t.Helper()
			if _, status := state.BeginLoginChallengeVerification(id); status != want {
				t.Fatalf("begin %s: got %d, want %d", id, status, want)
			}
		}
		id := create()
		token, status := state.CreateMFAEmailLink(id, "/")
		if status != http.StatusOK || !state.BindMFAResume(id, "browser", nil, nil) {
			t.Fatal("failed to prepare challenge")
		}
		for range 6 {
			begin(id, http.StatusOK)
			state.FinishLoginChallengeAttempt(id, false)
		}
		for attempt := 1; attempt <= 5; attempt++ {
			begin(id, http.StatusOK)
			begin(id, http.StatusConflict)
			if _, _, status := state.ConsumeMFAEmailLink(token); status != http.StatusConflict {
				t.Fatalf("concurrent email returned %d", status)
			}
			if state.FinishLoginChallengeAttempt(id, true) != (attempt == 5) {
				t.Fatalf("wrong invalidation on attempt %d", attempt)
			}
		}
		if state.loginChallenges.Len() != 0 || len(state.mfaResumes) != 0 || state.loginChallengeIDsByUser.Len() != 0 || state.mfaEmailLinks.Len() != 0 {
			t.Fatal("fifth failure left challenge state")
		}
		first, other := create(), create()
		begin(first, http.StatusTooManyRequests)
		time.Sleep(mfaCooldown)
		for i := range 5 {
			id := []uuid.UUID{first, other}[i%2]
			begin(id, http.StatusOK)
			state.FinishLoginChallengeAttempt(id, true)
		}
		begin(create(), http.StatusTooManyRequests)
		time.Sleep(mfaCooldown)
		begin(first, http.StatusConflict)
		id = create()
		if _, status := state.CreateMFAEmailLink(id, "/"); status != http.StatusOK {
			t.Fatal(status)
		}
		if _, status := state.CreateMFAEmailLink(create(), "/"); status != http.StatusTooManyRequests {
			t.Fatal("fresh challenge bypassed email throttle")
		}
		begin(id, http.StatusOK)
		state.ClearUser(user)
		if state.CompleteLoginChallenge(id) || state.mfaEmailLinks.Len() != 0 {
			t.Fatal("cleared challenge still active")
		}
		id = create()
		begin(id, http.StatusOK)
		time.Sleep(time.Minute)
		if state.CompleteLoginChallenge(id) {
			t.Fatal("expired challenge completed")
		}
	})
}

func TestLoginChallengeCannotOutliveUserIndex(t *testing.T) {
	state := NewAuthStateStore()
	create := func(user uuid.UUID) uuid.UUID {
		return state.CreatePasskeyLoginChallenge("challenge", database.CreateLoginChallengeInput{Flow: "mfa", UserID: &user}, time.Now().Add(time.Minute), nil)
	}
	user := uuid.New()
	id := create(user)
	for range authStateCacheSize - 1 {
		create(uuid.New())
	}
	if _, ok := state.GetPasskeyLoginChallenge(id); !ok {
		t.Fatal("challenge missing before eviction")
	}
	create(uuid.New())
	state.ClearUser(user)
	if _, ok := state.GetPasskeyLoginChallenge(id); ok {
		t.Fatal("challenge survived user index eviction and ClearUser")
	}
}
