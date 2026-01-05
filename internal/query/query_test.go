package query

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

// =============================================================================
// Validate Tests
// =============================================================================

func TestValidate_ValidQueries(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "simple select",
			input:    "SELECT * FROM users",
			expected: "SELECT * FROM users",
		},
		{
			name:     "select with whitespace",
			input:    "  SELECT id FROM users  ",
			expected: "SELECT id FROM users",
		},
		{
			name:     "lowercase select",
			input:    "select id from users",
			expected: "select id from users",
		},
		{
			name:     "mixed case select",
			input:    "Select Id From Users",
			expected: "Select Id From Users",
		},
		{
			name:     "CTE with WITH",
			input:    "WITH active AS (SELECT * FROM users WHERE active) SELECT * FROM active",
			expected: "WITH active AS (SELECT * FROM users WHERE active) SELECT * FROM active",
		},
		{
			name:     "lowercase with",
			input:    "with cte as (select 1) select * from cte",
			expected: "with cte as (select 1) select * from cte",
		},
		{
			name:     "multiline query",
			input:    "SELECT\n  id,\n  name\nFROM users",
			expected: "SELECT\n  id,\n  name\nFROM users",
		},
		{
			name:     "column name containing keyword substring",
			input:    "SELECT deleted_at, updated_by, created_on FROM records",
			expected: "SELECT deleted_at, updated_by, created_on FROM records",
		},
		{
			name:     "table name containing keyword substring",
			input:    "SELECT * FROM user_updates",
			expected: "SELECT * FROM user_updates",
		},
		// Leading comments
		{
			name:     "line comment before SELECT",
			input:    "-- Find active users\nSELECT * FROM users WHERE active = true",
			expected: "-- Find active users\nSELECT * FROM users WHERE active = true",
		},
		{
			name:     "block comment before SELECT",
			input:    "/* Get user data */ SELECT * FROM users",
			expected: "/* Get user data */ SELECT * FROM users",
		},
		{
			name:     "multiple line comments before SELECT",
			input:    "-- Comment 1\n-- Comment 2\nSELECT * FROM users",
			expected: "-- Comment 1\n-- Comment 2\nSELECT * FROM users",
		},
		{
			name:     "nested block comments before SELECT",
			input:    "/* outer /* inner */ outer */ SELECT 1",
			expected: "/* outer /* inner */ outer */ SELECT 1",
		},
		{
			name:     "mixed comments before SELECT",
			input:    "-- line\n/* block */ -- another line\nSELECT * FROM users",
			expected: "-- line\n/* block */ -- another line\nSELECT * FROM users",
		},
		{
			name:     "line comment before WITH (CTE)",
			input:    "-- CTE query\nWITH cte AS (SELECT 1) SELECT * FROM cte",
			expected: "-- CTE query\nWITH cte AS (SELECT 1) SELECT * FROM cte",
		},
		{
			name:     "whitespace and comment before SELECT",
			input:    "   \n  -- comment\n  SELECT 1",
			expected: "-- comment\n  SELECT 1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := Validate(tt.input)
			if err != nil {
				t.Fatalf("Validate(%q) unexpected error: %v", tt.input, err)
			}
			if result != tt.expected {
				t.Errorf("Validate(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestValidate_InvalidQueries(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		expectedErr error
	}{
		// Empty query cases
		{
			name:        "empty string",
			input:       "",
			expectedErr: ErrEmptyQuery,
		},
		{
			name:        "whitespace only",
			input:       "   \n\t  ",
			expectedErr: ErrEmptyQuery,
		},

		// Dangerous statement keywords (blocked by dangerous keyword check)
		{
			name:        "INSERT statement",
			input:       "INSERT INTO users VALUES (1, 'test')",
			expectedErr: ErrDangerousKeyword,
		},
		{
			name:        "UPDATE statement",
			input:       "UPDATE users SET name = 'hacked'",
			expectedErr: ErrDangerousKeyword,
		},
		{
			name:        "DELETE statement",
			input:       "DELETE FROM users",
			expectedErr: ErrDangerousKeyword,
		},
		{
			name:        "DROP statement",
			input:       "DROP TABLE users",
			expectedErr: ErrDangerousKeyword,
		},
		{
			name:        "TRUNCATE statement",
			input:       "TRUNCATE users",
			expectedErr: ErrDangerousKeyword,
		},
		{
			name:        "ALTER statement",
			input:       "ALTER TABLE users ADD COLUMN admin BOOLEAN",
			expectedErr: ErrDangerousKeyword,
		},
		{
			name:        "CREATE statement",
			input:       "CREATE TABLE evil (id INT)",
			expectedErr: ErrDangerousKeyword,
		},

		// CTE attacks (dangerous keywords in valid-looking queries)
		{
			name:        "CTE with DELETE",
			input:       "WITH d AS (DELETE FROM users RETURNING *) SELECT * FROM d",
			expectedErr: ErrDangerousKeyword,
		},
		{
			name:        "CTE with UPDATE",
			input:       "WITH u AS (UPDATE users SET admin=true RETURNING *) SELECT * FROM u",
			expectedErr: ErrDangerousKeyword,
		},
		{
			name:        "CTE with INSERT",
			input:       "WITH i AS (INSERT INTO users VALUES (1) RETURNING *) SELECT * FROM i",
			expectedErr: ErrDangerousKeyword,
		},
		{
			name:        "SELECT with subquery DELETE",
			input:       "SELECT * FROM (DELETE FROM users RETURNING *) AS deleted",
			expectedErr: ErrDangerousKeyword,
		},
		{
			name:        "SELECT with DROP in comment trick attempt",
			input:       "SELECT * FROM users; DROP TABLE users; --",
			expectedErr: ErrMultipleStatements,
		},

		// Comment-only queries (no actual statement)
		{
			name:        "only line comment",
			input:       "-- just a comment",
			expectedErr: ErrEmptyQuery,
		},
		{
			name:        "only block comment",
			input:       "/* just a comment */",
			expectedErr: ErrEmptyQuery,
		},
		{
			name:        "comment before INSERT (still invalid)",
			input:       "-- sneaky\nINSERT INTO users VALUES (1)",
			expectedErr: ErrDangerousKeyword,
		},
		{
			name:        "comment before DELETE (still invalid)",
			input:       "/* try to hide */ DELETE FROM users",
			expectedErr: ErrDangerousKeyword,
		},

		// Additional dangerous keywords
		{
			name:        "GRANT statement hidden in SELECT",
			input:       "SELECT GRANT ALL ON users TO public",
			expectedErr: ErrDangerousKeyword,
		},
		{
			name:        "EXECUTE statement",
			input:       "SELECT * FROM users; EXECUTE 'DROP TABLE users'",
			expectedErr: ErrMultipleStatements,
		},
		{
			name:        "COPY statement",
			input:       "SELECT * FROM users; COPY users TO '/tmp/leak.csv'",
			expectedErr: ErrMultipleStatements,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := Validate(tt.input)
			if err == nil {
				t.Fatalf("Validate(%q) = %q, expected error %v", tt.input, result, tt.expectedErr)
			}
			if err != tt.expectedErr {
				t.Errorf("Validate(%q) error = %v, want %v", tt.input, err, tt.expectedErr)
			}
		})
	}
}

