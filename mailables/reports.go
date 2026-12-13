package mailables

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"hitkeep/api"
	"hitkeep/mailer"
)

// Reports use the same heading, facts and action as other notices. Only their
// main content and delivery controls differ. Each constructor prepares the
// values once, so plain text and HTML share the same calculations.
type reportMail struct {
	notice
	template       string
	SettingsURL    string
	UnsubscribeURL string
	Content        any
}

func (m *reportMail) Template() string { return m.template }
func (m *reportMail) Data() any        { return m }

// WithReportUnsubscribe gives each authorized delivery its own copy of the
// controls. Shared report content and previews never acquire a recipient token.
func WithReportUnsubscribe(email mailer.Mailable, unsubscribeURL string) mailer.Mailable {
	m, ok := email.(*reportMail)
	if !ok {
		return email
	}
	delivery := *m
	delivery.UnsubscribeURL = unsubscribeURL
	return &delivery
}

type ReportStats struct {
	Pageviews          int
	Sessions           int
	BounceRate         float64
	AvgSessionDuration float64
	TopPages           []api.MetricStat
	TopReferrers       []api.MetricStat
	Goals              []api.GoalStats
	Unavailable        bool
}

// ReportPeriod is the half-open interval in the schedule's local time.
// Days must be dated buckets from the same population as the pageview count.
type ReportPeriod struct {
	Start, End    time.Time
	PreviousLabel string
	Days          []api.ChartDataPoint
}

type reportMetric struct {
	Label, Value, Change, Tone string
	delta, magnitude           string
}

func (m reportMetric) String() string {
	if m.Change == "" {
		return m.Value
	}
	return m.Value + " (" + m.Change + ")"
}

type reportDay struct {
	Date, Label, Value string
	Height             int
	Peak               bool
}

type reportRanking struct {
	Heading, Unit, More string
	Rows                []noticeBar
}

type siteSummary struct {
	Metrics    []reportMetric
	Days       []reportDay
	Horizontal bool
	Rankings   []reportRanking
}

func (m reportMetric) FontSize() int {
	switch n := utf8.RuneCountInString(m.Value); {
	case n > 18:
		return 14
	case n > 12:
		return 18
	default:
		return 24
	}
}

func NewSiteAnalyticsReport(locale, domain, periodLabel, freqLabel, dashURL, settingsURL string, current, previous ReportStats, period ReportPeriod) mailer.Mailable {
	locale = mailer.NormalizeLocale(locale)
	printer := message.NewPrinter(language.Make(locale))
	t := func(key string) string { return mailer.Translate(locale, key) }
	views := compareMetric(locale, printer, "reports.pageviews", current.Pageviews, previous.Pageviews, previous.Unavailable)
	sessions := compareMetric(locale, printer, "reports.sessions", current.Sessions, previous.Sessions, previous.Unavailable)
	m := &reportMail{
		template: "site_report.mjml", SettingsURL: settingsURL,
		LocaleCode: locale, SubjectLine: mailer.Translatef(locale, "subject.site_report", freqLabel, domain, periodLabel),
		Context:     domain + " · " + periodLabel,
		Title:       mailer.Translatef(locale, "reports.title", freqLabel),
		ActionLabel: t("reports.view_report"), ActionURL: dashURL,
	}
	var summary siteSummary
	m.Preview = t("reports.comparison")
	if !previous.Unavailable && views.delta != "" {
		m.Preview = views.Label + " " + views.delta
		if sessions.delta != "" {
			m.Preview += " · " + sessions.Label + " " + sessions.delta
		}
	}
	m.Body = m.Preview
	switch {
	case current.Pageviews == 0:
		m.Title = t("reports.empty")
		m.Preview = domain + " · " + m.Title
		m.Body = t("reports.empty_check")
		if dashURL == "" {
			m.Body = t("reports.empty_external")
		}
		m.ActionLabel = t("reports.open_dashboard")
	case previous.Unavailable:
		m.Body = t("reports.unavailable")
		m.Preview = m.Body
	case previous.Pageviews == 0:
		m.Body = t("reports.previously_zero")
	case current.Pageviews == previous.Pageviews:
		m.Title = t("reports.views_unchanged")
	case current.Pageviews > previous.Pageviews:
		m.Title = mailer.Translatef(locale, "reports.views_up", views.magnitude)
	default:
		m.Title = mailer.Translatef(locale, "reports.views_down", views.magnitude)
	}
	if current.Pageviews > 0 && dashURL != "" {
		var peak string
		summary.Days, peak = weeklyPageviews(locale, printer, period, current.Pageviews)
		if peak != "" {
			m.Body = peak
		}
	}

	if len(summary.Days) == 0 && !previous.Unavailable && period.PreviousLabel != "" && (current.Pageviews > 0 || previous.Pageviews > 0) {
		scale := max(current.Pageviews, previous.Pageviews)
		m.Bars = []noticeBar{
			{Label: periodLabel, Value: views.Value, Width: scaledBar(current.Pageviews, scale, 100)},
			{Label: period.PreviousLabel, Value: printer.Sprintf("%d", previous.Pageviews), Width: scaledBar(previous.Pageviews, scale, 100)},
		}
		m.Facts = append(m.Facts, noticeFact{Label: sessions.Label, Value: sessions.String()})
	} else if current.Pageviews > 0 || current.Sessions > 0 || previous.Unavailable {
		summary.Metrics = []reportMetric{views, sessions}
	}
	// Seven narrow columns cannot fit more than four digits and a separator
	// on small screens. Rotate the bars instead of rounding the counts.
	for _, day := range summary.Days {
		if utf8.RuneCountInString(day.Value) > 5 {
			summary.Horizontal = true
			break
		}
	}
	m.addSiteFacts(locale, printer, current)
	summary.Rankings = siteRankings(locale, printer, current)
	m.Content = summary
	return m
}

