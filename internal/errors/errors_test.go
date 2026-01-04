package errors

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

// =============================================================================
// UserError Tests
// =============================================================================

func TestUserError_Error(t *testing.T) {
	tests := []struct {
		name     string
		err      UserError
		expected string
	}{
		{
			name:     "returns message field",
			err:      UserError{Message: "Something went wrong", Code: "ERR_001"},
			expected: "Something went wrong",
		},
		{
			name:     "empty message returns empty string",
			err:      UserError{Message: "", Code: "EMPTY"},
			expected: "",
		},
		{
			name:     "message with code ignored in Error()",
			err:      UserError{Message: "Access denied", Code: "ACCESS_DENIED"},
			expected: "Access denied",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := tt.err.Error()
			if result != tt.expected {
				t.Errorf("UserError.Error() = %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestUserError_ImplementsErrorInterface(t *testing.T) {
	var _ error = UserError{} // Compile-time check
	var _ error = &UserError{}

	err := UserError{Message: "test", Code: "TEST"}
	var genericErr error = err

	if genericErr.Error() != "test" {
		t.Errorf("UserError does not properly implement error interface")
	}
}

// =============================================================================
// SanitizeDBError - Pattern Matching Tests
// =============================================================================

func TestSanitizeDBError_PatternMatching(t *testing.T) {
	tests := []struct {
		name            string
		inputError      error
		expectedMessage string
		expectedCode    string
	}{
		// Syntax errors
		{
			name:            "syntax error - simple",
			inputError:      errors.New("syntax error"),
			expectedMessage: "SQL syntax error in query",
			expectedCode:    "SYNTAX_ERROR",
		},
		{
			name:            "syntax error - with details",
			inputError:      errors.New("pq: syntax error at or near \"SELET\""),
			expectedMessage: "SQL syntax error in query",
			expectedCode:    "SYNTAX_ERROR",
		},

		// Not found errors
		{
			name:            "does not exist - simple",
			inputError:      errors.New("does not exist"),
			expectedMessage: "Referenced table or column not found",
			expectedCode:    "NOT_FOUND",
		},
		{
			name:            "does not exist - table reference",
			inputError:      errors.New("pq: relation \"users\" does not exist"),
			expectedMessage: "Referenced table or column not found",
			expectedCode:    "NOT_FOUND",
		},

		// Permission denied
		{
			name:            "permission denied - simple",
			inputError:      errors.New("permission denied"),
			expectedMessage: "Access denied",
			expectedCode:    "ACCESS_DENIED",
		},
		{
			name:            "permission denied - with table",
			inputError:      errors.New("pq: permission denied for table users"),
			expectedMessage: "Access denied",
			expectedCode:    "ACCESS_DENIED",
		},

		// Read-only transaction
		{
			name:            "read-only transaction - simple",
			inputError:      errors.New("read-only transaction"),
			expectedMessage: "Only SELECT queries are allowed",
			expectedCode:    "READ_ONLY",
		},
		{
			name:            "read-only transaction - postgres format",
			inputError:      errors.New("pq: cannot execute INSERT in a read-only transaction"),
			expectedMessage: "Only SELECT queries are allowed",
			expectedCode:    "READ_ONLY",
		},

		// Connection refused
		{
			name:            "connection refused - simple",
			inputError:      errors.New("connection refused"),
			expectedMessage: "Database temporarily unavailable",
			expectedCode:    "DB_UNAVAILABLE",
		},
		{
			name:            "connection refused - with address",
			inputError:      errors.New("dial tcp 127.0.0.1:5432: connection refused"),
			expectedMessage: "Database temporarily unavailable",
			expectedCode:    "DB_UNAVAILABLE",
		},

		// Timeout errors
		{
			name:            "timeout - simple",
			inputError:      errors.New("timeout"),
			expectedMessage: "Query timed out",
			expectedCode:    "TIMEOUT",
		},
		{
			name:            "timeout - query timeout",
			inputError:      errors.New("pq: canceling statement due to statement timeout"),
			expectedMessage: "Query timed out",
			expectedCode:    "TIMEOUT",
		},
		{
			name:            "deadline - context deadline exceeded",
			inputError:      errors.New("context deadline exceeded"),
			expectedMessage: "Query timed out",
			expectedCode:    "TIMEOUT",
		},

		// Too many connections
		{
			name:            "too many connections - simple",
			inputError:      errors.New("too many connections"),
			expectedMessage: "Server busy, please retry",
			expectedCode:    "BUSY",
		},
		{
			name:            "too many connections - postgres format",
			inputError:      errors.New("pq: sorry, too many clients already"),
			expectedMessage: "Query execution failed",
			expectedCode:    "QUERY_ERROR",
		},
		{
			name:            "too many connections - with limit",
			inputError:      errors.New("pq: too many connections for role \"webapp\""),
			expectedMessage: "Server busy, please retry",
			expectedCode:    "BUSY",
		},

		// Default case
		{
			name:            "unknown error - generic",
			inputError:      errors.New("something unexpected happened"),
			expectedMessage: "Query execution failed",
			expectedCode:    "QUERY_ERROR",
		},
		{
			name:            "unknown error - driver error",
			inputError:      errors.New("pq: unexpected EOF"),
			expectedMessage: "Query execution failed",
			expectedCode:    "QUERY_ERROR",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := SanitizeDBError(tt.inputError)

			if result.Message != tt.expectedMessage {
				t.Errorf("SanitizeDBError().Message = %q, want %q",
					result.Message, tt.expectedMessage)
			}
			if result.Code != tt.expectedCode {
				t.Errorf("SanitizeDBError().Code = %q, want %q",
					result.Code, tt.expectedCode)
			}
		})
	}
}

// =============================================================================
// Information Leakage Prevention Tests
// =============================================================================

func TestSanitizeDBError_NoInformationLeakage(t *testing.T) {
	// These are realistic PostgreSQL error messages containing sensitive details
	sensitiveErrors := []struct {
		name           string
		rawError       string
		sensitiveTerms []string // Terms that must NOT appear in sanitized output
	}{
		{
			name:     "table name in not found error",
			rawError: `pq: relation "secret_internal_table" does not exist`,
			sensitiveTerms: []string{
				"secret_internal_table",
				"relation",
				"pq:",
			},
		},
		{
			name:     "column name in not found error",
			rawError: `pq: column "password_hash" of relation "users" does not exist`,
			sensitiveTerms: []string{
				"password_hash",
				"users",
				"pq:",
				// Note: "column" is intentionally in the sanitized message
			},
		},
		{
			name:     "syntax error with query fragment",
			rawError: `pq: syntax error at or near "SELET" at character 7`,
			sensitiveTerms: []string{
				"SELET",
				"character 7",
				"at or near",
				"pq:",
			},
		},
		{
			name:     "permission denied with table name",
			rawError: `pq: permission denied for table admin_secrets`,
			sensitiveTerms: []string{
				"admin_secrets",
				"pq:",
				// Note: "table" is a generic term - we check for specific table names
			},
		},
		{
			name:     "permission denied with schema",
			rawError: `pq: permission denied for schema internal`,
			sensitiveTerms: []string{
				"internal",
				"schema",
				"pq:",
			},
		},
		{
			name:     "connection string in error",
			rawError: `connection refused: postgres://user:secretpass@db.internal:5432/production`,
			sensitiveTerms: []string{
				"postgres://",
				"user:",
				"secretpass",
				"db.internal",
				"5432",
				"production",
			},
		},
		{
			name:     "internal file path in error",
			rawError: `timeout: error reading /var/lib/postgresql/data/pg_hba.conf`,
			sensitiveTerms: []string{
				"/var/lib/postgresql",
				"pg_hba.conf",
				"data",
			},
		},
		{
			name:     "database version in error",
			rawError: `pq: syntax error in PostgreSQL 14.2 at statement`,
			sensitiveTerms: []string{
				"PostgreSQL 14.2",
				"14.2",
				"statement",
				"pq:",
			},
		},
		{
			name:     "query content in error",
			rawError: `pq: syntax error in query: SELECT * FROM users WHERE ssn = '123-45-6789'`,
			sensitiveTerms: []string{
				"SELECT",
				"FROM users",
				"ssn",
				"123-45-6789",
				"pq:",
			},
		},
		{
			name:     "internal IP address",
			rawError: `connection refused: dial tcp 10.0.0.5:5432: connect: connection refused`,
			sensitiveTerms: []string{
				"10.0.0.5",
				"5432",
				"dial tcp",
			},
		},
		{
			name:     "role name in permission error",
			rawError: `pq: permission denied for role "db_admin" on database "production_db"`,
			sensitiveTerms: []string{
				"db_admin",
				"production_db",
				"role",
				"database",
				"pq:",
			},
		},
		{
			name:     "constraint name in error",
			rawError: `pq: duplicate key value violates unique constraint "users_email_unique"`,
			sensitiveTerms: []string{
				"users_email_unique",
				"duplicate key",
				"constraint",
				"pq:",
			},
		},
	}

	for _, tt := range sensitiveErrors {
		t.Run(tt.name, func(t *testing.T) {
			result := SanitizeDBError(errors.New(tt.rawError))

			// Check that none of the sensitive terms appear in the sanitized message
			for _, term := range tt.sensitiveTerms {
				if strings.Contains(result.Message, term) {
					t.Errorf("Sanitized message contains sensitive term %q: %q",
						term, result.Message)
				}
				if strings.Contains(result.Code, term) {
					t.Errorf("Error code contains sensitive term %q: %q",
						term, result.Code)
				}
			}

			// Verify the result is one of the allowed sanitized messages
			allowedMessages := []string{
				"SQL syntax error in query",
				"Referenced table or column not found",
				"Access denied",
				"Only SELECT queries are allowed",
				"Database temporarily unavailable",
				"Query timed out",
				"Server busy, please retry",
				"Query execution failed",
			}

			found := false
			for _, allowed := range allowedMessages {
				if result.Message == allowed {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("Sanitized message %q is not in allowed list", result.Message)
			}
		})
	}
}

// TestSanitizeDBError_MessageConstancy verifies that sanitized messages are predictable
func TestSanitizeDBError_MessageConstancy(t *testing.T) {
	// Different raw errors with same pattern should produce identical sanitized output
	tests := []struct {
		name     string
		errors   []string
		expected UserError
	}{
		{
			name: "all syntax errors produce same output",
			errors: []string{
				"syntax error",
				"pq: syntax error at position 5",
				"pq: syntax error near DROP TABLE",
				"mysql: syntax error in SQL statement",
			},
			expected: UserError{Message: "SQL syntax error in query", Code: "SYNTAX_ERROR"},
		},
		{
			name: "all not found errors produce same output",
			errors: []string{
				"does not exist",
				`pq: relation "users" does not exist`,
				`pq: column "password" does not exist`,
				`pq: function "get_secrets()" does not exist`,
			},
			expected: UserError{Message: "Referenced table or column not found", Code: "NOT_FOUND"},
		},
		{
			name: "all permission errors produce same output",
			errors: []string{
				"permission denied",
				"pq: permission denied for table users",
				"pq: permission denied for schema public",
				"permission denied: insufficient privileges",
			},
			expected: UserError{Message: "Access denied", Code: "ACCESS_DENIED"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, errStr := range tt.errors {
				result := SanitizeDBError(errors.New(errStr))
				if result.Message != tt.expected.Message {
					t.Errorf("SanitizeDBError(%q).Message = %q, want %q",
						errStr, result.Message, tt.expected.Message)
				}
				if result.Code != tt.expected.Code {
					t.Errorf("SanitizeDBError(%q).Code = %q, want %q",
						errStr, result.Code, tt.expected.Code)
				}
			}
		})
	}
}

// =============================================================================
// Edge Cases
// =============================================================================

func TestSanitizeDBError_EdgeCases(t *testing.T) {
	t.Run("nil error returns empty UserError", func(t *testing.T) {
		result := SanitizeDBError(nil)

		if result.Message != "" {
			t.Errorf("Expected empty message for nil error, got %q", result.Message)
		}
		if result.Code != "" {
			t.Errorf("Expected empty code for nil error, got %q", result.Code)
		}
	})

	t.Run("empty error message", func(t *testing.T) {
		result := SanitizeDBError(errors.New(""))

		// Empty error should fall through to default case
		if result.Message != "Query execution failed" {
			t.Errorf("Expected default message for empty error, got %q", result.Message)
		}
		if result.Code != "QUERY_ERROR" {
			t.Errorf("Expected QUERY_ERROR code for empty error, got %q", result.Code)
		}
	})

	t.Run("very long error message", func(t *testing.T) {
		// Create a very long error message
		longError := "syntax error: " + strings.Repeat("x", 10000)
		result := SanitizeDBError(errors.New(longError))

		// Should still match pattern and return fixed-length sanitized message
		if result.Message != "SQL syntax error in query" {
			t.Errorf("Expected pattern match for long error, got %q", result.Message)
		}
		// Sanitized message should be fixed length, not long
		if len(result.Message) > 100 {
			t.Errorf("Sanitized message too long: %d chars", len(result.Message))
		}
	})

	t.Run("error with special characters", func(t *testing.T) {
		specialChars := []string{
			"syntax error with <script>alert('xss')</script>",
			"does not exist: table `users`; DROP TABLE users;--",
			"permission denied for \"admin\"; password='secret'",
			"timeout: 日本語テスト",
			"connection refused: émoji 🔥",
		}

		for _, errStr := range specialChars {
			result := SanitizeDBError(errors.New(errStr))

			// Should not contain any special characters from input
			if strings.Contains(result.Message, "<script>") {
				t.Errorf("Sanitized message contains script tag: %q", result.Message)
			}
			if strings.Contains(result.Message, "DROP TABLE") {
				t.Errorf("Sanitized message contains SQL injection: %q", result.Message)
			}
			if strings.Contains(result.Message, "password") {
				t.Errorf("Sanitized message contains password: %q", result.Message)
			}
		}
	})

	t.Run("whitespace only error", func(t *testing.T) {
		result := SanitizeDBError(errors.New("   \t\n   "))

		if result.Code != "QUERY_ERROR" {
			t.Errorf("Expected QUERY_ERROR for whitespace error, got %q", result.Code)
		}
	})

	t.Run("error with newlines", func(t *testing.T) {
		multilineErr := "pq: syntax error\nat line 5\ncolumn 10"
		result := SanitizeDBError(errors.New(multilineErr))

		if result.Message != "SQL syntax error in query" {
			t.Errorf("Expected pattern match with newlines, got %q", result.Message)
		}
		// Sanitized message should not contain newlines
		if strings.Contains(result.Message, "\n") {
			t.Errorf("Sanitized message contains newlines: %q", result.Message)
		}
	})
}

// =============================================================================
// Pattern Priority Tests (First Match Wins)
// =============================================================================

func TestSanitizeDBError_PatternPriority(t *testing.T) {
	// When multiple patterns could match, the first one in the switch should win
	tests := []struct {
		name         string
		inputError   error
		expectedCode string
		description  string
	}{
		{
			name:         "syntax error before does not exist",
			inputError:   errors.New("syntax error: column does not exist"),
			expectedCode: "SYNTAX_ERROR",
			description:  "syntax error pattern should match before does not exist",
		},
		{
			name:         "does not exist before permission denied",
			inputError:   errors.New("table does not exist, permission denied"),
			expectedCode: "NOT_FOUND",
			description:  "does not exist should match before permission denied",
		},
		{
			name:         "timeout before deadline in same pattern",
			inputError:   errors.New("timeout: deadline exceeded"),
			expectedCode: "TIMEOUT",
			description:  "both timeout and deadline in message still matches TIMEOUT",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := SanitizeDBError(tt.inputError)

			if result.Code != tt.expectedCode {
				t.Errorf("%s: got code %q, want %q",
					tt.description, result.Code, tt.expectedCode)
			}
		})
	}
}

// =============================================================================
// Case Sensitivity Tests
// =============================================================================

func TestSanitizeDBError_CaseSensitivity(t *testing.T) {
	// The current implementation uses strings.Contains which is case-sensitive
	tests := []struct {
		name         string
		inputError   error
		expectedCode string
	}{
		{
			name:         "lowercase syntax error matches",
			inputError:   errors.New("syntax error"),
			expectedCode: "SYNTAX_ERROR",
		},
		{
			name:         "UPPERCASE SYNTAX ERROR does not match",
			inputError:   errors.New("SYNTAX ERROR"),
			expectedCode: "QUERY_ERROR", // Falls through to default
		},
		{
			name:         "Mixed Case Syntax Error does not match",
			inputError:   errors.New("Syntax Error"),
			expectedCode: "QUERY_ERROR", // Falls through to default
		},
		{
			name:         "lowercase permission denied matches",
			inputError:   errors.New("permission denied"),
			expectedCode: "ACCESS_DENIED",
		},
		{
			name:         "UPPERCASE PERMISSION DENIED does not match",
			inputError:   errors.New("PERMISSION DENIED"),
			expectedCode: "QUERY_ERROR", // Falls through to default
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := SanitizeDBError(tt.inputError)

			if result.Code != tt.expectedCode {
				t.Errorf("SanitizeDBError(%q).Code = %q, want %q",
					tt.inputError.Error(), result.Code, tt.expectedCode)
			}
		})
	}
}

// =============================================================================
// Realistic PostgreSQL Error Messages
// =============================================================================

func TestSanitizeDBError_RealisticPostgresErrors(t *testing.T) {
	// These are actual error message formats from PostgreSQL via lib/pq
	tests := []struct {
		name            string
		pgError         string
		expectedMessage string
		expectedCode    string
	}{
		{
			name:            "relation does not exist",
			pgError:         `pq: relation "public.users" does not exist`,
			expectedMessage: "Referenced table or column not found",
			expectedCode:    "NOT_FOUND",
		},
		{
			name:            "column does not exist",
			pgError:         `pq: column "email_address" of relation "customers" does not exist`,
			expectedMessage: "Referenced table or column not found",
			expectedCode:    "NOT_FOUND",
		},
		{
			name:            "syntax error at position",
			pgError:         `pq: syntax error at or near "SELCT"`,
			expectedMessage: "SQL syntax error in query",
			expectedCode:    "SYNTAX_ERROR",
		},
		{
			name:            "syntax error at end of input",
			pgError:         `pq: syntax error at end of input`,
			expectedMessage: "SQL syntax error in query",
			expectedCode:    "SYNTAX_ERROR",
		},
		{
			name:            "permission denied for table",
			pgError:         `pq: permission denied for table customer_data`,
			expectedMessage: "Access denied",
			expectedCode:    "ACCESS_DENIED",
		},
		{
			name:            "permission denied for sequence",
			pgError:         `pq: permission denied for sequence users_id_seq`,
			expectedMessage: "Access denied",
			expectedCode:    "ACCESS_DENIED",
		},
		{
			name:            "read-only transaction INSERT",
			pgError:         `pq: cannot execute INSERT in a read-only transaction`,
			expectedMessage: "Only SELECT queries are allowed",
			expectedCode:    "READ_ONLY",
		},
		{
			name:            "read-only transaction UPDATE",
			pgError:         `pq: cannot execute UPDATE in a read-only transaction`,
			expectedMessage: "Only SELECT queries are allowed",
			expectedCode:    "READ_ONLY",
		},
		{
			name:            "read-only transaction DELETE",
			pgError:         `pq: cannot execute DELETE in a read-only transaction`,
			expectedMessage: "Only SELECT queries are allowed",
			expectedCode:    "READ_ONLY",
		},
		{
			name:            "read-only transaction DROP",
			pgError:         `pq: cannot execute DROP TABLE in a read-only transaction`,
			expectedMessage: "Only SELECT queries are allowed",
			expectedCode:    "READ_ONLY",
		},
		{
			name:            "statement timeout",
			pgError:         `pq: canceling statement due to statement timeout`,
			expectedMessage: "Query timed out",
			expectedCode:    "TIMEOUT",
		},
		{
			name:            "lock timeout",
			pgError:         `pq: canceling statement due to lock timeout`,
			expectedMessage: "Query timed out",
			expectedCode:    "TIMEOUT",
		},
		{
			name:            "connection refused localhost",
			pgError:         `dial tcp 127.0.0.1:5432: connect: connection refused`,
			expectedMessage: "Database temporarily unavailable",
			expectedCode:    "DB_UNAVAILABLE",
		},
		{
			name:            "connection refused remote",
			pgError:         `dial tcp 10.0.1.5:5432: connect: connection refused`,
			expectedMessage: "Database temporarily unavailable",
			expectedCode:    "DB_UNAVAILABLE",
		},
		{
			name:            "too many connections for role",
			pgError:         `pq: too many connections for role "readonly_user"`,
			expectedMessage: "Server busy, please retry",
			expectedCode:    "BUSY",
		},
		{
			name:            "function does not exist",
			pgError:         `pq: function pg_read_file(unknown) does not exist`,
			expectedMessage: "Referenced table or column not found",
			expectedCode:    "NOT_FOUND",
		},
		{
			name:            "type does not exist",
			pgError:         `pq: type "custom_type" does not exist`,
			expectedMessage: "Referenced table or column not found",
			expectedCode:    "NOT_FOUND",
		},
		{
			name:            "schema does not exist",
			pgError:         `pq: schema "private" does not exist`,
			expectedMessage: "Referenced table or column not found",
			expectedCode:    "NOT_FOUND",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := SanitizeDBError(errors.New(tt.pgError))

			if result.Message != tt.expectedMessage {
				t.Errorf("Postgres error %q:\n  got message:  %q\n  want message: %q",
					tt.pgError, result.Message, tt.expectedMessage)
			}
			if result.Code != tt.expectedCode {
				t.Errorf("Postgres error %q:\n  got code:  %q\n  want code: %q",
					tt.pgError, result.Code, tt.expectedCode)
			}
		})
	}
}

// =============================================================================
// MySQL Error Format Tests (for multi-database support)
// =============================================================================

func TestSanitizeDBError_MySQLErrors(t *testing.T) {
	tests := []struct {
		name            string
		mysqlError      string
		expectedMessage string
		expectedCode    string
	}{
		{
			name:            "MySQL syntax error",
			mysqlError:      `Error 1064: You have an error in your SQL syntax error near 'SELCT'`,
			expectedMessage: "SQL syntax error in query",
			expectedCode:    "SYNTAX_ERROR",
		},
		{
			name:            "MySQL table does not exist",
			mysqlError:      `Error 1146: Table 'mydb.users' does not exist`,
			expectedMessage: "Referenced table or column not found",
			expectedCode:    "NOT_FOUND",
		},
		{
			name:            "MySQL access denied",
			mysqlError:      `Error 1045: Access denied for user 'root'@'localhost'`,
			expectedMessage: "Query execution failed",
			expectedCode:    "QUERY_ERROR", // MySQL format doesn't contain "permission denied"
		},
		{
			name:            "MySQL too many connections",
			mysqlError:      `Error 1040: Too many connections`,
			expectedMessage: "Query execution failed",
			expectedCode:    "QUERY_ERROR", // Case mismatch: "Too" vs "too"
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := SanitizeDBError(errors.New(tt.mysqlError))

			if result.Message != tt.expectedMessage {
				t.Errorf("MySQL error: got message %q, want %q",
					result.Message, tt.expectedMessage)
			}
			if result.Code != tt.expectedCode {
				t.Errorf("MySQL error: got code %q, want %q",
					result.Code, tt.expectedCode)
			}
		})
	}
}

