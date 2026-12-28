package mailables

import (
	"fmt"
	"html"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"hitkeep/api"
	"hitkeep/mailer"
	opportunitysvc "hitkeep/opportunities"
)

func TestSelfContainedReportTemplatesRetainContentWithoutAuthenticatedLinks(t *testing.T) {
	preview := opportunitysvc.DigestPreview{ShouldSend: true, Items: []opportunitysvc.DigestItem{{
		ID: "opportunity-1", TitleKey: "opportunities.catalog.checkout_conversion.title",
		DigestKey: "opportunities.catalog.checkout_conversion.digest", ActionKey: "opportunities.catalog.checkout_conversion.action",
		CopyParams: map[string]any{"conversion_rate": "42%"}, Evidence: []api.OpportunityEvidence{{ID: "conversion_rate", LabelKey: "opportunities.evidence.checkout_conversion_rate", Value: "42%"}},
		CitedEvidenceIDs: []string{"conversion_rate"},
	}}}
	tests := []struct {
		name  string
		email mailer.Mailable
		want  []string
	}{
		{
			name: "site summary",
			email: NewSiteAnalyticsReport("en", "client.example", "July 18, 2026", "Daily", "", "",
				ReportStats{Pageviews: 123, Sessions: 45, Goals: []api.GoalStats{{Name: "Signup", Conversions: 7}}}, ReportStats{Pageviews: 100, Sessions: 40}, ReportPeriod{}),
			want: []string{"client.example", "123", "45", "Signup"},
		},
		{
			name:  "portfolio digest",
			email: NewAnalyticsDigestWithSubjectLabel("en", "July 12–18, 2026", "Weekly", "weekly", "", "", []DigestSiteEntry{{Domain: "client.example", Pageviews: 123, Sessions: 45, Goals: 7}}),
			want:  []string{"client.example", "123", "45"},
		},
		{
			name:  "opportunity brief",
			email: NewOpportunityDigestWithSubjectLabel("en", "client.example", "July 12–18, 2026", "Weekly", "weekly", "", "", preview),
			want:  []string{"client.example", "42%", "Orders per checkout start"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rendered, err := mailer.Render(tt.email, mailer.RenderOptions{})
			if err != nil {
				t.Fatalf("render self-contained email: %v", err)
			}
			for _, body := range []string{rendered.HTML, rendered.Text} {
				for _, forbidden := range []string{"/dashboard", "/settings/reports", "/opportunities", "/share/"} {
					if strings.Contains(body, forbidden) {
						t.Fatalf("self-contained report leaked %q", forbidden)
					}
				}
				for _, want := range tt.want {
					if !strings.Contains(body, want) {
						t.Fatalf("self-contained report lost %q", want)
					}
				}
			}
		})
	}
}

