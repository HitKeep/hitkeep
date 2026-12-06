package devtool

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestToolchainConfigUsesCanonicalVersionFiles(t *testing.T) {
	root := initTestRepository(t)
	t.Setenv("HK_STATE_DIR", filepath.Join(t.TempDir(), "state"))
	dashboard := filepath.Join(root, "frontend", "dashboard")
	if err := os.MkdirAll(dashboard, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"go.mod":                           "module example.test\n\ngo 1.27.1\n",
		"frontend/dashboard/.node-version": "26.10.0\n",
		"frontend/dashboard/package.json":  `{"packageManager":"npm@12.1.0"}`,
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	app, err := NewApp(root)
	if err != nil {
		t.Fatal(err)
	}
	config, err := app.ToolchainConfig()
	if err != nil {
		t.Fatal(err)
	}
	if config.Go != "1.27.1" || config.Node != "26.10.0" || config.NPM != "12.1.0" {
		t.Fatalf("unexpected toolchain: %+v", config)
	}
}

func TestGoBuildConfigUsesTrimpath(t *testing.T) {
	config, err := (&App{}).GoBuildConfig("self-hosted", nil)
	if err != nil {
		t.Fatal(err)
	}
	if config.GOFLAGS != "-trimpath -tags=timetzdata" {
		t.Fatalf("Go build flags = %q, want trimpath and self-hosted tags", config.GOFLAGS)
	}
	if !slices.Equal(goBuildTagArgs(config.Tags), []string{"-trimpath", "-tags", "timetzdata"}) {
		t.Fatalf("Go build arguments = %v, want trimpath and self-hosted tags", goBuildTagArgs(config.Tags))
	}
}

func TestFrontendAuditGateIsCanonicalStaticCheck(t *testing.T) {
	gate, err := GateByID("frontend-audit")
	if err != nil {
		t.Fatal(err)
	}
	if gate.CIGroup != "frontend-static" || !slices.Equal(gate.Command, []string{"npm", "audit", "--audit-level=high", "--no-fund"}) {
		t.Fatalf("unexpected frontend audit gate: %+v", gate)
	}
}

func TestReleaseBuildRejectsUnboundedInputs(t *testing.T) {
	root := initTestRepository(t)
	t.Setenv("HK_STATE_DIR", filepath.Join(t.TempDir(), "state"))
	app, err := NewApp(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, request := range []ReleaseBuildRequest{
		{Version: "v1.0.0; touch nope", GOOS: "linux", GOARCH: "amd64"},
		{Version: "v1.0.0", GOOS: "darwin", GOARCH: "arm64"},
		{Version: "v1.0.0", GOOS: "linux", GOARCH: "386"},
	} {
		if _, err := app.BuildReleaseBinaries(context.Background(), request, io.Discard); err == nil {
			t.Fatalf("unsafe release request was accepted: %+v", request)
		}
	}
}

func TestRaceShardsAreDisjointAndComplete(t *testing.T) {
	packages := []string{
		"hitkeep/database",
		"hitkeep/database/migrations",
		"hitkeep/server",
		"hitkeep/server/admin",
		"hitkeep/cmd/hitkeep",
		"hitkeep/mailer",
	}
	selected := make([]string, 0, len(packages))
	for _, shard := range raceShardNames {
		for _, packageName := range partitionRacePackages(packages, shard) {
			if slices.Contains(selected, packageName) {
				t.Fatalf("package appears in multiple race shards: %s", packageName)
			}
			selected = append(selected, packageName)
		}
	}
	slices.Sort(selected)
	want := slices.Clone(packages)
	slices.Sort(want)
	if !slices.Equal(selected, want) {
		t.Fatalf("race shards do not cover package catalog\nwant %v\n got %v", want, selected)
	}
}

func TestTestBearingGoPackagesExcludeProductionOnlyAndFrontendDependencies(t *testing.T) {
	output := []byte(`{"ImportPath":"hitkeep/database","TestGoFiles":["store_test.go"]}
{"ImportPath":"hitkeep/server","XTestGoFiles":["server_test.go"]}
{"ImportPath":"hitkeep/config"}
{"ImportPath":"hitkeep/frontend/dashboard/node_modules/flatted/golang/pkg/flatted","TestGoFiles":["flatted_test.go"]}
`)
	got, err := testBearingGoPackages(output, "self-hosted")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"hitkeep/database", "hitkeep/server"}
	if !slices.Equal(got, want) {
		t.Fatalf("test-bearing packages = %v, want %v", got, want)
	}
}

func TestCloudTestsExcludeDeveloperAndFrontendDependencyPackages(t *testing.T) {
	packages := []string{
		"hitkeep/cmd/hitkeep",
		"hitkeep/cmd/hk",
		"hitkeep/database",
		"hitkeep/devtool",
		"hitkeep/devtool/cli",
		"hitkeep/devtool/cli",
		"hitkeep/frontend/dashboard/node_modules/flatted/golang/pkg/flatted",
		"hitkeep/analyticstools",
	}
	want := []string{"hitkeep/cmd/hitkeep", "hitkeep/database", "hitkeep/analyticstools"}
	if got := cloudTestPackages(packages); !slices.Equal(got, want) {
		t.Fatalf("cloud packages = %v, want %v", got, want)
	}
}

func TestCloudTestArgsPreservePackagesAndDeadline(t *testing.T) {
	packages := []string{"hitkeep/database", "hitkeep/server"}
	want := []string{"go", "test", "-timeout", "20m", "hitkeep/database", "hitkeep/server"}
	if got := cloudTestArgs(packages); !slices.Equal(got, want) {
		t.Fatalf("cloud test arguments = %v, want %v", got, want)
	}
}

func TestCIQAMatrixUsesCanonicalStableGateIDs(t *testing.T) {
	root := initTestRepository(t)
	t.Setenv("HK_STATE_DIR", filepath.Join(t.TempDir(), "state"))
	app, err := NewApp(root)
	if err != nil {
		t.Fatal(err)
	}
	matrix, err := app.CIQAMatrix("pr", "", "go-race")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"go-race-database", "go-race-server", "go-race-rest"}
	if !slices.Equal(matrix.GateIDs, want) {
		t.Fatalf("race matrix = %v, want %v", matrix.GateIDs, want)
	}
	if matrix.Group != "go-race" {
		t.Fatalf("matrix group = %q, want go-race", matrix.Group)
	}
}

