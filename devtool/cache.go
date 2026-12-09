package devtool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	defaultCacheMaxAge     = 30 * 24 * time.Hour
	dockerComposeCacheKind = "docker-compose-cache"
	composeProjectLabel    = "com.docker.compose.project"
	composeVolumeLabel     = "com.docker.compose.volume"
)

type dockerVolume struct {
	Name      string            `json:"Name"`
	CreatedAt time.Time         `json:"CreatedAt"`
	Labels    map[string]string `json:"Labels"`
}

func (a *App) CacheStatus() (CacheReport, error) {
	return a.cacheReport(false)
}

func (a *App) cacheReport(maintenance bool) (CacheReport, error) {
	root := filepath.Dir(filepath.Dir(a.workspace.StateDir))
	report := CacheReport{Root: root}
	children := func(dir, kind string, include func(os.DirEntry) bool) ([]CacheEntry, error) {
		return cacheChildren(dir, kind, !maintenance, include)
	}
	binaries, err := children(filepath.Join(root, "bin"), "hk-binary", func(entry os.DirEntry) bool {
		return entry.Type().IsRegular() && strings.HasPrefix(entry.Name(), "hk-") && !strings.Contains(entry.Name(), ".tmp")
	})
	if err != nil {
		return report, err
	}
	slices.SortFunc(binaries, func(left, right CacheEntry) int { return right.LastUsedAt.Compare(left.LastUsedAt) })
	var running []string
	if len(binaries) > 3 {
		running = runningCacheBinaries()
	}
	for index := range binaries {
		binaries[index].InUse = sameFilePath(binaries[index].Path, a.executable) || index < 3 || binaryRunning(binaries[index].Key, running) || lockInUse(binaries[index].Path)
		binaries[index].Prunable = !binaries[index].InUse
	}
	report.Entries = append(report.Entries, binaries...)

	toolchains, err := children(filepath.Join(root, "shared", "toolchains"), "managed-toolchain", func(entry os.DirEntry) bool {
		return entry.IsDir() && !strings.HasPrefix(entry.Name(), ".")
	})
	if err != nil {
		return report, err
	}
	pinned, active := a.cacheOwners(root)
	busy := active || !maintenance && lockInUse(root)
	for index := range toolchains {
		toolchains[index].InUse = pinned == nil || pinned[toolchains[index].Path] || busy || !strings.HasSuffix(toolchains[index].Key, "-"+runtime.GOOS+"-"+runtime.GOARCH)
		toolchains[index].Prunable = !toolchains[index].InUse
	}
	report.Entries = append(report.Entries, toolchains...)

	if !maintenance {
		linkedSnapshots := activeFrontendSnapshots(root)
		snapshots, err := children(filepath.Join(root, "shared", "frontend"), "frontend-snapshot", func(entry os.DirEntry) bool {
			return entry.IsDir() && !strings.HasSuffix(entry.Name(), ".lock")
		})
		if err != nil {
			return report, err
		}
		for index := range snapshots {
			snapshots[index].InUse = busy || linkedSnapshots == nil || linkedSnapshots[snapshots[index].Key]
			snapshots[index].Prunable = !snapshots[index].InUse
		}
		report.Entries = append(report.Entries, snapshots...)

		bootstrapCaches, err := children(filepath.Join(root, "bootstrap"), "bootstrap-cache", func(entry os.DirEntry) bool {
			return entry.IsDir() && (entry.Name() == "go-build" || entry.Name() == "go-mod")
		})
		if err != nil {
			return report, err
		}
		bootstrapInUse := len(bootstrapCaches) > 0 && (lockInUse(root) || bootstrapBuildActive(root))
		for i := range bootstrapCaches {
			bootstrapCaches[i].InUse = bootstrapInUse
			bootstrapCaches[i].Prunable = !bootstrapCaches[i].InUse
		}
		report.Entries = append(report.Entries, bootstrapCaches...)

		report.Entries = append(report.Entries, a.dockerComposeCacheVolumes()...)
	}
	for _, name := range []string{"go-build", "go-mod", "npm", "playwright"} {
		if maintenance && name != "go-build" {
			continue
		}
		path := filepath.Join(root, "shared", name)
		entry, statErr := cachePath(path, "managed-cache", name)
		if statErr == nil {
			entry.InUse = name != "go-build" || busy
			entry.Prunable = !entry.InUse && entry.Bytes > goBuildCacheLimit
			report.Entries = append(report.Entries, entry)
		} else if !os.IsNotExist(statErr) {
			return report, statErr
		}
	}

	workspaces, err := children(filepath.Join(root, "workspaces"), "workspace-state", func(entry os.DirEntry) bool { return entry.IsDir() })
	if err != nil {
		return report, err
	}
	for index := range workspaces {
		workspaces[index].InUse = a.keepWorkspace(workspaces[index])
		workspaces[index].Prunable = !workspaces[index].InUse
	}
	report.Entries = append(report.Entries, workspaces...)

	slices.SortFunc(report.Entries, func(left, right CacheEntry) int {
		if left.Kind != right.Kind {
			return strings.Compare(left.Kind, right.Kind)
		}
		return strings.Compare(left.Key, right.Key)
	})
	for _, entry := range report.Entries {
		report.TotalBytes += entry.Bytes
	}
	return report, nil
}

