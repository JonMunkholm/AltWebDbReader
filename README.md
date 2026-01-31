# WebDbReader

**Explore your database through a simple web interface — no database tools required.**

WebDbReader gives you a browser-based window into your PostgreSQL database. Write SQL queries or ask questions in plain English, see results instantly, and export to CSV for spreadsheets.

![WebDbReader Interface](docs/screenshot.png)

*Ask a question in plain English, get SQL generated automatically, see results in seconds.*

---

## What Can You Do With This?

| I want to... | How it works |
|--------------|--------------|
| **See what's in my database** | Browse tables, view columns, understand your data structure |
| **Run a query** | Type SQL in the editor, press Cmd+Enter, see results |
| **Ask in plain English** | Type "show me sales tax by month" and get SQL generated for you |
| **Export to Excel/Sheets** | Run any query, click CSV, get a downloadable file |

### Example Questions You Can Ask

With the AI feature enabled, type questions like:

- "How many orders were placed last week?"
- "Show me the top 10 customers by total spend"
- "Which products have never been sold?"
- "Compare this month's revenue to last month"

The AI reads your database structure and writes the SQL for you.

---

## Who Is This For?

- **Analysts** who need quick access to data without waiting for engineering
- **Developers** who want a lightweight query interface during development
- **Teams** who need a shared, secure way to explore a database
- **Anyone** who knows a bit of SQL — or wants AI to write it for them

---

## Security

WebDbReader is **read-only by design**. It cannot modify, delete, or insert data — only SELECT queries are allowed. This makes it safe to give team members access without worrying about accidental changes.

Additional protections:
- Login required (username/password or API key)
- Query timeout limits prevent runaway queries
- Sensitive system tables are blocked
- All queries run in read-only database transactions

---

## Quick Start

### Requirements

