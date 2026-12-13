package mailables

import "time"

// A notice has one purpose. The event constructor chooses what the recipient
// needs to know, while both formats share the same facts and destination.
type notice struct {
	LocaleCode, SubjectLine, Preview string
	Context, Title, Body             string
	Facts                            []noticeFact
	Bars                             []noticeBar
	ActionLabel, ActionURL           string
	Private                          bool
	Closing, Reason                  string
}

type noticeFact struct {
	Label, Value string
}

type noticeBar struct {
	Label, Value string
	Width        int
}

func (n *notice) Subject() string  { return n.SubjectLine }
func (n *notice) Template() string { return "notice.mjml" }
func (n *notice) Data() any        { return n }
func (n *notice) Locale() string   { return n.LocaleCode }

func formatMailTime(locale string, at time.Time) string {
	utc := at.UTC()
	return FormatSingleDayLabel(locale, utc) + " · " + utc.Format("15:04 UTC")
}
