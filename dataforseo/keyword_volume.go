package dataforseo

import (
	"bytes"
	"context"
	"math"
	"net/http"
	"strings"
	"time"

	json "hitkeep/jsonapi"
)

const (
	keywordVolumeURL      = "https://api.dataforseo.com/v3/ai_optimization/ai_keyword_data/keywords_search_volume/live"
	MaxKeywordVolumeBatch = 100
	maxKeywordBytes       = 250
)

// KeywordVolumeTarget identifies one market and a bounded batch of keywords.
type KeywordVolumeTarget struct {
	LocationCode int      `json:"location_code"`
	LanguageCode string   `json:"language_code"`
	Keywords     []string `json:"keywords"`
}

// MonthlyAISearchVolume holds one historical month of AI search volume.
type MonthlyAISearchVolume struct {
	Year           int   `json:"year"`
	Month          int   `json:"month"`
	AISearchVolume int64 `json:"ai_search_volume"`
}

// KeywordVolumeItem holds the current AI search volume and up to 12 monthly points.
type KeywordVolumeItem struct {
	Keyword        string                  `json:"keyword"`
	AISearchVolume int64                   `json:"ai_search_volume"`
	Monthly        []MonthlyAISearchVolume `json:"monthly"`
}

// KeywordVolumeResult holds validated keyword volumes and the provider-reported cost.
type KeywordVolumeResult struct {
	Items   []KeywordVolumeItem `json:"items"`
	CostUSD float64             `json:"cost_usd"`
}

