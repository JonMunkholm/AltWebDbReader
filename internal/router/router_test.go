package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/JonMunkholm/WebDbReader/internal/auth"
)

func TestPanicRecovery(t *testing.T) {
	// Handler that panics
	panicHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("test panic")
	})

	// Wrap with panic recovery
	handler := panicRecovery(panicHandler)

	// Make request
	req := httptest.NewRequest("GET", "/test", nil)
	rec := httptest.NewRecorder()

	// Should not panic - recovery middleware catches it
	handler.ServeHTTP(rec, req)

	// Verify status code
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("expected status 500, got %d", rec.Code)
	}

	// Verify content type
	contentType := rec.Header().Get("Content-Type")
	if contentType != "application/json" {
		t.Errorf("expected Content-Type application/json, got %s", contentType)
	}

	// Verify response body structure (new envelope format)
	var resp struct {
		Success bool `json:"success"`
		Error   struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode JSON response: %v", err)
	}

	if resp.Success {
		t.Error("expected success to be false")
	}

	if resp.Error.Message != "Internal server error" {
		t.Errorf("expected error message 'Internal server error', got %q", resp.Error.Message)
	}

	if resp.Error.Code != "INTERNAL_ERROR" {
		t.Errorf("expected error code 'INTERNAL_ERROR', got %q", resp.Error.Code)
	}

	// Verify no stack trace in response
	body := rec.Body.String()
	if strings.Contains(body, "goroutine") || strings.Contains(body, "panic") || strings.Contains(body, ".go:") {
		t.Error("response body should not contain stack trace information")
	}
}

func TestPanicRecovery_NoPanic(t *testing.T) {
	// Handler that succeeds
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	})

	// Wrap with panic recovery
	handler := panicRecovery(okHandler)

	req := httptest.NewRequest("GET", "/test", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}

	if rec.Body.String() != "ok" {
		t.Errorf("expected body 'ok', got %q", rec.Body.String())
	}
}

// =============================================================================
// CSRF Protection Tests
// =============================================================================

func TestCSRFProtection_AllowsSafeMethods(t *testing.T) {
	handler := csrfProtection(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	safeMethods := []string{"GET", "HEAD", "OPTIONS"}
	for _, method := range safeMethods {
		t.Run(method, func(t *testing.T) {
			req := httptest.NewRequest(method, "/test", nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Errorf("%s request should be allowed without Content-Type, got status %d", method, rec.Code)
			}
		})
	}
}

func TestCSRFProtection_RequiresJSONForPOST(t *testing.T) {
	handler := csrfProtection(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	tests := []struct {
		name        string
		contentType string
		wantStatus  int
	}{
		{"application/json allowed", "application/json", http.StatusOK},
		{"application/json with charset allowed", "application/json; charset=utf-8", http.StatusOK},
		{"form-urlencoded blocked", "application/x-www-form-urlencoded", http.StatusUnsupportedMediaType},
		{"multipart/form-data blocked", "multipart/form-data", http.StatusUnsupportedMediaType},
		{"text/plain blocked", "text/plain", http.StatusUnsupportedMediaType},
		{"empty content-type blocked", "", http.StatusUnsupportedMediaType},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/test", strings.NewReader("{}"))
			if tt.contentType != "" {
				req.Header.Set("Content-Type", tt.contentType)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Errorf("Content-Type %q: expected status %d, got %d", tt.contentType, tt.wantStatus, rec.Code)
			}
		})
	}
}

func TestCSRFProtection_BlocksOtherMethods(t *testing.T) {
	handler := csrfProtection(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	unsafeMethods := []string{"POST", "PUT", "DELETE", "PATCH"}
	for _, method := range unsafeMethods {
		t.Run(method+"_without_json", func(t *testing.T) {
			req := httptest.NewRequest(method, "/test", strings.NewReader("data"))
			req.Header.Set("Content-Type", "text/plain")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusUnsupportedMediaType {
				t.Errorf("%s without JSON Content-Type should be blocked, got status %d", method, rec.Code)
			}
		})

		t.Run(method+"_with_json", func(t *testing.T) {
			req := httptest.NewRequest(method, "/test", strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Errorf("%s with JSON Content-Type should be allowed, got status %d", method, rec.Code)
			}
		})
	}
}

func TestCSRFProtection_JSONErrorResponse(t *testing.T) {
	handler := csrfProtection(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest("POST", "/test", strings.NewReader("data"))
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	// Verify JSON response
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("expected Content-Type application/json, got %s", ct)
	}

	var resp struct {
		Success bool `json:"success"`
		Error   struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode JSON response: %v", err)
	}

	if resp.Error.Code != "INVALID_CONTENT_TYPE" {
		t.Errorf("expected code INVALID_CONTENT_TYPE, got %q", resp.Error.Code)
	}
}

// =============================================================================
// Body Size Limit Tests
// =============================================================================

func TestMaxBodySize_AllowsSmallBodies(t *testing.T) {
	handler := maxBodySize(1024)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest("POST", "/test", strings.NewReader("small body"))
	req.Header.Set("Content-Length", "10")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200 for small body, got %d", rec.Code)
	}
}

func TestMaxBodySize_BlocksLargeBodies(t *testing.T) {
	handler := maxBodySize(100)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Create body larger than limit
	largeBody := strings.Repeat("x", 200)
	req := httptest.NewRequest("POST", "/test", strings.NewReader(largeBody))
	req.Header.Set("Content-Length", "200")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("expected status 413 for large body, got %d", rec.Code)
	}

	// Verify JSON response (new envelope format)
	var resp struct {
		Success bool `json:"success"`
		Error   struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode JSON response: %v", err)
	}

	if resp.Error.Code != "BODY_TOO_LARGE" {
		t.Errorf("expected code BODY_TOO_LARGE, got %q", resp.Error.Code)
	}
}

func TestMaxBodySize_HandlesExactLimit(t *testing.T) {
	handler := maxBodySize(100)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Exactly at limit should be allowed
	exactBody := strings.Repeat("x", 100)
	req := httptest.NewRequest("POST", "/test", strings.NewReader(exactBody))
	req.Header.Set("Content-Length", "100")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200 for body at exact limit, got %d", rec.Code)
	}
}

// =============================================================================
// Security Config Tests
// =============================================================================

