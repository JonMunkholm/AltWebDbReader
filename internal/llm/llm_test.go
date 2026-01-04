package llm

import (
	"strings"
	"testing"
)

// =============================================================================
// Response Parsing Tests
// =============================================================================

func TestParseResponse_ValidSQL(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		expectedSQL string
	}{
		{
			name:        "simple select",
			input:       "SELECT * FROM users",
			expectedSQL: "SELECT * FROM users",
		},
		{
			name:        "select with whitespace",
			input:       "  SELECT id FROM users  ",
			expectedSQL: "SELECT id FROM users",
		},
		{
			name:        "multiline query",
			input:       "SELECT id,\n       name\nFROM users",
			expectedSQL: "SELECT id,\n       name\nFROM users",
		},
		{
			name:        "query with markdown code block lowercase",
			input:       "```sql\nSELECT * FROM users\n```",
			expectedSQL: "SELECT * FROM users",
		},
		{
			name:        "query with markdown code block uppercase",
			input:       "```SQL\nSELECT * FROM users\n```",
			expectedSQL: "SELECT * FROM users",
		},
		{
			name:        "query with generic code block",
			input:       "```\nSELECT * FROM users\n```",
			expectedSQL: "SELECT * FROM users",
		},
		{
			name:        "CTE query",
			input:       "WITH active_users AS (SELECT * FROM users WHERE active) SELECT * FROM active_users",
			expectedSQL: "WITH active_users AS (SELECT * FROM users WHERE active) SELECT * FROM active_users",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ParseResponse(tt.input)

			if result.SQL != tt.expectedSQL {
				t.Errorf("ParseResponse(%q).SQL = %q, want %q", tt.input, result.SQL, tt.expectedSQL)
			}
			if result.Missing != "" {
				t.Errorf("ParseResponse(%q).Missing should be empty, got %q", tt.input, result.Missing)
			}
		})
	}
}

func TestParseResponse_MissingInfo(t *testing.T) {
	tests := []struct {
		name            string
		input           string
		expectedMissing string
	}{
		{
			name:            "uppercase MISSING",
			input:           "MISSING: The database has no weather data",
			expectedMissing: "The database has no weather data",
		},
		{
			name:            "lowercase missing",
			input:           "missing: Need a users table",
			expectedMissing: "Need a users table",
		},
		{
			name:            "mixed case Missing",
			input:           "Missing: Unable to determine",
			expectedMissing: "Unable to determine",
		},
		{
			name:            "missing with whitespace",
			input:           "MISSING:   The schema lacks this data  ",
			expectedMissing: "The schema lacks this data",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ParseResponse(tt.input)

			if result.Missing != tt.expectedMissing {
				t.Errorf("ParseResponse(%q).Missing = %q, want %q", tt.input, result.Missing, tt.expectedMissing)
			}
			if result.SQL != "" {
				t.Errorf("ParseResponse(%q).SQL should be empty for MISSING response, got %q", tt.input, result.SQL)
			}
		})
	}
}

func TestParseResponse_EdgeCases(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		check  func(GenerateResponse) bool
		errMsg string
	}{
		{
			name:  "empty string",
			input: "",
			check: func(r GenerateResponse) bool {
				return r.SQL == "" && r.Missing == ""
			},
			errMsg: "empty input should result in empty SQL and Missing",
		},
		{
			name:  "whitespace only",
			input: "   \n\t  ",
			check: func(r GenerateResponse) bool {
				return r.SQL == "" && r.Missing == ""
			},
			errMsg: "whitespace-only input should result in empty fields",
		},
		{
			name:  "MISSING without colon",
			input: "MISSING the required data",
			check: func(r GenerateResponse) bool {
				// Without colon, treated as SQL
				return r.SQL == "MISSING the required data" && r.Missing == ""
			},
			errMsg: "MISSING without colon should be treated as SQL",
		},
		{
			name:  "SQL containing MISSING word",
			input: "SELECT * FROM missing_records",
			check: func(r GenerateResponse) bool {
				return r.SQL == "SELECT * FROM missing_records" && r.Missing == ""
			},
			errMsg: "SQL with 'missing' in content should parse as SQL",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ParseResponse(tt.input)
			if !tt.check(result) {
				t.Errorf("%s: got SQL=%q, Missing=%q", tt.errMsg, result.SQL, result.Missing)
			}
		})
	}
}

// =============================================================================
// GenerateResponse Tests
// =============================================================================

