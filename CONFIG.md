# Configuration Reference

All configuration in WebDbReader is managed through environment variables. There are no configuration files. This design prioritizes simplicity, security, and compatibility with containerized deployments.

**Table of Contents**
- [Required Configuration](#required-configuration)
- [Environment Detection](#environment-detection)
- [Server Configuration](#server-configuration)
- [Database Configuration](#database-configuration)
- [Query Configuration](#query-configuration)
- [Authentication](#authentication)
- [Security](#security)
- [CORS](#cors)
- [Metrics](#metrics)
- [Logging](#logging)
- [LLM Integration](#llm-integration)
- [Timeout Configuration](#timeout-configuration)
- [Example Configurations](#example-configurations)
- [Validation Rules](#validation-rules)

## Required Configuration

The following must be set before the application will start. Secure defaults prevent insecure deployments.

| Variable | Description | Example |
|----------|-------------|---------|
| `DB_DSN` | PostgreSQL connection string (DSN format) | `postgres://user:pass@localhost:5432/mydb?sslmode=require` |
| Authentication | At least one of: `AUTH_USER`+`AUTH_PASS`, `AUTH_API_KEY`, or `AUTH_DISABLED=true` | See [Authentication](#authentication) |
| `LLM_API_KEY` | API key for the LLM provider | `sk-...` (OpenAI) or `sk-ant-...` (Anthropic) |

## Environment Detection

Controls production-mode security behaviors. When the application detects a production environment, it enables additional security warnings (e.g., for insecure SSL modes).

| Variable | Default | Type | Description |
|----------|---------|------|-------------|
| `ENV` | — | string | Environment name (`production`, `prod`, `development`, `dev`, etc.) |
| `GO_ENV` | — | string | Go environment name (alternative to `ENV`) |

**Production Detection**:
The application considers itself running in production when either:
- `ENV` is `production` or `prod` (case-insensitive)
- `GO_ENV` is `production` or `prod` (case-insensitive)

**Production-Mode Behaviors**:
1. **SSL Warning**: Logs a security warning if `sslmode=disable` is detected in `DB_DSN`
2. Future production-mode behaviors may be added

**Example**:
```bash
# Development (no production warnings)
ENV=development

# Production (enables security warnings)
ENV=production
```

## Server Configuration

Controls the HTTP server's address and request/response timeouts.

| Variable | Default | Type | Description |
|----------|---------|------|-------------|
| `ADDR` | `:8080` | string | Server address to bind to (`host:port` or `:port`) |
| `SERVER_READ_TIMEOUT` | `15s` | duration | Max time to read request headers and body |
| `SERVER_WRITE_TIMEOUT` | `30s` | duration | Max time to write response headers and body |
| `SERVER_IDLE_TIMEOUT` | `60s` | duration | Max time client can stay idle between requests |

**Duration Format**: Go's time.Duration syntax—examples: `1s`, `100ms`, `2m30s`, `1h`

**Details**:
- `SERVER_READ_TIMEOUT` should be slightly longer than your expected `QUERY_TIMEOUT` to allow time for reading the query
- `SERVER_WRITE_TIMEOUT` should accommodate slow clients writing to response streams
- `SERVER_IDLE_TIMEOUT` keeps resources clean in high-throughput scenarios
- Timeouts are per-request; there is no global request deadline across all requests

**Example**:
```bash
ADDR=:8080
SERVER_READ_TIMEOUT=30s
SERVER_WRITE_TIMEOUT=60s
SERVER_IDLE_TIMEOUT=90s
```

## Database Configuration

Controls PostgreSQL connection and connection pool settings.

| Variable | Default | Type | Description |
|----------|---------|------|-------------|
| `DB_DRIVER` | `postgres` | string | Database driver (`postgres` only, required for validation) |
| `DB_DSN` | `postgres://localhost/postgres?sslmode=disable` | string | PostgreSQL connection string |
| `DB_MAX_OPEN_CONNS` | `25` | int | Maximum open database connections |
| `DB_MAX_IDLE_CONNS` | `5` | int | Maximum idle connections to keep in pool |
| `DB_CONN_MAX_LIFETIME` | `5m` | duration | Max time a connection can be reused |
| `DB_CONN_MAX_IDLE_TIME` | `1m` | duration | Max time before an idle connection is closed |
| `DB_REQUIRE_SSL` | `false` | bool | Enforce SSL; refuse to start if `sslmode=disable` |

**Connection String Format** (PostgreSQL DSN):
```
postgres://[user[:password]@]host[:port]/dbname?param1=value1&param2=value2
```

**Common Parameters**:
- `sslmode`: `disable` (no SSL), `require` (SSL required), `verify-full` (full verification)
- `application_name`: Set app name in PostgreSQL logs
- `connect_timeout`: Connection timeout in seconds
- `default_transaction_read_only`: `on` for read-only defense-in-depth

### SSL Mode Security

Database connections should use SSL in production to protect data in transit.

| SSL Mode | Security Level | Use Case |
|----------|---------------|----------|
| `disable` | None | Local development only |
| `require` | Encrypted | Production (recommended minimum) |
| `verify-ca` | Encrypted + CA verified | Higher security requirements |
| `verify-full` | Encrypted + CA + hostname | Maximum security |

**Security Behaviors**:

1. **Production Warning**: If `ENV` or `GO_ENV` is `production`/`prod` and the DSN contains `sslmode=disable`, a warning is logged at startup:
   ```
   SECURITY: database connection uses sslmode=disable in production environment
   ```

2. **Strict Enforcement** (`DB_REQUIRE_SSL=true`): When enabled, the application refuses to start if `sslmode=disable` is detected, regardless of environment. This is recommended for production deployments.

**Example with SSL enforcement**:
```bash
DB_DSN=postgres://webdb:password@db.prod.internal:5432/webdb?sslmode=require
DB_REQUIRE_SSL=true
```

**Connection Pool Strategy**:
- `DB_MAX_OPEN_CONNS` should be set based on your database's `max_connections` minus headroom for other services
- `DB_MAX_IDLE_CONNS` should be much smaller than `DB_MAX_OPEN_CONNS` to avoid holding unused resources
- The relationship `DB_MAX_IDLE_CONNS <= DB_MAX_OPEN_CONNS` is enforced

**Validation**:
- Both `DB_DRIVER` and `DB_DSN` must be set
- `DB_MAX_OPEN_CONNS` must be positive (>0)
- `DB_MAX_IDLE_CONNS` must not exceed `DB_MAX_OPEN_CONNS`
- Application will fail to start if validation fails

**Example for production**:
```bash
DB_DRIVER=postgres
DB_DSN=postgres://webdb:secure_password@db.prod.internal:5432/webdb?sslmode=require&connect_timeout=5
DB_MAX_OPEN_CONNS=30
DB_MAX_IDLE_CONNS=5
DB_CONN_MAX_LIFETIME=5m
DB_CONN_MAX_IDLE_TIME=1m
```

## Query Configuration

Controls limits and timeouts for SQL query execution.

| Variable | Default | Type | Description |
|----------|---------|------|-------------|
| `QUERY_DEFAULT_LIMIT` | `200` | int | Default result row limit when client doesn't specify |
| `QUERY_MAX_LIMIT` | `1000` | int | Hard cap on result rows (can't be exceeded by client) |
| `QUERY_TIMEOUT` | `8s` | duration | Max execution time for SQL queries |
| `QUERY_EXAMPLE` | `SELECT 1 AS id, 'hello' AS greeting;` | string | Example query shown on home page |

**Details**:
- When a client requests a limit that exceeds `QUERY_MAX_LIMIT`, it's automatically clamped
- `QUERY_TIMEOUT` is the database-level query timeout; long-running queries are cancelled
- Both `QUERY_DEFAULT_LIMIT` and `QUERY_MAX_LIMIT` must be positive
- `QUERY_DEFAULT_LIMIT` must not exceed `QUERY_MAX_LIMIT`
- Validation rules are enforced at startup

**Example for high-volume analytics**:
```bash
QUERY_DEFAULT_LIMIT=100
QUERY_MAX_LIMIT=500
QUERY_TIMEOUT=30s
QUERY_EXAMPLE=SELECT * FROM large_table LIMIT 100;
```

## Authentication

WebDbReader requires authentication by default. Disable explicitly only if you understand the security implications.

### Authentication Methods

Choose exactly one method:

#### 1. Basic Authentication (Most Common)
```bash
AUTH_USER=admin
AUTH_PASS=your_secure_password
```
- Clients send credentials via HTTP Basic Auth header
- Uses constant-time comparison to prevent timing attacks
- Both `AUTH_USER` and `AUTH_PASS` must be set (not partial)

#### 2. API Key Authentication
```bash
AUTH_API_KEY=your_secret_api_key
```
- Clients send key via `X-API-Key` header or `Authorization: Bearer <key>`
- Uses constant-time comparison
- At least 32 characters recommended for security

#### 3. Disable Authentication
```bash
AUTH_DISABLED=true
```
- **NOT recommended for production**
- Requires explicit `AUTH_DISABLED=true` (accident-resistant)
- Health check paths (`/health`, `/healthz`, `/ready`, `/readyz`) are always accessible for Kubernetes probes
- Metrics endpoint (`/metrics`) requires separate authentication by default (see [Metrics](#metrics) section)

### Validation Rules

- If auth is not disabled, at least one valid method must be configured
- Partial basic auth (user without password) causes startup failure
- Application fails fast at startup if misconfigured—no silent security bypass

### Example Configurations

**Development with Basic Auth**:
```bash
AUTH_USER=dev
AUTH_PASS=dev123
```

**Production with API Key**:
```bash
AUTH_API_KEY=your-very-long-and-random-secret-key-at-least-32-chars
```

**Development without Auth (NOT for production)**:
```bash
AUTH_DISABLED=true
LOG_LEVEL=debug
```

## Security

Protects against common web vulnerabilities.

| Variable | Default | Type | Description |
|----------|---------|------|-------------|
| `CSRF_ENABLED` | `true` | bool | Require `application/json` Content-Type for POST requests |
| `MAX_BODY_SIZE` | `65536` | int | Maximum request body size in bytes (64KB) |

### CSRF Protection

When enabled (default), POST/PUT/PATCH/DELETE requests must have:
- `Content-Type: application/json` header

This prevents CSRF attacks because browsers cannot set arbitrary Content-Type headers in cross-origin form submissions.

**Changing CSRF Setting**:
```bash
# To disable (NOT recommended)
CSRF_ENABLED=false
```

### Body Size Limits

Request bodies larger than `MAX_BODY_SIZE` are rejected with HTTP 413.

**Per-Endpoint Limits** (hardcoded):
- `/api/v1/query`, `/api/v1/export`: Uses `MAX_BODY_SIZE` (64KB default)
- `/api/v1/schema/refresh`: 1KB (minimal payload expected)
- `/api/v1/generate-sql`: 16KB (LLM prompts are smaller)

**Increasing Body Size Limit**:
```bash
# For larger queries (in bytes; 1MB example)
MAX_BODY_SIZE=1048576
```

## CORS

Enables cross-origin requests from web browsers. Disabled by default for security.

| Variable | Default | Type | Description |
|----------|---------|------|-------------|
| `CORS_ENABLED` | `false` | bool | Enable CORS middleware |
| `CORS_ORIGINS` | `*` | string (comma-separated) | Allowed origin domains |
| `CORS_METHODS` | `GET,POST,OPTIONS` | string (comma-separated) | Allowed HTTP methods |
| `CORS_HEADERS` | `Content-Type,Authorization,X-API-Key,Accept,Origin` | string (comma-separated) | Allowed request headers |
| `CORS_MAX_AGE` | `86400` | int | Preflight cache duration in seconds (24 hours) |
| `CORS_CREDENTIALS` | `false` | bool | Allow credentials (cookies, auth headers) |

### CORS Policy Rules

- CORS is only active when `CORS_ENABLED=true`
- Preflight requests return 204 No Content
- Requests from unallowed origins proceed without CORS headers (browsers will block them)
- When `CORS_CREDENTIALS=true`, origins cannot be `*` (browser security requirement)

### Common Configurations

**Development (Allow All Origins)**:
```bash
CORS_ENABLED=true
CORS_ORIGINS=*
```

**Production (Specific Domains)**:
```bash
CORS_ENABLED=true
CORS_ORIGINS=https://app.example.com,https://admin.example.com
CORS_METHODS=GET,POST,OPTIONS
CORS_CREDENTIALS=false
CORS_MAX_AGE=86400
```

**Allow Credentials**:
```bash
CORS_ENABLED=true
CORS_ORIGINS=https://app.example.com
CORS_CREDENTIALS=true
```

## Metrics

Prometheus-compatible metrics collection. Enabled by default with authentication required.

| Variable | Default | Type | Description |
|----------|---------|------|-------------|
| `METRICS_ENABLED` | `true` | bool | Enable metrics collection and `/metrics` endpoint |
| `METRICS_PATH` | `/metrics` | string | HTTP path where metrics are exposed |
| `METRICS_REQUIRE_AUTH` | `true` | bool | Require authentication for metrics endpoint |
| `METRICS_AUTH_TOKEN` | — | string | Optional dedicated bearer token for metrics scraping |

### Security

**IMPORTANT**: Metrics expose operational data that could help attackers:
- Request rates and latencies (timing attack information)
- Query success/failure counts (insight into system behavior)
- LLM usage metrics (cost/usage patterns)
- Database connection stats (infrastructure details)

By default, metrics require authentication to prevent information disclosure. There are three authentication modes:

#### Mode 1: Main App Authentication (Default)

When `METRICS_REQUIRE_AUTH=true` (default) and no `METRICS_AUTH_TOKEN` is set, the metrics endpoint uses the same authentication as the main application (Basic Auth or API Key).

```bash
# Uses main app auth (AUTH_USER/AUTH_PASS or AUTH_API_KEY)
METRICS_REQUIRE_AUTH=true
```

#### Mode 2: Dedicated Metrics Token (Recommended for Prometheus)

Set a dedicated bearer token for metrics scraping. This allows Prometheus to authenticate without sharing main app credentials.

```bash
METRICS_AUTH_TOKEN=your-secure-metrics-token-32-chars-minimum
```

Configure Prometheus to use the token:
```yaml
scrape_configs:
  - job_name: 'webdbreader'
    bearer_token: 'your-secure-metrics-token-32-chars-minimum'
    static_configs:
      - targets: ['webdbreader:8080']
```

When `METRICS_AUTH_TOKEN` is set, it takes precedence over `METRICS_REQUIRE_AUTH`.

#### Mode 3: Public Metrics (Use with Caution)

Only disable authentication if your metrics endpoint is protected at the network level (e.g., internal network, VPN, or service mesh).

```bash
METRICS_REQUIRE_AUTH=false
```

A security warning will be logged at startup when metrics are publicly accessible.

### Common Configurations

**Development (Auth Disabled)**:
```bash
# When AUTH_DISABLED=true, metrics are also public (with warning)
METRICS_ENABLED=true
```

**Production with Dedicated Token**:
```bash
METRICS_ENABLED=true
METRICS_AUTH_TOKEN=your-prometheus-scraping-token
```

**Production with Main Auth**:
```bash
METRICS_ENABLED=true
METRICS_REQUIRE_AUTH=true
# Uses AUTH_API_KEY or AUTH_USER/AUTH_PASS
```

**Disabling Metrics**:
```bash
METRICS_ENABLED=false
```

**Custom Metrics Path**:
```bash
METRICS_PATH=/prometheus-metrics
```

## Logging

Structured logging using Go's standard `slog` package.

| Variable | Default | Type | Description |
|----------|---------|------|-------------|
| `LOG_LEVEL` | `info` | string | `debug`, `warn`, `error`, or `info` |
| `LOG_FORMAT` | `text` | string | `text` or `json` (for log aggregation systems) |

### Log Levels

| Level | Use Case |
|-------|----------|
| `debug` | Development; logs detailed execution flow |
| `info` | Standard production; logs important events |
| `warn` | Only warning and error messages |
| `error` | Only errors; useful for high-noise environments |

### Log Formats

**Text** (default, human-readable):
```
time=2024-01-15T10:30:45.123Z level=INFO msg="query executed" duration_ms=42
```

**JSON** (structured, ideal for log aggregation):
```json
{"time":"2024-01-15T10:30:45.123Z","level":"INFO","msg":"query executed","duration_ms":42}
```

**Examples**:
```bash
# Development
LOG_LEVEL=debug
LOG_FORMAT=text

# Production with structured logging
LOG_LEVEL=info
LOG_FORMAT=json
```

## LLM Integration

Configuration for natural language to SQL conversion using LLM providers.

| Variable | Default | Type | Required | Description |
|----------|---------|------|----------|-------------|
| `LLM_PROVIDER` | `openai` | string | No* | Provider: `openai` or `anthropic` |
| `LLM_API_KEY` | — | string | **Yes** | API key for the provider |
| `LLM_MODEL` | Depends on provider | string | No | Model name/ID to use |
| `LLM_BASE_URL` | Provider default | string | No | Override base URL (for proxies, OpenRouter, etc.) |

*LLM_PROVIDER defaults to `openai` but `LLM_API_KEY` is required.

### Supported Providers

#### OpenAI
```bash
LLM_PROVIDER=openai
LLM_API_KEY=sk-...  # from platform.openai.com
LLM_MODEL=gpt-4o    # recommended; also: gpt-4-turbo, gpt-3.5-turbo
```

#### Anthropic
```bash
LLM_PROVIDER=anthropic
LLM_API_KEY=sk-ant-...  # from console.anthropic.com
LLM_MODEL=claude-sonnet-4-20250514  # recommended; also: claude-opus-4-20250514, claude-3-5-haiku-20241022
```

### Custom Base URLs

For proxies, OpenRouter, Together.ai, Groq, or other providers:

```bash
# OpenRouter (supports multiple models)
LLM_PROVIDER=openai
LLM_BASE_URL=https://openrouter.ai/api/v1
LLM_API_KEY=your-openrouter-key
LLM_MODEL=openai/gpt-4o

# Together.ai
LLM_PROVIDER=openai
LLM_BASE_URL=https://api.together.xyz/v1
LLM_API_KEY=your-together-key
LLM_MODEL=meta-llama/Llama-3-70b

# Groq (fast inference)
LLM_PROVIDER=openai
LLM_BASE_URL=https://api.groq.com/openai/v1
LLM_API_KEY=your-groq-key
LLM_MODEL=mixtral-8x7b-32768
```

### Default Models

| Provider | Default Model |
|----------|--------------|
| OpenAI | `gpt-4o` |
| Anthropic | `claude-sonnet-4-20250514` |

## Timeout Configuration

Controls operation timeout limits beyond the request/response timeouts.

| Variable | Default | Type | Description |
|----------|---------|------|-------------|
| `SCHEMA_LOAD_TIMEOUT` | `30s` | duration | Max time to load database schema |
| `LLM_TIMEOUT` | `60s` | duration | Max time for LLM API calls |
| `SHUTDOWN_GRACE_PERIOD` | `10s` | duration | Max time to wait for in-flight requests during shutdown |

**Details**:
- `SCHEMA_LOAD_TIMEOUT` is used when `/api/v1/schema/refresh` is called
- `LLM_TIMEOUT` is the HTTP client timeout for LLM API requests, separate from `QUERY_TIMEOUT`
- `SHUTDOWN_GRACE_PERIOD` allows in-flight requests to complete before server terminates

**Example**:
```bash
SCHEMA_LOAD_TIMEOUT=30s
LLM_TIMEOUT=60s
SHUTDOWN_GRACE_PERIOD=15s
```

## Example Configurations

### Development (Local, Auth Disabled, Debug Logging)

```bash
# Server
ADDR=localhost:8080

# Database
DB_DSN=postgres://dev:dev@localhost:5432/testdb?sslmode=disable

# Query
QUERY_DEFAULT_LIMIT=100
QUERY_TIMEOUT=30s

# Authentication
AUTH_DISABLED=true

# Logging
LOG_LEVEL=debug
LOG_FORMAT=text

# LLM
LLM_PROVIDER=openai
LLM_API_KEY=sk-test-key
LLM_MODEL=gpt-4o

# CORS
CORS_ENABLED=true
CORS_ORIGINS=http://localhost:3000

# Metrics
METRICS_ENABLED=true
```

### Production (Secure, Monitoring, API Key Auth)

```bash
# Server
ADDR=:8080
SERVER_READ_TIMEOUT=30s
SERVER_WRITE_TIMEOUT=60s
SERVER_IDLE_TIMEOUT=90s

# Database
DB_DRIVER=postgres
DB_DSN=postgres://webdb_user:$(SECURE_DB_PASSWORD)@db.prod.internal:5432/webdb?sslmode=require
DB_MAX_OPEN_CONNS=50
DB_MAX_IDLE_CONNS=10
DB_CONN_MAX_LIFETIME=5m
DB_CONN_MAX_IDLE_TIME=1m

# Query
QUERY_DEFAULT_LIMIT=200
QUERY_MAX_LIMIT=1000
QUERY_TIMEOUT=15s

# Authentication
AUTH_API_KEY=$(SECURE_API_KEY)  # 32+ random characters

# Security
CSRF_ENABLED=true
MAX_BODY_SIZE=65536

# CORS (if frontend is on different domain)
CORS_ENABLED=true
CORS_ORIGINS=https://app.example.com,https://admin.example.com
CORS_METHODS=GET,POST,OPTIONS
CORS_CREDENTIALS=false

# Logging
LOG_LEVEL=info
LOG_FORMAT=json

# LLM
LLM_PROVIDER=openai
LLM_API_KEY=$(SECURE_LLM_KEY)
LLM_MODEL=gpt-4o

# Metrics (with dedicated Prometheus token)
METRICS_ENABLED=true
METRICS_PATH=/metrics
METRICS_AUTH_TOKEN=$(SECURE_METRICS_TOKEN)  # 32+ random characters

# Timeouts
SCHEMA_LOAD_TIMEOUT=30s
LLM_TIMEOUT=60s
SHUTDOWN_GRACE_PERIOD=15s
```

### Kubernetes Deployment (Production with Secrets)

```yaml
# Save in secret:
# kubectl create secret generic webdbreader-config \
#   --from-literal=DB_PASSWORD=... \
#   --from-literal=AUTH_API_KEY=... \
#   --from-literal=LLM_API_KEY=... \
#   --from-literal=METRICS_AUTH_TOKEN=...

env:
  # Server
  - name: ADDR
    value: ":8080"

  # Database
  - name: DB_DSN
    value: "postgres://webdb:$(DB_PASSWORD)@postgres.default.svc.cluster.local:5432/webdb?sslmode=disable"
  - name: DB_PASSWORD
    valueFrom:
      secretKeyRef:
        name: webdbreader-config
        key: DB_PASSWORD

  # Query
  - name: QUERY_TIMEOUT
    value: "15s"

  # Auth
  - name: AUTH_API_KEY
    valueFrom:
      secretKeyRef:
        name: webdbreader-config
        key: AUTH_API_KEY

  # Logging
  - name: LOG_LEVEL
    value: "info"
  - name: LOG_FORMAT
    value: "json"

  # LLM
  - name: LLM_PROVIDER
    value: "openai"
  - name: LLM_API_KEY
    valueFrom:
      secretKeyRef:
        name: webdbreader-config
        key: LLM_API_KEY
  - name: LLM_MODEL
    value: "gpt-4o"

  # Metrics (with dedicated Prometheus token)
  - name: METRICS_ENABLED
    value: "true"
  - name: METRICS_AUTH_TOKEN
    valueFrom:
      secretKeyRef:
        name: webdbreader-config
        key: METRICS_AUTH_TOKEN
```

## Validation Rules

The application validates configuration at startup and fails fast if invalid. This prevents silent security or stability issues.

### Server Configuration
- `ADDR` cannot be empty
- `SERVER_READ_TIMEOUT` must be positive
- `SERVER_WRITE_TIMEOUT` must be positive

### Database Configuration
- `DB_DRIVER` cannot be empty
- `DB_DSN` cannot be empty
- `DB_MAX_OPEN_CONNS` must be positive (>0)
- `DB_MAX_IDLE_CONNS` cannot be negative
- `DB_MAX_IDLE_CONNS` must not exceed `DB_MAX_OPEN_CONNS`
- If `DB_REQUIRE_SSL=true` and DSN contains `sslmode=disable`: startup fails

### Query Configuration
- `QUERY_DEFAULT_LIMIT` must be positive
- `QUERY_MAX_LIMIT` must be positive
- `QUERY_DEFAULT_LIMIT` must not exceed `QUERY_MAX_LIMIT`
- `QUERY_TIMEOUT` must be positive

### Authentication
- Auth must be configured OR explicitly disabled with `AUTH_DISABLED=true`
- If basic auth is used, both `AUTH_USER` and `AUTH_PASS` must be set (no partial config)
- If API key auth is used, `AUTH_API_KEY` must be set

### Timeout Configuration
- `SCHEMA_LOAD_TIMEOUT` must be positive
- `LLM_TIMEOUT` must be positive
- `SHUTDOWN_GRACE_PERIOD` must be positive

**Failure Behavior**: If any validation fails, the application logs a clear error message and exits with code 1. Configuration is never silently corrected or downgraded.