func TestSecurityConfigFromEnv(t *testing.T) {
	// Save and restore env
	oldCSRF := getEnvOrEmpty("CSRF_ENABLED")
	oldSize := getEnvOrEmpty("MAX_BODY_SIZE")
	t.Cleanup(func() {
		setEnvOrUnset("CSRF_ENABLED", oldCSRF)
		setEnvOrUnset("MAX_BODY_SIZE", oldSize)
	})

	tests := []struct {
		name        string
		csrfEnv     string
		sizeEnv     string
		wantCSRF    bool
		wantSize    int64
	}{
		{"defaults", "", "", true, DefaultMaxBodySize},
		{"csrf disabled", "false", "", false, DefaultMaxBodySize},
		{"csrf 0", "0", "", false, DefaultMaxBodySize},
		{"custom size", "", "32768", true, 32768},
		{"both custom", "false", "16384", false, 16384},
		{"invalid size uses default", "", "invalid", true, DefaultMaxBodySize},
		{"negative size uses default", "", "-1", true, DefaultMaxBodySize},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setEnvOrUnset("CSRF_ENABLED", tt.csrfEnv)
			setEnvOrUnset("MAX_BODY_SIZE", tt.sizeEnv)

			cfg := SecurityConfigFromEnv()

			if cfg.CSRFEnabled != tt.wantCSRF {
				t.Errorf("CSRFEnabled = %v, want %v", cfg.CSRFEnabled, tt.wantCSRF)
			}
			if cfg.MaxBodySize != tt.wantSize {
				t.Errorf("MaxBodySize = %d, want %d", cfg.MaxBodySize, tt.wantSize)
			}
		})
	}
}

func TestDefaultSecurityConfig(t *testing.T) {
	cfg := DefaultSecurityConfig()

	if !cfg.CSRFEnabled {
		t.Error("CSRFEnabled should be true by default")
	}

	if cfg.MaxBodySize != DefaultMaxBodySize {
		t.Errorf("MaxBodySize = %d, want %d", cfg.MaxBodySize, DefaultMaxBodySize)
	}
}

// Helper functions for env management in tests
func getEnvOrEmpty(key string) string {
	return os.Getenv(key)
}

func setEnvOrUnset(key, value string) {
	if value == "" {
		os.Unsetenv(key)
	} else {
		os.Setenv(key, value)
	}
}

// =============================================================================
// CORS Middleware Tests
// =============================================================================

func TestCORSMiddleware_PreflightRequest(t *testing.T) {
	cfg := CORSConfig{
		Enabled:     true,
		Origins:     []string{"https://example.com"},
		Methods:     []string{"GET", "POST", "OPTIONS"},
		Headers:     []string{"Content-Type", "Authorization"},
		MaxAge:      86400,
		Credentials: false,
	}

	handler := corsMiddleware(cfg)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("handler should not be called for preflight")
	}))

	req := httptest.NewRequest("OPTIONS", "/test", nil)
	req.Header.Set("Origin", "https://example.com")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	// Preflight should return 204 No Content
	if rec.Code != http.StatusNoContent {
		t.Errorf("expected status 204, got %d", rec.Code)
	}

	// Check CORS headers
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://example.com" {
		t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, "https://example.com")
	}
	if got := rec.Header().Get("Access-Control-Allow-Methods"); got != "GET, POST, OPTIONS" {
		t.Errorf("Access-Control-Allow-Methods = %q, want %q", got, "GET, POST, OPTIONS")
	}
	if got := rec.Header().Get("Access-Control-Allow-Headers"); got != "Content-Type, Authorization" {
		t.Errorf("Access-Control-Allow-Headers = %q, want %q", got, "Content-Type, Authorization")
	}
	if got := rec.Header().Get("Access-Control-Max-Age"); got != "86400" {
		t.Errorf("Access-Control-Max-Age = %q, want %q", got, "86400")
	}
	if got := rec.Header().Get("Vary"); got != "Origin" {
		t.Errorf("Vary = %q, want %q", got, "Origin")
	}
}

func TestCORSMiddleware_AllowedOrigin(t *testing.T) {
	cfg := CORSConfig{
		Enabled: true,
		Origins: []string{"https://example.com", "https://app.example.com"},
		Methods: []string{"GET", "POST"},
		Headers: []string{"Content-Type"},
		MaxAge:  3600,
	}

	handlerCalled := false
	handler := corsMiddleware(cfg)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerCalled = true
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Origin", "https://app.example.com")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if !handlerCalled {
		t.Error("handler should be called for allowed origin")
	}
	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example.com" {
		t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, "https://app.example.com")
	}
}

func TestCORSMiddleware_DisallowedOrigin(t *testing.T) {
	cfg := CORSConfig{
		Enabled: true,
		Origins: []string{"https://example.com"},
		Methods: []string{"GET", "POST"},
		Headers: []string{"Content-Type"},
		MaxAge:  3600,
	}

	handlerCalled := false
	handler := corsMiddleware(cfg)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerCalled = true
		w.WriteHeader(http.StatusOK)
	}))

	// Test regular request with disallowed origin
	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Origin", "https://evil.com")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	// Handler still called, but no CORS headers set
	if !handlerCalled {
		t.Error("handler should still be called")
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("Access-Control-Allow-Origin should be empty, got %q", got)
	}
}

func TestCORSMiddleware_DisallowedOriginPreflight(t *testing.T) {
	cfg := CORSConfig{
		Enabled: true,
		Origins: []string{"https://example.com"},
		Methods: []string{"GET", "POST"},
		Headers: []string{"Content-Type"},
		MaxAge:  3600,
	}

	handler := corsMiddleware(cfg)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("handler should not be called for blocked preflight")
	}))

	// Test preflight with disallowed origin
	req := httptest.NewRequest("OPTIONS", "/test", nil)
	req.Header.Set("Origin", "https://evil.com")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	// Should return 403 Forbidden
	if rec.Code != http.StatusForbidden {
		t.Errorf("expected status 403 for disallowed origin preflight, got %d", rec.Code)
	}
}

func TestCORSMiddleware_WildcardOrigin(t *testing.T) {
	cfg := CORSConfig{
		Enabled:     true,
		Origins:     []string{"*"},
		Methods:     []string{"GET", "POST"},
		Headers:     []string{"Content-Type"},
		MaxAge:      3600,
		Credentials: false,
	}

	handler := corsMiddleware(cfg)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Origin", "https://any-origin.com")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	// With wildcard, should return "*" (not the reflected origin)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, "*")
	}
}

func TestCORSMiddleware_CredentialsMode(t *testing.T) {
	cfg := CORSConfig{
		Enabled:     true,
		Origins:     []string{"https://example.com"},
		Methods:     []string{"GET", "POST"},
		Headers:     []string{"Content-Type"},
		MaxAge:      3600,
		Credentials: true,
	}

	handler := corsMiddleware(cfg)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Origin", "https://example.com")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Errorf("Access-Control-Allow-Credentials = %q, want %q", got, "true")
	}
	// With credentials, origin must be specific (not "*")
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://example.com" {
		t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, "https://example.com")
	}
}

func TestCORSMiddleware_CredentialsWithWildcard(t *testing.T) {
	// This is a security edge case: credentials + wildcard should not allow "*"
	cfg := CORSConfig{
		Enabled:     true,
		Origins:     []string{"*"},
		Methods:     []string{"GET", "POST"},
		Headers:     []string{"Content-Type"},
		MaxAge:      3600,
		Credentials: true, // This combination should not return "*"
	}

	handler := corsMiddleware(cfg)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Origin", "https://any-origin.com")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	// With credentials=true and origins=["*"], origin is not in allowlist
	// (since we check originSet[origin] which won't match for arbitrary origin)
	// So no CORS headers should be set
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("Access-Control-Allow-Origin should be empty with credentials+wildcard, got %q", got)
	}
}

