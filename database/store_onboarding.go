package database

import (
	"context"
	"fmt"
	"time"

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
	firstSiteID := ""
	firstSiteDomain := ""
	if len(sites) > 0 {
		firstSiteID = sites[0].ID.String()
		firstSiteDomain = sites[0].Domain
	}

	intent := ""
	if prefs != nil && prefs.OnboardingIntent != nil {
		intent = *prefs.OnboardingIntent
	}
	var imported, hasGoal bool
	receivedFirstHit, automaticEventSeen := false, false
	for _, site := range sites {
		analyticsStore, err := resolve(ctx, site.ID)
		if err != nil {
			return nil, fmt.Errorf("resolve onboarding analytics store: %w", err)
		}
		if intent == "plausible_migration" && !imported {
			if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM site_imports WHERE site_id=? AND provider='plausible' AND status='completed')", site.ID).Scan(&imported); err != nil {
				return nil, err
			}
		}
		if intent == "conversions" && !hasGoal {
			if err := analyticsStore.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM goals WHERE site_id=?)", site.ID).Scan(&hasGoal); err != nil {
				return nil, err
			}
		}
		status, err := analyticsStore.GetSiteTrackingStatus(ctx, site.ID, nowUTC())
		if err != nil {
			return nil, err
		}
		if status != nil && status.FirstHitAt != nil {
			receivedFirstHit = true
			if firstSiteID == "" {
				firstSiteID = site.ID.String()
				firstSiteDomain = site.Domain
			}
		}
		if status != nil && status.LastAutomaticEventAt != nil {
			automaticEventSeen = true
		}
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

	steps := []api.OnboardingStep{
		{Key: "create_site", Complete: len(sites) > 0, Current: len(sites), Target: 1, SiteID: firstSiteID, SiteDomain: firstSiteDomain},
	}
	if opts.IncludeConnectAgent {
		agentConnected, err := s.HasActiveOAuthGrantForAudience(ctx, userID, opts.AgentAudience)
		if err != nil {
			return nil, fmt.Errorf("check connect agent onboarding: %w", err)
		}
		steps = append(steps, api.OnboardingStep{Key: "connect_agent", Complete: agentConnected, Current: boolInt(agentConnected), Target: 1})
	}
	steps = append(steps, api.OnboardingStep{Key: "verify_tracking", Complete: receivedFirstHit, Current: boolInt(receivedFirstHit), Target: 1, SiteID: firstSiteID, SiteDomain: firstSiteDomain})
	if intent == "plausible_migration" {
		steps = append(steps, api.OnboardingStep{Key: "import_plausible", Complete: imported, SiteID: firstSiteID, SiteDomain: firstSiteDomain, Current: boolInt(imported), Target: 1})
	}
	if intent == "conversions" {
		steps = append(steps, api.OnboardingStep{Key: "create_goal", Complete: hasGoal, SiteID: firstSiteID, SiteDomain: firstSiteDomain, Current: boolInt(hasGoal), Target: 1})
	}
	steps = append(steps, api.OnboardingStep{Key: "schedule_report", Complete: reportScheduled, Current: boolInt(reportScheduled), Target: 1}, api.OnboardingStep{Key: "automatic_events", Complete: automaticEventSeen, Current: boolInt(automaticEventSeen), Target: 1, SiteID: firstSiteID, SiteDomain: firstSiteDomain})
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

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func nowUTC() time.Time {
	return time.Now().UTC()
}