- A PostgreSQL database you want to query
- Go 1.23+ installed ([download Go](https://go.dev/dl/))

### Setup

```bash
# 1. Download the code
git clone https://github.com/JonMunkholm/WebDbReader.git
cd WebDbReader

# 2. Create your configuration
cp .env.example .env
```

Edit the `.env` file with your database connection and login credentials:

```env
# Your database connection
DB_DSN=postgres://username:password@localhost:5432/your_database

# Login credentials for the web interface
AUTH_USER=admin
AUTH_PASS=your_password

# Optional: Enable AI-powered queries (requires API key)
LLM_PROVIDER=openai
LLM_API_KEY=sk-your-openai-key
```

```bash
# 3. Start the application
go run .
```

Open [http://localhost:8080](http://localhost:8080) in your browser.

### Building a Binary

```bash
go build -o webdbreader .
./webdbreader
```

---

## Keyboard Shortcuts

| Shortcut | Action |
|----------|--------|
| `Enter` | Generate SQL from plain English |
| `Cmd/Ctrl + Enter` | Run the query |
| `Cmd/Ctrl + K` | Clear the editor |

---

## Configuration

<details>
<summary><strong>Database Settings</strong></summary>

| Variable | Default | Description |
|----------|---------|-------------|
| `DB_DSN` | — | PostgreSQL connection string (required) |
| `DB_MAX_OPEN_CONNS` | `25` | Maximum open connections |
| `DB_MAX_IDLE_CONNS` | `5` | Maximum idle connections |
| `DB_CONN_MAX_LIFETIME` | `5m` | Connection lifetime |

**Connection string format:**
```
postgres://user:password@host:port/database?sslmode=require
```

</details>

<details>
<summary><strong>Authentication</strong></summary>

Choose one method:

**Basic Auth (username/password):**
```env
AUTH_USER=admin
AUTH_PASS=your_secure_password
```

**API Key:**
```env
AUTH_API_KEY=your_secret_api_key
```

**Disable Auth (development only):**
```env
AUTH_DISABLED=true
```

</details>

<details>
<summary><strong>AI Features (Optional)</strong></summary>

**OpenAI:**
```env
LLM_PROVIDER=openai
LLM_API_KEY=sk-your-openai-api-key
LLM_MODEL=gpt-4o
```

**Anthropic:**
```env
LLM_PROVIDER=anthropic
LLM_API_KEY=sk-ant-your-anthropic-api-key
LLM_MODEL=claude-sonnet-4-20250514
```

**OpenRouter (100+ models):**
```env
LLM_PROVIDER=openai
LLM_BASE_URL=https://openrouter.ai/api/v1
LLM_API_KEY=sk-or-your-openrouter-key
LLM_MODEL=anthropic/claude-sonnet-4-20250514
```

</details>

<details>
<summary><strong>Query Limits</strong></summary>

| Variable | Default | Description |
|----------|---------|-------------|
| `QUERY_DEFAULT_LIMIT` | `200` | Default rows returned |
| `QUERY_MAX_LIMIT` | `1000` | Maximum rows allowed |
| `QUERY_TIMEOUT` | `8s` | Query timeout |

</details>

<details>
<summary><strong>All Configuration Options</strong></summary>

See [CONFIG.md](CONFIG.md) for the complete reference with all environment variables.

</details>

---

## Deployment

<details>
<summary><strong>Docker</strong></summary>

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

</details>

<details>
<summary><strong>Kubernetes</strong></summary>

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
        readinessProbe:
          httpGet:
            path: /ready
            port: 8080
```

</details>

---

## API Reference

<details>
<summary><strong>Endpoints</strong></summary>

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/` | Web UI |
| `GET` | `/health` | Health check |
| `GET` | `/metrics` | Prometheus metrics |
| `POST` | `/api/v1/query` | Execute SQL query |
| `POST` | `/api/v1/export` | Export results as CSV |
| `GET` | `/api/v1/schema` | Get database schema |
| `POST` | `/api/v1/generate-sql` | Generate SQL from natural language |

</details>

<details>
<summary><strong>Execute Query</strong></summary>

```bash
curl -X POST http://localhost:8080/api/v1/query \
  -H "Content-Type: application/json" \
  -H "Authorization: Basic $(echo -n 'admin:password' | base64)" \
  -d '{"query": "SELECT * FROM users LIMIT 10"}'
```

**Response:**
```json
{
  "success": true,
  "data": {
    "columns": ["id", "name", "email"],
    "rows": [
      [1, "Alice", "alice@example.com"]
    ]
  },
  "meta": {
    "row_count": 1,
    "query_time_ms": 12.5
  }
}
```

</details>

<details>
<summary><strong>Generate SQL from Natural Language</strong></summary>

```bash
curl -X POST http://localhost:8080/api/v1/generate-sql \
  -H "Content-Type: application/json" \
  -H "X-API-Key: your_api_key" \
  -d '{"prompt": "Show me customers who signed up last month"}'
```

**Response:**
```json
{
  "success": true,
  "data": {
    "sql": "SELECT * FROM customers WHERE created_at >= date_trunc('month', current_date - interval '1 month')"
  }
}
```

</details>

---

## Troubleshooting

<details>
<summary><strong>Common Issues</strong></summary>

**401 Unauthorized**
- Check `AUTH_USER`/`AUTH_PASS` or `AUTH_API_KEY` in your `.env`
- Verify credentials in your request

**Database connection failed**
- Verify `DB_DSN` format: `postgres://user:pass@host:port/dbname`
- Check PostgreSQL is running and accessible
- Test with: `psql "your_connection_string"`

**LLM not working**
- Verify `LLM_API_KEY` is set
- Check `LLM_PROVIDER` is `openai` or `anthropic`
- Enable debug logging: `LOG_LEVEL=debug`

**Query timeout**
- Increase `QUERY_TIMEOUT` (default 8s)
- Add indexes to slow queries
- Check query complexity

</details>

---

## For Developers

- [Architecture Overview](ARCHITECTURE.md) — How the system is designed
- [Contributing Guide](CONTRIBUTING.md) — How to contribute
- [Configuration Reference](CONFIG.md) — All environment variables

### Running Tests

```bash
go test ./...           # Run all tests
go test -cover ./...    # With coverage
go test -v ./...        # Verbose output
```

### Project Structure

```
├── main.go              # Entry point
├── templates/           # HTML templates
│   └── index.html       # Web UI
├── internal/            # Internal packages
│   ├── handlers/        # HTTP request handlers
│   ├── query/           # SQL validation and execution
│   ├── schema/          # Database schema introspection
│   ├── llm/             # AI integration (OpenAI, Anthropic)
│   ├── auth/            # Authentication middleware
│   └── ...
└── docs/                # Documentation assets
```

---

## License

MIT License. See [LICENSE](LICENSE) for details.

## Support

- [GitHub Issues](https://github.com/JonMunkholm/WebDbReader/issues) — Bug reports
- [GitHub Discussions](https://github.com/JonMunkholm/WebDbReader/discussions) — Questions and ideas
