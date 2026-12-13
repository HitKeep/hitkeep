package mailables

import (
	"time"

	"hitkeep/mailer"
)

// NewSystemTest checks delivery without issuing an account action.
func NewSystemTest(locale string, sentAt time.Time) mailer.Mailable {
	locale = mailer.NormalizeLocale(locale)
	return &notice{
		LocaleCode:  locale,
		SubjectLine: mailer.Translate(locale, "subject.system_test"),
		Preview:     mailer.Translate(locale, "system_test.preview"),
		Context:     mailer.Translate(locale, "system_test.context"),
		Title:       mailer.Translate(locale, "system_test.heading"),
		Body:        mailer.Translate(locale, "system_test.body"),
		Facts:       []noticeFact{{Label: mailer.Translate(locale, "system_test.sent"), Value: formatMailTime(locale, sentAt)}},
		Reason:      mailer.Translate(locale, "system_test.reason"),
	}
}
