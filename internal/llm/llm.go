// Package llm provides LLM provider integrations for natural language to SQL conversion.
//
// The package supports multiple LLM providers (OpenAI, Anthropic) with a common
// interface. It handles prompt construction, API communication, and response parsing.
//
// SQL Generation Flow:
// 1. User provides natural language prompt via /api/v1/generate-sql endpoint
// 2. Database schema is loaded from the schema cache
// 3. Prompt + schema are sent to the LLM provider via GenerateSQL
// 4. Provider returns GenerateResponse with generated SQL or "MISSING" (needs clarification)
// 5. Response is validated and returned to user
//
// Providers:
// - OpenAI (gpt-4o, gpt-4, gpt-3.5-turbo via https://api.openai.com)
// - Anthropic (claude-3 models via https://api.anthropic.com)
// - Both support custom BaseURL for proxies/OpenRouter
//
// Configuration:
// Set environment variables to enable LLM:
//   - LLM_API_KEY: API key (required)
//   - LLM_PROVIDER: "openai" or "anthropic" (default: openai)
//   - LLM_MODEL: Model name (default: gpt-4o for OpenAI, claude-sonnet-4-20250514 for Anthropic)
//   - LLM_BASE_URL: Custom API endpoint (optional, for proxies)
//
// If LLM_API_KEY is not set, the LLM feature is disabled and GenerateSQL endpoint returns 501 Not Implemented.
//
// Usage:
//
//	provider, err := llm.NewProviderFromEnv()
//	if err != nil {
//	    log.Fatal(err)
//	}
//
//	resp, err := provider.GenerateSQL(ctx, llm.GenerateRequest{
//	    Prompt: "Show me all users over 18",
//	    Schema: schemaCache.ToText(),
//	})
//	if err != nil {
//	    log.Fatal(err)
//	}
//
//	if resp.IsMissing() {
//	    fmt.Println("Need clarification:", resp.Missing)
//	} else if resp.Error != "" {
//	    fmt.Println("LLM error:", resp.Error)
//	} else {
//	    fmt.Println("Generated SQL:", resp.SQL)
//	}
package llm

import (
	"context"
	"fmt"
	"os"
	"strings"
)

// Provider defines the interface for LLM integrations.
// Implementations handle API communication with specific LLM providers.
type Provider interface {
	// GenerateSQL converts a natural language prompt to SQL using the given schema context.
	// The context is used for timeouts and cancellation.
	// Returns a GenerateResponse with either SQL, Missing info, or an Error.
	GenerateSQL(ctx context.Context, req GenerateRequest) (GenerateResponse, error)

	// Name returns the provider name for logging/debugging (e.g., "openai", "anthropic").
	Name() string
}

// GenerateRequest contains the input for SQL generation.
type GenerateRequest struct {
	// Prompt is the natural language request from the user.
	// Example: "Show me all users created in the last 30 days"
	Prompt string

	// Schema is the serialized database schema, typically from schema.Cache.ToText().
	// The provider uses this to understand table/column names and types.
	Schema string

	// MaxTokens limits the response length. 0 means use provider default (usually 4096).
	MaxTokens int
}

// GenerateResponse contains the result of SQL generation.
// Exactly one of SQL, Missing, or Error will be populated.
type GenerateResponse struct {
	// SQL is the generated SQL query. Empty if generation failed or need clarification.
	SQL string

	// Missing is set when the LLM needs clarification (e.g., "Which user field: first_name or last_name?").
	// Indicates the user should provide more information and try again.
	// Empty if SQL was successfully generated.
	Missing string

	// Error is set when generation failed due to API error or system issue.
	// Examples: API rate limited, invalid API key, context length exceeded.
	// Empty if SQL was generated or clarification needed.
	Error string

	// Tokens is the number of tokens consumed (for cost tracking and monitoring).
	// May be 0 if provider doesn't support token counting.
	Tokens int
}

// IsMissing returns true if the response indicates the LLM needs clarification.
// This means SQL is empty and Missing is set.
func (r GenerateResponse) IsMissing() bool {
	return r.Missing != "" && r.SQL == ""
}

