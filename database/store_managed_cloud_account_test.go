package database

import (
	"strings"
	"testing"
)

func TestNormalizeAvouchClickID(t *testing.T) {
	for _, valid := range []string{"A", "Abc0._~-z9", strings.Repeat("a", 200)} {
		if got := NormalizeAvouchClickID(valid); got != valid {
			t.Errorf("NormalizeAvouchClickID(%q) = %q", valid, got)
		}
	}
	for _, invalid := range []string{"", " spaced", "internal space", "ends\n", "a/b", "a%b", "é", strings.Repeat("a", 201)} {
		if got := NormalizeAvouchClickID(invalid); got != "" {
			t.Errorf("NormalizeAvouchClickID(%q) = %q, want empty", invalid, got)
		}
	}
}
