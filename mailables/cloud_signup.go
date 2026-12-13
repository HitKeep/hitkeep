//go:build billing

package mailables

import "hitkeep/mailer"

func NewEmailVerification(link, teamName, locale string) mailer.Mailable {
	locale = mailer.NormalizeLocale(locale)
	// A resend keeps the original expiry. Neither caller supplies its timestamp.
	return &notice{
		LocaleCode:  locale,
		SubjectLine: mailer.Translate(locale, "subject.email_verification"),
		Preview:     mailer.Translate(locale, "signup.verify.preview"),
		Context:     mailer.Translate(locale, "signup.verify.context"),
		Title:       mailer.Translate(locale, "signup.verify.heading"),
		Body:        mailer.Translatef(locale, "signup.verify.body", teamName),
		ActionLabel: mailer.Translate(locale, "signup.verify.button"),
		ActionURL:   link,
		Private:     true,
		Closing:     mailer.Translate(locale, "signup.verify.closing"),
		Reason:      mailer.Translate(locale, "signup.verify.reason"),
	}
}