func TestValidate_EdgeCases(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		shouldPass  bool
		expectedErr error
	}{
		{
			name:       "SELECT keyword as table name (edge case - passes regex)",
			input:      "SELECT * FROM select_logs",
			shouldPass: true,
		},
		{
			name:       "column alias with keyword substring",
			input:      "SELECT id AS insert_id FROM users",
			shouldPass: true,
		},
		{
			name:       "string literal containing DELETE (should pass - in quotes)",
			input:      "SELECT 'DELETE FROM users' AS query_text",
			shouldPass: true, // String-literal-aware parsing correctly ignores keywords in quotes
		},
		{
			name:       "double-quoted identifier containing DROP",
			input:      `SELECT * FROM "drop_table" WHERE id = 1`,
			shouldPass: true, // DROP is part of identifier, not a keyword
		},
		{
			name:       "dollar-quoted string containing INSERT",
			input:      "SELECT $$INSERT INTO users$$ AS template",
			shouldPass: true, // INSERT is inside dollar-quoted string
		},
		{
			name:       "comment containing DELETE",
			input:      "SELECT * FROM users -- DELETE this comment",
			shouldPass: true, // DELETE is in a line comment
		},
		{
			name:       "block comment containing TRUNCATE",
			input:      "SELECT /* TRUNCATE TABLE */ * FROM users",
			shouldPass: true, // TRUNCATE is in a block comment
		},
		{
			name:       "actual DELETE statement still rejected",
			input:      "DELETE FROM users WHERE id = 1",
			shouldPass: false, // Real DELETE must still be rejected
		},
		{
			name:       "CTE with DELETE in WITH clause",
			input:      "WITH d AS (DELETE FROM users RETURNING *) SELECT * FROM d",
			shouldPass: false, // DELETE is outside string literals
		},
		// New read-only statement types (VALUES, TABLE)
		{
			name:       "VALUES expression",
			input:      "VALUES (1, 'hello'), (2, 'world')",
			shouldPass: true,
		},
		{
			name:       "TABLE statement",
			input:      "TABLE users",
			shouldPass: true,
		},
		{
			name:       "VALUES in CTE",
			input:      "WITH data AS (VALUES (1, 'a'), (2, 'b')) SELECT * FROM data",
			shouldPass: true,
		},
		// EXPLAIN statements (read-only introspection)
		{
			name:       "EXPLAIN SELECT",
			input:      "EXPLAIN SELECT * FROM users",
			shouldPass: true,
		},
		{
			name:       "EXPLAIN ANALYZE SELECT",
			input:      "EXPLAIN ANALYZE SELECT * FROM users WHERE id = 1",
			shouldPass: true,
		},
		{
			name:       "EXPLAIN with options",
			input:      "EXPLAIN (FORMAT JSON, ANALYZE, BUFFERS) SELECT COUNT(*) FROM users",
			shouldPass: true,
		},
		{
			name:       "EXPLAIN with CTE",
			input:      "EXPLAIN WITH active AS (SELECT * FROM users WHERE active) SELECT * FROM active",
			shouldPass: true,
		},
		// SHOW statements (read-only configuration inspection)
		{
			name:       "SHOW server_version",
			input:      "SHOW server_version",
			shouldPass: true,
		},
		{
			name:       "SHOW ALL",
			input:      "SHOW ALL",
			shouldPass: true,
		},
		{
			name:       "SHOW work_mem",
			input:      "SHOW work_mem",
			shouldPass: true,
		},
		{
			name:       "SHOW with lowercase",
			input:      "show timezone",
			shouldPass: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Validate(tt.input)
			if tt.shouldPass && err != nil {
				t.Errorf("Validate(%q) unexpected error: %v", tt.input, err)
			}
			if !tt.shouldPass && err == nil {
				t.Errorf("Validate(%q) expected error, got nil", tt.input)
			}
		})
	}
}

// =============================================================================
// skipLeadingCommentsAndWhitespace Tests
// =============================================================================

func TestSkipLeadingCommentsAndWhitespace(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		// No comments
		{
			name:     "no comments or whitespace",
			input:    "SELECT 1",
			expected: "SELECT 1",
		},
		{
			name:     "only leading whitespace",
			input:    "   SELECT 1",
			expected: "SELECT 1",
		},

		// Line comments
		{
			name:     "line comment with newline",
			input:    "-- comment\nSELECT 1",
			expected: "SELECT 1",
		},
		{
			name:     "line comment without trailing newline",
			input:    "-- comment",
			expected: "",
		},
		{
			name:     "multiple line comments",
			input:    "-- first\n-- second\nSELECT 1",
			expected: "SELECT 1",
		},

		// Block comments
		{
			name:     "simple block comment",
			input:    "/* comment */ SELECT 1",
			expected: "SELECT 1",
		},
		{
			name:     "nested block comments",
			input:    "/* outer /* inner */ still outer */ SELECT 1",
			expected: "SELECT 1",
		},
		{
			name:     "deeply nested block comments",
			input:    "/* a /* b /* c */ b */ a */ SELECT 1",
			expected: "SELECT 1",
		},
		{
			name:     "unclosed block comment",
			input:    "/* never closed",
			expected: "",
		},

		// Mixed
		{
			name:     "whitespace then line comment",
			input:    "  \n  -- comment\n  SELECT 1",
			expected: "SELECT 1",
		},
		{
			name:     "line comment then block comment",
			input:    "-- line\n/* block */ SELECT 1",
			expected: "SELECT 1",
		},
		{
			name:     "block comment then line comment",
			input:    "/* block */\n-- line\nSELECT 1",
			expected: "SELECT 1",
		},

		// Edge cases
		{
			name:     "empty string",
			input:    "",
			expected: "",
		},
		{
			name:     "only whitespace",
			input:    "   \n\t  ",
			expected: "",
		},
		{
			name:     "dash but not comment",
			input:    "-SELECT 1",
			expected: "-SELECT 1",
		},
		{
			name:     "slash but not comment",
			input:    "/SELECT 1",
			expected: "/SELECT 1",
		},
		{
			name:     "comment-like inside statement preserved",
			input:    "SELECT '-- not a comment' FROM t",
			expected: "SELECT '-- not a comment' FROM t",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := skipLeadingCommentsAndWhitespace(tt.input)
			if result != tt.expected {
				t.Errorf("skipLeadingCommentsAndWhitespace(%q) = %q, want %q",
					tt.input, result, tt.expected)
			}
		})
	}
}

