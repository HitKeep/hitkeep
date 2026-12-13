package devtool

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"testing/synctest"
)

func TestQAWaiterPublicationRespectsQueueLock(t *testing.T) {
	root := t.TempDir()
	app := App{workspace: Workspace{StateDir: filepath.Join(root, "workspaces", "test")}}
	scheduler := filepath.Join(root, "scheduler")
	lock, err := lockStateRoot(scheduler, "queue")
	if err != nil {
		t.Fatal(err)
	}
	defer unlockStateRoot(lock)

	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			release, err := app.acquireQASlots(ctx, 1)
			if release != nil {
				release()
			}
			done <- err
		}()
		synctest.Wait()
		if entries, err := os.ReadDir(filepath.Join(scheduler, "queue")); err != nil || len(entries) != 0 {
			t.Fatalf("published while another scanner held queue.lock: %v, %v", entries, err)
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled waiter: %v", err)
		}
	})
}

func TestQAWaiterRecoversOriginalPlaceAfterEntryLoss(t *testing.T) {
	scheduler := t.TempDir()
	queue := filepath.Join(scheduler, "queue")
	if err := os.Mkdir(queue, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(queue, "00-abandoned"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	blocker := tryAcquireQASlotFiles(scheduler, 2, 1)
	if len(blocker) != 1 {
		t.Fatal("could not reserve a slot")
	}
	defer func() { releaseQASlotFiles(blocker) }()
	check := func(name string, weight, want int) {
		t.Helper()
		files, err := tryAcquireQueuedQASlots(scheduler, name, 2, weight)
		releaseQASlotFiles(files)
		if err != nil || len(files) != want {
			t.Fatalf("waiter %s acquired %d slots, want %d: %v", name, len(files), want, err)
		}
	}
	check("01-heavy", 2, 0)
	check("02-light", 1, 0)
	path := filepath.Join(queue, "01-heavy")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	check("01-heavy", 2, 0)
	if pid, err := os.ReadFile(path); err != nil || string(pid) != strconv.Itoa(os.Getpid())+"\n" {
		t.Fatalf("missing original waiter PID: %q, %v", pid, err)
	}
	releaseQASlotFiles(blocker)
	blocker = nil
	check("02-light", 1, 0)
	check("01-heavy", 2, 2)
	check("02-light", 1, 1)
	if entries, err := os.ReadDir(queue); err != nil || len(entries) != 0 {
		t.Fatalf("left queue entries: %v, %v", entries, err)
	}
}
