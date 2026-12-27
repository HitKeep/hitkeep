//go:build billing

package shared

import (
	"strings"

	"hitkeep/api"
)

func (c *Context) CloudStatus() *api.CloudStatus {
	if c == nil || c.Config == nil || !c.Config.CloudHosted {
		return nil
	}

	// Keep custom labels intact and leave the configured Stripe routing value untouched.
	jurisdiction := strings.TrimSpace(c.Config.CloudJurisdiction)
	switch strings.ToUpper(jurisdiction) {
	case "EU", "US", "EU-CENTRAL-1", "US-EAST-1":
		jurisdiction = NormalizeCloudJurisdiction(jurisdiction)
	}

	return &api.CloudStatus{
		Hosted:              true,
		PromotionConfigured: c.Config.StripePromotionCouponID != "",
		SignupEnabled:       c.Config.CloudSignupEnabled,
		Jurisdiction:        jurisdiction,
		Region:              strings.TrimSpace(c.Config.CloudRegion),
		UpgradeURL:          strings.TrimSpace(c.Config.CloudUpgradeURL),
		SupportURL:          strings.TrimSpace(c.Config.CloudSupportURL),
	}
}