func TestCORSMiddleware_NoOriginHeader(t *testing.T) {
	cfg := CORSConfig{
		Enabled: true,
		Origins: []string{"https://example.com"},
		Methods: []string{"GET", "POST"},
		Headers: []string{"Content-Type"},
		MaxAge:  3600,
	}

	handlerCalled := false
	handler := corsMiddleware(cfg)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerCalled = true
		w.WriteHeader(http.StatusOK)
	}))

	// Request without Origin header (same-origin request)
	req := httptest.NewRequest("GET", "/test", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if !handlerCalled {
		t.Error("handler should be called for same-origin request")
	}
	// No CORS headers for same-origin requests
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("Access-Control-Allow-Origin should be empty for same-origin, got %q", got)
	}
}

// =============================================================================
// CORS Config Tests
// =============================================================================

func TestDefaultCORSConfig(t *testing.T) {
	cfg := DefaultCORSConfig()

	if cfg.Enabled {
		t.Error("CORS should be disabled by default")
	}
	if len(cfg.Origins) != 1 || cfg.Origins[0] != "*" {
		t.Errorf("Origins should default to [*], got %v", cfg.Origins)
	}
	if cfg.MaxAge != DefaultCORSMaxAge {
		t.Errorf("MaxAge = %d, want %d", cfg.MaxAge, DefaultCORSMaxAge)
	}
	if cfg.Credentials {
		t.Error("Credentials should be false by default")
	}
}

func TestCORSConfigFromEnv(t *testing.T) {
	// Save and restore env
	envKeys := []string{"CORS_ENABLED", "CORS_ORIGINS", "CORS_METHODS", "CORS_HEADERS", "CORS_MAX_AGE", "CORS_CREDENTIALS"}
	oldValues := make(map[string]string)
	for _, key := range envKeys {
		oldValues[key] = getEnvOrEmpty(key)
	}
	t.Cleanup(func() {
		for _, key := range envKeys {
			setEnvOrUnset(key, oldValues[key])
		}
	})

	tests := []struct {
		name            string
		envs            map[string]string
		wantEnabled     bool
		wantOrigins     []string
		wantMethods     []string
		wantMaxAge      int
		wantCredentials bool
	}{
		{
			name:        "defaults",
			envs:        map[string]string{},
			wantEnabled: false,
			wantOrigins: []string{"*"},
			wantMethods: []string{"GET", "POST", "OPTIONS"},
			wantMaxAge:  DefaultCORSMaxAge,
		},
		{
			name:        "enabled",
			envs:        map[string]string{"CORS_ENABLED": "true"},
			wantEnabled: true,
			wantOrigins: []string{"*"},
			wantMethods: []string{"GET", "POST", "OPTIONS"},
			wantMaxAge:  DefaultCORSMaxAge,
		},
		{
			name:        "custom origins",
			envs:        map[string]string{"CORS_ENABLED": "true", "CORS_ORIGINS": "https://a.com, https://b.com"},
			wantEnabled: true,
			wantOrigins: []string{"https://a.com", "https://b.com"},
			wantMethods: []string{"GET", "POST", "OPTIONS"},
			wantMaxAge:  DefaultCORSMaxAge,
		},
		{
			name:        "custom methods",
			envs:        map[string]string{"CORS_METHODS": "GET,PUT,DELETE"},
			wantMethods: []string{"GET", "PUT", "DELETE"},
			wantMaxAge:  DefaultCORSMaxAge,
		},
		{
			name:       "custom max age",
			envs:       map[string]string{"CORS_MAX_AGE": "3600"},
			wantMaxAge: 3600,
		},
		{
			name:            "credentials enabled",
			envs:            map[string]string{"CORS_CREDENTIALS": "true"},
			wantCredentials: true,
			wantMaxAge:      DefaultCORSMaxAge,
		},
		{
			name:       "invalid max age uses default",
			envs:       map[string]string{"CORS_MAX_AGE": "invalid"},
			wantMaxAge: DefaultCORSMaxAge,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Clear all env vars
			for _, key := range envKeys {
				os.Unsetenv(key)
			}
			// Set test-specific env vars
			for k, v := range tt.envs {
				os.Setenv(k, v)
			}

			cfg := CORSConfigFromEnv()

			if cfg.Enabled != tt.wantEnabled {
				t.Errorf("Enabled = %v, want %v", cfg.Enabled, tt.wantEnabled)
			}
			if tt.wantOrigins != nil && !sliceEqual(cfg.Origins, tt.wantOrigins) {
				t.Errorf("Origins = %v, want %v", cfg.Origins, tt.wantOrigins)
			}
			if tt.wantMethods != nil && !sliceEqual(cfg.Methods, tt.wantMethods) {
				t.Errorf("Methods = %v, want %v", cfg.Methods, tt.wantMethods)
			}
			if cfg.MaxAge != tt.wantMaxAge {
				t.Errorf("MaxAge = %d, want %d", cfg.MaxAge, tt.wantMaxAge)
			}
			if cfg.Credentials != tt.wantCredentials {
				t.Errorf("Credentials = %v, want %v", cfg.Credentials, tt.wantCredentials)
			}
		})
	}
}

