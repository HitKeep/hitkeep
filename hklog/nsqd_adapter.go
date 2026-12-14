package hklog

import (
	"context"
	"log/slog"
	"strings"

	"github.com/nsqio/nsq/nsqd"
)

// NSQDLogger satisfies the nsqd.Logger interface.
type NSQDLogger struct {
	Logger   *slog.Logger
	Shutdown <-chan struct{}
}

func (l NSQDLogger) Output(calldepth int, s string) error {
	lvl := parseNSQLevel(s)
	// Closing the embedded client sockets interrupts nsqd's command reader.
	if strings.Contains(s, "failed to read command") && strings.HasSuffix(s, "use of closed network connection") {
		select {
		case <-l.Shutdown:
			lvl = slog.LevelDebug
		default:
		}
	}
	logger := l.Logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.Log(context.Background(), lvl, s, "calldepth", calldepth)
	return nil
}

// ApplyNSQDLogger configures the nsqd.Options with the provided slog.Logger and Level.
// We use this helper because nsqd.Options.LogLevel uses an internal type that we cannot
// reference directly in a function signature.
func ApplyNSQDLogger(ctx context.Context, opts *nsqd.Options, logger *slog.Logger, lvl slog.Level) {
	if logger == nil {
		logger = slog.Default()
	}
	opts.Logger = NSQDLogger{Logger: logger, Shutdown: ctx.Done()}

	switch {
	case lvl <= slog.LevelDebug:
		opts.LogLevel = nsqd.LOG_DEBUG
	case lvl <= slog.LevelInfo:
		opts.LogLevel = nsqd.LOG_INFO
	case lvl <= slog.LevelWarn:
		opts.LogLevel = nsqd.LOG_WARN
	default:
		opts.LogLevel = nsqd.LOG_ERROR
	}
}