// =============================================================================
// SQLite Error Format Tests
// =============================================================================

func TestSanitizeDBError_SQLiteErrors(t *testing.T) {
	tests := []struct {
		name            string
		sqliteError     string
		expectedMessage string
		expectedCode    string
	}{
		{
			name:            "SQLite syntax error",
			sqliteError:     `near "SELCT": syntax error`,
			expectedMessage: "SQL syntax error in query",
			expectedCode:    "SYNTAX_ERROR",
		},
		{
			name:            "SQLite no such table",
			sqliteError:     `no such table: users`,
			expectedMessage: "Query execution failed",
			expectedCode:    "QUERY_ERROR", // SQLite uses "no such table" not "does not exist"
		},
		{
			name:            "SQLite attempt to write readonly database",
			sqliteError:     `attempt to write a readonly database`,
			expectedMessage: "Query execution failed",
			expectedCode:    "QUERY_ERROR", // SQLite doesn't say "read-only transaction"
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := SanitizeDBError(errors.New(tt.sqliteError))

			if result.Message != tt.expectedMessage {
				t.Errorf("SQLite error: got message %q, want %q",
					result.Message, tt.expectedMessage)
			}
			if result.Code != tt.expectedCode {
				t.Errorf("SQLite error: got code %q, want %q",
					result.Code, tt.expectedCode)
			}
		})
	}
}

