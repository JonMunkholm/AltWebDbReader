// Package query provides read-only SQL query execution for WebDbReader.
//
// This package implements a defense-in-depth approach to ensuring only
// read-only SELECT queries are executed:
//
//   - PRIMARY defense: Read-only database transactions (enforced by PostgreSQL)
//   - SECONDARY defense: Regex-based dangerous keyword detection
//
// The read-only transaction is the authoritative guard. Even if a malicious
// query bypasses the regex filter (e.g., using Unicode tricks or obfuscation),
// the database will reject any write operations.
//
// Usage:
//
//	query, err := query.Validate(userInput)
//	if err != nil {
//	    return err
//	}
//	result, err := query.Execute(ctx, db, query)
//	if err != nil {
//	    return err
//	}
//	defer result.Close()
//
//	for result.Next() {
//	    values, err := result.ScanRow()
//	    // ...
//	}
package query

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Sentinel errors for query validation failures.
var (
	// ErrEmptyQuery indicates the query string was empty or whitespace-only,
	// or contained only SQL comments with no actual statement.
	ErrEmptyQuery = fmt.Errorf("query is required")

	// ErrDangerousKeyword indicates the query contains a forbidden SQL keyword.
	// This is a secondary defense; the primary defense is read-only transactions.
	ErrDangerousKeyword = fmt.Errorf("query contains forbidden keyword")

	// ErrSystemTableAccess indicates an attempt to access sensitive PostgreSQL
	// system tables that could expose credentials, configuration, or session data.
	ErrSystemTableAccess = fmt.Errorf("access to system tables containing sensitive data is not permitted")

	// ErrMultipleStatements indicates the query contains multiple SQL statements.
	// This prevents attacks like "SELECT 1; SET work_mem = '1GB'" which could
	// modify session state even in read-only transactions.
	ErrMultipleStatements = fmt.Errorf("multiple SQL statements are not permitted")
)

// ValidationOptions controls query validation behavior.
// Use DefaultValidationOptions() for secure defaults.
type ValidationOptions struct {
	// BlockDangerousKeywords rejects queries containing INSERT, UPDATE, DELETE, etc.
	// This is a secondary defense; the primary defense is read-only transactions.
	// Default: true
	BlockDangerousKeywords bool

	// BlockSystemTables rejects queries accessing pg_shadow, pg_authid, pg_settings, etc.
	// Set to false if you need to query pg_catalog tables.
	// Default: true
	BlockSystemTables bool
}

// DefaultValidationOptions returns secure default validation options.
// Both dangerous keyword blocking and system table blocking are enabled.
func DefaultValidationOptions() ValidationOptions {
	return ValidationOptions{
		BlockDangerousKeywords: true,
		BlockSystemTables:      true,
	}
}

// dangerousKeywords matches SQL statements that could modify data or schema.
// This is a SECONDARY defense - the PRIMARY defense is read-only transactions.
// Uses word boundaries to avoid false positives (e.g., "deleted_at" column name).
var dangerousKeywords = regexp.MustCompile(`(?i)\b(INSERT|UPDATE|DELETE|DROP|TRUNCATE|ALTER|CREATE|GRANT|REVOKE|COPY|EXECUTE)\b`)

// sensitiveSystemTables matches PostgreSQL system tables that expose sensitive data:
//   - Authentication: pg_shadow (password hashes), pg_authid, pg_auth_members, pg_roles, pg_user, pg_group
//   - Configuration: pg_settings, pg_file_settings, pg_hba_file_rules
//   - Activity/Sessions: pg_stat_activity, pg_stat_replication, pg_stat_ssl, pg_stat_statements
//
// Pattern handles: direct names, schema-qualified (pg_catalog.table), case variations, quoted identifiers.
// Word boundaries prevent false positives on column/table names containing these as substrings.
var sensitiveSystemTables = regexp.MustCompile(`(?i)\b(pg_catalog\s*\.\s*)?(pg_shadow|pg_authid|pg_auth_members|pg_roles|pg_user|pg_group|pg_settings|pg_file_settings|pg_hba_file_rules|pg_stat_activity|pg_stat_replication|pg_stat_ssl|pg_stat_statements|pg_stat_user_functions)\b`)