func TestLocalizedFrequencyLabelsUseMailContext(t *testing.T) {
	tests := []struct {
		locale        string
		freq          string
		reportLabel   string
		digestLabel   string
		subjectLabel  string
		digestTitle   string
		digestSubject string
	}{
		{
			locale:        "de",
			freq:          "daily",
			reportLabel:   "Täglicher",
			digestLabel:   "Tägliche",
			subjectLabel:  "tägliche",
			digestTitle:   "Tägliche Analytics-Übersicht",
			digestSubject: "Deine tägliche Analytics-Übersicht - 16. April 2026",
		},
		{
			locale:        "de",
			freq:          "weekly",
			reportLabel:   "Wöchentlicher",
			digestLabel:   "Wöchentliche",
			subjectLabel:  "wöchentliche",
			digestTitle:   "Wöchentliche Analytics-Übersicht",
			digestSubject: "Deine wöchentliche Analytics-Übersicht - 16. April 2026",
		},
		{
			locale:        "de",
			freq:          "monthly",
			reportLabel:   "Monatlicher",
			digestLabel:   "Monatliche",
			subjectLabel:  "monatliche",
			digestTitle:   "Monatliche Analytics-Übersicht",
			digestSubject: "Deine monatliche Analytics-Übersicht - 16. April 2026",
		},
		{
			locale:        "fr",
			freq:          "weekly",
			reportLabel:   "hebdomadaire",
			digestLabel:   "hebdomadaire",
			subjectLabel:  "hebdomadaire",
			digestTitle:   "Résumé d'analytique hebdomadaire",
			digestSubject: "Votre résumé hebdomadaire d'analytique - 16 avril 2026",
		},
		{
			locale:        "es",
			freq:          "weekly",
			reportLabel:   "semanal",
			digestLabel:   "semanal",
			subjectLabel:  "semanal",
			digestTitle:   "Resumen de analítica semanal",
			digestSubject: "Tu resumen semanal de analítica - 16 de abril de 2026",
		},
		{
			locale:        "it",
			freq:          "weekly",
			reportLabel:   "settimanale",
			digestLabel:   "settimanale",
			subjectLabel:  "settimanale",
			digestTitle:   "Riepilogo di analitica settimanale",
			digestSubject: "Il tuo riepilogo settimanale di analitica - 16 aprile 2026",
		},
		{
			locale:        "nl",
			freq:          "weekly",
			reportLabel:   "Wekelijks",
			digestLabel:   "Wekelijks",
			subjectLabel:  "wekelijkse",
			digestTitle:   "Wekelijks Analytics-overzicht",
			digestSubject: "Je wekelijkse Analytics-overzicht - 16 april 2026",
		},
	}

	for _, tt := range tests {
		t.Run(tt.locale+"_"+tt.freq, func(t *testing.T) {
			if got := LocalizedReportFrequencyLabel(tt.locale, tt.freq); got != tt.reportLabel {
				t.Fatalf("report label = %q, want %q", got, tt.reportLabel)
			}
			if got := LocalizedDigestFrequencyLabel(tt.locale, tt.freq); got != tt.digestLabel {
				t.Fatalf("digest label = %q, want %q", got, tt.digestLabel)
			}
			if got := LocalizedDigestSubjectFrequencyLabel(tt.locale, tt.freq); got != tt.subjectLabel {
				t.Fatalf("digest subject label = %q, want %q", got, tt.subjectLabel)
			}
			if got := mailer.Translatef(tt.locale, "reports.digest_title", tt.digestLabel); got != tt.digestTitle {
				t.Fatalf("digest title = %q, want %q", got, tt.digestTitle)
			}
			digest := NewAnalyticsDigestWithSubjectLabel(tt.locale, localizedExampleDate(tt.locale), tt.digestLabel, tt.subjectLabel, "https://example.com/dashboard", "https://example.com/settings", nil)
			if got := digest.Subject(); got != tt.digestSubject {
				t.Fatalf("digest subject = %q, want %q", got, tt.digestSubject)
			}
		})
	}
}

func TestOpportunityDigestMailableUsesSafeLocalizedOpportunityData(t *testing.T) {
	preview := opportunitysvc.DigestPreview{
		Frequency:  api.ReportFrequencyWeekly,
		ShouldSend: true,
		Reason:     opportunitysvc.DigestPreviewReasonReady,
		Items: []opportunitysvc.DigestItem{
			{
				ID:          uuid.NewString(),
				SiteID:      uuid.NewString(),
				TypeKey:     "opportunities.types.checkout_conversion",
				TitleKey:    "opportunities.catalog.checkout_conversion.title",
				ActionKey:   "opportunities.catalog.checkout_conversion.action",
				DigestKey:   "opportunities.catalog.checkout_conversion.digest",
				CopyParams:  map[string]any{"conversion_rate": "42%"},
				ImpactValue: "$1,200",
				Confidence:  "high",
				Score:       91,
				Evidence: []api.OpportunityEvidence{
					{ID: "checkout_completion_rate", LabelKey: "opportunities.evidence.checkout_completion_rate", Value: "50.0% (21/42)"},
					{ID: "order_linkage_rate", LabelKey: "opportunities.evidence.order_linkage_rate", Value: "100.0% (21/21)"},
					{ID: "conversion_rate", LabelKey: "opportunities.evidence.checkout_conversion_rate", Value: "42%"},
				},
				CitedEvidenceIDs: []string{"checkout_completion_rate", "order_linkage_rate", "conversion_rate"},
			},
		},
	}

	digest := NewOpportunityDigestWithSubjectLabel(
		"en",
		"shop.example",
		"May 4-10, 2026",
		"Weekly",
		"weekly",
		"https://app.example/sites/site-1/opportunities",
		"https://app.example/settings/email",
		preview,
	)

	if got := digest.Subject(); got != "1 weekly opportunity for shop.example - May 4-10, 2026" {
		t.Fatalf("unexpected subject %q", got)
	}
	if digest.Template() != "opportunity_digest.mjml" {
		t.Fatalf("unexpected template %q", digest.Template())
	}
	items := digest.Data().(*reportMail).Content.([]opportunityItem)
	if len(items) != 1 {
		t.Fatalf("expected one opportunity digest item, got %#v", items)
	}
	item := items[0]
	if item.Title != "Review checkout tracking" || item.Digest != "The order-to-start ratio is 42%." || item.Action == "" {
		t.Fatalf("expected localized opportunity copy, got %#v", item)
	}
	renderedItem := fmt.Sprintf("%#v", item)
	for _, forbidden := range []string{"TitleKey", "RawPrompt", "ProviderResponse", "opportunities.catalog.checkout_conversion.title"} {
		if strings.Contains(renderedItem, forbidden) {
			t.Fatalf("opportunity digest item leaked raw/internal field %q: %s", forbidden, renderedItem)
		}
	}
	if len(item.Facts) != 5 || item.Facts[0].Label != "Checkout session completion" || item.Facts[1].Label != "Order linkage" || item.Facts[2].Label != "Orders per checkout start" || item.Facts[2].Value != "42%" {
		t.Fatalf("expected localized evidence snippet, got %#v", item.Facts)
	}
}

