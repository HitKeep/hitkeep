package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	runtimeconfig "hitkeep/config"
)

func TestConfigExportWritesValidReleaseArtifacts(t *testing.T) {
	outDir := t.TempDir()
	if err := run(outDir, "v2.99.0"); err != nil {
		t.Fatal(err)
	}
	catalog, err := os.ReadFile(filepath.Join(outDir, runtimeconfig.ConfigurationCatalogFilename))
	if err != nil {
		t.Fatal(err)
	}
	example, err := os.ReadFile(filepath.Join(outDir, runtimeconfig.ConfigurationExampleFilename))
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile(filepath.Join(outDir, runtimeconfig.ConfigurationReleaseManifestFilename))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(catalog), `"release_tag": "v2.99.0"`) || !strings.Contains(string(catalog), `"release_version": "2.99.0"`) {
		t.Fatalf("catalog missing release version metadata: %s", catalog)
	}
	if err := runtimeconfig.ValidateConfigurationReleaseManifest(manifest, catalog, example); err != nil {
		t.Fatalf("manifest validation failed: %v", err)
	}
	checkedIn, err := os.ReadFile(filepath.Join("..", "..", runtimeconfig.ConfigurationExampleFilename))
	if err != nil {
		t.Fatal(err)
	}
	if string(example) != string(checkedIn) {
		t.Fatalf("exported example differs from checked-in %s", runtimeconfig.ConfigurationExampleFilename)
	}
}

func TestConfigExportHasNoDuckDBDependency(t *testing.T) {
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", "hitkeep/cmd/config-export").CombinedOutput()
	if err != nil {
		t.Fatalf("go list deps: %v\n%s", err, out)
	}
	for dep := range strings.FieldsSeq(string(out)) {
		if dep == "hitkeep/database" || strings.Contains(dep, "duckdb") {
			t.Fatalf("cmd/config-export must not depend on %s", dep)
		}
	}
}
