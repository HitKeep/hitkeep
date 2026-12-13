package mailables

import (
	"strings"

	"hitkeep/mailer"
)

func NewUserInvite(link, siteName, inviter string, requiresPasswordSetup bool, locale string) mailer.Mailable {
	if strings.TrimSpace(siteName) == "" {
		siteName = mailer.Translate(locale, "invite.user.site")
	}
	m := invitation(link, siteName, inviter, requiresPasswordSetup, locale)
	m.Context = mailer.Translate(locale, "invite.user.context")
	m.Title = mailer.Translatef(locale, "invite.user.heading", siteName)
	return m
}

func invitation(link, target, inviter string, requiresPasswordSetup bool, locale string) *notice {
	locale = mailer.NormalizeLocale(locale)
	if strings.TrimSpace(inviter) == "" {
		inviter = mailer.Translate(locale, "invite.sender")
	}
	m := &notice{
		LocaleCode:  locale,
		SubjectLine: mailer.Translatef(locale, "subject.invitation", target),
		Preview:     mailer.Translatef(locale, "invite.preview", inviter, target),
		ActionURL:   link,
		Private:     true,
		Closing:     mailer.Translate(locale, "invite.closing"),
		Reason:      mailer.Translatef(locale, "invite.reason", inviter, target),
	}
	if requiresPasswordSetup {
		m.Body = mailer.Translatef(locale, "invite.body_new", inviter)
		m.ActionLabel = mailer.Translate(locale, "invite.button_new")
	} else {
		m.Body = mailer.Translatef(locale, "invite.body_existing", inviter)
		m.ActionLabel = mailer.Translate(locale, "invite.button_existing")
	}
	return m
}
