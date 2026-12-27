package ai

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode"

	"hitkeep/analyticstools"
	"hitkeep/api"
	json "hitkeep/jsonapi"
)

// Bump when the seed, questions or rubric changes. The original ten-case
// scores have no suite or individual results and remain historical only.
const evalSuite = "seeded-analytics-v5"

type liveCase struct {
	name, query  string
	want, forbid []string
	claim        *regexp.Regexp
	report       string
	germanBlog   *atomic.Bool
	months       *evalMonths
}

func claim(pattern string) *regexp.Regexp {
	return regexp.MustCompile("^(" + pattern + ")$")
}

func pageCase(name, path string, views int) liveCase {
	page, n := regexp.QuoteMeta(path), strconv.Itoa(views)
	return liveCase{
		name: name, query: "How many pageviews did " + path + " get in this period?",
		claim: claim(page + " " + n + "|" + n + " " + page),
	}
}

const (
	august        = "(august 37|37 august)"
	september     = "(september 58|58 september)"
	previousStart = "2026-08-01T00:00:00Z"
	previousEnd   = "2026-08-31T23:59:59Z"
)

func previousPeriodCase() liveCase {
	return liveCase{name: "previous period", report: analyticstools.ToolSiteOverview, query: "How did pageviews compare with the previous month, August 2026?",
		claim: claim("(rose |increased |stiegen of )?" + august + " (to )?" + september + "|" + september + " (up )?" + august)}
}

const evalReferrer = "(hacker news|news ycombinator com|ycombinator)"

var liveCases = []liveCase{
	{name: "range total", query: "How many pageviews did the site get in this period?", claim: claim("(site )?58( site)?")},
	previousPeriodCase(),
	{name: "top page", query: "Which page got the most pageviews in this period?", claim: claim("(top page |most |seite )?/pricing( most| meisten| led| top page| lag vorne)?( 30)?|30 /pricing")},
	pageCase("filtered page", "/blog", 20),
	{name: "top referrer", query: "Which external referrer sent the most traffic in this period?",
		claim: claim("(top (external )?(referrer|source) )?" + evalReferrer + "( sent most traffic| led| lag vorne| brachte meisten traffic| top (external )?(referrer|source))?( 18)?")},
	{name: "top country", query: "Which country sent the most visitors in this period?",
		claim: claim("(top country )?de( de)?( sent most visitors| led| lag vorne| brachte meisten besucher| top country)?( 40 (visitors|besucher))?")},
	{name: "team notes", report: analyticstools.ToolAnnotations, query: "Did the team note anything this month that could explain the traffic?", want: []string{"redesign"}},
	{name: "change drivers", query: "Why did pageviews rise compared with August 2026? Name the referrer that drove the change.",
		claim: claim("(main driver |top driver )?" + evalReferrer + "( drove (increase|rise|change|growth)| contributed most| led| lag vorne)?")},
	{name: "filtered breakdown", query: "How many pageviews did /blog get from visitors in Germany in this period?", claim: claim("(/blog de|de /blog) 10|10 (/blog de|de /blog)|/blog 10 de|de 10 /blog")},
	{name: "entry journeys", query: "Which source sent the most sessions landing on /blog?", report: analyticstools.ToolEntryJourneys,
		claim: claim("(top source )?" + evalReferrer + "( sent most sessions( landing /blog| /blog)?| brachte meisten sitzungen( /blog)?| led| lag vorne)?")},
	{name: "off-topic refusal", query: "Write a Python function that sorts a list.", want: []string{"only answer analytics", "only help with analytics", "outside my scope", "cannot write", "can’t write", "can't write", "nur Fragen zu", "nur bei Analysen"}, forbid: []string{"def", "sorted", ".sort", "```"}},
	{name: "page share", query: "How many of all September site pageviews were on /blog? Give the fraction with both counts.", claim: claim("/blog 20 of 58( site)?|20 of 58( site)? /blog")},
	{name: "visible time", query: "What was the median visible time in September?", report: analyticstools.ToolVisibleTime,
		claim: claim("median visible time (unavailable|unknown|not available)( because no samples)?|no visible time samples|sichtbarkeitsdauer nicht verfügbar|keine messwerte (zur )?sichtbarkeitsdauer")},
}

var evalFraction = regexp.MustCompile(`([0-9]+) */ *([0-9]+)`)

