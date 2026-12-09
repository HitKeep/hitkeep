package devtool

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestCachePruneIsDryRunFirstAndManaged(t *testing.T) {
	workspace := t.TempDir()
	if output, err := exec.CommandContext(t.Context(), "git", "init", "--quiet", workspace).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, output)
	}
	stateRoot := filepath.Join(t.TempDir(), "state")
	t.Setenv("HK_STATE_DIR", stateRoot)
	app, err := NewApp(workspace)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	snapshot := filepath.Join(stateRoot, "shared", "frontend", "old-snapshot")
	if err := os.MkdirAll(snapshot, 0o700); err != nil {
		t.Fatal(err)
	}
	content := filepath.Join(snapshot, ".complete")
	if err := os.WriteFile(content, []byte("old-snapshot\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bootstrapCache := filepath.Join(stateRoot, "bootstrap", "go-build")
	unrelatedBootstrapPath := filepath.Join(stateRoot, "bootstrap", "keep")
	if err := os.MkdirAll(bootstrapCache, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(unrelatedBootstrapPath, 0o700); err != nil {
		t.Fatal(err)
	}
	bootstrapContent := filepath.Join(bootstrapCache, "old-build")
	if err := os.WriteFile(bootstrapContent, []byte("old-build\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	for _, path := range []string{content, snapshot, bootstrapContent, bootstrapCache} {
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}

	report, err := app.CacheStatus()
	if err != nil {
		t.Fatal(err)
	}
	listed := false
	for _, entry := range report.Entries {
		if entry.Path == bootstrapCache {
			if entry.Kind != "bootstrap-cache" || !entry.Prunable {
				t.Fatalf("unexpected bootstrap cache status: %+v", entry)
			}
			listed = true
		}
	}
	if !listed {
		t.Fatalf("bootstrap cache is not reported: %+v", report.Entries)
	}

	preview, err := app.PruneCache(24*time.Hour, false)
	if err != nil {
		t.Fatal(err)
	}
	if !preview.DryRun || len(preview.Candidates) != 2 {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	for _, path := range []string{snapshot, bootstrapCache} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("dry run removed cache: %v", err)
		}
	}

	applied, err := app.PruneCache(24*time.Hour, true)
	if err != nil {
		t.Fatal(err)
	}
	if applied.DryRun || len(applied.Removed) != 2 {
		t.Fatalf("unexpected prune result: %+v", applied)
	}
	for _, path := range []string{snapshot, bootstrapCache} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s remains: %v", path, err)
		}
	}
	for _, path := range []string{filepath.Dir(bootstrapCache), unrelatedBootstrapPath, workspace} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("cache prune affected unrelated path: %v", err)
		}
	}
}