// =============================================================================
// Context-Based Errors (Go context package)
// =============================================================================

func TestSanitizeDBError_ContextErrors(t *testing.T) {
	tests := []struct {
		name            string
		contextError    string
		expectedMessage string
		expectedCode    string
	}{
		{
			name:            "context deadline exceeded",
			contextError:    "context deadline exceeded",
			expectedMessage: "Query timed out",
			expectedCode:    "TIMEOUT",
		},
		{
			name:            "context canceled",
			contextError:    "context canceled",
			expectedMessage: "Query execution failed",
			expectedCode:    "QUERY_ERROR",
		},
		{
			name:            "wrapped deadline error",
			contextError:    "query failed: context deadline exceeded",
			expectedMessage: "Query timed out",
			expectedCode:    "TIMEOUT",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := SanitizeDBError(errors.New(tt.contextError))

			if result.Message != tt.expectedMessage {
				t.Errorf("Context error %q: got message %q, want %q",
					tt.contextError, result.Message, tt.expectedMessage)
			}
			if result.Code != tt.expectedCode {
				t.Errorf("Context error %q: got code %q, want %q",
					tt.contextError, result.Code, tt.expectedCode)
			}
		})
	}
}

// =============================================================================
// Security Audit Tests
// =============================================================================

func TestSanitizeDBError_SecurityAudit(t *testing.T) {
	// These tests verify that the sanitization prevents common attack vectors
	t.Run("SQL injection in error message not exposed", func(t *testing.T) {
		maliciousErrors := []string{
			`pq: syntax error near "'; DROP TABLE users; --"`,
			`pq: column "; DELETE FROM users WHERE 1=1" does not exist`,
			`pq: permission denied for table "admin'; INSERT INTO users VALUES(1,'hacker')"`,
		}

		for _, errStr := range maliciousErrors {
			result := SanitizeDBError(errors.New(errStr))

			if strings.Contains(result.Message, "DROP") ||
				strings.Contains(result.Message, "DELETE") ||
				strings.Contains(result.Message, "INSERT") {
				t.Errorf("SQL commands leaked in sanitized message: %q", result.Message)
			}
		}
	})

	t.Run("XSS payloads not reflected", func(t *testing.T) {
		xssPayloads := []string{
			`pq: syntax error near "<script>alert(1)</script>"`,
			`pq: column "<img onerror=alert(1)>" does not exist`,
			`pq: permission denied for "javascript:alert(1)"`,
		}

		for _, errStr := range xssPayloads {
			result := SanitizeDBError(errors.New(errStr))

			if strings.Contains(result.Message, "<script>") ||
				strings.Contains(result.Message, "onerror") ||
				strings.Contains(result.Message, "javascript:") {
				t.Errorf("XSS payload leaked in sanitized message: %q", result.Message)
			}
		}
	})

	t.Run("credentials in connection errors not exposed", func(t *testing.T) {
		credentialErrors := []string{
			`connection refused: postgres://admin:supersecret123@db.prod.internal:5432/maindb`,
			`timeout connecting to mysql://root:password123@10.0.0.5:3306/production`,
			`deadline exceeded: could not connect to host=secret-db.internal user=admin password=hunter2`,
		}

		for _, errStr := range credentialErrors {
			result := SanitizeDBError(errors.New(errStr))

			sensitiveTerms := []string{
				"supersecret123", "password123", "hunter2",
				"admin:", "root:", "user=admin",
				"db.prod.internal", "secret-db.internal",
				"10.0.0.5", "5432", "3306",
			}

			for _, term := range sensitiveTerms {
				if strings.Contains(result.Message, term) {
					t.Errorf("Credential info %q leaked in message: %q", term, result.Message)
				}
			}
		}
	})
}

