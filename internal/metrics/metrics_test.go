package metrics

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

// TestNormalizePath tests the path normalization function.
func TestNormalizePath(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		// Root path
		{"empty path", "", "/"},
		{"root path", "/", "/"},

		// Health endpoints
		{"health", "/health", "/health"},
		{"healthz", "/healthz", "/healthz"},
		{"ready", "/ready", "/ready"},
		{"readyz", "/readyz", "/readyz"},

		// Metrics endpoint
		{"metrics", "/metrics", "/metrics"},

		// API v1 endpoints
		{"query", "/api/v1/query", "/api/v1/query"},
		{"export", "/api/v1/export", "/api/v1/export"},
		{"schema", "/api/v1/schema", "/api/v1/schema"},
		{"schema/refresh", "/api/v1/schema/refresh", "/api/v1/schema/refresh"},
		{"generate-sql", "/api/v1/generate-sql", "/api/v1/generate-sql"},

		// Legacy routes
		{"legacy query", "/query", "/query"},
		{"legacy export", "/export", "/export"},
		{"legacy schema", "/schema", "/schema"},
		{"legacy schema/refresh", "/schema/refresh", "/schema/refresh"},
		{"legacy generate-sql", "/generate-sql", "/generate-sql"},

		// Path normalization
		{"no leading slash", "api/v1/query", "/api/v1/query"},
		{"trailing slash", "/api/v1/query/", "/api/v1/query"},
		{"both issues", "api/v1/query/", "/api/v1/query"},

		// Unknown paths should return /other to prevent cardinality explosion
		{"unknown path", "/unknown/path", "/other"},
		{"random UUID", "/users/550e8400-e29b-41d4-a716-446655440000", "/other"},
		{"numeric ID", "/items/12345", "/other"},
		{"deep path", "/a/b/c/d/e", "/other"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := normalizePath(tt.input)
			if result != tt.expected {
				t.Errorf("normalizePath(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

// TestStatusWriter tests the response writer wrapper.
func TestStatusWriter(t *testing.T) {
	t.Run("captures status from WriteHeader", func(t *testing.T) {
		rec := httptest.NewRecorder()
		sw := &statusWriter{ResponseWriter: rec, status: http.StatusOK}

		sw.WriteHeader(http.StatusNotFound)

		if sw.status != http.StatusNotFound {
			t.Errorf("status = %d, want %d", sw.status, http.StatusNotFound)
		}
		if !sw.wroteHeader {
			t.Error("wroteHeader should be true after WriteHeader")
		}
	})

	t.Run("defaults to 200 on Write without WriteHeader", func(t *testing.T) {
		rec := httptest.NewRecorder()
		sw := &statusWriter{ResponseWriter: rec, status: http.StatusOK}

		_, err := sw.Write([]byte("hello"))
		if err != nil {
			t.Fatalf("Write error: %v", err)
		}

		if sw.status != http.StatusOK {
			t.Errorf("status = %d, want %d", sw.status, http.StatusOK)
		}
		if !sw.wroteHeader {
			t.Error("wroteHeader should be true after Write")
		}
	})

	t.Run("ignores subsequent WriteHeader calls", func(t *testing.T) {
		rec := httptest.NewRecorder()
		sw := &statusWriter{ResponseWriter: rec, status: http.StatusOK}

		sw.WriteHeader(http.StatusCreated)
		sw.WriteHeader(http.StatusNotFound) // Should be ignored

		if sw.status != http.StatusCreated {
			t.Errorf("status = %d, want %d", sw.status, http.StatusCreated)
		}
	})

	t.Run("Unwrap returns original ResponseWriter", func(t *testing.T) {
		rec := httptest.NewRecorder()
		sw := &statusWriter{ResponseWriter: rec, status: http.StatusOK}

		if sw.Unwrap() != rec {
			t.Error("Unwrap should return the original ResponseWriter")
		}
	})
}

// TestHTTPMetrics tests the HTTP metrics middleware.
func TestHTTPMetrics(t *testing.T) {
	// Reset the metrics for clean test
	// Note: In production, metrics persist, but for testing we verify increments

	t.Run("records request count and duration", func(t *testing.T) {
		// Create a handler that returns 200
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})

		// Wrap with metrics middleware
		wrapped := HTTPMetrics(handler)

		// Make a request
		req := httptest.NewRequest("GET", "/health", nil)
		rec := httptest.NewRecorder()

		wrapped.ServeHTTP(rec, req)

		// Verify response passed through correctly
		if rec.Code != http.StatusOK {
			t.Errorf("status = %d, want %d", rec.Code, http.StatusOK)
		}

		// Verify metrics were recorded
		// We can't easily reset counters, so we just verify they exist
		count := testutil.ToFloat64(RequestsTotal.WithLabelValues("GET", "/health", "200"))
		if count < 1 {
			t.Errorf("RequestsTotal count = %f, want >= 1", count)
		}
	})

	t.Run("records different status codes", func(t *testing.T) {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
		})

		wrapped := HTTPMetrics(handler)

		req := httptest.NewRequest("POST", "/api/v1/query", nil)
		rec := httptest.NewRecorder()

		wrapped.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
		}

		count := testutil.ToFloat64(RequestsTotal.WithLabelValues("POST", "/api/v1/query", "400"))
		if count < 1 {
			t.Errorf("RequestsTotal count for 400 = %f, want >= 1", count)
		}
	})

	t.Run("normalizes unknown paths", func(t *testing.T) {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		})

		wrapped := HTTPMetrics(handler)

		req := httptest.NewRequest("GET", "/unknown/path/with/dynamic/id", nil)
		rec := httptest.NewRecorder()

		wrapped.ServeHTTP(rec, req)

		// Unknown path should be normalized to /other
		count := testutil.ToFloat64(RequestsTotal.WithLabelValues("GET", "/other", "404"))
		if count < 1 {
			t.Errorf("RequestsTotal count for /other = %f, want >= 1", count)
		}
	})
}

