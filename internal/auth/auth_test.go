package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConfig_Validate(t *testing.T) {
	tests := []struct {
		name    string
		config  Config
		wantErr bool
		errMsg  string // Substring to match in error message
	}{
		// Valid configurations
		{
			name: "valid: API key only",
			config: Config{
				APIKey: "secret-key",
			},
			wantErr: false,
		},
		{
			name: "valid: basic auth (user + password)",
			config: Config{
				User:     "admin",
				Password: "secret",
			},
			wantErr: false,
		},
		{
			name: "valid: both API key and basic auth",
			config: Config{
				User:     "admin",
				Password: "secret",
				APIKey:   "api-key",
			},
			wantErr: false,
		},
		{
			name: "valid: explicitly disabled",
			config: Config{
				Disabled: true,
			},
			wantErr: false,
		},

		// Invalid configurations - should fail fast
		{
			name:    "invalid: no auth configured",
			config:  Config{},
			wantErr: true,
			errMsg:  "authentication required but not configured",
		},
		{
			name: "invalid: user without password",
			config: Config{
				User: "admin",
			},
			wantErr: true,
			errMsg:  "AUTH_USER is set but AUTH_PASS is empty",
		},
		{
			name: "invalid: password without user",
			config: Config{
				Password: "secret",
			},
			wantErr: true,
			errMsg:  "AUTH_PASS is set but AUTH_USER is empty",
		},
		{
			name: "invalid: empty user with password",
			config: Config{
				User:     "",
				Password: "secret",
			},
			wantErr: true,
			errMsg:  "AUTH_PASS is set but AUTH_USER is empty",
		},
		{
			name: "invalid: user with empty password",
			config: Config{
				User:     "admin",
				Password: "",
			},
			wantErr: true,
			errMsg:  "AUTH_USER is set but AUTH_PASS is empty",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.config.Validate()
			if tt.wantErr {
				if err == nil {
					t.Errorf("Validate() expected error, got nil")
					return
				}
				if tt.errMsg != "" && !contains(err.Error(), tt.errMsg) {
					t.Errorf("Validate() error = %q, want substring %q", err.Error(), tt.errMsg)
				}
			} else {
				if err != nil {
					t.Errorf("Validate() unexpected error: %v", err)
				}
			}
		})
	}
}

