// Package config provides configuration for WebDbReader.
// This file contains security-related configuration helpers.
package config

import (
	"os"
	"strings"
)

// IsProduction returns true if the application is running in a production environment.
// It checks the ENV and GO_ENV environment variables for production indicators.
//
// Production indicators: "production", "prod" (case-insensitive)
func IsProduction() bool {
	env := strings.ToLower(strings.TrimSpace(os.Getenv("ENV")))
	goEnv := strings.ToLower(strings.TrimSpace(os.Getenv("GO_ENV")))

	return env == "production" || env == "prod" ||
		goEnv == "production" || goEnv == "prod"
}

// HasSSLDisabled returns true if the given DSN contains sslmode=disable.
// This is a security concern in production environments where database
// connections should be encrypted.
func HasSSLDisabled(dsn string) bool {
	return strings.Contains(strings.ToLower(dsn), "sslmode=disable")
}

// RequireSSL returns true if the DB_REQUIRE_SSL environment variable is set to true.
// When enabled, the application will refuse to start if sslmode=disable is detected.
func RequireSSL() bool {
	val := strings.ToLower(strings.TrimSpace(os.Getenv("DB_REQUIRE_SSL")))
	return val == "true" || val == "1" || val == "yes"
}
