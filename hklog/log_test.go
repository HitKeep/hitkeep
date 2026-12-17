package hklog

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
)

func TestWithLoggerIfAbsentReplacesTypedNilLogger(t *testing.T) {
	expected := slog.New(slog.NewTextHandler(nilWriter{}, nil))
	ctx := context.WithValue(context.Background(), loggerContextKey{}, (*slog.Logger)(nil))

	got := LoggerFromContext(WithLoggerIfAbsent(ctx, expected))
	if got != expected {
		t.Fatalf("expected typed nil logger to be replaced")
	}
}

func TestLoggerFromContextOrUsesInjectedFallback(t *testing.T) {
	expected := slog.New(slog.NewTextHandler(nilWriter{}, nil))
	if got := LoggerFromContextOr(context.Background(), expected); got != expected {
		t.Fatalf("fallback logger = %p, want %p", got, expected)
	}

	contextLogger := slog.New(slog.NewTextHandler(nilWriter{}, nil))
	ctx := WithLogger(context.Background(), contextLogger)
	if got := LoggerFromContextOr(ctx, expected); got != contextLogger {
		t.Fatalf("context logger = %p, want %p", got, contextLogger)
	}
}

func TestWritersUseDefaultLoggerWhenLoggerIsNil(t *testing.T) {
	message := []byte("message\n")

	if written, err := (Writer{Level: slog.LevelInfo}).Write(message); err != nil || written != len(message) {
		t.Fatalf("Writer.Write() = (%d, %v), want (%d, nil)", written, err, len(message))
	}
	if written, err := (LevelParsingWriter{DefaultLevel: slog.LevelInfo}).Write(message); err != nil || written != len(message) {
		t.Fatalf("LevelParsingWriter.Write() = (%d, %v), want (%d, nil)", written, err, len(message))
	}
	if err := (GoNSQLogger{}).Output(1, "INFO: message"); err != nil {
		t.Fatalf("GoNSQLogger.Output() = %v, want nil", err)
	}
	if err := (NSQDLogger{}).Output(1, "INFO: message"); err != nil {
		t.Fatalf("NSQDLogger.Output() = %v, want nil", err)
	}
}

type nilWriter struct{}

func (nilWriter) Write(p []byte) (int, error) { return len(p), nil }

func TestNSQDDisconnectSeverity(t *testing.T) {
	var buf bytes.Buffer
	done := make(chan struct{})
	logger := NSQDLogger{Logger: slog.New(slog.NewTextHandler(&buf, nil)), Shutdown: done}
	check := func(message string, wantError bool) {
		t.Helper()
		buf.Reset()
		if err := logger.Output(1, "ERROR: "+message); err != nil || strings.Contains(buf.String(), "level=ERROR") != wantError {
			t.Fatalf("unexpected disconnect log %q, error %v", buf.String(), err)
		}
	}
	const closed = "failed to read command - read tcp: use of closed network connection"
	check(closed, true)
	close(done)
	check(closed, false)
	check("failed to read command - connection reset by peer", true)
}