// sensitiveInfoSchemaViews matches information_schema views that expose privilege information.
// These views reveal database permissions which could aid privilege escalation attacks.
var sensitiveInfoSchemaViews = regexp.MustCompile(`(?i)\binformation_schema\s*\.\s*(role_table_grants|table_privileges|role_column_grants|column_privileges|role_usage_grants|routine_privileges|applicable_roles|enabled_roles|administrable_role_authorizations)\b`)

// containsMultipleStatements detects semicolons at the statement level.
// It returns true if a semicolon is found outside of strings and comments
// that is followed by non-whitespace characters.
//
// This parser handles:
//   - Single-quoted strings: 'text' (with '' escape)
//   - Double-quoted identifiers: "column" (with "" escape)
//   - Dollar-quoted strings: $$text$$ or $tag$text$tag$
//   - Line comments: -- to end of line
//   - Block comments: /* */ (with nesting)
func containsMultipleStatements(query string) bool {
	runes := []rune(query)
	n := len(runes)

	inSingleQuote := false
	inDoubleQuote := false
	inDollarQuote := false
	dollarTag := ""
	inLineComment := false
	inBlockComment := false
	blockCommentDepth := 0

	for i := 0; i < n; i++ {
		ch := runes[i]

		// Handle line comments
		if inLineComment {
			if ch == '\n' {
				inLineComment = false
			}
			continue
		}

		// Handle block comments (with nesting)
		if inBlockComment {
			if i+1 < n && ch == '*' && runes[i+1] == '/' {
				blockCommentDepth--
				if blockCommentDepth == 0 {
					inBlockComment = false
				}
				i++
			} else if i+1 < n && ch == '/' && runes[i+1] == '*' {
				blockCommentDepth++
				i++
			}
			continue
		}

		// Handle dollar-quoted strings
		if inDollarQuote {
			if ch == '$' {
				tagEnd := findDollarTagEnd(runes, i)
				if tagEnd > i {
					foundTag := string(runes[i : tagEnd+1])
					if foundTag == dollarTag {
						inDollarQuote = false
						dollarTag = ""
						i = tagEnd
					}
				}
			}
			continue
		}

		// Handle single-quoted strings
		if inSingleQuote {
			if ch == '\'' {
				if i+1 < n && runes[i+1] == '\'' {
					i++ // Skip escaped quote
				} else {
					inSingleQuote = false
				}
			}
			continue
		}

		// Handle double-quoted identifiers
		if inDoubleQuote {
			if ch == '"' {
				if i+1 < n && runes[i+1] == '"' {
					i++ // Skip escaped quote
				} else {
					inDoubleQuote = false
				}
			}
			continue
		}

		// Not in any quote or comment - look for special sequences

		// Check for line comment start
		if ch == '-' && i+1 < n && runes[i+1] == '-' {
			inLineComment = true
			i++
			continue
		}

		// Check for block comment start
		if ch == '/' && i+1 < n && runes[i+1] == '*' {
			inBlockComment = true
			blockCommentDepth = 1
			i++
			continue
		}

		// Check for dollar-quoted string start
		if ch == '$' {
			tagEnd := findDollarTagEnd(runes, i)
			if tagEnd > i {
				dollarTag = string(runes[i : tagEnd+1])
				inDollarQuote = true
				i = tagEnd
				continue
			}
		}

		// Check for single-quoted string start
		if ch == '\'' {
			inSingleQuote = true
			continue
		}

		// Check for double-quoted identifier start
		if ch == '"' {
			inDoubleQuote = true
			continue
		}

		// Check for semicolon - potential statement separator
		if ch == ';' {
			// Check if followed by non-whitespace (excluding trailing comments)
			j := i + 1
			for j < n {
				c := runes[j]
				// Skip whitespace
				if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
					j++
					continue
				}
				// Skip line comments
				if c == '-' && j+1 < n && runes[j+1] == '-' {
					j += 2
					for j < n && runes[j] != '\n' {
						j++
					}
					if j < n {
						j++ // skip newline
					}
					continue
				}
				// Skip block comments
				if c == '/' && j+1 < n && runes[j+1] == '*' {
					depth := 1
					j += 2
					for j < n && depth > 0 {
						if j+1 < n && runes[j] == '*' && runes[j+1] == '/' {
							depth--
							j += 2
						} else if j+1 < n && runes[j] == '/' && runes[j+1] == '*' {
							depth++
							j += 2
						} else {
							j++
						}
					}
					continue
				}
				// Found non-whitespace, non-comment after semicolon
				return true
			}
			// Semicolon only followed by whitespace/comments (trailing semicolon is OK)
			return false
		}
	}

	return false
}

