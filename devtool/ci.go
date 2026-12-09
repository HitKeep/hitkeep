package devtool

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	json "hitkeep/jsonapi"
)

var releaseValuePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,99}$`)
var buildTagPattern = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
var exactToolVersionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:[-+][A-Za-z0-9.-]+)?$`)

const goTrimpathFlag = "-trimpath"

func goFlagsForTags(tags []string) string {
	return goTrimpathFlag + " -tags=" + strings.Join(tags, ",")
}

func goBuildTagArgs(tags []string) []string {
	return []string{goTrimpathFlag, "-tags", strings.Join(tags, " ")}
}

type ReleaseBuildRequest struct {
	Version string `json:"version"`
	GOOS    string `json:"goos"`
	GOARCH  string `json:"goarch"`
}

type ReleaseBuildResult struct {
	Artifacts []string `json:"artifacts"`
}

type GoBuildConfig struct {
	Variant      string   `json:"variant"`
	Tags         []string `json:"tags"`
	TagsCSV      string   `json:"tags_csv"`
	GOFLAGS      string   `json:"goflags"`
	GolangCIArgs string   `json:"golangci_args"`
}

type CIQAMatrix struct {
	Profile string   `json:"profile"`
	Prefix  string   `json:"prefix,omitempty"`
	Group   string   `json:"group,omitempty"`
	GateIDs []string `json:"gate_ids"`
}

type GoTestResult struct {
	Variant      string   `json:"variant"`
	Packages     []string `json:"packages"`
	PackageCount int      `json:"package_count"`
}

type ToolchainConfig struct {
	Go   string `json:"go"`
	Node string `json:"node"`
	NPM  string `json:"npm"`
}

func (a *App) ToolchainConfig() (ToolchainConfig, error) {
	config := ToolchainConfig{
		Go:   requiredVersion(a.workspace.Root, "go.mod", "go "),
		Node: requiredVersion(a.workspace.Root, filepath.Join("frontend", "dashboard", ".node-version"), ""),
		NPM:  requiredPackageManagerVersion(a.workspace.Root),
	}
	if config.Go == "" || config.Node == "" || config.NPM == "" {
		return ToolchainConfig{}, errors.New("repository toolchain version files are incomplete")
	}
	return config, nil
}

func (a *App) CIQAMatrix(profile, prefix, group string) (CIQAMatrix, error) {
	if !slices.Contains([]string{"pr", "full"}, profile) {
		return CIQAMatrix{}, fmt.Errorf("CI QA profile must be pr or full")
	}
	matrix := CIQAMatrix{Profile: profile, Prefix: prefix, Group: group}
	for _, gateID := range profileGateIDs(profile) {
		gate, _ := GateByID(gateID)
		if prefix != "" && !strings.HasPrefix(gateID, prefix) {
			continue
		}
		if group != "" && gate.CIGroup != group {
			continue
		}
		matrix.GateIDs = append(matrix.GateIDs, gateID)
	}
	if len(matrix.GateIDs) == 0 {
		return CIQAMatrix{}, fmt.Errorf("no %s gates match prefix %q and group %q", profile, prefix, group)
	}
	return matrix, nil
}

func (a *App) GoBuildConfig(variantID string, extraTags []string) (GoBuildConfig, error) {
	variant, err := VariantByID(variantID)
	if err != nil {
		return GoBuildConfig{}, err
	}
	for _, tag := range extraTags {
		if !buildTagPattern.MatchString(tag) {
			return GoBuildConfig{}, fmt.Errorf("invalid Go build tag %q", tag)
		}
	}
	tags := compactSorted(append(variant.BuildTags, extraTags...))
	csv := strings.Join(tags, ",")
	return GoBuildConfig{Variant: variant.ID, Tags: tags, TagsCSV: csv, GOFLAGS: goFlagsForTags(tags), GolangCIArgs: "--build-tags=" + csv}, nil
}

