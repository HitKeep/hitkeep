package mailer

import (
	"errors"
	"fmt"
	"html"

	"hitkeep/config"
	"strings"
	"testing"
	"time"
)

// mockDriver captures every message passed to Send.
type mockDriver struct {
	to        []string
	subject   string
	htmlBody  string
	textBody  string
	messageID string
	headers   map[string]string
	inline    []InlineImage
	sendErr   error
}

func (d *mockDriver) Send(message Message) error {
	d.to, d.subject, d.htmlBody, d.textBody = message.To, message.Subject, message.HTML, message.Text
	d.messageID, d.headers, d.inline = message.MessageID, message.Headers, message.Inline
	return d.sendErr
}

func (d *mockDriver) Close() error { return nil }

// stubMailable is a minimal Mailable for tests.
type stubMailable struct {
	subject  string
	template string
	data     any
	locale   string
}

func (m *stubMailable) Subject() string  { return m.subject }
func (m *stubMailable) Template() string { return m.template }
func (m *stubMailable) Data() any        { return m.data }
func (m *stubMailable) Locale() string   { return m.locale }

func newPasswordResetMailable(link string) *stubMailable {
	return &stubMailable{
		subject:  "Reset your HitKeep Password",
		template: "notice.mjml",
		data: map[string]any{
			"Preview": "Keep the link private", "Context": "Account security", "Title": "Reset password",
			"Body": "Choose a new password.", "Facts": nil, "Bars": nil, "ActionLabel": "Reset password",
			"ActionURL": link, "Private": true, "Closing": "Ignore if unexpected.", "Reason": "A reset was requested.",
		},
	}
}

func TestSendNilMailerReturnsDisabledError(t *testing.T) {
	var m *Mailer
	err := m.Send("a@b.com", newPasswordResetMailable("https://x"))
	if !errors.Is(err, ErrMailerDisabled) {
		t.Fatalf("expected ErrMailerDisabled, got %v", err)
	}
}

func TestSendNilDriverReturnsDisabledError(t *testing.T) {
	m := &Mailer{driver: nil}
	err := m.Send("a@b.com", newPasswordResetMailable("https://x"))
	if !errors.Is(err, ErrMailerDisabled) {
		t.Fatalf("expected ErrMailerDisabled, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// Driver receives correct recipient and subject
// ---------------------------------------------------------------------------

func TestSendPassesRecipientAndSubject(t *testing.T) {
	drv := &mockDriver{}
	m := &Mailer{driver: drv}

	err := m.Send("user@example.com", newPasswordResetMailable("https://example.com/reset"))
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}

	if len(drv.to) != 1 || drv.to[0] != "user@example.com" {
		t.Fatalf("expected to=[user@example.com], got %v", drv.to)
	}
	if drv.subject != "Reset your HitKeep Password" {
		t.Fatalf("expected subject %q, got %q", "Reset your HitKeep Password", drv.subject)
	}
}

// ---------------------------------------------------------------------------
// Driver error propagation
// ---------------------------------------------------------------------------

func TestSendReturnsDriverError(t *testing.T) {
	drv := &mockDriver{sendErr: errors.New("connection refused")}
	m := &Mailer{driver: drv}

	err := m.Send("user@example.com", newPasswordResetMailable("https://x"))
	if err == nil || !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("expected driver error to propagate, got %v", err)
	}
	details := DescribeError(err)
	if details.Stage != string(SendStageTransport) || details.Kind != "transport" {
		t.Fatalf("driver error details = %+v", details)
	}
}

// ---------------------------------------------------------------------------
// Missing template
// ---------------------------------------------------------------------------

func TestSendMissingTemplateReturnsError(t *testing.T) {
	drv := &mockDriver{}
	m := &Mailer{driver: drv}

	err := m.Send("user@example.com", &stubMailable{
		subject:  "Test",
		template: "nonexistent.mjml",
		data:     struct{}{},
	})
	if err == nil {
		t.Fatalf("expected error for missing template")
	}
}

// ---------------------------------------------------------------------------
// HTML rendering – password reset
// ---------------------------------------------------------------------------

func TestSendHTMLPasswordReset(t *testing.T) {
	drv := &mockDriver{}
	m := &Mailer{driver: drv}

	link := "https://example.com/reset/token123"
	err := m.Send("user@example.com", newPasswordResetMailable(link))
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}

	if !strings.Contains(drv.htmlBody, "<!doctype html>") {
		t.Fatalf("expected HTML doctype in output")
	}
	if !strings.Contains(drv.htmlBody, link) {
		t.Fatalf("expected HTML to contain reset link")
	}
	if !strings.Contains(drv.htmlBody, "HitKeep") {
		t.Fatalf("expected HTML to contain branding")
	}
}

