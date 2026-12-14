package hitkeepcmd

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"hitkeep/config"
)

func TestValidateLiveDatabasePathsRejectsS3(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		conf config.Config
	}{
		{name: "control", conf: config.Config{DBPath: "s3://bucket/hitkeep.db", DataPath: "data"}},
		{name: "tenant data", conf: config.Config{DBPath: "hitkeep.db", DataPath: "s3://bucket/data"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateLiveDatabasePaths(&tc.conf)
			if err == nil || !strings.Contains(err.Error(), "HITKEEP_BACKUP_PATH") {
				t.Fatalf("expected remote live database path to be rejected, got %v", err)
			}
		})
	}
	if err := validateLiveDatabasePaths(&config.Config{DBPath: "hitkeep.db", DataPath: "data"}); err != nil {
		t.Fatalf("expected local live database paths to be accepted: %v", err)
	}
}

func TestBlockedLeaderShutdownHonorsDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var buf bytes.Buffer
	blocked := make(chan struct{})
	defer close(blocked)
	stopWithinDeadline(ctx, slog.New(slog.NewTextHandler(&buf, nil)), func() { <-blocked })
	if !strings.Contains(buf.String(), "level=WARN") {
		t.Fatal("expected a warning when the stop deadline expires")
	}
}
