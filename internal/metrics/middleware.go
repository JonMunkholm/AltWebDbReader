package metrics

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// statusWriter wraps http.ResponseWriter to capture the status code.
// This is necessary because the standard ResponseWriter doesn't expose
// the status code after WriteHeader is called.
type statusWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

// WriteHeader captures the status code before writing it.
func (w *statusWriter) WriteHeader(code int) {
	if !w.wroteHeader {
		w.status = code
		w.wroteHeader = true
	}
	w.ResponseWriter.WriteHeader(code)
}

// Write captures 200 status if WriteHeader wasn't called explicitly.
func (w *statusWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.status = http.StatusOK
		w.wroteHeader = true
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap returns the original ResponseWriter for middleware compatibility.
// This is required for http.ResponseController and other unwrapping utilities.
func (w *statusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// HTTPMetrics returns middleware that records HTTP request metrics.
// It captures request count, duration, method, path, and status code.
//
// The metricsPath parameter specifies the path used for the metrics endpoint,
// allowing proper normalization regardless of configuration.
//
// Path normalization prevents cardinality explosion by grouping dynamic
// segments. For example, UUIDs and numeric IDs are not included as labels.
func HTTPMetrics(metricsPath string) func(http.Handler) http.Handler {
	// Default to /metrics if not specified
	if metricsPath == "" {
		metricsPath = "/metrics"
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()

			// Wrap response writer to capture status code
			wrapped := &statusWriter{
				ResponseWriter: w,
				status:         http.StatusOK, // Default if WriteHeader never called
			}

			// Process request
			next.ServeHTTP(wrapped, r)

			// Record metrics
			duration := time.Since(start).Seconds()
			status := strconv.Itoa(wrapped.status)
			path := normalizePathWithMetrics(r.URL.Path, metricsPath)

			RequestsTotal.WithLabelValues(r.Method, path, status).Inc()
			RequestDuration.WithLabelValues(r.Method, path).Observe(duration)
		})
	}
}

// normalizePathWithMetrics reduces label cardinality by normalizing dynamic path segments.
// It keeps the route structure but removes variable parts that would cause
// metric explosion (like user IDs, UUIDs, etc.).
//
// The metricsPath parameter ensures the configured metrics endpoint is recognized
// as a known static path, regardless of its configured value.
//
// Examples:
//   - /api/v1/query          -> /api/v1/query
//   - /health                -> /health
//   - /api/v1/users/123      -> /api/v1/users/:id (if we had such routes)
//
// Currently WebDbReader has static routes, so this function primarily
// ensures consistency and prepares for future dynamic routes.
func normalizePathWithMetrics(path, metricsPath string) string {
	// Normalize empty path to root
	if path == "" {
		return "/"
	}

	// Ensure leading slash
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	// Remove trailing slash (except for root)
	if len(path) > 1 && strings.HasSuffix(path, "/") {
		path = strings.TrimSuffix(path, "/")
	}

	// Check if this is the configured metrics path
	if path == metricsPath {
		return path
	}

	// Known static paths - return as-is for performance
	// This covers all current WebDbReader routes
	switch path {
	case "/",
		"/health", "/healthz", "/ready", "/readyz",
		"/api/v1/query", "/api/v1/export", "/api/v1/schema",
		"/api/v1/schema/refresh", "/api/v1/generate-sql",
		// Legacy routes (redirects)
		"/query", "/export", "/schema", "/schema/refresh", "/generate-sql":
		return path
	}

	// For unknown paths, return a generic label to prevent cardinality explosion
	// This handles 404s and any future dynamic routes
	return "/other"
}