// NormalizeKeywords trims, lowercases, and deduplicates keywords while enforcing
// DataForSEO's per-keyword length and HitKeep's batch size bounds.
func NormalizeKeywords(raw []string) ([]string, bool) {
	if len(raw) == 0 || len(raw) > MaxKeywordVolumeBatch {
		return nil, false
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, entry := range raw {
		kw := strings.ToLower(strings.TrimSpace(entry))
		if kw == "" || len(kw) > maxKeywordBytes {
			return nil, false
		}
		for _, r := range kw {
			if r < 0x20 || r == 0x7f {
				return nil, false
			}
		}
		if _, ok := seen[kw]; ok {
			continue
		}
		seen[kw] = struct{}{}
		out = append(out, kw)
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

// Valid checks the target's market and keyword batch bounds.
func (t KeywordVolumeTarget) Valid() bool {
	if t.LocationCode <= 0 || t.LocationCode > math.MaxInt32 || !validLanguageCode(t.LanguageCode) {
		return false
	}
	_, ok := NormalizeKeywords(t.Keywords)
	return ok
}

type keywordVolumeTask struct {
	Keywords     []string `json:"keywords"`
	LocationCode int      `json:"location_code"`
	LanguageCode string   `json:"language_code"`
}

// KeywordVolumes submits one billable AI Keyword Data Search Volume lookup.
func (c Credentials) KeywordVolumes(ctx context.Context, transport http.RoundTripper, target KeywordVolumeTarget) (KeywordVolumeResult, error) {
	if target.LocationCode <= 0 || target.LocationCode > math.MaxInt32 || !validLanguageCode(target.LanguageCode) {
		return KeywordVolumeResult{}, ErrUnavailable
	}
	keywords, ok := NormalizeKeywords(target.Keywords)
	if !ok {
		return KeywordVolumeResult{}, ErrUnavailable
	}
	payload, err := json.Marshal([]keywordVolumeTask{{
		Keywords:     keywords,
		LocationCode: target.LocationCode,
		LanguageCode: target.LanguageCode,
	}})
	if err != nil {
		return KeywordVolumeResult{}, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, keywordVolumeURL, bytes.NewReader(payload))
	if err != nil {
		return KeywordVolumeResult{}, ErrUnavailable
	}
	req.GetBody = nil // The transport must not replay a paid request.
	req.Header.Set("Content-Type", "application/json")
	body, err := c.roundTrip(req, transport)
	if err != nil {
		return KeywordVolumeResult{}, err
	}
	return decodeKeywordVolumes(body, target.LocationCode, target.LanguageCode, keywords)
}

func decodeKeywordVolumes(body []byte, locationCode int, languageCode string, requested []string) (KeywordVolumeResult, error) {
	var response struct {
		Status     int      `json:"status_code"`
		Cost       *float64 `json:"cost"`
		TasksCount int      `json:"tasks_count"`
		TasksError *int     `json:"tasks_error"`
		Tasks      []struct {
			Status      int             `json:"status_code"`
			Cost        *float64        `json:"cost"`
			Data        json.RawMessage `json:"data"`
			ResultCount int             `json:"result_count"`
			Result      []struct {
				LocationCode int    `json:"location_code"`
				LanguageCode string `json:"language_code"`
				Items        []struct {
					Keyword           string `json:"keyword"`
					AISearchVolume    *int64 `json:"ai_search_volume"`
					AIMonthlySearches []struct {
						Year           int    `json:"year"`
						Month          int    `json:"month"`
						AISearchVolume *int64 `json:"ai_search_volume"`
					} `json:"ai_monthly_searches"`
				} `json:"items"`
			} `json:"result"`
		} `json:"tasks"`
	}
	if json.Unmarshal(body, &response) != nil {
		return KeywordVolumeResult{}, ErrUnavailable
	}
	if response.Status == 40100 || (len(response.Tasks) == 1 && response.Tasks[0].Status == 40100) {
		return KeywordVolumeResult{}, ErrRejected
	}
	if response.Status != 20000 || response.Cost == nil || *response.Cost < 0 ||
		response.TasksCount != 1 || response.TasksError == nil || *response.TasksError != 0 || len(response.Tasks) != 1 {
		return KeywordVolumeResult{}, ErrUnavailable
	}
	task := response.Tasks[0]
	if task.Status != 20000 || task.Cost == nil || *task.Cost != *response.Cost {
		return KeywordVolumeResult{}, ErrUnavailable
	}
	var echo struct {
		API          string `json:"api"`
		Function     string `json:"function"`
		LocationCode int    `json:"location_code"`
		LanguageCode string `json:"language_code"`
	}
	if json.Unmarshal(task.Data, &echo) != nil ||
		(echo.API != "" && echo.API != "ai_optimization") ||
		(echo.Function != "" && echo.Function != "keywords_search_volume") ||
		echo.LocationCode != locationCode ||
		(echo.LanguageCode != "" && echo.LanguageCode != languageCode) {
		return KeywordVolumeResult{}, ErrUnavailable
	}
	if task.ResultCount == 0 || len(task.Result) == 0 {
		return KeywordVolumeResult{Items: []KeywordVolumeItem{}, CostUSD: *response.Cost}, nil
	}
	if task.ResultCount != 1 || len(task.Result) != 1 {
		return KeywordVolumeResult{}, ErrUnavailable
	}
	res := task.Result[0]
	if (res.LocationCode != 0 && res.LocationCode != locationCode) ||
		(res.LanguageCode != "" && res.LanguageCode != languageCode) {
		return KeywordVolumeResult{}, ErrUnavailable
	}

	const maxSafeInteger = 1<<53 - 1
	allowed := make(map[string]struct{}, len(requested))
	for _, kw := range requested {
		allowed[kw] = struct{}{}
	}
	seen := make(map[string]struct{}, len(res.Items))
	items := make([]KeywordVolumeItem, 0, len(res.Items))
	for _, row := range res.Items {
		kw := strings.ToLower(strings.TrimSpace(row.Keyword))
		if _, ok := allowed[kw]; !ok {
			continue
		}
		if _, dup := seen[kw]; dup {
			continue
		}
		seen[kw] = struct{}{}
		var vol int64
		if row.AISearchVolume != nil {
			if *row.AISearchVolume < 0 || *row.AISearchVolume > maxSafeInteger {
				return KeywordVolumeResult{}, ErrUnavailable
			}
			vol = *row.AISearchVolume
		}
		monthly := make([]MonthlyAISearchVolume, 0, min(len(row.AIMonthlySearches), 12))
		for _, m := range row.AIMonthlySearches {
			if len(monthly) >= 12 {
				break
			}
			if m.Year < 2000 || m.Year > 2100 || m.Month < 1 || m.Month > 12 {
				continue
			}
			var mv int64
			if m.AISearchVolume != nil {
				if *m.AISearchVolume < 0 || *m.AISearchVolume > maxSafeInteger {
					return KeywordVolumeResult{}, ErrUnavailable
				}
				mv = *m.AISearchVolume
			}
			monthly = append(monthly, MonthlyAISearchVolume{
				Year:           m.Year,
				Month:          m.Month,
				AISearchVolume: mv,
			})
		}
		items = append(items, KeywordVolumeItem{
			Keyword:        kw,
			AISearchVolume: vol,
			Monthly:        monthly,
		})
	}
	return KeywordVolumeResult{Items: items, CostUSD: *response.Cost}, nil
}
