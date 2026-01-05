// Package router provides HTTP routing configuration for WebDbReader.
//
// The router is declarative and easy to read. It accepts a Handlers
// implementation and applies middleware (authentication, rate limiting,
// security) based on configuration.
//
// Usage:
//
//	h := handlers.NewHandler(db, tmpl, schema, llm, cfg)
//	r := router.New(h, router.Config{Auth: authCfg, Security: router.DefaultSecurityConfig()})
//	http.ListenAndServe(":8080", r)
package router

import (
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"runtime/debug"
	"strconv"
	"strings"

	"github.com/JonMunkholm/WebDbReader/internal/auth"
	"github.com/JonMunkholm/WebDbReader/internal/metrics"
	"github.com/JonMunkholm/WebDbReader/internal/middleware"
	"github.com/JonMunkholm/WebDbReader/internal/ratelimit"
	"github.com/JonMunkholm/WebDbReader/internal/response"
	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Default security settings.
const (
	DefaultMaxBodySize = 64 * 1024 // 64KB for queries/exports
	DefaultCSRFEnabled = true
	SmallBodySize      = 16 * 1024 // 16KB for LLM prompts
	MinimalBodySize    = 1024      // 1KB for no-body endpoints
)

// Default CORS settings.
const (
	DefaultCORSMaxAge = 86400 // 24 hours preflight cache
)

// Default CORS allowed headers.
var defaultCORSHeaders = []string{
	"Content-Type",
	"Authorization",
	"X-API-Key",
	"Accept",
	"Origin",
}

// Default CORS allowed methods.
var defaultCORSMethods = []string{"GET", "POST", "OPTIONS"}

// Handlers defines the HTTP handlers required by the router.
// This interface decouples the router from the concrete handler implementation.
type Handlers interface {
	// Health endpoints (Kubernetes probes) - bypass auth/rate-limiting
	Health(w http.ResponseWriter, r *http.Request)
	Ready(w http.ResponseWriter, r *http.Request)

	// Application endpoints
	Index(w http.ResponseWriter, r *http.Request)
	Query(w http.ResponseWriter, r *http.Request)
	ExportCSV(w http.ResponseWriter, r *http.Request)
	Schema(w http.ResponseWriter, r *http.Request)
	SchemaRefresh(w http.ResponseWriter, r *http.Request)
	GenerateSQL(w http.ResponseWriter, r *http.Request)
}

// SecurityConfig holds security middleware settings.
type SecurityConfig struct {
	CSRFEnabled bool  // Require application/json Content-Type for POST requests
	MaxBodySize int64 // Maximum request body size in bytes
}

// DefaultSecurityConfig returns secure defaults.
func DefaultSecurityConfig() SecurityConfig {
	return SecurityConfig{
		CSRFEnabled: DefaultCSRFEnabled,
		MaxBodySize: DefaultMaxBodySize,
	}
}

// SecurityConfigFromEnv loads security configuration from environment variables.
// Environment variables:
//   - CSRF_ENABLED: "true" or "false" (default: true)
//   - MAX_BODY_SIZE: bytes as integer (default: 65536)
func SecurityConfigFromEnv() SecurityConfig {
	cfg := DefaultSecurityConfig()

	if v := strings.TrimSpace(os.Getenv("CSRF_ENABLED")); v != "" {
		cfg.CSRFEnabled = strings.ToLower(v) != "false" && v != "0"
	}

	if v := strings.TrimSpace(os.Getenv("MAX_BODY_SIZE")); v != "" {
		if size, err := strconv.ParseInt(v, 10, 64); err == nil && size > 0 {
			cfg.MaxBodySize = size
		}
	}

	return cfg
}

// CORSConfig holds CORS middleware settings.
type CORSConfig struct {
	Enabled     bool     // Enable CORS middleware
	Origins     []string // Allowed origins, ["*"] for all
	Methods     []string // Allowed HTTP methods
	Headers     []string // Allowed request headers
	MaxAge      int      // Preflight cache duration in seconds
	Credentials bool     // Allow credentials (cookies, auth headers)
	Strict      bool     // Fail startup on invalid configuration (e.g., credentials + wildcard)
}

// DefaultCORSConfig returns conservative defaults with CORS disabled.
// When enabled via environment, origins default to "*" for development.
func DefaultCORSConfig() CORSConfig {
	return CORSConfig{
		Enabled:     false,
		Origins:     []string{"*"},
		Methods:     append([]string{}, defaultCORSMethods...),
		Headers:     append([]string{}, defaultCORSHeaders...),
		MaxAge:      DefaultCORSMaxAge,
		Credentials: false,
		Strict:      false,
	}
}

// CORSConfigFromEnv loads CORS configuration from environment variables.
// Environment variables:
//   - CORS_ENABLED: "true" or "false" (default: false)
//   - CORS_ORIGINS: comma-separated list of allowed origins (default: *)
//   - CORS_METHODS: comma-separated list of allowed methods (default: GET,POST,OPTIONS)
//   - CORS_HEADERS: comma-separated list of allowed headers (default: common headers)
//   - CORS_MAX_AGE: preflight cache duration in seconds (default: 86400)
//   - CORS_CREDENTIALS: "true" or "false" (default: false)
//   - CORS_STRICT: "true" or "false" (default: false) - fail startup on invalid config
func CORSConfigFromEnv() CORSConfig {
	cfg := DefaultCORSConfig()

	if v := strings.TrimSpace(os.Getenv("CORS_ENABLED")); v != "" {
		cfg.Enabled = parseBoolEnv(v)
	}

	if v := strings.TrimSpace(os.Getenv("CORS_ORIGINS")); v != "" {
		cfg.Origins = splitAndTrim(v, ",")
	}

	if v := strings.TrimSpace(os.Getenv("CORS_METHODS")); v != "" {
		cfg.Methods = splitAndTrim(v, ",")
	}

	if v := strings.TrimSpace(os.Getenv("CORS_HEADERS")); v != "" {
		cfg.Headers = splitAndTrim(v, ",")
	}

	if v := strings.TrimSpace(os.Getenv("CORS_MAX_AGE")); v != "" {
		if age, err := strconv.Atoi(v); err == nil && age >= 0 {
			cfg.MaxAge = age
		}
	}

	if v := strings.TrimSpace(os.Getenv("CORS_CREDENTIALS")); v != "" {
		cfg.Credentials = parseBoolEnv(v)
	}

	if v := strings.TrimSpace(os.Getenv("CORS_STRICT")); v != "" {
		cfg.Strict = parseBoolEnv(v)
	}

	return cfg
}

// ErrCORSCredentialsWithWildcard indicates an invalid CORS configuration where
// credentials are enabled with wildcard origins.
var ErrCORSCredentialsWithWildcard = errors.New("CORS credentials cannot be used with wildcard origins; browsers will reject these responses")

// ValidateCORSConfig checks the CORS configuration for common misconfigurations.
// Returns an error if credentials are enabled with wildcard origins, which browsers reject.
func ValidateCORSConfig(cfg CORSConfig) error {
	// Only validate if CORS is enabled
	if !cfg.Enabled {
		return nil
	}

	// Check for credentials + wildcard misconfiguration
	if cfg.Credentials {
		for _, origin := range cfg.Origins {
			if origin == "*" {
				return ErrCORSCredentialsWithWildcard
			}
		}
	}

	return nil
}

// parseBoolEnv parses common boolean representations from environment variables.
// Returns true for "true", "1", "yes" (case-insensitive).
func parseBoolEnv(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	return s == "true" || s == "1" || s == "yes"
}

// splitAndTrim splits a string by separator and trims whitespace from each part.
func splitAndTrim(s, sep string) []string {
	parts := strings.Split(s, sep)
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

// MetricsConfig holds Prometheus metrics configuration.
type MetricsConfig struct {
	Enabled     bool   // Enable metrics collection and /metrics endpoint
	Path        string // Path for metrics endpoint (default: /metrics)
	RequireAuth bool   // Require main app authentication for metrics (default: true for security)
	AuthToken   string // Optional separate bearer token for metrics scraping (overrides RequireAuth)
}

// DefaultMetricsConfig returns the default metrics configuration.
// SECURITY: Metrics require authentication by default to prevent information disclosure.
func DefaultMetricsConfig() MetricsConfig {
	return MetricsConfig{
		Enabled:     true,
		Path:        "/metrics",
		RequireAuth: true, // Secure by default - metrics expose sensitive operational data
		AuthToken:   "",   // No separate token by default; use main auth
	}
}

// MetricsConfigFromEnv loads metrics configuration from environment variables.
// Environment variables:
//   - METRICS_ENABLED: "true" or "false" (default: true)
//   - METRICS_PATH: path for metrics endpoint (default: /metrics)
//   - METRICS_REQUIRE_AUTH: "true" or "false" (default: true for security)
//   - METRICS_AUTH_TOKEN: optional bearer token for metrics scraping (overrides RequireAuth)
func MetricsConfigFromEnv() MetricsConfig {
	cfg := DefaultMetricsConfig()

	if v := strings.TrimSpace(os.Getenv("METRICS_ENABLED")); v != "" {
		// Default is true, so only disable if explicitly set to false/0/no
		cfg.Enabled = parseBoolEnv(v) || v == ""
	}

	if v := strings.TrimSpace(os.Getenv("METRICS_PATH")); v != "" {
		// Ensure path starts with /
		if !strings.HasPrefix(v, "/") {
			v = "/" + v
		}
		cfg.Path = v
	}

	// SECURITY: RequireAuth defaults to true. Only disable if explicitly set to false.
	if v := strings.TrimSpace(os.Getenv("METRICS_REQUIRE_AUTH")); v != "" {
		cfg.RequireAuth = parseBoolEnv(v)
	}

	// Optional separate bearer token for metrics scraping (e.g., Prometheus)
	// When set, this takes precedence over RequireAuth
	if v := strings.TrimSpace(os.Getenv("METRICS_AUTH_TOKEN")); v != "" {
		cfg.AuthToken = v
	}

	return cfg
}

// Config holds router configuration.
type Config struct {
	Auth     auth.Config
	Security SecurityConfig
	CORS     CORSConfig
	Metrics  MetricsConfig
}

// panicRecovery catches panics in handlers, logs the stack trace,
// and returns a safe 500 response without leaking internal details.
func panicRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if err := recover(); err != nil {
				// Log full panic with stack trace for debugging
				slog.Error("panic recovered",
					"method", r.Method,
					"path", r.URL.Path,
					"error", err,
					"stack", string(debug.Stack()),
				)

				// Return safe JSON error - never expose internal details
				response.Write(w, http.StatusInternalServerError, response.Err(response.CodeInternalError, "Internal server error"))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// csrfProtection requires application/json Content-Type for state-changing requests.
// This prevents CSRF attacks because browsers cannot set Content-Type: application/json
// in cross-origin form submissions or simple requests.
func csrfProtection(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Safe methods don't need CSRF protection
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}

		// Require Content-Type: application/json for state-changing requests
		contentType := r.Header.Get("Content-Type")
		if !strings.HasPrefix(contentType, "application/json") {
			response.Write(w, http.StatusUnsupportedMediaType, response.Err(response.CodeInvalidContentType, "Content-Type must be application/json"))
			return
		}

		next.ServeHTTP(w, r)
	})
}

