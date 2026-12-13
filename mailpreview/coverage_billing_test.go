//go:build billing

package mailpreview

import (
	"testing"

	"hitkeep/mailer"
)

// Billing builds include every mailable, so every template must have a fixture.
func TestCatalogCoversEveryTemplate(t *testing.T) {
	covered := map[string]bool{}
	ids := map[string]bool{}
	for _, fixture := range Catalog() {
		if ids[fixture.ID] {
			t.Errorf("duplicate email preview %q", fixture.ID)
		}
		ids[fixture.ID] = true
		covered[fixture.Build("en").Template()] = true
	}
	// Several events intentionally share one body. Detect a dropped scenario
	// even when its template is still exercised by a different delivery.
	for _, id := range []string{
		"password_reset", "mfa_magic_link", "social_confirmation", "management_verification", "deletion_verification", "email_verification",
		"user_invite", "user_invite_existing", "team_invite_new_user", "team_invite_existing_user", "system_test",
		"report_confirmation", "site_report_weekly", "site_report_high_volume", "site_report_empty", "site_report_decline_long", "site_report_external",
		"analytics_digest_weekly", "analytics_digest_single", "opportunity_digest_weekly",
		"traffic_alert", "traffic_alert_spike", "traffic_alert_outage",
		"cloud_welcome_free", "cloud_welcome_paid", "cloud_welcome_no_site", "cloud_zero_hit_day2", "cloud_zero_hit_day6",
		"cloud_free_limit_reminder", "cloud_free_retention_reminder", "cloud_free_retention_pretrim", "cloud_monthly_hit_reminder",
	} {
		if !ids[id] {
			t.Errorf("missing email scenario %q", id)
		}
	}
	for _, name := range mailer.TemplateNames() {
		if !covered[name] {
			t.Errorf("template %s has no fixture in mailpreview", name)
		}
	}
}
