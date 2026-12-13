package devtool

import (
	"strings"
	"testing"
)

func TestProductionDependencies(t *testing.T) {
	if err := checkProductionDependencies("self-hosted", "standard/library\nhitkeep/server/cloud\nhitkeep/devtools\n"); err != nil {
		t.Fatalf("runtime-only dependency graph was rejected: %v", err)
	}
	for _, dependency := range []string{
		"hitkeep/devtool",
		"hitkeep/devtool/cli",
		"hitkeep/devtool/devmcp",
	} {
		for _, variant := range []string{"self-hosted", "cloud"} {
			if err := checkProductionDependencies(variant, dependency+"\n"); err == nil {
				t.Fatalf("%s accepted developer dependency %q", variant, dependency)
			}
		}
	}
	for _, dependency := range []string{
		"github.com/stripe/stripe-go/v87",
		"github.com/stripe/stripe-go/v87/webhook",
		"codeberg.org/go-pdf/fpdf",
	} {
		if err := checkProductionDependencies("cloud", dependency); err != nil {
			t.Fatal(err)
		}
		if err := checkProductionDependencies("self-hosted", "hitkeep/server\n"+dependency+"\n"); err == nil || !strings.Contains(err.Error(), dependency) {
			t.Fatalf("missing self-hosted diagnostic for %q: %v", dependency, err)
		}
	}
}

func TestBoundedCommandOutputPreservesFinalError(t *testing.T) {
	const finalError = "missing dependency: final diagnostic"
	output := []byte(strings.Repeat("go: downloading module\n", 500) + finalError)
	got := boundedCommandOutput(output)
	if len(got) > 4096 || !strings.HasSuffix(got, finalError) {
		t.Fatalf("bounded output lost final error: %q", got)
	}
	if got := boundedCommandOutput([]byte("  short diagnostic\n")); got != "short diagnostic" {
		t.Fatalf("short output = %q", got)
	}
	if got := boundedCommandOutput([]byte("token=" + strings.Repeat("private", 1000) + "\n" + finalError)); strings.Contains(got, "private") {
		t.Fatalf("bounded output exposed part of a credential: %q", got)
	}
}
