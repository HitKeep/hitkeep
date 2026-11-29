package mailables

import "hitkeep/mailer"

type TrafficAlert struct {
	LocaleCode, Domain, Kind string
	Observed                 int64
	Expected                 float64
}

func (m TrafficAlert) Subject() string {
	return mailer.Translate(m.LocaleCode, "traffic."+m.Kind) + " · " + m.Domain
}
func (m TrafficAlert) Template() string { return "traffic_alert.mjml" }
func (m TrafficAlert) Data() any        { return m }
func (m TrafficAlert) Locale() string   { return m.LocaleCode }
