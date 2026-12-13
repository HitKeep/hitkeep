//go:build billing

package mailables

import (
	"strings"
	"time"

	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"hitkeep/mailer"
)

type CloudLifecycleLinks struct {
	DashboardURL string
	OverviewURL  string
	DocsURL      string
}

func NewCloudWelcome(locale, teamName, firstHitDomain string, isFreePlan bool, retentionDays int, links CloudLifecycleLinks) mailer.Mailable {
	locale = mailer.NormalizeLocale(locale)
	n := &notice{
		LocaleCode:  locale,
		Context:     teamName,
		ActionLabel: mailer.Translate(locale, "cloud.team_settings"),
		ActionURL:   links.DashboardURL,
		Reason:      mailer.Translate(locale, "cloud.welcome.reason"),
	}
	if firstHitDomain != "" {
		n.SubjectLine = mailer.Translate(locale, "subject.cloud_first_hit")
		n.Preview = mailer.Translate(locale, "cloud.first_hit.preview")
		n.Title = mailer.Translate(locale, "cloud.first_hit.heading")
		n.Body = mailer.Translatef(locale, "cloud.first_hit.body", firstHitDomain)
	} else {
		n.SubjectLine = mailer.Translate(locale, "subject.cloud_welcome")
		n.Preview = mailer.Translate(locale, "cloud.welcome.preview")
		n.Title = mailer.Translate(locale, "cloud.welcome.heading")
		n.Body = mailer.Translate(locale, "cloud.welcome.body")
	}
	if isFreePlan && retentionDays > 0 {
		n.Facts = []noticeFact{{
			Label: mailer.Translate(locale, "cloud.retention.label"),
			Value: mailer.Translatef(locale, "cloud.retention.days", retentionDays),
		}}
	}
	return n
}

func NewCloudSetupReminder(locale string, daySix bool, links CloudLifecycleLinks) mailer.Mailable {
	locale = mailer.NormalizeLocale(locale)
	n := &notice{
		LocaleCode:  locale,
		Context:     mailer.Translate(locale, "cloud.setup.context"),
		ActionLabel: mailer.Translate(locale, "cloud.setup.button"),
		ActionURL:   links.DocsURL,
		Reason:      mailer.Translate(locale, "cloud.setup.reason"),
	}
	if daySix {
		n.SubjectLine = mailer.Translate(locale, "subject.cloud_check_setup")
		n.Preview = mailer.Translate(locale, "cloud.check_setup.preview")
		n.Title = mailer.Translate(locale, "cloud.check_setup.heading")
		n.Body = mailer.Translate(locale, "cloud.check_setup.body")
	} else {
		n.SubjectLine = mailer.Translate(locale, "subject.cloud_setup")
		n.Preview = mailer.Translate(locale, "cloud.setup.preview")
		n.Title = mailer.Translate(locale, "cloud.setup.heading")
		n.Body = mailer.Translate(locale, "cloud.setup.body")
	}
	return n
}

func cloudPlanContext(locale, teamName, siteDomain string) string {
	site := strings.TrimSpace(siteDomain)
	if site == "" {
		site = teamName
	}
	return mailer.Translatef(locale, "cloud.free.context", site)
}

func NewCloudFreeRetentionReminder(locale, teamName, siteDomain string, retentionDays int, links CloudLifecycleLinks) mailer.Mailable {
	locale = mailer.NormalizeLocale(locale)
	return &notice{
		LocaleCode:  locale,
		SubjectLine: mailer.Translate(locale, "subject.cloud_free_retention_reminder"),
		Preview:     mailer.Translate(locale, "cloud.retention.preview"),
		Context:     cloudPlanContext(locale, teamName, siteDomain),
		Title:       mailer.Translatef(locale, "cloud.retention.heading", retentionDays),
		Body:        mailer.Translate(locale, "cloud.retention.body"),
		ActionLabel: mailer.Translate(locale, "cloud.team_settings"),
		ActionURL:   links.DashboardURL,
		Reason:      mailer.Translatef(locale, "cloud.retention.reason", teamName),
	}
}