func (m *reportMail) addSiteFacts(locale string, printer *message.Printer, current ReportStats) {
	t := func(key string) string { return mailer.Translate(locale, key) }
	if current.Sessions > 0 {
		seconds := int(current.AvgSessionDuration)
		duration := mailer.Translatef(locale, "reports.duration_seconds", printer.Sprintf("%d", seconds))
		if seconds >= 60 {
			duration = mailer.Translatef(locale, "reports.duration_minutes_seconds", printer.Sprintf("%d", seconds/60), printer.Sprintf("%d", seconds%60))
		}
		m.Facts = append(m.Facts,
			noticeFact{Label: t("reports.bounce_rate"), Value: printer.Sprintf("%.1f%%", current.BounceRate)},
			noticeFact{Label: t("reports.avg_duration"), Value: duration},
		)
	}
}

// Keep the first and last parts of an exceptionally long display label.
// This is never applied to destinations, credentials or measurement values.
func rankingLabel(label string) string {
	const limit = 96
	if utf8.RuneCountInString(label) <= limit {
		return label
	}
	runes := []rune(label)
	return string(runes[:56]) + "…" + string(runes[len(runes)-39:])
}

func siteRankings(locale string, printer *message.Printer, current ReportStats) []reportRanking {
	const maxRows = 5
	t := func(key string) string { return mailer.Translate(locale, key) }
	var rankings []reportRanking
	add := func(heading, unit string, rows []api.MetricStat, more int) {
		if len(rows) == 0 {
			return
		}
		group := reportRanking{Heading: t(heading), Unit: unit}
		for _, row := range rows[:min(len(rows), maxRows)] {
			group.Rows = append(group.Rows, noticeBar{Label: rankingLabel(row.Name), Value: printer.Sprintf("%d", row.Value), Width: scaledBar(row.Value, rows[0].Value, 100)})
		}
		if more > 0 {
			group.More = mailer.Translatef(locale, "reports.more", printer.Sprintf("%d", more))
		}
		rankings = append(rankings, group)
	}
	// These are already ranked and limited at the store. The total number of
	// distinct paths and referrers is unknown.
	add("reports.top_pages", t("reports.pageviews"), current.TopPages, 0)
	add("reports.top_referrers", t("reports.pageviews"), current.TopReferrers, 0)
	// Select the highest counts in bounded space without reordering a shared slice.
	goals := make([]api.MetricStat, 0, maxRows+1)
	for _, goal := range current.Goals {
		row := api.MetricStat{Name: goal.Name, Value: goal.Conversions}
		i, _ := slices.BinarySearchFunc(goals, row, func(a, b api.MetricStat) int {
			return cmp.Or(cmp.Compare(b.Value, a.Value), strings.Compare(a.Name, b.Name))
		})
		if i < maxRows {
			goals = slices.Insert(goals, i, row)
			goals = goals[:min(len(goals), maxRows)]
		}
	}
	add("reports.goal_completions", "", goals, len(current.Goals)-len(goals))
	return rankings
}

