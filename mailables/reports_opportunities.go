package mailables

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"hitkeep/api"
	"hitkeep/mailer"
	opportunitysvc "hitkeep/opportunities"
)

type opportunityItem struct {
	Title, Digest, Action, URL string
	Facts                      []noticeFact
}

func NewOpportunityDigest(locale, siteDomain, periodLabel, freqLabel, opportunitiesURL, settingsURL string, preview opportunitysvc.DigestPreview) mailer.Mailable {
	return NewOpportunityDigestWithSubjectLabel(locale, siteDomain, periodLabel, freqLabel, freqLabel, opportunitiesURL, settingsURL, preview)
}

func NewOpportunityDigestWithSubjectLabel(locale, siteDomain, periodLabel, freqLabel, subjectFreqLabel, opportunitiesURL, settingsURL string, preview opportunitysvc.DigestPreview) mailer.Mailable {
	locale = mailer.NormalizeLocale(locale)
	if subjectFreqLabel == "" {
		subjectFreqLabel = freqLabel
	}
	m := &reportMail{
		template: "opportunity_digest.mjml", SettingsURL: settingsURL,
		LocaleCode:  locale,
		SubjectLine: mailer.Translatef(locale, "subject.opportunity_digest", len(preview.Items), subjectFreqLabel, siteDomain, periodLabel),
		Context:     siteDomain + " · " + mailer.Translatef(locale, "opportunities.digest.title", freqLabel),
		Title:       mailer.Translate(locale, "opportunities.digest.preview"),
		Preview:     mailer.Translate(locale, "opportunities.digest.preview"),
		ActionLabel: mailer.Translate(locale, "opportunities.digest.view_opportunities"), ActionURL: opportunitiesURL,
	}
	if len(preview.Items) == 1 {
		m.SubjectLine = mailer.Translatef(locale, "subject.opportunity_digest_one", subjectFreqLabel, siteDomain, periodLabel)
	}

	// The issue date is not the measurement window of each detector.
	// Keep the supplied ranking and only expose the localized fields below.
	items := make([]opportunityItem, len(preview.Items))
	for i, item := range preview.Items {
		row := opportunityItem{
			Title:  renderOpportunityMessage(locale, item.TitleKey, item.CopyParams),
			Digest: renderOpportunityMessage(locale, item.DigestKey, item.CopyParams),
			Action: renderOpportunityMessage(locale, item.ActionKey, item.CopyParams),
			Facts:  opportunityDigestEvidence(locale, item.Evidence, item.CitedEvidenceIDs),
		}
		if i == 0 {
			if row.Title != "" {
				m.Title = row.Title
			}
			m.Body = row.Digest
		}
		if len(items) > 1 && opportunitiesURL != "" && item.ID != "" && row.Title != "" {
			row.URL = opportunitiesURL + "#" + item.ID
		}
		if label := opportunityLabel(locale, "opportunities.impact.", item.ImpactLabelKey); label != "" && item.ImpactValue != "" {
			row.Facts = append(row.Facts, noticeFact{Label: label, Value: item.ImpactValue})
		}
		if o := item.Observation; o != nil && o.State == api.OpportunityObserved {
			if item.Kind == "search" {
				// Search Console returns Pacific calendar days for the requested UTC dates.
				from, to := o.From.UTC(), o.To.UTC()
				dates := FormatSingleDayLabel(locale, from)
				if from.Format(time.DateOnly) != to.Format(time.DateOnly) {
					dates = FormatPeriodLabelForLocale(locale, from, to)
				}
				row.Facts = append(row.Facts, noticeFact{Label: mailer.Translate(locale, "opportunities.digest.search_dates"), Value: dates})
			} else {
				row.Facts = append(row.Facts, noticeFact{
					Label: mailer.Translate(locale, "opportunities.digest.measurement_period"),
					Value: opportunityPeriod(locale, o.From, o.To),
				})
			}
			if prior := o.Previous; prior != nil {
				row.Facts = append(row.Facts, noticeFact{
					Label: mailer.Translate(locale, "opportunities.digest.previous_pageviews"),
					Value: message.NewPrinter(language.Make(locale)).Sprintf("%d", prior.ImpactValue) + " · " + opportunityPeriod(locale, prior.From, prior.To),
				})
			}
		}
		if item.Confidence == "high" || item.Confidence == "medium" {
			row.Facts = append(row.Facts, noticeFact{
				Label: mailer.Translate(locale, "opportunities.digest.confidence"),
				Value: mailer.Translate(locale, "opportunities.confidence."+item.Confidence),
			})
		}
		if item.Score > 0 {
			row.Facts = append(row.Facts, noticeFact{
				Label: mailer.Translate(locale, "opportunities.digest.score"),
				Value: fmt.Sprint(item.Score),
			})
		}
		items[i] = row
	}
	m.Content = items
	return m
}

func opportunityPeriod(locale string, from, to time.Time) string {
	from, to = from.UTC(), to.UTC()
	if from.Format(time.DateOnly) == to.Format(time.DateOnly) {
		return FormatSingleDayLabel(locale, from) + " " + from.Format("15:04") + "–" + to.Format("15:04")
	}
	return FormatSingleDayLabel(locale, from) + " " + from.Format("15:04") + " – " + FormatSingleDayLabel(locale, to) + " " + to.Format("15:04")
}

func opportunityLabel(locale, prefix, key string) string {
	if !strings.HasPrefix(key, prefix) {
		return ""
	}
	label := mailer.Translate(locale, key)
	if label == key {
		return ""
	}
	return label
}

func opportunityDigestEvidence(locale string, evidence []api.OpportunityEvidence, citedEvidenceIDs []string) []noticeFact {
	cited := make(map[string]bool, len(citedEvidenceIDs))
	for _, id := range citedEvidenceIDs {
		if strings.TrimSpace(id) != "" {
			cited[id] = true
		}
	}
	out := make([]noticeFact, 0, len(evidence))
	for _, item := range evidence {
		if !cited[item.ID] || strings.TrimSpace(item.Value) == "" {
			continue
		}
		label := opportunityLabel(locale, "opportunities.evidence.", item.LabelKey)
		if label != "" {
			out = append(out, noticeFact{Label: label, Value: item.Value})
		}
	}
	return out
}

var opportunityPlaceholder = regexp.MustCompile(`\{\{[a-z0-9_]+\}\}`)

func renderOpportunityMessage(locale, key string, params map[string]any) string {
	// Substitute only the catalog's placeholders, never tokens in user data.
	message := opportunityLabel(locale, "opportunities.catalog.", key)
	missing := false
	text := opportunityPlaceholder.ReplaceAllStringFunc(message, func(token string) string {
		value, ok := params[token[2:len(token)-2]]
		if !ok || value == nil {
			missing = true
			return ""
		}
		return fmt.Sprint(value)
	})
	if missing {
		return ""
	}
	return text
}
