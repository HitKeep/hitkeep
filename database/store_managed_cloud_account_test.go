package database

import (
	"strings"
	"testing"
)

func TestNormalizeCampaignClickID(t *testing.T) {
	t.Parallel()
	for _, valid := range []string{"A", "Abc0._~-z9", strings.Repeat("a", 200)} {
		if got := NormalizeCampaignClickID(valid); got != valid {
			t.Errorf("NormalizeCampaignClickID(%q) = %q", valid, got)
		}
	}
	for _, invalid := range []string{"", " spaced", "internal space", "ends\n", "a/b", "a%b", "é", strings.Repeat("a", 201)} {
		if got := NormalizeCampaignClickID(invalid); got != "" {
			t.Errorf("NormalizeCampaignClickID(%q) = %q, want empty", invalid, got)
		}
	}
}