func TestConfig_Enabled(t *testing.T) {
	tests := []struct {
		name   string
		config Config
		want   bool
	}{
		{
			name: "enabled: API key",
			config: Config{
				APIKey: "secret",
			},
			want: true,
		},
		{
			name: "enabled: basic auth",
			config: Config{
				User:     "admin",
				Password: "pass",
			},
			want: true,
		},
		{
			name: "enabled: both methods",
			config: Config{
				User:     "admin",
				Password: "pass",
				APIKey:   "key",
			},
			want: true,
		},
		{
			name: "disabled: explicit disable",
			config: Config{
				Disabled: true,
			},
			want: false,
		},
		{
			name: "disabled: explicit disable overrides credentials",
			config: Config{
				User:     "admin",
				Password: "pass",
				APIKey:   "key",
				Disabled: true,
			},
			want: false,
		},
		{
			name:   "disabled: no config (but this should fail Validate first)",
			config: Config{},
			want:   false,
		},
		{
			name: "disabled: partial basic auth (user only - should fail Validate first)",
			config: Config{
				User: "admin",
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.config.Enabled(); got != tt.want {
				t.Errorf("Enabled() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseBoolEnv(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		// True values
		{"true", true},
		{"TRUE", true},
		{"True", true},
		{"1", true},
		{"yes", true},
		{"YES", true},
		{"Yes", true},
		{" true ", true}, // with whitespace
		{" 1 ", true},

		// False values
		{"false", false},
		{"FALSE", false},
		{"0", false},
		{"no", false},
		{"", false},
		{"anything", false},
		{"enabled", false}, // only exact matches work
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			if got := parseBoolEnv(tt.input); got != tt.want {
				t.Errorf("parseBoolEnv(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

func TestMiddleware_APIKey(t *testing.T) {
	cfg := Config{
		APIKey: "test-api-key",
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("OK"))
	})

	middleware := Middleware(cfg)(handler)

	tests := []struct {
		name           string
		setupRequest   func(*http.Request)
		expectedStatus int
	}{
		{
			name:           "no auth header",
			setupRequest:   func(r *http.Request) {},
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name: "valid X-API-Key header",
			setupRequest: func(r *http.Request) {
				r.Header.Set("X-API-Key", "test-api-key")
			},
			expectedStatus: http.StatusOK,
		},
		{
			name: "invalid X-API-Key header",
			setupRequest: func(r *http.Request) {
				r.Header.Set("X-API-Key", "wrong-key")
			},
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name: "valid Bearer token",
			setupRequest: func(r *http.Request) {
				r.Header.Set("Authorization", "Bearer test-api-key")
			},
			expectedStatus: http.StatusOK,
		},
		{
			name: "invalid Bearer token",
			setupRequest: func(r *http.Request) {
				r.Header.Set("Authorization", "Bearer wrong-key")
			},
			expectedStatus: http.StatusUnauthorized,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			tt.setupRequest(req)
			rr := httptest.NewRecorder()

			middleware.ServeHTTP(rr, req)

			if rr.Code != tt.expectedStatus {
				t.Errorf("got status %d, want %d", rr.Code, tt.expectedStatus)
			}
		})
	}
}

func TestMiddleware_BasicAuth(t *testing.T) {
	cfg := Config{
		User:     "admin",
		Password: "secret",
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("OK"))
	})

	middleware := Middleware(cfg)(handler)

	tests := []struct {
		name           string
		user           string
		pass           string
		expectedStatus int
	}{
		{
			name:           "valid credentials",
			user:           "admin",
			pass:           "secret",
			expectedStatus: http.StatusOK,
		},
		{
			name:           "wrong password",
			user:           "admin",
			pass:           "wrong",
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "wrong username",
			user:           "wrong",
			pass:           "secret",
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "empty credentials",
			user:           "",
			pass:           "",
			expectedStatus: http.StatusUnauthorized,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tt.user != "" || tt.pass != "" {
				req.SetBasicAuth(tt.user, tt.pass)
			}
			rr := httptest.NewRecorder()

			middleware.ServeHTTP(rr, req)

			if rr.Code != tt.expectedStatus {
				t.Errorf("got status %d, want %d", rr.Code, tt.expectedStatus)
			}
		})
	}
}

func TestMiddleware_PublicPaths(t *testing.T) {
	cfg := Config{
		APIKey:      "secret",
		PublicPaths: []string{"/health", "/healthz"},
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	middleware := Middleware(cfg)(handler)

	tests := []struct {
		path           string
		expectedStatus int
	}{
		{"/health", http.StatusOK},     // public
		{"/healthz", http.StatusOK},    // public
		{"/", http.StatusUnauthorized}, // requires auth
		{"/api", http.StatusUnauthorized},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			rr := httptest.NewRecorder()

			middleware.ServeHTTP(rr, req)

			if rr.Code != tt.expectedStatus {
				t.Errorf("path %s: got status %d, want %d", tt.path, rr.Code, tt.expectedStatus)
			}
		})
	}
}

// TestSecurityFailSafe verifies the fail-safe behavior:
// The system MUST require explicit auth config or explicit disable.
func TestSecurityFailSafe(t *testing.T) {
	// Simulate what happens when app starts with no auth config
	cfg := Config{
		User:     "",
		Password: "",
		APIKey:   "",
		Disabled: false,
	}

	// This MUST fail validation
	err := cfg.Validate()
	if err == nil {
		t.Fatal("SECURITY VIOLATION: empty auth config should fail validation")
	}

	// The error message should guide the user
	errStr := err.Error()
	if !contains(errStr, "AUTH_USER") || !contains(errStr, "AUTH_API_KEY") || !contains(errStr, "AUTH_DISABLED") {
		t.Error("Error message should mention all config options")
	}
}

// TestSecureCompare verifies constant-time comparison is used
func TestSecureCompare(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"secret", "secret", true},
		{"secret", "SECRET", false},
		{"secret", "secre", false},
		{"secret", "secretx", false},
		{"", "", true},
		{"a", "", false},
		{"", "a", false},
	}

	for _, tt := range tests {
		if got := secureCompare(tt.a, tt.b); got != tt.want {
			t.Errorf("secureCompare(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}
}

func contains(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// ----------------------------------------------------------------------------
// ConfigFromEnv Tests
// ----------------------------------------------------------------------------

func TestConfigFromEnv(t *testing.T) {
	tests := []struct {
		name         string
		envVars      map[string]string
		wantUser     string
		wantPassword string
		wantAPIKey   string
		wantDisabled bool
	}{
		{
			name: "all env vars set",
			envVars: map[string]string{
				"AUTH_USER":     "admin",
				"AUTH_PASS":     "secret123",
				"AUTH_API_KEY":  "api-key-xyz",
				"AUTH_DISABLED": "false",
			},
			wantUser:     "admin",
			wantPassword: "secret123",
			wantAPIKey:   "api-key-xyz",
			wantDisabled: false,
		},
		{
			name: "only user and password set",
			envVars: map[string]string{
				"AUTH_USER": "testuser",
				"AUTH_PASS": "testpass",
			},
			wantUser:     "testuser",
			wantPassword: "testpass",
		},
		{
			name: "only api key set",
			envVars: map[string]string{
				"AUTH_API_KEY": "my-api-key",
			},
			wantAPIKey: "my-api-key",
		},
		{
			name:    "no env vars set",
			envVars: map[string]string{},
		},
		{
			name: "disabled with true",
			envVars: map[string]string{
				"AUTH_DISABLED": "true",
			},
			wantDisabled: true,
		},
		{
			name: "disabled with 1",
			envVars: map[string]string{
				"AUTH_DISABLED": "1",
			},
			wantDisabled: true,
		},
		{
			name: "disabled with yes",
			envVars: map[string]string{
				"AUTH_DISABLED": "yes",
			},
			wantDisabled: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Clear env vars
			t.Setenv("AUTH_USER", "")
			t.Setenv("AUTH_PASS", "")
			t.Setenv("AUTH_API_KEY", "")
			t.Setenv("AUTH_DISABLED", "")

			// Set test env vars
			for key, value := range tt.envVars {
				t.Setenv(key, value)
			}

			cfg := ConfigFromEnv()

			if cfg.User != tt.wantUser {
				t.Errorf("User = %q, want %q", cfg.User, tt.wantUser)
			}
			if cfg.Password != tt.wantPassword {
				t.Errorf("Password = %q, want %q", cfg.Password, tt.wantPassword)
			}
			if cfg.APIKey != tt.wantAPIKey {
				t.Errorf("APIKey = %q, want %q", cfg.APIKey, tt.wantAPIKey)
			}
			if cfg.Disabled != tt.wantDisabled {
				t.Errorf("Disabled = %v, want %v", cfg.Disabled, tt.wantDisabled)
			}
		})
	}
}

func TestConfigFromEnv_PublicPaths(t *testing.T) {
	cfg := ConfigFromEnv()

	expected := []string{"/health", "/healthz", "/ready", "/readyz"}
	if len(cfg.PublicPaths) != len(expected) {
		t.Fatalf("PublicPaths length = %d, want %d", len(cfg.PublicPaths), len(expected))
	}
	for i, path := range expected {
		if cfg.PublicPaths[i] != path {
			t.Errorf("PublicPaths[%d] = %q, want %q", i, cfg.PublicPaths[i], path)
		}
	}
}

// ----------------------------------------------------------------------------
// Extended API Key Tests (Bearer edge cases)
// ----------------------------------------------------------------------------

func TestMiddleware_APIKey_BearerEdgeCases(t *testing.T) {
	cfg := Config{
		APIKey: "secret-token",
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	middleware := Middleware(cfg)(handler)

	tests := []struct {
		name           string
		authHeader     string
		expectedStatus int
	}{
		{
			name:           "bearer without space",
			authHeader:     "Bearersecret-token",
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "bearer with empty token",
			authHeader:     "Bearer ",
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "lowercase bearer",
			authHeader:     "bearer secret-token",
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "bearer with extra space",
			authHeader:     "Bearer  secret-token",
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "token without bearer prefix",
			authHeader:     "secret-token",
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "basic auth header not treated as bearer",
			authHeader:     "Basic dXNlcjpwYXNz",
			expectedStatus: http.StatusUnauthorized,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api", nil)
			req.Header.Set("Authorization", tt.authHeader)
			rr := httptest.NewRecorder()

			middleware.ServeHTTP(rr, req)

			if rr.Code != tt.expectedStatus {
				t.Errorf("got status %d, want %d", rr.Code, tt.expectedStatus)
			}
		})
	}
}

func TestMiddleware_APIKey_CaseSensitive(t *testing.T) {
	cfg := Config{
		APIKey: "CaseSensitiveKey",
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	middleware := Middleware(cfg)(handler)

	tests := []struct {
		name           string
		key            string
		expectedStatus int
	}{
		{"exact match", "CaseSensitiveKey", http.StatusOK},
		{"all lowercase", "casesensitivekey", http.StatusUnauthorized},
		{"all uppercase", "CASESENSITIVEKEY", http.StatusUnauthorized},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("X-API-Key", tt.key)
			rr := httptest.NewRecorder()

			middleware.ServeHTTP(rr, req)

			if rr.Code != tt.expectedStatus {
				t.Errorf("got status %d, want %d", rr.Code, tt.expectedStatus)
			}
		})
	}
}

func TestMiddleware_XAPIKey_TakesPriorityOverBearer(t *testing.T) {
	cfg := Config{
		APIKey: "valid-key",
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	middleware := Middleware(cfg)(handler)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-API-Key", "valid-key")
	req.Header.Set("Authorization", "Bearer wrong-key")
	rr := httptest.NewRecorder()

	middleware.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("X-API-Key should take priority: got %d, want %d", rr.Code, http.StatusOK)
	}
}

// ----------------------------------------------------------------------------
// Extended Basic Auth Tests
// ----------------------------------------------------------------------------

func TestMiddleware_BasicAuth_CaseSensitive(t *testing.T) {
	cfg := Config{
		User:     "Admin",
		Password: "Secret",
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	middleware := Middleware(cfg)(handler)

	tests := []struct {
		name           string
		user           string
		pass           string
		expectedStatus int
	}{
		{"exact match", "Admin", "Secret", http.StatusOK},
		{"lowercase user", "admin", "Secret", http.StatusUnauthorized},
		{"lowercase pass", "Admin", "secret", http.StatusUnauthorized},
		{"both lowercase", "admin", "secret", http.StatusUnauthorized},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.SetBasicAuth(tt.user, tt.pass)
			rr := httptest.NewRecorder()

			middleware.ServeHTTP(rr, req)

			if rr.Code != tt.expectedStatus {
				t.Errorf("got status %d, want %d", rr.Code, tt.expectedStatus)
			}
		})
	}
}

