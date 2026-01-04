# WebDbReader

A secure, web-based database query and exploration tool for PostgreSQL. Execute ad-hoc SQL queries through an intuitive browser interface, with optional AI-powered natural language to SQL conversion.

![Go](https://img.shields.io/badge/Go-1.23+-00ADD8?logo=go&logoColor=white)
![License](https://img.shields.io/badge/License-MIT-green)

## Features

- **Secure by Default** — Authentication required, read-only transactions, SQL injection prevention, rate limiting
- **API Versioned** — RESTful API at `/api/v1` with response envelopes and proper HTTP semantics
- **Observable** — Prometheus metrics, structured logging, request tracing with correlation IDs
- **AI-Powered Queries** — Natural language to SQL conversion via OpenAI, Anthropic, or OpenRouter
- **Query Safety** — Read-only execution, dangerous keyword filtering, system table protection
- **Browser-Friendly UI** — Syntax-highlighted SQL editor, live results tables with sticky headers, keyboard shortcuts
- **CSV Export** — Download any query result as CSV
- **Schema Introspection** — Auto-load database schema, explore tables and relationships
- **Configurable** — Extensive environment variables for all aspects: auth, CORS, timeouts, metrics, logging

## Quick Start

### Prerequisites
- Go 1.23 or later
- PostgreSQL database (or compatible)

### Installation

```bash
# Clone the repository
git clone https://github.com/JonMunkholm/WebDbReader.git
cd WebDbReader

# Copy example configuration
cp .env.example .env

# Edit .env with your database credentials and authentication
# At minimum, set: DB_DSN, AUTH_USER, AUTH_PASS
nano .env

# Run the application
go run .
```

Open [http://localhost:8080](http://localhost:8080) in your browser.

### Building

```bash
# Build the binary
go build -o webdbreader .

# Run the binary
./webdbreader
```

## Configuration

All configuration is provided via environment variables. Create a `.env` file in the project root or set variables directly.

### Database Configuration

| Variable | Default | Description |
|----------|---------|-------------|
| `DB_DRIVER` | `postgres` | Database driver |
| `DB_DSN` | `postgres://localhost/postgres?sslmode=disable` | PostgreSQL connection string |
| `DB_MAX_OPEN_CONNS` | `25` | Maximum open connections in pool |
| `DB_MAX_IDLE_CONNS` | `5` | Maximum idle connections in pool |
| `DB_CONN_MAX_LIFETIME` | `5m` | Maximum connection lifetime |
| `DB_CONN_MAX_IDLE_TIME` | `1m` | Maximum idle time before closing |

**DSN Format Example:**
```
postgres://user:password@localhost:5432/dbname?sslmode=require&connect_timeout=10s
```

### Server Configuration

| Variable | Default | Description |
|----------|---------|-------------|
| `ADDR` | `:8080` | Server listen address and port |
| `SERVER_READ_TIMEOUT` | `15s` | HTTP read timeout |
| `SERVER_WRITE_TIMEOUT` | `30s` | HTTP write timeout |
| `SERVER_IDLE_TIMEOUT` | `60s` | HTTP idle timeout |

### Authentication (Required)

Authentication is required by default. Choose one of these methods:

#### Option 1: Basic Authentication

```env
AUTH_USER=admin
AUTH_PASS=your_secure_password
```

#### Option 2: API Key Authentication

```env
AUTH_API_KEY=your_secret_api_key_here
```

Can be sent as:
- Header: `X-API-Key: your_secret_api_key_here`
- Header: `Authorization: Bearer your_secret_api_key_here`

#### Option 3: Disable Authentication (Not Recommended)

```env
AUTH_DISABLED=true
```

Only set this in development or isolated environments. Production deployments should always enable authentication.

### Query Configuration

| Variable | Default | Description |
|----------|---------|-------------|
| `QUERY_DEFAULT_LIMIT` | `200` | Default row limit per query |
| `QUERY_MAX_LIMIT` | `1000` | Maximum allowed row limit |
| `QUERY_TIMEOUT` | `8s` | Query execution timeout |
| `QUERY_EXAMPLE` | `SELECT 1 AS id, 'hello' AS greeting;` | Default example query shown in UI |

### Security Configuration

| Variable | Default | Description |
|----------|---------|-------------|
| `CSRF_ENABLED` | `true` | Require `Content-Type: application/json` for POST requests (prevents CSRF) |
| `MAX_BODY_SIZE` | `65536` | Maximum request body size in bytes (64 KB) |

### CORS Configuration

By default, CORS is disabled for security. Enable only when necessary:

| Variable | Default | Description |
|----------|---------|-------------|
| `CORS_ENABLED` | `false` | Enable CORS middleware |
| `CORS_ORIGINS` | `*` | Comma-separated allowed origins (default: all when enabled) |
| `CORS_METHODS` | `GET,POST,OPTIONS` | Allowed HTTP methods |
| `CORS_HEADERS` | `Content-Type,Authorization,X-API-Key,Accept,Origin` | Allowed headers |
| `CORS_MAX_AGE` | `86400` | Preflight cache duration in seconds |
| `CORS_CREDENTIALS` | `false` | Allow credentials (cookies, auth headers) |

**Production Example:**
```env
CORS_ENABLED=true
CORS_ORIGINS=https://app.example.com,https://ui.example.com
CORS_CREDENTIALS=false
```

### Metrics Configuration (Prometheus)

| Variable | Default | Description |
|----------|---------|-------------|
| `METRICS_ENABLED` | `true` | Enable Prometheus metrics collection |
| `METRICS_PATH` | `/metrics` | Prometheus metrics endpoint path |

Access metrics at [http://localhost:8080/metrics](http://localhost:8080/metrics) in Prometheus format.

### Logging Configuration

| Variable | Default | Description |
|----------|---------|-------------|
| `LOG_LEVEL` | `info` | Log level: `debug`, `info`, `warn`, `error` |
| `LOG_FORMAT` | `text` | Log format: `text` or `json` (use `json` for production/log aggregation) |

### LLM Configuration (Optional)

Enable natural language to SQL conversion by configuring an LLM provider. Requires an API key.

#### OpenAI

```env
LLM_PROVIDER=openai
LLM_API_KEY=sk-your-openai-api-key
LLM_MODEL=gpt-4o
```

Supported models: `gpt-4o` (recommended), `gpt-4-turbo`, `gpt-3.5-turbo`

#### Anthropic

```env
LLM_PROVIDER=anthropic
LLM_API_KEY=sk-ant-your-anthropic-api-key
LLM_MODEL=claude-sonnet-4-20250514
```

Supported models:
- `claude-sonnet-4-20250514` (recommended)
- `claude-opus-4-20250514`
- `claude-3-5-haiku-20241022`

#### OpenRouter (100+ Models Available)

OpenRouter provides access to models from multiple providers through a single API:

```env
LLM_PROVIDER=openai
LLM_BASE_URL=https://openrouter.ai/api/v1
LLM_API_KEY=sk-or-your-openrouter-key
LLM_MODEL=anthropic/claude-sonnet-4-20250514
```

Other compatible proxies:
- **Together.ai**: `https://api.together.xyz/v1`
- **Groq**: `https://api.groq.com/openai/v1`
- **Local Ollama**: `http://localhost:11434/v1`

#### LLM Timeouts

| Variable | Default | Description |
|----------|---------|-------------|
| `LLM_TIMEOUT` | `60s` | LLM request timeout |

## API Reference

### Authentication

All application endpoints require authentication (except health checks). Provide credentials via:

1. **HTTP Basic Auth**: `Authorization: Basic base64(username:password)`
2. **API Key Header**: `X-API-Key: your_api_key`
3. **Bearer Token**: `Authorization: Bearer your_api_key`

Health endpoints (`/health`, `/healthz`, `/ready`, `/readyz`) bypass authentication.

### Endpoints

#### Versioned API Routes

All application endpoints are versioned at `/api/v1`:

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/` | Web UI (not versioned) |
| `GET` | `/health`, `/healthz` | Liveness probe (always accessible) |
| `GET` | `/ready`, `/readyz` | Readiness probe (always accessible) |
| `GET` | `/metrics` | Prometheus metrics (if enabled) |
| `POST` | `/api/v1/query` | Execute SQL query |
| `POST` | `/api/v1/export` | Export query results as CSV |
| `GET` | `/api/v1/schema` | Get cached database schema |
| `POST` | `/api/v1/schema/refresh` | Reload schema from database |
| `POST` | `/api/v1/generate-sql` | Generate SQL from natural language (LLM) |

#### Legacy Routes

Deprecated endpoints redirect to versioned paths:

| Method | Old Path | New Path | Status Code |
|--------|----------|----------|------------|
| `POST` | `/query` | `/api/v1/query` | 308 |
| `POST` | `/export` | `/api/v1/export` | 308 |
| `GET` | `/schema` | `/api/v1/schema` | 301 |
| `POST` | `/schema/refresh` | `/api/v1/schema/refresh` | 308 |
| `POST` | `/generate-sql` | `/api/v1/generate-sql` | 308 |

### Execute Query

Execute a SQL query and receive results.

**Request:**
```bash
curl -X POST http://localhost:8080/api/v1/query \
  -H "Content-Type: application/json" \
  -H "Authorization: Basic $(echo -n 'admin:password' | base64)" \
  -d '{
    "query": "SELECT * FROM users LIMIT 10;",
    "limit": 10
  }'
```

**Response:**
```json
{
  "success": true,
  "data": {
    "columns": ["id", "name", "email"],
    "rows": [
      [1, "Alice", "alice@example.com"],
      [2, "Bob", "bob@example.com"]
    ],
    "row_count": 2
  }
}
```

**Error Response:**
```json
{
  "success": false,
  "error": {
    "code": "QUERY_TIMEOUT",
    "message": "Query exceeded 8 second timeout"
  }
}
```

### Export Results as CSV

Download query results in CSV format.

**Request:**
```bash
curl -X POST http://localhost:8080/api/v1/export \
  -H "Content-Type: application/json" \
  -H "X-API-Key: your_secret_key" \
  -d '{
    "query": "SELECT id, name, email FROM users;",
    "limit": 1000
  }' \
  -o users.csv
```

Returns CSV file with header row containing column names.

### Get Database Schema

Retrieve the cached schema information.

**Request:**
```bash
curl http://localhost:8080/api/v1/schema \
  -H "Authorization: Basic $(echo -n 'admin:password' | base64)"
```

**Response:**
```json
{
  "success": true,
  "data": {
    "tables": [
      {
        "name": "users",
        "columns": [
          {
            "name": "id",
            "type": "bigint",
            "nullable": false
          },
          {
            "name": "email",
            "type": "text",
            "nullable": false
          }
        ]
      }
    ]
  }
}
```

### Refresh Schema

Reload schema information from the database.

**Request:**
```bash
curl -X POST http://localhost:8080/api/v1/schema/refresh \
  -H "Content-Type: application/json" \
  -H "X-API-Key: your_secret_key"
```

**Response:**
```json
{
  "success": true,
  "data": {
    "tables_loaded": 15,
    "timestamp": "2025-01-03T10:30:45.123Z"
  }
}
```

### Generate SQL from Natural Language

Convert natural language to SQL using the configured LLM.

**Request:**
```bash
curl -X POST http://localhost:8080/api/v1/generate-sql \
  -H "Content-Type: application/json" \
  -H "X-API-Key: your_secret_key" \
  -d '{
    "question": "Show me all users who signed up in the last 30 days"
  }'
```

**Response:**
```json
{
  "success": true,
  "data": {
    "sql": "SELECT * FROM users WHERE created_at >= NOW() - INTERVAL '30 days';"
  }
}
```

## Security Architecture

WebDbReader implements defense-in-depth security:

### Read-Only Enforcement
- All queries execute within PostgreSQL read-only transactions (`SET TRANSACTION READ ONLY`)
- The database kernel enforces read-only semantics—even if validation is bypassed, writes fail at the DB level
- All transactions use `REPEATABLE READ` isolation to prevent phantom reads

### Query Validation (Secondary Defense)
- Regex-based dangerous keyword detection (INSERT, UPDATE, DELETE, DROP, ALTER, GRANT, etc.)
- System table protection (blocks access to pg_shadow, pg_authid, pg_settings, etc.)
- Information schema privilege view protection
- Only SELECT and CTE (WITH) queries allowed

### Authentication & Authorization
- Required by default (explicit opt-out only)
- Three authentication methods: Basic Auth, API Key (header or Bearer token)
- Constant-time comparison to prevent timing attacks
- Optional public paths (health checks)

### Network Security
- CSRF protection via Content-Type enforcement (`application/json`)
- Request body size limits (default 64 KB)
- Rate limiting (60 req/min global, stricter on LLM endpoint)
- Optional CORS with fine-grained origin control
- HTTP timeout configuration for all phases

### Data Safety
- Schema information cached, only accessible to authenticated users
- Query results row-limited (max 1000 by default, configurable)
- Query timeouts (8s default)
- Graceful error handling (no stack traces in responses)

## How It Works

### On Startup
1. Load configuration from environment variables
2. Connect to PostgreSQL and verify connectivity
3. Introspect database schema (tables, columns, types)
4. Initialize optional LLM provider if configured
5. Set up HTTP server with middleware stack

### On Query Execution
1. User submits SQL via web UI or API
2. Server validates authentication
3. Server validates query (must start with SELECT/WITH, no dangerous keywords)
4. Server opens read-only transaction
5. Server executes query with timeout (8s default)
6. Results are fetched, formatted, and returned
7. Transaction is rolled back (read-only, no side effects)

### On Natural Language Generation (Optional)
1. User submits question in English
2. Server validates authentication and rate limit
3. Server sends question + schema context to LLM
4. LLM generates SQL based on available tables
5. Server returns generated SQL for user review and execution

## Development

### Running Tests

```bash
# Run all tests
go test ./...

# Run tests with coverage
go test -cover ./...

# Run tests for specific package
go test ./internal/query

# Run tests with verbose output
go test -v ./...
```

### Project Structure

```
.
├── main.go                  # Entry point
├── README.md               # This file
├── .env.example            # Example configuration
├── go.mod, go.sum          # Go module files
├── templates/              # HTML templates
│   └── index.html         # Web UI
├── internal/              # Internal packages (not exported)
│   ├── app/              # Application initialization
│   ├── auth/             # Authentication middleware
│   ├── config/           # Configuration loading
│   ├── handlers/         # HTTP request handlers
│   ├── llm/              # LLM integration (OpenAI, Anthropic)
│   ├── logger/           # Structured logging
│   ├── metrics/          # Prometheus metrics
│   ├── middleware/       # HTTP middleware (logging, request IDs)
│   ├── query/            # SQL query execution and validation
│   ├── router/           # HTTP routing and security middleware
│   ├── schema/           # Database schema introspection
│   └── ...
└── api/                   # API specifications (future)
```

### Building for Production

```bash
# Build optimized binary
go build -ldflags="-s -w" -o webdbreader .

# Or with version information
VERSION=$(git describe --tags --always)
go build -ldflags="-s -w -X main.Version=$VERSION" -o webdbreader .
```

## Keyboard Shortcuts

In the web UI:
- `Enter` — Generate SQL from natural language (if LLM configured)
- `Cmd/Ctrl + Enter` — Execute the current query
- `Cmd/Ctrl + K` — Clear the query editor

## Troubleshooting

### Authentication Failures

**Problem**: Getting 401 Unauthorized

Check your authentication configuration:
```bash
# Verify AUTH_USER and AUTH_PASS are set
echo $AUTH_USER
echo $AUTH_PASS

# Or verify API key is set
echo $AUTH_API_KEY

# Test with curl
curl -u admin:password http://localhost:8080/health
```

### Database Connection Issues

**Problem**: "failed to ping database"

```bash
# Verify DB_DSN format
# Should be: postgres://user:password@host:port/dbname?sslmode=disable

# Test connection manually
psql "postgres://user:password@localhost:5432/dbname"

# Check if PostgreSQL is running and accessible
telnet localhost 5432
```

### Query Timeouts

**Problem**: Queries timeout at 8 seconds

Increase the timeout:
```bash
# In .env
QUERY_TIMEOUT=30s
```

### Schema Not Loading

**Problem**: Schema endpoint shows empty tables

Manually refresh:
```bash
curl -X POST http://localhost:8080/api/v1/schema/refresh \
  -H "Content-Type: application/json" \
  -H "Authorization: Basic $(echo -n 'admin:password' | base64)"
```

### LLM Not Working

**Problem**: "LLM not configured" error

```bash
# Verify LLM_API_KEY is set
echo $LLM_API_KEY

# Verify LLM_PROVIDER is valid (openai or anthropic)
echo $LLM_PROVIDER

# Check logs for more details
LOG_LEVEL=debug go run .
```

## Performance Tips

1. **Connection Pool**: Adjust `DB_MAX_OPEN_CONNS` based on concurrent users (default 25)
2. **Query Limits**: Set `QUERY_MAX_LIMIT` conservatively to prevent memory issues
3. **Timeouts**: Use `QUERY_TIMEOUT` to kill long-running queries
4. **Indexes**: Ensure frequently queried columns are indexed
5. **Metrics**: Monitor with Prometheus to identify bottlenecks

## Deployment

### Docker

```dockerfile
FROM golang:1.23-alpine AS builder
WORKDIR /build
COPY . .
RUN go build -o webdbreader .

FROM alpine:latest
RUN apk --no-cache add ca-certificates
COPY --from=builder /build/webdbreader /app/
WORKDIR /app
EXPOSE 8080
CMD ["./webdbreader"]
```

### Kubernetes

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: webdbreader
spec:
  replicas: 2
  template:
    spec:
      containers:
      - name: webdbreader
        image: webdbreader:latest
        ports:
        - containerPort: 8080
        env:
        - name: DB_DSN
          valueFrom:
            secretKeyRef:
              name: webdbreader-secrets
              key: db-dsn
        - name: AUTH_API_KEY
          valueFrom:
            secretKeyRef:
              name: webdbreader-secrets
              key: auth-api-key
        livenessProbe:
          httpGet:
            path: /health
            port: 8080
          initialDelaySeconds: 10
        readinessProbe:
          httpGet:
            path: /ready
            port: 8080
          initialDelaySeconds: 5
```

## License

MIT License. See LICENSE file for details.

## Contributing

Contributions are welcome! Please ensure:
- Code follows the project style
- Tests pass: `go test ./...`
- New features include tests
- Commit messages are clear and descriptive

For major changes, open an issue first to discuss.

## Support

- Issues: [GitHub Issues](https://github.com/JonMunkholm/WebDbReader/issues)
- Discussions: [GitHub Discussions](https://github.com/JonMunkholm/WebDbReader/discussions)
