package config

import (
	"os"
	"testing"
	"time"
)

func TestLoad_Defaults(t *testing.T) {
	// Clear relevant env vars to ensure defaults are used
	envVars := []string{
		"ADDR", "DB_DRIVER", "DB_DSN",
		"DB_MAX_OPEN_CONNS", "DB_MAX_IDLE_CONNS",
		"DB_CONN_MAX_LIFETIME", "DB_CONN_MAX_IDLE_TIME",
		"QUERY_DEFAULT_LIMIT", "QUERY_MAX_LIMIT", "QUERY_TIMEOUT", "QUERY_EXAMPLE",
		"SERVER_READ_TIMEOUT", "SERVER_WRITE_TIMEOUT", "SERVER_IDLE_TIMEOUT",
		"SCHEMA_LOAD_TIMEOUT", "LLM_TIMEOUT", "SHUTDOWN_GRACE_PERIOD",
	}
	for _, key := range envVars {
		os.Unsetenv(key)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	// Server defaults
	if cfg.Server.Addr != DefaultAddr {
		t.Errorf("Server.Addr = %q, want %q", cfg.Server.Addr, DefaultAddr)
	}
	if cfg.Server.ReadTimeout != DefaultServerReadTimeout {
		t.Errorf("Server.ReadTimeout = %v, want %v", cfg.Server.ReadTimeout, DefaultServerReadTimeout)
	}
	if cfg.Server.WriteTimeout != DefaultServerWriteTimeout {
		t.Errorf("Server.WriteTimeout = %v, want %v", cfg.Server.WriteTimeout, DefaultServerWriteTimeout)
	}

	// DB defaults
	if cfg.DB.Driver != DefaultDBDriver {
		t.Errorf("DB.Driver = %q, want %q", cfg.DB.Driver, DefaultDBDriver)
	}
	if cfg.DB.DSN != DefaultDBDSN {
		t.Errorf("DB.DSN = %q, want %q", cfg.DB.DSN, DefaultDBDSN)
	}
	if cfg.DB.MaxOpenConns != DefaultDBMaxOpenConns {
		t.Errorf("DB.MaxOpenConns = %d, want %d", cfg.DB.MaxOpenConns, DefaultDBMaxOpenConns)
	}
	if cfg.DB.MaxIdleConns != DefaultDBMaxIdleConns {
		t.Errorf("DB.MaxIdleConns = %d, want %d", cfg.DB.MaxIdleConns, DefaultDBMaxIdleConns)
	}

	// Query defaults
	if cfg.Query.DefaultLimit != DefaultLimit {
		t.Errorf("Query.DefaultLimit = %d, want %d", cfg.Query.DefaultLimit, DefaultLimit)
	}
	if cfg.Query.MaxLimit != MaxLimit {
		t.Errorf("Query.MaxLimit = %d, want %d", cfg.Query.MaxLimit, MaxLimit)
	}
	if cfg.Query.Timeout != DefaultQueryTimeout {
		t.Errorf("Query.Timeout = %v, want %v", cfg.Query.Timeout, DefaultQueryTimeout)
	}
}

func TestLoad_EnvironmentOverrides(t *testing.T) {
	// Set up test environment
	t.Setenv("ADDR", ":9090")
	t.Setenv("DB_DRIVER", "mysql")
	t.Setenv("DB_DSN", "root:pass@tcp(localhost:3306)/test")
	t.Setenv("DB_MAX_OPEN_CONNS", "50")
	t.Setenv("DB_MAX_IDLE_CONNS", "10")
	t.Setenv("QUERY_DEFAULT_LIMIT", "100")
	t.Setenv("QUERY_MAX_LIMIT", "500")
	t.Setenv("QUERY_TIMEOUT", "5s")
	t.Setenv("SERVER_READ_TIMEOUT", "10s")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.Server.Addr != ":9090" {
		t.Errorf("Server.Addr = %q, want %q", cfg.Server.Addr, ":9090")
	}
	if cfg.DB.Driver != "mysql" {
		t.Errorf("DB.Driver = %q, want %q", cfg.DB.Driver, "mysql")
	}
	if cfg.DB.MaxOpenConns != 50 {
		t.Errorf("DB.MaxOpenConns = %d, want %d", cfg.DB.MaxOpenConns, 50)
	}
	if cfg.DB.MaxIdleConns != 10 {
		t.Errorf("DB.MaxIdleConns = %d, want %d", cfg.DB.MaxIdleConns, 10)
	}
	if cfg.Query.DefaultLimit != 100 {
		t.Errorf("Query.DefaultLimit = %d, want %d", cfg.Query.DefaultLimit, 100)
	}
	if cfg.Query.MaxLimit != 500 {
		t.Errorf("Query.MaxLimit = %d, want %d", cfg.Query.MaxLimit, 500)
	}
	if cfg.Query.Timeout != 5*time.Second {
		t.Errorf("Query.Timeout = %v, want %v", cfg.Query.Timeout, 5*time.Second)
	}
	if cfg.Server.ReadTimeout != 10*time.Second {
		t.Errorf("Server.ReadTimeout = %v, want %v", cfg.Server.ReadTimeout, 10*time.Second)
	}
}

func TestLoad_InvalidEnvironmentFallsBackToDefault(t *testing.T) {
	// Invalid values should fall back to defaults
	t.Setenv("DB_MAX_OPEN_CONNS", "not-a-number")
	t.Setenv("QUERY_TIMEOUT", "invalid-duration")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.DB.MaxOpenConns != DefaultDBMaxOpenConns {
		t.Errorf("DB.MaxOpenConns = %d, want default %d", cfg.DB.MaxOpenConns, DefaultDBMaxOpenConns)
	}
	if cfg.Query.Timeout != DefaultQueryTimeout {
		t.Errorf("Query.Timeout = %v, want default %v", cfg.Query.Timeout, DefaultQueryTimeout)
	}
}

func TestValidate_ValidConfig(t *testing.T) {
	cfg := &Config{
		Server: ServerConfig{
			Addr:         ":8080",
			ReadTimeout:  15 * time.Second,
			WriteTimeout: 30 * time.Second,
			IdleTimeout:  60 * time.Second,
		},
		DB: DBConfig{
			Driver:          "postgres",
			DSN:             "postgres://localhost/test",
			MaxOpenConns:    25,
			MaxIdleConns:    5,
			ConnMaxLifetime: 5 * time.Minute,
			ConnMaxIdleTime: 1 * time.Minute,
		},
		Query: QueryConfig{
			DefaultLimit:        200,
			MaxLimit:            1000,
			MaxExportRows:       100000,
			Timeout:             8 * time.Second,
			DefaultExampleQuery: "SELECT 1",
		},
		Timeouts: TimeoutConfig{
			Startup:             10 * time.Second,
			SchemaLoad:          30 * time.Second,
			LLMGeneration:       60 * time.Second,
			ShutdownGracePeriod: 10 * time.Second,
		},
	}

	if err := cfg.Validate(); err != nil {
		t.Errorf("Validate() error = %v, want nil", err)
	}
}

func TestValidate_EmptyAddr(t *testing.T) {
	cfg := validConfig()
	cfg.Server.Addr = ""

	err := cfg.Validate()
	if err == nil {
		t.Error("Validate() error = nil, want error for empty addr")
	}
}

func TestValidate_NegativeReadTimeout(t *testing.T) {
	cfg := validConfig()
	cfg.Server.ReadTimeout = -1 * time.Second

	err := cfg.Validate()
	if err == nil {
		t.Error("Validate() error = nil, want error for negative read timeout")
	}
}

func TestValidate_EmptyDBDriver(t *testing.T) {
	cfg := validConfig()
	cfg.DB.Driver = ""

	err := cfg.Validate()
	if err == nil {
		t.Error("Validate() error = nil, want error for empty db driver")
	}
}

func TestValidate_EmptyDBDSN(t *testing.T) {
	cfg := validConfig()
	cfg.DB.DSN = ""

	err := cfg.Validate()
	if err == nil {
		t.Error("Validate() error = nil, want error for empty db dsn")
	}
}

func TestValidate_MaxIdleExceedsMaxOpen(t *testing.T) {
	cfg := validConfig()
	cfg.DB.MaxOpenConns = 10
	cfg.DB.MaxIdleConns = 20

	err := cfg.Validate()
	if err == nil {
		t.Error("Validate() error = nil, want error when max idle > max open")
	}
}

func TestValidate_DefaultLimitExceedsMaxLimit(t *testing.T) {
	cfg := validConfig()
	cfg.Query.DefaultLimit = 2000
	cfg.Query.MaxLimit = 1000

	err := cfg.Validate()
	if err == nil {
		t.Error("Validate() error = nil, want error when default limit > max limit")
	}
}

func TestValidate_ZeroQueryTimeout(t *testing.T) {
	cfg := validConfig()
	cfg.Query.Timeout = 0

	err := cfg.Validate()
	if err == nil {
		t.Error("Validate() error = nil, want error for zero query timeout")
	}
}

func TestValidate_MultipleErrors(t *testing.T) {
	cfg := validConfig()
	cfg.Server.Addr = ""
	cfg.DB.Driver = ""
	cfg.Query.DefaultLimit = 2000

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() error = nil, want multiple errors")
	}

	// errors.Join combines errors; check that multiple issues are reported
	errStr := err.Error()
	if len(errStr) < 50 {
		t.Errorf("expected multiple errors in message, got: %s", errStr)
	}
}

