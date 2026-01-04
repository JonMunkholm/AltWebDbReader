package middleware

import (
	"log/slog"
	"net/http"
	"time"
)

// SkipPaths contains endpoints that should be logged at debug level instead of info.
// Health check endpoints are called frequently by orchestrators (every few seconds),
// so logging them at info level would create excessive noise in production logs.
// They are still logged but at debug level for when operators need to trace request details.
//
// Includes:
//   - /health, /healthz: Kubernetes liveness probes
//   - /ready, /readyz: Kubernetes readiness probes
var SkipPaths = map[string]bool{
	"/health":  true,
	"/healthz": true,
	"/ready":   true,
	"/readyz":  true,
}

// responseWriter wraps http.ResponseWriter to capture the status code and bytes written.
type responseWriter struct {
	http.ResponseWriter
	status      int
	written     int64
	wroteHeader bool
}

// WriteHeader captures the status code before writing.
func (w *responseWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	w.status = code
	w.wroteHeader = true
	w.ResponseWriter.WriteHeader(code)
}

// Write captures bytes written and ensures WriteHeader is called.
func (w *responseWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.ResponseWriter.Write(b)
	w.written += int64(n)
	return n, err
}

// Unwrap returns the underlying ResponseWriter for middleware that needs it.
// This enables compatibility with http.Flusher, http.Hijacker, etc.
func (w *responseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// RequestLogger logs every HTTP request with structured data.
// Uses slog for structured logging with the following fields:
//   - request_id: Unique request identifier (from RequestID middleware)
//   - method: HTTP method (GET, POST, etc.)
//   - path: Request URL path
//   - status: HTTP response status code
//   - duration_ms: Request processing time in milliseconds
//   - bytes: Response body size in bytes
//   - remote_addr: Client IP address
//   - user_agent: Client user agent string
//
// Health check paths (/health, /healthz, /ready, /readyz) are logged
// at debug level to reduce noise from orchestrator probes.
func RequestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		// Wrap response writer to capture status code and bytes
		wrapped := &responseWriter{
			ResponseWriter: w,
			status:         http.StatusOK, // Default if WriteHeader is never called
		}

		// Process request
		next.ServeHTTP(wrapped, r)

		// Calculate duration
		duration := time.Since(start)

		// Build log attributes
		attrs := []any{
			"request_id", GetRequestID(r.Context()),
			"method", r.Method,
			"path", r.URL.Path,
			"status", wrapped.status,
			"duration_ms", duration.Milliseconds(),
			"bytes", wrapped.written,
			"remote_addr", r.RemoteAddr,
			"user_agent", r.UserAgent(),
		}

		// Log at appropriate level
		if SkipPaths[r.URL.Path] {
			slog.Debug("request completed", attrs...)
		} else {
			slog.Info("request completed", attrs...)
		}
	})
}