func TestParseBoolEnv(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{"true", true},
		{"TRUE", true},
		{"True", true},
		{"1", true},
		{"yes", true},
		{"YES", true},
		{"false", false},
		{"FALSE", false},
		{"0", false},
		{"no", false},
		{"", false},
		{"invalid", false},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			if got := parseBoolEnv(tt.input); got != tt.want {
				t.Errorf("parseBoolEnv(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

func TestSplitAndTrim(t *testing.T) {
	tests := []struct {
		input string
		want  []string
	}{
		{"a,b,c", []string{"a", "b", "c"}},
		{"a, b, c", []string{"a", "b", "c"}},
		{"  a  ,  b  ,  c  ", []string{"a", "b", "c"}},
		{"a,,b", []string{"a", "b"}},
		{"", []string{}},
		{"  ", []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := splitAndTrim(tt.input, ",")
			if !sliceEqual(got, tt.want) {
				t.Errorf("splitAndTrim(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

// sliceEqual compares two string slices for equality.
func sliceEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// =============================================================================
// Health Endpoint Tests
// =============================================================================

// mockHandlers implements Handlers interface for testing health endpoints.
type mockHandlers struct {
	healthCalled bool
	readyCalled  bool
	readyStatus  int // HTTP status to return from Ready
}

func (m *mockHandlers) Health(w http.ResponseWriter, r *http.Request) {
	m.healthCalled = true
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	// Use the new envelope format: {success: true, data: {...}}
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"data": map[string]string{
			"status":    "ok",
			"timestamp": "2024-01-15T10:30:00Z",
		},
	})
}

func (m *mockHandlers) Ready(w http.ResponseWriter, r *http.Request) {
	m.readyCalled = true
	w.Header().Set("Content-Type", "application/json")
	status := m.readyStatus
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	// Use the new envelope format: {success: true, data: {...}}
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"data": map[string]interface{}{
			"status":    "ok",
			"timestamp": "2024-01-15T10:30:00Z",
			"checks": map[string]interface{}{
				"database": map[string]interface{}{
					"status":     "ok",
					"latency_ms": 5,
				},
			},
		},
	})
}

func (m *mockHandlers) Index(w http.ResponseWriter, r *http.Request)         {}
func (m *mockHandlers) Query(w http.ResponseWriter, r *http.Request)         {}
func (m *mockHandlers) ExportCSV(w http.ResponseWriter, r *http.Request)     {}
func (m *mockHandlers) Schema(w http.ResponseWriter, r *http.Request)        {}
func (m *mockHandlers) SchemaRefresh(w http.ResponseWriter, r *http.Request) {}
func (m *mockHandlers) GenerateSQL(w http.ResponseWriter, r *http.Request)   {}

func TestHealthEndpoints_ReturnOK(t *testing.T) {
	tests := []struct {
		path string
	}{
		{"/health"},
		{"/healthz"},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			h := &mockHandlers{}
			r := New(h, Config{Security: DefaultSecurityConfig()})

			req := httptest.NewRequest("GET", tt.path, nil)
			rec := httptest.NewRecorder()

			r.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Errorf("expected status 200, got %d", rec.Code)
			}

			if !h.healthCalled {
				t.Error("Health handler was not called")
			}

			// Verify JSON response (envelope format)
			var resp struct {
				Success bool `json:"success"`
				Data    struct {
					Status    string `json:"status"`
					Timestamp string `json:"timestamp"`
				} `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("failed to decode JSON: %v", err)
			}

			if !resp.Success {
				t.Error("expected success to be true")
			}

			if resp.Data.Status != "ok" {
				t.Errorf("expected status 'ok', got %q", resp.Data.Status)
			}
		})
	}
}

func TestReadinessEndpoints_ReturnOK(t *testing.T) {
	tests := []struct {
		path string
	}{
		{"/ready"},
		{"/readyz"},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			h := &mockHandlers{}
			r := New(h, Config{Security: DefaultSecurityConfig()})

			req := httptest.NewRequest("GET", tt.path, nil)
			rec := httptest.NewRecorder()

			r.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Errorf("expected status 200, got %d", rec.Code)
			}

			if !h.readyCalled {
				t.Error("Ready handler was not called")
			}

			// Verify JSON response structure (envelope format)
			var resp struct {
				Success bool `json:"success"`
				Data    struct {
					Status string                            `json:"status"`
					Checks map[string]map[string]interface{} `json:"checks"`
				} `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("failed to decode JSON: %v", err)
			}

			if !resp.Success {
				t.Error("expected success to be true")
			}

			if resp.Data.Status != "ok" {
				t.Errorf("expected status 'ok', got %v", resp.Data.Status)
			}

			if _, hasDB := resp.Data.Checks["database"]; !hasDB {
				t.Error("expected 'database' check in response")
			}
		})
	}
}

func TestHealthEndpoints_BypassAuthentication(t *testing.T) {
	// Create router with auth enabled using a real auth.Config with credentials
	h := &mockHandlers{}
	cfg := Config{
		Auth: auth.Config{
			User:     "testuser",
			Password: "testpass",
			// Note: Health endpoints bypass auth entirely via route grouping,
			// so PublicPaths is not needed here but included for documentation
			PublicPaths: []string{"/health", "/healthz", "/ready", "/readyz"},
		},
		Security: DefaultSecurityConfig(),
	}
	r := New(h, cfg)

	// Test all health endpoints without providing auth credentials
	endpoints := []string{"/health", "/healthz", "/ready", "/readyz"}
	for _, path := range endpoints {
		t.Run(path, func(t *testing.T) {
			req := httptest.NewRequest("GET", path, nil)
			// No auth headers set
			rec := httptest.NewRecorder()

			r.ServeHTTP(rec, req)

			// Should return 200, not 401
			if rec.Code != http.StatusOK {
				t.Errorf("health endpoint %s should bypass auth, got status %d", path, rec.Code)
			}
		})
	}
}

func TestHealthEndpoints_BypassRateLimiting(t *testing.T) {
	h := &mockHandlers{}
	r := New(h, Config{Security: DefaultSecurityConfig()})

	// Make many requests - should not be rate limited
	for i := 0; i < 100; i++ {
		req := httptest.NewRequest("GET", "/health", nil)
		rec := httptest.NewRecorder()

		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Errorf("request %d: expected status 200, got %d (possible rate limiting)", i, rec.Code)
			break
		}
	}
}

// =============================================================================
// Deprecated Redirect Tests
// =============================================================================