// corsMiddleware handles CORS preflight and regular requests.
// It validates origins against the allowlist and sets appropriate headers.
//
// Security notes:
//   - When Credentials is true, Origin cannot be "*" (browser requirement)
//   - Origins are validated against allowlist, not blindly reflected
//   - Preflight requests return 204 No Content
func corsMiddleware(cfg CORSConfig) func(http.Handler) http.Handler {
	// Pre-compute for efficiency
	allowAll := len(cfg.Origins) == 1 && cfg.Origins[0] == "*"
	originSet := make(map[string]bool, len(cfg.Origins))
	for _, o := range cfg.Origins {
		originSet[o] = true
	}
	methodsHeader := strings.Join(cfg.Methods, ", ")
	headersHeader := strings.Join(cfg.Headers, ", ")
	maxAgeHeader := strconv.Itoa(cfg.MaxAge)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")

			// No Origin header = same-origin request, skip CORS processing
			if origin == "" {
				next.ServeHTTP(w, r)
				return
			}

			// Determine if origin is allowed
			var allowedOrigin string
			if allowAll && !cfg.Credentials {
				// Wildcard allowed only without credentials
				allowedOrigin = "*"
			} else if originSet[origin] {
				// Origin is in allowlist - reflect it back
				allowedOrigin = origin
			}

			// Origin not allowed - don't set CORS headers
			if allowedOrigin == "" {
				// For preflight, return 403; for regular requests, proceed without CORS headers
				if r.Method == http.MethodOptions {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				next.ServeHTTP(w, r)
				return
			}

			// Set CORS headers
			w.Header().Set("Access-Control-Allow-Origin", allowedOrigin)
			w.Header().Set("Access-Control-Allow-Methods", methodsHeader)
			w.Header().Set("Access-Control-Allow-Headers", headersHeader)
			w.Header().Set("Access-Control-Max-Age", maxAgeHeader)

			if cfg.Credentials {
				w.Header().Set("Access-Control-Allow-Credentials", "true")
			}

			// Vary header for caching correctness
			w.Header().Add("Vary", "Origin")

			// Handle preflight
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// deprecatedRedirect returns a handler that redirects to the new versioned path.
// It sets appropriate headers to indicate deprecation:
//   - Location: new path
//   - Deprecation: true
//   - Link: <new path>; rel="successor-version"
//
// Uses HTTP 308 for POST/PUT/DELETE/PATCH (preserves method) and 301 for GET/HEAD.
func deprecatedRedirect(newPath string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Deprecation", "true")
		w.Header().Set("Link", "<"+newPath+`>; rel="successor-version"`)
		w.Header().Set("Location", newPath)

		// Use 308 for methods that must preserve the HTTP method
		// Use 301 for safe methods (GET, HEAD)
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			w.WriteHeader(http.StatusMovedPermanently) // 301
		default:
			w.WriteHeader(http.StatusPermanentRedirect) // 308
		}
	}
}