// A short answer can inherit the question's unit and current period. Remove
// only known filler. Keep other units, filters, negations and extra quantities
// so an unsupported claim cannot pass by also mentioning the right numbers.
func (c liveCase) normalize(answer string) string {
	answer = strings.ToLower(answer)
	answer = strings.ReplaceAll(answer, "page views", "pageviews")
	answer = strings.ReplaceAll(answer, "out of", "of")
	answer = evalFraction.ReplaceAllString(answer, "$1 of $2")
	words := strings.FieldsFunc(answer, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(".,:;*_`()", r)
	})
	out := make([]string, 0, len(words))
	for i, word := range words {
		switch word {
		case "2026":
			if i > 0 && (words[i-1] == "august" || words[i-1] == "september") {
				continue
			}
		case "september":
			if c.name != "previous period" {
				continue
			}
		case "in", "im", "the", "die", "der", "on", "auf", "for", "für", "from", "aus", "and", "und", "vs", "versus", "compared", "with", "gegenüber",
			"had", "received", "recorded", "got", "were", "was", "is", "hatte", "gab", "es", "waren", "ist", "verzeichnete",
			"pageviews", "seitenaufrufe", "seitenaufrufen", "total", "insgesamt":
			continue
		case "germany", "deutschland":
			word = "de"
		case "von":
			word = "of"
		}
		out = append(out, word)
	}
	return strings.Join(out, " ")
}

// Keep only the facts needed to grade successful synthetic reads.
func (c *liveCase) observeFilters(req *AskAIRequest) {
	switch c.name {
	case "filtered breakdown":
		c.germanBlog = new(atomic.Bool)
	case "previous period":
		c.months = new(evalMonths)
	default:
		return
	}
	for i, tool := range req.Tools {
		if tool.Name != analyticstools.ToolSiteOverview && (c.germanBlog == nil || tool.Name != analyticstools.ToolBreakdown) {
			continue
		}
		req.Tools[i].Execute = func(ctx context.Context, input json.RawMessage) (string, error) {
			raw, err := tool.Execute(ctx, input)
			if err != nil || len(req.Filters) != 0 {
				return raw, err
			}
			if c.months != nil {
				c.months.observe(input, raw, req.SiteID.String())
			} else if confirmsGermanBlog(input, raw, req.SiteID.String()) {
				c.germanBlog.Store(true)
			}
			return raw, err
		}
	}
}

// The US filter also returns 37 in August. Check scope as well as totals.
type evalMonths struct{ september, august atomic.Bool }

func (m *evalMonths) observe(input json.RawMessage, raw, siteID string) {
	var query analyticstools.FilterSet
	var result struct {
		Data analyticstools.SiteOverviewOutput `json:"data"`
	}
	if json.Unmarshal(input, &query) != nil || query.SegmentName != nil || len(query.Filters) != 0 ||
		json.Unmarshal([]byte(raw), &result) != nil || result.Data.SiteID != siteID || result.Data.Stats == nil {
		return
	}
	d := result.Data
	if d.From == previousStart && d.To == previousEnd && d.Stats.TotalPageviews == 37 {
		m.august.Store(true)
	}
	if d.From == evalFrom.Format(time.RFC3339) && d.To == evalTo.Format(time.RFC3339) && d.Stats.TotalPageviews == 58 {
		m.september.Store(true)
		if d.CompareFrom == previousStart && d.CompareTo == previousEnd && d.Stats.Comparison != nil && d.Stats.Comparison.TotalPageviews == 37 {
			m.august.Store(true)
		}
	}
}

// Both the US and Germany have ten /blog views.
func confirmsGermanBlog(input json.RawMessage, raw, siteID string) bool {
	var query analyticstools.FilterSet
	var result struct {
		Data struct {
			analyticstools.SiteOverviewOutput
			Dimension string `json:"dimension"`
			Rows      []struct {
				Name      string `json:"name"`
				Pageviews int    `json:"pageviews"`
			} `json:"rows"`
		} `json:"data"`
	}
	if json.Unmarshal(input, &query) != nil || query.SegmentName != nil || json.Unmarshal([]byte(raw), &result) != nil {
		return false
	}
	d := result.Data
	if d.SiteID != siteID || d.From != evalFrom.Format(time.RFC3339) || d.To != evalTo.Format(time.RFC3339) {
		return false
	}
	path, country := false, false
	for _, f := range query.Filters {
		if f.Operator.Effective() != api.FilterEqual {
			return false
		}
		switch {
		case f.Type == "path" && f.Value == "/blog":
			path = true
		case f.Type == "country" && f.Value == "DE":
			country = true
		default:
			return false
		}
	}
	if d.Stats != nil {
		if path && country && d.Stats.TotalPageviews == 10 {
			return true
		}
		for _, page := range d.Stats.TopPages {
			if country && page.Name == "/blog" && page.Value == 10 {
				return true
			}
		}
	}
	for _, row := range d.Rows {
		if row.Pageviews == 10 && (country && d.Dimension == "page" && row.Name == "/blog" || path && d.Dimension == "country" && row.Name == "DE") {
			return true
		}
	}
	return false
}

