// Package mailpreview holds the deterministic email fixture catalog shared by
// the render gate and the developer preview tooling.
package mailpreview

import (
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/config"
	"hitkeep/mailables"
	"hitkeep/mailer"
	opportunitysvc "hitkeep/opportunities"
)

// Fixture is one named email variant rendered in every supported locale.
type Fixture struct {
	ID    string
	Build func(locale string) mailer.Mailable
}

// Render uses the actual delivery renderer with deterministic operator settings.
func (f Fixture) Render(locale string) (mailer.Rendered, error) {
	c := &config.Config{CloudHosted: true}
	if f.ID == "system_test" {
		c = &config.Config{MailFromName: "Northwind Studio", MailContactURL: "https://northwind.example/help", MailPrivacyURL: "https://northwind.example/privacy", MailImprintURL: "https://northwind.example/legal"}
	}
	return mailer.Render(f.Build(locale), mailer.RenderOptions{Config: c})
}

// Now is the fixed clock used for every fixture render.
var Now = time.Date(2026, time.September, 29, 8, 0, 0, 0, time.UTC)

const appURL = "https://app.hitkeep.example"
const verificationURL = appURL + "/api/auth/mfa/email-link/verify?token=preview"
const existingInviteURL = appURL + "/login?returnUrl=%2Faccept-invite%3Ftoken%3Dpreview"

func reportURL(page string, site byte, start, end time.Time) string {
	return appURL + "/" + page + "?from=" + start.Format(time.DateOnly) + "&report=true&site=" + fixedUUID(site).String() + "&to=" + end.Format(time.DateOnly)
}

func weeklySiteURL(site byte) string {
	start, end := weekBounds()
	return reportURL("dashboard", site, start, end)
}

const settingsURL = appURL + "/settings/reports?report=00000000-0000-0000-0000-000000000001"

func scheduled(m mailer.Mailable) mailer.Mailable {
	return mailables.WithReportUnsubscribe(m, appURL+"/api/reports/unsubscribe/preview")
}