func TestDeprecatedRedirect_POSTReturns308(t *testing.T) {
	handler := deprecatedRedirect("/api/v1/query")

	req := httptest.NewRequest("POST", "/query", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	// POST should get 308 Permanent Redirect (preserves method)
	if rec.Code != http.StatusPermanentRedirect {
		t.Errorf("expected status 308, got %d", rec.Code)
	}

	// Check Location header
	if got := rec.Header().Get("Location"); got != "/api/v1/query" {
		t.Errorf("Location = %q, want %q", got, "/api/v1/query")
	}

	// Check Deprecation header
	if got := rec.Header().Get("Deprecation"); got != "true" {
		t.Errorf("Deprecation = %q, want %q", got, "true")
	}

	// Check Link header
	expectedLink := `</api/v1/query>; rel="successor-version"`
	if got := rec.Header().Get("Link"); got != expectedLink {
		t.Errorf("Link = %q, want %q", got, expectedLink)
	}
}

func TestDeprecatedRedirect_GETReturns301(t *testing.T) {
	handler := deprecatedRedirect("/api/v1/schema")

	req := httptest.NewRequest("GET", "/schema", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	// GET should get 301 Moved Permanently
	if rec.Code != http.StatusMovedPermanently {
		t.Errorf("expected status 301, got %d", rec.Code)
	}

	// Check Location header
	if got := rec.Header().Get("Location"); got != "/api/v1/schema" {
		t.Errorf("Location = %q, want %q", got, "/api/v1/schema")
	}

	// Check Deprecation header
	if got := rec.Header().Get("Deprecation"); got != "true" {
		t.Errorf("Deprecation = %q, want %q", got, "true")
	}

	// Check Link header
	expectedLink := `</api/v1/schema>; rel="successor-version"`
	if got := rec.Header().Get("Link"); got != expectedLink {
		t.Errorf("Link = %q, want %q", got, expectedLink)
	}
}

func TestDeprecatedRedirect_HEADReturns301(t *testing.T) {
	handler := deprecatedRedirect("/api/v1/schema")

	req := httptest.NewRequest("HEAD", "/schema", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	// HEAD should get 301 (same as GET)
	if rec.Code != http.StatusMovedPermanently {
		t.Errorf("expected status 301, got %d", rec.Code)
	}
}

func TestDeprecatedRedirect_OtherMethodsReturn308(t *testing.T) {
	handler := deprecatedRedirect("/api/v1/resource")

	methods := []string{"PUT", "DELETE", "PATCH"}
	for _, method := range methods {
		t.Run(method, func(t *testing.T) {
			req := httptest.NewRequest(method, "/resource", nil)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			// Non-safe methods should get 308 to preserve method
			if rec.Code != http.StatusPermanentRedirect {
				t.Errorf("%s: expected status 308, got %d", method, rec.Code)
			}
		})
	}
}

// =============================================================================
// API Versioning Integration Tests
// =============================================================================

// fullMockHandlers provides a complete implementation of the Handlers interface for testing.
type fullMockHandlers struct {
	indexCalled         bool
	queryCalled         bool
	exportCalled        bool
	schemaCalled        bool
	schemaRefreshCalled bool
	generateSQLCalled   bool
	healthCalled        bool
	readyCalled         bool
}

func (m *fullMockHandlers) Index(w http.ResponseWriter, r *http.Request) {
	m.indexCalled = true
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("index"))
}

func (m *fullMockHandlers) Query(w http.ResponseWriter, r *http.Request) {
	m.queryCalled = true
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("query"))
}

func (m *fullMockHandlers) ExportCSV(w http.ResponseWriter, r *http.Request) {
	m.exportCalled = true
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("export"))
}

func (m *fullMockHandlers) Schema(w http.ResponseWriter, r *http.Request) {
	m.schemaCalled = true
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("schema"))
}

func (m *fullMockHandlers) SchemaRefresh(w http.ResponseWriter, r *http.Request) {
	m.schemaRefreshCalled = true
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("refresh"))
}

func (m *fullMockHandlers) GenerateSQL(w http.ResponseWriter, r *http.Request) {
	m.generateSQLCalled = true
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("generate"))
}

func (m *fullMockHandlers) Health(w http.ResponseWriter, r *http.Request) {
	m.healthCalled = true
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("healthy"))
}

func (m *fullMockHandlers) Ready(w http.ResponseWriter, r *http.Request) {
	m.readyCalled = true
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ready"))
}

func TestVersionedRoutes_APIv1RoutesWork(t *testing.T) {
	h := &fullMockHandlers{}
	cfg := Config{
		Security: SecurityConfig{CSRFEnabled: false}, // Disable for easier testing
	}
	router := New(h, cfg)

	tests := []struct {
		name       string
		method     string
		path       string
		wantStatus int
		wantBody   string
		checkField *bool
	}{
		{"GET /api/v1/schema", "GET", "/api/v1/schema", http.StatusOK, "schema", &h.schemaCalled},
		{"POST /api/v1/query", "POST", "/api/v1/query", http.StatusOK, "query", &h.queryCalled},
		{"POST /api/v1/export", "POST", "/api/v1/export", http.StatusOK, "export", &h.exportCalled},
		{"POST /api/v1/schema/refresh", "POST", "/api/v1/schema/refresh", http.StatusOK, "refresh", &h.schemaRefreshCalled},
		{"POST /api/v1/generate-sql", "POST", "/api/v1/generate-sql", http.StatusOK, "generate", &h.generateSQLCalled},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Reset handler flags
			*tt.checkField = false

			req := httptest.NewRequest(tt.method, tt.path, nil)
			rec := httptest.NewRecorder()

			router.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if !*tt.checkField {
				t.Errorf("handler was not called for %s", tt.name)
			}
			if got := rec.Body.String(); got != tt.wantBody {
				t.Errorf("body = %q, want %q", got, tt.wantBody)
			}
		})
	}
}

func TestVersionedRoutes_LegacyRoutesRedirect(t *testing.T) {
	h := &fullMockHandlers{}
	cfg := Config{
		Security: SecurityConfig{CSRFEnabled: false},
	}
	router := New(h, cfg)

	tests := []struct {
		name         string
		method       string
		path         string
		wantStatus   int
		wantLocation string
	}{
		{"POST /query redirects", "POST", "/query", http.StatusPermanentRedirect, "/api/v1/query"},
		{"POST /export redirects", "POST", "/export", http.StatusPermanentRedirect, "/api/v1/export"},
		{"GET /schema redirects", "GET", "/schema", http.StatusMovedPermanently, "/api/v1/schema"},
		{"POST /schema/refresh redirects", "POST", "/schema/refresh", http.StatusPermanentRedirect, "/api/v1/schema/refresh"},
		{"POST /generate-sql redirects", "POST", "/generate-sql", http.StatusPermanentRedirect, "/api/v1/generate-sql"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.path, nil)
			rec := httptest.NewRecorder()

			router.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if got := rec.Header().Get("Location"); got != tt.wantLocation {
				t.Errorf("Location = %q, want %q", got, tt.wantLocation)
			}
			if got := rec.Header().Get("Deprecation"); got != "true" {
				t.Errorf("Deprecation = %q, want %q", got, "true")
			}
			// Verify Link header format
			if got := rec.Header().Get("Link"); !strings.Contains(got, tt.wantLocation) {
				t.Errorf("Link header should contain %q, got %q", tt.wantLocation, got)
			}
		})
	}
}

func TestVersionedRoutes_UIRouteNotVersioned(t *testing.T) {
	h := &fullMockHandlers{}
	cfg := Config{
		Security: SecurityConfig{CSRFEnabled: false},
	}
	router := New(h, cfg)

	// GET / should serve the index page directly, not redirect
	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !h.indexCalled {
		t.Error("Index handler was not called")
	}
	if got := rec.Body.String(); got != "index" {
		t.Errorf("body = %q, want %q", got, "index")
	}
}

func TestVersionedRoutes_HealthEndpointsNotVersioned(t *testing.T) {
	h := &fullMockHandlers{}
	cfg := Config{
		Security: SecurityConfig{CSRFEnabled: false},
	}
	router := New(h, cfg)

	healthPaths := []string{"/health", "/healthz", "/ready", "/readyz"}

	for _, path := range healthPaths {
		t.Run(path, func(t *testing.T) {
			h.healthCalled = false
			h.readyCalled = false

			req := httptest.NewRequest("GET", path, nil)
			rec := httptest.NewRecorder()

			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Errorf("%s: status = %d, want %d", path, rec.Code, http.StatusOK)
			}
		})
	}
}

