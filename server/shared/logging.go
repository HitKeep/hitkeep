package shared

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"hitkeep/database"
	"hitkeep/hklog"
)

// WithLogger attaches a request-scoped logger to ctx.
func WithLogger(ctx context.Context, logger *slog.Logger) context.Context {
	return hklog.WithLogger(ctx, logger)
}

// WithLoggerAttrs derives the request logger with additional structured fields.
func WithLoggerAttrs(ctx context.Context, args ...any) context.Context {
	return hklog.WithLoggerAttrs(ctx, args...)
}

// LoggerFromContext returns the request logger, falling back to the default
// logger for library callers that do not have a request context.
func LoggerFromContext(ctx context.Context) *slog.Logger {
	return hklog.LoggerFromContext(ctx)
}

func withLoggerIfAbsent(ctx context.Context, logger *slog.Logger) context.Context {
	return hklog.WithLoggerIfAbsent(ctx, logger)
}

// RequestCanceled distinguishes a disconnected caller from an interrupted operation.
func RequestCanceled(r *http.Request, err error) bool {
	return r.Context().Err() == context.Canceled && errors.Is(err, context.Canceled)
}

// InternalError records a fixed operation name on the request completion log.
// Only stop responding when the request itself has also been canceled.
func InternalError(w http.ResponseWriter, r *http.Request, stage string, err error) {
	if RequestCanceled(r, err) {
		return
	}
	kind := "internal"
	switch {
	case database.IsDuckDBTransactionConflict(err):
		kind = "write_conflict"
	case errors.Is(err, context.DeadlineExceeded):
		kind = "timeout"
	case errors.Is(err, context.Canceled):
		kind = "operation_canceled"
	}
	if log, ok := w.(interface{ SetFailure(string, string) }); ok {
		log.SetFailure(stage, kind)
	} else {
		LoggerFromContext(r.Context()).Error("Request failed", "stage", stage, "error_kind", kind)
	}
	http.Error(w, "Internal server error", http.StatusInternalServerError)
}
