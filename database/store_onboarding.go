package database

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	duckdb "github.com/duckdb/duckdb-go/v2"
	"github.com/google/uuid"

	"hitkeep/api"
)

// OnboardingOptions controls optional instance-gated onboarding steps.
type OnboardingOptions struct {
	IncludeConnectAgent bool
	AgentAudience       string
}

func (s *Store) GetUserOnboarding(ctx context.Context, userID uuid.UUID) (*api.UserOnboarding, error) {
	return s.GetUserOnboardingWithOptions(ctx, userID, OnboardingOptions{}, func(context.Context, uuid.UUID) (*Store, error) {
		return s, nil
	})
}

// GetUserOnboardingWithResolver keeps control-plane onboarding metadata on the
// control store while resolving site activity from the owning tenant store.
func (s *Store) GetUserOnboardingWithResolver(ctx context.Context, userID uuid.UUID, resolve func(context.Context, uuid.UUID) (*Store, error)) (*api.UserOnboarding, error) {
	return s.GetUserOnboardingWithOptions(ctx, userID, OnboardingOptions{}, resolve)
}

// HasActiveOAuthGrantForAudience reports whether the user has a non-revoked,
// unexpired OAuth grant bound to the given resource audience.
func (s *Store) HasActiveOAuthGrantForAudience(ctx context.Context, userID uuid.UUID, audience string) (bool, error) {
	if s == nil || s.db == nil || userID == uuid.Nil || audience == "" {
		return false, nil
	}
	var connected bool
	if err := s.db.QueryRowContext(
		ctx,
		"SELECT EXISTS(SELECT 1 FROM oauth_grants WHERE user_id = ? AND audience = ? AND revoked_at IS NULL AND expires_at > ?)",
		userID.String(), audience, nowUTC(),
	).Scan(&connected); err != nil {
		return false, fmt.Errorf("check active oauth grant: %w", err)
	}
	return connected, nil
}

// GetUserOnboardingWithOptions keeps control-plane onboarding metadata on the
// control store while resolving site activity from the owning tenant store.
func (s *Store) GetUserOnboardingWithOptions(ctx context.Context, userID uuid.UUID, opts OnboardingOptions, resolve func(context.Context, uuid.UUID) (*Store, error)) (*api.UserOnboarding, error) {
	if resolve == nil {
		resolve = func(context.Context, uuid.UUID) (*Store, error) { return s, nil }
	}
	prefs, err := s.GetUserPreferences(ctx, userID)
	if err != nil {
		return nil, err
	}

	sites, err := s.GetSites(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list onboarding sites: %w", err)
	}

	activeTenantID, err := s.GetActiveTenantID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("resolve onboarding active tenant: %w", err)
	}
	memberCount, err := s.CountTeamMembers(ctx, activeTenantID)
	if err != nil {
		return nil, err
	}
	pendingInviteCount, err := s.CountPendingTeamInvites(ctx, activeTenantID)
	if err != nil {
		return nil, err
	}
	intent := ""
	if prefs != nil && prefs.OnboardingIntent != nil {
		intent = *prefs.OnboardingIntent
	}
	progress, err := s.onboardingSiteProgress(ctx, sites, intent, resolve)
	if err != nil {
		return nil, err
	}

	reportScheduled := false
	if err := s.db.QueryRowContext(ctx, `
			SELECT EXISTS (
				SELECT 1
				FROM report_definitions rd
				WHERE rd.status = 'active'
				  AND (
				      rd.owner_user_id = ?
				      OR EXISTS (
				          SELECT 1 FROM tenant_members tm
				          WHERE tm.tenant_id = rd.tenant_id AND tm.user_id = ?
				            AND lower(tm.role) IN ('owner', 'admin')
				      )
				  )
				  AND EXISTS (
				      SELECT 1 FROM report_recipients rr
				      WHERE rr.report_id = rd.id AND rr.opted_out_at IS NULL
				        AND (
				            rr.user_id IS NOT NULL
				            OR (rr.external_email IS NOT NULL AND rr.confirmed_at IS NOT NULL
				                AND rr.consent_version = rd.consent_version)
				        )
				  )
			)
	`, userID, userID).Scan(&reportScheduled); err != nil {
		return nil, fmt.Errorf("check scheduled report onboarding: %w", err)
	}

	siteStep := func(key string, id uuid.UUID) api.OnboardingStep {
		step := api.OnboardingStep{Key: key, Complete: id != uuid.Nil, Current: boolInt(id != uuid.Nil), Target: 1}
		// Completion is shared across accessible sites. Do not invent a target
		// for an unfinished step when the user has several sites to choose from.
		if id == uuid.Nil && len(sites) == 1 {
			id = sites[0].ID
		}
		for _, site := range sites {
			if site.ID == id {
				step.SiteID, step.SiteDomain = id.String(), site.Domain
				break
			}
		}
		return step
	}
	created := siteStep("create_site", uuid.Nil)
	created.Complete, created.Current = len(sites) > 0, len(sites)
	steps := []api.OnboardingStep{created}
	if opts.IncludeConnectAgent {
		agentConnected, err := s.HasActiveOAuthGrantForAudience(ctx, userID, opts.AgentAudience)
		if err != nil {
			return nil, fmt.Errorf("check connect agent onboarding: %w", err)
		}
		steps = append(steps, api.OnboardingStep{Key: "connect_agent", Complete: agentConnected, Current: boolInt(agentConnected), Target: 1})
	}
	steps = append(steps, siteStep("verify_tracking", progress.tracking))
	if intent == "plausible_migration" {
		steps = append(steps, siteStep("import_plausible", progress.imported))
	}
	if intent == "conversions" {
		steps = append(steps, siteStep("create_goal", progress.goal))
	}
	steps = append(steps, api.OnboardingStep{Key: "schedule_report", Complete: reportScheduled, Current: boolInt(reportScheduled), Target: 1}, siteStep("automatic_events", progress.automatic))
	if intent == "portfolio" || memberCount > 1 {
		steps = append(steps, api.OnboardingStep{Key: "invite_teammate", Complete: memberCount > 1 || pendingInviteCount > 0, Current: memberCount + pendingInviteCount, Target: 2})
	}

	complete := true
	for _, step := range steps {
		if !step.Complete {
			complete = false
			break
		}
	}

	return &api.UserOnboarding{
		Intent:    intent,
		Dismissed: prefs != nil && prefs.DismissedOnboardingAt != nil,
		Complete:  complete,
		Steps:     steps,
	}, nil
}