func TestOpportunityDigestMailableLocalizesNonCheckoutFamilies(t *testing.T) {
	preview := opportunitysvc.DigestPreview{
		Frequency:  api.ReportFrequencyWeekly,
		ShouldSend: true,
		Reason:     opportunitysvc.DigestPreviewReasonReady,
		Items: []opportunitysvc.DigestItem{
			{
				ID:         uuid.NewString(),
				SiteID:     uuid.NewString(),
				TypeKey:    "opportunities.types.traffic_quality",
				TitleKey:   "opportunities.catalog.traffic_quality.title",
				ActionKey:  "opportunities.catalog.traffic_quality.action",
				DigestKey:  "opportunities.catalog.traffic_quality.digest",
				CopyParams: map[string]any{"source": "Google", "source_hits": "1,200"},
				Score:      82,
			},
		},
	}

	digest := NewOpportunityDigestWithSubjectLabel("en", "shop.example", "May 4-10, 2026", "Weekly", "weekly", "https://app.example/opportunities", "https://app.example/settings", preview)
	item := digest.Data().(*reportMail).Content.([]opportunityItem)[0]

	if item.Title != "Review traffic from Google" || item.Digest != "Review traffic from Google." {
		t.Fatalf("expected localized traffic quality digest copy, got %#v", item)
	}
	if strings.Contains(fmt.Sprintf("%#v", item), "opportunities.catalog.traffic_quality") {
		t.Fatalf("traffic quality digest leaked translation key: %#v", item)
	}
}

func TestOpportunityDigestMailableUsesOnlyCitedLocalizedEvidence(t *testing.T) {
	preview := opportunitysvc.DigestPreview{
		Frequency:  api.ReportFrequencyWeekly,
		ShouldSend: true,
		Reason:     opportunitysvc.DigestPreviewReasonReady,
		Items: []opportunitysvc.DigestItem{
			{
				ID:         uuid.NewString(),
				SiteID:     uuid.NewString(),
				TypeKey:    "opportunities.types.traffic_quality",
				TitleKey:   "opportunities.catalog.traffic_quality.title",
				ActionKey:  "opportunities.catalog.traffic_quality.action",
				DigestKey:  "opportunities.catalog.traffic_quality.digest",
				CopyParams: map[string]any{"source": "Google"},
				Evidence: []api.OpportunityEvidence{
					{ID: "pageviews", LabelKey: "opportunities.evidence.pageviews", Value: "1,200"},
					{ID: "sessions", LabelKey: "opportunities.evidence.sessions", Value: "640"},
					{ID: "top_source", LabelKey: "opportunities.evidence.top_source", Value: "Google"},
					{ID: "orders", LabelKey: "opportunities.evidence.orders", Value: "12"},
				},
				CitedEvidenceIDs: []string{"pageviews", "sessions", "top_source"},
			},
		},
	}

	digest := NewOpportunityDigestWithSubjectLabel("en", "shop.example", "May 4-10, 2026", "Weekly", "weekly", "https://app.example/opportunities", "https://app.example/settings", preview)
	evidence := digest.Data().(*reportMail).Content.([]opportunityItem)[0].Facts

	if len(evidence) != 3 {
		t.Fatalf("expected only cited evidence snippets, got %#v", evidence)
	}
	for _, item := range evidence {
		if strings.HasPrefix(item.Label, "opportunities.evidence.") {
			t.Fatalf("expected localized evidence label, got %#v", evidence)
		}
		if item.Label == "Orders" || item.Value == "12" {
			t.Fatalf("uncited evidence leaked into digest: %#v", evidence)
		}
	}
}