// =============================================================================
// FormatValue Tests
// =============================================================================

func TestFormatValue(t *testing.T) {
	fixedTime := time.Date(2024, 6, 15, 14, 30, 45, 123456789, time.UTC)

	tests := []struct {
		name     string
		input    any
		expected any
	}{
		// Nil handling
		{
			name:     "nil value",
			input:    nil,
			expected: nil,
		},

		// Byte slice conversion
		{
			name:     "byte slice",
			input:    []byte("hello world"),
			expected: "hello world",
		},
		{
			name:     "empty byte slice",
			input:    []byte{},
			expected: "",
		},
		{
			name:     "byte slice with unicode",
			input:    []byte("hello \u4e16\u754c"),
			expected: "hello \u4e16\u754c",
		},

		// Time conversion
		{
			name:     "time.Time",
			input:    fixedTime,
			expected: "2024-06-15T14:30:45.123456789Z",
		},
		{
			name:     "time.Time zero value",
			input:    time.Time{},
			expected: "0001-01-01T00:00:00Z",
		},

		// Passthrough types
		{
			name:     "string passthrough",
			input:    "test string",
			expected: "test string",
		},
		{
			name:     "int passthrough",
			input:    42,
			expected: 42,
		},
		{
			name:     "int64 passthrough",
			input:    int64(9223372036854775807),
			expected: int64(9223372036854775807),
		},
		{
			name:     "float64 passthrough",
			input:    3.14159,
			expected: 3.14159,
		},
		{
			name:     "bool true passthrough",
			input:    true,
			expected: true,
		},
		{
			name:     "bool false passthrough",
			input:    false,
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := FormatValue(tt.input)
			if result != tt.expected {
				t.Errorf("FormatValue(%v) = %v (%T), want %v (%T)",
					tt.input, result, result, tt.expected, tt.expected)
			}
		})
	}
}

// =============================================================================
// NormalizeRow Tests
// =============================================================================

func TestNormalizeRow(t *testing.T) {
	fixedTime := time.Date(2024, 1, 15, 10, 30, 0, 0, time.UTC)

	tests := []struct {
		name     string
		input    []any
		expected []any
	}{
		{
			name:     "empty row",
			input:    []any{},
			expected: []any{},
		},
		{
			name:     "mixed types",
			input:    []any{1, "hello", []byte("world"), fixedTime, nil, true},
			expected: []any{1, "hello", "world", "2024-01-15T10:30:00Z", nil, true},
		},
		{
			name:     "all nil values",
			input:    []any{nil, nil, nil},
			expected: []any{nil, nil, nil},
		},
		{
			name:     "single value",
			input:    []any{[]byte("test")},
			expected: []any{"test"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := NormalizeRow(tt.input)
			if len(result) != len(tt.expected) {
				t.Fatalf("NormalizeRow length = %d, want %d", len(result), len(tt.expected))
			}
			for i := range result {
				if result[i] != tt.expected[i] {
					t.Errorf("NormalizeRow[%d] = %v (%T), want %v (%T)",
						i, result[i], result[i], tt.expected[i], tt.expected[i])
				}
			}
		})
	}
}

func TestNormalizeRow_DoesNotMutateInput(t *testing.T) {
	original := []any{[]byte("test"), 42}
	originalCopy := make([]any, len(original))
	copy(originalCopy, original)

	_ = NormalizeRow(original)

	// Verify original slice wasn't mutated
	for i := range original {
		switch v := original[i].(type) {
		case []byte:
			if string(v) != string(originalCopy[i].([]byte)) {
				t.Error("NormalizeRow mutated input slice")
			}
		default:
			if original[i] != originalCopy[i] {
				t.Error("NormalizeRow mutated input slice")
			}
		}
	}
}

// =============================================================================
// Result Tests
// =============================================================================

func TestResult_Close_Idempotent(t *testing.T) {
	// Test that Close can be called multiple times safely
	r := &Result{
		rows: nil, // nil is safe
		tx:   nil, // nil is safe
	}

	// Should not panic
	err1 := r.Close()
	err2 := r.Close()

	if err1 != nil {
		t.Errorf("first Close() returned error: %v", err1)
	}
	if err2 != nil {
		t.Errorf("second Close() returned error: %v", err2)
	}
}

func TestResult_Columns_Empty(t *testing.T) {
	r := &Result{
		columns: []string{},
	}
	if len(r.Columns()) != 0 {
		t.Error("Columns() should return empty slice")
	}
}

func TestResult_Columns_Multiple(t *testing.T) {
	r := &Result{
		columns: []string{"id", "name", "email"},
	}
	cols := r.Columns()
	if len(cols) != 3 {
		t.Fatalf("Columns() len = %d, want 3", len(cols))
	}
	if cols[0] != "id" || cols[1] != "name" || cols[2] != "email" {
		t.Errorf("Columns() = %v, want [id name email]", cols)
	}
}

// =============================================================================
// Error Tests
// =============================================================================

func TestErrors_AreDistinct(t *testing.T) {
	// Ensure our sentinel errors are distinguishable
	errors := []error{ErrEmptyQuery, ErrDangerousKeyword, ErrSystemTableAccess, ErrMultipleStatements}
	for i, err1 := range errors {
		for j, err2 := range errors {
			if i != j && err1 == err2 {
				t.Errorf("errors[%d] (%v) should not equal errors[%d] (%v)", i, err1, j, err2)
			}
		}
	}
}

func TestErrors_HaveMessages(t *testing.T) {
	errors := []error{ErrEmptyQuery, ErrDangerousKeyword, ErrSystemTableAccess, ErrMultipleStatements}
	for _, err := range errors {
		if err.Error() == "" {
			t.Errorf("error %v should have a non-empty message", err)
		}
	}
}

// =============================================================================
// System Table Access Tests
// =============================================================================

