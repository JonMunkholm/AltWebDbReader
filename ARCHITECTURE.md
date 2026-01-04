# Architecture

WebDbReader is a lightweight, secure web interface for executing read-only SQL queries against PostgreSQL databases. This document describes the system's design, structure, and how components interact.

## Overview

The application follows a clean architecture pattern with clear separation of concerns:

- **Composition Root** (`app`) — Wires dependencies and manages application lifecycle
- **HTTP Routing** (`router`) — Declarative route definitions with middleware stack
- **Request Handlers** (`handlers`) — Domain-specific HTTP handlers with dependency injection
- **Domain Logic** — Query validation, schema introspection, rate limiting, etc.
- **Cross-cutting Concerns** — Authentication, logging, metrics, error handling

The system is designed around two key principles:

1. **Read-only by construction** — Defense-in-depth prevents data modification
2. **Configuration-driven** — Behavior controlled via environment variables, fail-fast on misconfiguration

## Package Structure

```
internal/
├── app/           # Application container, lifecycle management, wiring
├── auth/          # Authentication middleware (API key, Basic Auth)
├── config/        # Configuration loading from environment variables
├── cursor/        # Cursor-based pagination for large result sets
├── errors/        # Error types and sanitization for user responses
├── export/        # CSV export functionality
├── handlers/      # HTTP request handlers (Query, Schema, Export, etc.)
├── llm/           # LLM integration (natural language to SQL)
├── logger/        # Structured logging setup
├── metrics/       # Prometheus metrics collection
├── middleware/    # HTTP middleware (Request ID, logging)
├── query/         # SQL validation and read-only execution
├── ratelimit/     # Token bucket rate limiting
├── response/      # Standardized JSON response envelope
├── router/        # HTTP routing and middleware composition
└── schema/        # Database schema caching and introspection
```

## Request Flow

Every HTTP request follows this path through the application:

```
HTTP Request
    ↓
Panic Recovery (catch panics, log stack trace, return safe 500)
    ↓
Request ID (generate or use existing X-Request-ID header)
    ↓
Request Logger (structured logging with request ID, method, path, status, duration)
    ↓
Metrics (collect HTTP metrics: requests, latency, status codes)
    ↓
CORS (if enabled: validate origin, set CORS headers)
    ↓
Authentication (if configured: API key or Basic Auth)
    ↓
CSRF Protection (if enabled: require application/json Content-Type for POST)
    ↓
Rate Limiting (token bucket: 60 req/min global, 10 req/min for LLM endpoint)
    ↓
Handler (domain logic: query execution, schema retrieval, etc.)
    ↓
Response Formatting (standardized {success, data, error, meta} envelope)
    ↓
HTTP Response
```

## Middleware Stack

Middleware is composed in layers, each handling a specific concern. The order matters:

### Global Middleware (applied to all routes)

1. **Panic Recovery** (`router.panicRecovery`)
   - Catches panics in handlers and middleware
   - Logs stack trace for debugging
   - Returns safe 500 error without exposing internal details

2. **Request ID** (`middleware.RequestID`)
   - Generates UUID v4 if request doesn't have X-Request-ID header
   - Adds request ID to context (for logging, tracing)
   - Sets X-Request-ID response header

3. **Request Logger** (`middleware.RequestLogger`)
   - Structured logging with slog
   - Captures: method, path, status, duration, bytes, remote address, user agent
   - Health check paths logged at debug level to reduce noise

4. **Metrics** (`metrics.HTTPMetrics`, if enabled)
   - Prometheus metrics for all requests
   - Tracks: total requests, latency histograms, status codes

### Application Middleware (routes under `/` and `/api/v1`)

5. **CORS** (`router.corsMiddleware`, if enabled)
   - Validates origin against allowlist
   - Handles preflight requests (OPTIONS)
   - Sets appropriate CORS headers
   - Must come before auth so preflight requests succeed

6. **Authentication** (`auth.Middleware`, if configured)
   - Supports two methods: API Key (X-API-Key header or Bearer token) and Basic Auth
   - Constant-time comparison to prevent timing attacks
   - Public paths (health checks) bypass authentication