func localizedExampleDate(locale string) string {
	switch locale {
	case "de":
		return "16. April 2026"
	case "fr":
		return "16 avril 2026"
	case "es":
		return "16 de abril de 2026"
	case "it":
		return "16 aprile 2026"
	case "nl":
		return "16 april 2026"
	default:
		return "April 16, 2026"
	}
}

func TestReportMetricComparisons(t *testing.T) {
	printer := message.NewPrinter(language.English)
	for _, tt := range []struct {
		current, previous int
		unavailable       bool
		change, tone      string
	}{
		{20, 0, false, "Previously zero", ""},
		{0, 0, false, "No activity", ""},
		{0, 30, false, "−100%", "negative"},
		{20, 20, false, "Unchanged", ""},
		{1001, 1000, false, "+<1%", "positive"},
		{999, 1000, false, "−<1%", "negative"},
		{48213, 41002, false, "+18%", "positive"},
		{9120, 41002, false, "−78%", "negative"},
		{20, 0, true, "No comparison available", ""},
	} {
		m := compareMetric("en", printer, "reports.pageviews", tt.current, tt.previous, tt.unavailable)
		if m.Change != tt.change || m.Tone != tt.tone {
			t.Errorf("%+v: got %q (%s)", tt, m.Change, m.Tone)
		}
	}
}

func TestWeeklyReportRequiresVerifiedDatesAndTotal(t *testing.T) {
	start := time.Date(2026, 9, 22, 0, 0, 0, 0, time.UTC)
	period := ReportPeriod{Start: start, End: start.AddDate(0, 0, 7), PreviousLabel: "Sep 15–21, 2026"}
	for i, count := range []int{5, 6, 0, 8, 7, 6, 7} {
		period.Days = append(period.Days, api.ChartDataPoint{Time: start.AddDate(0, 0, i), Pageviews: count})
	}
	report := func(period ReportPeriod) *reportMail {
		return NewSiteAnalyticsReport("en", "example.test", "Sep 22–28, 2026", "Weekly", "https://example.test/dashboard", "",
			ReportStats{Pageviews: 39, Sessions: 20}, ReportStats{Pageviews: 30, Sessions: 22}, period).(*reportMail)
	}
	weekly := report(period)
	days := weekly.Content.(siteSummary).Days
	if len(days) != 7 || days[1].Height != 75 || days[2].Height != 0 || days[3].Label != "Fri" || !days[3].Peak || days[3].Height != 100 || !strings.Contains(weekly.Body, "Sep 25") {
		t.Fatalf("unexpected weekly chart: %+v, %s", days, weekly.Body)
	}
	rendered, err := mailer.Render(weekly, mailer.RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rendered.Text, "2026-09-24   0") || strings.Count(rendered.HTML, `class="plot"`) != 6 {
		t.Fatal("zero day needs a dated text value and no colored bar")
	}
	for _, change := range []func(*ReportPeriod){
		func(p *ReportPeriod) { p.Days = p.Days[:6] },
		func(p *ReportPeriod) { p.Days[1].Time = p.Days[0].Time },
		func(p *ReportPeriod) { p.Days[2].Time = p.Days[2].Time.Add(time.Hour) },
		func(p *ReportPeriod) { p.Days[2].Pageviews++ },
		func(p *ReportPeriod) { p.End = p.End.AddDate(0, 0, 1) },
	} {
		invalid := period
		invalid.Days = append([]api.ChartDataPoint(nil), period.Days...)
		change(&invalid)
		got := report(invalid)
		if len(got.Content.(siteSummary).Days) != 0 || len(got.Bars) != 2 || got.Bars[0].Width != 100 || got.Bars[1].Width != 77 {
			t.Errorf("expected a comparison of period totals, got %+v", got)
		}
	}
}

func TestReportUnsubscribeIsDeliverySpecific(t *testing.T) {
	base := NewAnalyticsDigest("en", "September", "Monthly", "", "", []DigestSiteEntry{{Domain: "shop.example", Pageviews: 12}})
	for _, id := range []string{"one", "two"} {
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			link := "https://example.test/unsubscribe/" + id
			delivery := WithReportUnsubscribe(base, link)
			rendered, err := mailer.Render(delivery, mailer.RenderOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(rendered.HTML, link) || !strings.Contains(rendered.Text, link) || base.Data().(*reportMail).UnsubscribeURL != "" {
				t.Fatal("report delivery reused or modified another recipient's controls")
			}
		})
	}
}

