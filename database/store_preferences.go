package database

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

const defaultUserLocale = "en"

// GetUserPreferences returns stored preferences or nil if none exist.
func (s *Store) GetUserPreferences(ctx context.Context, userID uuid.UUID) (*api.UserPreferences, error) {
	var defaultLocale sql.NullString
	var intent *string
	var dismissedOnboardingAt sql.NullTime
	err := s.QueryRowOrNil(
		ctx,
		"SELECT default_locale, onboarding_intent, dismissed_onboarding_at FROM user_preferences WHERE user_id = ?",
		[]any{&defaultLocale, &intent, &dismissedOnboardingAt},
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("could not query user preferences: %w", err)
	}
	if !defaultLocale.Valid {
		return nil, nil
	}

	return &api.UserPreferences{
		DefaultLocale: defaultLocale.String, OnboardingIntent: intent,
		DismissedOnboardingAt: nullTimePtr(dismissedOnboardingAt),
	}, nil
}

func (s *Store) GetUserLocale(ctx context.Context, userID uuid.UUID) (string, error) {
	prefs, err := s.GetUserPreferences(ctx, userID)
	if err != nil {
		return "", err
	}
	if prefs == nil || strings.TrimSpace(prefs.DefaultLocale) == "" {
		return defaultUserLocale, nil
	}
	return prefs.DefaultLocale, nil
}

// UpsertUserPreferences inserts or updates user preferences.
func (s *Store) UpsertUserPreferences(ctx context.Context, userID uuid.UUID, prefs api.UserPreferences) error {
	now := time.Now().UTC()
	err := s.Exec(ctx, `
		INSERT INTO user_preferences (user_id, default_locale, onboarding_intent, updated_at)
		VALUES (?, COALESCE(NULLIF(?, ''), ?), NULLIF(?, ''), ?)
		ON CONFLICT (user_id) DO UPDATE SET
			default_locale = CASE WHEN ? THEN excluded.default_locale ELSE user_preferences.default_locale END,
 onboarding_intent = CASE WHEN ? THEN excluded.onboarding_intent ELSE user_preferences.onboarding_intent END,
			updated_at = excluded.updated_at
	`, userID, prefs.DefaultLocale, defaultUserLocale, prefs.OnboardingIntent, now, prefs.DefaultLocale != "", prefs.OnboardingIntent != nil)
	if err != nil {
		return fmt.Errorf("could not upsert user preferences: %w", err)
	}

	return nil
}

func (s *Store) DismissUserOnboarding(ctx context.Context, userID uuid.UUID) error {
	now := time.Now().UTC()
	err := s.Exec(ctx, `
		INSERT INTO user_preferences (user_id, default_locale, dismissed_onboarding_at, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET
			dismissed_onboarding_at = excluded.dismissed_onboarding_at,
			updated_at = excluded.updated_at
	`, userID, defaultUserLocale, now, now)
	if err != nil {
		return fmt.Errorf("could not dismiss onboarding: %w", err)
	}
	return nil
}
