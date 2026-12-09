package devtool

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const retainedRuns = 50

// Only launcher-issued IDs own removable paths. Legacy lock names share the workspace with run-start.lock.
var generatedRunID = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}-[0-9a-f]{8}$`)

func (a *App) pruneRunHistory(protected map[string]bool) error {
	root, err := os.OpenRoot(a.workspace.StateDir)
	if err != nil {
		return err
	}
	defer root.Close()
	files, err := fs.ReadDir(root.FS(), "runs")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	type completedRun struct {
		id       string
		finished time.Time
	}
	var completed []completedRun
	terminal := map[string]bool{}
	owned := map[string][]string{}
	for _, file := range files {
		id, suffix, _ := strings.Cut(file.Name(), ".")
		if !generatedRunID.MatchString(id) {
			continue
		}
		path := filepath.Join("runs", file.Name())
		if suffix != "json" {
			if suffix == "" || suffix == "ready" || suffix == "cancel" || strings.HasSuffix(file.Name(), ".log") {
				owned[id] = append(owned[id], path)
			}
			continue
		}
		if !file.Type().IsRegular() {
			continue
		}
		run, err := a.GetRun(id)
		if err != nil || !isTerminal(run.Status) {
			continue
		}
		finished := run.StartedAt
		if run.FinishedAt != nil {
			finished = *run.FinishedAt
		}
		terminal[id] = true
		completed = append(completed, completedRun{id, finished})
	}
	slices.SortStableFunc(completed, func(a, b completedRun) int { return b.finished.Compare(a.finished) })
	for _, run := range completed[min(retainedRuns, len(completed)):] {
		if protected[run.id] {
			continue
		}
		lock, err := tryLockExisting(filepath.Join(a.workspace.StateDir, "run-"+run.id+".lock"))
		if err != nil && !os.IsNotExist(err) {
			continue
		}
		for _, path := range append(owned[run.id], filepath.Join("runs", "tmp", run.id), filepath.Join("runs", run.id+".json")) {
			if err := root.RemoveAll(path); err != nil {
				unlockStateRoot(lock)
				return err
			}
		}
		unlockStateRoot(lock)
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	for _, file := range entries {
		name := file.Name()
		id := strings.TrimSuffix(strings.TrimPrefix(name, "run-"), ".lock")
		if name != "run-"+id+".lock" || !generatedRunID.MatchString(id) || !file.Type().IsRegular() {
			continue
		}
		if _, err := root.Lstat(filepath.Join("runs", id+".json")); !terminal[id] && !errors.Is(err, os.ErrNotExist) {
			continue
		}
		// A worker can hold this lock until just after publishing its terminal state.
		f, err := tryLockExisting(filepath.Join(a.workspace.StateDir, name))
		if err != nil {
			continue
		}
		err = root.Remove(name)
		unlockStateRoot(f)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
