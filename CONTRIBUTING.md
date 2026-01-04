# Contributing to WebDbReader

Thank you for your interest in contributing to WebDbReader! We're excited to have you.

## Code of Conduct

WebDbReader is committed to fostering an inclusive and respectful community. We ask that all contributors:
- Be respectful and constructive in discussions
- Focus on the code and ideas, not the person
- Help each other grow and learn
- Report violations to the project maintainer

## Getting Started

### Prerequisites

- **Go 1.23+** (check with `go version`)
- **PostgreSQL 12+** (for integration tests and development)
- **Git** (obviously)

### Setting Up Your Development Environment

```bash
# Clone the repository
git clone https://github.com/JonMunkholm/WebDbReader.git
cd WebDbReader

# Download dependencies
go mod download

# Copy the example environment file
cp .env.example .env

# Edit .env with your PostgreSQL connection details
# At minimum, set DB_DSN to your test database
# For testing LLM features, add LLM_API_KEY
```

### Verifying Your Setup

```bash
# Run tests to ensure everything works
go test -race ./...

# Run the application (optional)
go run .
# Visit http://localhost:8080
```

## How to Contribute

### Reporting Bugs

Found a bug? Create an issue with:

1. **Clear title** — What broke?
2. **Steps to reproduce** — Exactly what you did
3. **Expected behavior** — What should have happened
4. **Actual behavior** — What actually happened
5. **Environment** — Go version, OS, PostgreSQL version
6. **Screenshots** — If it's a UI issue

Example:
```
Title: SQL query with LIMIT clause returns incorrect number of rows

Steps:
1. Enter query: SELECT * FROM users LIMIT 10
2. Click "Run query"

Expected: Exactly 10 rows returned
Actual: 15 rows returned

Environment: Go 1.23, PostgreSQL 14, macOS 13.2
```

### Suggesting Features

Have an idea? Open an issue describing:

1. **The problem** — What's missing or hard to do?
2. **Your solution** — How would you solve it?
3. **Alternatives** — Are there other ways?
4. **Impact** — Who benefits? How much effort?

We love ideas, but we're thoughtful about scope. WebDbReader follows these principles:
- **KISS** — Keep it simple; prefer clarity over cleverness
- **YAGNI** — Don't build speculative features
- **DRY** — Eliminate duplication without premature abstraction

### Submitting Pull Requests

#### Before You Start

Check for existing issues or PRs covering your change. If you're adding a significant feature, consider opening an issue first to discuss the design.

#### Development Workflow

```bash
# Create a feature branch (not on main)
git checkout -b feature/your-feature-name

# Make your changes
# Write tests, update docs, refactor as needed

# Run tests locally
go test -race ./...

# Check code quality
go vet ./...
gofmt -w .

# Commit your work with clear messages
git commit -m "Add feature: description of what you added"

# Push and create a pull request
git push origin feature/your-feature-name
```

#### What We Look For

1. **Tests** — New functionality needs tests
   - Use table-driven tests for multiple cases
   - Mock external dependencies (database, LLM APIs)
   - Aim to maintain or improve code coverage

2. **Documentation** — Update docs for user-facing changes
   - Add/update godoc comments for exported functions
   - Update `README.md` if adding features
   - Document new configuration options in `.env.example`

