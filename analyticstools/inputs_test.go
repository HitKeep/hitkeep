package analyticstools

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"hitkeep/server/filterparams"
)

func TestParseFiltersPreservesNetworkAndAIDimensions(t *testing.T) {
	inputs := []FilterInput{
		{Type: "city", Value: "Mountain View"},
		{Type: "provider", Value: "Google LLC"},
		{Type: "asn", Value: "AS15169 Google LLC"},
		{Type: "ai_bot", Value: "GPTBot"},
		{Type: "ai_bot_category", Value: "ai_training_crawler"},
		{Type: "ai_source", Value: "ChatGPT"},
	}
	got, err := parseFilters(inputs)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(inputs) {
		t.Fatalf("got %d filters, want %d", len(got), len(inputs))
	}
	for i, input := range inputs {
		if got[i].Type != input.Type || got[i].Value != input.Value {
			t.Errorf("filter %d: got %+v, want %+v", i, got[i], input)
		}
	}
}

// TestFilterAllowlistDerivesFromCanonicalSet pins the deliberate
// differences between the REST filter set and the tool one. A new canonical filter
// type reaches the tools automatically; dropping it needs an explicit exclusion.
func TestFilterAllowlistDerivesFromCanonicalSet(t *testing.T) {
	canonical := filterparams.AllowedHitFilterTypes()
	want := make([]string, 0, len(canonical))
	for _, filterType := range canonical {
		if filterType == "qr_code_id" {
			continue
		}
		want = append(want, filterType)
	}

	if !slices.Equal(FilterTypes, want) {
		t.Fatalf("tool filter allowlist drifted\nwant %v\n got %v", want, FilterTypes)
	}
	if slices.Contains(FilterTypes, "qr_code_id") {
		t.Fatal("qr_code_id is a dashboard-only drill-down and must stay off the tool surface")
	}
}

// TestFilterInputSchemaDocumentsAllowedFilterTypes keeps the jsonschema doc
// string honest: struct tags are compile-time constants, so the only way to stop
// them drifting from the derived allowlist is to fail CI when they do.
func TestFilterInputSchemaDocumentsAllowedFilterTypes(t *testing.T) {
	field, ok := reflect.TypeFor[FilterInput]().FieldByName("Type")
	if !ok {
		t.Fatal("FilterInput has no Type field")
	}

	const prefix = "Filter type: "
	doc := field.Tag.Get("jsonschema")
	if !strings.HasPrefix(doc, prefix) {
		t.Fatalf("unexpected filter type doc string %q", doc)
	}

	listed := strings.Split(strings.TrimSuffix(strings.TrimPrefix(doc, prefix), "."), ",")
	for i, entry := range listed {
		listed[i] = strings.TrimPrefix(strings.TrimSpace(entry), "or ")
	}
	slices.Sort(listed)

	want := slices.Clone(FilterTypes)
	slices.Sort(want)
	if !slices.Equal(listed, want) {
		t.Fatalf("FilterInput doc string drifted from the allowlist\nwant %v\n got %v", want, listed)
	}
}

func TestToolFiltersValidateOperatorsAndQRExclusion(t *testing.T) {
	for _, input := range []FilterInput{{Type: "country", Operator: "contains", Value: "DE"}, {Type: "path", Operator: "unknown", Value: "A"}, {Type: "qr_code_id", Value: "0"}} {
		if _, err := parseFilters([]FilterInput{input}); err == nil {
			t.Errorf("accepted %+v", input)
		}
	}
	rules, err := parseFilters([]FilterInput{{Type: "path", Operator: "contains", Value: "/city/"}, {Type: "path", Operator: "not_contains", Value: "preview"}})
	if err != nil || len(rules) != 2 || rules[0].Operator != "contains" || rules[1].Operator != "not_contains" {
		t.Fatalf("rules=%+v, err=%v", rules, err)
	}
}
