package ga4

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"time"

	json "hitkeep/jsonapi"
)

const (
	dataAPI          = "https://analyticsdata.googleapis.com/v1beta/properties/"
	maxResponseBytes = 2 << 20 // Compatibility responses include the property's field catalog.
	maxRetryDelay    = 30 * time.Second
)

func (q Query) post(ctx context.Context, client *http.Client, method string, body, result any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return errors.New("cannot encode GA4 request")
	}
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, dataAPI+q.PropertyID+":"+method, bytes.NewReader(payload))
		if err != nil {
			return errors.New("cannot create GA4 request")
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// Transport and OAuth errors may contain URLs, headers or bodies.
			return errors.New("GA4 request failed, check local authorization and connectivity")
		}
		if resp.StatusCode == http.StatusOK {
			defer resp.Body.Close()
			data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
			if err != nil || len(data) > maxResponseBytes {
				return errors.New("incomplete or oversized GA4 response")
			}
			var envelope struct {
				Error json.RawMessage `json:"error"`
			}
			if json.Unmarshal(data, &envelope) != nil || len(envelope.Error) != 0 || json.Unmarshal(data, result) != nil {
				return errors.New("invalid GA4 response")
			}
			return nil
		}
		_ = resp.Body.Close()
		switch resp.StatusCode {
		case 400:
			return errors.New("GA4 rejected the report definition or property")
		case 401, 403:
			return errors.New("GA4 access denied, check Viewer permission and Data API enablement")
		case 429, 500, 502, 503, 504:
			if attempt == 2 {
				return errors.New("GA4 rate limit or service unavailable, retry later")
			}
		default:
			return errors.New("unexpected GA4 HTTP status")
		}
		delay := retryDelay(attempt, resp.Header.Get("Retry-After"))
		if delay > maxRetryDelay {
			return errors.New("GA4 requested a longer pause, retry later")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

func retryDelay(attempt int, retryAfter string) time.Duration {
	base := time.Second << attempt
	delay := base + rand.N(base) // #nosec G404 -- jitter only
	if retryAfter == "" {
		return delay
	}
	if when, err := http.ParseTime(retryAfter); err == nil {
		return max(delay, time.Until(when))
	}
	seconds, err := strconv.ParseUint(retryAfter, 10, 32)
	if err != nil || seconds > uint64(maxRetryDelay/time.Second) {
		return maxRetryDelay + 1
	}
	return max(delay, time.Duration(seconds)*time.Second)
}