// skipLeadingCommentsAndWhitespace returns the query with leading whitespace
// and SQL comments removed. This allows validation to see the actual SQL
// statement even when queries begin with comments.
//
// Handles:
//   - Whitespace (spaces, tabs, newlines)
//   - Line comments (-- to end of line)
//   - Block comments (/* */ with nesting support)
func skipLeadingCommentsAndWhitespace(query string) string {
	runes := []rune(query)
	n := len(runes)
	i := 0

	for i < n {
		ch := runes[i]

		// Skip whitespace
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
			i++
			continue
		}

		// Line comment: -- to end of line
		if ch == '-' && i+1 < n && runes[i+1] == '-' {
			i += 2
			for i < n && runes[i] != '\n' {
				i++
			}
			if i < n {
				i++ // skip newline
			}
			continue
		}

		// Block comment: /* */ with nesting
		if ch == '/' && i+1 < n && runes[i+1] == '*' {
			depth := 1
			i += 2
			for i < n && depth > 0 {
				if i+1 < n && runes[i] == '*' && runes[i+1] == '/' {
					depth--
					i += 2
				} else if i+1 < n && runes[i] == '/' && runes[i+1] == '*' {
					depth++
					i += 2
				} else {
					i++
				}
			}
			continue
		}

		// Found start of actual SQL
		break
	}

	return string(runes[i:])
}

// findDollarTagEnd finds the end of a dollar tag starting at position i.
// Returns the index of the closing $ or i if no valid tag found.
// Dollar tags are: $$ or $tag$ where tag is [A-Za-z0-9_]*
func findDollarTagEnd(runes []rune, i int) int {
	n := len(runes)
	if i >= n || runes[i] != '$' {
		return i
	}

	for j := i + 1; j < n; j++ {
		ch := runes[j]
		if ch == '$' {
			return j
		}
		// Valid tag characters: alphanumeric and underscore
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') || ch == '_') {
			return i
		}
	}

	return i
}

// containsDangerousKeyword checks if the query contains dangerous SQL keywords
// (INSERT, UPDATE, DELETE, etc.) outside of string literals and comments.
// This prevents false positives on queries like: WHERE status = 'delete'
func containsDangerousKeyword(query string) bool {
	runes := []rune(query)
	n := len(runes)

	inSingleQuote := false
	inDoubleQuote := false
	inDollarQuote := false
	dollarTag := ""
	inLineComment := false
	inBlockComment := false
	blockCommentDepth := 0

	// Buffer for collecting potential keywords
	var wordBuffer []rune

	isWordChar := func(ch rune) bool {
		return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_'
	}

	checkWord := func() bool {
		if len(wordBuffer) == 0 {
			return false
		}
		word := strings.ToUpper(string(wordBuffer))
		wordBuffer = wordBuffer[:0]
		switch word {
		case "INSERT", "UPDATE", "DELETE", "DROP", "TRUNCATE", "ALTER", "CREATE", "GRANT", "REVOKE", "COPY", "EXECUTE":
			return true
		}
		return false
	}

	for i := 0; i < n; i++ {
		ch := runes[i]

		// Handle line comments
		if inLineComment {
			if ch == '\n' {
				inLineComment = false
			}
			continue
		}

		// Handle block comments (with nesting)
		if inBlockComment {
			if i+1 < n && ch == '*' && runes[i+1] == '/' {
				blockCommentDepth--
				if blockCommentDepth == 0 {
					inBlockComment = false
				}
				i++
			} else if i+1 < n && ch == '/' && runes[i+1] == '*' {
				blockCommentDepth++
				i++
			}
			continue
		}

		// Handle dollar-quoted strings
		if inDollarQuote {
			if ch == '$' {
				tagEnd := findDollarTagEnd(runes, i)
				if tagEnd > i {
					foundTag := string(runes[i : tagEnd+1])
					if foundTag == dollarTag {
						inDollarQuote = false
						dollarTag = ""
						i = tagEnd
					}
				}
			}
			continue
		}

		// Handle single-quoted strings
		if inSingleQuote {
			if ch == '\'' {
				if i+1 < n && runes[i+1] == '\'' {
					i++ // Skip escaped quote
				} else {
					inSingleQuote = false
				}
			}
			continue
		}

		// Handle double-quoted identifiers
		if inDoubleQuote {
			if ch == '"' {
				if i+1 < n && runes[i+1] == '"' {
					i++ // Skip escaped quote
				} else {
					inDoubleQuote = false
				}
			}
			continue
		}

		// Not in any quote or comment - look for special sequences

		// Check for line comment start
		if ch == '-' && i+1 < n && runes[i+1] == '-' {
			if checkWord() {
				return true
			}
			inLineComment = true
			i++
			continue
		}

		// Check for block comment start
		if ch == '/' && i+1 < n && runes[i+1] == '*' {
			if checkWord() {
				return true
			}
			inBlockComment = true
			blockCommentDepth = 1
			i++
			continue
		}

		// Check for dollar-quoted string start
		if ch == '$' {
			if checkWord() {
				return true
			}
			tagEnd := findDollarTagEnd(runes, i)
			if tagEnd > i {
				dollarTag = string(runes[i : tagEnd+1])
				inDollarQuote = true
				i = tagEnd
				continue
			}
		}

		// Check for single-quoted string start
		if ch == '\'' {
			if checkWord() {
				return true
			}
			inSingleQuote = true
			continue
		}

		// Check for double-quoted identifier start
		if ch == '"' {
			if checkWord() {
				return true
			}
			inDoubleQuote = true
			continue
		}

		// Collect word characters
		if isWordChar(ch) {
			wordBuffer = append(wordBuffer, ch)
		} else {
			if checkWord() {
				return true
			}
		}
	}

	// Check final word
	return checkWord()
}