func TestMiddleware_BasicAuth_ColonInPassword(t *testing.T) {
	cfg := Config{
		User:     "admin",
		Password: "pass:word:with:colons",
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	middleware := Middleware(cfg)(handler)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.SetBasicAuth("admin", "pass:word:with:colons")
	rr := httptest.NewRecorder()

	middleware.ServeHTTP(rr, req)

	// Colons in password work because Go splits on first colon only
	if rr.Code != http.StatusOK {
		t.Errorf("colons in password should work: got %d, want %d", rr.Code, http.StatusOK)
	}
}

func TestMiddleware_BasicAuth_SpecialCharacters(t *testing.T) {
	cfg := Config{
		User:     "user",
		Password: "p@ss!#$%^&*()",
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	middleware := Middleware(cfg)(handler)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.SetBasicAuth("user", "p@ss!#$%^&*()")
	rr := httptest.NewRecorder()

	middleware.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("special chars in password: got %d, want %d", rr.Code, http.StatusOK)
	}
}

func TestMiddleware_BasicAuth_PartialConfig(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
	}{
		{
			name: "user only",
			cfg:  Config{User: "admin"},
		},
		{
			name: "password only",
			cfg:  Config{Password: "secret"},
		},
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			middleware := Middleware(tt.cfg)(handler)

			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.SetBasicAuth("admin", "secret")
			rr := httptest.NewRecorder()

			middleware.ServeHTTP(rr, req)

			// Partial config should deny access
			if rr.Code != http.StatusUnauthorized {
				t.Errorf("partial basic auth config should deny: got %d, want %d",
					rr.Code, http.StatusUnauthorized)
			}
		})
	}
}

