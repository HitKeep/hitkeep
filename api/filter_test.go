package api

import (
	"encoding/json/v2"
	"os"
	"testing"
)

func TestDashboardFilterCatalog(t *testing.T) {
	raw, err := os.ReadFile("../frontend/dashboard/src/app/core/analytics/filter-dimensions.json")
	if err != nil {
		t.Fatal(err)
	}
	var dimensions map[string]bool
	if err := json.Unmarshal(raw, &dimensions); err != nil {
		t.Fatal(err)
	}
	if len(dimensions) != len(HitFilterTypes()) {
		t.Fatal("filter catalog sizes differ")
	}
	for dim, text := range dimensions {
		if !FilterEqual.Allowed(dim) || !FilterNotEqual.Allowed(dim) || FilterContains.Allowed(dim) != text || FilterNotContains.Allowed(dim) != text {
			t.Errorf("dashboard operators for %s differ from API", dim)
		}
	}
}