func TestClampLimit(t *testing.T) {
	cfg := validConfig()
	cfg.Query.DefaultLimit = 200
	cfg.Query.MaxLimit = 1000

	tests := []struct {
		name  string
		input int
		want  int
	}{
		{"zero uses default", 0, 200},
		{"negative uses default", -5, 200},
		{"within range unchanged", 500, 500},
		{"at default unchanged", 200, 200},
		{"at max unchanged", 1000, 1000},
		{"exceeds max clamped", 2000, 1000},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := cfg.ClampLimit(tt.input)
			if got != tt.want {
				t.Errorf("ClampLimit(%d) = %d, want %d", tt.input, got, tt.want)
			}
		})
	}
}

func TestEnv(t *testing.T) {
	t.Setenv("TEST_VAR", "value")

	if got := env("TEST_VAR", "fallback"); got != "value" {
		t.Errorf("env() = %q, want %q", got, "value")
	}
	if got := env("NONEXISTENT_VAR", "fallback"); got != "fallback" {
		t.Errorf("env() = %q, want %q", got, "fallback")
	}
}

func TestEnv_TrimWhitespace(t *testing.T) {
	t.Setenv("TEST_VAR_SPACES", "  value  ")

	if got := env("TEST_VAR_SPACES", "fallback"); got != "value" {
		t.Errorf("env() = %q, want %q (trimmed)", got, "value")
	}
}