3. **Code Quality** — Keep it maintainable
   - Follow [Effective Go](https://go.dev/doc/effective_go)
   - Run `go vet` and `gofmt` before committing
   - Use clear variable names; avoid single-letter names outside loops
   - Keep functions small and focused

4. **Commit Messages** — Help future readers understand why
   - Use present tense: "Add feature" not "Added feature"
   - Reference issues: "Fixes #123" or "Relates to #456"
   - Explain the "why", not just the "what"
   - Keep first line under 72 characters

## Project Structure

Understanding the codebase makes contributions easier:

```
internal/
├── app/            # Application initialization and wiring
├── auth/           # Authentication middleware (basic, API key, bearer)
├── config/         # Configuration loading from environment
├── cursor/         # Query result pagination/cursor handling
├── errors/         # Error types and utilities
├── export/         # CSV export functionality
├── handlers/       # HTTP request handlers (query, schema, export, etc.)
├── llm/            # LLM integration (OpenAI, Anthropic)
├── logger/         # Structured logging
├── metrics/        # Prometheus metrics collection
├── middleware/     # HTTP middleware (logging, request ID, etc.)
├── query/          # Query validation and execution
├── ratelimit/      # Rate limiting middleware
├── response/       # HTTP response formatting
├── router/         # HTTP router setup
└── schema/         # Database schema introspection

templates/
└── index.html      # Web UI (embedded in binary)

main.go            # Entry point
```

### Key Concepts

**Query Validation** (`internal/query/`): Only SELECT and WITH (CTE) queries allowed. Validation happens before execution.

**Database Access** (`internal/query/`, `internal/schema/`): Uses `lib/pq` directly (no ORM). Mocks for tests use `DATA-DOG/go-sqlmock`.

**LLM Integration** (`internal/llm/`): Supports OpenAI and Anthropic APIs. The schema is sent as context to generate SQL from natural language.

**Authentication** (`internal/auth/`): Supports three modes:
1. Basic Auth (user + password)
2. API Key (X-API-Key header or Bearer token)
3. Disabled explicitly (AUTH_DISABLED=true)

**Metrics** (`internal/metrics/`): Prometheus metrics for request latency, query execution time, and error rates.

## Coding Standards

### Go Style

Follow [Effective Go](https://go.dev/doc/effective_go). Some highlights:

- **Names matter**: Use clear, descriptive names
  - `userService` not `us`
  - `queryTimeout` not `qt`
  - `handleUserQuery` not `hq`

- **Package names**: short, descriptive, lowercase
  - Bad: `userAuthenticationPackage`
  - Good: `auth`

- **Exported types**: Describe what they do
  - `type QueryValidator struct` ✓
  - `type QV struct` ✗

- **Comments**:
  - Package comments: `// Package auth provides...`
  - Exported functions: `// Execute runs the query and returns results`
  - Unexported functions: Only if the logic isn't obvious

### Testing

Write tests as you develop. We use:
- **Table-driven tests** for multiple test cases
- **goqlmock** for database mocking
- **Context** for timeouts and cancellation

Example:
```go
func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{"valid select", "SELECT * FROM users", false},
		{"uppercase", "select * from users", false},
		{"invalid INSERT", "INSERT INTO users VALUES (1)", true},
		{"CTE", "WITH cte AS (SELECT 1) SELECT * FROM cte", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Validate(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
```

Run tests before committing:
```bash
# All tests
go test -race ./...

# Specific package
go test -race ./internal/query

# Verbose output
go test -race -v ./...

# Coverage
go test -cover ./...
```

### Documentation

**Godoc Comments**: Every exported function and type needs a comment.

```go
// Query represents a database query with validation and execution.
type Query struct {
	SQL     string
	Timeout time.Duration
}

// Execute runs the query against the database and returns results.
// It enforces the row limit and timeout.
func (q *Query) Execute(ctx context.Context, db *sql.DB) (*Result, error) {
	// ...
}
```

**README Changes**: If you add a feature visible to users:
1. Add it to the Features section
2. Update examples if relevant
3. Document new environment variables in the table

**Configuration Changes**: Add to `.env.example` with clear comments:
```
# Feature name - what it does
# Valid values: option1, option2
# Default: option1
FEATURE_NAME=option1
```

## Common Tasks

### Running Tests for Your Changes

```bash
# Run all tests with race detection
go test -race ./...

# Run tests for a specific package
go test -race ./internal/query

# Run with coverage
go test -cover ./...

# Run a specific test
go test -run TestQueryValidate -v ./internal/query
```

### Checking Code Quality

```bash
# Format code
gofmt -w .

# Static analysis
go vet ./...

# Or in one command
gofmt -w . && go vet ./...
```

### Building Locally

```bash
# Just compile (no install)
go build .

# Run directly
go run .

# Build with version info (optional)
go build -ldflags "-X main.Version=1.0.0" .
```

## Design Principles

WebDbReader is guided by the philosophy in `CLAUDE.md`:

**KISS** — Keep it simple. Prefer clarity over cleverness. When in doubt, the simplest solution that solves the problem is the best one.

**YAGNI** — You Aren't Gonna Need It. Don't build speculative features or abstractions "just in case." Implement what's needed today.

**DRY** — Don't Repeat Yourself, but wisely. Tolerate some duplication; refactor when it's clearly the same intent repeated three times.

This means:
- Small, focused packages with clear responsibilities
- Minimal dependencies
- No layers of abstraction "for future use"
- Explicit over implicit

## Questions?

Stuck? Here's how to get help:

1. **Check existing issues** — Your question might already be answered
2. **Read the code** — Comments and tests often clarify intent
3. **Open a discussion issue** — Ask clearly; we'll help
4. **Ask in a PR** — If you're working on something, ask as you go

## Recognition

Contributors are valued. We recognize meaningful contributions in:
- Release notes
- A contributors list (coming soon)

## License

By contributing, you agree your work is licensed under the MIT License. See `LICENSE` for details.

---

Thank you for making WebDbReader better. We're honored to have you contribute.
