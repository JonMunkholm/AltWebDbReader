package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/JonMunkholm/WebDbReader/internal/response"
)

// Health check thresholds.
const (
	// DatabaseTimeout is the maximum time to wait for a database ping.
	DatabaseTimeout = 2 * time.Second

	// DegradedThreshold is the latency above which the database is considered degraded.
	DegradedThreshold = 500 * time.Millisecond
)

// Status constants for health responses.
const (
	StatusOK        = "ok"
	StatusDegraded  = "degraded"
	StatusUnhealthy = "unhealthy"
)

// HealthData represents liveness probe data.
type HealthData struct {
	Status    string `json:"status"`
	Timestamp string `json:"timestamp"`
}

// Health handles liveness probe requests.
// It returns immediately with status 200 if the process is running.
// No external dependencies are checked - this is purely a process liveness check.
//
// Routes: GET /health, GET /healthz
func (h *Handler) Health(w http.ResponseWriter, r *http.Request) {
	data := HealthData{
		Status:    StatusOK,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}
	response.Write(w, http.StatusOK, response.OK(data))
}

// CheckResult represents the result of a single health check.
type CheckResult struct {
	Status    string `json:"status"`
	LatencyMs int64  `json:"latency_ms,omitempty"`
	Error     string `json:"error,omitempty"`
}

// ReadyData represents readiness probe data.
type ReadyData struct {
	Status    string                 `json:"status"`
	Timestamp string                 `json:"timestamp"`
	Checks    map[string]CheckResult `json:"checks"`
}

// Ready handles readiness probe requests.
// It checks that the service can handle requests by verifying database connectivity.
//
// Response codes:
//   - 200: Ready to serve traffic (status: "ok" or "degraded")
//   - 503: Not ready to serve traffic (status: "unhealthy")
//
// Graceful degradation:
//   - If database responds within threshold: status "ok"
//   - If database responds but slowly: status "degraded" (still 200)
//   - If database fails or times out: status "unhealthy" (503)
//
// Routes: GET /ready, GET /readyz
func (h *Handler) Ready(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	checks := make(map[string]CheckResult)

	// Check database connectivity with timeout
	dbCheck := h.checkDatabase(r.Context())
	checks["database"] = dbCheck

	// Determine overall status
	status := StatusOK
	httpStatus := http.StatusOK

	switch dbCheck.Status {
	case StatusDegraded:
		status = StatusDegraded
	case StatusUnhealthy:
		status = StatusUnhealthy
		httpStatus = http.StatusServiceUnavailable
	}

	data := ReadyData{
		Status:    status,
		Timestamp: now.Format(time.RFC3339),
		Checks:    checks,
	}
	response.Write(w, httpStatus, response.OK(data))
}

// checkDatabase pings the database and returns a health check result.
func (h *Handler) checkDatabase(parentCtx context.Context) CheckResult {
	ctx, cancel := context.WithTimeout(parentCtx, DatabaseTimeout)
	defer cancel()

	start := time.Now()
	err := h.db.PingContext(ctx)
	latency := time.Since(start)

	if err != nil {
		return CheckResult{
			Status:    StatusUnhealthy,
			LatencyMs: latency.Milliseconds(),
			Error:     "database connection failed",
		}
	}

	// Determine if response time indicates degradation
	if latency > DegradedThreshold {
		return CheckResult{
			Status:    StatusDegraded,
			LatencyMs: latency.Milliseconds(),
		}
	}

	return CheckResult{
		Status:    StatusOK,
		LatencyMs: latency.Milliseconds(),
	}
}