func TestRaceTestArgsPreserveDeadlineAndBoundRestParallelism(t *testing.T) {
	for _, tc := range []struct {
		name, shard, slots, parallelFlag string
		procs                            int
		packages                         []string
	}{
		{"database", "database", "8", "", 8, []string{"hitkeep/database"}},
		{"server", "server", "8", "", 8, []string{"hitkeep/server"}},
		{"rest", "rest", "8", "-p=4", 8, []string{"hitkeep/cmd/hitkeep", "hitkeep/mailer"}},
		{"one QA slot", "rest", "1", "-p=1", 8, []string{"hitkeep/cmd/hitkeep"}},
		{"one Go processor", "rest", "8", "-p=1", 1, []string{"hitkeep/cmd/hitkeep"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HK_QA_SLOTS", tc.slots)
			previous := runtime.GOMAXPROCS(tc.procs)
			t.Cleanup(func() { runtime.GOMAXPROCS(previous) })
			want := []string{"go", "test", "-race", "-count=1", "-timeout", "20m"}
			if tc.parallelFlag != "" {
				want = append(want, tc.parallelFlag)
			}
			want = append(want, tc.packages...)
			if got := raceTestArgs(tc.shard, tc.packages); !slices.Equal(got, want) {
				t.Fatalf("race arguments = %v, want %v", got, want)
			}
		})
	}
}

func TestDefaultTenantMigrationAcceptanceIsFullProfileOnly(t *testing.T) {
	gate, err := GateByID("default-tenant-migration-acceptance")
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(gate.Profiles, "pr") || !slices.Contains(gate.Profiles, "full") {
		t.Fatalf("acceptance profiles = %v, want full only", gate.Profiles)
	}
	if !slices.Contains(gate.Command, "HITKEEP_DEFAULT_TENANT_MIGRATION_ACCEPTANCE=1") {
		t.Fatalf("acceptance command does not enable its opt-in tests: %v", gate.Command)
	}
	if !slices.Contains(gate.Command, "-timeout=25m") {
		t.Fatalf("acceptance command must allow the exhaustive cases to finish within the outer gate deadline: %v", gate.Command)
	}
}