func compareMetric(locale string, printer *message.Printer, key string, current, previous int, unavailable bool) reportMetric {
	metric := reportMetric{Label: mailer.Translate(locale, key), Value: printer.Sprintf("%d", current)}
	switch {
	case unavailable:
		metric.Change = mailer.Translate(locale, "reports.unavailable")
	case previous == 0 && current == 0:
		metric.Change = mailer.Translate(locale, "reports.no_activity")
	case previous == 0:
		metric.Change = mailer.Translate(locale, "reports.previously_zero")
	case previous == current:
		metric.Change = mailer.Translate(locale, "reports.unchanged")
	default:
		difference, sign := current-previous, "+"
		metric.Tone = "positive"
		if difference < 0 {
			difference, sign = -difference, "−"
			metric.Tone = "negative"
		}
		metric.delta = sign + printer.Sprintf("%d", difference)
		percent := 100 * float64(difference) / float64(previous)
		if percent < 1 {
			metric.magnitude = mailer.Translate(locale, "reports.under_one")
			metric.Change = sign + "<1%"
		} else {
			metric.magnitude = printer.Sprintf("%.0f%%", math.Round(percent))
			metric.Change = sign + metric.magnitude
		}
	}
	return metric
}

func scaledBar[T int | float64](value, peak T, size int) int {
	if value <= 0 || peak <= 0 {
		return 0
	}
	return max(1, int(math.Round(float64(value)/float64(peak)*float64(size))))
}

func weeklyPageviews(locale string, printer *message.Printer, period ReportPeriod, total int) ([]reportDay, string) {
	start := period.Start
	if total <= 0 || len(period.Days) != 7 || start.IsZero() ||
		start.Hour() != 0 || start.Minute() != 0 || start.Second() != 0 || start.Nanosecond() != 0 ||
		!start.AddDate(0, 0, 7).Equal(period.End) {
		return nil, ""
	}
	remaining, peak, peakIndex := total, 0, -1
	for i, day := range period.Days {
		if !day.Time.Equal(start.AddDate(0, 0, i)) || day.Pageviews < 0 || day.Pageviews > remaining {
			return nil, ""
		}
		remaining -= day.Pageviews
		if day.Pageviews > peak {
			peak, peakIndex = day.Pageviews, i
		} else if day.Pageviews == peak {
			peakIndex = -1
		}
	}
	if remaining != 0 {
		return nil, ""
	}
	days := make([]reportDay, len(period.Days))
	var summary string
	for i, day := range period.Days {
		date := day.Time.In(start.Location())
		weekdayKey := "reports.day." + strings.ToLower(date.Weekday().String())
		days[i] = reportDay{
			Date: date.Format(time.DateOnly), Label: mailer.Translate(locale, weekdayKey),
			Value: printer.Sprintf("%d", day.Pageviews), Height: scaledBar(day.Pageviews, peak, 100), Peak: i == peakIndex,
		}
		if i == peakIndex {
			summary = mailer.Translatef(locale, "reports.peak", days[i].Label+" "+FormatSingleDayLabel(locale, date), days[i].Value)
		}
	}
	return days, summary
}

type DigestSiteEntry struct {
	Domain, DashURL                  string
	Pageviews, PrevPageviews         int
	Sessions, PrevSessions           int
	Goals, PrevGoals                 int
	Unavailable, PreviousUnavailable bool
}

type digestSite struct {
	Domain, DashURL string
	Metrics         []reportMetric
}

func NewAnalyticsDigest(locale, periodLabel, freqLabel, dashURL, settingsURL string, sites []DigestSiteEntry) mailer.Mailable {
	return NewAnalyticsDigestWithSubjectLabel(locale, periodLabel, freqLabel, freqLabel, dashURL, settingsURL, sites)
}

func NewAnalyticsDigestWithSubjectLabel(locale, periodLabel, freqLabel, subjectFreqLabel, dashURL, settingsURL string, sites []DigestSiteEntry) mailer.Mailable {
	locale = mailer.NormalizeLocale(locale)
	if subjectFreqLabel == "" {
		subjectFreqLabel = freqLabel
	}
	m := &reportMail{
		template: "analytics_digest.mjml", SettingsURL: settingsURL,
		LocaleCode: locale, SubjectLine: mailer.Translatef(locale, "subject.analytics_digest", subjectFreqLabel, periodLabel),
		Context: periodLabel, Title: mailer.Translatef(locale, "reports.digest_title", freqLabel),
		Preview:     mailer.Translate(locale, "reports.comparison"),
		ActionLabel: mailer.Translate(locale, "reports.open_dashboard"), ActionURL: dashURL,
	}
	printer := message.NewPrinter(language.Make(locale))
	rows := make([]digestSite, len(sites))
	var changes []string
	for i, site := range sites {
		rows[i].Domain = site.Domain
		if site.DashURL != dashURL {
			rows[i].DashURL = site.DashURL
		}
		if site.Unavailable {
			continue
		}
		views := compareMetric(locale, printer, "reports.pageviews", site.Pageviews, site.PrevPageviews, site.PreviousUnavailable)
		rows[i].Metrics = []reportMetric{
			views,
			compareMetric(locale, printer, "reports.sessions", site.Sessions, site.PrevSessions, site.PreviousUnavailable),
			compareMetric(locale, printer, "reports.goal_completions", site.Goals, site.PrevGoals, site.PreviousUnavailable),
		}
		if len(sites) == 1 {
			m.Context = site.Domain + " · " + periodLabel
			if site.DashURL != "" {
				m.ActionURL = site.DashURL
				m.ActionLabel = mailer.Translate(locale, "reports.view_report")
			}
			goals := rows[i].Metrics[2]
			m.Facts = []noticeFact{{Label: goals.Label, Value: goals.String()}}
			rows[i].Metrics = rows[i].Metrics[:2]
		} else if views.delta != "" && len(changes) < 2 {
			changes = append(changes, site.Domain+" "+views.delta)
		}
	}
	m.Body = m.Preview
	if len(changes) > 0 {
		m.Body = mailer.Translate(locale, "reports.pageviews") + " · " + strings.Join(changes, " · ") + ". " + m.Preview
	}
	m.Content = rows
	return m
}