func TestEnv_EmptyStringUsesFallback(t *testing.T) {
	t.Setenv("TEST_EMPTY", "")

	if got := env("TEST_EMPTY", "fallback"); got != "fallback" {
		t.Errorf("env() = %q, want %q for empty string", got, "fallback")
	}
}

func TestEnvInt(t *testing.T) {
	t.Setenv("TEST_INT", "42")

	if got := envInt("TEST_INT", 10); got != 42 {
		t.Errorf("envInt() = %d, want %d", got, 42)
	}
	if got := envInt("NONEXISTENT_INT", 10); got != 10 {
		t.Errorf("envInt() = %d, want fallback %d", got, 10)
	}
}

func TestEnvInt_InvalidFallsBack(t *testing.T) {
	t.Setenv("TEST_INVALID_INT", "not-a-number")

	if got := envInt("TEST_INVALID_INT", 99); got != 99 {
		t.Errorf("envInt() = %d, want fallback %d for invalid input", got, 99)
	}
}

func TestEnvDuration(t *testing.T) {
	t.Setenv("TEST_DURATION", "5m")

	if got := envDuration("TEST_DURATION", time.Second); got != 5*time.Minute {
		t.Errorf("envDuration() = %v, want %v", got, 5*time.Minute)
	}
	if got := envDuration("NONEXISTENT_DURATION", time.Second); got != time.Second {
		t.Errorf("envDuration() = %v, want fallback %v", got, time.Second)
	}
}

