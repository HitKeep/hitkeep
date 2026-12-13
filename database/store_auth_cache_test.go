package database

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func setupAuthStore(t *testing.T) *Store {
	t.Helper()
	return newSharedTestFixtureStore(t)
}

func TestPasswordResetTokensAreReplacedAndConsumedFromCache(t *testing.T) {
	t.Parallel()
	store := setupAuthStore(t)
	ctx := context.Background()

	userID, err := store.CreateUser(ctx, "reset@example.com", "old-hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	firstToken, err := store.CreatePasswordResetToken(ctx, "reset@example.com")
	if err != nil {
		t.Fatalf("create first reset token: %v", err)
	}
	if _, err := store.ResolvePasswordResetEmail(ctx, firstToken); err != nil {
		t.Fatalf("resolve first reset token: %v", err)
	}

	secondToken, err := store.CreatePasswordResetToken(ctx, "reset@example.com")
	if err != nil {
		t.Fatalf("create second reset token: %v", err)
	}
	if firstToken == secondToken {
		t.Fatal("expected distinct reset tokens")
	}

	if _, err := store.ResolvePasswordResetEmail(ctx, firstToken); !errors.Is(err, ErrPasswordResetInvalid) {
		t.Fatalf("expected first token to be invalidated, got %v", err)
	}

	rememberToken, err := store.CreateRememberMeToken(ctx, userID)
	if err != nil {
		t.Fatalf("create remember me token: %v", err)
	}

	if err := store.CompletePasswordReset(ctx, secondToken, "new-hash"); err != nil {
		t.Fatalf("complete password reset: %v", err)
	}

	if _, err := store.ResolvePasswordResetEmail(ctx, secondToken); !errors.Is(err, ErrPasswordResetInvalid) {
		t.Fatalf("expected consumed token to be invalid, got %v", err)
	}

	user, err := store.GetUserByEmail(ctx, "reset@example.com")
	if err != nil {
		t.Fatalf("get user by email: %v", err)
	}
	if user == nil || user.Password != "new-hash" {
		t.Fatalf("expected password to be updated, got %+v", user)
	}

	resolvedUserID, err := store.ValidateRememberMeToken(ctx, rememberToken)
	if err != nil {
		t.Fatalf("validate remember me token: %v", err)
	}
	if resolvedUserID != uuid.Nil {
		t.Fatalf("expected remember me token to be invalidated, got %s", resolvedUserID)
	}
}

func TestValidateRememberMeSessionReturnsExpiry(t *testing.T) {
	t.Parallel()
	store := setupAuthStore(t)
	ctx := context.Background()

	userID, err := store.CreateUser(ctx, "remember@example.com", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	token, err := store.CreateRememberMeToken(ctx, userID)
	if err != nil {
		t.Fatalf("create remember me token: %v", err)
	}

	resolvedUserID, expiresAt, err := store.ValidateRememberMeSession(ctx, token)
	if err != nil {
		t.Fatalf("validate remember me session: %v", err)
	}
	if resolvedUserID != userID {
		t.Fatalf("expected user %s, got %s", userID, resolvedUserID)
	}
	if expiresAt.IsZero() {
		t.Fatal("expected remember me expiry")
	}
}

func TestCreateRememberMeSessionWithDuration(t *testing.T) {
	t.Parallel()
	store := setupAuthStore(t)
	ctx := context.Background()

	userID, err := store.CreateUser(ctx, "remember-duration@example.com", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	token, expiresAt, err := store.CreateRememberMeSessionWithDuration(ctx, userID, 7*24*time.Hour)
	if err != nil {
		t.Fatalf("create remember me session: %v", err)
	}
	if token == "" {
		t.Fatal("expected remember me token")
	}
	if time.Until(expiresAt) < 6*24*time.Hour || time.Until(expiresAt) > 8*24*time.Hour {
		t.Fatalf("expected remember me expiry around 7 days, got %s", expiresAt)
	}
}

func TestRotateRememberMeSessionRequiresLiveMatchingToken(t *testing.T) {
	t.Parallel()
	store := setupAuthStore(t)
	ctx := t.Context()
	owner, err := store.CreateUser(ctx, "owner@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.CreateUser(ctx, "other@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	original, err := store.CreateRememberMeToken(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	assertRejected := func(id uuid.UUID, token string) {
		t.Helper()
		replacement, expiry, err := store.RotateRememberMeSession(ctx, id, token, time.Hour)
		if err != nil || replacement != "" || !expiry.IsZero() {
			t.Fatalf("expected no replacement or deadline: %v", err)
		}
	}
	assertRejected(other, original)
	if id, err := store.ValidateRememberMeToken(ctx, original); err != nil || id != owner {
		t.Fatalf("wrong user consumed the original token: %v", err)
	}
	if err := store.Exec(ctx, "UPDATE remember_me_tokens SET expires_at = ? WHERE token = ?", time.Now().UTC().Add(-time.Hour), original); err != nil {
		t.Fatal(err)
	}
	assertRejected(owner, original)
	assertRejected(owner, "unknown")
}