// maxBodySize limits request body size to prevent memory exhaustion attacks.
// Returns a middleware that wraps the request body with http.MaxBytesReader.
func maxBodySize(maxBytes int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Only limit requests with bodies
			if r.ContentLength > maxBytes {
				response.Write(w, http.StatusRequestEntityTooLarge, response.Err(response.CodeBodyTooLarge, "Request body too large"))
				return
			}

			// Wrap body to enforce limit during read (handles chunked encoding)
			r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
			next.ServeHTTP(w, r)
		})
	}
}

// metricsAuth returns middleware that requires a bearer token for /metrics endpoint.
// This allows Prometheus and other scrapers to authenticate without main app credentials.
// Uses constant-time comparison to prevent timing attacks.
func metricsAuth(token string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			auth := r.Header.Get("Authorization")

			// Check for "Bearer <token>" format
			if !strings.HasPrefix(auth, "Bearer ") {
				w.Header().Set("WWW-Authenticate", `Bearer realm="metrics"`)
				response.Write(w, http.StatusUnauthorized, response.Err(response.CodeAuthRequired, "Metrics authentication required"))
				return
			}

			providedToken := strings.TrimPrefix(auth, "Bearer ")

			// Constant-time comparison to prevent timing attacks
			if !secureCompare(providedToken, token) {
				w.Header().Set("WWW-Authenticate", `Bearer realm="metrics"`)
				response.Write(w, http.StatusUnauthorized, response.Err(response.CodeAuthRequired, "Invalid metrics token"))
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// secureCompare performs constant-time string comparison to prevent timing attacks.
func secureCompare(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// New creates a chi.Router with all routes and middleware configured.
//
// Global middleware stack (applied to all routes in order):
//  1. Panic recovery (catches panics, logs stack trace, returns safe 500)
//  2. Request ID (adds unique request ID to context and X-Request-ID header)
//  3. Request logging (structured logging with request ID, method, path, status, duration)
//  4. Metrics (Prometheus HTTP metrics, if enabled)
//
// Application middleware stack (applied after global, in order):
//  1. CORS (if configured via CORS.Enabled, handles preflight before auth)
//  2. Authentication (if configured via Auth.Enabled())
//  3. CSRF protection (if configured via Security.CSRFEnabled)
//  4. Global rate limiting (60 req/min, burst of 10)
//
// Health endpoints (/health, /healthz, /ready, /readyz):
//   - Only panic recovery middleware (no auth, CSRF, or rate limiting)
//   - Must always be accessible for Kubernetes probes
//
// Per-route middleware:
//   - Body size limits (configured per endpoint)
//   - Stricter rate limiting for expensive endpoints
//
// Routes:
//   - GET  /health       - Liveness probe
//   - GET  /healthz      - Liveness probe (K8s convention)
//   - GET  /ready        - Readiness probe
//   - GET  /readyz       - Readiness probe (K8s convention)
//   - GET  /metrics      - Prometheus metrics (if enabled)
//   - GET  /             - Main page (UI, not versioned)
//
// Versioned API routes (/api/v1):
//   - POST /api/v1/query          - Execute SQL query (64KB body limit)
//   - POST /api/v1/export         - Export query results as CSV (64KB body limit)
//   - GET  /api/v1/schema         - Get database schema
//   - POST /api/v1/schema/refresh - Refresh schema cache (1KB body limit)
//   - POST /api/v1/generate-sql   - LLM SQL generation (16KB body limit, stricter rate limit)
//
// Legacy routes (deprecated, redirect to versioned):
//   - POST /query        -> 308 redirect to /api/v1/query
//   - POST /export       -> 308 redirect to /api/v1/export
//   - GET  /schema       -> 301 redirect to /api/v1/schema
//   - POST /schema/refresh -> 308 redirect to /api/v1/schema/refresh
//   - POST /generate-sql -> 308 redirect to /api/v1/generate-sql
func New(h Handlers, cfg Config) chi.Router {
	// Validate CORS configuration before creating router
	if err := ValidateCORSConfig(cfg.CORS); err != nil {
		slog.Warn("CORS configuration issue detected",
			"error", err.Error(),
			"credentials", cfg.CORS.Credentials,
			"origins", cfg.CORS.Origins,
			"recommendation", "either disable credentials or specify explicit origins instead of wildcard")
		if cfg.CORS.Strict {
			panic("CORS configuration error: " + err.Error())
		}
	}

	r := chi.NewRouter()

	// Panic recovery must be first to catch panics from all subsequent middleware
	r.Use(panicRecovery)

	// Request ID - adds unique ID to context and response header for tracing
	r.Use(middleware.RequestID)

	// Request logging - logs all requests with structured data
	// Health endpoints are logged at debug level to reduce noise
	r.Use(middleware.RequestLogger)

	// Metrics middleware - collect HTTP metrics for all requests (if enabled)
	// This runs early to capture accurate timing including auth/rate-limiting
	if cfg.Metrics.Enabled {
		r.Use(metrics.HTTPMetrics(cfg.Metrics.Path))
	}

	// Health endpoints - global middleware only (panic recovery, request ID, logging, metrics)
	// No auth/CSRF/rate-limiting. Logging uses debug level to reduce noise.
	// These must always be accessible for Kubernetes probes and load balancers
	r.Get("/health", h.Health)
	r.Get("/healthz", h.Health)
	r.Get("/ready", h.Ready)
	r.Get("/readyz", h.Ready)

	// Metrics endpoint configuration
	// SECURITY: By default, metrics require authentication to prevent information disclosure.
	// Metrics expose operational data (request rates, latencies, query patterns) that could
	// help attackers understand usage patterns and identify attack windows.
	if cfg.Metrics.Enabled {
		metricsPath := cfg.Metrics.Path
		if metricsPath == "" {
			metricsPath = "/metrics"
		}

		metricsHandler := promhttp.Handler()

		switch {
		case cfg.Metrics.AuthToken != "":
			// Option 1: Dedicated bearer token for metrics scraping (e.g., Prometheus)
			// This takes precedence over RequireAuth, allowing separate credentials
			r.With(metricsAuth(cfg.Metrics.AuthToken)).Get(metricsPath, metricsHandler.ServeHTTP)
			slog.Info("metrics endpoint secured with dedicated token", "path", metricsPath)

		case cfg.Metrics.RequireAuth && cfg.Auth.Enabled():
			// Option 2: Use main app authentication for metrics
			// Metrics will be registered in the authenticated group below
			// (handled separately to share auth middleware)
			slog.Info("metrics endpoint secured with main authentication", "path", metricsPath)

		case cfg.Metrics.RequireAuth && !cfg.Auth.Enabled():
			// RequireAuth is true but main auth is disabled - log warning and serve publicly
			slog.Warn("SECURITY: metrics endpoint is public because auth is disabled",
				"path", metricsPath,
				"recommendation", "set METRICS_AUTH_TOKEN or enable main authentication")
			r.Get(metricsPath, metricsHandler.ServeHTTP)

		default:
			// Option 3: Explicitly public metrics (RequireAuth=false)
			slog.Warn("SECURITY: metrics endpoint is publicly accessible",
				"path", metricsPath,
				"recommendation", "set METRICS_REQUIRE_AUTH=true or METRICS_AUTH_TOKEN for production")
			r.Get(metricsPath, metricsHandler.ServeHTTP)
		}
	}

	// Metrics endpoint with main auth (when RequireAuth=true and no AuthToken)
	// This group only has auth - no CSRF (GET requests) and no rate limiting (frequent scraping)
	if cfg.Metrics.Enabled && cfg.Metrics.RequireAuth && cfg.Metrics.AuthToken == "" && cfg.Auth.Enabled() {
		r.Group(func(r chi.Router) {
			r.Use(auth.Middleware(cfg.Auth))

			metricsPath := cfg.Metrics.Path
			if metricsPath == "" {
				metricsPath = "/metrics"
			}
			r.Get(metricsPath, promhttp.Handler().ServeHTTP)
		})
	}

	// Application routes with full middleware stack
	r.Group(func(r chi.Router) {
		// CORS middleware must come before auth so preflight requests succeed
		if cfg.CORS.Enabled {
			r.Use(corsMiddleware(cfg.CORS))
		}

		// Authentication middleware (if configured)
		if cfg.Auth.Enabled() {
			r.Use(auth.Middleware(cfg.Auth))
		}

		// CSRF protection (if enabled)
		if cfg.Security.CSRFEnabled {
			r.Use(csrfProtection)
		}

		// Global rate limiting: 60 req/min with burst of 10
		r.Use(ratelimit.New(ratelimit.DefaultConfig()))

		// UI route (not versioned - this serves the HTML page)
		r.Get("/", h.Index)

		// ==================================================================
		// Versioned API routes (/api/v1)
		// ==================================================================
		r.Route("/api/v1", func(api chi.Router) {
			// Query and export: standard body limit
			api.With(maxBodySize(cfg.Security.MaxBodySize)).Post("/query", h.Query)
			api.With(maxBodySize(cfg.Security.MaxBodySize)).Post("/export", h.ExportCSV)

			api.Get("/schema", h.Schema)

			// Schema refresh: minimal body (no payload expected)
			api.With(maxBodySize(MinimalBodySize)).Post("/schema/refresh", h.SchemaRefresh)

			// LLM endpoint: smaller body limit + stricter rate limit
			api.With(
				maxBodySize(SmallBodySize),
				ratelimit.New(ratelimit.StrictConfig()),
			).Post("/generate-sql", h.GenerateSQL)
		})

		// ==================================================================
		// Legacy routes (deprecated - redirect to versioned endpoints)
		// ==================================================================
		r.Post("/query", deprecatedRedirect("/api/v1/query"))
		r.Post("/export", deprecatedRedirect("/api/v1/export"))
		r.Get("/schema", deprecatedRedirect("/api/v1/schema"))
		r.Post("/schema/refresh", deprecatedRedirect("/api/v1/schema/refresh"))
		r.Post("/generate-sql", deprecatedRedirect("/api/v1/generate-sql"))
	})

	return r
}