// =============================================================================
// Benchmark Tests
// =============================================================================

func BenchmarkSanitizeDBError(b *testing.B) {
	testCases := []struct {
		name string
		err  error
	}{
		{"syntax_error", errors.New("pq: syntax error at or near \"SELCT\"")},
		{"not_found", errors.New("pq: relation \"users\" does not exist")},
		{"permission_denied", errors.New("pq: permission denied for table users")},
		{"default_case", errors.New("some unknown error occurred")},
		{"nil_error", nil},
		{"long_error", errors.New("pq: syntax error: " + strings.Repeat("x", 1000))},
	}

	for _, tc := range testCases {
		b.Run(tc.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				_ = SanitizeDBError(tc.err)
			}
		})
	}
}

// =============================================================================
// HTTP Status Code Classification Tests
// =============================================================================

func TestSanitizeDBError_StatusCode_ClientErrors(t *testing.T) {
	// 400 Bad Request - client errors that won't succeed on retry
	tests := []struct {
		name       string
		inputError error
	}{
		// Syntax errors
		{"syntax error - lowercase", errors.New("syntax error")},
		{"syntax error - postgres", errors.New("pq: syntax error at or near \"SELCT\"")},
		{"syntax error - uppercase", errors.New("SYNTAX ERROR near SELECT")},
		{"syntax error - mixed case", errors.New("Syntax Error in query")},

		// Does not exist errors
		{"does not exist - table", errors.New("pq: relation \"users\" does not exist")},
		{"does not exist - column", errors.New("pq: column \"email\" does not exist")},

		// Permission errors
		{"permission denied - postgres", errors.New("pq: permission denied for table users")},
		{"permission denied - uppercase", errors.New("PERMISSION DENIED for schema")},
		{"access denied - mysql style", errors.New("Error 1045: Access denied for user")},

		// Read-only errors
		{"read-only - postgres", errors.New("pq: cannot execute INSERT in a read-only transaction")},
		{"read-only - generic", errors.New("database is read-only")},

		// Constraint violations
		{"violates - unique constraint", errors.New("pq: duplicate key value violates unique constraint")},
		{"violates - foreign key", errors.New("pq: violates foreign key constraint")},
		{"duplicate key - explicit", errors.New("duplicate key error")},
		{"constraint - generic", errors.New("constraint violation")},

		// Invalid input
		{"invalid - data type", errors.New("invalid input syntax for type integer")},
		{"invalid - query", errors.New("invalid query format")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := SanitizeDBError(tt.inputError)
			if result.StatusCode != http.StatusBadRequest {
				t.Errorf("Expected StatusCode %d (Bad Request), got %d for error: %q",
					http.StatusBadRequest, result.StatusCode, tt.inputError.Error())
			}
		})
	}
}

