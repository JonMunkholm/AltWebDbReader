// Package errors provides secure error handling for WebDbReader.
// It sanitizes database errors to prevent information leakage while
// preserving full details in server logs for debugging.
//
// Usage:
//
//	err := db.QueryContext(ctx, query)
//	if err != nil {
//	    userErr := errors.SanitizeDBError(err)
//	    response.Write(w, userErr.StatusCode, response.Err(userErr.Code, userErr.Message))
//	}
//
// Error codes returned include: SYNTAX_ERROR, NOT_FOUND, ACCESS_DENIED, READ_ONLY,
// DB_UNAVAILABLE, TIMEOUT, BUSY, QUERY_ERROR.
//
// HTTP status codes are classified as:
//   - 400 Bad Request: Client errors (syntax, permission, invalid queries)
//   - 503 Service Unavailable: Transient server errors (connection, timeout, busy)
//   - 500 Internal Server Error: Unknown/unexpected errors
package errors

import (
	"log/slog"
	"net/http"
	"strings"
)

// UserError represents a sanitized error safe for client exposure.
// It contains a user-friendly message and an error code for client applications
// to handle specific error types programmatically.
type UserError struct {
	// Message is a safe message that can be shown to the client.
	// It never includes sensitive information like table names or SQL details.
	Message string

	// Code is a machine-readable error classification for client handling.
	// Examples: SYNTAX_ERROR, NOT_FOUND, ACCESS_DENIED, READ_ONLY, DB_UNAVAILABLE, TIMEOUT, BUSY, QUERY_ERROR.
	Code string

	// StatusCode is the appropriate HTTP status code for this error.
	// 400 for client errors, 503 for transient server errors, 500 for unknown errors.
	StatusCode int
}

func (e UserError) Error() string {
	return e.Message
}

// SanitizeDBError converts a raw database error into a user-safe error.
//
// This function examines the database error message and returns a UserError with:
//   - A safe, generic message suitable for client exposure
//   - A code that identifies the error type (for programmatic handling)
//   - An HTTP status code for proper client error handling
//   - The full error logged for debugging and diagnostics
//
// Error classification:
//   - "syntax error" -> SYNTAX_ERROR (invalid SQL)
//   - "does not exist" -> NOT_FOUND (missing table/column)
//   - "permission denied" -> ACCESS_DENIED (insufficient permissions)
//   - "read-only transaction" -> READ_ONLY (write attempt on read-only connection)
//   - "connection refused" -> DB_UNAVAILABLE (database unreachable)
//   - "timeout" or "deadline" -> TIMEOUT (query took too long)
//   - "too many connections" -> BUSY (server overload)
//   - (any other error) -> QUERY_ERROR (generic failure)
//
// HTTP status codes:
//   - 400: Client errors (syntax, permission, not found, read-only, constraint violations)
//   - 503: Transient server errors (connection, timeout, busy) - clients should retry
//   - 500: Unknown/unexpected errors
//
// Security: The original error is logged (for operations teams), but only
// a generic message is returned to the client.
func SanitizeDBError(err error) UserError {
	if err == nil {
		return UserError{}
	}

	errStr := err.Error()

	// Log full error for debugging (includes table names, query details, etc.)
	slog.Error("database error", "error", errStr)

	var message, code string

	// Return sanitized error based on error pattern
	switch {
	case strings.Contains(errStr, "syntax error"):
		message, code = "SQL syntax error in query", "SYNTAX_ERROR"
	case strings.Contains(errStr, "does not exist"):
		message, code = "Referenced table or column not found", "NOT_FOUND"
	case strings.Contains(errStr, "permission denied"):
		message, code = "Access denied", "ACCESS_DENIED"
	case strings.Contains(errStr, "read-only transaction"):
		message, code = "Only SELECT queries are allowed", "READ_ONLY"
	case strings.Contains(errStr, "connection refused"):
		message, code = "Database temporarily unavailable", "DB_UNAVAILABLE"
	case strings.Contains(errStr, "timeout"), strings.Contains(errStr, "deadline"):
		message, code = "Query timed out", "TIMEOUT"
	case strings.Contains(errStr, "too many connections"):
		message, code = "Server busy, please retry", "BUSY"
	default:
		message, code = "Query execution failed", "QUERY_ERROR"
	}

	return UserError{
		Message:    message,
		Code:       code,
		StatusCode: classifyHTTPStatus(err),
	}
}

// classifyHTTPStatus determines the appropriate HTTP status code for a database error.
//
// This classification is independent from the message/code classification and uses
// case-insensitive matching for robustness across different database drivers.
//
// Classification logic:
//   - 503 Service Unavailable: Transient errors that clients should retry
//     (connection issues, timeouts, pool exhaustion)
//   - 400 Bad Request: Client errors that won't succeed on retry
//     (syntax errors, missing objects, permission issues, constraint violations)
//   - 500 Internal Server Error: Unknown errors (fail safe)
func classifyHTTPStatus(err error) int {
	if err == nil {
		return http.StatusOK
	}

	errStr := strings.ToLower(err.Error())

	// 503 Service Unavailable - transient errors, clients should retry
	if strings.Contains(errStr, "connection refused") ||
		strings.Contains(errStr, "connection reset") ||
		strings.Contains(errStr, "timeout") ||
		strings.Contains(errStr, "too many connections") ||
		strings.Contains(errStr, "too many clients") ||
		strings.Contains(errStr, "context deadline exceeded") ||
		strings.Contains(errStr, "context canceled") ||
		strings.Contains(errStr, "connection timed out") ||
		strings.Contains(errStr, "i/o timeout") ||
		strings.Contains(errStr, "network is unreachable") ||
		strings.Contains(errStr, "no route to host") {
		return http.StatusServiceUnavailable
	}

	// 400 Bad Request - client errors, won't succeed on retry
	if strings.Contains(errStr, "syntax error") ||
		strings.Contains(errStr, "does not exist") ||
		strings.Contains(errStr, "permission denied") ||
		strings.Contains(errStr, "access denied") ||
		strings.Contains(errStr, "read-only") ||
		strings.Contains(errStr, "violates") ||
		strings.Contains(errStr, "invalid") ||
		strings.Contains(errStr, "duplicate key") ||
		strings.Contains(errStr, "constraint") {
		return http.StatusBadRequest
	}

	// 500 Internal Server Error - unknown errors
	return http.StatusInternalServerError
}
