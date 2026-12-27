package database

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	json "hitkeep/jsonapi"
)

// The private host collector reads this file without dashboard credentials.
// The reference is the first scheduled start until a whole backup completes.
type backupState struct {
	Enabled   bool   `json:"enabled"`
	Target    string `json:"target"`
	Reference int64  `json:"reference"`
	Completed bool   `json:"completed"`
	OverdueAt int64  `json:"overdue_at"`
}

func (b *BackupStatusTracker) freshness(now time.Time) string {
	switch {
	case !b.Enabled:
		return "disabled"
	case b.overdueAt == 0:
		return "unknown"
	case now.Unix() >= b.overdueAt:
		return "overdue"
	case b.LastBackup == nil:
		return "pending"
	default:
		return "current"
	}
}

// StartMonitoring preserves the first deadline across restarts. A different
// destination cannot inherit a success from the previous destination.
func (b *BackupStatusTracker) StartMonitoring(dataPath string, now time.Time) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.statePath = filepath.Join(dataPath, "backup-status.json")
	b.LastBackup, b.overdueAt = nil, 0
	if !b.Enabled {
		return b.saveBackupState(now)
	}
	raw, err := os.ReadFile(b.statePath)
	if errors.Is(err, os.ErrNotExist) {
		return b.saveBackupState(now)
	}
	if err != nil {
		return err
	}
	var previous backupState
	if err := json.UnmarshalStrict(raw, &previous); err != nil {
		return err
	}
	if previous.Enabled && previous.Target == fmt.Sprintf("%x", sha256.Sum256([]byte(b.ConfigPath))) {
		if previous.Reference <= 0 || previous.Reference > now.Unix() {
			return errors.New("invalid backup timestamp")
		}
		now = time.Unix(previous.Reference, 0).UTC()
		if previous.Completed {
			b.LastBackup = &now
		}
	}
	return b.saveBackupState(now)
}

func (b *BackupStatusTracker) saveBackupState(reference time.Time) error {
	b.overdueAt = 0
	state := backupState{Enabled: b.Enabled}
	if b.Enabled {
		state.Target = fmt.Sprintf("%x", sha256.Sum256([]byte(b.ConfigPath)))
		state.Reference = reference.Unix()
		state.Completed = b.LastBackup != nil
		// Allow one extra scheduled interval for a slow or retried export.
		if b.IntervalMin > 0 && int64(b.IntervalMin) <= (1<<63-1)/int64(2*time.Minute) {
			state.OverdueAt = reference.Add(2 * time.Duration(b.IntervalMin) * time.Minute).Unix()
		}
	}
	if b.statePath != "" {
		tmp, err := os.CreateTemp(filepath.Dir(b.statePath), ".backup-status-*")
		if err != nil {
			return err
		}
		defer os.Remove(tmp.Name())
		if err := json.MarshalWrite(tmp, state); err != nil {
			_ = tmp.Close()
			return err
		}
		if err := tmp.Close(); err != nil {
			return err
		}
		if err := os.Rename(tmp.Name(), b.statePath); err != nil {
			return err
		}
	}
	b.overdueAt = state.OverdueAt
	return nil
}
