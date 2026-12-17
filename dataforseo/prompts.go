package dataforseo

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	json "hitkeep/jsonapi"
)

const (
	promptsURL     = "https://api.dataforseo.com/v3/ai_optimization/llm_mentions/search_mentions/live"
	MaxPromptLimit = 25
)

// CitedPrompt holds one validated AI question where the target domain was cited.
// Raw LLM answers are discarded on decode and never persisted.
type CitedPrompt struct {
	Question       string `json:"question"`
	AISearchVolume int64  `json:"ai_search_volume"`
	CitedURL       string `json:"cited_url"`
	SourceTitle    string `json:"source_title"`
}

// CitedPromptsResult holds validated cited prompts and the provider-reported cost.
type CitedPromptsResult struct {
	TotalCount int64         `json:"total_count"`
	Prompts    []CitedPrompt `json:"prompts"`
	CostUSD    float64       `json:"cost_usd"`
}

type promptSearchTask struct {
	LocationCode int              `json:"location_code"`
	LanguageCode string           `json:"language_code"`
	Platform     string           `json:"platform"`
	Target       []citationDomain `json:"target"`
	Limit        int              `json:"limit"`
	OrderBy      []string         `json:"order_by"`
}

// CitedPrompts submits one billable LLM Mentions Search Mentions lookup scoped
// to source citations of the exact target domain.
func (c Credentials) CitedPrompts(ctx context.Context, transport http.RoundTripper, target CitationTarget, limit int) (CitedPromptsResult, error) {
	if !target.Valid() || limit < 1 || limit > MaxPromptLimit {
		return CitedPromptsResult{}, ErrUnavailable
	}
	payload, err := json.Marshal([]promptSearchTask{{
		LocationCode: target.LocationCode,
		LanguageCode: target.LanguageCode,
		Platform:     target.Platform,
		Limit:        limit,
		OrderBy:      []string{"ai_search_volume,desc"},
		Target: []citationDomain{{
			Domain:            target.Domain,
			SearchFilter:      "include",
			SearchScope:       []string{"sources"},
			IncludeSubdomains: new(bool),
		}},
	}})
	if err != nil {
		return CitedPromptsResult{}, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, promptsURL, bytes.NewReader(payload))
	if err != nil {
		return CitedPromptsResult{}, ErrUnavailable
	}
	req.GetBody = nil // The transport must not replay a paid request.
	req.Header.Set("Content-Type", "application/json")
	body, err := c.roundTrip(req, transport)
	if err != nil {
		return CitedPromptsResult{}, err
	}
	return decodeCitedPrompts(body, target, limit)
}

func matchesPromptTask(raw json.RawMessage, target CitationTarget) bool {
	var echo struct {
		API          string           `json:"api"`
		Function     string           `json:"function"`
		LocationCode int              `json:"location_code"`
		LanguageCode string           `json:"language_code"`
		Platform     string           `json:"platform"`
		Target       []citationDomain `json:"target"`
	}
	if json.Unmarshal(raw, &echo) != nil {
		return false
	}
	if (echo.API != "" && echo.API != "ai_optimization") ||
		(echo.Function != "" && echo.Function != "search_mentions" && echo.Function != "search") ||
		echo.LocationCode != target.LocationCode ||
		(echo.LanguageCode != "" && echo.LanguageCode != target.LanguageCode) ||
		echo.Platform != target.Platform ||
		len(echo.Target) != 1 {
		return false
	}
	domain := echo.Target[0]
	return domain.Domain == target.Domain &&
		domain.SearchFilter == "include" &&
		len(domain.SearchScope) == 1 && domain.SearchScope[0] == "sources" &&
		domain.IncludeSubdomains != nil && !*domain.IncludeSubdomains
}

type promptSearchResult struct {
	TotalCount *int64 `json:"total_count"`
	ItemsCount *int   `json:"items_count"`
	Items      []struct {
		Question       string `json:"question"`
		Keyword        string `json:"keyword"`
		AISearchVolume *int64 `json:"ai_search_volume"`
		Sources        []struct {
			Title  string `json:"title"`
			Domain string `json:"domain"`
			URL    string `json:"url"`
		} `json:"sources"`
	} `json:"items"`
}

