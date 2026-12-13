package dataforseo

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

const catalog = `{"status_code":20000,"cost":0,"tasks_count":1,"tasks_error":0,"tasks":[{
	"status_code":20000,"cost":0,"result_count":1,"result":[{"location_code":2276,
	"available_languages":[{"language_code":"de","available_platforms":["google","chat_gpt"]}]}]}]}`

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestCheckMarketLookup(t *testing.T) {
	t.Parallel()
	credentials, err := NewCredentials("api-user", "test:only")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"valid", 200, catalog, nil},
		{"redirect", 307, catalog, ErrUnavailable},
		{"unauthorized", 401, "private provider error", ErrRejected},
		{"forbidden", 403, catalog, ErrRejected},
		{"throttled", 429, catalog, ErrUnavailable},
		{"HTTP error", 500, catalog, ErrUnavailable},
		{"transport", 0, "", ErrUnavailable},
		{"envelope rejection", 200, `{"status_code":40100}`, ErrRejected},
		{"task rejection", 200, `{"status_code":20000,"tasks":[{"status_code":40100}]}`, ErrRejected},
		{"envelope error", 200, strings.Replace(catalog, "20000", "40202", 1), ErrUnavailable},
		{"task error", 200, strings.Replace(catalog, "20000,\"cost\":0,\"result", "40200,\"cost\":0,\"result", 1), ErrUnavailable},
		{"error count", 200, strings.Replace(catalog, `"tasks_error":0`, `"tasks_error":1`, 1), ErrUnavailable},
		{"task count", 200, strings.Replace(catalog, `"tasks_count":1`, `"tasks_count":2`, 1), ErrUnavailable},
		{"missing tasks", 200, `{"status_code":20000,"cost":0,"tasks_count":1,"tasks_error":0,"tasks":[]}`, ErrUnavailable},
		{"nonzero cost", 200, strings.Replace(catalog, `"cost":0`, `"cost":0.1`, 1), ErrUnavailable},
		{"task cost", 200, strings.Replace(catalog, `"cost":0,"result`, `"cost":-1,"result`, 1), ErrUnavailable},
		{"missing cost", 200, strings.Replace(catalog, `"cost":0,`, "", 1), ErrUnavailable},
		{"count mismatch", 200, strings.Replace(catalog, `"result_count":1`, `"result_count":2`, 1), ErrUnavailable},
		{"empty platforms", 200, strings.Replace(catalog, `"google","chat_gpt"`, "", 1), ErrUnavailable},
		{"bad market", 200, strings.Replace(catalog, "2276", "0", 1), ErrUnavailable},
		{"duplicate field", 200, strings.Replace(catalog, `"cost":0`, `"cost":1,"cost":0`, 1), ErrUnavailable},
		{"trailing value", 200, catalog + "{}", ErrUnavailable},
		{"malformed", 200, catalog[:len(catalog)-1], ErrUnavailable},
		{"oversized", 200, catalog + strings.Repeat(" ", maxBody+1-len(catalog)), ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != http.MethodGet || r.URL.String() != "https://api.dataforseo.com/v3/ai_optimization/llm_mentions/locations_and_languages" || r.Body != nil {
					t.Fatal("unexpected request destination or payload")
				}
				if _, ok := r.Context().Deadline(); !ok {
					t.Fatal("missing deadline")
				}
				if login, password, ok := r.BasicAuth(); !ok || login != "api-user" || password != "test:only" {
					t.Fatal("wrong Basic credentials")
				}
				if tc.status == 0 {
					return nil, errors.New("private provider error")
				}
				return &http.Response{
					StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body)),
					Header: http.Header{"Location": {"https://api.dataforseo.com/redirect"}},
				}, nil
			})
			if err := credentials.Check(t.Context(), transport); err != tc.want || calls != 1 {
				t.Fatal("unexpected error category or request count")
			}
		})
	}
}

func TestCredentialsRequireValidPairAndBoundCiphertext(t *testing.T) {
	t.Parallel()
	for _, pair := range [][2]string{
		{"", "value"}, {"login", ""}, {"with:colon", "value"}, {"login", " value"},
		{"login", "line\nbreak"}, {"login\x00", "value"}, {"login", "\xff"},
		{strings.Repeat("é", 129), "value"}, {"login", strings.Repeat("x", 513)},
	} {
		if _, err := NewCredentials(pair[0], pair[1]); err == nil {
			t.Fatal("accepted invalid pair")
		}
	}
	credentials, err := NewCredentials("api-user", "test:only")
	if err != nil {
		t.Fatal(err)
	}
	team, revision := uuid.New(), uuid.New()
	key := strings.Repeat("a", 32)
	ciphertext, err := credentials.Seal(key, team, revision)
	if err != nil || strings.Contains(ciphertext, credentials.login) || strings.Contains(ciphertext, credentials.password) {
		t.Fatal("expected encrypted pair")
	}
	if got, err := OpenCredentials(key, team, revision, ciphertext); err != nil || got != credentials {
		t.Fatal("round trip failed")
	}
	if _, err := credentials.Seal("short", team, revision); err == nil {
		t.Fatal("accepted short key")
	}
	for _, tc := range []struct {
		key            string
		team, revision uuid.UUID
		ciphertext     string
	}{
		{"", team, revision, ciphertext},
		{strings.Repeat("b", 32), team, revision, ciphertext},
		{key, uuid.New(), revision, ciphertext},
		{key, team, uuid.New(), ciphertext},
		{key, team, revision, ciphertext[:len(ciphertext)-2]},
	} {
		if _, err := OpenCredentials(tc.key, tc.team, tc.revision, tc.ciphertext); err == nil {
			t.Fatal("opened invalid or misplaced ciphertext")
		}
	}
}
