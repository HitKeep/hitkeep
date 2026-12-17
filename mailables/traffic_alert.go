package mailables

import (
	"math"
	"time"

	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"hitkeep/mailer"
)

type TrafficAlert struct {
	LocaleCode, Domain, Kind string
	Observed                 int64
	Expected                 float64
	Start, End               time.Time
	Weeks                    int
	Sessions, Paths          int64
	PeakStart                time.Time
	PeakViews                int64
}

func (m TrafficAlert) Subject() string {
	switch m.Kind {
	case "spike":
		return mailer.Translatef(m.LocaleCode, "traffic.spike", m.Domain)
	case "drop":
		return mailer.Translatef(m.LocaleCode, "traffic.drop", m.Domain)
	case "outage":
		return mailer.Translatef(m.LocaleCode, "traffic.outage", m.Domain)
	default:
		return mailer.Translatef(m.LocaleCode, "traffic.context", m.Domain)
	}
}

func (m TrafficAlert) Template() string { return "notice.mjml" }
func (m TrafficAlert) Locale() string   { return m.LocaleCode }

func (m TrafficAlert) Data() any {
	locale := mailer.NormalizeLocale(m.LocaleCode)
	printer := message.NewPrinter(language.Make(locale))
	recorded := printer.Sprintf("%d", m.Observed)
	// An even number of weeks can yield a half-pageview median and difference.
	pageviews := func(count float64) string {
		if math.Trunc(count) != count {
			return printer.Sprintf("%.1f", count)
		}
		return printer.Sprintf("%.0f", count)
	}
	expected := pageviews(m.Expected)
	peak := max(float64(m.Observed), m.Expected)
	n := &notice{
		LocaleCode:  locale,
		SubjectLine: m.Subject(),
		Preview:     mailer.Translatef(locale, "traffic.counts", recorded, expected),
		Context:     mailer.Translatef(locale, "traffic.context", m.Domain),
		Bars: []noticeBar{
			{Label: mailer.Translate(locale, "traffic.recorded"), Value: recorded, Width: scaledBar(float64(m.Observed), peak, 100)},
			{Label: mailer.Translate(locale, "traffic.expected"), Value: expected, Width: scaledBar(m.Expected, peak, 100)},
		},
		Closing: mailer.Translate(locale, "traffic.baseline"),
		Reason:  mailer.Translatef(locale, "traffic.reason", m.Domain),
	}
	if !m.Start.IsZero() && m.End.After(m.Start) {
		start, end := m.Start.UTC(), m.End.UTC()
		var window string
		if start.Year() == end.Year() && start.YearDay() == end.YearDay() {
			window = FormatSingleDayLabel(locale, start) + " · " + start.Format("15:04") + "–" + end.Format("15:04 UTC")
		} else {
			window = formatMailTime(locale, start) + " – " + formatMailTime(locale, end)
		}
		n.Facts = []noticeFact{{Label: mailer.Translate(locale, "traffic.window"), Value: window}}
	}
	switch m.Kind {
	case "outage":
		n.Title = mailer.Translate(locale, "traffic.outage_heading")
		n.Body = mailer.Translate(locale, "traffic.outage_body")
	case "drop":
		n.Title = mailer.Translate(locale, "traffic.drop_heading")
		n.Body = mailer.Translate(locale, "traffic.drop_body")
	case "spike":
		n.Title = mailer.Translatef(locale, "traffic.spike_heading", pageviews(float64(m.Observed)-m.Expected))
		n.Body = mailer.Translate(locale, "traffic.spike_body")
		if m.Weeks >= 2 {
			n.Closing = mailer.Translatef(locale, "traffic.spike_baseline", printer.Sprintf("%d", m.Weeks))
		}
		if m.PeakViews > 0 && !m.PeakStart.IsZero() {
			start := m.PeakStart.UTC()
			peak := printer.Sprintf("%d", m.PeakViews) + " · " + start.Format("15:04") + "–" + start.Add(5*time.Minute).Format("15:04 UTC")
			n.Facts = append(n.Facts,
				noticeFact{Label: mailer.Translate(locale, "traffic.peak"), Value: peak},
				noticeFact{Label: mailer.Translate(locale, "reports.sessions"), Value: printer.Sprintf("%d", m.Sessions)},
				noticeFact{Label: mailer.Translate(locale, "traffic.paths"), Value: printer.Sprintf("%d", m.Paths)},
			)
		}
	default:
		n.Title = n.Preview
	}
	return n
}
