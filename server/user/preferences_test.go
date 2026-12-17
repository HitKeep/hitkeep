package user

import (
	"slices"
	"testing"

	"hitkeep/api"
)

func TestValidateUserPreferencesMetricCardOrders(t *testing.T) {
	t.Parallel()

	got, err := validateUserPreferences(api.UserPreferences{
		MetricCardOrders: map[string][]string{
			"dashboard": {"ai", "content", "acquisition"},
			"events":    {},
		},
	})
	if err != nil {
		t.Fatalf("valid metric card orders failed: %v", err)
	}
	if !slices.Equal(got.MetricCardOrders["dashboard"], []string{"ai", "content", "acquisition"}) {
		t.Fatalf("unexpected dashboard order: %v", got.MetricCardOrders["dashboard"])
	}
	if got.MetricCardOrders["events"] == nil || len(got.MetricCardOrders["events"]) != 0 {
		t.Fatalf("expected empty non-nil reset slice for events, got %+v", got.MetricCardOrders["events"])
	}

	for _, bad := range []map[string][]string{
		{"unknown-page": {"content"}},
		{"dashboard": {"Bad_ID!"}},
		{"dashboard": {"content", "content"}},
	} {
		if _, err := validateUserPreferences(api.UserPreferences{MetricCardOrders: bad}); err == nil {
			t.Fatalf("expected error for invalid metric card orders %v", bad)
		}
	}
}

func TestValidateUserPreferencesMetricCardSpans(t *testing.T) {
	t.Parallel()

	got, err := validateUserPreferences(api.UserPreferences{
		MetricCardSpans: map[string]map[string]int{
			"dashboard": {"latest-hits": 4, "content": 3, "ai": 0},
			"events":    {},
		},
	})
	if err != nil {
		t.Fatalf("valid metric card spans failed: %v", err)
	}
	if got.MetricCardSpans["dashboard"]["latest-hits"] != 4 || got.MetricCardSpans["dashboard"]["content"] != 3 {
		t.Fatalf("unexpected dashboard spans: %+v", got.MetricCardSpans["dashboard"])
	}
	if _, exists := got.MetricCardSpans["dashboard"]["ai"]; exists {
		t.Fatalf("expected span 0 to omit card from clean map, got %+v", got.MetricCardSpans["dashboard"])
	}
	if got.MetricCardSpans["events"] == nil || len(got.MetricCardSpans["events"]) != 0 {
		t.Fatalf("expected empty non-nil reset map for events, got %+v", got.MetricCardSpans["events"])
	}

	for _, bad := range []map[string]map[string]int{
		{"unknown-page": {"content": 2}},
		{"dashboard": {"Bad_ID!": 2}},
		{"dashboard": {"content": 1}},
		{"dashboard": {"content": 5}},
	} {
		if _, err := validateUserPreferences(api.UserPreferences{MetricCardSpans: bad}); err == nil {
			t.Fatalf("expected error for invalid metric card spans %v", bad)
		}
	}
}

func TestDefaultPreferencesFromHeader(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		header string
		want   string
	}{
		{
			name:   "prefers highest quality tag",
			header: "fr-CH, fr;q=0.9, en;q=0.8, de;q=0.7",
			want:   "fr",
		},
		{
			name:   "normalizes region tag to base language",
			header: "EN-us,en;q=0.9",
			want:   "en",
		},
		{
			name:   "falls back for wildcard only",
			header: "*",
			want:   defaultLocaleFallback,
		},
		{
			name:   "falls back for invalid header",
			header: "not a valid header;q=wat",
			want:   defaultLocaleFallback,
		},
		{
			name:   "falls back for empty header",
			header: "",
			want:   defaultLocaleFallback,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := defaultPreferencesFromHeader(tt.header)
			if got.DefaultLocale != tt.want {
				t.Fatalf("defaultPreferencesFromHeader(%q) = %q, want %q", tt.header, got.DefaultLocale, tt.want)
			}
		})
	}
}