func TestMonthNameUsesUTF8LocaleData(t *testing.T) {
	if got := MonthName("de", time.March, false); got != "März" {
		t.Fatalf("expected German March to be März, got %q", got)
	}
	if got := MonthName("fr", time.August, false); got != "août" {
		t.Fatalf("expected French August to be août, got %q", got)
	}
	if got := MonthName("nl", time.March, false); got != "maart" {
		t.Fatalf("expected Dutch March to be maart, got %q", got)
	}
}

func TestSupportedLocalesAreStable(t *testing.T) {
	want := []string{"de", "en", "es", "fr", "it", "nl", "pt"}
	got := SupportedLocales()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("expected supported locales %v, got %v", want, got)
	}
}

func TestSendWithOptionsPreservesStableMessageIDAndUnsubscribeHeaders(t *testing.T) {
	driver := &mockDriver{}
	m := NewWithDriver(driver, nil)
	messageID := "<report.run.recipient@hitkeep>"
	headers := map[string]string{
		"List-Unsubscribe":      "<https://example.com/api/reports/unsubscribe/token>",
		"List-Unsubscribe-Post": "List-Unsubscribe=One-Click",
	}
	if err := m.SendWithOptions("user@example.com", newPasswordResetMailable("https://example.com/reset"), SendOptions{
		MessageID: messageID,
		Headers:   headers,
	}); err != nil {
		t.Fatalf("SendWithOptions() error = %v", err)
	}
	if driver.messageID != messageID {
		t.Fatalf("message ID = %q, want %q", driver.messageID, messageID)
	}
	for key, value := range headers {
		if driver.headers[key] != value {
			t.Fatalf("header %s = %q, want %q", key, driver.headers[key], value)
		}
	}
}

