package database

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	json "hitkeep/jsonapi"
)

const defaultUserLocale = "en"

// GetUserPreferences returns stored preferences or nil if none exist.
func (s *Store) GetUserPreferences(ctx context.Context, userID uuid.UUID) (*api.UserPreferences, error) {
	var defaultLocale sql.NullString
	var intent *string
	var dismissedOnboardingAt sql.NullTime
	var cardOrdersRaw sql.NullString
	var cardSpansRaw sql.NullString
	err := s.QueryRowOrNil(
		ctx,
		"SELECT default_locale, onboarding_intent, dismissed_onboarding_at, metric_card_orders, metric_card_spans FROM user_preferences WHERE user_id = ?",
		[]any{&defaultLocale, &intent, &dismissedOnboardingAt, &cardOrdersRaw, &cardSpansRaw},
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("could not query user preferences: %w", err)
	}
	if !defaultLocale.Valid {
		return nil, nil
	}

	var cardOrders map[string][]string
	if cardOrdersRaw.Valid && strings.TrimSpace(cardOrdersRaw.String) != "" {
		if err := json.Unmarshal([]byte(cardOrdersRaw.String), &cardOrders); err != nil || len(cardOrders) == 0 {
			cardOrders = nil
		}
	}

	var cardSpans map[string]map[string]int
	if cardSpansRaw.Valid && strings.TrimSpace(cardSpansRaw.String) != "" {
		if err := json.Unmarshal([]byte(cardSpansRaw.String), &cardSpans); err != nil || len(cardSpans) == 0 {
			cardSpans = nil
		}
	}

	return &api.UserPreferences{
		DefaultLocale:         defaultLocale.String,
		OnboardingIntent:      intent,
		DismissedOnboardingAt: nullTimePtr(dismissedOnboardingAt),
		MetricCardOrders:      cardOrders,
		MetricCardSpans:       cardSpans,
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
	updateCardOrders := prefs.MetricCardOrders != nil
	updateCardSpans := prefs.MetricCardSpans != nil
	return s.Transact(ctx, func(tx *sql.Tx) error {
		var cardOrdersJSON sql.NullString
		var cardSpansJSON sql.NullString
		if updateCardOrders || updateCardSpans {
			var existingOrdersRaw sql.NullString
			var existingSpansRaw sql.NullString
			err := tx.QueryRowContext(
				ctx,
				"SELECT metric_card_orders, metric_card_spans FROM user_preferences WHERE user_id = ?",
				userID,
			).Scan(&existingOrdersRaw, &existingSpansRaw)
			if err != nil && err != sql.ErrNoRows {
				return fmt.Errorf("could not read metric card layout preferences: %w", err)
			}

			if updateCardOrders {
				merged := make(map[string][]string)
				if existingOrdersRaw.Valid && strings.TrimSpace(existingOrdersRaw.String) != "" {
					_ = json.Unmarshal([]byte(existingOrdersRaw.String), &merged)
				}
				for key, order := range prefs.MetricCardOrders {
					if len(order) == 0 {
						delete(merged, key)
					} else {
						merged[key] = order
					}
				}
				if len(merged) > 0 {
					encoded, err := json.Marshal(merged)
					if err != nil {
						return fmt.Errorf("could not encode metric card orders: %w", err)
					}
					cardOrdersJSON = sql.NullString{String: string(encoded), Valid: true}
				}
			}

			if updateCardSpans {
				merged := make(map[string]map[string]int)
				if existingSpansRaw.Valid && strings.TrimSpace(existingSpansRaw.String) != "" {
					_ = json.Unmarshal([]byte(existingSpansRaw.String), &merged)
				}
				for key, spans := range prefs.MetricCardSpans {
					if len(spans) == 0 {
						delete(merged, key)
						continue
					}
					next := make(map[string]int, len(spans))
					for cardID, span := range spans {
						if span > 0 {
							next[cardID] = span
						}
					}
					if len(next) == 0 {
						delete(merged, key)
					} else {
						merged[key] = next
					}
				}
				if len(merged) > 0 {
					encoded, err := json.Marshal(merged)
					if err != nil {
						return fmt.Errorf("could not encode metric card spans: %w", err)
					}
					cardSpansJSON = sql.NullString{String: string(encoded), Valid: true}
				}
			}
		}

		_, err := tx.ExecContext(ctx, `
			INSERT INTO user_preferences (user_id, default_locale, onboarding_intent, metric_card_orders, metric_card_spans, updated_at)
			VALUES (?, COALESCE(NULLIF(?, ''), ?), NULLIF(?, ''), ?, ?, ?)
			ON CONFLICT (user_id) DO UPDATE SET
				default_locale = CASE WHEN ? THEN excluded.default_locale ELSE user_preferences.default_locale END,
				onboarding_intent = CASE WHEN ? THEN excluded.onboarding_intent ELSE user_preferences.onboarding_intent END,
				metric_card_orders = CASE WHEN ? THEN excluded.metric_card_orders ELSE user_preferences.metric_card_orders END,
				metric_card_spans = CASE WHEN ? THEN excluded.metric_card_spans ELSE user_preferences.metric_card_spans END,
				updated_at = excluded.updated_at
		`, userID, prefs.DefaultLocale, defaultUserLocale, prefs.OnboardingIntent, cardOrdersJSON, cardSpansJSON, now,
			prefs.DefaultLocale != "", prefs.OnboardingIntent != nil, updateCardOrders, updateCardSpans)
		if err != nil {
			return fmt.Errorf("could not upsert user preferences: %w", err)
		}
		return nil
	})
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