func TestVersionedRoutes_MiddlewareAppliesCorrectly(t *testing.T) {
	h := &fullMockHandlers{}
	cfg := Config{
		Security: SecurityConfig{
			CSRFEnabled: true, // Enable CSRF protection
			MaxBodySize: 100,  // Small body size for testing
		},
	}
	router := New(h, cfg)

	// Test that CSRF protection applies to versioned routes
	t.Run("CSRF applies to versioned routes", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/api/v1/query", nil)
		// No Content-Type header - should be rejected by CSRF protection
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnsupportedMediaType {
			t.Errorf("expected status 415 (CSRF rejection), got %d", rec.Code)
		}
	})

	// Test that body size limits apply to versioned routes
	t.Run("Body size limit applies to versioned routes", func(t *testing.T) {
		largeBody := strings.Repeat("x", 200) // Larger than 100 byte limit
		req := httptest.NewRequest("POST", "/api/v1/query", strings.NewReader(largeBody))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Content-Length", "200")
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("expected status 413 (body too large), got %d", rec.Code)
		}
	})
}

// =============================================================================
// Metrics Authentication Tests
// =============================================================================

func TestMetricsAuth_RequiresAuthByDefault(t *testing.T) {
	h := &fullMockHandlers{}
	cfg := Config{
		Auth: auth.Config{
			User:     "testuser",
			Password: "testpass",
		},
		Security: SecurityConfig{CSRFEnabled: false},
		Metrics: MetricsConfig{
			Enabled:     true,
			Path:        "/metrics",
			RequireAuth: true, // Default
			AuthToken:   "",   // No separate token
		},
	}
	router := New(h, cfg)

	// Request without auth should fail
	req := httptest.NewRequest("GET", "/metrics", nil)
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected status 401 for unauthenticated /metrics, got %d", rec.Code)
	}
}

func TestMetricsAuth_AcceptsMainAuth(t *testing.T) {
	h := &fullMockHandlers{}
	cfg := Config{
		Auth: auth.Config{
			User:     "testuser",
			Password: "testpass",
		},
		Security: SecurityConfig{CSRFEnabled: false},
		Metrics: MetricsConfig{
			Enabled:     true,
			Path:        "/metrics",
			RequireAuth: true,
			AuthToken:   "",
		},
	}
	router := New(h, cfg)

	// Request with valid basic auth should succeed
	req := httptest.NewRequest("GET", "/metrics", nil)
	req.SetBasicAuth("testuser", "testpass")
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200 for authenticated /metrics, got %d", rec.Code)
	}
}

func TestMetricsAuth_TokenAuth_ValidToken(t *testing.T) {
	h := &fullMockHandlers{}
	cfg := Config{
		Security: SecurityConfig{CSRFEnabled: false},
		Metrics: MetricsConfig{
			Enabled:     true,
			Path:        "/metrics",
			RequireAuth: true,
			AuthToken:   "secret-metrics-token",
		},
	}
	router := New(h, cfg)

	// Request with valid bearer token should succeed
	req := httptest.NewRequest("GET", "/metrics", nil)
	req.Header.Set("Authorization", "Bearer secret-metrics-token")
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200 for valid metrics token, got %d", rec.Code)
	}
}

func TestMetricsAuth_TokenAuth_InvalidToken(t *testing.T) {
	h := &fullMockHandlers{}
	cfg := Config{
		Security: SecurityConfig{CSRFEnabled: false},
		Metrics: MetricsConfig{
			Enabled:     true,
			Path:        "/metrics",
			RequireAuth: true,
			AuthToken:   "secret-metrics-token",
		},
	}
	router := New(h, cfg)

	// Request with invalid token should fail
	req := httptest.NewRequest("GET", "/metrics", nil)
	req.Header.Set("Authorization", "Bearer wrong-token")
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected status 401 for invalid metrics token, got %d", rec.Code)
	}

	// Verify WWW-Authenticate header
	if got := rec.Header().Get("WWW-Authenticate"); got != `Bearer realm="metrics"` {
		t.Errorf("WWW-Authenticate = %q, want %q", got, `Bearer realm="metrics"`)
	}
}

func TestMetricsAuth_TokenAuth_MissingBearer(t *testing.T) {
	h := &fullMockHandlers{}
	cfg := Config{
		Security: SecurityConfig{CSRFEnabled: false},
		Metrics: MetricsConfig{
			Enabled:     true,
			Path:        "/metrics",
			RequireAuth: true,
			AuthToken:   "secret-metrics-token",
		},
	}
	router := New(h, cfg)

	// Request without Bearer prefix should fail
	req := httptest.NewRequest("GET", "/metrics", nil)
	req.Header.Set("Authorization", "secret-metrics-token") // Missing "Bearer "
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected status 401 for missing Bearer prefix, got %d", rec.Code)
	}
}

func TestMetricsAuth_PublicWhenRequireAuthFalse(t *testing.T) {
	h := &fullMockHandlers{}
	cfg := Config{
		Auth: auth.Config{
			User:     "testuser",
			Password: "testpass",
		},
		Security: SecurityConfig{CSRFEnabled: false},
		Metrics: MetricsConfig{
			Enabled:     true,
			Path:        "/metrics",
			RequireAuth: false, // Explicitly public
			AuthToken:   "",
		},
	}
	router := New(h, cfg)

	// Request without auth should succeed when RequireAuth is false
	req := httptest.NewRequest("GET", "/metrics", nil)
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200 for public /metrics, got %d", rec.Code)
	}
}

func TestMetricsAuth_PublicWhenMainAuthDisabled(t *testing.T) {
	h := &fullMockHandlers{}
	cfg := Config{
		Auth: auth.Config{
			Disabled: true, // Main auth disabled
		},
		Security: SecurityConfig{CSRFEnabled: false},
		Metrics: MetricsConfig{
			Enabled:     true,
			Path:        "/metrics",
			RequireAuth: true, // Want auth, but main auth is disabled
			AuthToken:   "",   // No separate token
		},
	}
	router := New(h, cfg)

	// Should be public (with warning logged) when main auth is disabled and no token
	req := httptest.NewRequest("GET", "/metrics", nil)
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200 when main auth disabled, got %d", rec.Code)
	}
}

func TestMetricsAuth_TokenOverridesMainAuth(t *testing.T) {
	h := &fullMockHandlers{}
	cfg := Config{
		Auth: auth.Config{
			User:     "testuser",
			Password: "testpass",
		},
		Security: SecurityConfig{CSRFEnabled: false},
		Metrics: MetricsConfig{
			Enabled:     true,
			Path:        "/metrics",
			RequireAuth: true,
			AuthToken:   "metrics-only-token", // Token takes precedence
		},
	}
	router := New(h, cfg)

	// Main auth credentials should NOT work when token is set
	req := httptest.NewRequest("GET", "/metrics", nil)
	req.SetBasicAuth("testuser", "testpass")
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	// Should fail because token auth is required, not basic auth
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected status 401 when using basic auth with token-protected metrics, got %d", rec.Code)
	}

	// Now try with the correct token
	req2 := httptest.NewRequest("GET", "/metrics", nil)
	req2.Header.Set("Authorization", "Bearer metrics-only-token")
	rec2 := httptest.NewRecorder()

	router.ServeHTTP(rec2, req2)

	if rec2.Code != http.StatusOK {
		t.Errorf("expected status 200 with correct metrics token, got %d", rec2.Code)
	}
}

