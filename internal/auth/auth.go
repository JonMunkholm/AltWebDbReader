// Package auth provides authentication middleware for WebDbReader.
// Supports both API Key (via X-API-Key header or Bearer token) and Basic Auth.
//
// SECURITY: Authentication is REQUIRED by default. To run without auth,
// you must explicitly set AUTH_DISABLED=true in the environment.
package auth

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/JonMunkholm/WebDbReader/internal/response"
)

// Config holds authentication configuration.
type Config struct {
	User        string   // Basic auth username
	Password    string   // Basic auth password
	APIKey      string   // API key for header auth
	Disabled    bool     // Explicitly disable auth (requires AUTH_DISABLED=true)
	PublicPaths []string // Paths that skip auth (e.g., /health)
}

// ConfigFromEnv creates a Config from environment variables.
func ConfigFromEnv() Config {
	return Config{
		User:        os.Getenv("AUTH_USER"),
		Password:    os.Getenv("AUTH_PASS"),
		APIKey:      os.Getenv("AUTH_API_KEY"),
		Disabled:    parseBoolEnv(os.Getenv("AUTH_DISABLED")),
		PublicPaths: []string{"/health", "/healthz", "/ready", "/readyz"},
	}
}

// parseBoolEnv parses common boolean representations from environment variables.
// Returns true for "true", "1", "yes" (case-insensitive). All other values return false.
func parseBoolEnv(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	return s == "true" || s == "1" || s == "yes"
}

// Validate checks that the authentication configuration is secure.
// Returns an error if:
//   - Auth is not explicitly disabled AND no valid auth method is configured
//   - Partial basic auth config (user without password or vice versa)
//
// This method should be called at application startup to fail fast on misconfig.
func (c Config) Validate() error {
	// If explicitly disabled, allow it (caller should log a warning)
	if c.Disabled {
		return nil
	}

	hasAPIKey := c.APIKey != ""
	hasUser := c.User != ""
	hasPass := c.Password != ""

	// Valid: API key configured
	if hasAPIKey {
		return nil
	}

	// Valid: Both user AND password configured
	if hasUser && hasPass {
		return nil
	}

	// Invalid: Partial basic auth config (common misconfiguration)
	if hasUser && !hasPass {
		return errors.New("security: AUTH_USER is set but AUTH_PASS is empty - both are required for basic auth")
	}
	if !hasUser && hasPass {
		return errors.New("security: AUTH_PASS is set but AUTH_USER is empty - both are required for basic auth")
	}

	// No auth configured and not explicitly disabled - this is the secure default
	return errors.New("security: authentication required but not configured\n" +
		"  Options:\n" +
		"    1. Set AUTH_USER and AUTH_PASS for basic auth\n" +
		"    2. Set AUTH_API_KEY for API key auth\n" +
		"    3. Set AUTH_DISABLED=true to explicitly disable (NOT recommended for production)")
}

// Enabled returns true if authentication should be enforced.
// Returns false only if auth is explicitly disabled via AUTH_DISABLED=true.
func (c Config) Enabled() bool {
	if c.Disabled {
		return false
	}
	// After Validate() passes, we know at least one valid auth method is configured
	return c.APIKey != "" || (c.User != "" && c.Password != "")
}

// Middleware returns an HTTP middleware that enforces authentication.
// If authentication is not configured, this middleware should not be used.
func Middleware(cfg Config) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Skip auth for public paths
			for _, path := range cfg.PublicPaths {
				if r.URL.Path == path {
					next.ServeHTTP(w, r)
					return
				}
			}

			// Try API key first (header: X-API-Key or Authorization: Bearer)
			if cfg.APIKey != "" {
				key := r.Header.Get("X-API-Key")
				if key == "" {
					auth := r.Header.Get("Authorization")
					if strings.HasPrefix(auth, "Bearer ") {
						key = strings.TrimPrefix(auth, "Bearer ")
					}
				}
				if secureCompare(key, cfg.APIKey) {
					next.ServeHTTP(w, r)
					return
				}
			}

			// Try Basic Auth
			if cfg.User != "" && cfg.Password != "" {
				user, pass, ok := r.BasicAuth()
				if ok && secureCompare(user, cfg.User) && secureCompare(pass, cfg.Password) {
					next.ServeHTTP(w, r)
					return
				}
			}

			// Auth failed - request credentials with consistent JSON response
			w.Header().Set("WWW-Authenticate", `Basic realm="WebDbReader"`)
			response.Write(w, http.StatusUnauthorized, response.Err(response.CodeAuthRequired, "Unauthorized"))
		})
	}
}

// secureCompare performs constant-time string comparison to prevent timing attacks.
func secureCompare(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