func TestSignedActionAndUntrustedText(t *testing.T) {
	const link = "https://example.com/login?sig=A%2FB%2B%3D&next=%2Fteam&lang=pt-BR"
	const value = `Research & Development <img src="https://remote.invalid/tracker"> "example"`
	m := newPasswordResetMailable(link)
	m.subject = value
	data := m.data.(map[string]any)
	data["Body"], data["Preview"] = value, value
	r, err := Render(m, RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	decoded := html.UnescapeString(r.HTML)
	if strings.Contains(r.HTML, `src="https://remote.invalid`) || !strings.Contains(decoded, "<title>"+value+"</title>") || !strings.Contains(r.Text, value) || r.Preheader != value {
		t.Fatal("recipient text was lost, escaped twice or interpreted as markup")
	}
	if strings.Count(decoded, `href="`+link+`"`) < 2 || !strings.Contains(decoded, ">"+link+"</a>") || strings.Count(r.Text, link) != 1 {
		t.Fatal("signed URL changed between button, copy fallback and plain text")
	}
	if len(r.Inline) != 2 || strings.Contains(r.PreviewHTML(), "cid:hitkeep") || !strings.Contains(r.PreviewHTML(), "data:image/png;base64,") {
		t.Fatal("expected two embedded brand images with offline preview support")
	}
}

func TestRejectUnsafeMailBeforeTransport(t *testing.T) {
	for _, link := range []string{"javascript:alert(1)", "//example.com", "https://user:secret@example.com", "/local", "https:///path"} {
		drv := &mockDriver{}
		err := NewWithDriver(drv, nil).Send("test@example.org", newPasswordResetMailable(link))
		if err == nil || strings.Contains(err.Error(), "secret") || len(drv.to) != 0 {
			t.Fatalf("invalid action reached delivery or leaked into diagnostics: %v", err)
		}
	}
	m := newPasswordResetMailable("https://example.com")
	m.subject = "Subject\r\nX-Injected: value"
	if _, err := Render(m, RenderOptions{}); err == nil {
		t.Fatal("accepted multiline subject")
	}
	for _, name := range []string{"../notice.mjml", "layout.mjml", "*.mjml", "notice.txt"} {
		if _, err := templatesFor(name, "en"); err == nil {
			t.Errorf("accepted template %q", name)
		}
	}
}

func TestCompilerBoundsAndDiagnostics(t *testing.T) {
	for _, source := range []string{
		"<mjml><mj-body><mj-unknown>private-value</mj-unknown></mj-body></mjml>",
		"<mjml><mj-body><mj-section><mj-column><mj-text>private-value" + strings.Repeat("x", MaxHTMLBytes) + "</mj-text></mj-column></mj-section></mj-body></mjml>",
	} {
		if _, err := compileMJML(source); err == nil || strings.Contains(err.Error(), "private-value") {
			t.Fatalf("expected redacted render failure, got %v", err)
		}
	}
	m := newPasswordResetMailable("https://example.com")
	m.data.(map[string]any)["Body"] = strings.Repeat("x", maxTemplateBytes+1)
	if _, err := Render(m, RenderOptions{}); err == nil || DescribeError(err).Stage != string(SendStageHTMLTemplateExecute) {
		t.Fatalf("unexpected large message result %v", err)
	}
}

func TestOperatorFooter(t *testing.T) {
	m := newPasswordResetMailable("http://localhost/reset")
	for _, tt := range []struct {
		cfg          config.Config
		want, absent string
	}{
		{config.Config{MailFromName: "Studio", MailPrivacyURL: "https://studio.example/privacy"}, "https://studio.example/privacy", "hitkeep.com"},
		{config.Config{CloudHosted: true}, "https://hitkeep.com/legal/imprint/", "sponsors"},
		{config.Config{CloudHosted: true, CloudSupportURL: "https://help.example/support"}, "https://help.example/support", "hitkeep.com/support"},
		{config.Config{CloudHosted: true, MailContactURL: "https://operator.example/contact"}, "https://operator.example/contact", "hitkeep.com/support"},
	} {
		r, err := Render(m, RenderOptions{Config: &tt.cfg})
		if err != nil {
			t.Fatal(err)
		}
		for _, body := range []string{r.Text, r.HTML} {
			if !strings.Contains(body, tt.want) || strings.Contains(body, tt.absent) {
				t.Errorf("footer should contain %q and omit %q", tt.want, tt.absent)
			}
		}
	}
	for _, bad := range []string{"http://host.example", "https://user:secret@example.org", "/contact", "mailto:ops@example.org"} {
		cfg := &config.Config{MailContactURL: bad}
		if _, err := Render(m, RenderOptions{Config: cfg}); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("invalid configuration: %v", err)
		}
	}
}

func TestCachedTemplatesIsolateRecipients(t *testing.T) {
	for i := range 24 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			link := fmt.Sprintf("https://example.org/reset?token=recipient-%03d", i)
			m := newPasswordResetMailable(link)
			m.locale = SupportedLocales()[i%len(SupportedLocales())]
			r, err := Render(m, RenderOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if r.Locale != m.locale || !strings.Contains(r.HTML, link) || strings.Count(r.Text, link) != 1 || strings.Count(r.Text, "recipient-") != 1 || !strings.Contains(r.HTML, Translate(m.locale, "common.copy_private_link")) {
				t.Fatal("cached render mixed recipient data or locale")
			}
		})
	}
}