func NewCloudFreeRetentionPreTrim(locale, teamName, siteDomain string, retentionDays int, rollOffDate time.Time, links CloudLifecycleLinks) mailer.Mailable {
	locale = mailer.NormalizeLocale(locale)
	date := FormatSingleDayLabel(locale, rollOffDate.UTC())
	title := mailer.Translatef(locale, "cloud.retention_pretrim.heading", date)
	return &notice{
		LocaleCode:  locale,
		SubjectLine: title,
		Preview:     mailer.Translate(locale, "cloud.retention_pretrim.preview"),
		Context:     cloudPlanContext(locale, teamName, siteDomain),
		Title:       title,
		Body:        mailer.Translatef(locale, "cloud.retention_pretrim.body", retentionDays),
		ActionLabel: mailer.Translate(locale, "cloud.team_settings"),
		ActionURL:   links.DashboardURL,
		Closing:     mailer.Translate(locale, "cloud.retention_pretrim.closing"),
		Reason:      mailer.Translatef(locale, "cloud.retention_pretrim.reason", teamName),
	}
}

func NewCloudFreeLimitReminder(locale, teamName string, siteLimit, memberLimit int, links CloudLifecycleLinks) mailer.Mailable {
	locale = mailer.NormalizeLocale(locale)
	printer := message.NewPrinter(language.Make(locale))
	return &notice{
		LocaleCode:  locale,
		SubjectLine: mailer.Translate(locale, "subject.cloud_free_limit_reminder"),
		Preview:     mailer.Translate(locale, "cloud.limit.preview"),
		Context:     cloudPlanContext(locale, teamName, ""),
		Title:       mailer.Translate(locale, "cloud.limit.heading"),
		Body:        mailer.Translate(locale, "cloud.limit.body"),
		Facts: []noticeFact{
			{Label: mailer.Translate(locale, "cloud.limit.sites"), Value: printer.Sprintf("%d", siteLimit)},
			{Label: mailer.Translate(locale, "cloud.limit.members"), Value: printer.Sprintf("%d", memberLimit)},
		},
		ActionLabel: mailer.Translate(locale, "cloud.team_overview"),
		ActionURL:   links.OverviewURL,
		Reason:      mailer.Translate(locale, "cloud.limit.reason"),
	}
}

type CloudMonthlyHitPolicy struct {
	Allowance int
	Warning   int
	PauseAt   int
	GraceDays int
}

func NewMonthlyHitReminder(locale string, policy CloudMonthlyHitPolicy, links CloudLifecycleLinks) mailer.Mailable {
	locale = mailer.NormalizeLocale(locale)
	printer := message.NewPrinter(language.Make(locale))
	return &notice{
		LocaleCode:  locale,
		SubjectLine: mailer.Translate(locale, "subject.cloud_monthly_hit_warning"),
		Preview:     mailer.Translate(locale, "cloud.monthly_hit_warning.preview"),
		Context:     mailer.Translate(locale, "cloud.monthly_hit_warning.context"),
		Title:       mailer.Translatef(locale, "cloud.monthly_hit_warning.heading", printer.Sprintf("%d", policy.Warning)),
		Body:        mailer.Translatef(locale, "cloud.monthly_hit_warning.body", printer.Sprintf("%d", policy.Allowance)),
		Facts: []noticeFact{
			{
				Label: mailer.Translate(locale, "cloud.monthly_hit_warning.usage"),
				Value: mailer.Translatef(locale, "cloud.monthly_hit_warning.threshold", printer.Sprintf("%d", policy.PauseAt)),
			},
			{
				Label: mailer.Translate(locale, "cloud.monthly_hit_warning.time"),
				Value: mailer.Translatef(locale, "cloud.monthly_hit_warning.grace", policy.GraceDays),
			},
		},
		ActionLabel: mailer.Translate(locale, "cloud.team_overview"),
		ActionURL:   links.OverviewURL,
		Closing:     mailer.Translate(locale, "cloud.monthly_hit_warning.closing"),
		Reason:      mailer.Translate(locale, "cloud.monthly_hit_warning.reason"),
	}
}
