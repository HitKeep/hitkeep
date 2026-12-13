package aianalytics

import (
	"strings"
	"sync"
)

type BotIdentity struct {
	Name     string
	Family   string
	Category string
}

type botMatcher struct {
	token    string
	identity BotIdentity
}

// botMatchers derives the matcher table from the embedded master list.
// Longest token first makes overlapping tokens ("chatgpt-user" vs "gptbot",
// "ai2bot-dolma" vs "ai2bot") deterministic; the generated DuckDB macros use
// the same order so Go and SQL always agree.
var botMatchers = sync.OnceValue(func() []botMatcher {
	ordered := matchOrderedAgents(MustEmbeddedAIAgentData())
	matchers := make([]botMatcher, 0, len(ordered))
	for _, agent := range ordered {
		matchers = append(matchers, botMatcher{
			token: agent.Token,
			identity: BotIdentity{
				Name:     agent.Name,
				Family:   agent.Family,
				Category: agent.Category,
			},
		})
	}
	return matchers
})

func ClassifyBot(userAgent string) *BotIdentity {
	normalized := strings.ToLower(strings.TrimSpace(userAgent))
	if normalized == "" {
		return nil
	}

	for _, matcher := range botMatchers() {
		if strings.Contains(normalized, matcher.token) {
			identity := matcher.identity
			return &identity
		}
	}

	return nil
}

func hasCrawlerMarker(s string) bool {
	return strings.Contains(s, "bot") || strings.Contains(s, "crawl") || strings.Contains(s, "spider")
}

// Ingest exclusions need stronger evidence than the substring matches used for
// analytics. Keep only explicitly named bot products from autonomous categories.
// In particular, a browser or assistant appearing in the catalog is not enough.
var crawlerProducts = sync.OnceValue(func() map[string]string {
	products := make(map[string]string)
	for _, m := range botMatchers() {
		if m.identity.Category != CategorySearchIndexer && m.identity.Category != CategoryTrainingCrawler {
			continue
		}
		if hasCrawlerMarker(m.token) {
			products[m.token] = m.identity.Name
		}
	}
	return products
})

// IsDeclaredCrawler matches a whole crawler product, optionally followed by a version.
// A product mentioned only inside another name or a URL must not discard a visit.
func IsDeclaredCrawler(userAgent string) bool {
	return DeclaredCrawlerProduct(userAgent) != ""
}

// DeclaredCrawlerProduct returns only a catalog name. Never retain an arbitrary
// field from the request, which could include identifiers or a unique version.
func DeclaredCrawlerProduct(userAgent string) string {
	normalized := strings.ToLower(userAgent)
	if !hasCrawlerMarker(normalized) {
		return ""
	}
	products := crawlerProducts()
	for field := range strings.FieldsFuncSeq(normalized, func(r rune) bool {
		return r == ' ' || r == '\t' || r == ';' || r == '(' || r == ')' || r == ','
	}) {
		product, _, _ := strings.Cut(field, "/")
		if name, found := products[product]; found {
			return name
		}
	}
	return ""
}

var knownCrawlerProducts = sync.OnceValue(func() map[string]bool {
	names := make(map[string]bool)
	for _, name := range crawlerProducts() {
		names[name] = true
	}
	return names
})

// KnownCrawlerProduct restricts stored counters to the same finite vocabulary.
func KnownCrawlerProduct(name string) bool {
	return knownCrawlerProducts()[name]
}

func ClassifyResourceType(contentType string) string {
	normalized := strings.ToLower(strings.TrimSpace(contentType))
	if idx := strings.Index(normalized, ";"); idx >= 0 {
		normalized = normalized[:idx]
	}

	switch {
	case normalized == "", normalized == "text/html", normalized == "application/xhtml+xml":
		return "html"
	case strings.HasPrefix(normalized, "image/"):
		return "image"
	case normalized == "application/pdf",
		normalized == "application/msword",
		normalized == "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		normalized == "application/vnd.ms-powerpoint",
		normalized == "application/vnd.openxmlformats-officedocument.presentationml.presentation",
		normalized == "application/vnd.ms-excel",
		normalized == "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		normalized == "text/plain",
		normalized == "text/markdown":
		return "document"
	default:
		return "other"
	}
}