// Validate checks that a raw SQL string is a valid read-only query.
// It returns the trimmed query on success, or an error describing the problem.
//
// This function uses DefaultValidationOptions() which enables all security checks.
// Use ValidateWithOptions for fine-grained control over validation behavior.
//
// Validation rules (with default options):
//   - Query must not be empty (including comment-only queries)
//   - Query must be a single statement (no semicolon followed by another statement)
//   - Query must not contain dangerous keywords (INSERT, UPDATE, DELETE, etc.)
//   - Query must not access sensitive system tables (pg_shadow, pg_authid, pg_settings, etc.)
//
// Note: This is a secondary defense. The primary defense against write operations
// is the read-only transaction used by Execute.
func Validate(raw string) (string, error) {
	return ValidateWithOptions(raw, DefaultValidationOptions())
}

// ValidateWithOptions checks that a raw SQL string is a valid read-only query
// using the specified validation options.
//
// This allows fine-grained control over validation behavior:
//   - Set BlockDangerousKeywords=false to allow INSERT/UPDATE/DELETE keywords
//     (still blocked by read-only transaction)
//   - Set BlockSystemTables=false to allow querying pg_catalog tables
//
// Core validations always applied:
//   - Query must not be empty (including comment-only queries)
//   - Query must be a single statement (no semicolon followed by another statement)
func ValidateWithOptions(raw string, opts ValidationOptions) (string, error) {
	query := strings.TrimSpace(raw)
	if query == "" {
		return "", ErrEmptyQuery
	}

	// Check if query is only comments (no actual statement)
	queryStart := skipLeadingCommentsAndWhitespace(query)
	if queryStart == "" {
		return "", ErrEmptyQuery
	}

	// Reject multiple statements (semicolon followed by non-whitespace/non-comment)
	if containsMultipleStatements(query) {
		return "", ErrMultipleStatements
	}

	// Optional: reject queries with dangerous keywords anywhere
	// This catches CTE attacks like: WITH d AS (DELETE FROM users RETURNING *) SELECT * FROM d
	// Check only outside string literals to avoid false positives on values like 'drop'
	if opts.BlockDangerousKeywords && containsDangerousKeyword(query) {
		return "", ErrDangerousKeyword
	}

	// Optional: block access to sensitive system tables that could expose credentials,
	// configuration, or active session information
	if opts.BlockSystemTables {
		if sensitiveSystemTables.MatchString(query) || sensitiveInfoSchemaViews.MatchString(query) {
			return "", ErrSystemTableAccess
		}
	}

	return query, nil
}