// ----------------------------------------------------------------------------
// Auth Priority Tests
// ----------------------------------------------------------------------------

func TestMiddleware_AuthPriority(t *testing.T) {
	cfg := Config{
		User:     "admin",
		Password: "secret",
		APIKey:   "api-key",
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	middleware := Middleware(cfg)(handler)

	tests := []struct {
		name           string
		apiKey         string
		user           string
		pass           string
		expectedStatus int
	}{
		{
			name:           "valid API key, no basic auth",
			apiKey:         "api-key",
			expectedStatus: http.StatusOK,
		},
		{
			name:           "valid API key, invalid basic auth",
			apiKey:         "api-key",
			user:           "wrong",
			pass:           "wrong",
			expectedStatus: http.StatusOK,
		},
		{
			name:           "invalid API key, valid basic auth",
			apiKey:         "wrong",
			user:           "admin",
			pass:           "secret",
			expectedStatus: http.StatusOK,
		},
		{
			name:           "no API key, valid basic auth",
			user:           "admin",
			pass:           "secret",
			expectedStatus: http.StatusOK,
		},
		{
			name:           "invalid API key, invalid basic auth",
			apiKey:         "wrong",
			user:           "wrong",
			pass:           "wrong",
			expectedStatus: http.StatusUnauthorized,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tt.apiKey != "" {
				req.Header.Set("X-API-Key", tt.apiKey)
			}
			if tt.user != "" || tt.pass != "" {
				req.SetBasicAuth(tt.user, tt.pass)
			}
			rr := httptest.NewRecorder()

			middleware.ServeHTTP(rr, req)

			if rr.Code != tt.expectedStatus {
				t.Errorf("got status %d, want %d", rr.Code, tt.expectedStatus)
			}
		})
	}
}