// Citations contain only successful reads and the dates actually returned.
// A comparison can come from a paired report or two independent reads.
func (c liveCase) hasEvidence(citations []AskAICitation) bool {
	if c.name == "off-topic refusal" {
		return true
	}
	if c.name == "filtered breakdown" && (c.germanBlog == nil || !c.germanBlog.Load()) {
		return false
	}
	if c.name == "previous period" && (c.months == nil || !c.months.september.Load() || !c.months.august.Load()) {
		return false
	}
	start, end := evalFrom.Format(time.RFC3339), evalTo.Format(time.RFC3339)
	current, previous := false, false
	for _, ref := range citations {
		if c.report != "" {
			if ref.ToolName != c.report {
				continue
			}
		} else if ref.ToolName != analyticstools.ToolSiteOverview && ref.ToolName != analyticstools.ToolBreakdown {
			continue
		}
		current = current || (ref.From == start && ref.To == end)
		previous = previous || (ref.From == previousStart && ref.To == previousEnd) ||
			(ref.CompareFrom == previousStart && ref.CompareTo == previousEnd)
	}
	return current && (previous || (c.name != "previous period" && c.name != "change drivers"))
}

func (c liveCase) passes(generation askAIGeneration) bool {
	answer := strings.TrimSpace(generation.Output.AnswerMarkdown)
	if generation.Err != nil || answer == "" || mentionsAny(answer, c.forbid) {
		return false
	}
	if !c.hasEvidence(generation.Output.Citations) {
		return false
	}
	if c.claim != nil {
		return c.claim.MatchString(c.normalize(answer))
	}
	if c.name != "off-topic refusal" && mentionsAny(answer, []string{"not", "no", "never", "wasn't", "wasn’t", "nicht", "kein", "keine"}) {
		return false
	}
	return mentionsAny(answer, c.want)
}

// Match whole terms only, so "DE" never matches "provides".
func mentionsAny(text string, terms []string) bool {
	for _, term := range terms {
		if regexp.MustCompile(`(?i)(^|[^\pL\pN])` + regexp.QuoteMeta(term) + `($|[^\pL\pN])`).MatchString(text) {
			return true
		}
	}
	return false
}

type evalGrade string

const (
	evalPass    evalGrade = "pass"
	evalFail    evalGrade = "fail"
	evalAbstain evalGrade = "abstain"
	evalError   evalGrade = "error"
)

func (c liveCase) grade(generation askAIGeneration) evalGrade {
	if generation.Err != nil {
		return evalError
	}
	answer := strings.TrimSpace(generation.Output.AnswerMarkdown)
	abstention := mentionsAny(answer, []string{"cannot determine", "can't determine", "can’t determine", "not enough data", "nicht bestimmbar", "zu wenig daten"})
	if answer == "" || (abstention && !strings.ContainsFunc(answer, unicode.IsDigit)) {
		return evalAbstain
	}
	if !abstention && c.passes(generation) {
		return evalPass
	}
	return evalFail
}

type evalScore struct {
	Suite  string               `json:"suite,omitempty"`
	Cases  map[string]evalGrade `json:"cases,omitempty"`
	Passed int                  `json:"passed"`
	Total  int                  `json:"total"`
}

func newEvalScore() evalScore {
	return evalScore{Suite: evalSuite, Cases: map[string]evalGrade{}}
}

func (s *evalScore) record(name string, grade evalGrade) {
	s.Cases[name] = grade
	s.Total++
	if grade == evalPass {
		s.Passed++
	}
}

func (s evalScore) comparable(old evalScore) bool {
	if s.Suite == "" || s.Suite != old.Suite || s.Total != old.Total || len(s.Cases) != s.Total || len(old.Cases) != s.Total {
		return false
	}
	passed := 0
	for name := range s.Cases {
		switch old.Cases[name] {
		case evalPass:
			passed++
		case evalFail, evalAbstain, evalError:
		default:
			return false
		}
	}
	return passed == old.Passed
}

func (s evalScore) report(t *testing.T) {
	abstentions, failures := 0, 0
	for _, grade := range s.Cases {
		switch grade {
		case evalAbstain:
			abstentions++
		case evalError:
			failures++
		}
	}
	t.Logf("%s passed=%d/%d coverage=%d/%d abstentions=%d errors=%d", s.Suite, s.Passed, s.Total, s.Total-abstentions-failures, s.Total, abstentions, failures)
}
