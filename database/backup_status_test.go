package database

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBackupFreshnessSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	first := time.Date(2026, 11, 30, 23, 50, 0, 0, time.UTC)
	const path = "s3://private-target/snapshot"
	start := func(target string, now time.Time) *BackupStatusTracker {
		t.Helper()
		b := &BackupStatusTracker{}
		b.SetConfig(target != "", target, 15, 8)
		if err := b.StartMonitoring(dir, now); err != nil {
			t.Fatal(err)
		}
		return b
	}
	b := start(path, first)
	if b.freshness(first) != "pending" {
		t.Fatal("first start should have a grace period")
	}
	due := first.Add(30 * time.Minute)
	b = start(path, due.Add(-time.Minute))
	b.SetFailed(due, "incomplete")
	if b.freshness(due.Add(-time.Second)) != "pending" || b.freshness(due) != "overdue" {
		t.Fatal("restart or failure moved the first deadline")
	}
	success := due.Add(time.Minute)
	if err := b.SetLastBackup(success); err != nil {
		t.Fatal(err)
	}
	if got := b.Status(); got.LastError != "" || got.RecentFailures != 1 || b.freshness(success) != "current" {
		t.Fatalf("successful retry: %+v", got)
	}
	b = start(path, success.Add(time.Minute))
	if b.LastBackup == nil || !b.LastBackup.Equal(success) || b.RecentFailures != 0 || b.freshness(success.Add(30*time.Minute)) != "overdue" {
		t.Fatal("restart lost the completion or restored process counters")
	}
	file := filepath.Join(dir, "backup-status.json")
	raw, err := os.ReadFile(file)
	if err != nil || bytes.Contains(raw, []byte("private-target")) || bytes.Contains(raw, []byte("incomplete")) {
		t.Fatalf("unexpected private backup state: %v", err)
	}
	if b := start("another-target", success); b.LastBackup != nil || b.freshness(success) != "pending" {
		t.Fatal("new target inherited old success")
	}
	if b := start("", success); b.freshness(success) != "disabled" {
		t.Fatal("disabled worker still expects snapshots")
	}
	if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	b = &BackupStatusTracker{}
	b.SetConfig(true, path, 15, 8)
	if err := b.StartMonitoring(dir, success); err == nil || b.freshness(success) != "unknown" {
		t.Fatal("invalid state was treated as a healthy start")
	}
	if err := b.SetLastBackup(success); err != nil || b.freshness(success) != "current" {
		t.Fatalf("failed to repair state on success: %v", err)
	}
}
