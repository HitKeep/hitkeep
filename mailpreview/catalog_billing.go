//go:build billing

package mailpreview

import (
	"time"

	"hitkeep/mailables"
	"hitkeep/mailer"
)

var cloudLinks = mailables.CloudLifecycleLinks{
	DashboardURL: appURL + "/admin/team",
	OverviewURL:  appURL + "/admin/team/overview",
	DocsURL:      "https://hitkeep.com/guides/introduction/",
}

func init() {
	fixtures = append(fixtures,
		Fixture{ID: "email_verification", Build: func(locale string) mailer.Mailable {
			return mailables.NewEmailVerification(appURL+"/api/cloud/signup/verify?token=preview", "Acme Analytics", locale)
		}},
		Fixture{ID: "cloud_welcome_free", Build: func(locale string) mailer.Mailable {
			return mailables.NewCloudWelcome(locale, "Acme Analytics", "shop.example", true, 60, cloudLinks)
		}},
		Fixture{ID: "cloud_welcome_no_site", Build: func(locale string) mailer.Mailable {
			return mailables.NewCloudWelcome(locale, "Acme Analytics", "", true, 60, cloudLinks)
		}},
		Fixture{ID: "cloud_monthly_hit_reminder", Build: func(locale string) mailer.Mailable {
			return mailables.NewMonthlyHitReminder(locale, mailables.CloudMonthlyHitPolicy{Allowance: 10000, Warning: 8000, PauseAt: 12000, GraceDays: 7}, cloudLinks)
		}},
		Fixture{ID: "cloud_zero_hit_day2", Build: func(locale string) mailer.Mailable { return mailables.NewCloudSetupReminder(locale, false, cloudLinks) }},
		Fixture{ID: "cloud_zero_hit_day6", Build: func(locale string) mailer.Mailable { return mailables.NewCloudSetupReminder(locale, true, cloudLinks) }},
		Fixture{ID: "cloud_welcome_paid", Build: func(locale string) mailer.Mailable {
			return mailables.NewCloudWelcome(locale, "Acme Analytics", "shop.example", false, 730, cloudLinks)
		}},
		Fixture{ID: "cloud_free_retention_reminder", Build: func(locale string) mailer.Mailable {
			return mailables.NewCloudFreeRetentionReminder(locale, "Acme Analytics", "shop.example", 60, cloudLinks)
		}},
		Fixture{ID: "cloud_free_retention_pretrim", Build: func(locale string) mailer.Mailable {
			return mailables.NewCloudFreeRetentionPreTrim(locale, "Acme Analytics", "shop.example", 60, time.Date(2026, time.October, 6, 0, 0, 0, 0, time.UTC), cloudLinks)
		}},
		Fixture{ID: "cloud_free_limit_reminder", Build: func(locale string) mailer.Mailable {
			return mailables.NewCloudFreeLimitReminder(locale, "Acme Analytics", 3, 3, cloudLinks)
		}},
	)
}