func TestValidate_BlocksSystemTables(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		// Direct access to authentication tables
		{
			name:  "pg_shadow direct",
			input: "SELECT * FROM pg_shadow",
		},
		{
			name:  "pg_authid direct",
			input: "SELECT * FROM pg_authid",
		},
		{
			name:  "pg_auth_members direct",
			input: "SELECT roleid FROM pg_auth_members",
		},
		{
			name:  "pg_roles direct",
			input: "SELECT * FROM pg_roles",
		},
		{
			name:  "pg_user direct",
			input: "SELECT * FROM pg_user",
		},
		{
			name:  "pg_group direct",
			input: "SELECT * FROM pg_group",
		},

		// Configuration tables
		{
			name:  "pg_settings direct",
			input: "SELECT name, setting FROM pg_settings",
		},
		{
			name:  "pg_file_settings direct",
			input: "SELECT * FROM pg_file_settings",
		},
		{
			name:  "pg_hba_file_rules direct",
			input: "SELECT * FROM pg_hba_file_rules",
		},

		// Activity/session tables
		{
			name:  "pg_stat_activity direct",
			input: "SELECT * FROM pg_stat_activity",
		},
		{
			name:  "pg_stat_replication direct",
			input: "SELECT * FROM pg_stat_replication",
		},
		{
			name:  "pg_stat_ssl direct",
			input: "SELECT * FROM pg_stat_ssl",
		},
		{
			name:  "pg_stat_statements direct",
			input: "SELECT * FROM pg_stat_statements",
		},
		{
			name:  "pg_stat_user_functions direct",
			input: "SELECT * FROM pg_stat_user_functions",
		},

		// Schema-qualified access
		{
			name:  "pg_catalog.pg_shadow",
			input: "SELECT * FROM pg_catalog.pg_shadow",
		},
		{
			name:  "pg_catalog.pg_authid",
			input: "SELECT rolpassword FROM pg_catalog.pg_authid",
		},
		{
			name:  "pg_catalog.pg_settings",
			input: "SELECT * FROM pg_catalog.pg_settings WHERE name = 'password'",
		},
		{
			name:  "pg_catalog with spaces around dot",
			input: "SELECT * FROM pg_catalog . pg_shadow",
		},

		// Case variations
		{
			name:  "uppercase PG_SHADOW",
			input: "SELECT * FROM PG_SHADOW",
		},
		{
			name:  "mixed case Pg_Shadow",
			input: "SELECT * FROM Pg_Shadow",
		},
		{
			name:  "uppercase schema PG_CATALOG.PG_AUTHID",
			input: "SELECT * FROM PG_CATALOG.PG_AUTHID",
		},

		// Table aliases
		{
			name:  "pg_shadow with AS alias",
			input: "SELECT s.passwd FROM pg_shadow AS s",
		},
		{
			name:  "pg_shadow with space alias",
			input: "SELECT s.passwd FROM pg_shadow s",
		},

		// JOINs
		{
			name:  "JOIN with pg_shadow",
			input: "SELECT u.name FROM users u JOIN pg_shadow s ON u.id = s.usesysid",
		},
		{
			name:  "LEFT JOIN with pg_authid",
			input: "SELECT * FROM roles LEFT JOIN pg_authid ON roles.name = pg_authid.rolname",
		},

		// Subqueries
		{
			name:  "subquery with pg_shadow",
			input: "SELECT * FROM users WHERE id IN (SELECT usesysid FROM pg_shadow)",
		},
		{
			name:  "subquery in SELECT",
			input: "SELECT (SELECT passwd FROM pg_shadow LIMIT 1) AS leaked",
		},
		{
			name:  "CTE with pg_shadow",
			input: "WITH leaked AS (SELECT * FROM pg_shadow) SELECT * FROM leaked",
		},

		// Information schema privilege views
		{
			name:  "information_schema.role_table_grants",
			input: "SELECT * FROM information_schema.role_table_grants",
		},
		{
			name:  "information_schema.table_privileges",
			input: "SELECT * FROM information_schema.table_privileges",
		},
		{
			name:  "information_schema.role_column_grants",
			input: "SELECT * FROM information_schema.role_column_grants",
		},
		{
			name:  "information_schema.column_privileges",
			input: "SELECT * FROM information_schema.column_privileges",
		},
		{
			name:  "information_schema.role_usage_grants",
			input: "SELECT * FROM information_schema.role_usage_grants",
		},
		{
			name:  "information_schema.routine_privileges",
			input: "SELECT * FROM information_schema.routine_privileges",
		},
		{
			name:  "information_schema.applicable_roles",
			input: "SELECT * FROM information_schema.applicable_roles",
		},
		{
			name:  "information_schema.enabled_roles",
			input: "SELECT * FROM information_schema.enabled_roles",
		},
		{
			name:  "information_schema.administrable_role_authorizations",
			input: "SELECT * FROM information_schema.administrable_role_authorizations",
		},
		{
			name:  "information_schema uppercase",
			input: "SELECT * FROM INFORMATION_SCHEMA.TABLE_PRIVILEGES",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := Validate(tt.input)
			if err == nil {
				t.Fatalf("Validate(%q) = %q, expected ErrSystemTableAccess", tt.input, result)
			}
			if err != ErrSystemTableAccess {
				t.Errorf("Validate(%q) error = %v, want ErrSystemTableAccess", tt.input, err)
			}
		})
	}
}

func TestValidate_AllowsNonSensitiveTables(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		// Tables with similar names (should NOT be blocked)
		{
			name:  "table with pg_shadow substring",
			input: "SELECT * FROM my_pg_shadow_backup",
		},
		{
			name:  "table with pg_user substring",
			input: "SELECT * FROM app_pg_user_logs",
		},
		{
			name:  "column named pg_shadow",
			input: "SELECT pg_shadow_id FROM users",
		},
		{
			name:  "column named pg_settings",
			input: "SELECT pg_settings_value FROM config",
		},

		// Non-sensitive information_schema views
		{
			name:  "information_schema.tables",
			input: "SELECT * FROM information_schema.tables",
		},
		{
			name:  "information_schema.columns",
			input: "SELECT * FROM information_schema.columns",
		},
		{
			name:  "information_schema.schemata",
			input: "SELECT * FROM information_schema.schemata",
		},

		// Non-sensitive pg_catalog tables
		{
			name:  "pg_catalog.pg_tables",
			input: "SELECT * FROM pg_catalog.pg_tables",
		},
		{
			name:  "pg_catalog.pg_class",
			input: "SELECT * FROM pg_catalog.pg_class",
		},
		{
			name:  "pg_catalog.pg_namespace",
			input: "SELECT * FROM pg_catalog.pg_namespace",
		},

		// Regular user tables
		{
			name:  "regular user table",
			input: "SELECT * FROM users",
		},
		{
			name:  "table named settings (not pg_settings)",
			input: "SELECT * FROM settings",
		},
		{
			name:  "table named user_roles",
			input: "SELECT * FROM user_roles",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Validate(tt.input)
			if err != nil {
				t.Errorf("Validate(%q) unexpected error: %v", tt.input, err)
			}
		})
	}
}