var fixtures = []Fixture{
	{ID: "traffic_alert", Build: func(locale string) mailer.Mailable {
		return mailables.TrafficAlert{LocaleCode: locale, Domain: "shop.example", Kind: "drop", Observed: 30, Expected: 90, Start: Now.Add(-time.Hour), End: Now}
	}},
	{ID: "traffic_alert_spike", Build: func(locale string) mailer.Mailable {
		return mailables.TrafficAlert{
			LocaleCode: locale, Domain: "shop.example", Kind: "spike", Observed: 1600, Expected: 800,
			Start: Now.Add(-3 * time.Hour), End: Now, Weeks: 4, Sessions: 735, Paths: 48,
			PeakStart: Now.Add(-25 * time.Minute), PeakViews: 960,
		}
	}},
	{ID: "traffic_alert_spike_counts_only", Build: func(locale string) mailer.Mailable {
		return mailables.TrafficAlert{LocaleCode: locale, Domain: "shop.example", Kind: "spike", Observed: 53, Expected: 0, Start: Now.Add(-3 * time.Hour), End: Now, Weeks: 2}
	}},
	{ID: "traffic_alert_outage", Build: func(locale string) mailer.Mailable {
		return mailables.TrafficAlert{LocaleCode: locale, Domain: "shop.example", Kind: "outage", Observed: 0, Expected: 800, Start: Now.Add(-time.Hour), End: Now}
	}},
	{ID: "system_test", Build: func(locale string) mailer.Mailable {
		return mailables.NewSystemTest(locale, Now)
	}},
	{ID: "site_report_weekly", Build: func(locale string) mailer.Mailable {
		return siteReport(locale, "weekly", "shop.example", fullStats(), previousStats(), []int{5200, 6100, 7400, 8100, 7900, 6200, 7313})
	}},
	{ID: "site_report_high_volume", Build: func(locale string) mailer.Mailable {
		current := fullStats()
		current.Pageviews, current.Sessions = 3_104_600_000, 901_230_140
		current.TopPages = metrics("/store/summer/trail-running/lightweight-shoes", 920_345_610, "/", 731_217_000, "/collections/summer", 456_789_123, "/search", 302_419_008, "/checkout", 93_741_503)
		current.TopReferrers = metrics("google.com", 872_043_170, "(Direct)", 623_500_490, "news.example", 418_397_879)
		current.Goals = []api.GoalStats{{Name: "Subscription", Conversions: 5_420_119}, {Name: "Order complete", Conversions: 34_802_144}}
		prev := previousStats()
		prev.Pageviews, prev.Sessions = 2_900_000_000, 820_145_232
		return siteReport(locale, "weekly", "store.example", current, prev, []int{389_200_000, 417_000_000, 432_000_000, 511_400_000, 484_000_000, 450_000_000, 421_000_000})
	}},
	{ID: "site_report_empty", Build: func(locale string) mailer.Mailable {
		return siteReport(locale, "daily", "new.example", mailables.ReportStats{}, mailables.ReportStats{}, nil)
	}},
	{ID: "site_report_decline_long", Build: func(locale string) mailer.Mailable {
		current := fullStats()
		current.Pageviews, current.Sessions = 9120, 3021
		current.TopPages = metrics("/blog/a-very-long-article-slug-about-privacy-first-analytics-without-cookies-and-consent-banners", 4210, "/", 2040)
		return siteReport(locale, "monthly", "docs.a-rather-long-subdomain.example.com", current, previousStats(), nil)
	}},
	{ID: "site_report_external", Build: func(locale string) mailer.Mailable {
		start, end := weekBounds()
		email := mailables.NewSiteAnalyticsReport(locale, "shop.example", mailables.FormatPeriodLabelForLocale(locale, start, end), mailables.LocalizedReportFrequencyLabel(locale, "weekly"), "", "", fullStats(), mailables.ReportStats{}, mailables.ReportPeriod{Start: start, End: end.Add(time.Nanosecond), PreviousLabel: mailables.FormatPeriodLabelForLocale(locale, start.AddDate(0, 0, -7), start.Add(-time.Nanosecond))})
		return scheduled(email)
	}},
	{ID: "analytics_digest_weekly", Build: func(locale string) mailer.Mailable {
		return digest(locale, []mailables.DigestSiteEntry{
			{Domain: "shop.example", DashURL: weeklySiteURL(1), Pageviews: 48213, PrevPageviews: 41002, Sessions: 12877, PrevSessions: 13310, Goals: 400, PrevGoals: 380},
			{Domain: "blog.example.org", DashURL: weeklySiteURL(2), Pageviews: 912, PrevPageviews: 1500, Sessions: 610, PrevSessions: 900},
			{Domain: "docs.a-rather-long-subdomain.example.com", DashURL: weeklySiteURL(3)},
		})
	}},
	{ID: "analytics_digest_single", Build: func(locale string) mailer.Mailable {
		return digest(locale, []mailables.DigestSiteEntry{
			{Domain: "shop.example", DashURL: weeklySiteURL(1), Pageviews: 48213, PrevPageviews: 41002, Sessions: 12877, PrevSessions: 13310},
		})
	}},
	{ID: "opportunity_digest_weekly", Build: func(locale string) mailer.Mailable {
		start, end := weekBounds()
		return scheduled(mailables.NewOpportunityDigestWithSubjectLabel(locale, "shop.example",
			mailables.FormatPeriodLabelForLocale(locale, start, end),
			mailables.LocalizedDigestFrequencyLabel(locale, "weekly"),
			mailables.LocalizedDigestSubjectFrequencyLabel(locale, "weekly"),
			reportURL("opportunities", 1, start, end), settingsURL, opportunityPreview()))
	}},
	{ID: "report_confirmation", Build: func(locale string) mailer.Mailable {
		return mailables.NewReportRecipientConfirmation(appURL+"/report-confirmation?token=preview", locale, api.ReportRecipientConfirmation{
			ReportName: "Weekly executive summary",
			TeamName:   "Acme Analytics",
			Preset:     api.ReportPresetSiteSummary,
			Schedule:   api.ReportSchedule{Frequency: api.ReportFrequencyWeekly, Timezone: "Europe/Berlin", LocalTime: "08:00", WeeklyDay: new(1)},
			Sites:      []api.ReportSite{{ID: fixedUUID(1), Domain: "shop.example"}, {ID: fixedUUID(2), Domain: "blog.example.org"}},
			ExpiresAt:  Now.Add(7 * 24 * time.Hour),
		})
	}},
	{ID: "password_reset", Build: func(locale string) mailer.Mailable {
		return mailables.NewPasswordReset(appURL+"/reset-password?token=preview", locale)
	}},
	{ID: "mfa_magic_link", Build: func(locale string) mailer.Mailable {
		return mailables.NewMFAMagicLink(verificationURL, locale, Now.Add(4*time.Minute))
	}},
	{ID: "deletion_verification", Build: func(locale string) mailer.Mailable {
		return mailables.NewDeletionVerification(verificationURL, locale, Now.Add(4*time.Minute))
	}},
	{ID: "management_verification", Build: func(locale string) mailer.Mailable {
		return mailables.NewManagementVerification(verificationURL, locale, Now.Add(4*time.Minute))
	}},
	{ID: "social_confirmation", Build: func(locale string) mailer.Mailable {
		return mailables.NewSocialConfirmation(appURL+"/api/auth/social/confirm?token=preview", "GitHub", locale, 30)
	}},
	{ID: "user_invite", Build: func(locale string) mailer.Mailable {
		return mailables.NewUserInvite(appURL+"/accept-invite?token=preview", "shop.example", "Jane Doe", true, locale)
	}},
	{ID: "user_invite_existing", Build: func(locale string) mailer.Mailable {
		return mailables.NewUserInvite(existingInviteURL, "shop.example", "Jane Doe", false, locale)
	}},
	{ID: "team_invite_new_user", Build: func(locale string) mailer.Mailable {
		return mailables.NewTeamInvite(appURL+"/accept-invite?token=preview", "Acme Analytics", "Jane Doe", "member", true, locale)
	}},
	{ID: "team_invite_existing_user", Build: func(locale string) mailer.Mailable {
		return mailables.NewTeamInvite(existingInviteURL, "Acme Analytics", "Jane Doe", "admin", false, locale)
	}},
}

