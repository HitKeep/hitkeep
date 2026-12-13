package mailables

import (
	"strings"

	"hitkeep/api"
	"hitkeep/mailer"
)

func NewReportRecipientConfirmation(link, locale string, metadata api.ReportRecipientConfirmation) mailer.Mailable {
	locale = mailer.NormalizeLocale(locale)
	facts := []noticeFact{{
		Label: mailer.Translate(locale, "reports.confirmation.schedule"),
		Value: LocalizedFrequencyLabel(locale, string(metadata.Schedule.Frequency)),
	}}
	domains := make([]string, 0, len(metadata.Sites))
	for _, site := range metadata.Sites {
		domains = append(domains, site.Domain)
	}
	if len(domains) > 0 {
		facts = append(facts, noticeFact{Label: mailer.Translate(locale, "reports.confirmation.sites"), Value: strings.Join(domains, ", ")})
	}
	return &notice{
		LocaleCode:  locale,
		SubjectLine: mailer.Translatef(locale, "subject.report_confirmation", metadata.TeamName),
		Preview:     mailer.Translate(locale, "reports.confirmation.preview"),
		Context:     mailer.Translate(locale, "reports.confirmation.context"),
		Title:       mailer.Translate(locale, "reports.confirmation.heading"),
		Body:        mailer.Translatef(locale, "reports.confirmation.body", metadata.TeamName, metadata.ReportName),
		Facts:       append(facts, expiryFacts(locale, metadata.ExpiresAt)...),
		ActionLabel: mailer.Translate(locale, "reports.confirmation.button"),
		ActionURL:   link,
		Private:     true,
		Closing:     mailer.Translate(locale, "reports.confirmation.disclaimer"),
		Reason:      mailer.Translatef(locale, "reports.confirmation.reason", metadata.TeamName),
	}
}
