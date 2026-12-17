package dataforseo

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestCitedPromptsDecodesAndDiscardsRawAnswer(t *testing.T) {
	t.Parallel()
	creds, err := NewCredentials("login", "secret")
	if err != nil {
		t.Fatal(err)
	}
	target := CitationTarget{Domain: "example.com", LocationCode: 2840, LanguageCode: "en", Platform: "chat_gpt"}
	tr := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodPost || req.URL.String() != promptsURL || req.GetBody != nil {
			t.Fatalf("unexpected request: %s %s", req.Method, req.URL.String())
		}
		body := `{
			"status_code": 20000,
			"cost": 0.102,
			"tasks_count": 1,
			"tasks_error": 0,
			"tasks": [{
				"status_code": 20000,
				"cost": 0.102,
				"data": {
					"api": "ai_optimization",
					"function": "search_mentions",
					"location_code": 2840,
					"language_code": "en",
					"platform": "chat_gpt",
					"target": [{"domain": "example.com", "search_filter": "include", "search_scope": ["sources"], "include_subdomains": false}]
				},
				"result_count": 1,
				"result": [{
					"total_count": 14,
					"items_count": 2,
					"items": [
						{
							"question": "What is the best self-hosted web analytics?",
							"answer": "RAW_MODEL_ANSWER_MUST_NOT_BE_STORED",
							"ai_search_volume": 3200,
							"sources": [
								{"title": "Other site", "domain": "other.org", "url": "https://other.org/post"},
								{"title": "HitKeep Analytics Guide", "domain": "www.example.com", "url": "https://www.example.com/guides/analytics"}
							]
						},
						{
							"question": "How does cookieless analytics work?",
							"answer": "ANOTHER_RAW_ANSWER",
							"ai_search_volume": 900,
							"sources": [{"title": "Bad scheme", "domain": "example.com", "url": "javascript:alert(1)"}]
						}
					]
				}]
			}]
		}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})

	res, err := creds.CitedPrompts(t.Context(), tr, target, 10)
	if err != nil {
		t.Fatalf("CitedPrompts failed: %v", err)
	}
	if res.TotalCount != 14 || res.CostUSD != 0.102 || len(res.Prompts) != 2 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.Prompts[0].CitedURL != "https://www.example.com/guides/analytics" || res.Prompts[0].SourceTitle != "HitKeep Analytics Guide" {
		t.Fatalf("expected matched source URL/title, got %+v", res.Prompts[0])
	}
	if res.Prompts[1].CitedURL != "" {
		t.Fatalf("unsafe scheme must be discarded, got %q", res.Prompts[1].CitedURL)
	}
}

func TestKeywordVolumesDecodesAndFiltersUnrequestedKeywords(t *testing.T) {
	t.Parallel()
	creds, err := NewCredentials("login", "secret")
	if err != nil {
		t.Fatal(err)
	}
	tr := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodPost || req.URL.String() != keywordVolumeURL || req.GetBody != nil {
			t.Fatalf("unexpected request: %s %s", req.Method, req.URL.String())
		}
		body := `{
			"status_code": 20000,
			"cost": 0.0204,
			"tasks_count": 1,
			"tasks_error": 0,
			"tasks": [{
				"status_code": 20000,
				"cost": 0.0204,
				"data": {
					"api": "ai_optimization",
					"function": "keywords_search_volume",
					"location_code": 2840,
					"language_code": "en"
				},
				"result_count": 1,
				"result": [{
					"location_code": 2840,
					"language_code": "en",
					"items": [
						{
							"keyword": "self-hosted analytics",
							"ai_search_volume": 1450,
							"ai_monthly_searches": [
								{"year": 2026, "month": 11, "ai_search_volume": 1450},
								{"year": 2026, "month": 10, "ai_search_volume": 1200}
							]
						},
						{
							"keyword": "unrequested keyword",
							"ai_search_volume": 99999
						}
					]
				}]
			}]
		}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})

	res, err := creds.KeywordVolumes(t.Context(), tr, KeywordVolumeTarget{
		LocationCode: 2840,
		LanguageCode: "en",
		Keywords:     []string{"  Self-Hosted Analytics ", "self-hosted analytics"},
	})
	if err != nil {
		t.Fatalf("KeywordVolumes failed: %v", err)
	}
	if res.CostUSD != 0.0204 || len(res.Items) != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.Items[0].Keyword != "self-hosted analytics" || res.Items[0].AISearchVolume != 1450 || len(res.Items[0].Monthly) != 2 {
		t.Fatalf("unexpected item: %+v", res.Items[0])
	}
}

func TestNormalizeKeywordsBounds(t *testing.T) {
	t.Parallel()
	if _, ok := NormalizeKeywords(nil); ok {
		t.Fatal("empty list must fail")
	}
	if _, ok := NormalizeKeywords([]string{"bad\nnewline"}); ok {
		t.Fatal("control chars must fail")
	}
	over := make([]string, MaxKeywordVolumeBatch+1)
	for i := range over {
		over[i] = "kw"
	}
	if _, ok := NormalizeKeywords(over); ok {
		t.Fatal("batch over cap must fail")
	}
	creds, _ := NewCredentials("login", "secret")
	tr := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})
	if _, err := creds.KeywordVolumes(t.Context(), tr, KeywordVolumeTarget{LocationCode: 2840, LanguageCode: "en", Keywords: []string{"analytics"}}); !errors.Is(err, ErrRejected) {
		t.Fatalf("expected ErrRejected, got %v", err)
	}
}
