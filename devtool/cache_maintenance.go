package devtool

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	json "hitkeep/jsonapi"
)

const goBuildCacheLimit = 5 << 30
const cacheMaintenanceInterval = 24 * time.Hour

// A retired workspace may survive a crash partway through RemoveAll.
var retiredWorkspace = regexp.MustCompile(`^[0-9a-f]{16}\.prune-[0-9]+$`)

func recentlyMaintained(marker string, interval time.Duration) bool {
	info, err := os.Stat(marker)
	if err != nil {
		return false
	}
	age := time.Since(info.ModTime())
	return age >= 0 && age < interval
}

// Only mutating finite workers enter this path, after publishing their terminal state.
func (a *App) maintainCache() {
	root := filepath.Dir(filepath.Dir(a.workspace.StateDir))
	marker := filepath.Join(root, ".last-cache-maintenance")
	if recentlyMaintained(marker, cacheMaintenanceInterval) {
		return
	}
	lock, err := lockStateRootMode(root, "cache-prune", syscall.LOCK_EX|syscall.LOCK_NB)
	if err != nil {
		return
	}
	defer unlockStateRoot(lock)
	if recentlyMaintained(marker, cacheMaintenanceInterval) {
		return
	}
	users, err := tryLockExisting(root)
	if err != nil {
		return
	}
	defer unlockStateRoot(users)
	report, err := a.cacheReport(true)
	if err != nil {
		return
	}
	if _, err = a.applyCacheReport(report, cacheMaintenanceInterval, true, users); err == nil {
		_ = writeJSONAtomic(marker, time.Now().UTC())
	}
}

func (a *App) cacheUseLock() (*os.File, error) {
	return lockExisting(filepath.Dir(filepath.Dir(a.workspace.StateDir)), syscall.LOCK_SH)
}

// Inherit the lease so an orphaned command stays protected if its hk parent exits.
func (a *App) leaseCommandCache(cmd *exec.Cmd) (*os.File, error) {
	file, err := a.cacheUseLock()
	if err == nil {
		cmd.ExtraFiles = append(cmd.ExtraFiles, file)
	}
	return file, err
}

func tryLockExisting(path string) (*os.File, error) {
	return lockExisting(path, syscall.LOCK_EX|syscall.LOCK_NB)
}

func lockExisting(path string, mode int) (*os.File, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), mode); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

func lockInUse(path string) bool {
	file, err := tryLockExisting(path)
	if err != nil {
		return !os.IsNotExist(err)
	}
	unlockStateRoot(file)
	return false
}

// Older launchers never leased their executable. Darwin reports its path and
// Linux may report only the first 15 bytes of the executable's basename.
func runningCacheBinaries() []string {
	ctx, cancel := context.WithTimeout(context.Background(), doctorCommandTimeout)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "ps", "-A", "-o", "comm=").Output()
	if err != nil {
		return nil
	}
	names := []string{}
	for line := range strings.Lines(string(raw)) {
		name := filepath.Base(strings.TrimSpace(line))
		if strings.HasPrefix(name, "hk-") {
			names = append(names, name)
		}
	}
	return names
}

func binaryRunning(key string, names []string) bool {
	return names == nil || slices.ContainsFunc(names, func(name string) bool { return strings.HasPrefix(key, name) })
}

func bootstrapBuildActive(root string) bool {
	// Legacy mkdir locks have no owner PID and can survive a killed launcher.
	locks, err := filepath.Glob(filepath.Join(root, "bin", "hk-*.lock"))
	if err != nil {
		return true
	}
	for _, path := range locks {
		info, err := os.Stat(path)
		if !os.IsNotExist(err) && (err != nil || time.Since(info.ModTime()) < cacheMaintenanceInterval) {
			return true
		}
	}
	if _, err := os.Stat(filepath.Join(root, "bootstrap", ".docker-cache")); len(locks) == 0 && os.IsNotExist(err) {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), doctorCommandTimeout)
	defer cancel()
	containers, err := exec.CommandContext(ctx, "docker", "ps", "--quiet", "--filter", "volume=/cache/go-mod").Output()
	return err != nil || len(containers) != 0
}

func (a *App) keepWorkspace(entry CacheEntry) bool {
	if retiredWorkspace.MatchString(entry.Key) {
		return false
	}
	if entry.Key == a.workspace.ID || lockInUse(filepath.Join(entry.Path, "run-start.lock")) || lockInUse(filepath.Join(entry.Path, "dev.lock")) {
		return true
	}
	if _, live, err := cacheWorkspace(entry.Path); err != nil || live {
		return true
	}
	other := App{workspace: Workspace{StateDir: entry.Path}}
	record, err := other.readDevRecord()
	if err != nil && !os.IsNotExist(err) || devStateActive(record.State) && (record.SupervisorPID == 0 || processAlive(record.SupervisorPID)) {
		return true
	}
	return workspaceCacheActive(entry.Path)
}

