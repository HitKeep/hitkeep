package mailables

import (
	"time"

	"hitkeep/mailer"
)

func NewPasswordReset(link, locale string) mailer.Mailable {
	locale = mailer.NormalizeLocale(locale)
	return &notice{
		LocaleCode:  locale,
		SubjectLine: mailer.Translate(locale, "subject.password_reset"),
		Preview:     mailer.Translate(locale, "auth.password_reset.preview"),
		Context:     mailer.Translate(locale, "auth.security"),
		Title:       mailer.Translate(locale, "auth.password_reset.heading"),
		Body:        mailer.Translate(locale, "auth.password_reset.body"),
		ActionLabel: mailer.Translate(locale, "auth.password_reset.button"),
		ActionURL:   link,
		Private:     true,
		Closing:     mailer.Translate(locale, "auth.password_reset.closing"),
		Reason:      mailer.Translate(locale, "auth.password_reset.reason"),
	}
}

func NewMFAMagicLink(link, locale string, expiresAt time.Time) mailer.Mailable {
	locale = mailer.NormalizeLocale(locale)
	return &notice{
		LocaleCode:  locale,
		SubjectLine: mailer.Translate(locale, "subject.magic_link"),
		Preview:     mailer.Translate(locale, "auth.magic_link.preview"),
		Context:     mailer.Translate(locale, "auth.security"),
		Title:       mailer.Translate(locale, "auth.magic_link.heading"),
		Body:        mailer.Translate(locale, "auth.magic_link.body"),
		Facts:       expiryFacts(locale, expiresAt),
		ActionLabel: mailer.Translate(locale, "auth.magic_link.button"),
		ActionURL:   link,
		Private:     true,
		Closing:     mailer.Translate(locale, "auth.magic_link.closing"),
		Reason:      mailer.Translate(locale, "auth.magic_link.reason"),
	}
}

func NewDeletionVerification(link, locale string, expiresAt time.Time) mailer.Mailable {
	return accountVerification(link, locale, expiresAt, mailer.Translate(locale, "auth.verify.deletion"))
}

func NewManagementVerification(link, locale string, expiresAt time.Time) mailer.Mailable {
	return accountVerification(link, locale, expiresAt, mailer.Translate(locale, "auth.verify.management"))
}

func accountVerification(link, locale string, expiresAt time.Time, body string) mailer.Mailable {
	locale = mailer.NormalizeLocale(locale)
	return &notice{
		LocaleCode:  locale,
		SubjectLine: mailer.Translate(locale, "subject.account_verification"),
		Preview:     mailer.Translate(locale, "auth.verify.preview"),
		Context:     mailer.Translate(locale, "auth.security"),
		Title:       mailer.Translate(locale, "auth.verify.heading"),
		Body:        body,
		Facts:       expiryFacts(locale, expiresAt),
		ActionLabel: mailer.Translate(locale, "auth.verify.button"),
		ActionURL:   link,
		Private:     true,
		Closing:     mailer.Translate(locale, "auth.verify.closing"),
		Reason:      mailer.Translate(locale, "auth.verify.reason"),
	}
}

func expiryFacts(locale string, expiresAt time.Time) []noticeFact {
	if expiresAt.IsZero() {
		return nil
	}
	return []noticeFact{{Label: mailer.Translate(locale, "auth.expires"), Value: formatMailTime(locale, expiresAt)}}
}

func NewSocialConfirmation(link, provider, locale string, expiresInMinutes int) mailer.Mailable {
	locale = mailer.NormalizeLocale(locale)
	m := &notice{
		LocaleCode:  locale,
		SubjectLine: mailer.Translatef(locale, "subject.social_confirmation", provider),
		Preview:     mailer.Translate(locale, "auth.magic_link.preview"),
		Context:     mailer.Translate(locale, "auth.security"),
		Title:       mailer.Translatef(locale, "auth.social_confirmation.heading", provider),
		Body:        mailer.Translate(locale, "auth.social_confirmation.body"),
		ActionLabel: mailer.Translate(locale, "auth.social_confirmation.button"),
		ActionURL:   link,
		Private:     true,
		Closing:     mailer.Translate(locale, "auth.magic_link.closing"),
		Reason:      mailer.Translatef(locale, "auth.social_confirmation.reason", provider),
	}
	if expiresInMinutes > 0 {
		m.Facts = []noticeFact{{
			Label: mailer.Translate(locale, "auth.social_confirmation.validity"),
			Value: mailer.Translatef(locale, "auth.social_confirmation.minutes", expiresInMinutes),
		}}
	}
	return m
}