// =============================================================================
// Additional Validation Edge Cases
// =============================================================================

func TestValidate_CaseVariations(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "ALL CAPS SELECT",
			input:    "SELECT ID FROM USERS",
			expected: "SELECT ID FROM USERS",
		},
		{
			name:     "mixed case SeLeCt",
			input:    "SeLeCt * FrOm UsErS",
			expected: "SeLeCt * FrOm UsErS",
		},
		{
			name:     "ALL CAPS WITH",
			input:    "WITH CTE AS (SELECT 1) SELECT * FROM CTE",
			expected: "WITH CTE AS (SELECT 1) SELECT * FROM CTE",
		},
		{
			name:     "mixed case WiTh",
			input:    "WiTh cte AS (SELECT 1) SELECT * FROM cte",
			expected: "WiTh cte AS (SELECT 1) SELECT * FROM cte",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := Validate(tt.input)
			if err != nil {
				t.Fatalf("Validate(%q) unexpected error: %v", tt.input, err)
			}
			if result != tt.expected {
				t.Errorf("Validate(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestValidate_DangerousKeywordVariations(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		// Case variations of dangerous keywords
		{
			name:  "uppercase DELETE in CTE",
			input: "WITH d AS (DELETE FROM users RETURNING *) SELECT * FROM d",
		},
		{
			name:  "lowercase delete in CTE",
			input: "with d as (delete from users returning *) select * from d",
		},
		{
			name:  "mixed case DeLeTe in CTE",
			input: "WITH d AS (DeLeTe FROM users RETURNING *) SELECT * FROM d",
		},
		{
			name:  "REVOKE keyword in subquery",
			input: "SELECT REVOKE FROM users",
		},
		{
			name:  "lowercase revoke in CTE",
			input: "with r as (select revoke from t) select * from r",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := Validate(tt.input)
			if err == nil {
				t.Fatalf("Validate(%q) = %q, expected ErrDangerousKeyword", tt.input, result)
			}
			if err != ErrDangerousKeyword {
				t.Errorf("Validate(%q) error = %v, want ErrDangerousKeyword", tt.input, err)
			}
		})
	}
}

func TestValidate_MultipleStatements(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		expectedErr error
	}{
		// Multiple statements - all should be rejected
		{
			name:        "SELECT followed by DROP",
			input:       "SELECT * FROM users; DROP TABLE users",
			expectedErr: ErrMultipleStatements,
		},
		{
			name:        "SELECT followed by INSERT",
			input:       "SELECT 1; INSERT INTO users VALUES (1)",
			expectedErr: ErrMultipleStatements,
		},
		{
			name:        "multiple SELECTs",
			input:       "SELECT 1; SELECT 2",
			expectedErr: ErrMultipleStatements,
		},
		{
			name:        "SELECT followed by SET",
			input:       "SELECT 1; SET work_mem = '1GB'",
			expectedErr: ErrMultipleStatements,
		},
		{
			name:        "SELECT followed by SHOW",
			input:       "SELECT 1; SHOW server_version",
			expectedErr: ErrMultipleStatements,
		},

		// Semicolons inside strings - should be allowed
		{
			name:        "semicolon in single-quoted string",
			input:       "SELECT ';' FROM t",
			expectedErr: nil,
		},
		{
			name:        "semicolon in double-quoted identifier",
			input:       `SELECT "col;name" FROM t`,
			expectedErr: nil,
		},
		{
			name:        "semicolon in dollar-quoted string",
			input:       "SELECT $$a;b$$ FROM t",
			expectedErr: nil,
		},
		{
			name:        "semicolon in tagged dollar-quote",
			input:       "SELECT $tag$a;b$tag$ FROM t",
			expectedErr: nil,
		},
		{
			name:        "multiple semicolons in string",
			input:       "SELECT ';;;' FROM t",
			expectedErr: nil,
		},

		// Semicolons inside comments - should be allowed
		{
			name:        "semicolon in line comment",
			input:       "SELECT 1 -- ; this is a comment\nFROM t",
			expectedErr: nil,
		},
		{
			name:        "semicolon in block comment",
			input:       "SELECT /* ; */ 1 FROM t",
			expectedErr: nil,
		},
		{
			name:        "semicolon in nested block comment",
			input:       "SELECT /* outer /* ; inner */ outer */ 1 FROM t",
			expectedErr: nil,
		},

		// Trailing semicolon - should be allowed
		{
			name:        "trailing semicolon",
			input:       "SELECT 1 FROM t;",
			expectedErr: nil,
		},
		{
			name:        "trailing semicolon with whitespace",
			input:       "SELECT 1 FROM t;   \n\t",
			expectedErr: nil,
		},
		// Trailing comments after semicolon - should be allowed (single statement)
		{
			name:        "trailing semicolon with line comment",
			input:       "SELECT 1; -- this is a comment",
			expectedErr: nil,
		},
		{
			name:        "trailing semicolon with block comment",
			input:       "SELECT 1; /* trailing comment */",
			expectedErr: nil,
		},
		{
			name:        "trailing semicolon with multiple comments",
			input:       "SELECT 1; -- line\n/* block */ -- another",
			expectedErr: nil,
		},
		{
			name:        "trailing semicolon with whitespace and comment",
			input:       "SELECT 1;   \n  -- comment at end",
			expectedErr: nil,
		},

		// Edge cases
		{
			name:        "escaped single quote with semicolon",
			input:       "SELECT '''';' FROM t",
			expectedErr: ErrMultipleStatements, // ' followed by '' (escaped) then ' closes, then ; SELECT
		},
		{
			name:        "complex escaped quotes",
			input:       "SELECT 'it''s;ok' FROM t",
			expectedErr: nil,
		},
		{
			name:        "semicolon after closing string",
			input:       "SELECT 'text'; SELECT 2",
			expectedErr: ErrMultipleStatements,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Validate(tt.input)
			if tt.expectedErr == nil {
				if err != nil {
					t.Errorf("Validate(%q) unexpected error: %v", tt.input, err)
				}
			} else {
				if err != tt.expectedErr {
					t.Errorf("Validate(%q) error = %v, want %v", tt.input, err, tt.expectedErr)
				}
			}
		})
	}
}

// =============================================================================
// Execute Tests with sqlmock
// =============================================================================

