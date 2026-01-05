// Package config provides centralized configuration for WebDbReader.
// All configuration is loaded from environment variables with sensible defaults.
// The Config struct is immutable after Load() returns.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/JonMunkholm/WebDbReader/internal/query"
)

// Config holds all application configuration.
// It is immutable after Load() returns.
type Config struct {
	Server         ServerConfig
	DB             DBConfig
	Query          QueryConfig
	Timeouts       TimeoutConfig
	LLMSchema      LLMSchemaConfig
	SchemaEndpoint SchemaEndpointConfig
}

// SchemaEndpointConfig controls what schema information is exposed via the /api/v1/schema endpoint.
// Secure by default: comments are excluded to prevent sensitive information leakage.
type SchemaEndpointConfig struct {
	IncludeComments bool // Include column comments (default: false for security)
}

// LLMSchemaConfig controls what schema information is sent to LLM providers.
// Secure by default: comments and row counts are excluded to minimize data exposure.
type LLMSchemaConfig struct {
	IncludeComments  bool     // Include column comments (default: false for security)
	IncludeRowCounts bool     // Include row count estimates (default: false)
	ExcludeTables    []string // Glob patterns for tables to exclude (e.g., "pg_*", "_*")
}

// ServerConfig holds HTTP server configuration.
type ServerConfig struct {
	Addr         string
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	IdleTimeout  time.Duration
}

// DBConfig holds database connection and pool configuration.
type DBConfig struct {
	Driver          string
	DSN             string
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
	ConnMaxIdleTime time.Duration
}

// QueryConfig holds query execution settings.
type QueryConfig struct {
	DefaultLimit           int
	MaxLimit               int
	MaxExportRows          int // Maximum rows allowed in CSV export (security limit)
	Timeout                time.Duration
	DefaultExampleQuery    string
	BlockDangerousKeywords bool // Block INSERT, UPDATE, DELETE, etc. keywords (default: true)
	BlockSystemTables      bool // Block pg_shadow, pg_authid, pg_settings, etc. (default: true)
}

// ValidationOptions converts QueryConfig settings to query.ValidationOptions.
// This allows handlers to use the configured validation behavior.
func (q QueryConfig) ValidationOptions() query.ValidationOptions {
	return query.ValidationOptions{
		BlockDangerousKeywords: q.BlockDangerousKeywords,
		BlockSystemTables:      q.BlockSystemTables,
	}
}

// TimeoutConfig holds operational timeout settings.
type TimeoutConfig struct {
	Startup             time.Duration // Timeout for initial database connection check
	SchemaLoad          time.Duration
	LLMGeneration       time.Duration
	ShutdownGracePeriod time.Duration
}

// Defaults as package-level constants for documentation and testing.
const (
	DefaultAddr         = ":8080"
	DefaultDBDriver     = "postgres"
	DefaultDBDSN        = "postgres://localhost/postgres?sslmode=disable"
	DefaultLimit        = 200
	MaxLimit            = 1000
	MaxExportRows       = 100000 // 100k rows max for CSV exports
	DefaultExampleQuery = "SELECT 1 AS id, 'hello' AS greeting;"
)

// Default durations.
const (
	DefaultQueryTimeout         = 8 * time.Second
	DefaultServerReadTimeout    = 15 * time.Second
	DefaultServerWriteTimeout   = 30 * time.Second
	DefaultServerIdleTimeout    = 60 * time.Second
	DefaultDBMaxOpenConns       = 25
	DefaultDBMaxIdleConns       = 5
	DefaultDBConnMaxLifetime    = 5 * time.Minute
	DefaultDBConnMaxIdleTime    = 1 * time.Minute
	DefaultStartupTimeout       = 10 * time.Second
	DefaultSchemaLoadTimeout    = 30 * time.Second
	DefaultLLMTimeout           = 60 * time.Second
	DefaultShutdownGracePeriod  = 10 * time.Second
)

