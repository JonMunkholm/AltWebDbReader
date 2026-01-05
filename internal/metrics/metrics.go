// Package metrics provides Prometheus metrics for WebDbReader.
//
// Metrics are organized into two categories:
//   - HTTP metrics: request counts, latencies, and status codes
//   - Business metrics: query execution, LLM usage, and database connections
//
// All metrics use the promauto package for automatic registration with the
// default Prometheus registry. Labels are carefully chosen to control
// cardinality and avoid metric explosion.
//
// Usage:
//
//	// In middleware:
//	metrics.RequestsTotal.WithLabelValues("POST", "/api/v1/query", "200").Inc()
//	metrics.RequestDuration.WithLabelValues("POST", "/api/v1/query").Observe(0.123)
//
//	// In handlers:
//	metrics.QueriesTotal.WithLabelValues("success").Inc()
//	metrics.QueryDuration.Observe(0.045)
package metrics

import (
	"database/sql"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// HTTP metrics track request-level statistics.
var (
	// RequestsTotal counts HTTP requests by method, path, and status code.
	// Path labels are normalized to prevent cardinality explosion from
	// dynamic path segments.
	RequestsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "http_requests_total",
			Help: "Total number of HTTP requests",
		},
		[]string{"method", "path", "status"},
	)

	// RequestDuration tracks HTTP request duration in seconds.
	// Buckets are chosen to capture typical web request latencies,
	// from fast cache hits (5ms) to slow database queries (10s).
	RequestDuration = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "http_request_duration_seconds",
			Help:    "HTTP request duration in seconds",
			Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10},
		},
		[]string{"method", "path"},
	)
)

// Business metrics track application-specific operations.
var (
	// QueriesTotal counts SQL query executions by outcome.
	// The status label is "success" or "error".
	QueriesTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "queries_total",
			Help: "Total SQL queries executed",
		},
		[]string{"status"},
	)

	// QueryDuration tracks SQL query execution duration in seconds.
	// Buckets extend to 30s to capture slow queries that may need optimization.
	QueryDuration = promauto.NewHistogram(
		prometheus.HistogramOpts{
			Name:    "query_duration_seconds",
			Help:    "SQL query execution duration in seconds",
			Buckets: []float64{.01, .05, .1, .25, .5, 1, 2.5, 5, 10, 30},
		},
	)

	// LLMRequestsTotal counts LLM API requests by outcome.
	// The status label is "success" or "error".
	LLMRequestsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "llm_requests_total",
			Help: "Total LLM API requests",
		},
		[]string{"status"},
	)

	// LLMDuration tracks LLM API request duration in seconds.
	// Buckets extend to 60s since LLM requests can be slow.
	LLMDuration = promauto.NewHistogram(
		prometheus.HistogramOpts{
			Name:    "llm_request_duration_seconds",
			Help:    "LLM API request duration in seconds",
			Buckets: []float64{.1, .25, .5, 1, 2.5, 5, 10, 30, 60},
		},
	)

	// ExportsTotal counts CSV export operations by outcome.
	ExportsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "exports_total",
			Help: "Total CSV export operations",
		},
		[]string{"status"},
	)
)

// RegisterDBMetrics registers database connection metrics.
// This must be called after database initialization to provide
// real-time connection pool statistics via GaugeFunc.
//
// The db_connections_active metric reads from db.Stats().InUse,
// providing an accurate count of connections currently in use.
func RegisterDBMetrics(db *sql.DB) {
	prometheus.MustRegister(prometheus.NewGaugeFunc(
		prometheus.GaugeOpts{
			Name: "db_connections_active",
			Help: "Number of active database connections",
		},
		func() float64 {
			return float64(db.Stats().InUse)
		},
	))
}

// Status label constants for consistency.
const (
	StatusSuccess = "success"
	StatusError   = "error"
)
