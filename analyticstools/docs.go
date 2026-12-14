package analyticstools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	lru "github.com/hashicorp/golang-lru/v2/expirable"
	"golang.org/x/sync/singleflight"
)

const (
	maxDocBytes        = 2 << 20
	maxDocCacheEntries = 128
)

type Docs struct {
	base       *url.URL
	ttl        time.Duration
	httpClient *http.Client

	fetches singleflight.Group
	pages   *lru.LRU[string, DocPage]
}

type DocPage struct {
	URL      string
	Path     string
	Markdown string
}

type docSearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Path    string `json:"path"`
	Snippet string `json:"snippet"`
	Score   int    `json:"score"`
}

type catalogEntry struct {
	Title       string
	Path        string
	URL         string
	Description string
}

var (
	errDocsRedirect = errors.New("docs redirect rejected")
	ErrDocsFetch    = errors.New("fetch docs markdown failed")
	ErrDocsStatus   = errors.New("fetch docs markdown")
	ErrDocNotFound  = fmt.Errorf("%w: status %d", ErrDocsStatus, http.StatusNotFound)
)

func NewDocs(baseURL string, ttl time.Duration) *Docs {
	if ttl <= 0 {
		ttl = time.Hour
	}
	parsed, err := url.Parse(strings.TrimRight(strings.TrimSpace(baseURL), "/"))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		parsed, _ = url.Parse("https://hitkeep.com")
	}
	return &Docs{
		base: parsed,
		ttl:  ttl,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if req.URL.Scheme != parsed.Scheme || req.URL.Host != parsed.Host || len(via) >= 10 {
					return errDocsRedirect
				}
				return nil
			},
		},
		pages: lru.NewLRU[string, DocPage](maxDocCacheEntries, nil, ttl),
	}
}

func (c *Docs) Search(ctx context.Context, query string, limit int) ([]docSearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, InvalidInput("query is required")
	}
	llms, err := c.GetMarkdown(ctx, "/llms.txt")
	if err != nil {
		return nil, err
	}

	terms := searchTerms(query)
	results := make([]docSearchResult, 0)
	paths := make(map[string]int)
	add := func(result docSearchResult) {
		path, err := c.normalizePath(result.Path)
		if err != nil {
			return
		}
		result.Path = path
		result.URL = c.base.ResolveReference(&url.URL{Path: path}).String()
		if index, ok := paths[path]; ok {
			if result.Score > results[index].Score {
				results[index] = result
			}
			return
		}
		paths[path] = len(results)
		results = append(results, result)
	}
	for _, entry := range parseCatalog(llms.Markdown, c.base) {
		score := scoreText(terms, entry.Title, entry.Path, entry.Description)
		if score == 0 {
			continue
		}
		add(docSearchResult{
			Title:   entry.Title,
			URL:     entry.URL,
			Path:    entry.Path,
			Snippet: entry.Description,
			Score:   score,
		})
	}

	for _, page := range c.pages.Values() {
		if page.Path == "" || page.Path == "/llms.txt" {
			continue
		}
		snippet, score := markdownSnippet(terms, page.Markdown)
		if score > 0 {
			add(docSearchResult{
				Title:   titleFromMarkdown(page.Markdown, page.Path),
				URL:     page.URL,
				Path:    page.Path,
				Snippet: snippet,
				Score:   score,
			})
		}
	}

	slices.SortStableFunc(results, func(left, right docSearchResult) int {
		if left.Score == right.Score {
			return cmp.Compare(left.Path, right.Path)
		}
		return cmp.Compare(right.Score, left.Score)
	})
	return results[:min(len(results), limit)], nil
}

func (c *Docs) GetMarkdown(ctx context.Context, rawPath string) (DocPage, error) {
	path, err := c.normalizePath(rawPath)
	if err != nil {
		return DocPage{}, err
	}

	if page, ok := c.pages.Get(path); ok {
		return page, nil
	}

	value, err, _ := c.fetches.Do(path, func() (any, error) {
		if page, ok := c.pages.Get(path); ok {
			return page, nil
		}

		page, err := c.fetchMarkdown(ctx, path)
		if err != nil {
			return DocPage{}, err
		}
		c.pages.Add(path, page)
		return page, nil
	})
	if err != nil {
		return DocPage{}, err
	}
	page, ok := value.(DocPage)
	if !ok {
		return DocPage{}, errors.New("unexpected docs cache value")
	}
	return page, nil
}