func (a *App) PruneCache(olderThan time.Duration, apply bool) (CachePruneResult, error) {
	if olderThan <= 0 {
		olderThan = defaultCacheMaxAge
	}
	report, err := a.CacheStatus()
	if err != nil {
		return CachePruneResult{}, err
	}
	return a.pruneCacheReport(report, olderThan, apply)
}

func (a *App) pruneCacheReport(report CacheReport, olderThan time.Duration, apply bool) (CachePruneResult, error) {
	if !apply {
		return a.applyCacheReport(report, olderThan, false, nil)
	}
	lock, err := lockStateRoot(report.Root, "cache-prune")
	if err != nil {
		return CachePruneResult{}, err
	}
	defer unlockStateRoot(lock)
	users, err := tryLockExisting(report.Root)
	if err != nil && !errors.Is(err, syscall.EWOULDBLOCK) {
		return CachePruneResult{}, err
	}
	defer unlockStateRoot(users)
	return a.applyCacheReport(report, olderThan, true, users)
}

func (a *App) applyCacheReport(report CacheReport, olderThan time.Duration, apply bool, users *os.File) (CachePruneResult, error) {
	result := CachePruneResult{DryRun: !apply, OlderThan: olderThan.String()}
	cutoff := time.Now().Add(-olderThan)
	var trimPlan []goCacheFile
	for _, entry := range report.Entries {
		if !entry.Prunable {
			continue
		}
		if entry.Kind == "managed-cache" && entry.Key == "go-build" {
			var err error
			trimPlan, err = goBuildTrimPlan(entry.Path)
			if err != nil {
				return result, err
			}
			entry.Bytes = 0
			for _, file := range trimPlan {
				entry.Bytes += file.bytes
			}
			if entry.Bytes == 0 {
				continue
			}
		} else if !entry.LastUsedAt.Before(cutoff) {
			continue
		}
		result.Candidates = append(result.Candidates, entry)
		result.CandidateBytes += entry.Bytes
	}
	if !apply || len(result.Candidates) == 0 {
		return result, nil
	}
	root, err := os.OpenRoot(report.Root)
	if err != nil {
		return result, err
	}
	defer root.Close()
	realRoot, err := filepath.EvalSymlinks(report.Root)
	if err != nil {
		return result, err
	}
	pinned, active := a.cacheOwners(report.Root)
	var running []string
	if slices.ContainsFunc(result.Candidates, func(e CacheEntry) bool { return e.Kind == "hk-binary" }) {
		running = runningCacheBinaries()
	}
	for _, entry := range result.Candidates {
		if entry.Kind == dockerComposeCacheKind {
			if !a.removeDockerComposeCacheVolume(entry.Key) {
				continue
			}
			result.Removed = append(result.Removed, entry)
			result.RemovedBytes += entry.Bytes
			continue
		}
		if !pathWithin(report.Root, entry.Path) || filepath.Clean(entry.Path) == filepath.Clean(report.Root) {
			return result, fmt.Errorf("refuse cache path outside managed root: %s", entry.Path)
		}
		realPath, err := filepath.EvalSymlinks(entry.Path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return result, err
		}
		relativePath, _ := filepath.Rel(report.Root, entry.Path)
		if realPath != filepath.Join(realRoot, relativePath) {
			return result, fmt.Errorf("refuse symlinked cache path: %s", entry.Path)
		}
		release := func() {}
		removalPath := relativePath
		switch entry.Kind {
		case "workspace-state":
			if retiredWorkspace.MatchString(entry.Key) {
				break
			}
			// Serialize retiring a lease with opening or allocating that workspace.
			ports, err := lockStateRootMode(report.Root, "workspace-ports", syscall.LOCK_EX|syscall.LOCK_NB)
			if errors.Is(err, syscall.EWOULDBLOCK) {
				continue
			}
			if err != nil {
				return result, err
			}
			if a.keepWorkspace(entry) {
				unlockStateRoot(ports)
				continue
			}
			retired := fmt.Sprintf("%s.prune-%d", relativePath, time.Now().UnixNano())
			err = root.Rename(relativePath, retired)
			unlockStateRoot(ports)
			if err != nil {
				return result, err
			}
			removalPath = retired
		case "managed-toolchain":
			if users == nil || active || pinned == nil || pinned[entry.Path] {
				continue
			}
			installer, err := lockStateRootMode(filepath.Join(report.Root, "shared"), "managed-toolchains-"+runtime.GOOS+"-"+runtime.GOARCH, syscall.LOCK_EX|syscall.LOCK_NB)
			if errors.Is(err, syscall.EWOULDBLOCK) {
				continue
			}
			if err != nil {
				return result, err
			}
			release = func() { unlockStateRoot(installer) }
		case "managed-cache":
			if entry.Key != "go-build" || users == nil || active {
				continue
			}
			bytes, err := trimGoBuildCache(root, trimPlan)
			if bytes > 0 {
				entry.Bytes = bytes
				result.Removed = append(result.Removed, entry)
				result.RemovedBytes += bytes
			}
			if err != nil {
				return result, err
			}
			continue
		case "bootstrap-cache":
			if users == nil || bootstrapBuildActive(report.Root) {
				continue
			}
			fresh, err := cachePath(entry.Path, entry.Kind, entry.Key)
			if err != nil {
				return result, err
			}
			if !fresh.LastUsedAt.Before(cutoff) {
				continue
			}
			if err := makeTreeOwnerWritable(root, relativePath); err != nil {
				return result, err
			}
		case "hk-binary":
			if binaryRunning(entry.Key, running) {
				continue
			}
			f, err := tryLockExisting(entry.Path)
			if err != nil {
				continue
			}
			info, err := f.Stat()
			if err != nil || !info.ModTime().Before(cutoff) {
				unlockStateRoot(f)
				continue
			}
			release = func() { unlockStateRoot(f) }
		case "frontend-snapshot":
			if users == nil || active {
				continue
			}
			lock, err := lockStateRootMode(filepath.Dir(entry.Path), entry.Key, syscall.LOCK_EX|syscall.LOCK_NB)
			if errors.Is(err, syscall.EWOULDBLOCK) {
				continue
			}
			if err != nil {
				return result, err
			}
			if linked := activeFrontendSnapshots(report.Root); linked == nil || linked[entry.Key] {
				unlockStateRoot(lock)
				continue
			}
			removalPath = fmt.Sprintf("%s.prune-%d-%d", relativePath, os.Getpid(), time.Now().UnixNano())
			renameErr := root.Rename(relativePath, removalPath)
			unlockStateRoot(lock)
			if renameErr != nil {
				if os.IsNotExist(renameErr) {
					continue
				}
				return result, fmt.Errorf("retire managed cache %s: %w", entry.Path, renameErr)
			}
			if err := makeTreeOwnerWritable(root, removalPath); err != nil {
				return result, fmt.Errorf("prepare managed cache %s for removal: %w", entry.Path, err)
			}
		default:
			return result, fmt.Errorf("unknown managed cache kind %q", entry.Kind)
		}
		removeErr := root.RemoveAll(removalPath)
		release()
		if removeErr != nil {
			return result, fmt.Errorf("remove managed cache %s: %w", entry.Path, removeErr)
		}
		result.Removed = append(result.Removed, entry)
		result.RemovedBytes += entry.Bytes
	}
	return result, nil
}