func TestSanitizeDBError_StatusCode_ServiceUnavailable(t *testing.T) {
	// 503 Service Unavailable - transient errors, clients should retry
	tests := []struct {
		name       string
		inputError error
	}{
		// Connection errors
		{"connection refused - localhost", errors.New("dial tcp 127.0.0.1:5432: connection refused")},
		{"connection refused - remote", errors.New("dial tcp 10.0.0.5:5432: connect: connection refused")},
		{"connection reset", errors.New("read: connection reset by peer")},
		{"connection reset - uppercase", errors.New("CONNECTION RESET")},

		// Timeout errors
		{"timeout - simple", errors.New("timeout")},
		{"timeout - query", errors.New("pq: canceling statement due to statement timeout")},
		{"timeout - lock", errors.New("pq: canceling statement due to lock timeout")},
		{"timeout - uppercase", errors.New("TIMEOUT waiting for lock")},
		{"context deadline exceeded", errors.New("context deadline exceeded")},
		{"context canceled", errors.New("context canceled")},
		{"connection timed out", errors.New("dial tcp: connection timed out")},
		{"i/o timeout", errors.New("read: i/o timeout")},

		// Pool exhaustion
		{"too many connections - postgres", errors.New("pq: too many connections for role \"user\"")},
		{"too many connections - uppercase", errors.New("TOO MANY CONNECTIONS")},
		{"too many clients - postgres", errors.New("pq: sorry, too many clients already")},

		// Network errors
		{"network unreachable", errors.New("dial tcp: network is unreachable")},
		{"no route to host", errors.New("dial tcp: no route to host")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := SanitizeDBError(tt.inputError)
			if result.StatusCode != http.StatusServiceUnavailable {
				t.Errorf("Expected StatusCode %d (Service Unavailable), got %d for error: %q",
					http.StatusServiceUnavailable, result.StatusCode, tt.inputError.Error())
			}
		})
	}
}