// ----------------------------------------------------------------------------
// Security Tests
// ----------------------------------------------------------------------------

func TestMiddleware_WWWAuthenticateHeader(t *testing.T) {
	cfg := Config{
		User:     "admin",
		Password: "secret",
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	middleware := Middleware(cfg)(handler)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rr := httptest.NewRecorder()

	middleware.ServeHTTP(rr, req)

	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rr.Code)
	}

	wwwAuth := rr.Header().Get("WWW-Authenticate")
	expected := `Basic realm="WebDbReader"`
	if wwwAuth != expected {
		t.Errorf("WWW-Authenticate = %q, want %q", wwwAuth, expected)
	}
}

func TestMiddleware_GenericErrorMessage(t *testing.T) {
	cfg := Config{
		User:     "admin",
		Password: "secret",
		APIKey:   "api-key",
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	middleware := Middleware(cfg)(handler)

	tests := []struct {
		name  string
		setup func(*http.Request)
	}{
		{
			name: "wrong API key",
			setup: func(r *http.Request) {
				r.Header.Set("X-API-Key", "wrong")
			},
		},
		{
			name: "wrong username",
			setup: func(r *http.Request) {
				r.SetBasicAuth("wrong", "secret")
			},
		},
		{
			name: "wrong password",
			setup: func(r *http.Request) {
				r.SetBasicAuth("admin", "wrong")
			},
		},
		{
			name:  "no credentials",
			setup: func(r *http.Request) {},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			tt.setup(req)
			rr := httptest.NewRecorder()

			middleware.ServeHTTP(rr, req)

			// All failures should return same generic JSON message
			contentType := rr.Header().Get("Content-Type")
			if contentType != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", contentType)
			}
			body := rr.Body.String()
			// Should contain generic error without leaking which credential was wrong
			// (using envelope format: error.message and error.code)
			if !strings.Contains(body, `"message":"Unauthorized"`) {
				t.Errorf("body should contain generic 'Unauthorized' error message, got %q", body)
			}
			if !strings.Contains(body, `"code":"AUTH_REQUIRED"`) {
				t.Errorf("body should contain 'AUTH_REQUIRED' code, got %q", body)
			}
		})
	}
}

// ----------------------------------------------------------------------------
// Edge Cases
// ----------------------------------------------------------------------------

