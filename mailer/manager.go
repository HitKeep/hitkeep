package mailer

import (
	"bytes"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	htmltpl "html/template"
	"io/fs"
	"net/url"
	"path"
	"strings"
	"sync"
	texttpl "text/template"

	"github.com/Notifuse/safe-mjml/mjml"

	"hitkeep/config"
	"hitkeep/mailer/drivers"
)

//go:embed templates/*.mjml templates/*.txt
var templateFS embed.FS

//go:embed assets/brand-icon-light.png
var brandIconLight []byte

//go:embed assets/brand-icon-dark.png
var brandIconDark []byte

// brandImages are embedded in every email so the header icon never loads
// from a remote server (no open tracking, works offline).
var brandImages = []InlineImage{
	{CID: "hitkeep-icon-light", ContentType: "image/png", Data: brandIconLight},
	{CID: "hitkeep-icon-dark", ContentType: "image/png", Data: brandIconDark},
}

// Mailer acts as the Manager.
type Mailer struct {
	driver Driver
	conf   *config.Config
}

var ErrMailerDisabled = errors.New("mailer not configured")

func templateFuncsForLocale(locale string) htmltpl.FuncMap {
	return htmltpl.FuncMap{
		"action": mailAction,
		"t":      func(key string) string { return Translate(locale, key) },
	}
}

type templateContext struct {
	Meta struct {
		Subject   string
		Preheader string
		Footer    footer
		Locale    string
	}
	Data any
}

// New creates the mailer and resolves the driver based on config.
func New(conf *config.Config) (*Mailer, error) {
	if _, err := operatorFooter(conf); err != nil {
		return nil, err
	}
	var driver Driver
	var err error

	switch conf.MailDriver {
	case "smtp":
		driver, err = drivers.NewSMTPDriver(conf)
	default:
		err = fmt.Errorf("mail driver '%s' is not implemented. Available drivers: smtp", conf.MailDriver)
	}

	if err != nil {
		return nil, err
	}

	return &Mailer{
		driver: driver,
		conf:   conf,
	}, nil
}

// NewWithDriver creates a Mailer with the specified driver. This is primarily
// useful for testing where a no-op or mock driver is desired.
func NewWithDriver(driver Driver, conf *config.Config) *Mailer {
	return &Mailer{driver: driver, conf: conf}
}

// Send processes a Mailable (renders MJML) and dispatches via the driver.
// Usage: mailer.Send(user.Email, mailables.NewWelcomeEmail(user))
func (m *Mailer) Send(to string, email Mailable) error {
	return m.SendWithOptions(to, email, SendOptions{})
}

// SendWithOptions renders and sends a mailable with a stable message ID and
// optional RFC headers. Drivers without header support retain legacy behavior.
func (m *Mailer) SendWithOptions(to string, email Mailable, options SendOptions) error {
	if m == nil || m.driver == nil {
		return ErrMailerDisabled
	}

	rendered, err := Render(email, RenderOptions{Config: m.conf})
	if err != nil {
		return err
	}

	return wrapSendError(SendStageTransport, m.driver.Send(Message{
		To:        []string{to},
		Subject:   rendered.Subject,
		HTML:      rendered.HTML,
		Text:      rendered.Text,
		MessageID: options.MessageID,
		Headers:   options.Headers,
		Inline:    rendered.Inline,
	}))
}

// RenderOptions selects the deployment identity for previews and delivery.
type RenderOptions struct {
	// Config supplies the deployment identity used for previews and delivery.
	Config *config.Config
}

// Rendered is a fully rendered email, ready for a transport.
type Rendered struct {
	Subject string
	// Preheader is the inbox preview text shown after the subject.
	Preheader string
	Locale    string
	// HTML references inline images as cid:<CID>; see PreviewHTML.
	HTML string
	Text string
	// Inline are the images the HTML embeds, sent as related MIME parts.
	Inline []InlineImage
}

// PreviewHTML inlines embedded images as data URIs so the HTML renders on its
// own in browsers and previews, where cid: references cannot resolve.
func (r Rendered) PreviewHTML() string {
	html := r.HTML
	for _, image := range r.Inline {
		html = strings.ReplaceAll(html, "cid:"+image.CID, "data:"+image.ContentType+";base64,"+base64.StdEncoding.EncodeToString(image.Data))
	}
	return html
}

type actionBlock struct {
	Label, URL string
	Private    bool
}

// URLs come from the issuing flow. Never rewrite a signed query or route
// it through an email analytics redirect. Self-hosted instances may use HTTP.
func mailAction(label, destination string, private ...bool) (*actionBlock, error) {
	if destination == "" {
		return nil, nil
	}
	u, err := url.Parse(destination)
	if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || strings.TrimSpace(label) == "" {
		return nil, errors.New("invalid email action")
	}
	return &actionBlock{Label: label, URL: destination, Private: len(private) > 0 && private[0]}, nil
}

type footer struct {
	Name, Contact, Privacy, Imprint string
}

func publicFooterURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil
}

func operatorFooter(c *config.Config) (footer, error) {
	f := footer{Name: "HitKeep"}
	if c == nil {
		return f, nil
	}
	if c.CloudHosted {
		f = footer{Name: "HitKeep Cloud", Contact: "https://hitkeep.com/support/help/", Privacy: "https://hitkeep.com/legal/privacy-policy/", Imprint: "https://hitkeep.com/legal/imprint/"}
		if publicFooterURL(c.CloudSupportURL) {
			f.Contact = c.CloudSupportURL
		}
	} else if strings.TrimSpace(c.MailFromName) != "" {
		f.Name = strings.TrimSpace(c.MailFromName)
	}
	for dest, raw := range map[*string]string{&f.Contact: c.MailContactURL, &f.Privacy: c.MailPrivacyURL, &f.Imprint: c.MailImprintURL} {
		if raw == "" {
			continue
		}
		if !publicFooterURL(raw) {
			return footer{}, errors.New("email footer links must be public HTTPS URLs without credentials")
		}
		*dest = raw
	}
	return f, nil
}