// Only a known checkout whose .git entry is gone can be retired.
func cacheWorkspace(stateDir string) (Workspace, bool, error) {
	workspace, err := loadWorkspace(filepath.Join(stateDir, "workspace.json"))
	if err != nil {
		return Workspace{}, false, err
	}
	if !filepath.IsAbs(workspace.Root) || workspace.ID != "" && workspace.ID != filepath.Base(stateDir) {
		return Workspace{}, false, errors.New("invalid workspace lease identity")
	}
	workspace.StateDir = stateDir
	_, err = os.Stat(filepath.Join(workspace.Root, ".git"))
	if os.IsNotExist(err) {
		return workspace, false, nil
	}
	return workspace, err == nil, err
}

// Read durable state without reconciling or writing it. Older hk workers do not lease the cache root.
func workspaceCacheActive(stateDir string) bool {
	dir := filepath.Join(stateDir, "runs")
	files, err := os.ReadDir(dir)
	if err != nil {
		return !os.IsNotExist(err)
	}
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, file.Name()))
		if os.IsNotExist(err) {
			continue
		}
		var run Run
		if err != nil || json.Unmarshal(raw, &run) != nil {
			return true
		}
		if !isTerminal(run.Status) && (run.PID <= 0 || processAlive(run.PID)) {
			return true
		}
	}
	return false
}

func (a *App) cacheOwners(root string) (map[string]bool, bool) {
	pinned := map[string]bool{}
	state := filepath.Join(root, "workspaces")
	dirs, err := os.ReadDir(state)
	active := err != nil && !os.IsNotExist(err)
	slots, err := filepath.Glob(filepath.Join(root, "scheduler", "slot-*.lock"))
	active = active || err != nil || slices.ContainsFunc(slots, lockInUse)
	for _, dir := range dirs {
		if !dir.IsDir() || retiredWorkspace.MatchString(dir.Name()) {
			continue
		}
		path := filepath.Join(state, dir.Name())
		active = active || workspaceCacheActive(path)
		lease, live, err := cacheWorkspace(path)
		if err != nil {
			pinned = nil
			continue
		}
		if !live || pinned == nil {
			continue
		}
		other := App{workspace: lease}
		if paths, err := other.managedToolchainPaths(); err == nil {
			pinned[paths.GoRoot] = true
			pinned[paths.NodeRoot] = true
		} else {
			pinned = nil
		}
	}
	return pinned, active
}

type goCacheFile struct {
	path  string
	used  time.Time
	bytes int64
}

// Allow an extra hour because Go refreshes entry mtimes at most hourly.
func goBuildTrimPlan(dir string) ([]goCacheFile, error) {
	var size int64
	var cold []goCacheFile
	cutoff := time.Now().Add(-25 * time.Hour)
	for i := range 256 {
		shard := fmt.Sprintf("%02x", i)
		path := filepath.Join(dir, shard)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			continue
		}
		files, err := os.ReadDir(path)
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			if !strings.HasSuffix(file.Name(), "-a") && !strings.HasSuffix(file.Name(), "-d") {
				continue
			}
			info, err := file.Info()
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if !info.IsDir() && !info.Mode().IsRegular() {
				continue
			}
			relative := filepath.Join(shard, file.Name())
			bytes := info.Size()
			if info.IsDir() {
				entry, err := cachePath(filepath.Join(dir, relative), "", "")
				if os.IsNotExist(err) {
					continue
				}
				if err != nil {
					return nil, err
				}
				bytes = entry.Bytes
			}
			size += bytes
			if info.ModTime().Before(cutoff) {
				cold = append(cold, goCacheFile{relative, info.ModTime(), bytes})
			}
		}
	}
	slices.SortFunc(cold, func(a, b goCacheFile) int { return a.used.Compare(b.used) })
	for i, file := range cold {
		if size <= goBuildCacheLimit {
			return cold[:i], nil
		}
		size -= file.bytes
	}
	return cold, nil
}

func trimGoBuildCache(root *os.Root, plan []goCacheFile) (int64, error) {
	cache, err := root.OpenRoot(filepath.Join("shared", "go-build"))
	if err != nil {
		return 0, err
	}
	defer cache.Close()
	var removed int64
	for _, file := range plan {
		info, err := cache.Lstat(file.path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return removed, err
		}
		if !info.ModTime().Equal(file.used) {
			continue
		}
		if err := cache.RemoveAll(file.path); err != nil {
			return removed, err
		}
		removed += file.bytes
	}
	return removed, nil
}
