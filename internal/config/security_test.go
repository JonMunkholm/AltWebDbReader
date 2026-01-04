package config

import (
	"testing"
)

func TestIsProduction(t *testing.T) {
	tests := []struct {
		name   string
		env    string
		goEnv  string
		expect bool
	}{
		// Production indicators
		{"ENV=production", "production", "", true},
		{"ENV=prod", "prod", "", true},
		{"ENV=PRODUCTION (uppercase)", "PRODUCTION", "", true},
		{"ENV=PROD (uppercase)", "PROD", "", true},
		{"GO_ENV=production", "", "production", true},
		{"GO_ENV=prod", "", "prod", true},
		{"GO_ENV=Production (mixed case)", "", "Production", true},
		{"both set to production", "production", "production", true},

		// Non-production indicators
		{"ENV=development", "development", "", false},
		{"ENV=dev", "dev", "", false},
		{"ENV=staging", "staging", "", false},
		{"ENV=test", "test", "", false},
		{"GO_ENV=development", "", "development", false},
		{"GO_ENV=dev", "", "dev", false},
		{"neither set", "", "", false},
		{"empty strings", "", "", false},

		// Edge cases
		{"ENV with spaces", "  production  ", "", true},
		{"GO_ENV with spaces", "", "  prod  ", true},
		{"production substring (not exact)", "preproduction", "", false},
		{"prod substring (not exact)", "nonprod", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Clear environment
			t.Setenv("ENV", tt.env)
			t.Setenv("GO_ENV", tt.goEnv)

			got := IsProduction()
			if got != tt.expect {
				t.Errorf("IsProduction() = %v, want %v (ENV=%q, GO_ENV=%q)",
					got, tt.expect, tt.env, tt.goEnv)
			}
		})
	}
}

func TestHasSSLDisabled(t *testing.T) {
	tests := []struct {
		name   string
		dsn    string
		expect bool
	}{
		// SSL disabled cases
		{"sslmode=disable", "postgres://localhost/db?sslmode=disable", true},
		{"sslmode=disable uppercase", "postgres://localhost/db?SSLMODE=DISABLE", true},
		{"sslmode=disable mixed case", "postgres://localhost/db?SSLMode=Disable", true},
		{"sslmode=disable with other params", "postgres://user:pass@localhost:5432/db?sslmode=disable&connect_timeout=5", true},
		{"sslmode=disable first param", "postgres://localhost/db?sslmode=disable&app=test", true},
		{"sslmode=disable middle param", "postgres://localhost/db?app=test&sslmode=disable&timeout=5", true},

		// SSL enabled or not set cases
		{"sslmode=require", "postgres://localhost/db?sslmode=require", false},
		{"sslmode=verify-full", "postgres://localhost/db?sslmode=verify-full", false},
		{"sslmode=verify-ca", "postgres://localhost/db?sslmode=verify-ca", false},
		{"sslmode=prefer", "postgres://localhost/db?sslmode=prefer", false},
		{"no sslmode parameter", "postgres://localhost/db", false},
		{"no sslmode with other params", "postgres://localhost/db?connect_timeout=5", false},

		// Edge cases
		{"empty DSN", "", false},
		{"MySQL DSN (no sslmode)", "mysql://localhost/db?ssl=false", false},
		{"sslmode in password (false positive check)", "postgres://user:sslmode=disable@localhost/db?sslmode=require", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := HasSSLDisabled(tt.dsn)
			if got != tt.expect {
				t.Errorf("HasSSLDisabled(%q) = %v, want %v", tt.dsn, got, tt.expect)
			}
		})
	}
}

func TestRequireSSL(t *testing.T) {
	tests := []struct {
		name   string
		value  string
		expect bool
	}{
		// True values
		{"true lowercase", "true", true},
		{"TRUE uppercase", "TRUE", true},
		{"True mixed", "True", true},
		{"1", "1", true},
		{"yes lowercase", "yes", true},
		{"YES uppercase", "YES", true},

		// False values
		{"false", "false", false},
		{"FALSE", "FALSE", false},
		{"0", "0", false},
		{"no", "no", false},
		{"empty", "", false},
		{"not set (empty)", "", false},
		{"random string", "enabled", false},

		// Edge cases
		{"true with spaces", "  true  ", true},
		{"yes with spaces", "  yes  ", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DB_REQUIRE_SSL", tt.value)

			got := RequireSSL()
			if got != tt.expect {
				t.Errorf("RequireSSL() = %v, want %v (DB_REQUIRE_SSL=%q)", got, tt.expect, tt.value)
			}
		})
	}
}

// TestSSLSecurityScenarios tests the combined behavior of the security functions
// as they would be used together in app.go
func TestSSLSecurityScenarios(t *testing.T) {
	tests := []struct {
		name          string
		dsn           string
		env           string
		requireSSL    string
		expectWarning bool // Would log warning in production
		expectError   bool // Would return error with DB_REQUIRE_SSL
	}{
		{
			name:          "development with sslmode=disable - safe",
			dsn:           "postgres://localhost/db?sslmode=disable",
			env:           "development",
			requireSSL:    "",
			expectWarning: false,
			expectError:   false,
		},
		{
			name:          "production with sslmode=disable - warning",
			dsn:           "postgres://localhost/db?sslmode=disable",
			env:           "production",
			requireSSL:    "",
			expectWarning: true,
			expectError:   false,
		},
		{
			name:          "production with sslmode=require - safe",
			dsn:           "postgres://localhost/db?sslmode=require",
			env:           "production",
			requireSSL:    "",
			expectWarning: false,
			expectError:   false,
		},
		{
			name:          "any env with DB_REQUIRE_SSL and sslmode=disable - error",
			dsn:           "postgres://localhost/db?sslmode=disable",
			env:           "development",
			requireSSL:    "true",
			expectWarning: false, // Error takes precedence
			expectError:   true,
		},
		{
			name:          "production with DB_REQUIRE_SSL and sslmode=require - safe",
			dsn:           "postgres://localhost/db?sslmode=require",
			env:           "production",
			requireSSL:    "true",
			expectWarning: false,
			expectError:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("ENV", tt.env)
			t.Setenv("GO_ENV", "")
			t.Setenv("DB_REQUIRE_SSL", tt.requireSSL)

			sslDisabled := HasSSLDisabled(tt.dsn)
			isProduction := IsProduction()
			requireSSL := RequireSSL()

			// Check error scenario
			shouldError := sslDisabled && requireSSL
			if shouldError != tt.expectError {
				t.Errorf("error scenario: got shouldError=%v, want %v", shouldError, tt.expectError)
			}

			// Check warning scenario (only if no error)
			shouldWarn := !shouldError && sslDisabled && isProduction
			if shouldWarn != tt.expectWarning {
				t.Errorf("warning scenario: got shouldWarn=%v, want %v", shouldWarn, tt.expectWarning)
			}
		})
	}
}
