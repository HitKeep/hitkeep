package dataforseo

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	json "hitkeep/jsonapi"
)

const (
	marketsURL = "https://api.dataforseo.com/v3/ai_optimization/llm_mentions/locations_and_languages"
	maxBody    = 512 << 10
)

var (
	ErrRejected    = errors.New("DataForSEO credentials rejected")
	ErrUnavailable = errors.New("DataForSEO validation unavailable")
)

// Check performs only the free lookup. RoundTrip never follows redirects,
// including same-host redirects that could retain the Authorization header.
func (c Credentials) Check(ctx context.Context, transport http.RoundTripper) error {
	if c.login == "" || c.password == "" || transport == nil {
		return ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, marketsURL, nil)
	if err != nil {
		return ErrUnavailable
	}
	req.SetBasicAuth(c.login, c.password)
	req.Header.Set("Accept", "application/json")
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return ErrUnavailable
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrRejected
	case http.StatusOK:
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
		if err != nil || len(body) > maxBody {
			return ErrUnavailable
		}
		return checkMarkets(body)
	default:
		return ErrUnavailable
	}
}

// Decode only enough of the catalog to recognize a usable, free response.
// Provider messages, task identifiers and market data never leave this call.
func checkMarkets(body []byte) error {
	var response struct {
		Status     int      `json:"status_code"`
		Cost       *float64 `json:"cost"`
		TasksCount int      `json:"tasks_count"`
		TasksError *int     `json:"tasks_error"`
		Tasks      []struct {
			Status      int      `json:"status_code"`
			Cost        *float64 `json:"cost"`
			ResultCount int      `json:"result_count"`
			Result      []struct {
				Location  int `json:"location_code"`
				Languages []struct {
					Code      string   `json:"language_code"`
					Platforms []string `json:"available_platforms"`
				} `json:"available_languages"`
			} `json:"result"`
		} `json:"tasks"`
	}
	if json.Unmarshal(body, &response) != nil {
		return ErrUnavailable
	}
	if response.Status == 40100 || (len(response.Tasks) == 1 && response.Tasks[0].Status == 40100) {
		return ErrRejected
	}
	if response.Status != 20000 || response.Cost == nil || *response.Cost != 0 ||
		response.TasksCount != 1 || response.TasksError == nil || *response.TasksError != 0 || len(response.Tasks) != 1 {
		return ErrUnavailable
	}
	task := response.Tasks[0]
	if task.Status != 20000 || task.Cost == nil || *task.Cost != 0 || task.ResultCount == 0 || task.ResultCount != len(task.Result) {
		return ErrUnavailable
	}
	for _, location := range task.Result {
		if location.Location <= 0 || len(location.Languages) == 0 {
			return ErrUnavailable
		}
		for _, language := range location.Languages {
			if strings.TrimSpace(language.Code) == "" || len(language.Platforms) == 0 {
				return ErrUnavailable
			}
			for _, platform := range language.Platforms {
				if strings.TrimSpace(platform) == "" {
					return ErrUnavailable
				}
			}
		}
	}
	return nil
}