// Catalog returns every fixture available in the current build.
func Catalog() []Fixture {
	return fixtures
}

func siteReport(locale, freq, domain string, current, previous mailables.ReportStats, daily []int) mailer.Mailable {
	start, end := weekBounds()
	end = end.Add(time.Nanosecond)
	prior := start.AddDate(0, 0, -7)
	switch freq {
	case "daily":
		start = end.AddDate(0, 0, -1)
		prior = start.AddDate(0, 0, -1)
	case "monthly":
		end = time.Date(Now.Year(), Now.Month(), 1, 0, 0, 0, 0, time.UTC)
		start = end.AddDate(0, -1, 0)
		prior = start.AddDate(0, -1, 0)
	}
	period := mailables.ReportPeriod{Start: start, End: end, PreviousLabel: mailables.FormatPeriodLabelForLocale(locale, prior, start.Add(-time.Nanosecond))}
	for i, views := range daily {
		period.Days = append(period.Days, api.ChartDataPoint{Time: start.AddDate(0, 0, i), Pageviews: views})
	}
	return scheduled(mailables.NewSiteAnalyticsReport(locale, domain,
		mailables.FormatPeriodLabelForLocale(locale, start, end.Add(-time.Nanosecond)),
		mailables.LocalizedReportFrequencyLabel(locale, freq),
		reportURL("dashboard", 1, start, end.Add(-time.Nanosecond)), settingsURL, current, previous, period))
}

func digest(locale string, sites []mailables.DigestSiteEntry) mailer.Mailable {
	start, end := weekBounds()
	return scheduled(mailables.NewAnalyticsDigestWithSubjectLabel(locale,
		mailables.FormatPeriodLabelForLocale(locale, start, end),
		mailables.LocalizedDigestFrequencyLabel(locale, "weekly"),
		mailables.LocalizedDigestSubjectFrequencyLabel(locale, "weekly"),
		appURL+"/dashboard", settingsURL, sites))
}

// weekBounds returns the inclusive seven-day period ending the day before Now.
func weekBounds() (time.Time, time.Time) {
	today := time.Date(Now.Year(), Now.Month(), Now.Day(), 0, 0, 0, 0, time.UTC)
	return today.AddDate(0, 0, -7), today.Add(-time.Nanosecond)
}

func fullStats() mailables.ReportStats {
	return mailables.ReportStats{
		Pageviews:          48213,
		Sessions:           12877,
		BounceRate:         41.3,
		AvgSessionDuration: 154,
		TopPages:           metrics("/", 12040, "/pricing", 6120, "/docs/getting-started", 3302, "/blog/privacy-first-analytics", 2210, "/about", 1201),
		TopReferrers:       metrics("google.com", 5120, "news.ycombinator.com", 2230, "chatgpt.com", 812, "github.com", 640, "duckduckgo.com", 301),
		Goals: []api.GoalStats{
			{GoalID: fixedUUID(10), Name: "Signup", Conversions: 312, ConversionRate: 2.4},
			{GoalID: fixedUUID(11), Name: "Checkout", Conversions: 88, ConversionRate: 0.7},
		},
	}
}

func previousStats() mailables.ReportStats {
	return mailables.ReportStats{Pageviews: 41002, Sessions: 13310, BounceRate: 44.9, AvgSessionDuration: 140}
}

func metrics(pairs ...any) []api.MetricStat {
	stats := make([]api.MetricStat, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		stats = append(stats, api.MetricStat{Name: pairs[i].(string), Value: pairs[i+1].(int)})
	}
	return stats
}

func opportunityPreview() opportunitysvc.DigestPreview {
	return opportunitysvc.DigestPreview{
		Frequency:  api.ReportFrequencyWeekly,
		ShouldSend: true,
		Reason:     opportunitysvc.DigestPreviewReasonReady,
		Items: []opportunitysvc.DigestItem{{
			ID:          fixedUUID(20).String(),
			SiteID:      fixedUUID(1).String(),
			TypeKey:     "opportunities.types.checkout_conversion",
			TitleKey:    "opportunities.catalog.checkout_conversion.title",
			ActionKey:   "opportunities.catalog.checkout_conversion.action",
			DigestKey:   "opportunities.catalog.checkout_conversion.digest",
			CopyParams:  map[string]any{"conversion_rate": "42%"},
			ImpactValue: "$1,200",
			Confidence:  "high",
			Score:       91,
			Evidence: []api.OpportunityEvidence{
				{ID: "conversion_rate", LabelKey: "opportunities.evidence.checkout_conversion_rate", Value: "42%"},
			},
			CitedEvidenceIDs: []string{"conversion_rate"},
		}},
	}
}

func fixedUUID(n byte) uuid.UUID {
	return uuid.UUID{15: n}
}