// Load reads configuration from environment variables and returns an immutable Config.
// Returns an error if validation fails.
func Load() (*Config, error) {
	cfg := &Config{
		Server: ServerConfig{
			Addr:         env("ADDR", DefaultAddr),
			ReadTimeout:  envDuration("SERVER_READ_TIMEOUT", DefaultServerReadTimeout),
			WriteTimeout: envDuration("SERVER_WRITE_TIMEOUT", DefaultServerWriteTimeout),
			IdleTimeout:  envDuration("SERVER_IDLE_TIMEOUT", DefaultServerIdleTimeout),
		},
		DB: DBConfig{
			Driver:          env("DB_DRIVER", DefaultDBDriver),
			DSN:             env("DB_DSN", DefaultDBDSN),
			MaxOpenConns:    envInt("DB_MAX_OPEN_CONNS", DefaultDBMaxOpenConns),
			MaxIdleConns:    envInt("DB_MAX_IDLE_CONNS", DefaultDBMaxIdleConns),
			ConnMaxLifetime: envDuration("DB_CONN_MAX_LIFETIME", DefaultDBConnMaxLifetime),
			ConnMaxIdleTime: envDuration("DB_CONN_MAX_IDLE_TIME", DefaultDBConnMaxIdleTime),
		},
		Query: QueryConfig{
			DefaultLimit:           envInt("QUERY_DEFAULT_LIMIT", DefaultLimit),
			MaxLimit:               envInt("QUERY_MAX_LIMIT", MaxLimit),
			MaxExportRows:          envInt("QUERY_MAX_EXPORT_ROWS", MaxExportRows),
			Timeout:                envDuration("QUERY_TIMEOUT", DefaultQueryTimeout),
			DefaultExampleQuery:    env("QUERY_EXAMPLE", DefaultExampleQuery),
			BlockDangerousKeywords: envBool("QUERY_BLOCK_DANGEROUS_KEYWORDS", true),
			BlockSystemTables:      envBool("QUERY_BLOCK_SYSTEM_TABLES", true),
		},
		Timeouts: TimeoutConfig{
			Startup:             envDuration("STARTUP_TIMEOUT", DefaultStartupTimeout),
			SchemaLoad:          envDuration("SCHEMA_LOAD_TIMEOUT", DefaultSchemaLoadTimeout),
			LLMGeneration:       envDuration("LLM_TIMEOUT", DefaultLLMTimeout),
			ShutdownGracePeriod: envDuration("SHUTDOWN_GRACE_PERIOD", DefaultShutdownGracePeriod),
		},
		LLMSchema: LLMSchemaConfig{
			IncludeComments:  envBool("LLM_SCHEMA_INCLUDE_COMMENTS", false),
			IncludeRowCounts: envBool("LLM_SCHEMA_INCLUDE_ROW_COUNTS", false),
			// Secure default: exclude PostgreSQL system tables from LLM context
			ExcludeTables: envStringSlice("LLM_SCHEMA_EXCLUDE_TABLES", []string{"pg_*", "_*"}),
		},
		SchemaEndpoint: SchemaEndpointConfig{
			IncludeComments: envBool("SCHEMA_INCLUDE_COMMENTS", false),
		},
	}

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("config validation: %w", err)
	}

	return cfg, nil
}

// Validate checks that configuration values are sensible.
func (c *Config) Validate() error {
	var errs []error

	// Server validation
	if c.Server.Addr == "" {
		errs = append(errs, errors.New("server addr cannot be empty"))
	}
	if c.Server.ReadTimeout <= 0 {
		errs = append(errs, errors.New("server read timeout must be positive"))
	}
	if c.Server.WriteTimeout <= 0 {
		errs = append(errs, errors.New("server write timeout must be positive"))
	}

	// DB validation
	if c.DB.Driver == "" {
		errs = append(errs, errors.New("db driver cannot be empty"))
	}
	if c.DB.DSN == "" {
		errs = append(errs, errors.New("db dsn cannot be empty"))
	}
	if c.DB.MaxOpenConns <= 0 {
		errs = append(errs, errors.New("db max open conns must be positive"))
	}
	if c.DB.MaxIdleConns < 0 {
		errs = append(errs, errors.New("db max idle conns cannot be negative"))
	}
	if c.DB.MaxIdleConns > c.DB.MaxOpenConns {
		errs = append(errs, fmt.Errorf("db max idle conns (%d) cannot exceed max open conns (%d)",
			c.DB.MaxIdleConns, c.DB.MaxOpenConns))
	}

	// Query validation
	if c.Query.DefaultLimit <= 0 {
		errs = append(errs, errors.New("query default limit must be positive"))
	}
	if c.Query.MaxLimit <= 0 {
		errs = append(errs, errors.New("query max limit must be positive"))
	}
	if c.Query.MaxExportRows <= 0 {
		errs = append(errs, errors.New("query max export rows must be positive"))
	}
	if c.Query.DefaultLimit > c.Query.MaxLimit {
		errs = append(errs, fmt.Errorf("query default limit (%d) cannot exceed max limit (%d)",
			c.Query.DefaultLimit, c.Query.MaxLimit))
	}
	if c.Query.Timeout <= 0 {
		errs = append(errs, errors.New("query timeout must be positive"))
	}

	// Timeout validation
	if c.Timeouts.Startup <= 0 {
		errs = append(errs, errors.New("startup timeout must be positive"))
	}
	if c.Timeouts.SchemaLoad <= 0 {
		errs = append(errs, errors.New("schema load timeout must be positive"))
	}
	if c.Timeouts.LLMGeneration <= 0 {
		errs = append(errs, errors.New("llm generation timeout must be positive"))
	}
	if c.Timeouts.ShutdownGracePeriod <= 0 {
		errs = append(errs, errors.New("shutdown grace period must be positive"))
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

// ClampLimit returns a limit value clamped to the configured bounds.
func (c *Config) ClampLimit(limit int) int {
	if limit <= 0 {
		return c.Query.DefaultLimit
	}
	if limit > c.Query.MaxLimit {
		return c.Query.MaxLimit
	}
	return limit
}

// env returns the value of an environment variable, or the fallback if not set.
func env(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

// envInt returns an environment variable parsed as int, or the fallback if not set or invalid.
func envInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	i, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return i
}

// envDuration returns an environment variable parsed as time.Duration, or the fallback if not set or invalid.
func envDuration(key string, fallback time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fallback
	}
	return d
}

// envBool returns an environment variable parsed as bool, or the fallback if not set or invalid.
// Recognized true values: "true", "1", "yes", "on" (case-insensitive)
// All other values (including empty) return the fallback.
func envBool(key string, fallback bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	if v == "" {
		return fallback
	}
	switch v {
	case "true", "1", "yes", "on":
		return true
	case "false", "0", "no", "off":
		return false
	}
	return fallback
}

// envStringSlice returns an environment variable parsed as a comma-separated slice.
// Empty strings in the result are filtered out.
func envStringSlice(key string, fallback []string) []string {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	parts := strings.Split(v, ",")
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	if len(result) == 0 {
		return fallback
	}
	return result
}
