package ai

import (
	"cmp"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	goaisdk "github.com/zendev-sh/goai"

	json "hitkeep/jsonapi"
)

// Reads live only for the current generation. Neither provider call IDs nor
// result rows belong in the audit log.
type askAIRead struct {
	citation     AskAICitation
	pendingID    string
	queryHash    string
	done, failed bool
	tables       []askAIData
}

type askAIData struct {
	path string
	rows []map[string]json.RawMessage
}

func (r *askAIRun) startRead(name, providerID string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 1
	for _, read := range r.reads {
		if read.citation.ToolName == name {
			n++
		}
	}
	id := name
	if n > 1 {
		id += ":" + strconv.Itoa(n)
	}
	r.reads = append(r.reads, askAIRead{
		citation:  AskAICitation{Label: cmp.Or(r.req.ToolTitles[name], name), ToolName: name, ToolCallID: id},
		pendingID: providerID,
	})
	return id
}

// Called with the generation lock held. An error wins even when a tool
// returned partial output. Scope comes from the executed query, never the prompt.
func (r *askAIRun) finishRead(info goaisdk.ToolCallInfo) (string, bool) {
	for i := range r.reads {
		read := &r.reads[i]
		if read.done || read.pendingID != info.ToolCallID || read.citation.ToolName != info.ToolName {
			continue
		}
		read.done, read.pendingID = true, ""
		// The same row can occur in multiple filtered reads over identical dates.
		query := info.Input.Clone()
		if err := query.Canonicalize(); err != nil {
			read.queryHash = read.citation.ToolCallID
		} else {
			read.queryHash = HashString(string(query))
		}
		read.failed = info.Error != nil || !read.accept(info.Output, r.req.SiteID.String())
		if read.failed {
			// Only the explicitly requested dates can label a failed attempt.
			var requested askAIReadScope
			if json.Unmarshal(info.Input, &requested) == nil {
				read.setDates(requested)
			}
		}
		return read.citation.ToolCallID, read.failed
	}
	return "", true
}

func readRange(from, to string) (string, string) {
	for _, layout := range []string{time.RFC3339, time.DateOnly} {
		start, err := time.Parse(layout, from)
		end, lastErr := time.Parse(layout, to)
		if err == nil && lastErr == nil && !end.Before(start) {
			return from, to
		}
	}
	return "", ""
}

type askAIReadScope struct {
	Site        string `json:"site_id"`
	From        string `json:"from"`
	To          string `json:"to"`
	CompareFrom string `json:"compare_from"`
	CompareTo   string `json:"compare_to"`
}

func (read *askAIRead) setDates(scope askAIReadScope) {
	read.citation.From, read.citation.To = readRange(scope.From, scope.To)
	read.citation.CompareFrom, read.citation.CompareTo = readRange(scope.CompareFrom, scope.CompareTo)
}

