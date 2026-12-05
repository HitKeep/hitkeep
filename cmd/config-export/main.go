package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	runtimeconfig "hitkeep/config"
)

func main() {
	outDir := flag.String("out-dir", "", "directory to write configuration release artifacts")
	releaseTag := flag.String("release-tag", "", "optional release tag (e.g. v2.20.0) embedded in hitkeep-configuration.json")
	flag.Parse()

	if err := run(*outDir, *releaseTag); err != nil {
		fmt.Fprintf(os.Stderr, "config-export: %v\n", err)
		os.Exit(1)
	}
}

func run(outDir, releaseTag string) error {
	if strings.TrimSpace(outDir) == "" {
		return fmt.Errorf("--out-dir is required")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}

	catalogBytes, err := renderCatalogJSON(releaseTag)
	if err != nil {
		return err
	}
	exampleBytes := runtimeconfig.RenderExampleYAML()
	manifestBytes := runtimeconfig.RenderConfigurationReleaseManifest(catalogBytes, exampleBytes)

	files := map[string][]byte{
		runtimeconfig.ConfigurationCatalogFilename:         catalogBytes,
		runtimeconfig.ConfigurationExampleFilename:         exampleBytes,
		runtimeconfig.ConfigurationReleaseManifestFilename: manifestBytes,
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(outDir, name), data, 0o600); err != nil {
			return fmt.Errorf("write %s: %w", name, err)
		}
	}
	return nil
}

func renderCatalogJSON(releaseTag string) ([]byte, error) {
	base, err := json.Marshal(runtimeconfig.Catalog())
	if err != nil {
		return nil, fmt.Errorf("marshal configuration catalog: %w", err)
	}
	if strings.TrimSpace(releaseTag) == "" {
		return append(base, '\n'), nil
	}
	var payload map[string]any
	if err := json.Unmarshal(base, &payload); err != nil {
		return nil, fmt.Errorf("decode configuration catalog: %w", err)
	}
	payload["release_tag"] = releaseTag
	payload["release_version"] = strings.TrimPrefix(releaseTag, "v")
	out, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal release configuration catalog: %w", err)
	}
	return append(out, '\n'), nil
}