func TestSanitizeDBError_StatusCode_InternalServerError(t *testing.T) {
	// 500 Internal Server Error - unknown/unexpected errors
	tests := []struct {
		name       string
		inputError error
	}{
		{"unknown error", errors.New("something unexpected happened")},
		{"driver error", errors.New("pq: unexpected EOF")},
		{"internal error", errors.New("internal database error")},
		{"empty error", errors.New("")},
		{"whitespace error", errors.New("   ")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := SanitizeDBError(tt.inputError)
			if result.StatusCode != http.StatusInternalServerError {
				t.Errorf("Expected StatusCode %d (Internal Server Error), got %d for error: %q",
					http.StatusInternalServerError, result.StatusCode, tt.inputError.Error())
			}
		})
	}
}

func TestSanitizeDBError_StatusCode_NilError(t *testing.T) {
	result := SanitizeDBError(nil)
	if result.StatusCode != 0 {
		t.Errorf("Expected StatusCode 0 for nil error, got %d", result.StatusCode)
	}
}

func TestSanitizeDBError_StatusCode_CaseInsensitive(t *testing.T) {
	// Verify that HTTP status classification is case-insensitive
	tests := []struct {
		name           string
		lowerCase      string
		upperCase      string
		expectedStatus int
	}{
		{
			name:           "syntax error",
			lowerCase:      "syntax error",
			upperCase:      "SYNTAX ERROR",
			expectedStatus: http.StatusBadRequest,
		},
		{
			name:           "connection refused",
			lowerCase:      "connection refused",
			upperCase:      "CONNECTION REFUSED",
			expectedStatus: http.StatusServiceUnavailable,
		},
		{
			name:           "timeout",
			lowerCase:      "query timeout",
			upperCase:      "QUERY TIMEOUT",
			expectedStatus: http.StatusServiceUnavailable,
		},
		{
			name:           "permission denied",
			lowerCase:      "permission denied",
			upperCase:      "PERMISSION DENIED",
			expectedStatus: http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lowerResult := SanitizeDBError(errors.New(tt.lowerCase))
			upperResult := SanitizeDBError(errors.New(tt.upperCase))

			if lowerResult.StatusCode != tt.expectedStatus {
				t.Errorf("Lowercase %q: expected status %d, got %d",
					tt.lowerCase, tt.expectedStatus, lowerResult.StatusCode)
			}
			if upperResult.StatusCode != tt.expectedStatus {
				t.Errorf("Uppercase %q: expected status %d, got %d",
					tt.upperCase, tt.expectedStatus, upperResult.StatusCode)
			}
		})
	}
}

