//go:build billing

package mailables

import (
	"html"
	"strings"
	"testing"
	"time"

	"hitkeep/mailer"
)

func TestCloudNoticesRenderForSupportedLocales(t *testing.T) {
	links := CloudLifecycleLinks{
		DashboardURL: "https://app.example/admin/team",
		OverviewURL:  "https://app.example/admin/team/overview",
		DocsURL:      "https://docs.example/guides/introduction/",
	}
	const verification = "https://app.example/api/cloud/signup/verify?token=preview"
	removeAt := time.Date(2026, 10, 7, 1, 0, 0, 0, time.FixedZone("UTC+2", 2*60*60))
	// Use distinctive policy inputs to catch values hardcoded in translations.
	policy := CloudMonthlyHitPolicy{Allowance: 500, Warning: 400, PauseAt: 600, GraceDays: 9}
	for _, locale := range mailer.SupportedLocales() {
		for _, tc := range []struct {
			name    string
			email   mailer.Mailable
			want    []string
			exclude []string
		}{
			{"verify", NewEmailVerification(verification, "Acme", locale), []string{"Acme", verification}, []string{"24 hours"}},
			{"setup", NewCloudWelcome(locale, "Acme", "", true, 61, links), []string{"Acme", "61", links.DashboardURL}, []string{links.DocsURL}},
			{"free", NewCloudWelcome(locale, "Acme", "site.example", true, 61, links), []string{"site.example", "61", links.DashboardURL}, nil},
			{"paid", NewCloudWelcome(locale, "Acme", "site.example", false, 730, links), []string{"site.example", links.DashboardURL}, []string{mailer.Translate(locale, "cloud.retention.label")}},
			{"day2", NewCloudSetupReminder(locale, false, links), []string{links.DocsURL, mailer.Translate(locale, "cloud.setup.body")}, []string{links.OverviewURL}},
			{"day6", NewCloudSetupReminder(locale, true, links), []string{links.DocsURL, mailer.Translate(locale, "cloud.check_setup.body")}, []string{links.OverviewURL}},
			{"retention", NewCloudFreeRetentionReminder(locale, "Acme", "site.example", 61, links), []string{"Acme", "site.example", "61", links.DashboardURL}, nil},
			{"pretrim", NewCloudFreeRetentionPreTrim(locale, "Acme", "site.example", 61, removeAt, links), []string{"site.example", "61", FormatSingleDayLabel(locale, removeAt.UTC()), "UTC", links.DashboardURL}, nil},
			{"limit", NewCloudFreeLimitReminder(locale, "Acme", 13, 17, links), []string{"Acme", "13", "17", links.OverviewURL}, nil},
			{"usage", NewMonthlyHitReminder(locale, policy, links), []string{"400", "500", "600", "UTC", mailer.Translatef(locale, "cloud.monthly_hit_warning.grace", 9), links.OverviewURL}, []string{links.DocsURL}},
		} {
			t.Run(tc.name+"/"+locale, func(t *testing.T) {
				rendered, err := mailer.Render(tc.email, mailer.RenderOptions{})
				if err != nil {
					t.Fatal(err)
				}
				if rendered.Locale != locale || rendered.Subject == "" || rendered.Preheader == "" {
					t.Fatal("missing localized subject or preview")
				}
				for _, part := range []string{html.UnescapeString(rendered.HTML), rendered.Text} {
					for _, want := range tc.want {
						if !strings.Contains(part, want) {
							t.Errorf("missing %q in rendered notice", want)
						}
					}
					for _, unwanted := range append(tc.exclude, "/support/funding/", "/sponsors/", "%!") {
						if strings.Contains(part, unwanted) {
							t.Errorf("unexpected %q in rendered notice", unwanted)
						}
					}
				}
			})
		}
	}
}