7. **CSRF Protection** (`router.csrfProtection`, if enabled)
   - Requires Content-Type: application/json for state-changing requests (POST, PUT, PATCH, DELETE)
   - Prevents CSRF attacks because browsers cannot set Content-Type header in cross-origin requests
   - Safe methods (GET, HEAD, OPTIONS) bypass this check

8. **Rate Limiting** (`ratelimit.New`)
   - Token bucket algorithm with burst support
   - Global config: 60 req/min, burst of 10
   - LLM endpoint (/api/v1/generate-sql) uses stricter limit
   - Errors return 429 Too Many Requests

### Per-Route Middleware

9. **Body Size Limits** (`router.maxBodySize`)
   - Query/Export endpoints: 64KB
   - LLM endpoint: 16KB
   - Schema refresh: 1KB
   - Prevents memory exhaustion attacks

## Key Design Decisions

### Security Model: Defense in Depth

The system uses multiple layers to ensure only read-only `SELECT` queries are executed:

**Layer 1: Read-only Transactions** (Primary Defense)
- Every query executes in a PostgreSQL read-only transaction
- Isolation level: `REPEATABLE_READ` to prevent phantoms
- Database enforces this—even if regex filters are bypassed, the database will reject write operations
- See: `query.ExecuteWithArgs` begins transaction with `ReadOnly: true`

**Layer 2: Input Validation** (Secondary Defense)
- `query.Validate` enforces these rules:
  - Query must not be empty
  - Query must start with `SELECT` or `WITH` (CTE queries)
  - Query must not contain dangerous keywords: INSERT, UPDATE, DELETE, DROP, TRUNCATE, ALTER, CREATE, GRANT, REVOKE, COPY, EXECUTE
  - Query must not access sensitive system tables (pg_shadow, pg_authid, pg_settings, pg_stat_activity, etc.)
  - Query must not access sensitive information_schema views that reveal privilege information
- Regex patterns use word boundaries to avoid false positives (e.g., "deleted_at" column is allowed)
- See: `query.dangerousKeywords`, `query.sensitiveSystemTables`, `query.sensitiveInfoSchemaViews`

**Layer 3: Configuration Validation** (Fail-Fast)
- Authentication configuration is validated at startup
- Missing or partial auth config causes immediate failure
- Encourages thinking about security before deployment

**Layer 4: Type Safety & Isolation**
- Request bodies are decoded into typed structs
- Each request gets its own context with timeout
- Connection pooling is configured (default 25 max conns)

### Authentication Model

Authentication is **required by default** and must be explicitly disabled (which requires an environment variable).

Supported methods:
1. **API Key** — Set `AUTH_API_KEY` environment variable
   - Sent via `X-API-Key` header or `Authorization: Bearer` token
   - Uses constant-time comparison to prevent timing attacks

2. **Basic Auth** — Set `AUTH_USER` and `AUTH_PASS`
   - Both must be set (partial config is an error)
   - Also uses constant-time comparison

3. **Disabled** — Set `AUTH_DISABLED=true`
   - Requires explicit environment variable (not a default)
   - Logs warning at startup
   - NOT recommended for production

**Why required by default?** Security should be opt-out, not opt-in. A misconfigured application defaults to protected rather than exposed.

### Response Envelope

All API responses use a standardized format for consistency and client-side error handling:

```json
{
  "success": true,
  "data": { ... },
  "meta": {
    "row_count": 42,
    "query_time_ms": 125.3,
    "has_more": true,
    "next_cursor": "..."
  }
}
```

Error responses:
```json
{
  "success": false,
  "error": {
    "code": "QUERY_ERROR",
    "message": "table 'users' does not exist"
  }
}
```

**Benefits:**
- Predictable structure for clients
- Consistent error codes for programmatic handling
- Metadata enables pagination and performance monitoring
- `success` boolean provides quick status check

### Pagination: Cursor-Based

Query results support cursor-based pagination for large datasets:

- **What triggers pagination?** Queries with `ORDER BY` clauses
- **How it works:**
  1. User executes query with `ORDER BY id`
  2. App returns first page of results + `next_cursor`
  3. User makes next request with `cursor` parameter
  4. App injects `WHERE` clause to start from cursor position
  5. Subsequent pages returned with new `next_cursor`

