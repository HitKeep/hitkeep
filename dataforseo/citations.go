package dataforseo

import (
	"bytes"
	"context"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"

	json "hitkeep/jsonapi"
)

const citationsURL = "https://api.dataforseo.com/v3/ai_optimization/llm_mentions/target_metrics_lite/live"

// CitationTarget identifies one exact host and one market on one platform.
type CitationTarget struct {
	Domain       string `json:"domain"`
	LocationCode int    `json:"location_code"`
	LanguageCode string `json:"language_code"`
	Platform     string `json:"platform"`
}

var citationHost = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

// Valid checks the wire format. The caller must separately verify site access
// and the exact platform and market combination against the free catalog.
func (t CitationTarget) Valid() bool {
	if len(t.Domain) > 63 || strings.HasPrefix(t.Domain, "www.") || !citationHost.MatchString(t.Domain) {
		return false
	}
	// A private suffix such as github.io has multiple labels. An unknown
	// suffix, including a numeric IP component, has only one.
	suffix, icann := publicsuffix.PublicSuffix(t.Domain)
	return suffix != t.Domain && (icann || strings.Contains(suffix, ".")) &&
		t.LocationCode > 0 && t.LocationCode <= math.MaxInt32 && validLanguageCode(t.LanguageCode) &&
		(t.Platform == "google" || t.Platform == "chat_gpt")
}

// CitationMetrics holds only aggregate counts and the provider-reported charge.
type CitationMetrics struct {
	NoData         bool    `json:"no_data,omitempty"`
	Mentions       int64   `json:"mentions"`
	AISearchVolume int64   `json:"ai_search_volume"`
	CostUSD        float64 `json:"cost_usd"`
}

type citationDomain struct {
	Domain            string   `json:"domain"`
	SearchFilter      string   `json:"search_filter"`
	SearchScope       []string `json:"search_scope"`
	IncludeSubdomains *bool    `json:"include_subdomains"`
}

type citationTask struct {
	LocationCode int              `json:"location_code"`
	LanguageCode string           `json:"language_code"`
	Platform     string           `json:"platform"`
	Target       []citationDomain `json:"target"`
	Limit        int              `json:"limit"`
}

// Citations submits a single billable task. Only call after explicit payment
// confirmation and authorization for the saved connection and exact target.
func (c Credentials) Citations(ctx context.Context, transport http.RoundTripper, target CitationTarget) (CitationMetrics, error) {
	if !target.Valid() {
		return CitationMetrics{}, ErrUnavailable
	}
	payload, err := json.Marshal([]citationTask{{
		LocationCode: target.LocationCode, LanguageCode: target.LanguageCode, Platform: target.Platform, Limit: 1,
		Target: []citationDomain{{
			Domain: target.Domain, SearchFilter: "include", SearchScope: []string{"sources"}, IncludeSubdomains: new(bool),
		}},
	}})
	if err != nil {
		return CitationMetrics{}, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, citationsURL, bytes.NewReader(payload))
	if err != nil {
		return CitationMetrics{}, ErrUnavailable
	}
	req.GetBody = nil // The transport must not replay a paid request.
	req.Header.Set("Content-Type", "application/json")
	body, err := c.roundTrip(req, transport)
	if err != nil {
		return CitationMetrics{}, err
	}
	return decodeCitations(body, target)
}

// The rows have no domain. Require the echoed task to match, including
// explicit source scope and subdomain exclusion, before trusting any row.
func (t CitationTarget) matchesTask(raw json.RawMessage) bool {
	var echo struct {
		citationTask
		API      string `json:"api"`
		Function string `json:"function"`
	}
	if json.UnmarshalStrict(raw, &echo) != nil ||
		(echo.API != "" && echo.API != "ai_optimization") ||
		(echo.Function != "" && echo.Function != "target_metrics_lite") ||
		echo.LocationCode != t.LocationCode || echo.LanguageCode != t.LanguageCode ||
		echo.Platform != t.Platform || echo.Limit != 1 || len(echo.Target) != 1 {
		return false
	}
	domain := echo.Target[0]
	return domain.Domain == t.Domain && domain.SearchFilter == "include" &&
		len(domain.SearchScope) == 1 && domain.SearchScope[0] == "sources" &&
		domain.IncludeSubdomains != nil && !*domain.IncludeSubdomains
}