type onboardingSiteProgress struct {
	tracking, automatic, goal, imported uuid.UUID
}

func (s *Store) onboardingSiteProgress(ctx context.Context, sites []api.Site, intent string, resolve func(context.Context, uuid.UUID) (*Store, error)) (onboardingSiteProgress, error) {
	var result onboardingSiteProgress
	byStore := make(map[*Store][]duckdb.UUID)
	ids := make([]duckdb.UUID, 0, len(sites))
	for _, site := range sites {
		store, err := resolve(ctx, site.ID)
		if err != nil {
			return result, fmt.Errorf("resolve onboarding analytics store: %w", err)
		}
		byStore[store] = append(byStore[store], duckdb.UUID(site.ID))
		ids = append(ids, duckdb.UUID(site.ID))
	}
	if intent == "plausible_migration" && len(ids) > 0 {
		err := s.QueryRowOrNil(ctx, `
			SELECT site_id FROM site_imports
			WHERE site_id IN (SELECT unnest(?::UUID[])) AND provider='plausible' AND status='completed'
			ORDER BY site_id LIMIT 1
		`, []any{&result.imported}, ids)
		if err != nil {
			return result, fmt.Errorf("check onboarding imports: %w", err)
		}
	}
	var lastHit, lastAutomatic time.Time
	for store, storeIDs := range byStore {
		err := store.QueryList(ctx, `
			WITH eligible AS (SELECT unnest(?::UUID[]) AS site_id)
			SELECT e.site_id, CASE WHEN a.first_hit_at IS NOT NULL THEN COALESCE(a.last_hit_at, a.first_hit_at) END,
			       a.last_automatic_event_at, ? AND EXISTS (SELECT 1 FROM goals g WHERE g.site_id = e.site_id)
			FROM eligible e LEFT JOIN site_activity_summary a USING (site_id)
			ORDER BY e.site_id
		`, func(rows *sql.Rows) error {
			var id uuid.UUID
			var hit, automatic sql.NullTime
			var hasGoal bool
			if err := rows.Scan(&id, &hit, &automatic, &hasGoal); err != nil {
				return err
			}
			if hit.Valid && hit.Time.After(lastHit) {
				result.tracking, lastHit = id, hit.Time
			}
			if automatic.Valid && automatic.Time.After(lastAutomatic) {
				result.automatic, lastAutomatic = id, automatic.Time
			}
			if hasGoal {
				result.goal = id
			}
			return nil
		}, storeIDs, intent == "conversions")
		if err != nil {
			return result, fmt.Errorf("check onboarding site progress: %w", err)
		}
	}
	return result, nil
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func nowUTC() time.Time {
	return time.Now().UTC()
}