type templatePair struct {
	html *htmltpl.Template
	text *texttpl.Template
}

// Only successfully parsed, embedded template pairs are retained. The key
// space is bounded by embedded filenames and normalized catalog locales.
// Compiled MJML contains recipient data and must never enter a shared cache.
var parsedTemplates sync.Map

func templatesFor(name, locale string) (*templatePair, error) {
	key := [2]string{name, locale}
	if pair, ok := parsedTemplates.Load(key); ok {
		return pair.(*templatePair), nil
	}
	if path.Base(name) != name || !strings.HasSuffix(name, ".mjml") || name == "layout.mjml" || strings.ContainsAny(name, "*?[]\\") {
		return nil, wrapSendError(SendStageHTMLTemplateParse, errors.New("invalid mail template name"))
	}
	h, err := htmltpl.New("layout.mjml").Option("missingkey=error").Funcs(templateFuncsForLocale(locale)).ParseFS(templateFS, "templates/layout.mjml", "templates/"+name)
	if err != nil {
		return nil, wrapSendError(SendStageHTMLTemplateParse, err)
	}
	t, err := texttpl.New("layout.txt").Option("missingkey=error").Funcs(templateFuncsForLocale(locale)).ParseFS(templateFS, "templates/layout.txt", "templates/"+strings.TrimSuffix(name, ".mjml")+".txt")
	if err != nil {
		return nil, wrapSendError(SendStageTextTemplateParse, err)
	}
	pair, _ := parsedTemplates.LoadOrStore(key, &templatePair{html: h, text: t})
	return pair.(*templatePair), nil
}

// Limit expansion before the synchronous compiler sees the message. Using a
// writer also bounds plain-text rendering of unusually large reports.
type renderBuffer struct{ buf bytes.Buffer }

func (b *renderBuffer) Write(p []byte) (int, error) {
	if len(p) > maxTemplateBytes-b.buf.Len() {
		return 0, errors.New("email template exceeds size limit")
	}
	return b.buf.Write(p)
}

// Keep the message and its delivery controls below the Gmail clipping threshold.
const MaxHTMLBytes = 102 * 1024

const maxTemplateBytes = 512 * 1024

func compileMJML(source string) (string, error) {
	result, err := mjml.Compile(source, mjml.WithLimits(mjml.Limits{OutputSize: MaxHTMLBytes}), mjml.WithKeepComments(false))
	if err != nil {
		if errors.Is(err, mjml.ErrLimitExceeded) {
			return "", mjml.ErrLimitExceeded
		}
		return "", errors.New("could not compile email template")
	}
	if len(result.Warnings) != 0 {
		// Diagnostics can quote input. Only expose the position, not the value.
		return "", fmt.Errorf("MJML validation failed at line %d (%d warnings)", result.Warnings[0].Line, len(result.Warnings))
	}
	return result.HTML, nil
}

// Render executes a mailable's MJML and plain-text templates without sending.
func Render(email Mailable, opts RenderOptions) (Rendered, error) {
	locale := defaultMailLocale
	if localized, ok := email.(LocalizedMailable); ok {
		locale = NormalizeLocale(localized.Locale())
	}
	pair, err := templatesFor(email.Template(), locale)
	if err != nil {
		return Rendered{}, err
	}
	ctx := templateContext{Data: email.Data()}
	ctx.Meta.Subject = email.Subject()
	if strings.ContainsAny(ctx.Meta.Subject, "\r\n") {
		return Rendered{}, wrapSendError(SendStageHTMLTemplateExecute, errors.New("invalid email subject"))
	}
	ctx.Meta.Locale = locale
	ctx.Meta.Footer, err = operatorFooter(opts.Config)
	if err != nil {
		return Rendered{}, wrapSendError(SendStageConfiguration, err)
	}
	var header, source, plain renderBuffer
	if err := pair.html.ExecuteTemplate(&header, "preheader", ctx.Data); err != nil {
		return Rendered{}, wrapSendError(SendStageHTMLTemplateExecute, err)
	}
	ctx.Meta.Preheader = strings.Join(strings.Fields(html.UnescapeString(header.buf.String())), " ")
	if err := pair.html.Execute(&source, ctx); err != nil {
		return Rendered{}, wrapSendError(SendStageHTMLTemplateExecute, err)
	}
	content, err := compileMJML(source.buf.String())
	if err != nil {
		return Rendered{}, wrapSendError(SendStageMJMLRender, err)
	}
	if err := pair.text.Execute(&plain, ctx); err != nil {
		return Rendered{}, wrapSendError(SendStageTextTemplateExecute, err)
	}
	return Rendered{Subject: ctx.Meta.Subject, Preheader: ctx.Meta.Preheader, Locale: locale, HTML: content, Text: strings.TrimRight(plain.buf.String(), "\r\n") + "\n", Inline: brandImages}, nil
}

// TemplateNames lists the embedded mailable templates, excluding the layout.
func TemplateNames() []string {
	matches, _ := fs.Glob(templateFS, "templates/*.mjml")
	names := make([]string, 0, len(matches))
	for _, match := range matches {
		if name := path.Base(match); name != "layout.mjml" {
			names = append(names, name)
		}
	}
	return names
}