func (a *App) dockerComposeCacheVolumes() []CacheEntry {
	allNames := strings.Fields(commandOutput(context.Background(), "docker", "volume", "ls", "--quiet", "--filter", "dangling=true", "--filter", "label="+composeProjectLabel))
	names := make([]string, 0, len(allNames))
	for _, name := range allNames {
		if validDockerVolumeName(name) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	output := commandOutput(context.Background(), "docker", append([]string{"volume", "inspect", "--format", "{{json .}}"}, names...)...)
	if output == "" {
		return nil
	}

	entries := make([]CacheEntry, 0, len(names))
	for line := range strings.SplitSeq(output, "\n") {
		var volume dockerVolume
		if json.Unmarshal([]byte(line), &volume) != nil || !isPrunableDockerComposeCacheVolume(volume, a.workspace.ComposeProject) {
			continue
		}
		entries = append(entries, CacheEntry{
			Kind:       dockerComposeCacheKind,
			Key:        volume.Name,
			Path:       volume.Name,
			LastUsedAt: volume.CreatedAt,
			Prunable:   true,
		})
	}
	return entries
}

func (a *App) removeDockerComposeCacheVolume(name string) bool {
	if !validDockerVolumeName(name) {
		return false
	}
	if !slices.ContainsFunc(a.dockerComposeCacheVolumes(), func(entry CacheEntry) bool {
		return entry.Key == name
	}) {
		return false
	}
	return slices.Contains(strings.Fields(commandOutput(context.Background(), "docker", "volume", "rm", name)), name)
}

func isPrunableDockerComposeCacheVolume(volume dockerVolume, currentProject string) bool {
	if !validDockerVolumeName(volume.Name) || volume.CreatedAt.IsZero() {
		return false
	}
	project := volume.Labels[composeProjectLabel]
	return project != currentProject && isHitKeepComposeProject(project) && isDockerComposeCacheRole(volume.Labels[composeVolumeLabel])
}

func isHitKeepComposeProject(project string) bool {
	const prefix = "hitkeep-"
	if !strings.HasPrefix(project, prefix) || len(project) != len(prefix)+8 {
		return false
	}
	for _, character := range project[len(prefix):] {
		if !((character >= '0' && character <= '9') || (character >= 'a' && character <= 'f')) {
			return false
		}
	}
	return true
}

func isDockerComposeCacheRole(role string) bool {
	role = strings.TrimPrefix(role, "hitkeep-dev-")
	switch role {
	case "go-build", "go-mod", "npm-cache", "node-modules":
		return true
	default:
		return false
	}
}

func validDockerVolumeName(name string) bool {
	if name == "" {
		return false
	}
	for _, character := range name {
		if character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' || character == '_' || character == '-' || character == '.' {
			continue
		}
		return false
	}
	return true
}