func (a *App) RunRaceShard(ctx context.Context, shard string, writer io.Writer) (RaceShardResult, error) {
	if !slices.Contains(raceShardNames, shard) {
		return RaceShardResult{}, fmt.Errorf("unknown race shard %q", shard)
	}
	common, _ := VariantByID("self-hosted")
	packages, err := a.listGoPackages(ctx, common)
	if err != nil {
		return RaceShardResult{}, err
	}
	packages = partitionRacePackages(packages, shard)
	result := RaceShardResult{Shard: shard, Packages: packages, PackageCount: len(packages)}
	if len(packages) == 0 {
		return result, fmt.Errorf("race shard %q selected no packages", shard)
	}
	args := raceTestArgs(shard, packages)
	if err := a.runCommand(ctx, writer, commandSpec{Args: args, Env: []string{"GOFLAGS=" + goFlagsForTags(common.BuildTags)}, Display: fmt.Sprintf("go test -race [%s shard: %d packages]", shard, len(packages))}); err != nil {
		return result, err
	}
	return result, nil
}

func raceTestArgs(shard string, packages []string) []string {
	// Keep the package timeout below the enclosing 30-minute gate timeout so a
	// genuine hang still emits a Go stack dump while normal slower race runs are
	// not constrained by Go's 10-minute default.
	args := []string{"go", "test", "-race", "-count=1", "-timeout", "20m"}
	if shard == "rest" {
		// Give race-instrumented application startup CPU headroom without stalling on 4+ core hosts.
		args = append(args, "-p="+strconv.Itoa(min(4, maxParallelism(), runtime.GOMAXPROCS(0))))
	}
	return append(args, packages...)
}

func (a *App) RunCloudTests(ctx context.Context, writer io.Writer) (GoTestResult, error) {
	cloud, _ := VariantByID("cloud")
	packages, err := a.listGoPackages(ctx, cloud)
	if err != nil {
		return GoTestResult{Variant: cloud.ID}, err
	}
	packages = cloudTestPackages(packages)
	result := GoTestResult{Variant: cloud.ID, Packages: packages, PackageCount: len(packages)}
	if len(packages) == 0 {
		return result, errors.New("cloud test selected no repository packages")
	}
	args := cloudTestArgs(packages)
	environment := []string{"GOFLAGS=" + goFlagsForTags(cloud.BuildTags)}
	if err := a.runCommand(ctx, writer, commandSpec{Args: args, Env: environment, Display: fmt.Sprintf("go test [cloud variant: %d repository packages]", len(packages))}); err != nil {
		return result, err
	}
	return result, nil
}

func cloudTestArgs(packages []string) []string {
	// The database suite can exceed Go's default 10 minutes inside the 30-minute gate.
	return append([]string{"go", "test", "-timeout", "20m"}, packages...)
}

func (a *App) listGoPackages(ctx context.Context, variant Variant) ([]string, error) {
	list := exec.CommandContext(ctx, a.commandExecutable("go"), "list", "-json", "./...") //nolint:gosec // fixed managed executable and arguments
	list.Dir = a.workspace.Root
	list.Env = a.commandEnvironment([]string{"GOFLAGS=" + goFlagsForTags(variant.BuildTags)})
	lease, err := a.leaseCommandCache(list)
	if err != nil {
		return nil, err
	}
	output, err := list.Output()
	_ = lease.Close()
	if err != nil {
		return nil, fmt.Errorf("list %s Go packages: %w", variant.ID, err)
	}
	return testBearingGoPackages(output, variant.ID)
}

type goPackageJSON struct {
	ImportPath   string   `json:"ImportPath"`
	TestGoFiles  []string `json:"TestGoFiles"`
	XTestGoFiles []string `json:"XTestGoFiles"`
}

