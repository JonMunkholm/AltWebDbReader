// Package handlers provides HTTP request handlers for WebDbReader.
//
// Handlers are organized by file and domain:
//   - index.go: UI endpoint (serves HTML page)
//   - query.go: SQL query execution with pagination
//   - export.go: CSV export with formula injection protection
//   - schema.go: Database schema introspection and refresh
//   - generate.go: LLM-assisted SQL generation
//   - health.go: Kubernetes probe endpoints
//
// All handlers accept dependencies via constructor injection on the Handler struct,
// making them easy to test and configure. The Handler is created once at application
// startup and then passed to the router.
//
// Request/Response Flow:
// 1. Router receives HTTP request and calls a handler method
// 2. Handler validates input (usually JSON request body)
// 3. Handler executes business logic (query database, call LLM, etc.)
// 4. Handler writes response using the response package envelope format
// 5. On error, handler calls SanitizeDBError to prevent information leakage
package handlers

import (
	"database/sql"
	"html/template"

	"github.com/JonMunkholm/WebDbReader/internal/config"
	"github.com/JonMunkholm/WebDbReader/internal/llm"
	"github.com/JonMunkholm/WebDbReader/internal/schema"
)

// Handler provides HTTP handlers for the WebDbReader application.
//
// Dependencies are injected via the constructor, making handlers testable
// and decoupled from the HTTP server. The handler is created once at startup
// and shared across all requests.
type Handler struct {
	db     *sql.DB              // Database connection pool
	tmpl   *template.Template   // HTML template for UI
	schema *schema.Cache        // Cached database schema for LLM context
	llm    llm.Provider         // LLM provider for SQL generation (may be nil)
	cfg    *config.Config       // Application configuration
}

// NewHandler creates a Handler with the required dependencies.
//
// All parameters are required. The handler is a composition root that pulls
// together all the services needed to handle HTTP requests.
func NewHandler(db *sql.DB, tmpl *template.Template, schemaCache *schema.Cache, llmProvider llm.Provider, cfg *config.Config) *Handler {
	return &Handler{
		db:     db,
		tmpl:   tmpl,
		schema: schemaCache,
		llm:    llmProvider,
		cfg:    cfg,
	}
}