func makeTreeOwnerWritable(root *os.Root, path string) error {
	rooted, err := root.OpenRoot(path)
	if err != nil {
		return err
	}
	defer rooted.Close()
	return fs.WalkDir(rooted.FS(), ".", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		return rooted.Chmod(path, info.Mode().Perm()|0o300)
	})
}

func cacheChildren(root, kind string, measure bool, include func(os.DirEntry) bool) ([]CacheEntry, error) {
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var result []CacheEntry
	for _, child := range entries {
		if !include(child) {
			continue
		}
		info, err := child.Info()
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		entry := CacheEntry{Path: filepath.Join(root, child.Name()), Kind: kind, Key: child.Name(), LastUsedAt: info.ModTime().UTC()}
		if info.Mode().IsRegular() {
			entry.Bytes = info.Size()
		}
		if measure && child.IsDir() {
			entry, err = cachePath(entry.Path, kind, entry.Key)
		}
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		result = append(result, entry)
	}
	return result, nil
}

func cachePath(path, kind, key string) (CacheEntry, error) {
	entry := CacheEntry{Kind: kind, Key: key, Path: path}
	err := filepath.WalkDir(path, func(current string, directoryEntry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := directoryEntry.Info()
		if err != nil {
			return err
		}
		if info.ModTime().After(entry.LastUsedAt) {
			entry.LastUsedAt = info.ModTime().UTC()
		}
		if info.Mode().IsRegular() {
			entry.Bytes += info.Size()
		}
		return nil
	})
	return entry, err
}

func activeFrontendSnapshots(stateRoot string) map[string]bool {
	active := map[string]bool{}
	frontend, err := filepath.EvalSymlinks(filepath.Join(stateRoot, "shared", "frontend"))
	if err != nil {
		return nil
	}
	workspaces := filepath.Join(stateRoot, "workspaces")
	dirs, err := os.ReadDir(workspaces)
	if err != nil {
		return nil
	}
	for _, dir := range dirs {
		if !dir.IsDir() || retiredWorkspace.MatchString(dir.Name()) {
			continue
		}
		workspace, live, err := cacheWorkspace(filepath.Join(workspaces, dir.Name()))
		if err != nil {
			return nil
		}
		if !live {
			continue
		}
		modules := filepath.Join(workspace.Root, "frontend", "dashboard", "node_modules")
		target, err := filepath.EvalSymlinks(modules)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil
		}
		if relative, err := filepath.Rel(frontend, target); err == nil && filepath.IsLocal(relative) {
			key, _, _ := strings.Cut(relative, string(filepath.Separator))
			active[key] = true
		}
	}
	return active
}

func sameFilePath(left, right string) bool {
	left, leftErr := filepath.Abs(left)
	right, rightErr := filepath.Abs(right)
	return leftErr == nil && rightErr == nil && filepath.Clean(left) == filepath.Clean(right)
}

func pathWithin(root, candidate string) bool {
	relative, err := filepath.Rel(root, candidate)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}