func decodeCitedPrompts(body []byte, target CitationTarget, limit int) (CitedPromptsResult, error) {
	var response struct {
		Status     int      `json:"status_code"`
		Cost       *float64 `json:"cost"`
		TasksCount int      `json:"tasks_count"`
		TasksError *int     `json:"tasks_error"`
		Tasks      []struct {
			Status      int                  `json:"status_code"`
			Cost        *float64             `json:"cost"`
			Data        json.RawMessage      `json:"data"`
			ResultCount int                  `json:"result_count"`
			Result      []promptSearchResult `json:"result"`
		} `json:"tasks"`
	}
	if json.Unmarshal(body, &response) != nil {
		return CitedPromptsResult{}, ErrUnavailable
	}
	if response.Status == 40100 || (len(response.Tasks) == 1 && response.Tasks[0].Status == 40100) {
		return CitedPromptsResult{}, ErrRejected
	}
	if response.Status != 20000 || response.Cost == nil || *response.Cost < 0 ||
		response.TasksCount != 1 || response.TasksError == nil || *response.TasksError != 0 || len(response.Tasks) != 1 {
		return CitedPromptsResult{}, ErrUnavailable
	}
	task := response.Tasks[0]
	if task.Status != 20000 || task.Cost == nil || *task.Cost != *response.Cost ||
		!matchesPromptTask(task.Data, target) {
		return CitedPromptsResult{}, ErrUnavailable
	}
	if task.ResultCount == 0 || len(task.Result) == 0 {
		return CitedPromptsResult{Prompts: []CitedPrompt{}, CostUSD: *response.Cost}, nil
	}
	if task.ResultCount != 1 || len(task.Result) != 1 {
		return CitedPromptsResult{}, ErrUnavailable
	}
	res := task.Result[0]
	const maxSafeInteger = 1<<53 - 1
	totalCount := int64(len(res.Items))
	if res.TotalCount != nil {
		if *res.TotalCount < 0 || *res.TotalCount > maxSafeInteger {
			return CitedPromptsResult{}, ErrUnavailable
		}
		totalCount = *res.TotalCount
	}
	if len(res.Items) > limit {
		return CitedPromptsResult{}, ErrUnavailable
	}

	prompts := make([]CitedPrompt, 0, len(res.Items))
	for _, item := range res.Items {
		question := sanitizePromptText(item.Question, 500)
		if question == "" {
			question = sanitizePromptText(item.Keyword, 500)
		}
		if question == "" {
			continue
		}
		var volume int64
		if item.AISearchVolume != nil {
			if *item.AISearchVolume < 0 || *item.AISearchVolume > maxSafeInteger {
				return CitedPromptsResult{}, ErrUnavailable
			}
			volume = *item.AISearchVolume
		}
		citedURL, sourceTitle := matchCitedSource(item.Sources, target.Domain)
		prompts = append(prompts, CitedPrompt{
			Question:       question,
			AISearchVolume: volume,
			CitedURL:       citedURL,
			SourceTitle:    sourceTitle,
		})
	}
	return CitedPromptsResult{
		TotalCount: totalCount,
		Prompts:    prompts,
		CostUSD:    *response.Cost,
	}, nil
}

func matchCitedSource(sources []struct {
	Title  string `json:"title"`
	Domain string `json:"domain"`
	URL    string `json:"url"`
}, targetDomain string) (string, string) {
	want := strings.ToLower(targetDomain)
	wantWWW := "www." + want
	for _, src := range sources {
		rawURL := strings.TrimSpace(src.URL)
		if rawURL == "" || len(rawURL) > 1024 {
			continue
		}
		parsed, err := url.Parse(rawURL)
		if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
			continue
		}
		host := strings.ToLower(parsed.Hostname())
		if host != want && host != wantWWW {
			continue
		}
		return parsed.String(), sanitizePromptText(src.Title, 200)
	}
	return "", ""
}

func sanitizePromptText(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)), " ")
	runes := []rune(s)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes])
	}
	return s
}