func (read *askAIRead) accept(output, site string) bool {
	var result struct {
		ID   string          `json:"evidence_id"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal([]byte(output), &result) != nil || result.ID != read.citation.ToolName || len(result.Data) == 0 || string(result.Data) == "null" {
		return false
	}
	var scope askAIReadScope
	if json.Unmarshal(result.Data, &scope) != nil || (scope.Site != "" && scope.Site != site) {
		return false
	}
	read.setDates(scope)
	// Only aggregate result sets have chartable rows. Never index notes,
	// arbitrary documents or administrative configuration.
	if scope.Site == "" || read.citation.From == "" {
		return true
	}
	var data map[string]json.RawMessage
	if json.Unmarshal(result.Data, &data) != nil {
		return false
	}
	add := func(path string, raw json.RawMessage) {
		if raw.Kind() != '[' {
			return
		}
		var rows []map[string]json.RawMessage
		if json.Unmarshal(raw, &rows) == nil && len(rows) > 0 {
			read.tables = append(read.tables, askAIData{path, rows})
		}
	}
	var stats map[string]json.RawMessage
	if json.Unmarshal(data["stats"], &stats) == nil {
		for key, raw := range stats {
			if strings.HasPrefix(key, "top_") || key == "chart_data" || key == "goals" || key == "steps" {
				add("stats."+key, raw)
			}
		}
	}
	for _, key := range []string{"rows", "series", "timeseries", "summary", "breakdown", "products", "sources", "pages", "queries", "countries", "devices", "channels", "campaigns", "steps"} {
		add(key, data[key])
	}
	return true
}

// A chart must be a projection of ONE result set, including its labels.
// One matching point cannot be duplicated to manufacture a second observation.
func (r *askAIRun) chartSource(in askAIChartInput, chart AskAIChart) (string, error) {
	measures := make(map[string]bool, len(chart.Series))
	for _, item := range chart.Series {
		measures[item.Key] = true
	}
	var source AskAICitation
	var dataset, queryHash string
	var matched []map[string]json.RawMessage
	for _, read := range r.reads {
		c := read.citation
		if !read.done || read.failed || (in.SourceFrom != "" && in.SourceFrom != c.From) {
			continue
		}
		for _, data := range read.tables {
			if in.Dataset != "" && data.path != in.Dataset {
				continue
			}
			rows := data.matchRows(in, measures)
			if rows == nil {
				continue
			}
			if source.ToolCallID == "" {
				source, dataset, matched, queryHash = c, data.path, rows, read.queryHash
				continue
			}
			if read.queryHash != queryHash || source.From != c.From || source.To != c.To || source.CompareFrom != c.CompareFrom || source.CompareTo != c.CompareTo || source.ToolName != c.ToolName || dataset != data.path {
				return "", fmt.Errorf("%w: multiple reports match; supply source_from, dataset or distinguishing rows", ErrInvalidOutput)
			}
		}
	}
	if source.ToolCallID == "" {
		return "", fmt.Errorf("%w: use exact fields and values from one successful analytics row set", ErrInvalidOutput)
	}
	// Tables have no x-axis. Keep text such as a campaign named "2026"
	// literal even when the input also parses as a number.
	for i, row := range matched {
		for j, key := range in.Columns {
			if key != "pageviews_per_visitor" && row[chartField(dataset, key)].Kind() == '"' {
				chart.Rows[i][key] = in.Rows[i][j]
			}
		}
	}
	return source.ToolCallID, nil
}

func (data askAIData) matchRows(in askAIChartInput, measures map[string]bool) []map[string]json.RawMessage {
	if len(data.rows) < len(in.Rows) {
		return nil
	}
	matched := make([]map[string]json.RawMessage, 0, len(in.Rows))
	used := make([]bool, len(data.rows))
rows:
	for _, values := range in.Rows {
	candidates:
		for i, row := range data.rows {
			if used[i] {
				continue
			}
			for j, key := range in.Columns {
				value, ok := chartValue(data.path, row, key, measures[key])
				if !ok || value != values[j] {
					continue candidates
				}
			}
			used[i] = true
			matched = append(matched, row)
			continue rows
		}
		return nil
	}
	return matched
}

func chartField(path, key string) string {
	if path == "stats.top_pages" {
		switch key {
		case "path":
			key = "name"
		case "pageviews":
			key = "value"
		}
	}
	return key
}

func chartValue(path string, row map[string]json.RawMessage, key string, measure bool) (string, bool) {
	if key == "pageviews_per_visitor" {
		views, err := strconv.ParseUint(string(row["pageviews"]), 10, 53)
		visitors, other := strconv.ParseUint(string(row["visitors"]), 10, 53)
		if err != nil || other != nil || visitors == 0 {
			return "", false
		}
		return strconv.FormatFloat(float64(views)/float64(visitors), 'f', 2, 64), true
	}
	raw := row[chartField(path, key)]
	// Numeric-looking labels are still categories. Only source numbers
	// and the checked ratio above can supply a series.
	if !measure && raw.Kind() == '"' {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s, true
		}
	}
	if raw.Kind() == '0' {
		return string(raw), true
	}
	return "", false
}

var (
	askAISourceMarker = regexp.MustCompile(`(?i)[*_~]*\[source:[^\]\n]+\][*_~]*`)
	askAIBlockPrefix  = regexp.MustCompile(`^(?:> ?|(?:#{1,6}|[-+*]|[0-9]{1,9}[.)])(?:[ \t]+|$))+`)
	askAIDivider      = regexp.MustCompile(`^(?:-{3,}|\*{3,}|_{3,})$`)
)

// The drawer removes successful source markers, even in lists, headings
// and quotes. Check for empty content without rewriting the answer.
func askAIEmptyMarkdown(answer string, citations []AskAICitation) bool {
	known := make(map[string]bool, len(citations))
	for _, citation := range citations {
		known[citation.ToolCallID] = true
	}
	for line := range strings.SplitSeq(answer, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t") {
			return false // Indented code retains markers.
		}
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") && strings.HasSuffix(strings.TrimRight(line, "#"), " ") {
			line = strings.TrimRight(line, "#")
		}
		line = askAIBlockPrefix.ReplaceAllString(line, "")
		if askAIDivider.MatchString(line) {
			continue
		}
		line = askAISourceMarker.ReplaceAllStringFunc(line, func(token string) string {
			marker := strings.Trim(token, "*_~")
			left, right, _ := strings.Cut(token, marker)
			_, id, _ := strings.Cut(marker[:len(marker)-1], ":")
			if left == right && known[strings.TrimSpace(id)] {
				return ""
			}
			return token
		})
		if strings.TrimSpace(line) != "" {
			return false
		}
	}
	return true
}