func TestMetricsAuth_CustomPath(t *testing.T) {
	h := &fullMockHandlers{}
	cfg := Config{
		Security: SecurityConfig{CSRFEnabled: false},
		Metrics: MetricsConfig{
			Enabled:     true,
			Path:        "/prometheus-metrics",
			RequireAuth: false, // Public for simpler test
			AuthToken:   "",
		},
	}
	router := New(h, cfg)

	// Custom path should work
	req := httptest.NewRequest("GET", "/prometheus-metrics", nil)
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200 for custom metrics path, got %d", rec.Code)
	}

	// Default path should not exist
	req2 := httptest.NewRequest("GET", "/metrics", nil)
	rec2 := httptest.NewRecorder()

	router.ServeHTTP(rec2, req2)

	if rec2.Code != http.StatusNotFound {
		t.Errorf("expected status 404 for default /metrics when custom path is set, got %d", rec2.Code)
	}
}

func TestMetricsAuth_Disabled(t *testing.T) {
	h := &fullMockHandlers{}
	cfg := Config{
		Security: SecurityConfig{CSRFEnabled: false},
		Metrics: MetricsConfig{
			Enabled: false, // Metrics disabled
		},
	}
	router := New(h, cfg)

	// /metrics should not exist when disabled
	req := httptest.NewRequest("GET", "/metrics", nil)
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("expected status 404 when metrics disabled, got %d", rec.Code)
	}
}

// =============================================================================
// Metrics Config Tests
// =============================================================================

func TestDefaultMetricsConfig(t *testing.T) {
	cfg := DefaultMetricsConfig()

	if !cfg.Enabled {
		t.Error("Metrics should be enabled by default")
	}

	if cfg.Path != "/metrics" {
		t.Errorf("Path = %q, want %q", cfg.Path, "/metrics")
	}

	if !cfg.RequireAuth {
		t.Error("RequireAuth should be true by default for security")
	}

	if cfg.AuthToken != "" {
		t.Errorf("AuthToken should be empty by default, got %q", cfg.AuthToken)
	}
}

func TestMetricsConfigFromEnv(t *testing.T) {
	// Save and restore env
	envKeys := []string{"METRICS_ENABLED", "METRICS_PATH", "METRICS_REQUIRE_AUTH", "METRICS_AUTH_TOKEN"}
	oldValues := make(map[string]string)
	for _, key := range envKeys {
		oldValues[key] = getEnvOrEmpty(key)
	}
	t.Cleanup(func() {
		for _, key := range envKeys {
			setEnvOrUnset(key, oldValues[key])
		}
	})

	tests := []struct {
		name            string
		envs            map[string]string
		wantEnabled     bool
		wantPath        string
		wantRequireAuth bool
		wantAuthToken   string
	}{
		{
			name:            "defaults",
			envs:            map[string]string{},
			wantEnabled:     true,
			wantPath:        "/metrics",
			wantRequireAuth: true,
			wantAuthToken:   "",
		},
		{
			name:            "disabled",
			envs:            map[string]string{"METRICS_ENABLED": "false"},
			wantEnabled:     false,
			wantPath:        "/metrics",
			wantRequireAuth: true,
			wantAuthToken:   "",
		},
		{
			name:            "custom path",
			envs:            map[string]string{"METRICS_PATH": "/prometheus"},
			wantEnabled:     true,
			wantPath:        "/prometheus",
			wantRequireAuth: true,
			wantAuthToken:   "",
		},
		{
			name:            "path without leading slash",
			envs:            map[string]string{"METRICS_PATH": "prometheus"},
			wantEnabled:     true,
			wantPath:        "/prometheus",
			wantRequireAuth: true,
			wantAuthToken:   "",
		},
		{
			name:            "require auth false",
			envs:            map[string]string{"METRICS_REQUIRE_AUTH": "false"},
			wantEnabled:     true,
			wantPath:        "/metrics",
			wantRequireAuth: false,
			wantAuthToken:   "",
		},
		{
			name:            "auth token set",
			envs:            map[string]string{"METRICS_AUTH_TOKEN": "secret-token"},
			wantEnabled:     true,
			wantPath:        "/metrics",
			wantRequireAuth: true,
			wantAuthToken:   "secret-token",
		},
		{
			name: "full custom config",
			envs: map[string]string{
				"METRICS_ENABLED":      "true",
				"METRICS_PATH":         "/custom-metrics",
				"METRICS_REQUIRE_AUTH": "false",
				"METRICS_AUTH_TOKEN":   "my-token",
			},
			wantEnabled:     true,
			wantPath:        "/custom-metrics",
			wantRequireAuth: false,
			wantAuthToken:   "my-token",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Clear all env vars
			for _, key := range envKeys {
				os.Unsetenv(key)
			}
			// Set test-specific env vars
			for k, v := range tt.envs {
				os.Setenv(k, v)
			}

			cfg := MetricsConfigFromEnv()

			if cfg.Enabled != tt.wantEnabled {
				t.Errorf("Enabled = %v, want %v", cfg.Enabled, tt.wantEnabled)
			}
			if cfg.Path != tt.wantPath {
				t.Errorf("Path = %q, want %q", cfg.Path, tt.wantPath)
			}
			if cfg.RequireAuth != tt.wantRequireAuth {
				t.Errorf("RequireAuth = %v, want %v", cfg.RequireAuth, tt.wantRequireAuth)
			}
			if cfg.AuthToken != tt.wantAuthToken {
				t.Errorf("AuthToken = %q, want %q", cfg.AuthToken, tt.wantAuthToken)
			}
		})
	}
}

// =============================================================================
// Metrics Auth Middleware Unit Tests
// =============================================================================

func TestMetricsAuthMiddleware_ValidToken(t *testing.T) {
	handler := metricsAuth("test-token")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("metrics"))
	}))

	req := httptest.NewRequest("GET", "/metrics", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}
}

func TestMetricsAuthMiddleware_InvalidToken(t *testing.T) {
	handler := metricsAuth("test-token")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("handler should not be called for invalid token")
	}))

	req := httptest.NewRequest("GET", "/metrics", nil)
	req.Header.Set("Authorization", "Bearer wrong-token")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected status 401, got %d", rec.Code)
	}
}

func TestMetricsAuthMiddleware_MissingAuth(t *testing.T) {
	handler := metricsAuth("test-token")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("handler should not be called without auth")
	}))

	req := httptest.NewRequest("GET", "/metrics", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected status 401, got %d", rec.Code)
	}
}

