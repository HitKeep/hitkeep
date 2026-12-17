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
	marketsURL      = "https://api.dataforseo.com/v3/ai_optimization/llm_mentions/locations_and_languages"
	maxBody         = 512 << 10
	maxBulkRespBody = 2 << 20
)

var (
	ErrRejected    = errors.New("DataForSEO credentials rejected")
	ErrUnavailable = errors.New("DataForSEO validation unavailable")
)

// Check performs only the free lookup. RoundTrip never follows redirects,
// including same-host redirects that could retain the Authorization header.
func (c Credentials) Check(ctx context.Context, transport http.RoundTripper) error {
	_, err := c.lookup(ctx, transport)
	return err
}

func (c Credentials) lookup(ctx context.Context, transport http.RoundTripper) ([]catalogLocation, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, marketsURL, nil)
	if err != nil {
		return nil, ErrUnavailable
	}
	body, err := c.roundTrip(req, transport)
	if err != nil {
		return nil, err
	}
	return decodeCatalog(body)
}

func (c Credentials) roundTrip(req *http.Request, transport http.RoundTripper) ([]byte, error) {
	if c.login == "" || c.password == "" || transport == nil || req.Context().Err() != nil {
		return nil, ErrUnavailable
	}
	// Saved credentials are scoped to these AI Optimization operations only.
	catalogLookup := req.Method == http.MethodGet && req.URL.String() == marketsURL
	citationLookup := req.Method == http.MethodPost && req.URL.String() == citationsURL
	promptLookup := req.Method == http.MethodPost && req.URL.String() == promptsURL
	keywordVolumeLookup := req.Method == http.MethodPost && req.URL.String() == keywordVolumeURL
	if req.Host != req.URL.Host || (!catalogLookup && !citationLookup && !promptLookup && !keywordVolumeLookup) {
		return nil, ErrUnavailable
	}
	req.SetBasicAuth(c.login, c.password)
	req.Header.Set("Accept", "application/json")
	resp, err := transport.RoundTrip(req)
	if err != nil || resp == nil || resp.Body == nil {
		return nil, ErrUnavailable
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, ErrRejected
	case http.StatusOK:
		limit := int64(maxBody)
		if promptLookup || keywordVolumeLookup {
			limit = maxBulkRespBody
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil || int64(len(body)) > limit || req.Context().Err() != nil {
			return nil, ErrUnavailable
		}
		return body, nil
	default:
		return nil, ErrUnavailable
	}
}

type catalogLocation struct {
	Code      int    `json:"location_code"`
	Name      string `json:"location_name"`
	Languages []struct {
		Code      string   `json:"language_code"`
		Platforms []string `json:"available_platforms"`
	} `json:"available_languages"`
}

// Check needs only a usable free response. Markets additionally validates
// the fields for display before returning any choices.
func decodeCatalog(body []byte) ([]catalogLocation, error) {
	var response struct {
		Status     int      `json:"status_code"`
		Cost       *float64 `json:"cost"`
		TasksCount int      `json:"tasks_count"`
		TasksError *int     `json:"tasks_error"`
		Tasks      []struct {
			Status      int               `json:"status_code"`
			Cost        *float64          `json:"cost"`
			ResultCount int               `json:"result_count"`
			Result      []catalogLocation `json:"result"`
		} `json:"tasks"`
	}
	if json.Unmarshal(body, &response) != nil {
		return nil, ErrUnavailable
	}
	if response.Status == 40100 || (len(response.Tasks) == 1 && response.Tasks[0].Status == 40100) {
		return nil, ErrRejected
	}
	if response.Status != 20000 || response.Cost == nil || *response.Cost != 0 ||
		response.TasksCount != 1 || response.TasksError == nil || *response.TasksError != 0 || len(response.Tasks) != 1 {
		return nil, ErrUnavailable
	}
	task := response.Tasks[0]
	if task.Status != 20000 || task.Cost == nil || *task.Cost != 0 || task.ResultCount == 0 || task.ResultCount != len(task.Result) {
		return nil, ErrUnavailable
	}
	for _, location := range task.Result {
		if location.Code <= 0 || len(location.Languages) == 0 {
			return nil, ErrUnavailable
		}
		for _, language := range location.Languages {
			if strings.TrimSpace(language.Code) == "" || len(language.Platforms) == 0 {
				return nil, ErrUnavailable
			}
			for _, platform := range language.Platforms {
				if strings.TrimSpace(platform) == "" {
					return nil, ErrUnavailable
				}
			}
		}
	}
	return task.Result, nil
}