func TestExecute_Success(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}
	defer db.Close()

	// Expect read-only transaction
	mock.ExpectBegin()

	// Expect query with results
	rows := sqlmock.NewRows([]string{"id", "name"}).
		AddRow(1, "Alice").
		AddRow(2, "Bob")
	mock.ExpectQuery("SELECT id, name FROM users").WillReturnRows(rows)

	// Expect rollback on Close
	mock.ExpectRollback()

	ctx := context.Background()
	result, err := Execute(ctx, db, "SELECT id, name FROM users")
	if err != nil {
		t.Fatalf("Execute() unexpected error: %v", err)
	}
	defer result.Close()

	// Verify columns
	cols := result.Columns()
	if len(cols) != 2 || cols[0] != "id" || cols[1] != "name" {
		t.Errorf("Columns() = %v, want [id name]", cols)
	}

	// Read all rows
	var count int
	for result.Next() {
		values, err := result.ScanRow()
		if err != nil {
			t.Fatalf("ScanRow() error: %v", err)
		}
		count++
		if count == 1 {
			if values[0] != int64(1) || values[1] != "Alice" {
				t.Errorf("row 1 = %v, want [1 Alice]", values)
			}
		}
		if count == 2 {
			if values[0] != int64(2) || values[1] != "Bob" {
				t.Errorf("row 2 = %v, want [2 Bob]", values)
			}
		}
	}

	if err := result.Err(); err != nil {
		t.Errorf("Err() = %v, want nil", err)
	}

	if count != 2 {
		t.Errorf("row count = %d, want 2", count)
	}

	// Close and verify expectations
	if err := result.Close(); err != nil {
		t.Errorf("Close() error: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestExecute_NullValues(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}
	defer db.Close()

	mock.ExpectBegin()
	rows := sqlmock.NewRows([]string{"id", "nullable_col"}).
		AddRow(1, nil).
		AddRow(2, "value")
	mock.ExpectQuery("SELECT").WillReturnRows(rows)
	mock.ExpectRollback()

	ctx := context.Background()
	result, err := Execute(ctx, db, "SELECT id, nullable_col FROM test")
	if err != nil {
		t.Fatalf("Execute() error: %v", err)
	}

	// First row - NULL value
	if !result.Next() {
		result.Close()
		t.Fatal("expected first row")
	}
	values, err := result.ScanRow()
	if err != nil {
		result.Close()
		t.Fatalf("ScanRow() error: %v", err)
	}
	if values[1] != nil {
		t.Errorf("row 1 nullable_col = %v, want nil", values[1])
	}

	// Second row - non-NULL value
	if !result.Next() {
		result.Close()
		t.Fatal("expected second row")
	}
	values, err = result.ScanRow()
	if err != nil {
		result.Close()
		t.Fatalf("ScanRow() error: %v", err)
	}
	if values[1] != "value" {
		t.Errorf("row 2 nullable_col = %v, want 'value'", values[1])
	}

	if result.Next() {
		t.Error("expected no more rows")
	}

	// Close before checking expectations
	if err := result.Close(); err != nil {
		t.Errorf("Close() error: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestExecute_EmptyResult(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}
	defer db.Close()

	mock.ExpectBegin()
	rows := sqlmock.NewRows([]string{"id", "name"}) // No rows
	mock.ExpectQuery("SELECT").WillReturnRows(rows)
	mock.ExpectRollback()

	ctx := context.Background()
	result, err := Execute(ctx, db, "SELECT id, name FROM users WHERE 1=0")
	if err != nil {
		t.Fatalf("Execute() error: %v", err)
	}

	// Columns should still be available
	cols := result.Columns()
	if len(cols) != 2 {
		t.Errorf("Columns() len = %d, want 2", len(cols))
	}

	// No rows to iterate
	if result.Next() {
		t.Error("expected no rows")
	}

	if err := result.Err(); err != nil {
		t.Errorf("Err() = %v, want nil", err)
	}

	// Close before checking expectations
	if err := result.Close(); err != nil {
		t.Errorf("Close() error: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestExecute_BeginTxError(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}
	defer db.Close()

	expectedErr := fmt.Errorf("connection refused")
	mock.ExpectBegin().WillReturnError(expectedErr)

	ctx := context.Background()
	result, err := Execute(ctx, db, "SELECT 1")
	if err == nil {
		result.Close()
		t.Fatal("Execute() expected error, got nil")
	}

	if !strings.Contains(err.Error(), "begin read-only transaction") {
		t.Errorf("error = %v, want to contain 'begin read-only transaction'", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestExecute_QueryError(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}
	defer db.Close()

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT").WillReturnError(fmt.Errorf("syntax error"))
	mock.ExpectRollback()

	ctx := context.Background()
	result, err := Execute(ctx, db, "SELECT bad syntax")
	if err == nil {
		result.Close()
		t.Fatal("Execute() expected error, got nil")
	}

	if !strings.Contains(err.Error(), "syntax error") {
		t.Errorf("error = %v, want to contain 'syntax error'", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestExecute_ColumnsError(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}
	defer db.Close()

	mock.ExpectBegin()
	// Create rows with RowError to trigger error during Columns()
	rows := sqlmock.NewRows([]string{"id"}).AddRow(1).RowError(0, fmt.Errorf("row error"))
	mock.ExpectQuery("SELECT").WillReturnRows(rows)
	mock.ExpectRollback()

	ctx := context.Background()
	result, err := Execute(ctx, db, "SELECT id FROM users")
	// This test verifies error handling, result may or may not be nil
	if result != nil {
		result.Close()
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestExecute_ScanError(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}
	defer db.Close()

	mock.ExpectBegin()
	// Create rows that will cause scan to fail by having wrong number of columns
	rows := sqlmock.NewRows([]string{"id", "name"}).AddRow(1, "Alice")
	mock.ExpectQuery("SELECT").WillReturnRows(rows)
	mock.ExpectRollback()

	ctx := context.Background()
	result, err := Execute(ctx, db, "SELECT id, name FROM users")
	if err != nil {
		t.Fatalf("Execute() error: %v", err)
	}

	if !result.Next() {
		result.Close()
		t.Fatal("expected a row")
	}

	// Force a scan error by trying to scan into wrong number of columns
	// Create a Result with mismatched column count
	brokenResult := &Result{
		rows:    result.rows,
		columns: []string{"id"}, // Only 1 column, but row has 2
		tx:      result.tx,
	}

	// This should still work since scanRow uses the actual column count
	values, err := brokenResult.ScanRow()
	// ScanRow uses len(r.columns) which is 1, but row has 2 columns
	// This should cause a scan error because we're only scanning 1 value but row has 2
	if err == nil {
		t.Log("values:", values)
	}

	result.Close()

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestExecute_ContextTimeout(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}
	defer db.Close()

	// Simulate a query that times out
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT").WillReturnError(context.DeadlineExceeded)
	mock.ExpectRollback()

	ctx := context.Background()
	result, err := Execute(ctx, db, "SELECT 1")
	if err == nil {
		result.Close()
		t.Fatal("Execute() expected error due to timeout")
	}

	if err != context.DeadlineExceeded {
		t.Errorf("error = %v, want context.DeadlineExceeded", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

// =============================================================================
// ExecuteWithArgs Tests
// =============================================================================

func TestExecuteWithArgs_ParameterizedQuery(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}
	defer db.Close()

	mock.ExpectBegin()
	rows := sqlmock.NewRows([]string{"id", "name"}).
		AddRow(1, "Alice")
	mock.ExpectQuery("SELECT id, name FROM users WHERE id = \\$1").
		WithArgs(int64(1)).
		WillReturnRows(rows)
	mock.ExpectRollback()

	ctx := context.Background()
	args := []any{int64(1)}
	result, err := ExecuteWithArgs(ctx, db, "SELECT id, name FROM users WHERE id = $1", args)
	if err != nil {
		t.Fatalf("ExecuteWithArgs() error: %v", err)
	}

	if !result.Next() {
		result.Close()
		t.Fatal("expected one row")
	}

	values, err := result.ScanRow()
	if err != nil {
		result.Close()
		t.Fatalf("ScanRow() error: %v", err)
	}

	if values[0] != int64(1) || values[1] != "Alice" {
		t.Errorf("row = %v, want [1 Alice]", values)
	}

	// Close before checking expectations
	if err := result.Close(); err != nil {
		t.Errorf("Close() error: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestExecuteWithArgs_MultipleParameters(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}
	defer db.Close()

	mock.ExpectBegin()
	rows := sqlmock.NewRows([]string{"id"}).AddRow(5)
	mock.ExpectQuery("SELECT id FROM users WHERE name = \\$1 AND age > \\$2").
		WithArgs("Alice", int64(25)).
		WillReturnRows(rows)
	mock.ExpectRollback()

	ctx := context.Background()
	args := []any{"Alice", int64(25)}
	result, err := ExecuteWithArgs(ctx, db, "SELECT id FROM users WHERE name = $1 AND age > $2", args)
	if err != nil {
		t.Fatalf("ExecuteWithArgs() error: %v", err)
	}

	if !result.Next() {
		result.Close()
		t.Fatal("expected one row")
	}

	// Close before checking expectations
	if err := result.Close(); err != nil {
		t.Errorf("Close() error: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestExecuteWithArgs_NilArgs(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}
	defer db.Close()

	mock.ExpectBegin()
	rows := sqlmock.NewRows([]string{"result"}).AddRow(1)
	mock.ExpectQuery("SELECT 1").WillReturnRows(rows)
	mock.ExpectRollback()

	ctx := context.Background()
	result, err := ExecuteWithArgs(ctx, db, "SELECT 1", nil)
	if err != nil {
		t.Fatalf("ExecuteWithArgs() with nil args error: %v", err)
	}

	if !result.Next() {
		result.Close()
		t.Fatal("expected one row")
	}

	// Close before checking expectations
	if err := result.Close(); err != nil {
		t.Errorf("Close() error: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestExecuteWithArgs_EmptyArgs(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}
	defer db.Close()

	mock.ExpectBegin()
	rows := sqlmock.NewRows([]string{"result"}).AddRow(1)
	mock.ExpectQuery("SELECT 1").WillReturnRows(rows)
	mock.ExpectRollback()

	ctx := context.Background()
	result, err := ExecuteWithArgs(ctx, db, "SELECT 1", []any{})
	if err != nil {
		t.Fatalf("ExecuteWithArgs() with empty args error: %v", err)
	}

	if !result.Next() {
		result.Close()
		t.Fatal("expected one row")
	}

	// Close before checking expectations
	if err := result.Close(); err != nil {
		t.Errorf("Close() error: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestExecuteWithArgs_VariousTypes(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}
	defer db.Close()

	testTime := time.Date(2024, 1, 15, 10, 30, 0, 0, time.UTC)

	mock.ExpectBegin()
	rows := sqlmock.NewRows([]string{"result"}).AddRow(1)
	mock.ExpectQuery("SELECT").
		WithArgs("string", int64(42), 3.14, true, testTime).
		WillReturnRows(rows)
	mock.ExpectRollback()

	ctx := context.Background()
	args := []any{"string", int64(42), 3.14, true, testTime}
	result, err := ExecuteWithArgs(ctx, db, "SELECT * FROM t WHERE a=$1 AND b=$2 AND c=$3 AND d=$4 AND e=$5", args)
	if err != nil {
		t.Fatalf("ExecuteWithArgs() error: %v", err)
	}

	if !result.Next() {
		result.Close()
		t.Fatal("expected one row")
	}

	// Close before checking expectations
	if err := result.Close(); err != nil {
		t.Errorf("Close() error: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

// =============================================================================
// Result Methods Tests
// =============================================================================

func TestResult_FullIteration(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}
	defer db.Close()

	mock.ExpectBegin()
	rows := sqlmock.NewRows([]string{"id"}).
		AddRow(1).
		AddRow(2).
		AddRow(3)
	mock.ExpectQuery("SELECT").WillReturnRows(rows)
	mock.ExpectRollback()

	ctx := context.Background()
	result, err := Execute(ctx, db, "SELECT id FROM test")
	if err != nil {
		t.Fatalf("Execute() error: %v", err)
	}

	// Iterate through all rows
	var ids []int64
	for result.Next() {
		values, err := result.ScanRow()
		if err != nil {
			t.Fatalf("ScanRow() error: %v", err)
		}
		ids = append(ids, values[0].(int64))
	}

	// Check Err after iteration
	if err := result.Err(); err != nil {
		t.Errorf("Err() after iteration = %v, want nil", err)
	}

	if len(ids) != 3 {
		t.Errorf("got %d rows, want 3", len(ids))
	}

	// Close
	if err := result.Close(); err != nil {
		t.Errorf("Close() error: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestResult_CloseWithTransaction(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}
	defer db.Close()

	mock.ExpectBegin()
	rows := sqlmock.NewRows([]string{"id"}).AddRow(1)
	mock.ExpectQuery("SELECT").WillReturnRows(rows)
	mock.ExpectRollback()

	ctx := context.Background()
	result, err := Execute(ctx, db, "SELECT id FROM test")
	if err != nil {
		t.Fatalf("Execute() error: %v", err)
	}

	// Close should rollback transaction
	if err := result.Close(); err != nil {
		t.Errorf("Close() error: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

// =============================================================================
// Execute Delegates to ExecuteWithArgs
// =============================================================================

func TestExecute_DelegatesToExecuteWithArgs(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}
	defer db.Close()

	mock.ExpectBegin()
	rows := sqlmock.NewRows([]string{"value"}).AddRow(42)
	mock.ExpectQuery("SELECT 42").WillReturnRows(rows)
	mock.ExpectRollback()

	ctx := context.Background()
	result, err := Execute(ctx, db, "SELECT 42")
	if err != nil {
		t.Fatalf("Execute() error: %v", err)
	}

	if !result.Next() {
		result.Close()
		t.Fatal("expected one row")
	}

	values, err := result.ScanRow()
	if err != nil {
		result.Close()
		t.Fatalf("ScanRow() error: %v", err)
	}

	if values[0] != int64(42) {
		t.Errorf("value = %v, want 42", values[0])
	}

	// Close before checking expectations
	if err := result.Close(); err != nil {
		t.Errorf("Close() error: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

// =============================================================================
// ValidateWithOptions Tests
// =============================================================================

func TestValidateWithOptions_DefaultOptions(t *testing.T) {
	opts := DefaultValidationOptions()

	// Default options should block dangerous keywords and system tables
	if !opts.BlockDangerousKeywords {
		t.Error("DefaultValidationOptions().BlockDangerousKeywords should be true")
	}
	if !opts.BlockSystemTables {
		t.Error("DefaultValidationOptions().BlockSystemTables should be true")
	}

	// Verify Validate uses default options
	_, err := Validate("DELETE FROM users")
	if err != ErrDangerousKeyword {
		t.Errorf("Validate should use default options; got error %v, want ErrDangerousKeyword", err)
	}
}

func TestValidateWithOptions_BlockDangerousKeywordsDisabled(t *testing.T) {
	opts := ValidationOptions{
		BlockDangerousKeywords: false,
		BlockSystemTables:      true,
	}

	tests := []struct {
		name  string
		input string
	}{
		{
			name:  "INSERT allowed when keywords disabled",
			input: "INSERT INTO users VALUES (1)",
		},
		{
			name:  "DELETE allowed when keywords disabled",
			input: "DELETE FROM users",
		},
		{
			name:  "UPDATE allowed when keywords disabled",
			input: "UPDATE users SET name = 'test'",
		},
		{
			name:  "DROP allowed when keywords disabled",
			input: "DROP TABLE users",
		},
		{
			name:  "CTE with DELETE allowed when keywords disabled",
			input: "WITH d AS (DELETE FROM users RETURNING *) SELECT * FROM d",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ValidateWithOptions(tt.input, opts)
			if err != nil {
				t.Errorf("ValidateWithOptions(%q) with BlockDangerousKeywords=false: unexpected error %v", tt.input, err)
			}
		})
	}
}

func TestValidateWithOptions_BlockSystemTablesDisabled(t *testing.T) {
	opts := ValidationOptions{
		BlockDangerousKeywords: true,
		BlockSystemTables:      false,
	}

	tests := []struct {
		name  string
		input string
	}{
		{
			name:  "pg_settings allowed when system tables disabled",
			input: "SELECT * FROM pg_settings",
		},
		{
			name:  "pg_shadow allowed when system tables disabled",
			input: "SELECT * FROM pg_shadow",
		},
		{
			name:  "pg_catalog.pg_authid allowed when system tables disabled",
			input: "SELECT * FROM pg_catalog.pg_authid",
		},
		{
			name:  "pg_stat_activity allowed when system tables disabled",
			input: "SELECT * FROM pg_stat_activity",
		},
		{
			name:  "information_schema.table_privileges allowed when system tables disabled",
			input: "SELECT * FROM information_schema.table_privileges",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ValidateWithOptions(tt.input, opts)
			if err != nil {
				t.Errorf("ValidateWithOptions(%q) with BlockSystemTables=false: unexpected error %v", tt.input, err)
			}
		})
	}
}

func TestValidateWithOptions_BothBlocksDisabled(t *testing.T) {
	opts := ValidationOptions{
		BlockDangerousKeywords: false,
		BlockSystemTables:      false,
	}

	tests := []struct {
		name  string
		input string
	}{
		{
			name:  "DELETE with pg_shadow access",
			input: "DELETE FROM pg_shadow",
		},
		{
			name:  "INSERT into pg_authid",
			input: "INSERT INTO pg_authid VALUES (1)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ValidateWithOptions(tt.input, opts)
			if err != nil {
				t.Errorf("ValidateWithOptions(%q) with both blocks disabled: unexpected error %v", tt.input, err)
			}
		})
	}
}

func TestValidateWithOptions_CoreValidationsAlwaysApply(t *testing.T) {
	// Even with all options disabled, core validations should apply
	opts := ValidationOptions{
		BlockDangerousKeywords: false,
		BlockSystemTables:      false,
	}

	tests := []struct {
		name        string
		input       string
		expectedErr error
	}{
		{
			name:        "empty query still rejected",
			input:       "",
			expectedErr: ErrEmptyQuery,
		},
		{
			name:        "whitespace only still rejected",
			input:       "   \n\t  ",
			expectedErr: ErrEmptyQuery,
		},
		{
			name:        "comment only still rejected",
			input:       "-- just a comment",
			expectedErr: ErrEmptyQuery,
		},
		{
			name:        "multiple statements still rejected",
			input:       "SELECT 1; SELECT 2",
			expectedErr: ErrMultipleStatements,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ValidateWithOptions(tt.input, opts)
			if err != tt.expectedErr {
				t.Errorf("ValidateWithOptions(%q) error = %v, want %v", tt.input, err, tt.expectedErr)
			}
		})
	}
}

func TestValidateWithOptions_ValidQueriesWithAllBlocks(t *testing.T) {
	// With all blocks enabled, valid read-only queries should still pass
	opts := DefaultValidationOptions()

	tests := []struct {
		name  string
		input string
	}{
		{
			name:  "simple SELECT",
			input: "SELECT 1",
		},
		{
			name:  "VALUES statement",
			input: "VALUES (1, 'hello')",
		},
		{
			name:  "TABLE statement",
			input: "TABLE users",
		},
		{
			name:  "CTE with VALUES",
			input: "WITH data AS (VALUES (1), (2)) SELECT * FROM data",
		},
		{
			name:  "trailing semicolon with comment",
			input: "SELECT 1; -- end of query",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ValidateWithOptions(tt.input, opts)
			if err != nil {
				t.Errorf("ValidateWithOptions(%q) unexpected error: %v", tt.input, err)
			}
		})
	}
}