func TestOpportunityDigestUsesRequestedSearchDays(t *testing.T) {
	// Search Console uses the UTC dates of the bounds as Pacific day labels.
	start := time.Date(2026, 5, 1, 17, 15, 0, 0, time.FixedZone("PDT", -7*60*60))
	item := opportunitysvc.DigestItem{
		Kind:        "search",
		TitleKey:    "opportunities.catalog.search_visibility.title",
		Observation: &api.OpportunityObservation{State: api.OpportunityObserved, From: start, To: start.Add(45 * time.Minute)},
	}
	digest := NewOpportunityDigest("en", "example.test", "September", "Weekly", "", "", opportunitysvc.DigestPreview{Items: []opportunitysvc.DigestItem{item}})
	rendered, err := mailer.Render(digest, mailer.RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{rendered.Text, rendered.HTML} {
		if !strings.Contains(body, "Requested dates (Pacific time, gaps possible)") || !strings.Contains(body, "May 2, 2026") {
			t.Fatal("missing requested Pacific date or coverage caveat")
		}
		if strings.Contains(body, "Measurement period (UTC)") || strings.Contains(body, "00:15") || strings.Contains(body, "May 1, 2026") {
			t.Fatal("claimed an exact UTC interval or shifted the requested calendar day")
		}
	}
}

func TestOpportunityDigestDatesEachObservation(t *testing.T) {
	start := time.Date(2026, 5, 2, 0, 0, 0, 0, time.UTC)
	item := opportunitysvc.DigestItem{
		TitleKey:       "opportunities.catalog.traffic_quality.title",
		CopyParams:     map[string]any{"source": "example.test"},
		ImpactLabelKey: "opportunities.impact.pageviews_to_route", ImpactValue: "985",
		Observation: &api.OpportunityObservation{
			State: api.OpportunityObserved, From: start, To: start.Add(24*time.Hour - time.Second),
			Previous: &api.OpportunityComparison{From: start.Add(-24 * time.Hour), To: start.Add(-time.Second), ImpactValue: 709},
		},
	}
	digest := NewOpportunityDigest("en", "example.test", "September", "Weekly", "", "", opportunitysvc.DigestPreview{Items: []opportunitysvc.DigestItem{item}})
	rendered, err := mailer.Render(digest, mailer.RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{rendered.Text, rendered.HTML} {
		for _, want := range []string{"Measurement period (UTC)", "May 2, 2026", "985", "Previous pageviews", "May 1, 2026", "709"} {
			if !strings.Contains(body, want) {
				t.Fatalf("opportunity digest lost %q", want)
			}
		}
	}
}

func TestOpportunityDigestUsesValidatedLabelsAndLiteralData(t *testing.T) {
	item := opportunitysvc.DigestItem{
		TitleKey:       "opportunities.catalog.traffic_quality.title",
		CopyParams:     map[string]any{"source": "{{source_hits}}", "source_hits": "999"},
		ImpactLabelKey: "opportunities.impact.checkout_starts", ImpactValue: "200",
		Confidence: "high", Score: 91,
		Evidence:         []api.OpportunityEvidence{{ID: "missing", LabelKey: "opportunities.evidence.unknown", Value: "secret"}},
		CitedEvidenceIDs: []string{"missing"},
	}
	digest := NewOpportunityDigest("en", "example.test", "September", "Weekly", "", "", opportunitysvc.DigestPreview{Items: []opportunitysvc.DigestItem{item}})
	rendered, err := mailer.Render(digest, mailer.RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{rendered.Text, rendered.HTML} {
		if !strings.Contains(body, "{{source_hits}}") || strings.Contains(body, "secret") || strings.Contains(body, "opportunities.evidence.") ||
			!strings.Contains(body, "Checkout starts") || !strings.Contains(body, "200") || !strings.Contains(body, "High") {
			t.Fatal("lost impact units, leaked unvalidated evidence or expanded a value as a template")
		}
	}
}

func TestLargePortfolioKeepsEveryAuthorizedSiteAndControl(t *testing.T) {
	t.Parallel()
	for _, size := range []int{50, 150} {
		sites := make([]DigestSiteEntry, size)
		for i := range sites {
			query := url.Values{
				"site":   {fmt.Sprintf("00000000-0000-0000-0000-%012d", i)},
				"from":   {"2026-09-01T00:00:00Z"},
				"to":     {"2026-09-30T23:59:59.999Z"},
				"report": {"true"},
			}
			sites[i] = DigestSiteEntry{
				Domain:    fmt.Sprintf("analytics-property-%03d.example.org", i),
				DashURL:   "https://app.example/dashboard?" + query.Encode(),
				Pageviews: 54000, PrevPageviews: 53000, Sessions: 36000, PrevSessions: 34000, Goals: 100, PrevGoals: 95,
			}
		}
		const unsubscribe = "https://app.example/api/reports/unsubscribe/preview"
		for _, locale := range mailer.SupportedLocales() {
			digest := NewAnalyticsDigest(locale, "September 2026", LocalizedDigestFrequencyLabel(locale, "monthly"), "https://app.example/dashboard", "https://app.example/settings", sites)
			r, err := mailer.Render(WithReportUnsubscribe(digest, unsubscribe), mailer.RenderOptions{})
			if err != nil {
				t.Fatalf("%d sites %s: %v", size, locale, err)
			}
			if len(r.HTML) >= mailer.MaxHTMLBytes || !strings.Contains(r.HTML, unsubscribe) || !strings.Contains(r.Text, unsubscribe) {
				t.Fatalf("%d sites %s: delivery controls missing", size, locale)
			}
			decoded := html.UnescapeString(r.HTML)
			for _, site := range sites {
				if !strings.Contains(decoded, site.Domain) || !strings.Contains(decoded, site.DashURL) || !strings.Contains(r.Text, site.DashURL) {
					t.Fatalf("%d sites %s: incomplete site %s", size, locale, site.Domain)
				}
			}
		}
	}
}

func TestReportRankingsStayBoundedAndPreserveExactCounts(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 9, 22, 0, 0, 0, 0, time.UTC)
	period := ReportPeriod{Start: start, End: start.AddDate(0, 0, 7)}
	for i := range 7 {
		period.Days = append(period.Days, api.ChartDataPoint{Time: start.AddDate(0, 0, i), Pageviews: 401_234_567})
	}
	path := "/shop/" + strings.Repeat("長い商品名", 500) + "/checkout"
	current := ReportStats{Pageviews: 2_808_641_969, Sessions: 1_401_231_472, TopPages: []api.MetricStat{{Name: path, Value: 901_345_678}, {Name: "/articles/<b>news</b>", Value: 123}}, TopReferrers: []api.MetricStat{{Name: "news.example", Value: 421_991_103}}}
	for i := range 1000 {
		current.Goals = append(current.Goals, api.GoalStats{Name: fmt.Sprintf("Goal %d", i), Conversions: i})
	}
	m := NewSiteAnalyticsReport("en", "store.example", "Sep 22–28", "Weekly", "https://app.example/dashboard", "", current, ReportStats{Pageviews: 1_000_000_000}, period).(*reportMail)
	content := m.Content.(siteSummary)
	if !content.Horizontal || len(content.Rankings) != 3 {
		t.Fatalf("horizontal chart: %t, groups: %d", content.Horizontal, len(content.Rankings))
	}
	pages, goals := content.Rankings[0], content.Rankings[2]
	if len(pages.Rows) != 2 || !strings.HasPrefix(pages.Rows[0].Label, "/shop/") || !strings.HasSuffix(pages.Rows[0].Label, "/checkout") || !utf8.ValidString(pages.Rows[0].Label) || utf8.RuneCountInString(pages.Rows[0].Label) > 96 {
		t.Fatal("long paths must keep both ends within the display budget")
	}
	if len(goals.Rows) != 5 || goals.Rows[0].Label != "Goal 999" || goals.Rows[4].Label != "Goal 995" || goals.More != "+995 more" || current.Goals[0].Conversions != 0 {
		t.Fatalf("unexpected goal ranking: %+v", goals)
	}
	r, err := mailer.Render(m, mailer.RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"2,808,641,969", "401,234,567", "901,345,678", "421,991,103", "/articles/<b>news</b>", "Goal 999", "+995 more"} {
		if !strings.Contains(html.UnescapeString(r.HTML), expected) || !strings.Contains(r.Text, expected) {
			t.Errorf("missing exact label or count %q", expected)
		}
	}
	if strings.Contains(r.HTML, "<b>news</b>") || len(r.HTML) > 80*1024 {
		t.Fatal("unsafe or oversized site summary")
	}
}