**Why cursor-based instead of offset?**
- Offset-based pagination is inefficient (DB must scan and skip N rows)
- Cursor-based uses keyset pagination (efficient even for billions of rows)
- Handles concurrent inserts/deletes without gaps or duplicates
- App validates that cursor matches query's ORDER BY to prevent misuse

See: `internal/cursor/` for implementation details.

### Configuration: Environment-Driven

All configuration comes from environment variables (no config files):

**Database:**
- `DB_DRIVER` — postgres (default)
- `DB_DSN` — connection string
- `DB_MAX_OPEN_CONNS` — 25 (default)
- `DB_MAX_IDLE_CONNS` — 5 (default)

**Server:**
- `ADDR` — :8080 (default)
- `READ_TIMEOUT` — 15s (default)
- `WRITE_TIMEOUT` — 30s (default)
- `IDLE_TIMEOUT` — 60s (default)

**Query Execution:**
- `QUERY_DEFAULT_LIMIT` — 200 rows (default)
- `QUERY_MAX_LIMIT` — 1000 rows (default)
- `QUERY_TIMEOUT` — 8 seconds (default)

**Timeouts:**
- `SCHEMA_LOAD_TIMEOUT` — 30s (default)
- `LLM_TIMEOUT` — 60s (default)
- `SHUTDOWN_GRACE_PERIOD` — 10s (default)

**Security:**
- `AUTH_USER`, `AUTH_PASS` — Basic auth
- `AUTH_API_KEY` — API key
- `AUTH_DISABLED` — Disable auth (requires explicit true)
- `CSRF_ENABLED` — true (default)
- `MAX_BODY_SIZE` — 65536 bytes (default)

**CORS:**
- `CORS_ENABLED` — false (default)
- `CORS_ORIGINS` — * (default, when enabled)
- `CORS_METHODS` — GET,POST,OPTIONS (default)
- `CORS_CREDENTIALS` — false (default)

**Metrics:**
- `METRICS_ENABLED` — true (default)
- `METRICS_PATH` — /metrics (default)

**LLM:**
- `LLM_PROVIDER` — openai or anthropic
- `LLM_API_KEY` — API key
- `LLM_MODEL` — Model to use
- `LLM_BASE_URL` — Override API endpoint (for proxies)

**Loading Process:**
1. Load `.env` file (if present) via godotenv
2. Override with environment variables
3. Parse and validate all configurations
4. If any validation fails, log error and exit immediately

## Data Flow

### Query Execution Flow

```
User Submits Query
    ↓
Handler receives JSON: {query: "SELECT ...", limit: 100, cursor: "..."}
    ↓
JSON decoding with type validation (QueryRequest struct)
    ↓
Query Validation (query.Validate)
    - Check not empty
    - Check starts with SELECT or WITH
    - Check no dangerous keywords
    - Check no access to sensitive system tables
    ↓
Parse ORDER BY clause (cursor.ParseOrderBy)
    - Used for cursor-based pagination
    - Required if cursor parameter provided
    ↓
Decode pagination cursor (if provided)
    - Validate cursor structure
    - Verify cursor matches ORDER BY
    ↓
Inject WHERE clause for pagination (if needed)
    - Cursor provides last known row values
    - WHERE clause continues from that point
    ↓
Clamp limit to valid range (min 1, max QUERY_MAX_LIMIT)
    ↓
Create context with query timeout (default 8s)
    ↓
Execute Query
    ├─ Begin read-only transaction (REPEATABLE_READ isolation)
    ├─ Query database (with cursor WHERE injection)
    ├─ Scan rows until limit reached or no more rows
    ├─ Track last row if ORDER BY exists (for next cursor)
    └─ Rollback transaction (read-only, so no-op)
    ↓
Normalize rows (convert database types to JSON-friendly types)
    - []byte → string
    - time.Time → RFC3339Nano string
    - nil → nil
    ↓
Collect metrics
    - Increment query counter (success or error)
    - Record query latency histogram
    ↓
Build response
    - data: {columns: [...], rows: [...]}
    - meta: {row_count, query_time_ms, has_more, next_cursor}
    ↓
Return JSON response with HTTP 200
```

**Error Handling in Query Execution:**

1. **Validation Error** → HTTP 400 Bad Request
2. **Query Error** (table not found, syntax error, etc.) → HTTP 400 Bad Request
3. **Row Scan Error** (corrupted data, etc.) → HTTP 500 Internal Server Error
4. **Timeout** → Database returns error, app returns HTTP 400 or 500 depending on phase