// Result holds the result of executing a SELECT query.
// It wraps sql.Rows and manages the underlying read-only transaction.
//
// The caller must call Close when done iterating results to release
// database resources and rollback the transaction.
type Result struct {
	rows    *sql.Rows
	columns []string
	tx      *sql.Tx // Keep reference to rollback after rows are consumed
}

// Close closes the rows and rolls back the read-only transaction.
// It is safe to call Close multiple times.
func (r *Result) Close() error {
	if r.rows != nil {
		r.rows.Close()
	}
	if r.tx != nil {
		return r.tx.Rollback() // Always rollback - read-only tx
	}
	return nil
}

// Columns returns the column names from the query result.
func (r *Result) Columns() []string {
	return r.columns
}

// Next advances to the next row. Returns false when there are no more rows.
// Check Err after the loop to detect iteration errors.
func (r *Result) Next() bool {
	return r.rows.Next()
}

// Err returns any error that occurred during iteration.
func (r *Result) Err() error {
	return r.rows.Err()
}

// ScanRow scans the current row into a slice of interface{} values.
// Each value is the raw type returned by the database driver.
// Use NormalizeRow to convert values to JSON-friendly types.
func (r *Result) ScanRow() ([]any, error) {
	return scanRow(r.rows, len(r.columns))
}

// Execute runs a query within a read-only transaction.
//
// This is the PRIMARY defense against SQL injection attacks that attempt
// to modify data (e.g., CTE attacks like "WITH d AS (DELETE...) SELECT...").
// PostgreSQL enforces read-only at the database level, making it impossible
// to execute any data-modifying statements within this transaction.
//
// The query should be pre-validated with Validate, though Execute does not
// require this (the database will reject invalid queries anyway).
//
// The caller must call result.Close() when done to release database resources.
func Execute(ctx context.Context, db *sql.DB, query string) (*Result, error) {
	return ExecuteWithArgs(ctx, db, query, nil)
}

// ExecuteWithArgs runs a parameterized query within a read-only transaction.
// This is the same as Execute but accepts query parameters for prepared statements.
//
// Parameters use PostgreSQL-style placeholders ($1, $2, etc.).
// This is used by cursor-based pagination to inject WHERE clause parameters.
//
// The caller must call result.Close() when done to release database resources.
func ExecuteWithArgs(ctx context.Context, db *sql.DB, query string, args []any) (*Result, error) {
	// Begin read-only transaction - PostgreSQL will reject any write operations
	tx, err := db.BeginTx(ctx, &sql.TxOptions{
		ReadOnly:  true,
		Isolation: sql.LevelRepeatableRead,
	})
	if err != nil {
		return nil, fmt.Errorf("begin read-only transaction: %w", err)
	}

	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		tx.Rollback()
		return nil, err
	}

	columns, err := rows.Columns()
	if err != nil {
		rows.Close()
		tx.Rollback()
		return nil, err
	}

	return &Result{rows: rows, columns: columns, tx: tx}, nil
}

// scanRow scans a single row from sql.Rows into a slice of values.
func scanRow(rows *sql.Rows, numCols int) ([]any, error) {
	values := make([]any, numCols)
	ptrs := make([]any, numCols)
	for i := range values {
		ptrs[i] = &values[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return nil, err
	}
	return values, nil
}

// NormalizeRow converts database driver types to JSON-friendly types.
//
// Conversions performed:
//   - []byte -> string
//   - time.Time -> RFC3339Nano string
//   - nil -> nil (unchanged)
//   - other types -> unchanged
//
// This is useful for preparing row data for JSON serialization.
func NormalizeRow(values []any) []any {
	row := make([]any, len(values))
	for i, v := range values {
		row[i] = FormatValue(v)
	}
	return row
}

// FormatValue converts a single database value to a JSON-friendly type.
// This is the core logic used by NormalizeRow.
func FormatValue(v any) any {
	switch val := v.(type) {
	case nil:
		return nil
	case []byte:
		return string(val)
	case time.Time:
		return val.Format(time.RFC3339Nano)
	default:
		return val
	}
}