func TestEnvDuration_InvalidFallsBack(t *testing.T) {
	t.Setenv("TEST_INVALID_DURATION", "not-a-duration")

	if got := envDuration("TEST_INVALID_DURATION", 30*time.Second); got != 30*time.Second {
		t.Errorf("envDuration() = %v, want fallback %v for invalid input", got, 30*time.Second)
	}
}

// =============================================================================
// envBool Tests
// =============================================================================

func TestEnvBool(t *testing.T) {
	tests := []struct {
		name     string
		envValue string
		fallback bool
		want     bool
	}{
		{"true", "true", false, true},
		{"TRUE", "TRUE", false, true},
		{"True", "True", false, true},
		{"1", "1", false, true},
		{"yes", "yes", false, true},
		{"YES", "YES", false, true},
		{"on", "on", false, true},
		{"ON", "ON", false, true},
		{"false", "false", true, false},
		{"FALSE", "FALSE", true, false},
		{"0", "0", true, false},
		{"no", "no", true, false},
		{"off", "off", true, false},
		{"invalid uses fallback true", "invalid", true, true},
		{"invalid uses fallback false", "invalid", false, false},
		{"empty uses fallback true", "", true, true},
		{"empty uses fallback false", "", false, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key := "TEST_BOOL_" + tt.name
			if tt.envValue != "" {
				t.Setenv(key, tt.envValue)
			} else {
				os.Unsetenv(key)
			}
			if got := envBool(key, tt.fallback); got != tt.want {
				t.Errorf("envBool(%q, %v) = %v, want %v", tt.envValue, tt.fallback, got, tt.want)
			}
		})
	}
}

func TestEnvBool_TrimWhitespace(t *testing.T) {
	t.Setenv("TEST_BOOL_SPACES", "  true  ")

	if got := envBool("TEST_BOOL_SPACES", false); got != true {
		t.Errorf("envBool should trim whitespace, got %v, want true", got)
	}
}

// =============================================================================
// envStringSlice Tests
// =============================================================================

