//go:build billing

package entitlements

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"hitkeep/database"
)

// EffectiveCloudPlan resolves the billing account's effective plan code and
// name. Accounts whose subscription no longer grants paid access fall back to
// the free plan; unknown statuses keep the paid plan (see
// database.CloudFreeSubscriptionStatuses for the rationale).
func EffectiveCloudPlan(account *database.CloudBillingAccount) (string, string) {
	if account == nil {
		return "", ""
	}
	if database.CloudSubscriptionStatusIsFree(account.SubscriptionStatus) {
		return database.CloudPlanFree, CloudPlanName(database.CloudPlanFree)
	}
	return strings.TrimSpace(account.PlanCode), strings.TrimSpace(account.PlanName)
}

// CloudPlanName returns the display name for a managed-cloud plan code.
func CloudPlanName(code string) string {
	switch code {
	case database.CloudPlanBusiness:
		return "Business"
	case database.CloudPlanPro:
		return "Pro"
	default:
		return "Free"
	}
}

// CloudPlanEntitlements is the canonical plan-to-entitlements table for
// managed-cloud plans. Returns nil for unknown codes.
func CloudPlanEntitlements(code string) *Entitlements {
	switch code {
	case database.CloudPlanBusiness:
		return &Entitlements{
			MaxSitesPerTeam:               50,
			MaxTeamMembers:                20,
			MaxRetentionDays:              1095,
			MaxAskAIAnswersPerDay:         500,
			MaxMonthlyHits:                1_000_000,
			AllowSSO:                      true,
			AllowCustomBranding:           true,
			AllowExternalReportRecipients: true,
			AllowTrafficAlerts:            true,
		}
	case database.CloudPlanPro:
		return &Entitlements{
			MaxSitesPerTeam:               10,
			MaxTeamMembers:                5,
			MaxRetentionDays:              365,
			MaxAskAIAnswersPerDay:         100,
			MaxMonthlyHits:                250_000,
			AllowExternalReportRecipients: true,
			AllowTrafficAlerts:            true,
		}
	case database.CloudPlanFree:
		return &Entitlements{
			MaxSitesPerTeam:       3,
			MaxTeamMembers:        3,
			MaxRetentionDays:      60,
			MaxAskAIAnswersPerDay: 1,
			MaxMonthlyHits:        database.CloudFreePlanMonthlyHitLimit,
		}
	default:
		return nil
	}
}

func (s *Service) cloudBillingAccount(ctx context.Context, teamID uuid.UUID) *database.CloudBillingAccount {
	if s.store == nil {
		return nil
	}
	account, err := s.store.GetCloudBillingAccount(ctx, teamID)
	if err != nil {
		return nil
	}
	return account
}

func (s *Service) cloudBillingTeamPlan(ctx context.Context, teamID uuid.UUID) *PlanInfo {
	account := s.cloudBillingAccount(ctx, teamID)
	if account == nil {
		return nil
	}
	code, name := EffectiveCloudPlan(account)
	return &PlanInfo{Code: code, Name: name}
}

func (s *Service) cloudBillingTeamEntitlements(ctx context.Context, teamID uuid.UUID) *Entitlements {
	account := s.cloudBillingAccount(ctx, teamID)
	if account == nil {
		return nil
	}
	code, _ := EffectiveCloudPlan(account)
	return CloudPlanEntitlements(code)
}

func (s *Service) AllowsCustomBranding(ctx context.Context, actorID, teamID uuid.UUID) bool {
	return !s.cloudHosted() || s.BypassesCloudLimits(ctx, actorID) || s.TeamBypassesCloudLimits(ctx, teamID) || s.TeamEntitlements(ctx, teamID).AllowCustomBranding
}
