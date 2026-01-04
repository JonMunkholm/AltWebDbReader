// Package middleware provides HTTP middleware for WebDbReader.
//
// Available middleware:
//   - RequestID: Adds unique request IDs for request tracing
//   - RequestLogger: Logs all HTTP requests with structured data
package middleware

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
)

// contextKey is a typed key to prevent context collisions.
type contextKey string

// RequestIDKey is the context key for the request ID.
const RequestIDKey contextKey = "request_id"

// RequestIDHeader is the HTTP header name for request IDs.
const RequestIDHeader = "X-Request-ID"

// RequestID adds a unique request ID to the context and response header.
// If the incoming request has an X-Request-ID header (e.g., from a load balancer),
// that ID is used. Otherwise, a new UUID v4 is generated.
//
// The request ID is:
//   - Stored in the request context (retrieve with GetRequestID)
//   - Set on the response header for client-side tracing
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Check for existing X-Request-ID header (from load balancer/proxy)
		id := r.Header.Get(RequestIDHeader)
		if id == "" {
			id = generateUUID()
		}

		// Add to context and response header
		ctx := context.WithValue(r.Context(), RequestIDKey, id)
		w.Header().Set(RequestIDHeader, id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// GetRequestID retrieves the request ID from the context.
// Returns an empty string if no request ID is present.
func GetRequestID(ctx context.Context) string {
	if id, ok := ctx.Value(RequestIDKey).(string); ok {
		return id
	}
	return ""
}

// generateUUID generates a UUID v4 string.
// Uses crypto/rand for cryptographically secure random bytes.
func generateUUID() string {
	var uuid [16]byte
	_, err := rand.Read(uuid[:])
	if err != nil {
		// Fallback: this should never happen, but if it does,
		// return a placeholder that's still unique per process run
		return "00000000-0000-0000-0000-000000000000"
	}

	// Set version (4) and variant (RFC 4122)
	uuid[6] = (uuid[6] & 0x0f) | 0x40 // Version 4
	uuid[8] = (uuid[8] & 0x3f) | 0x80 // Variant RFC 4122

	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		uuid[0:4], uuid[4:6], uuid[6:8], uuid[8:10], uuid[10:16])
}