func TestGenerateResponse_IsMissing(t *testing.T) {
	tests := []struct {
		name     string
		response GenerateResponse
		expected bool
	}{
		{
			name:     "has SQL only",
			response: GenerateResponse{SQL: "SELECT 1", Missing: ""},
			expected: false,
		},
		{
			name:     "has Missing only",
			response: GenerateResponse{SQL: "", Missing: "No weather data"},
			expected: true,
		},
		{
			name:     "both empty",
			response: GenerateResponse{SQL: "", Missing: ""},
			expected: false,
		},
		{
			name:     "both set (should not happen)",
			response: GenerateResponse{SQL: "SELECT 1", Missing: "Something"},
			expected: false, // SQL takes precedence
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := tt.response.IsMissing()
			if result != tt.expected {
				t.Errorf("IsMissing() = %v, want %v", result, tt.expected)
			}
		})
	}
}

// =============================================================================
// Config Tests
// =============================================================================

func TestConfigFromEnv(t *testing.T) {
	// Test with environment variables set
	t.Run("reads all env vars", func(t *testing.T) {
		t.Setenv("LLM_PROVIDER", "anthropic")
		t.Setenv("LLM_API_KEY", "test-key")
		t.Setenv("LLM_MODEL", "claude-3-opus")
		t.Setenv("LLM_BASE_URL", "https://custom.api.com")

		cfg := ConfigFromEnv()

		if cfg.Provider != "anthropic" {
			t.Errorf("Provider = %q, want %q", cfg.Provider, "anthropic")
		}
		if cfg.APIKey != "test-key" {
			t.Errorf("APIKey = %q, want %q", cfg.APIKey, "test-key")
		}
		if cfg.Model != "claude-3-opus" {
			t.Errorf("Model = %q, want %q", cfg.Model, "claude-3-opus")
		}
		if cfg.BaseURL != "https://custom.api.com" {
			t.Errorf("BaseURL = %q, want %q", cfg.BaseURL, "https://custom.api.com")
		}
	})

	t.Run("handles uppercase provider", func(t *testing.T) {
		t.Setenv("LLM_PROVIDER", "  OPENAI  ")
		t.Setenv("LLM_API_KEY", "key")

		cfg := ConfigFromEnv()

		// Should be lowercase and trimmed
		if cfg.Provider != "openai" {
			t.Errorf("Provider = %q, want %q", cfg.Provider, "openai")
		}
	})
}

// =============================================================================
// Provider Creation Tests
// =============================================================================

func TestNewProvider_RequiresAPIKey(t *testing.T) {
	cfg := Config{
		Provider: "openai",
		APIKey:   "",
	}

	_, err := NewProvider(cfg)
	if err == nil {
		t.Error("NewProvider should fail without API key")
	}
	if !strings.Contains(err.Error(), "API_KEY") {
		t.Errorf("error should mention API_KEY, got: %v", err)
	}
}

func TestNewProvider_UnknownProvider(t *testing.T) {
	cfg := Config{
		Provider: "unknown-provider",
		APIKey:   "some-key",
	}

	_, err := NewProvider(cfg)
	if err == nil {
		t.Error("NewProvider should fail for unknown provider")
	}
	if !strings.Contains(err.Error(), "unknown") {
		t.Errorf("error should mention 'unknown', got: %v", err)
	}
}

func TestNewProvider_DefaultsToOpenAI(t *testing.T) {
	cfg := Config{
		Provider: "", // Empty provider
		APIKey:   "test-key",
	}

	provider, err := NewProvider(cfg)
	if err != nil {
		t.Fatalf("NewProvider failed: %v", err)
	}

	if provider.Name() != "openai" {
		t.Errorf("default provider Name() = %q, want %q", provider.Name(), "openai")
	}
}

func TestNewProvider_OpenAI(t *testing.T) {
	cfg := Config{
		Provider: "openai",
		APIKey:   "test-key",
	}

	provider, err := NewProvider(cfg)
	if err != nil {
		t.Fatalf("NewProvider failed: %v", err)
	}

	if provider.Name() != "openai" {
		t.Errorf("provider Name() = %q, want %q", provider.Name(), "openai")
	}
}

func TestNewProvider_Anthropic(t *testing.T) {
	cfg := Config{
		Provider: "anthropic",
		APIKey:   "test-key",
	}

	provider, err := NewProvider(cfg)
	if err != nil {
		t.Fatalf("NewProvider failed: %v", err)
	}

	if provider.Name() != "anthropic" {
		t.Errorf("provider Name() = %q, want %q", provider.Name(), "anthropic")
	}
}