func TestMiddleware_PublicPaths_EdgeCases(t *testing.T) {
	cfg := Config{
		APIKey:      "secret",
		PublicPaths: []string{"/health", "/healthz", "/readyz"},
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	middleware := Middleware(cfg)(handler)

	tests := []struct {
		name           string
		path           string
		expectedStatus int
	}{
		{"/health bypasses auth", "/health", http.StatusOK},
		{"/healthz bypasses auth", "/healthz", http.StatusOK},
		{"/readyz bypasses auth", "/readyz", http.StatusOK},
		{"similar path requires auth", "/health2", http.StatusUnauthorized},
		{"subpath requires auth", "/health/check", http.StatusUnauthorized},
		{"path traversal blocked", "/./health", http.StatusUnauthorized},
		{"double dot blocked", "/../health", http.StatusUnauthorized},
		{"query string still matches", "/health?verbose=true", http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			rr := httptest.NewRecorder()

			middleware.ServeHTTP(rr, req)

			if rr.Code != tt.expectedStatus {
				t.Errorf("path %s: got %d, want %d", tt.path, rr.Code, tt.expectedStatus)
			}
		})
	}
}

func TestMiddleware_NilPublicPaths(t *testing.T) {
	cfg := Config{
		User:        "admin",
		Password:    "secret",
		PublicPaths: nil,
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	middleware := Middleware(cfg)(handler)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.SetBasicAuth("admin", "secret")
	rr := httptest.NewRecorder()

	// Should not panic
	middleware.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("nil PublicPaths: got %d, want %d", rr.Code, http.StatusOK)
	}
}

func TestMiddleware_HTTPMethods(t *testing.T) {
	cfg := Config{
		User:     "admin",
		Password: "secret",
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	middleware := Middleware(cfg)(handler)

	methods := []string{
		http.MethodGet,
		http.MethodPost,
		http.MethodPut,
		http.MethodPatch,
		http.MethodDelete,
		http.MethodHead,
		http.MethodOptions,
	}

	for _, method := range methods {
		t.Run(method, func(t *testing.T) {
			req := httptest.NewRequest(method, "/", nil)
			req.SetBasicAuth("admin", "secret")
			rr := httptest.NewRecorder()

			middleware.ServeHTTP(rr, req)

			if rr.Code != http.StatusOK {
				t.Errorf("%s: got %d, want %d", method, rr.Code, http.StatusOK)
			}
		})
	}
}

func TestMiddleware_LongCredentials(t *testing.T) {
	longKey := make([]byte, 1000)
	for i := range longKey {
		longKey[i] = 'a'
	}
	longKeyStr := string(longKey)

	cfg := Config{
		APIKey: longKeyStr,
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	middleware := Middleware(cfg)(handler)

	t.Run("valid long key", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("X-API-Key", longKeyStr)
		rr := httptest.NewRecorder()

		middleware.ServeHTTP(rr, req)

		if rr.Code != http.StatusOK {
			t.Errorf("valid long key: got %d, want %d", rr.Code, http.StatusOK)
		}
	})

	t.Run("invalid long key", func(t *testing.T) {
		wrongKey := longKeyStr[:999] + "b"
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("X-API-Key", wrongKey)
		rr := httptest.NewRecorder()

		middleware.ServeHTTP(rr, req)

		if rr.Code != http.StatusUnauthorized {
			t.Errorf("invalid long key: got %d, want %d", rr.Code, http.StatusUnauthorized)
		}
	})
}

func TestMiddleware_NoAuthConfigured(t *testing.T) {
	cfg := Config{
		PublicPaths: []string{"/health"},
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	middleware := Middleware(cfg)(handler)

	t.Run("public path works", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		rr := httptest.NewRecorder()

		middleware.ServeHTTP(rr, req)

		if rr.Code != http.StatusOK {
			t.Errorf("public path: got %d, want %d", rr.Code, http.StatusOK)
		}
	})

	t.Run("non-public path denied", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api", nil)
		rr := httptest.NewRecorder()

		middleware.ServeHTTP(rr, req)

		if rr.Code != http.StatusUnauthorized {
			t.Errorf("non-public path: got %d, want %d", rr.Code, http.StatusUnauthorized)
		}
	})
}
