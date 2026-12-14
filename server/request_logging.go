package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"
	"uuid"

	"hitkeep/server/shared"
)

const maxRequestIDLength = 128

func (s *Server) requestLoggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID := requestIDFromRequest(r)
		safePath := safeRequestPath(r.URL.Path)
		logger := s.logger.With("request_id", requestID)
		requestLogger := logger.With(slog.Group(
			"http",
			"method", r.Method,
			"path", safePath,
		))
		w.Header().Set("X-Request-ID", requestID)

		started := time.Now()
		response := &statusResponseWriter{ResponseWriter: w}
		request := r.WithContext(shared.WithLogger(r.Context(), requestLogger))
		next.ServeHTTP(response, request)

		status := response.statusCode()
		outcome := "completed"
		if request.Context().Err() == context.Canceled {
			outcome = "canceled"
			if !response.wroteFinal {
				status = 0
			}
		}
		level := slog.LevelDebug
		if status >= http.StatusInternalServerError {
			level = slog.LevelError
		}
		if logger.Enabled(request.Context(), level) {
			fields := slog.Group(
				"http",
				"method", r.Method,
				"path", safePath,
				"status", status,
				"duration_ms", time.Since(started).Milliseconds(),
				"outcome", outcome,
			)
			if response.stage != "" {
				logger = logger.With("stage", response.stage, "error_kind", response.kind)
			}
			logger.LogAttrs(request.Context(), level, "HTTP request completed", fields)
		}
	})
}

func requestIDFromRequest(r *http.Request) string {
	requestID := strings.TrimSpace(r.Header.Get("X-Request-ID"))
	if requestID != "" && len(requestID) <= maxRequestIDLength && strings.IndexFunc(requestID, unicode.IsControl) == -1 {
		return requestID
	}
	return uuid.NewV4().String()
}

func safeRequestPath(rawPath string) string {
	if strings.HasSuffix(rawPath, "/ingest/ai-fetch") && strings.Contains(rawPath, "/api/sites/") {
		return "/api/sites/{id}/ingest/ai-fetch"
	}
	if !pathNeedsRedaction(rawPath) {
		return rawPath
	}
	leadingSlash := strings.HasPrefix(rawPath, "/")
	segments := strings.Split(strings.TrimPrefix(rawPath, "/"), "/")
	for index := 1; index < len(segments); index++ {
		switch segments[index-1] {
		case "share", "qr-share", "q", "on-demand-tls", "report-recipient-confirmations", "unsubscribe":
			segments[index] = "[redacted]"
		}
	}
	path := strings.Join(segments, "/")
	if leadingSlash {
		return "/" + path
	}
	return path
}

func pathNeedsRedaction(rawPath string) bool {
	return strings.Contains(rawPath, "/share/") ||
		strings.Contains(rawPath, "/qr-share/") ||
		strings.Contains(rawPath, "/q/") ||
		strings.Contains(rawPath, "/on-demand-tls/") ||
		strings.Contains(rawPath, "/report-recipient-confirmations/") ||
		strings.Contains(rawPath, "/unsubscribe/") ||
		strings.HasPrefix(rawPath, "share/") ||
		strings.HasPrefix(rawPath, "qr-share/") ||
		strings.HasPrefix(rawPath, "q/") ||
		strings.HasPrefix(rawPath, "on-demand-tls/") ||
		strings.HasPrefix(rawPath, "report-recipient-confirmations/") ||
		strings.HasPrefix(rawPath, "unsubscribe/")
}

type statusResponseWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
	wroteFinal  bool
	stage       string
	kind        string
}

func (w *statusResponseWriter) SetFailure(stage, kind string) {
	if !w.wroteFinal {
		w.stage, w.kind = stage, kind
	}
}

func (w *statusResponseWriter) WriteHeader(status int) {
	if status < 200 {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	if w.wroteFinal {
		return
	}
	w.wroteHeader = true
	w.wroteFinal = true
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusResponseWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

func (w *statusResponseWriter) Flush() {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *statusResponseWriter) ReadFrom(r io.Reader) (int64, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if readerFrom, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		return readerFrom.ReadFrom(r)
	}
	return io.Copy(w.ResponseWriter, r)
}

func (w *statusResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *statusResponseWriter) statusCode() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}