type citationResult struct {
	TotalCount        *int             `json:"total_count"`
	Offset            *int             `json:"offset"`
	ItemsCount        *int             `json:"items_count"`
	AggregatedMetrics *json.RawMessage `json:"aggregated_metrics"`
	Items             []struct {
		Location json.RawMessage `json:"location"`
		Language string          `json:"language"`
		Platform string          `json:"platform"`
		Metrics  struct {
			Mentions       *int64 `json:"mentions"`
			AISearchVolume *int64 `json:"ai_search_volume"`
		} `json:"metrics"`
	} `json:"items"`
}

func decodeCitations(body []byte, target CitationTarget) (CitationMetrics, error) {
	var response struct {
		Status     int      `json:"status_code"`
		Cost       *float64 `json:"cost"`
		TasksCount int      `json:"tasks_count"`
		TasksError *int     `json:"tasks_error"`
		Tasks      []struct {
			Status      int              `json:"status_code"`
			Cost        *float64         `json:"cost"`
			Data        json.RawMessage  `json:"data"`
			ResultCount int              `json:"result_count"`
			Result      []citationResult `json:"result"`
		} `json:"tasks"`
	}
	if json.Unmarshal(body, &response) != nil {
		return CitationMetrics{}, ErrUnavailable
	}
	if response.Status == 40100 || (len(response.Tasks) == 1 && response.Tasks[0].Status == 40100) {
		return CitationMetrics{}, ErrRejected
	}
	if response.Status != 20000 || response.Cost == nil || *response.Cost < 0 ||
		response.TasksCount != 1 || response.TasksError == nil || *response.TasksError != 0 || len(response.Tasks) != 1 {
		return CitationMetrics{}, ErrUnavailable
	}
	task := response.Tasks[0]
	if task.Status != 20000 || task.Cost == nil || *task.Cost != *response.Cost ||
		task.ResultCount != 1 || len(task.Result) != 1 || !target.matchesTask(task.Data) {
		return CitationMetrics{}, ErrUnavailable
	}
	result := task.Result[0]
	if result.TotalCount == nil || result.ItemsCount == nil || result.Offset == nil ||
		*result.Offset != 0 || result.AggregatedMetrics != nil ||
		*result.TotalCount != len(result.Items) || *result.ItemsCount != len(result.Items) {
		return CitationMetrics{}, ErrUnavailable
	}
	// A successful source lookup can be billed without returning any row.
	// Only an explicitly empty, matching task establishes this coverage state.
	if len(result.Items) == 0 {
		return CitationMetrics{NoData: true, CostUSD: *response.Cost}, nil
	}
	if len(result.Items) != 1 {
		return CitationMetrics{}, ErrUnavailable
	}
	row := result.Items[0]
	// The provider documents an integer but also returns a decimal string.
	location := strconv.Itoa(target.LocationCode)
	if (string(row.Location) != location && string(row.Location) != `"`+location+`"`) ||
		row.Language != target.LanguageCode || row.Platform != target.Platform {
		return CitationMetrics{}, ErrUnavailable
	}
	const maxSafeInteger = 1<<53 - 1
	mentions, volume := row.Metrics.Mentions, row.Metrics.AISearchVolume
	if mentions == nil || *mentions < 0 || *mentions > maxSafeInteger ||
		volume == nil || *volume < 0 || *volume > maxSafeInteger || (*mentions == 0 && *volume != 0) {
		return CitationMetrics{}, ErrUnavailable
	}
	return CitationMetrics{Mentions: *mentions, AISearchVolume: *volume, CostUSD: *response.Cost}, nil
}