// FormatPeriodLabel formats a human-readable period label for the given start/end times.
func FormatPeriodLabel(start, end time.Time) string {
	if start.Month() == end.Month() && start.Year() == end.Year() {
		return fmt.Sprintf("%s %d–%d, %d", start.Month().String()[:3], start.Day(), end.Day(), start.Year())
	}
	return fmt.Sprintf("%s %d – %s %d, %d",
		start.Month().String()[:3], start.Day(),
		end.Month().String()[:3], end.Day(),
		end.Year(),
	)
}

func LocalizedFrequencyLabel(locale string, freq string) string {
	return mailer.Translate(locale, "freq."+freq)
}

func LocalizedReportFrequencyLabel(locale string, freq string) string {
	return mailer.Translate(locale, "freq.report."+freq)
}

func LocalizedDigestFrequencyLabel(locale string, freq string) string {
	return mailer.Translate(locale, "freq.digest."+freq)
}

func LocalizedDigestSubjectFrequencyLabel(locale string, freq string) string {
	return mailer.Translate(locale, "freq.digest_subject."+freq)
}

func FormatPeriodLabelForLocale(locale string, start, end time.Time) string {
	locale = mailer.NormalizeLocale(locale)
	if start.Year() != end.Year() {
		return FormatSingleDayLabel(locale, start) + " – " + FormatSingleDayLabel(locale, end)
	}
	if start.Month() == end.Month() {
		switch locale {
		case "de":
			return fmt.Sprintf("%d.-%d. %s %d", start.Day(), end.Day(), mailer.MonthName(locale, start.Month(), false), start.Year())
		case "es", "fr", "it", "nl", "pt":
			return fmt.Sprintf("%d-%d %s %d", start.Day(), end.Day(), mailer.MonthName(locale, start.Month(), true), start.Year())
		default:
			return fmt.Sprintf("%s %d–%d, %d", mailer.MonthName(locale, start.Month(), true), start.Day(), end.Day(), start.Year())
		}
	}

	switch locale {
	case "de":
		return fmt.Sprintf("%d. %s - %d. %s %d", start.Day(), mailer.MonthName(locale, start.Month(), false), end.Day(), mailer.MonthName(locale, end.Month(), false), end.Year())
	case "es", "fr", "it", "nl", "pt":
		return fmt.Sprintf("%d %s - %d %s %d", start.Day(), mailer.MonthName(locale, start.Month(), true), end.Day(), mailer.MonthName(locale, end.Month(), true), end.Year())
	default:
		return fmt.Sprintf("%s %d – %s %d, %d",
			mailer.MonthName(locale, start.Month(), true), start.Day(),
			mailer.MonthName(locale, end.Month(), true), end.Day(),
			end.Year(),
		)
	}
}

func FormatSingleDayLabel(locale string, day time.Time) string {
	locale = mailer.NormalizeLocale(locale)
	switch locale {
	case "de":
		return fmt.Sprintf("%d. %s %d", day.Day(), mailer.MonthName(locale, day.Month(), false), day.Year())
	case "fr", "it", "nl", "pt":
		return fmt.Sprintf("%d %s %d", day.Day(), mailer.MonthName(locale, day.Month(), false), day.Year())
	case "es":
		return fmt.Sprintf("%d %s %d", day.Day(), mailer.MonthName(locale, day.Month(), true), day.Year())
	default:
		return fmt.Sprintf("%s %d, %d", mailer.MonthName(locale, day.Month(), true), day.Day(), day.Year())
	}
}

func FormatMonthYearLabel(locale string, day time.Time) string {
	locale = mailer.NormalizeLocale(locale)
	return fmt.Sprintf("%s %d", mailer.MonthName(locale, day.Month(), false), day.Year())
}