func TestSanitizeDBError_StatusCode_ConsistencyWithCode(t *testing.T) {
	// Verify that the status code is semantically consistent with the error code
	tests := []struct {
		inputError     error
		expectedCode   string
		expectedStatus int
	}{
		// Client errors should return 400
		{errors.New("syntax error"), "SYNTAX_ERROR", http.StatusBadRequest},
		{errors.New("does not exist"), "NOT_FOUND", http.StatusBadRequest},
		{errors.New("permission denied"), "ACCESS_DENIED", http.StatusBadRequest},
		{errors.New("read-only transaction"), "READ_ONLY", http.StatusBadRequest},

		// Transient errors should return 503
		{errors.New("connection refused"), "DB_UNAVAILABLE", http.StatusServiceUnavailable},
		{errors.New("timeout"), "TIMEOUT", http.StatusServiceUnavailable},
		{errors.New("too many connections"), "BUSY", http.StatusServiceUnavailable},

		// Unknown errors should return 500
		{errors.New("unknown error xyz"), "QUERY_ERROR", http.StatusInternalServerError},
	}

	for _, tt := range tests {
		t.Run(tt.expectedCode, func(t *testing.T) {
			result := SanitizeDBError(tt.inputError)

			if result.Code != tt.expectedCode {
				t.Errorf("Expected Code %q, got %q", tt.expectedCode, result.Code)
			}
			if result.StatusCode != tt.expectedStatus {
				t.Errorf("Expected StatusCode %d, got %d", tt.expectedStatus, result.StatusCode)
			}
		})
	}
}