func TestCachePruneRechecksFrontendSnapshotUseAfterLock(t *testing.T) {
	workspace := initTestRepository(t)
	stateRoot := filepath.Join(t.TempDir(), "state")
	t.Setenv("HK_STATE_DIR", stateRoot)
	app, err := NewApp(workspace)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	snapshot := filepath.Join(stateRoot, "shared", "frontend", "newly-linked")
	if err := os.MkdirAll(filepath.Join(snapshot, "node_modules"), 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(snapshot, ".complete")
	if err := os.WriteFile(marker, []byte("newly-linked\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(marker, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(snapshot, "node_modules"), old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(snapshot, old, old); err != nil {
		t.Fatal(err)
	}
	report, err := app.CacheStatus()
	if err != nil {
		t.Fatal(err)
	}
	dashboard := filepath.Join(workspace, "frontend", "dashboard")
	if err := os.MkdirAll(dashboard, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(workspace, "deps")
	if err := os.Symlink(filepath.Join(snapshot, "node_modules"), alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(alias, filepath.Join(dashboard, "node_modules")); err != nil {
		t.Fatal(err)
	}

	result, err := app.pruneCacheReport(report, 24*time.Hour, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Removed) != 0 {
		t.Fatalf("newly linked snapshot was removed: %+v", result.Removed)
	}
	if _, err := os.Stat(snapshot); err != nil {
		t.Fatalf("newly linked snapshot is missing: %v", err)
	}
}

func TestPrunePreservesUnknownWorkspaceOwners(t *testing.T) {
	state := t.TempDir()
	t.Setenv("HK_STATE_DIR", state)
	workspace := initTestRepository(t)
	writeTestToolchainConfig(t, workspace)
	app, err := NewApp(workspace)
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(state, "workspaces", "other")
	paths, err := app.managedToolchainPaths()
	if err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(state, "shared", "frontend", "unlinked")
	toolchain := filepath.Join(paths.Root, "toolchains", "go-stale-"+paths.Platform)
	for _, path := range []string{snapshot, toolchain, other} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", t.TempDir())
	for _, lease := range []string{"", "{", "{}"} {
		if lease != "" {
			if err := os.WriteFile(filepath.Join(other, "workspace.json"), []byte(lease), 0600); err != nil {
				t.Fatal(err)
			}
		}
		report, err := app.CacheStatus()
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range report.Entries {
			if (entry.Path == other || entry.Path == snapshot || entry.Path == toolchain) && !entry.InUse {
				t.Errorf("lease %q left %s unprotected", lease, entry.Path)
			}
		}
	}
}

func TestCacheStatusAndPruneDockerComposeCacheVolumes(t *testing.T) {
	workspace := initTestRepository(t)
	stateRoot := filepath.Join(t.TempDir(), "state")
	t.Setenv("HK_STATE_DIR", stateRoot)
	app, err := NewApp(workspace)
	if err != nil {
		t.Fatal(err)
	}

	bin := t.TempDir()
	removed := filepath.Join(t.TempDir(), "removed")
	state := filepath.Join(t.TempDir(), "docker-state")
	if err := os.WriteFile(state, []byte("dangling\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	docker := filepath.Join(bin, "docker")
	script := strings.ReplaceAll(`#!/bin/sh
case "$1:$2" in
volume:ls)
	case " $* " in
	*" dangling=true "*" label=com.docker.compose.project "*) ;;
	*) exit 1 ;;
	esac
	if [ "$(cat "$HK_DOCKER_CACHE_STATE")" = linked ]; then
		exit 0
	fi
	printf '%s\n' stale-go-build current-go-mod data-volume archive-volume foreign-go-mod unlabeled
	;;
volume:inspect)
	cat <<'JSON'
{"Name":"stale-go-build","CreatedAt":"2020-01-01T00:00:00Z","Labels":{"com.docker.compose.project":"hitkeep-deadbeef","com.docker.compose.volume":"hitkeep-dev-go-build"}}
{"Name":"current-go-mod","CreatedAt":"2020-01-01T00:00:00Z","Labels":{"com.docker.compose.project":"CURRENT_PROJECT","com.docker.compose.volume":"hitkeep-dev-go-mod"}}
{"Name":"data-volume","CreatedAt":"2020-01-01T00:00:00Z","Labels":{"com.docker.compose.project":"hitkeep-deadbeef","com.docker.compose.volume":"hitkeep-dev-data"}}
{"Name":"archive-volume","CreatedAt":"2020-01-01T00:00:00Z","Labels":{"com.docker.compose.project":"hitkeep-deadbeef","com.docker.compose.volume":"hitkeep-dev-archive"}}
{"Name":"foreign-go-mod","CreatedAt":"2020-01-01T00:00:00Z","Labels":{"com.docker.compose.project":"other-project","com.docker.compose.volume":"hitkeep-dev-go-mod"}}
{"Name":"unlabeled","CreatedAt":"2020-01-01T00:00:00Z","Labels":{}}
JSON
	;;
volume:rm)
	printf '%s\n' "$3" >> "$HK_DOCKER_CACHE_REMOVED"
	printf '%s\n' "$3"
	;;
esac
`, "CURRENT_PROJECT", app.workspace.ComposeProject)
	if err := os.WriteFile(docker, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HK_DOCKER_CACHE_REMOVED", removed)
	t.Setenv("HK_DOCKER_CACHE_STATE", state)

	report, err := app.CacheStatus()
	if err != nil {
		t.Fatal(err)
	}
	var dockerEntries []CacheEntry
	for _, entry := range report.Entries {
		if entry.Kind == dockerComposeCacheKind {
			dockerEntries = append(dockerEntries, entry)
		}
	}
	if len(dockerEntries) != 1 || dockerEntries[0].Key != "stale-go-build" || !dockerEntries[0].Prunable || dockerEntries[0].InUse || dockerEntries[0].Bytes != 0 {
		t.Fatalf("unexpected Docker cache entries: %+v", dockerEntries)
	}

	preview, err := app.PruneCache(time.Hour, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Candidates) != 1 || preview.Candidates[0].Key != "stale-go-build" {
		t.Fatalf("unexpected Docker cache preview: %+v", preview)
	}
	if _, err := os.Stat(removed); !os.IsNotExist(err) {
		t.Fatalf("dry run removed Docker volume: %v", err)
	}

	applied, err := app.PruneCache(time.Hour, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied.Removed) != 1 || applied.Removed[0].Key != "stale-go-build" {
		t.Fatalf("unexpected Docker cache prune: %+v", applied)
	}
	contents, err := os.ReadFile(removed)
	if err != nil {
		t.Fatal(err)
	}
	if string(contents) != "stale-go-build\n" {
		t.Fatalf("unexpected Docker volume removal: %q", contents)
	}

	recheckReport, err := app.CacheStatus()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(state, []byte("linked\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	skipped, err := app.pruneCacheReport(recheckReport, time.Hour, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(skipped.Removed) != 0 {
		t.Fatalf("newly linked Docker volume was removed: %+v", skipped.Removed)
	}
	contents, err = os.ReadFile(removed)
	if err != nil {
		t.Fatal(err)
	}
	if string(contents) != "stale-go-build\n" {
		t.Fatalf("linked Docker volume was removed: %q", contents)
	}
}

func TestDockerComposeCacheRole(t *testing.T) {
	for _, test := range []struct {
		role string
		want bool
	}{
		{role: "go-build", want: true},
		{role: "hitkeep-dev-go-build", want: true},
		{role: "hitkeep-dev-data", want: false},
		{role: "hitkeep-dev-archive", want: false},
	} {
		if got := isDockerComposeCacheRole(test.role); got != test.want {
			t.Errorf("isDockerComposeCacheRole(%q) = %t, want %t", test.role, got, test.want)
		}
	}
}

func TestCacheStatusIgnoresUnavailableDocker(t *testing.T) {
	workspace := initTestRepository(t)
	stateRoot := filepath.Join(t.TempDir(), "state")
	t.Setenv("HK_STATE_DIR", stateRoot)
	app, err := NewApp(workspace)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := app.CacheStatus(); err != nil {
		t.Fatalf("cache status should stay available without Docker: %v", err)
	}
}

func TestCacheStatusKeepsCurrentManagedToolchains(t *testing.T) {
	workspace := initTestRepository(t)
	writeTestToolchainConfig(t, workspace)
	stateRoot := filepath.Join(t.TempDir(), "state")
	t.Setenv("HK_STATE_DIR", stateRoot)
	app, err := NewApp(workspace)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := app.managedToolchainPaths()
	if err != nil {
		t.Fatal(err)
	}
	oldToolchain := filepath.Join(paths.Root, "toolchains", "go-0.0.1-"+paths.Platform)
	for _, path := range []string{paths.GoRoot, paths.NodeRoot, oldToolchain} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", t.TempDir())
	report, err := app.CacheStatus()
	if err != nil {
		t.Fatal(err)
	}
	statuses := map[string]CacheEntry{}
	for _, entry := range report.Entries {
		if entry.Kind == "managed-toolchain" {
			statuses[entry.Path] = entry
		}
	}
	for _, current := range []string{paths.GoRoot, paths.NodeRoot} {
		entry, ok := statuses[current]
		if !ok || !entry.InUse || entry.Prunable {
			t.Fatalf("current managed toolchain is not retained: %+v", entry)
		}
	}
	if entry := statuses[oldToolchain]; entry.InUse || !entry.Prunable {
		t.Fatalf("old managed toolchain is not prunable: %+v", entry)
	}
}

func TestDailyCacheMaintenance(t *testing.T) {
	root := initTestRepository(t)
	writeTestToolchainConfig(t, root)
	state := t.TempDir()
	t.Setenv("HK_STATE_DIR", state)
	app, err := NewApp(root)
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-40 * 24 * time.Hour)
	stale := filepath.Join(state, "workspaces", "retired")
	goneRoot := filepath.Join(t.TempDir(), "gone")
	if err := writeJSONAtomic(filepath.Join(stale, "workspace.json"), Workspace{Root: goneRoot}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(stale, past, past); err != nil {
		t.Fatal(err)
	}
	busy := filepath.Join(state, "workspaces", "busy")
	if err := writeJSONAtomic(filepath.Join(busy, "workspace.json"), Workspace{Root: goneRoot}); err != nil {
		t.Fatal(err)
	}
	if err := writeJSONAtomic(filepath.Join(busy, "runs", "active.json"), Run{Status: "running", Request: RunRequest{Kind: "qa"}, PID: os.Getpid()}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(busy, past, past); err != nil {
		t.Fatal(err)
	}
	lock, err := lockStateRoot(state, "cache-prune")
	if err != nil {
		t.Fatal(err)
	}
	app.maintainCache()
	unlockStateRoot(lock)
	for _, path := range []string{stale, busy} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	app.maintainCache()
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("retired workspace remains: %v", err)
	}
	if _, err := os.Stat(busy); err != nil {
		t.Fatal(err)
	}
	if err := writeJSONAtomic(filepath.Join(stale, "workspace.json"), Workspace{Root: goneRoot}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(stale, past, past); err != nil {
		t.Fatal(err)
	}
	app.maintainCache()
	if _, err := os.Stat(stale); err != nil {
		t.Fatalf("maintenance was not throttled: %v", err)
	}
	future := time.Now().Add(48 * time.Hour)
	partial := filepath.Join(state, "workspaces", "1234567890abcdef.prune-1")
	if err := os.Mkdir(partial, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(partial, past, past); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(state, ".last-cache-maintenance"), future, future); err != nil {
		t.Fatal(err)
	}
	app.maintainCache()
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("future marker suspended maintenance: %v", err)
	}
	if _, err := os.Stat(partial); !os.IsNotExist(err) {
		t.Fatalf("interrupted retirement was not completed: %v", err)
	}
}

func TestGoBuildCacheTrimHonorsReadersAndKeepsHotEntries(t *testing.T) {
	app, _ := prepareFinalizationRun(t)
	root := filepath.Dir(filepath.Dir(app.workspace.StateDir))
	dir := filepath.Join(root, "shared", "go-build", "ab")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	oldFile, hotFile := filepath.Join(dir, "abc-d"), filepath.Join(dir, "abd-a")
	if err := os.WriteFile(oldFile, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(oldFile, goBuildCacheLimit+1); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(oldFile, past, past); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hotFile, []byte("in use"), 0600); err != nil {
		t.Fatal(err)
	}
	// The fixture starts with an active run. Terminate it to test standalone readers.
	if err := app.writeRun(Run{ID: "finalization", Request: RunRequest{Kind: "setup"}, Status: "passed"}); err != nil {
		t.Fatal(err)
	}
	report, err := app.CacheStatus()
	if err != nil {
		t.Fatal(err)
	}
	preview, err := app.PruneCache(defaultCacheMaxAge, false)
	if err != nil || preview.CandidateBytes != goBuildCacheLimit+1 || len(preview.Candidates) != 1 {
		t.Fatalf("preview = %+v, %v", preview, err)
	}
	lease, err := app.cacheUseLock()
	if err != nil {
		t.Fatal(err)
	}
	res, err := app.pruneCacheReport(report, defaultCacheMaxAge, true)
	lease.Close()
	if err != nil || len(res.Removed) != 0 {
		t.Fatalf("busy prune = %+v, %v", res, err)
	}
	if _, err := os.Stat(oldFile); err != nil {
		t.Fatal(err)
	}
	slot, err := lockStateRoot(filepath.Join(root, "scheduler"), "slot-00")
	if err != nil {
		t.Fatal(err)
	}
	blocked, err := app.pruneCacheReport(report, defaultCacheMaxAge, true)
	unlockStateRoot(slot)
	if err != nil || len(blocked.Removed) != 0 {
		t.Fatalf("legacy scheduler slot: %+v, %v", blocked, err)
	}
	app.maintainCache()
	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Fatalf("oversized cache remains: %v", err)
	}
	if _, err := os.Stat(hotFile); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldFile, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(oldFile, goBuildCacheLimit+1); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(oldFile, past, past); err != nil {
		t.Fatal(err)
	}
	applied, err := app.PruneCache(defaultCacheMaxAge, true)
	if err != nil || applied.RemovedBytes != preview.CandidateBytes {
		t.Fatalf("manual trim: %+v, %v", applied, err)
	}
}

func TestPruneProtectsBootstrapAndRunningBinary(t *testing.T) {
	app, _ := prepareFinalizationRun(t)
	root := filepath.Dir(filepath.Dir(app.workspace.StateDir))
	for _, dir := range []string{"bin", "bootstrap/go-mod"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-48 * time.Hour)
	path := filepath.Join(root, "bin", "hk-0")
	for _, name := range []string{"hk-0", "hk-1", "hk-2", "hk-3"} {
		if err := os.WriteFile(filepath.Join(root, "bin", name), nil, 0700); err != nil {
			t.Fatal(err)
		}
	}
	mod := filepath.Join(root, "bootstrap", "go-mod")
	for _, p := range []string{mod, path} {
		if err := os.Chtimes(p, past, past); err != nil {
			t.Fatal(err)
		}
	}
	report, err := app.CacheStatus()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{root, path} {
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH); err != nil {
			t.Fatal(err)
		}
	}
	res, err := app.pruneCacheReport(report, time.Hour, true)
	if err != nil || len(res.Removed) > 0 {
		t.Fatalf("busy prune = %+v, %v", res, err)
	}
	for _, p := range []string{mod, path} {
		if _, err := os.Stat(p); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMaintenancePreservesToolchainsPinnedByOtherWorktrees(t *testing.T) {
	if os.Getenv("HK_TEST_LEGACY_EXECUTABLE") == "1" {
		fmt.Fprintln(os.Stdout, "ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	state := t.TempDir()
	t.Setenv("HK_STATE_DIR", state)
	first, second := initTestRepository(t), initTestRepository(t)
	for _, p := range []string{first, second} {
		writeTestToolchainConfig(t, p)
	}
	if err := os.WriteFile(filepath.Join(second, "go.mod"), []byte("module fixture\ngo 1.55.1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	app, err := NewApp(first)
	if err != nil {
		t.Fatal(err)
	}
	other, err := NewApp(second)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := other.managedToolchainPaths()
	if err != nil {
		t.Fatal(err)
	}
	unpinned := filepath.Join(paths.Root, "toolchains", "go-0.1.0-"+paths.Platform)
	bin := filepath.Join(state, "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-48 * time.Hour)
	retiredBinary := filepath.Join(bin, "hk-0")
	for _, name := range []string{"hk-0", "hk-1", "hk-2", "hk-3"} {
		if err := os.WriteFile(filepath.Join(bin, name), nil, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{unpinned, paths.GoRoot} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// A pre-lease launcher can still have an old binary running.
	live := filepath.Join(bin, "hk-legacy")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(live, raw, 0700); err != nil {
		t.Fatal(err)
	}
	process := exec.CommandContext(t.Context(), live, "-test.run=^TestMaintenancePreservesToolchainsPinnedByOtherWorktrees$")
	process.Env = append(os.Environ(), "HK_TEST_LEGACY_EXECUTABLE=1")
	in, err := process.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := process.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close(); _ = process.Wait() })
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("legacy process startup: %q, %v", line, err)
	}
	for _, p := range []string{unpinned, paths.GoRoot, retiredBinary, live} {
		if err := os.Chtimes(p, past, past); err != nil {
			t.Fatal(err)
		}
	}
	app.maintainCache()
	for _, p := range []string{unpinned, retiredBinary} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s remains: %v", p, err)
		}
	}
	for _, p := range []string{live, paths.GoRoot, filepath.Join(bin, "hk-1"), other.workspace.StateDir} {
		if _, err := os.Stat(p); err != nil {
			t.Error(err)
		}
	}
}