Database errors are sanitized before returning to user to avoid leaking internal details.

### Schema Caching Flow

```
Application Startup
    ↓
App.New() initializes dependencies
    ↓
schema.NewCache() creates empty cache
    ↓
schema.Cache.Load(ctx, db) introspects database
    ├─ Query all table names from information_schema
    ├─ Query all columns with nullability, type, comments
    ├─ Query primary keys for each table
    ├─ Query foreign keys for each table
    ├─ Query row count estimates (non-fatal if fails)
    └─ Combine into Cache.Tables structure
    ↓
Cache.ToText() converts to LLM-friendly format:
    ```
    TABLE: users
      - id: bigint, PK, NOT NULL
      - name: varchar, NOT NULL
      - email: varchar
      - created_at: timestamp with time zone, NOT NULL
    ```
    ↓
LLM provider initialized (if LLM_API_KEY set)
    - Schema passed to LLM with user's question
    - LLM generates SQL based on available tables
    ↓
Schema refresh endpoint (/api/v1/schema/refresh) available at runtime
    - Reloads schema from database
    - Updates cache atomically (with RWMutex)
    - Used when schema changes in production
```

**Why cache the schema?**
- Schema rarely changes in production
- Caching avoids querying information_schema on every LLM request
- Reduces latency when generating SQL
- Thread-safe with sync.RWMutex

**Why fail gracefully if schema load fails?**
- App can still execute manually-written queries
- Schema is optional (only needed for LLM feature)
- User can refresh schema manually if needed

## Dependencies

### External Dependencies

| Package | Purpose | Why This One |
|---------|---------|--------------|
| `github.com/lib/pq` | PostgreSQL driver | Standard, actively maintained, pure Go |
| `github.com/go-chi/chi/v5` | HTTP routing | Lightweight, composable middleware, idiomatic Go |
| `github.com/prometheus/client_golang` | Metrics | Standard observability library, integrates with ecosystem |
| `github.com/joho/godotenv` | .env file loading | Simple, handles common case without over-engineering |

### Internal Package Dependencies

```
app/ imports: config, auth, handlers, router, schema, llm, logger
  router/ imports: auth, middleware, metrics, ratelimit, response, chi
    handlers/ imports: query, cursor, response, config, errors, metrics, llm, schema
      query/ imports: errors handling (none external)
        cursor/ imports: (none external)
      schema/ imports: (none external)
      export/ imports: query, response
      errors/ imports: (none external)
    middleware/ imports: (none external)
    auth/ imports: response
    ratelimit/ imports: response
    response/ imports: (none external)
  metrics/ imports: prometheus
  config/ imports: (none external)
  auth/ imports: response
  llm/ imports: response, config
```

**Design principle:** Packages are organized to minimize circular dependencies and make dataflow clear.

## Testing Strategy

### Unit Testing

Each package includes `*_test.go` files testing individual components:

- `handlers/handlers_test.go` — Handler behavior with mocked database
- `middleware/middleware_test.go` — Middleware composition and side effects
- `schema/schema_test.go` — Schema introspection and caching
- `query/*_test.go` — Query validation rules and edge cases
- `llm/*_test.go` — LLM prompt generation and model selection

**Test patterns:**
- Table-driven tests for validating multiple conditions
- Mocked `*sql.DB` using `sqlmock` package
- Isolated test cases (setup/teardown per test)

### Integration Testing

- `security_test.go` — End-to-end security validation
- Start real test database, load schema, execute queries
- Verify that dangerous queries are rejected
- Verify that read-only transactions work

### Mocking Strategy

- Use `sqlmock` for mocking `*sql.DB` in unit tests
- Mock LLM provider with fixed responses for handler tests
- Test actual database access in integration tests with test fixtures

## Key Architectural Patterns

### Dependency Injection

All components receive their dependencies via constructor functions:

```go
func NewHandler(db *sql.DB, tmpl *template.Template, schema *schema.Cache,
                llm llm.Provider, cfg *config.Config) *Handler
```

**Benefits:**
- Testable — easy to mock dependencies
- Flexible — can swap implementations
- Clear dependencies — signature shows what's needed
- No global state