func TestSanitizeDBError_StatusCode_RealisticScenarios(t *testing.T) {
	// Test realistic database error scenarios with expected HTTP responses
	scenarios := []struct {
		name           string
		scenario       string
		inputError     error
		expectedStatus int
		description    string
	}{
		{
			name:           "user typo in SQL",
			scenario:       "Client sends malformed query",
			inputError:     errors.New("pq: syntax error at or near \"SELET\""),
			expectedStatus: http.StatusBadRequest,
			description:    "Client should fix their query",
		},
		{
			name:           "table does not exist",
			scenario:       "Client queries non-existent table",
			inputError:     errors.New("pq: relation \"nonexistent\" does not exist"),
			expectedStatus: http.StatusBadRequest,
			description:    "Client should use correct table name",
		},
		{
			name:           "database overloaded",
			scenario:       "Too many concurrent connections",
			inputError:     errors.New("pq: too many connections for role \"webapp\""),
			expectedStatus: http.StatusServiceUnavailable,
			description:    "Client should retry with backoff",
		},
		{
			name:           "database server down",
			scenario:       "Database server is unreachable",
			inputError:     errors.New("dial tcp 10.0.0.5:5432: connection refused"),
			expectedStatus: http.StatusServiceUnavailable,
			description:    "Client should retry later",
		},
		{
			name:           "query takes too long",
			scenario:       "Query exceeds timeout",
			inputError:     errors.New("context deadline exceeded"),
			expectedStatus: http.StatusServiceUnavailable,
			description:    "Client can retry or simplify query",
		},
		{
			name:           "unique constraint violation",
			scenario:       "Client tries to insert duplicate",
			inputError:     errors.New("pq: duplicate key value violates unique constraint \"users_email_key\""),
			expectedStatus: http.StatusBadRequest,
			description:    "Client should use different data",
		},
		{
			name:           "unexpected driver error",
			scenario:       "Unknown database driver error",
			inputError:     errors.New("pq: unexpected EOF"),
			expectedStatus: http.StatusInternalServerError,
			description:    "Server-side investigation needed",
		},
	}

	for _, s := range scenarios {
		t.Run(s.name, func(t *testing.T) {
			result := SanitizeDBError(s.inputError)

			if result.StatusCode != s.expectedStatus {
				t.Errorf("Scenario: %s\nError: %q\nExpected status %d, got %d\nReason: %s",
					s.scenario, s.inputError.Error(), s.expectedStatus, result.StatusCode, s.description)
			}
		})
	}
}