func TestSecureCompare(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"", "", true},
		{"a", "a", true},
		{"abc", "abc", true},
		{"test-token-123", "test-token-123", true},
		{"a", "b", false},
		{"abc", "abd", false},
		{"abc", "ab", false},
		{"ab", "abc", false},
		{"", "a", false},
		{"a", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.a+"_"+tt.b, func(t *testing.T) {
			if got := secureCompare(tt.a, tt.b); got != tt.want {
				t.Errorf("secureCompare(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
			}
		})
	}
}

// =============================================================================
// CORS Validation Tests
// =============================================================================

func TestValidateCORSConfig_ValidConfigs(t *testing.T) {
	tests := []struct {
		name string
		cfg  CORSConfig
	}{
		{
			name: "disabled CORS is always valid",
			cfg: CORSConfig{
				Enabled:     false,
				Origins:     []string{"*"},
				Credentials: true, // Would be invalid if enabled
			},
		},
		{
			name: "wildcard without credentials",
			cfg: CORSConfig{
				Enabled:     true,
				Origins:     []string{"*"},
				Credentials: false,
			},
		},
		{
			name: "specific origins with credentials",
			cfg: CORSConfig{
				Enabled:     true,
				Origins:     []string{"https://example.com", "https://app.example.com"},
				Credentials: true,
			},
		},
		{
			name: "specific origins without credentials",
			cfg: CORSConfig{
				Enabled:     true,
				Origins:     []string{"https://example.com"},
				Credentials: false,
			},
		},
		{
			name: "empty origins with credentials",
			cfg: CORSConfig{
				Enabled:     true,
				Origins:     []string{},
				Credentials: true,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidateCORSConfig(tt.cfg); err != nil {
				t.Errorf("ValidateCORSConfig() returned unexpected error: %v", err)
			}
		})
	}
}

func TestValidateCORSConfig_CredentialsWithWildcard(t *testing.T) {
	cfg := CORSConfig{
		Enabled:     true,
		Origins:     []string{"*"},
		Credentials: true,
	}

	err := ValidateCORSConfig(cfg)

	if err == nil {
		t.Error("ValidateCORSConfig() should return error for credentials with wildcard")
	}

	if err != ErrCORSCredentialsWithWildcard {
		t.Errorf("ValidateCORSConfig() error = %v, want %v", err, ErrCORSCredentialsWithWildcard)
	}
}

func TestValidateCORSConfig_WildcardAmongSpecificOrigins(t *testing.T) {
	// Even if wildcard is mixed with specific origins, it should still fail
	cfg := CORSConfig{
		Enabled:     true,
		Origins:     []string{"https://example.com", "*", "https://other.com"},
		Credentials: true,
	}

	err := ValidateCORSConfig(cfg)

	if err == nil {
		t.Error("ValidateCORSConfig() should return error when wildcard is among origins with credentials")
	}
}

func TestCORSValidation_StrictModeFailsStartup(t *testing.T) {
	h := &fullMockHandlers{}

	// Invalid config: credentials + wildcard with strict mode
	cfg := Config{
		Security: SecurityConfig{CSRFEnabled: false},
		CORS: CORSConfig{
			Enabled:     true,
			Origins:     []string{"*"},
			Credentials: true,
			Strict:      true, // Should cause panic
		},
	}

	// Should panic with strict mode
	defer func() {
		if r := recover(); r == nil {
			t.Error("New() should panic with strict mode and invalid CORS config")
		} else {
			panicMsg, ok := r.(string)
			if !ok {
				t.Errorf("panic value should be string, got %T", r)
			}
			if !strings.Contains(panicMsg, "CORS") {
				t.Errorf("panic message should mention CORS, got %q", panicMsg)
			}
		}
	}()

	New(h, cfg)
}

func TestCORSValidation_NonStrictModeAllowsStartup(t *testing.T) {
	h := &fullMockHandlers{}

	// Invalid config: credentials + wildcard but NOT strict mode
	cfg := Config{
		Security: SecurityConfig{CSRFEnabled: false},
		CORS: CORSConfig{
			Enabled:     true,
			Origins:     []string{"*"},
			Credentials: true,
			Strict:      false, // Should only warn, not panic
		},
	}

	// Should NOT panic - just logs a warning
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("New() should not panic without strict mode, got panic: %v", r)
		}
	}()

	router := New(h, cfg)
	if router == nil {
		t.Error("New() should return a valid router even with invalid CORS config (non-strict)")
	}
}

func TestCORSValidation_ValidConfigWithStrictMode(t *testing.T) {
	h := &fullMockHandlers{}

	// Valid config: credentials with specific origins, strict mode enabled
	cfg := Config{
		Security: SecurityConfig{CSRFEnabled: false},
		CORS: CORSConfig{
			Enabled:     true,
			Origins:     []string{"https://example.com"},
			Credentials: true,
			Strict:      true, // Strict mode but config is valid
		},
	}

	// Should NOT panic - config is valid
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("New() should not panic with valid CORS config, got panic: %v", r)
		}
	}()

	router := New(h, cfg)
	if router == nil {
		t.Error("New() should return a valid router with valid CORS config")
	}
}

func TestCORSConfigFromEnv_StrictMode(t *testing.T) {
	// Save and restore env
	envKeys := []string{"CORS_ENABLED", "CORS_ORIGINS", "CORS_CREDENTIALS", "CORS_STRICT"}
	oldValues := make(map[string]string)
	for _, key := range envKeys {
		oldValues[key] = getEnvOrEmpty(key)
	}
	t.Cleanup(func() {
		for _, key := range envKeys {
			setEnvOrUnset(key, oldValues[key])
		}
	})

	tests := []struct {
		name       string
		envs       map[string]string
		wantStrict bool
	}{
		{
			name:       "strict mode defaults to false",
			envs:       map[string]string{},
			wantStrict: false,
		},
		{
			name:       "strict mode enabled",
			envs:       map[string]string{"CORS_STRICT": "true"},
			wantStrict: true,
		},
		{
			name:       "strict mode disabled explicitly",
			envs:       map[string]string{"CORS_STRICT": "false"},
			wantStrict: false,
		},
		{
			name:       "strict mode with 1",
			envs:       map[string]string{"CORS_STRICT": "1"},
			wantStrict: true,
		},
		{
			name:       "strict mode with yes",
			envs:       map[string]string{"CORS_STRICT": "yes"},
			wantStrict: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Clear all env vars
			for _, key := range envKeys {
				os.Unsetenv(key)
			}
			// Set test-specific env vars
			for k, v := range tt.envs {
				os.Setenv(k, v)
			}

			cfg := CORSConfigFromEnv()

			if cfg.Strict != tt.wantStrict {
				t.Errorf("Strict = %v, want %v", cfg.Strict, tt.wantStrict)
			}
		})
	}
}