func testBearingGoPackages(output []byte, variantID string) ([]string, error) {
	decoder := jsontext.NewDecoder(bytes.NewReader(output))
	packages := make([]string, 0)
	for {
		var packageInfo goPackageJSON
		if err := json.UnmarshalDecode(decoder, &packageInfo); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("decode %s Go package list: %w", variantID, err)
		}
		if packageInfo.ImportPath == "" || strings.Contains(packageInfo.ImportPath, "/node_modules/") || len(packageInfo.TestGoFiles)+len(packageInfo.XTestGoFiles) == 0 {
			continue
		}
		packages = append(packages, packageInfo.ImportPath)
	}
	return compactSorted(packages), nil
}

func cloudTestPackages(packages []string) []string {
	selected := make([]string, 0, len(packages))
	for _, packageName := range packages {
		if strings.Contains(packageName, "/node_modules/") || packageName == "hitkeep/cmd/hk" || isDeveloperPackage(packageName) {
			continue
		}
		selected = append(selected, packageName)
	}
	return selected
}

func partitionRacePackages(packages []string, shard string) []string {
	var selected []string
	for _, packageName := range packages {
		selectedShard := "rest"
		for candidate, prefixes := range raceShardPrefixes {
			for _, prefix := range prefixes {
				if packageName == prefix || strings.HasPrefix(packageName, prefix+"/") {
					selectedShard = candidate
					break
				}
			}
			if selectedShard == candidate {
				break
			}
		}
		if selectedShard == shard {
			selected = append(selected, packageName)
		}
	}
	slices.Sort(selected)
	return selected
}

func (a *App) BuildReleaseBinaries(ctx context.Context, request ReleaseBuildRequest, writer io.Writer) (ReleaseBuildResult, error) {
	if !releaseValuePattern.MatchString(request.Version) {
		return ReleaseBuildResult{}, fmt.Errorf("invalid release version %q", request.Version)
	}
	if request.GOOS != "linux" {
		return ReleaseBuildResult{}, fmt.Errorf("unsupported release GOOS %q", request.GOOS)
	}
	if !slices.Contains([]string{"amd64", "arm64"}, request.GOARCH) {
		return ReleaseBuildResult{}, fmt.Errorf("unsupported release GOARCH %q", request.GOARCH)
	}
	if err := a.runCommand(ctx, writer, commandSpec{Args: []string{"go", "run", "./duckdbextensions/update", "-check"}}); err != nil {
		return ReleaseBuildResult{}, err
	}
	if err := a.ValidateProductionBoundary(ctx); err != nil {
		return ReleaseBuildResult{}, err
	}
	builds := []struct {
		id       string
		artifact string
	}{
		{id: "self-hosted", artifact: filepath.Join(a.workspace.Root, "hitkeep-linux-"+request.GOARCH)},
		{id: "cloud", artifact: filepath.Join(a.workspace.Root, "hitkeep-cloud-linux-"+request.GOARCH)},
	}
	environment := []string{
		"CGO_ENABLED=1",
		"GOOS=" + request.GOOS,
		"GOARCH=" + request.GOARCH,
		"HITKEEP_VERSION=" + request.Version,
	}
	artifacts := make([]string, 0, len(builds))
	goreleaserArgsPrefix := []string{"go", "run", "github.com/goreleaser/goreleaser/v2@v" + ToolVersion("goreleaser")}
	if goreleaserPath, lookErr := exec.LookPath("goreleaser"); lookErr == nil && goreleaserPath != "" {
		goreleaserArgsPrefix = []string{goreleaserPath}
	}
	for _, build := range builds {
		args := append(slices.Clone(goreleaserArgsPrefix),
			"build", "--config", ".goreleaser.yaml", "--snapshot", "--clean", "--single-target",
			"--id", build.id, "--output", build.artifact,
		)
		if err := a.runCommand(ctx, writer, commandSpec{Args: args, Env: environment}); err != nil {
			return ReleaseBuildResult{}, err
		}
		artifacts = append(artifacts, build.artifact)
	}
	return ReleaseBuildResult{Artifacts: artifacts}, nil
}
