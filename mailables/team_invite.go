package mailables

import (
	"strings"

	"hitkeep/mailer"
)

func NewTeamInvite(link, teamName, inviter, role string, requiresAccountSetup bool, locale string) mailer.Mailable {
	if strings.TrimSpace(teamName) == "" {
		teamName = mailer.Translate(locale, "invite.team.team")
	}
	m := invitation(link, teamName, inviter, requiresAccountSetup, locale)
	m.Context = mailer.Translate(locale, "invite.team.context")
	m.Title = mailer.Translatef(locale, "invite.team.heading", teamName)
	if role != "" {
		m.Facts = []noticeFact{{Label: mailer.Translate(locale, "invite.role"), Value: mailer.RoleLabel(locale, role)}}
	}
	return m
}