func (c *Docs) normalizePath(rawPath string) (string, error) {
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		return "", InvalidInput("path is required")
	}
	if rawPath == "hitkeep://docs/llms" {
		return "/llms.txt", nil
	}
	if after, ok := strings.CutPrefix(rawPath, "hitkeep://docs/"); ok {
		rawPath = "/" + after
	}

	if parsed, err := url.Parse(rawPath); err == nil && parsed.IsAbs() {
		if parsed.Scheme != c.base.Scheme || parsed.Host != c.base.Host {
			return "", InvalidInput("docs URL must use the configured HitKeep docs origin")
		}
		rawPath = parsed.EscapedPath()
	}
	if !strings.HasPrefix(rawPath, "/") {
		rawPath = "/" + rawPath
	}
	decodedPath, err := url.PathUnescape(rawPath)
	if err != nil {
		return "", InvalidInput("docs path must be valid URL path encoding")
	}
	if strings.Contains(decodedPath, "..") {
		return "", InvalidInput("docs path must not contain '..'")
	}
	if rawPath != "/llms.txt" && !strings.Contains(pathBase(rawPath), ".") && !strings.HasSuffix(rawPath, "/") {
		rawPath += "/"
	}
	return rawPath, nil
}

func (c *Docs) fetchMarkdown(ctx context.Context, path string) (DocPage, error) {
	target := *c.base
	target.Path = path
	target.RawQuery = ""

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return DocPage{}, err
	}
	req.Header.Set("Accept", "text/markdown")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if errors.Is(err, errDocsRedirect) {
			return DocPage{}, errDocsRedirect
		}
		if errors.Is(err, context.Canceled) {
			return DocPage{}, context.Canceled
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return DocPage{}, context.DeadlineExceeded
		}
		return DocPage{}, ErrDocsFetch
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return DocPage{}, ErrDocNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return DocPage{}, fmt.Errorf("%w: status %d", ErrDocsStatus, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDocBytes+1))
	if err != nil {
		return DocPage{}, err
	}
	if len(body) > maxDocBytes {
		return DocPage{}, errors.New("docs response too large")
	}
	markdown := string(body)
	if strings.HasPrefix(path, "/api/operations/") && strings.Contains(markdown, "Redirecting to: /api/#tag/") {
		return DocPage{}, fmt.Errorf("%w: API operation Markdown unavailable", ErrDocsFetch)
	}
	return DocPage{URL: target.String(), Path: path, Markdown: markdown}, nil
}

func parseCatalog(markdown string, base *url.URL) []catalogEntry {
	lines := strings.Split(markdown, "\n")
	entries := make([]catalogEntry, 0)
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "- [") {
			continue
		}
		titleEnd := strings.Index(line, "](")
		pathEnd := strings.Index(line, ")")
		if titleEnd < 3 || pathEnd <= titleEnd+2 {
			continue
		}
		title := strings.TrimSpace(line[3:titleEnd])
		path := strings.TrimSpace(line[titleEnd+2 : pathEnd])
		description := strings.TrimSpace(strings.TrimPrefix(line[pathEnd+1:], ":"))
		if title == "" || path == "" {
			continue
		}
		u := base.ResolveReference(&url.URL{Path: path})
		entries = append(entries, catalogEntry{Title: title, Path: path, URL: u.String(), Description: description})
	}
	return entries
}

func searchTerms(query string) []string {
	fields := strings.Fields(strings.ToLower(query))
	terms := make([]string, 0, len(fields))
	seen := make(map[string]struct{}, len(fields))
	for _, field := range fields {
		field = strings.Trim(field, ".,:;!?()[]{}\"'")
		if len(field) < 2 {
			continue
		}
		if _, ok := seen[field]; ok {
			continue
		}
		seen[field] = struct{}{}
		terms = append(terms, field)
	}
	return terms
}

func scoreText(terms []string, parts ...string) int {
	if len(terms) == 0 {
		return 0
	}
	text := strings.ToLower(strings.Join(parts, " "))
	score := 0
	for _, term := range terms {
		if strings.Contains(text, term) {
			score++
		}
	}
	return score
}

func markdownSnippet(terms []string, markdown string) (string, int) {
	lines := strings.Split(markdown, "\n")
	best := ""
	bestScore := 0
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		score := scoreText(terms, line)
		if score > bestScore {
			bestScore = score
			best = line
		}
	}
	return best, bestScore
}

func titleFromMarkdown(markdown, fallback string) string {
	for line := range strings.SplitSeq(markdown, "\n") {
		line = strings.TrimSpace(line)
		if after, ok := strings.CutPrefix(line, "# "); ok {
			return strings.TrimSpace(after)
		}
	}
	return fallback
}

func pathBase(path string) string {
	path = strings.TrimRight(path, "/")
	if _, base, ok := strings.CutLast(path, "/"); ok {
		return base
	}
	return path
}
