package dataforseo

import (
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestMarketsKeepPlatformsScopedToLanguageAndLocation(t *testing.T) {
	t.Parallel()
	const body = `{"status_code":20000,"cost":0,"tasks_count":1,"tasks_error":0,"tasks":[{
		"status_code":20000,"cost":0,"result_count":3,"result":[
			{"location_code":2840,"location_name":" United States ","available_languages":[
				{"language_code":"en","available_platforms":["google","chat_gpt"]},
				{"language_code":"es","available_platforms":["chat_gpt","unknown"]},
				{"language_code":"fr","available_platforms":["unknown"]}]},
			{"location_code":2158,"location_name":"Taiwan","available_languages":[
				{"language_code":"zh-TW","available_platforms":["google"]}]},
			{"location_code":2032,"location_name":"Argentina","available_languages":[
				{"language_code":"es","available_platforms":["google"]}]}
		]}]}`
	credentials, err := NewCredentials("fixture", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	got, err := credentials.Markets(t.Context(), roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != http.MethodGet || r.URL.String() != marketsURL || r.Body != nil || len(r.Header) != 2 {
			t.Fatal("unexpected market request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	want := []Market{
		{2840, "United States", "en", []string{"google", "chat_gpt"}},
		{2840, "United States", "es", []string{"chat_gpt"}},
		{2158, "Taiwan", "zh-TW", []string{"google"}},
		{2032, "Argentina", "es", []string{"google"}},
	}
	if err != nil || calls != 1 || !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected markets or request count: %v, %v, %d", got, err, calls)
	}
}

func TestMarketsRejectMalformedOrAmbiguousChoices(t *testing.T) {
	t.Parallel()
	credentials, err := NewCredentials("fixture", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	const language = `{"language_code":"de","available_platforms":["google"]}`
	const location = `{"location_code":2276,"location_name":"Germany","available_languages":[` + language + `]}`
	const body = `{"status_code":20000,"cost":0,"tasks_count":1,"tasks_error":0,"tasks":[{
		"status_code":20000,"cost":0,"result_count":1,"result":[` + location + `] }]}`
	for _, tc := range []struct{ name, old, replacement string }{
		{"missing name", `"location_name":"Germany",`, ""},
		{"empty name", "Germany", "  "},
		{"unbounded name", "Germany", strings.Repeat("a", 81)},
		{"markup", "Germany", "<tag>"},
		{"control", "Germany", `G\nermany`},
		{"oversized ID", "2276", "2147483648"},
		{"fractional ID", "2276", "22.76"},
		{"language name", `"de"`, `"German"`},
		{"bad language", `"de"`, `"zz"`},
		{"invalid region", `"de"`, `"de-ZZ"`},
		{"ambiguous tag", `"de"`, `"de-DE-x"`},
		{"unknown platforms only", "google", "other"},
		{"duplicate platform", `"google"`, `"google","google"`},
		{"duplicate language", language, language + "," + language},
		{"duplicate location", `"result_count":1,"result":[` + location, `"result_count":2,"result":[` + location + "," + location},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := strings.Replace(body, tc.old, tc.replacement, 1)
			got, err := credentials.Markets(t.Context(), roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
			}))
			if err != ErrUnavailable || got != nil {
				t.Fatal("malformed catalog produced choices or provider details")
			}
		})
	}
}