### Interface-Based Design

Key abstractions use interfaces rather than concrete types:

- `llm.Provider` — allows multiple LLM implementations
- `router.Handlers` — allows different handler implementations
- `ratelimit.Limiter` — allows different rate limiting strategies

### Middleware Composition

HTTP middleware is built using the standard pattern of wrapping handlers:

```go
func middleware(next http.Handler) http.Handler {
    return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        // Before
        next.ServeHTTP(w, r)
        // After
    })
}
```

Applied in order with `router.Use()`.

### Error Handling

Errors are sanitized before returning to clients:

```go
// Database error: "ERROR: permission denied for schema postgres"
// User sees: "Database error"
userErr := errors.SanitizeDBError(err)
response.Write(w, http.StatusBadRequest, response.Err(response.CodeQueryError, userErr.Message))
```

Prevents information leakage while preserving debugging information (full error logged internally).

### Configuration as Code

All infrastructure decisions encoded in environment variables:
- Database pool sizes
- Query timeouts
- Rate limits
- Security settings

No magical defaults except for safe, sensible ones. Forces intention—deployment engineers must decide rather than accidentally inherit wrong settings.

## Observability

### Structured Logging

All logs use `log/slog` with structured fields:

```
{
  "time": "2024-01-01T12:00:00Z",
  "level": "INFO",
  "msg": "request completed",
  "request_id": "550e8400-e29b-41d4-a716-446655440000",
  "method": "POST",
  "path": "/api/v1/query",
  "status": 200,
  "duration_ms": 125,
  "bytes": 4096
}
```

### Metrics

Prometheus metrics exposed at `/metrics`:

- `webdbreader_queries_total` — Total queries by status (success/error)
- `webdbreader_query_duration_seconds` — Query latency histogram
- `webdbreader_http_requests_total` — Total HTTP requests by method/path/status
- `webdbreader_http_request_duration_seconds` — HTTP request latency histogram
- `webdbreader_http_request_size_bytes` — Request body size
- `webdbreader_http_response_size_bytes` — Response body size

### Request Tracing

Every request gets a unique ID:

```
X-Request-ID: 550e8400-e29b-41d4-a716-446655440000
```

Included in:
- Response header (so clients can reference it)
- Request logs (so you can find all events for that request)
- Can be propagated from load balancers for distributed tracing

## Graceful Shutdown

The `App.Run()` method handles shutdown:

1. **Start server** in goroutine
2. **Wait** for SIGINT or SIGTERM signal
3. **Shutdown grace period** (default 10s) allows in-flight requests to complete
4. **Close database connection** cleanly
5. **Verify all resources released**

This ensures:
- No abrupt connection closes
- In-flight requests complete
- Long-running queries can finish (up to grace period)
- Clean deployment during rolling updates

## Future Extensions

The architecture is designed to be extended. Common extension points:

### Adding a new authentication method
1. Implement new method in `auth` package
2. Add environment variable to `config`
3. Call new method in `auth.Middleware`
4. No other changes needed

### Adding a new handler
1. Create handler method on `Handler` struct
2. Add route to `router.New`
3. Add interface method to `router.Handlers` if public

### Adding metrics
1. Define Prometheus metric in `metrics` package
2. Call from relevant packages
3. Metrics automatically exposed at `/metrics`

### Adding a new database
1. Create new package under `internal/` (e.g., `mysql`)
2. Implement schema introspection for that database
3. Adjust validation rules (MySQL syntax differs)
4. Update configuration to support new driver

## Design Principles at Work

### KISS (Keep It Simple, Stupid)

- No ORM — use raw SQL to keep control
- No complex configuration — environment variables only
- Middleware is readable — easy to understand request flow
- Error messages are plain — users don't need decoding

### YAGNI (You Aren't Gonna Need It)

- No feature flag system — not building it until needed
- No pluggable storage backends — PostgreSQL only
- No caching layer — database caching is good enough
- No job queue — all operations are request-synchronous

### DRY (Don't Repeat Yourself)

- Shared error codes defined once in `response` package
- Middleware composition prevents handler repetition
- Configuration defaults defined once
- Response formatting centralized in `response` package

These principles create code that's easy to understand, reason about, and extend.