func TestEnvStringSlice(t *testing.T) {
	tests := []struct {
		name     string
		envValue string
		fallback []string
		want     []string
	}{
		{"single value", "pg_*", nil, []string{"pg_*"}},
		{"multiple values", "pg_*,_*,tmp_*", nil, []string{"pg_*", "_*", "tmp_*"}},
		{"with spaces", "pg_* , _* , tmp_*", nil, []string{"pg_*", "_*", "tmp_*"}},
		{"empty string uses fallback", "", []string{"default"}, []string{"default"}},
		{"only commas uses fallback", ",,", []string{"default"}, []string{"default"}},
		{"mixed empty values", "pg_*,,_*", nil, []string{"pg_*", "_*"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key := "TEST_SLICE_" + tt.name
			if tt.envValue != "" {
				t.Setenv(key, tt.envValue)
			} else {
				os.Unsetenv(key)
			}
			got := envStringSlice(key, tt.fallback)
			if len(got) != len(tt.want) {
				t.Errorf("envStringSlice() length = %d, want %d", len(got), len(tt.want))
				return
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("envStringSlice()[%d] = %q, want %q", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestEnvStringSlice_NilFallback(t *testing.T) {
	os.Unsetenv("TEST_NIL_SLICE")
	got := envStringSlice("TEST_NIL_SLICE", nil)
	if got != nil {
		t.Errorf("envStringSlice() = %v, want nil", got)
	}
}

// =============================================================================
// LLMSchemaConfig Tests
// =============================================================================

func TestLoad_LLMSchemaDefaults(t *testing.T) {
	// Clear LLM schema env vars
	os.Unsetenv("LLM_SCHEMA_INCLUDE_COMMENTS")
	os.Unsetenv("LLM_SCHEMA_INCLUDE_ROW_COUNTS")
	os.Unsetenv("LLM_SCHEMA_EXCLUDE_TABLES")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	// Secure defaults: comments and row counts disabled, system tables excluded
	if cfg.LLMSchema.IncludeComments != false {
		t.Errorf("LLMSchema.IncludeComments = %v, want false (secure default)", cfg.LLMSchema.IncludeComments)
	}
	if cfg.LLMSchema.IncludeRowCounts != false {
		t.Errorf("LLMSchema.IncludeRowCounts = %v, want false (secure default)", cfg.LLMSchema.IncludeRowCounts)
	}
	// Secure default: exclude PostgreSQL system tables from LLM context
	expectedExcludes := []string{"pg_*", "_*"}
	if len(cfg.LLMSchema.ExcludeTables) != len(expectedExcludes) {
		t.Errorf("LLMSchema.ExcludeTables = %v, want %v (secure default)", cfg.LLMSchema.ExcludeTables, expectedExcludes)
	} else {
		for i, pattern := range expectedExcludes {
			if cfg.LLMSchema.ExcludeTables[i] != pattern {
				t.Errorf("LLMSchema.ExcludeTables[%d] = %q, want %q", i, cfg.LLMSchema.ExcludeTables[i], pattern)
			}
		}
	}
}

func TestLoad_LLMSchemaEnvironmentOverrides(t *testing.T) {
	t.Setenv("LLM_SCHEMA_INCLUDE_COMMENTS", "true")
	t.Setenv("LLM_SCHEMA_INCLUDE_ROW_COUNTS", "true")
	t.Setenv("LLM_SCHEMA_EXCLUDE_TABLES", "pg_*,_*,tmp_*")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.LLMSchema.IncludeComments != true {
		t.Errorf("LLMSchema.IncludeComments = %v, want true", cfg.LLMSchema.IncludeComments)
	}
	if cfg.LLMSchema.IncludeRowCounts != true {
		t.Errorf("LLMSchema.IncludeRowCounts = %v, want true", cfg.LLMSchema.IncludeRowCounts)
	}
	if len(cfg.LLMSchema.ExcludeTables) != 3 {
		t.Errorf("LLMSchema.ExcludeTables length = %d, want 3", len(cfg.LLMSchema.ExcludeTables))
	}
	expected := []string{"pg_*", "_*", "tmp_*"}
	for i, want := range expected {
		if cfg.LLMSchema.ExcludeTables[i] != want {
			t.Errorf("LLMSchema.ExcludeTables[%d] = %q, want %q", i, cfg.LLMSchema.ExcludeTables[i], want)
		}
	}
}

// =============================================================================
// SchemaEndpointConfig Tests
// =============================================================================

func TestLoad_SchemaEndpointDefaults(t *testing.T) {
	// Clear relevant env var
	os.Unsetenv("SCHEMA_INCLUDE_COMMENTS")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	// Secure default: comments disabled
	if cfg.SchemaEndpoint.IncludeComments != false {
		t.Errorf("SchemaEndpoint.IncludeComments = %v, want false (secure default)", cfg.SchemaEndpoint.IncludeComments)
	}
}

func TestLoad_SchemaEndpointEnvironmentOverride(t *testing.T) {
	t.Setenv("SCHEMA_INCLUDE_COMMENTS", "true")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.SchemaEndpoint.IncludeComments != true {
		t.Errorf("SchemaEndpoint.IncludeComments = %v, want true", cfg.SchemaEndpoint.IncludeComments)
	}
}

// validConfig returns a valid configuration for testing modifications.
func validConfig() *Config {
	return &Config{
		Server: ServerConfig{
			Addr:         ":8080",
			ReadTimeout:  15 * time.Second,
			WriteTimeout: 30 * time.Second,
			IdleTimeout:  60 * time.Second,
		},
		DB: DBConfig{
			Driver:          "postgres",
			DSN:             "postgres://localhost/test",
			MaxOpenConns:    25,
			MaxIdleConns:    5,
			ConnMaxLifetime: 5 * time.Minute,
			ConnMaxIdleTime: 1 * time.Minute,
		},
		Query: QueryConfig{
			DefaultLimit:        200,
			MaxLimit:            1000,
			MaxExportRows:       100000,
			Timeout:             8 * time.Second,
			DefaultExampleQuery: "SELECT 1",
		},
		Timeouts: TimeoutConfig{
			Startup:             10 * time.Second,
			SchemaLoad:          30 * time.Second,
			LLMGeneration:       60 * time.Second,
			ShutdownGracePeriod: 10 * time.Second,
		},
	}
}