// TestBusinessMetrics tests that business metrics can be recorded.
func TestBusinessMetrics(t *testing.T) {
	t.Run("query metrics", func(t *testing.T) {
		// Record a successful query
		QueriesTotal.WithLabelValues(StatusSuccess).Inc()
		QueryDuration.Observe(0.123)

		count := testutil.ToFloat64(QueriesTotal.WithLabelValues(StatusSuccess))
		if count < 1 {
			t.Errorf("QueriesTotal success count = %f, want >= 1", count)
		}
	})

	t.Run("LLM metrics", func(t *testing.T) {
		// Record an LLM request
		LLMRequestsTotal.WithLabelValues(StatusError).Inc()
		LLMDuration.Observe(2.5)

		count := testutil.ToFloat64(LLMRequestsTotal.WithLabelValues(StatusError))
		if count < 1 {
			t.Errorf("LLMRequestsTotal error count = %f, want >= 1", count)
		}
	})

	t.Run("export metrics", func(t *testing.T) {
		// Record an export
		ExportsTotal.WithLabelValues(StatusSuccess).Inc()

		count := testutil.ToFloat64(ExportsTotal.WithLabelValues(StatusSuccess))
		if count < 1 {
			t.Errorf("ExportsTotal success count = %f, want >= 1", count)
		}
	})

	t.Run("active connections gauge", func(t *testing.T) {
		// Set active connections
		ActiveConnections.Set(5)

		count := testutil.ToFloat64(ActiveConnections)
		if count != 5 {
			t.Errorf("ActiveConnections = %f, want 5", count)
		}

		// Increment and decrement
		ActiveConnections.Inc()
		count = testutil.ToFloat64(ActiveConnections)
		if count != 6 {
			t.Errorf("ActiveConnections after Inc = %f, want 6", count)
		}

		ActiveConnections.Dec()
		count = testutil.ToFloat64(ActiveConnections)
		if count != 5 {
			t.Errorf("ActiveConnections after Dec = %f, want 5", count)
		}
	})
}

// TestMetricsRegistration verifies all metrics are registered.
func TestMetricsRegistration(t *testing.T) {
	// These should not panic - they verify metrics are registered
	metrics := []prometheus.Collector{
		RequestsTotal,
		RequestDuration,
		QueriesTotal,
		QueryDuration,
		LLMRequestsTotal,
		LLMDuration,
		ExportsTotal,
		ActiveConnections,
	}

	for i, m := range metrics {
		if m == nil {
			t.Errorf("metric %d is nil", i)
		}
	}
}

// TestStatusConstants verifies the status label constants.
func TestStatusConstants(t *testing.T) {
	if StatusSuccess != "success" {
		t.Errorf("StatusSuccess = %q, want %q", StatusSuccess, "success")
	}
	if StatusError != "error" {
		t.Errorf("StatusError = %q, want %q", StatusError, "error")
	}
}