// Config holds LLM provider configuration.
type Config struct {
	// Provider is the LLM provider to use: "openai" or "anthropic".
	// Defaults to "openai" if empty.
	Provider string

	// APIKey is the API key for the provider (required).
	// For OpenAI: https://platform.openai.com/api-keys
	// For Anthropic: https://console.anthropic.com/
	APIKey string

	// Model is the specific model to use.
	// OpenAI examples: "gpt-4o", "gpt-4", "gpt-3.5-turbo"
	// Anthropic examples: "claude-3-opus-20240229", "claude-3-sonnet-4-20250514"
	// Defaults to provider's recommended model if empty.
	Model string

	// BaseURL is the base API endpoint (for OpenRouter, proxies, or self-hosted).
	// Examples:
	//   - "https://openrouter.ai/api/v1" (OpenRouter proxy)
	//   - "https://localhost:8000/v1" (local LLM server)
	// Empty means use provider's official endpoint.
	BaseURL string
}

// ConfigFromEnv reads LLM configuration from environment variables.
// Environment variables:
//   - LLM_PROVIDER: "openai" or "anthropic" (default: openai)
//   - LLM_API_KEY: API key for the provider (required to enable LLM)
//   - LLM_MODEL: Model name (default varies by provider)
//   - LLM_BASE_URL: Custom API endpoint for proxies/self-hosted (optional)
func ConfigFromEnv() Config {
	return Config{
		Provider: strings.ToLower(strings.TrimSpace(os.Getenv("LLM_PROVIDER"))),
		APIKey:   os.Getenv("LLM_API_KEY"),
		Model:    os.Getenv("LLM_MODEL"),
		BaseURL:  os.Getenv("LLM_BASE_URL"),
	}
}

// NewProvider creates an LLM provider based on configuration.
// Returns an error if the provider is unknown or required configuration is missing.
//
// Supported providers: "openai", "anthropic"
// If provider is empty, defaults to "openai".
//
// Returns an error if:
//   - LLM_API_KEY is empty (required for all providers)
//   - Provider is unknown
//
// Default models (if not specified):
//   - OpenAI: gpt-4o
//   - Anthropic: claude-sonnet-4-20250514
//
// Default API endpoints (if BaseURL not specified):
//   - OpenAI: https://api.openai.com/v1
//   - Anthropic: https://api.anthropic.com/v1
func NewProvider(cfg Config) (Provider, error) {
	if cfg.Provider == "" {
		cfg.Provider = "openai"
	}

	if cfg.APIKey == "" {
		return nil, fmt.Errorf("LLM_API_KEY is required")
	}

	switch cfg.Provider {
	case "openai":
		if cfg.Model == "" {
			cfg.Model = "gpt-4o"
		}
		if cfg.BaseURL == "" {
			cfg.BaseURL = "https://api.openai.com/v1"
		}
		return NewOpenAIProvider(cfg.APIKey, cfg.Model, cfg.BaseURL), nil

	case "anthropic":
		if cfg.Model == "" {
			cfg.Model = "claude-sonnet-4-20250514"
		}
		if cfg.BaseURL == "" {
			cfg.BaseURL = "https://api.anthropic.com/v1"
		}
		return NewAnthropicProvider(cfg.APIKey, cfg.Model, cfg.BaseURL), nil

	default:
		return nil, fmt.Errorf("unknown LLM provider: %q (supported: openai, anthropic)", cfg.Provider)
	}
}

// NewProviderFromEnv creates an LLM provider from environment variables.
// Convenience function that reads configuration via ConfigFromEnv and calls NewProvider.
// Returns an error if LLM_API_KEY is not set or provider is unknown.
func NewProviderFromEnv() (Provider, error) {
	return NewProvider(ConfigFromEnv())
}

// ParseResponse extracts SQL or "MISSING" from raw LLM output.
//
// The LLM may return responses in several formats:
// 1. "MISSING: need clarification" - parsed as Missing response
// 2. "```sql SELECT ... ```" - code fence format, extracts SQL
// 3. "SELECT ..." - bare SQL
// 4. Any other text - treated as SQL
//
// Case-insensitive for MISSING prefix. Code fences are optional and may include
// "sql" marker. Whitespace is trimmed from all results.
func ParseResponse(raw string) GenerateResponse {
	trimmed := strings.TrimSpace(raw)

	// Check for MISSING prefix (case-insensitive)
	upper := strings.ToUpper(trimmed)
	if strings.HasPrefix(upper, "MISSING:") {
		missing := strings.TrimSpace(trimmed[8:])
		return GenerateResponse{Missing: missing}
	}

	// Clean up common LLM formatting quirks
	sql := trimmed
	sql = strings.TrimPrefix(sql, "```sql")
	sql = strings.TrimPrefix(sql, "```SQL")
	sql = strings.TrimPrefix(sql, "```")
	sql = strings.TrimSuffix(sql, "```")
	sql = strings.TrimSpace(sql)

	return GenerateResponse{SQL: sql}
}
