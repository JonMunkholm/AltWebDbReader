package main

import (
	"testing"
	"time"

	"github.com/JonMunkholm/WebDbReader/internal/config"
)

// =============================================================================
// Security Best Practices - Configuration Tests
// =============================================================================

// TestSecurityConstants verifies security-related constants are properly set.
// These tests ensure the config package exports sensible default values.
func TestSecurityConstants(t *testing.T) {
	// Query timeout should be reasonable (not too long, not too short)
	if config.DefaultQueryTimeout < 1*time.Second {
		t.Error("DefaultQueryTimeout is too short, may cause premature timeouts")
	}
	if config.DefaultQueryTimeout > 60*time.Second {
		t.Error("DefaultQueryTimeout is too long, may allow resource exhaustion")
	}

	// Max limit should prevent excessive data transfer
	if config.MaxLimit > 10000 {
		t.Error("MaxLimit is too high, may allow memory exhaustion")
	}
	if config.MaxLimit < 100 {
		t.Error("MaxLimit is too low, may frustrate legitimate use")
	}

	// Default limit should be sensible
	if config.DefaultLimit > config.MaxLimit {
		t.Errorf("DefaultLimit (%d) > MaxLimit (%d)", config.DefaultLimit, config.MaxLimit)
	}
	if config.DefaultLimit < 1 {
		t.Error("DefaultLimit must be at least 1")
	}
}

// TestConfigValidationPreventsInsecureSettings verifies that the config
// validation rejects configurations that could be insecure.
func TestConfigValidationPreventsInsecureSettings(t *testing.T) {
	tests := []struct {
		name   string
		modify func(*config.Config)
	}{
		{
			name: "zero query timeout",
			modify: func(c *config.Config) {
				c.Query.Timeout = 0
			},
		},
		{
			name: "zero default limit",
			modify: func(c *config.Config) {
				c.Query.DefaultLimit = 0
			},
		},
		{
			name: "default limit exceeds max",
			modify: func(c *config.Config) {
				c.Query.DefaultLimit = 2000
				c.Query.MaxLimit = 1000
			},
		},
		{
			name: "empty server address",
			modify: func(c *config.Config) {
				c.Server.Addr = ""
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validConfig()
			tt.modify(cfg)

			if err := cfg.Validate(); err == nil {
				t.Errorf("config should be invalid when %s, but Validate() returned nil", tt.name)
			}
		})
	}
}

// validConfig returns a valid configuration for testing modifications.
func validConfig() *config.Config {
	return &config.Config{
		Server: config.ServerConfig{
			Addr:         ":8080",
			ReadTimeout:  15 * time.Second,
			WriteTimeout: 30 * time.Second,
			IdleTimeout:  60 * time.Second,
		},
		DB: config.DBConfig{
			Driver:          "postgres",
			DSN:             "postgres://localhost/test",
			MaxOpenConns:    25,
			MaxIdleConns:    5,
			ConnMaxLifetime: 5 * time.Minute,
			ConnMaxIdleTime: 1 * time.Minute,
		},
		Query: config.QueryConfig{
			DefaultLimit:        200,
			MaxLimit:            1000,
			MaxExportRows:       100000,
			Timeout:             8 * time.Second,
			DefaultExampleQuery: "SELECT 1",
		},
		Timeouts: config.TimeoutConfig{
			SchemaLoad:          30 * time.Second,
			LLMGeneration:       60 * time.Second,
			ShutdownGracePeriod: 10 * time.Second,
		},
	}
}