func TestNewProvider_CustomModel(t *testing.T) {
	cfg := Config{
		Provider: "openai",
		APIKey:   "test-key",
		Model:    "gpt-4-turbo",
	}

	provider, err := NewProvider(cfg)
	if err != nil {
		t.Fatalf("NewProvider failed: %v", err)
	}

	// Provider should be created successfully
	if provider == nil {
		t.Error("provider should not be nil")
	}
}

func TestNewProvider_CustomBaseURL(t *testing.T) {
	cfg := Config{
		Provider: "openai",
		APIKey:   "test-key",
		BaseURL:  "https://openrouter.ai/api/v1",
	}

	provider, err := NewProvider(cfg)
	if err != nil {
		t.Fatalf("NewProvider failed: %v", err)
	}

	if provider == nil {
		t.Error("provider should not be nil")
	}
}

// =============================================================================
// System Prompt Tests
// =============================================================================

func TestBuildSystemPrompt_ContainsSchema(t *testing.T) {
	schema := `TABLE: users
  - id: integer, PK, NOT NULL
  - email: varchar(255), NOT NULL`

	result := BuildSystemPrompt(schema)

	if !strings.Contains(result, schema) {
		t.Error("system prompt should contain the schema")
	}
}

func TestBuildSystemPrompt_ContainsRules(t *testing.T) {
	result := BuildSystemPrompt("(no tables)")

	rules := []string{
		"RULES",
		"SELECT",
		"INSERT",
		"UPDATE",
		"DELETE",
		"DROP",
	}

	for _, rule := range rules {
		if !strings.Contains(result, rule) {
			t.Errorf("system prompt should contain rule about %q", rule)
		}
	}

	// Should prohibit these operations
	if !strings.Contains(result, "never INSERT") {
		t.Error("prompt should prohibit INSERT")
	}
}

func TestBuildSystemPrompt_ContainsMissingFormat(t *testing.T) {
	result := BuildSystemPrompt("(no tables)")

	if !strings.Contains(result, "MISSING:") {
		t.Error("system prompt should explain MISSING format")
	}
}

func TestBuildSystemPrompt_ContainsExamples(t *testing.T) {
	result := BuildSystemPrompt("(no tables)")

	if !strings.Contains(result, "EXAMPLES") {
		t.Error("system prompt should contain examples")
	}
}

// =============================================================================
// Security-Related Tests
// =============================================================================

// TestParseResponse_SQLInjectionPatterns verifies that ParseResponse
// correctly passes through potentially dangerous SQL for upstream validation.
func TestParseResponse_SQLInjectionPatterns(t *testing.T) {
	// ParseResponse does NOT validate SQL - it only parses the response format.
	// SQL validation is the responsibility of validateSelectQuery in main.go.
	// These tests document that ParseResponse passes through any SQL.

	dangerousQueries := []string{
		"DELETE FROM users",
		"DROP TABLE users",
		"UPDATE users SET password = 'hacked'",
		"; DROP TABLE users; --",
		"WITH d AS (DELETE FROM users RETURNING *) SELECT * FROM d",
	}

	for _, query := range dangerousQueries {
		t.Run("passes through: "+query[:min(30, len(query))], func(t *testing.T) {
			result := ParseResponse(query)

			// ParseResponse should pass through the SQL unchanged
			// The security check happens in validateSelectQuery
			if result.SQL != query {
				t.Errorf("ParseResponse should pass through SQL unchanged")
			}
		})
	}
}

// TestBuildSystemPrompt_ProhibitsModifications verifies the prompt
// instructs the LLM to only generate read-only queries.
func TestBuildSystemPrompt_ProhibitsModifications(t *testing.T) {
	result := BuildSystemPrompt("(no tables)")

	prohibitedOperations := []string{
		"INSERT",
		"UPDATE",
		"DELETE",
		"DROP",
	}

	for _, op := range prohibitedOperations {
		if !strings.Contains(result, op) {
			t.Errorf("system prompt should mention %s (to prohibit it)", op)
		}
	}

	// Must use "never" to indicate prohibition
	if !strings.Contains(result, "never") {
		t.Error("prompt should use 'never' to prohibit operations")
	}
}

// =============================================================================
// GenerateRequest Tests
// =============================================================================

func TestGenerateRequest(t *testing.T) {
	req := GenerateRequest{
		Prompt:    "show all users",
		Schema:    "TABLE: users (id, name, email)",
		MaxTokens: 500,
	}

	if req.Prompt != "show all users" {
		t.Error("Prompt not set correctly")
	}
	if req.Schema != "TABLE: users (id, name, email)" {
		t.Error("Schema not set correctly")
	}
	if req.MaxTokens != 500 {
		t.Error("MaxTokens not set correctly")
	}
}

// =============================================================================
// Edge Case Helpers
// =============================================================================

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
