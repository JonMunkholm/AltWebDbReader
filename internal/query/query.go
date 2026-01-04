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
	// ErrEmptyQuery indicates the query string was empty or whitespace-only.
	ErrEmptyQuery = fmt.Errorf("query is required")

	// ErrNotSelectQuery indicates the query doesn't start with SELECT or WITH.
	ErrNotSelectQuery = fmt.Errorf("only SELECT / CTE queries are allowed")

	// ErrDangerousKeyword indicates the query contains a forbidden SQL keyword.
	// This is a secondary defense; the primary defense is read-only transactions.
	ErrDangerousKeyword = fmt.Errorf("query contains forbidden keyword")

	// ErrSystemTableAccess indicates an attempt to access sensitive PostgreSQL
	// system tables that could expose credentials, configuration, or session data.
	ErrSystemTableAccess = fmt.Errorf("access to system tables containing sensitive data is not permitted")
)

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

// Validate checks that a raw SQL string is a valid SELECT or CTE query.
// It returns the trimmed query on success, or an error describing the problem.
//
// Validation rules:
//   - Query must not be empty
//   - Query must start with SELECT or WITH (case-insensitive)
//   - Query must not contain dangerous keywords (INSERT, UPDATE, DELETE, etc.)
//   - Query must not access sensitive system tables (pg_shadow, pg_authid, pg_settings, etc.)
//
// Note: This is a secondary defense. The primary defense against write operations
// is the read-only transaction used by Execute.
func Validate(raw string) (string, error) {
	query := strings.TrimSpace(raw)
	if query == "" {
		return "", ErrEmptyQuery
	}

	// First-pass filter: must start with SELECT or WITH
	lower := strings.ToLower(query)
	if !strings.HasPrefix(lower, "select") && !strings.HasPrefix(lower, "with") {
		return "", ErrNotSelectQuery
	}

	// Secondary defense: reject queries with dangerous keywords anywhere
	// This catches CTE attacks like: WITH d AS (DELETE FROM users RETURNING *) SELECT * FROM d
	if dangerousKeywords.MatchString(query) {
		return "", ErrDangerousKeyword
	}

	// Block access to sensitive system tables that could expose credentials,
	// configuration, or active session information
	if sensitiveSystemTables.MatchString(query) || sensitiveInfoSchemaViews.MatchString(query) {
		return "", ErrSystemTableAccess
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
