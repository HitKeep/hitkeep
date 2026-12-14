package mailables

import (
	"html"
	"strings"
	"testing"
	"time"

	"hitkeep/api"
	"hitkeep/mailer"
)

func TestReportInvitationUsesIssuedDeadlineAndScope(t *testing.T) {
	t.Parallel()
	const link = "https://app.example/prefix/report-confirmation?token=example-only"
	metadata := api.ReportRecipientConfirmation{
		TeamName:   "Northwind",
		ReportName: "Shop & blog",
		Schedule:   api.ReportSchedule{Frequency: api.ReportFrequencyMonthly},
		Sites:      []api.ReportSite{{Domain: "shop.example"}, {Domain: "blog.example"}},
		ExpiresAt:  time.Date(2027, 1, 1, 0, 35, 0, 0, time.FixedZone("UTC+2", 7200)),
	}
	msg, err := mailer.Render(NewReportRecipientConfirmation(link, "de-DE", metadata), mailer.RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Northwind", "Shop & blog", "Monatlich", "shop.example, blog.example", "31. Dezember 2026", "22:35 UTC", link} {
		if !strings.Contains(msg.Text, want) || !strings.Contains(html.UnescapeString(msg.HTML), want) {
			t.Errorf("missing %q from report invitation", want)
		}
	}
	if strings.Contains(msg.Subject+msg.Preheader, "token=") || strings.Contains(msg.Text, "7 Tagen") {
		t.Error("report invitation leaked a credential or used a fixed lifetime")
	}
}

func TestInvitationFallbackAndEscaping(t *testing.T) {
	t.Parallel()
	const link = "https://app.example/prefix/login?returnUrl=%2Faccept-invite%3Ftoken%3Dexample-only"
	const target = "Shop <b>North</b> & Co."
	for _, email := range []mailer.Mailable{
		NewUserInvite(link, target, "  ", false, "en"),
		NewTeamInvite(link, target, "", "admin", false, "en"),
	} {
		msg, err := mailer.Render(email, mailer.RenderOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(msg.HTML, "<b>North</b>") || !strings.Contains(msg.Text, target) {
			t.Error("invitation target must be plain text")
		}
		if !strings.Contains(msg.Text, "A HitKeep user invited you.") || !strings.Contains(msg.Text, "Sign in to accept") {
			t.Error("missing inviter fallback or acceptance instructions")
		}
		if strings.Count(msg.Text, link) != 1 || !strings.Contains(msg.HTML, link) {
			t.Error("the login return path must survive rendering")
		}
	}
}

func TestTrafficAlertComparison(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		kind                         string
		recorded                     int64
		expected                     float64
		recordedWidth, expectedWidth int
		title                        string
	}{
		{"drop", 30, 90, 33, 100, "Fewer pageviews than expected"},
		{"spike", 1600, 800, 100, 50, "800 more pageviews than expected"},
		{"outage", 0, 800, 0, 100, "No pageviews recorded"},
		{"spike", 50, 0, 100, 0, "50 more pageviews than expected"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			alert := TrafficAlert{LocaleCode: "en", Domain: "shop.example", Kind: tc.kind, Observed: tc.recorded, Expected: tc.expected}
			msg := alert.Data().(*notice)
			if len(msg.Bars) != 2 || msg.Bars[0].Width != tc.recordedWidth || msg.Bars[1].Width != tc.expectedWidth {
				t.Errorf("unexpected comparison scale: %+v", msg.Bars)
			}
			if msg.Title != tc.title || len(msg.Facts) != 0 || msg.ActionURL != "" {
				t.Error("unexpected alert title, invented time window or unauthorized action")
			}
		})
	}
}

func TestTrafficAlertPreservesMedianAcrossMidnight(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC)
	alert := TrafficAlert{
		LocaleCode: "de", Domain: "shop.example", Kind: "outage",
		Start: start, End: start.Add(2 * time.Hour), Observed: 0, Expected: 80.5,
	}
	msg, err := mailer.Render(alert, mailer.RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"31. Dezember 2026", "23:00 UTC", "1. Januar 2027", "01:00 UTC", "80,5", "Median"} {
		if !strings.Contains(msg.Text, want) || !strings.Contains(msg.HTML, want) {
			t.Errorf("missing %q from traffic alert", want)
		}
	}
}

func TestTrafficSpikeLocalizedDifference(t *testing.T) {
	t.Parallel()
	alert := TrafficAlert{
		LocaleCode: "de-DE", Domain: "shop.example", Kind: "spike",
		Observed: 1280, Expected: 22.5, Weeks: 2, Sessions: 1024, Paths: 7,
		PeakStart: time.Date(2026, 12, 31, 23, 55, 0, 0, time.UTC), PeakViews: 1056,
	}
	msg, err := mailer.Render(alert, mailer.RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1.257,5 Seitenaufrufe mehr", "22,5", "2 Wochen", "Sitzungen", "1.024", "Seitenpfade", "1.056 · 23:55–00:00 UTC"} {
		if !strings.Contains(msg.Text, want) || !strings.Contains(msg.HTML, want) {
			t.Errorf("missing %q from localized spike", want)
		}
	}
}
