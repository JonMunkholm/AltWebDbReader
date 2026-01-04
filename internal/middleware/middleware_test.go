package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// uuidRegex validates UUID v4 format
var uuidRegex = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// ----------------------------------------------------------------------------
// Request ID Middleware Tests
// ----------------------------------------------------------------------------

func TestRequestID_GeneratesUUID(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := GetRequestID(r.Context())
		if id == "" {
			t.Error("expected request ID in context, got empty string")
		}
		if !uuidRegex.MatchString(id) {
			t.Errorf("request ID %q does not match UUID v4 format", id)
		}
		w.WriteHeader(http.StatusOK)
	})

	middleware := RequestID(handler)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rr := httptest.NewRecorder()

	middleware.ServeHTTP(rr, req)

	// Check response header
	responseID := rr.Header().Get(RequestIDHeader)
	if responseID == "" {
		t.Error("expected X-Request-ID header in response")
	}
	if !uuidRegex.MatchString(responseID) {
		t.Errorf("response header X-Request-ID %q does not match UUID v4 format", responseID)
	}
}

func TestRequestID_PropagatesToContext(t *testing.T) {
	var capturedID string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedID = GetRequestID(r.Context())
		w.WriteHeader(http.StatusOK)
	})

	middleware := RequestID(handler)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rr := httptest.NewRecorder()

	middleware.ServeHTTP(rr, req)

	// Context ID should match response header
	responseID := rr.Header().Get(RequestIDHeader)
	if capturedID != responseID {
		t.Errorf("context ID %q != response header ID %q", capturedID, responseID)
	}
}

func TestRequestID_PreservesExistingHeader(t *testing.T) {
	existingID := "upstream-trace-id-12345"

	var capturedID string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedID = GetRequestID(r.Context())
		w.WriteHeader(http.StatusOK)
	})

	middleware := RequestID(handler)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(RequestIDHeader, existingID)
	rr := httptest.NewRecorder()

	middleware.ServeHTTP(rr, req)

	// Should preserve upstream ID
	if capturedID != existingID {
		t.Errorf("expected preserved ID %q, got %q", existingID, capturedID)
	}

	responseID := rr.Header().Get(RequestIDHeader)
	if responseID != existingID {
		t.Errorf("response header should preserve ID: got %q, want %q", responseID, existingID)
	}
}

func TestRequestID_UniquePerRequest(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	middleware := RequestID(handler)

	ids := make(map[string]bool)
	for i := 0; i < 100; i++ {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rr := httptest.NewRecorder()

		middleware.ServeHTTP(rr, req)

		id := rr.Header().Get(RequestIDHeader)
		if ids[id] {
			t.Errorf("duplicate request ID generated: %s", id)
		}
		ids[id] = true
	}
}

func TestGetRequestID_MissingContext(t *testing.T) {
	// Empty context should return empty string
	id := GetRequestID(context.Background())
	if id != "" {
		t.Errorf("expected empty string for missing context, got %q", id)
	}
}

func TestGetRequestID_WrongType(t *testing.T) {
	// Wrong type in context should return empty string
	ctx := context.WithValue(context.Background(), RequestIDKey, 12345)
	id := GetRequestID(ctx)
	if id != "" {
		t.Errorf("expected empty string for wrong type, got %q", id)
	}
}

func TestGenerateUUID_Format(t *testing.T) {
	for i := 0; i < 100; i++ {
		uuid := generateUUID()

		// Check format: 8-4-4-4-12
		parts := strings.Split(uuid, "-")
		if len(parts) != 5 {
			t.Errorf("UUID %q should have 5 parts, got %d", uuid, len(parts))
			continue
		}

		expectedLengths := []int{8, 4, 4, 4, 12}
		for j, part := range parts {
			if len(part) != expectedLengths[j] {
				t.Errorf("UUID part %d should be %d chars, got %d", j, expectedLengths[j], len(part))
			}
		}

		// Check version (4) - 13th character should be '4'
		if uuid[14] != '4' {
			t.Errorf("UUID %q should have version 4 at position 14", uuid)
		}

		// Check variant (RFC 4122) - 19th character should be 8, 9, a, or b
		variant := uuid[19]
		if variant != '8' && variant != '9' && variant != 'a' && variant != 'b' {
			t.Errorf("UUID %q should have variant [89ab] at position 19, got %c", uuid, variant)
		}
	}
}

// ----------------------------------------------------------------------------
// Response Writer Wrapper Tests
// ----------------------------------------------------------------------------

func TestResponseWriter_CapturesStatus(t *testing.T) {
	tests := []struct {
		name   string
		status int
	}{
		{"200 OK", http.StatusOK},
		{"201 Created", http.StatusCreated},
		{"204 No Content", http.StatusNoContent},
		{"400 Bad Request", http.StatusBadRequest},
		{"401 Unauthorized", http.StatusUnauthorized},
		{"403 Forbidden", http.StatusForbidden},
		{"404 Not Found", http.StatusNotFound},
		{"500 Internal Server Error", http.StatusInternalServerError},
		{"502 Bad Gateway", http.StatusBadGateway},
		{"503 Service Unavailable", http.StatusServiceUnavailable},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			wrapped := &responseWriter{ResponseWriter: rr, status: http.StatusOK}

			wrapped.WriteHeader(tt.status)

			if wrapped.status != tt.status {
				t.Errorf("captured status = %d, want %d", wrapped.status, tt.status)
			}
			if rr.Code != tt.status {
				t.Errorf("underlying status = %d, want %d", rr.Code, tt.status)
			}
		})
	}
}

func TestResponseWriter_CapturesBytes(t *testing.T) {
	rr := httptest.NewRecorder()
	wrapped := &responseWriter{ResponseWriter: rr, status: http.StatusOK}

	data := []byte("Hello, World!")
	n, err := wrapped.Write(data)

	if err != nil {
		t.Errorf("Write error: %v", err)
	}
	if n != len(data) {
		t.Errorf("Write returned %d bytes, want %d", n, len(data))
	}
	if wrapped.written != int64(len(data)) {
		t.Errorf("written = %d, want %d", wrapped.written, len(data))
	}
}

func TestResponseWriter_MultipleWrites(t *testing.T) {
	rr := httptest.NewRecorder()
	wrapped := &responseWriter{ResponseWriter: rr, status: http.StatusOK}

	wrapped.Write([]byte("Hello"))
	wrapped.Write([]byte(", "))
	wrapped.Write([]byte("World!"))

	expected := int64(len("Hello") + len(", ") + len("World!"))
	if wrapped.written != expected {
		t.Errorf("written = %d, want %d", wrapped.written, expected)
	}
}

func TestResponseWriter_WriteImplicitStatus(t *testing.T) {
	rr := httptest.NewRecorder()
	wrapped := &responseWriter{ResponseWriter: rr, status: http.StatusOK}

	// Write without explicit WriteHeader should set 200
	wrapped.Write([]byte("data"))

	if wrapped.status != http.StatusOK {
		t.Errorf("implicit status = %d, want %d", wrapped.status, http.StatusOK)
	}
	if !wrapped.wroteHeader {
		t.Error("wroteHeader should be true after Write")
	}
}

func TestResponseWriter_DoubleWriteHeader(t *testing.T) {
	rr := httptest.NewRecorder()
	wrapped := &responseWriter{ResponseWriter: rr, status: http.StatusOK}

	wrapped.WriteHeader(http.StatusCreated)
	wrapped.WriteHeader(http.StatusNotFound) // Second call should be ignored

	if wrapped.status != http.StatusCreated {
		t.Errorf("status after double WriteHeader = %d, want %d", wrapped.status, http.StatusCreated)
	}
}

func TestResponseWriter_Unwrap(t *testing.T) {
	rr := httptest.NewRecorder()
	wrapped := &responseWriter{ResponseWriter: rr, status: http.StatusOK}

	unwrapped := wrapped.Unwrap()
	if unwrapped != rr {
		t.Error("Unwrap should return original ResponseWriter")
	}
}

// ----------------------------------------------------------------------------
// Request Logging Middleware Tests
// ----------------------------------------------------------------------------

func TestRequestLogger_PassesThrough(t *testing.T) {
	handlerCalled := false
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerCalled = true
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("OK"))
	})

	middleware := RequestLogger(handler)

	req := httptest.NewRequest(http.MethodGet, "/api/test", nil)
	rr := httptest.NewRecorder()

	middleware.ServeHTTP(rr, req)

	if !handlerCalled {
		t.Error("handler was not called")
	}
	if rr.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusOK)
	}
	if rr.Body.String() != "OK" {
		t.Errorf("body = %q, want %q", rr.Body.String(), "OK")
	}
}

func TestRequestLogger_CapturesStatus(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})

	middleware := RequestLogger(handler)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rr := httptest.NewRecorder()

	middleware.ServeHTTP(rr, req)

	if rr.Code != http.StatusTeapot {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusTeapot)
	}
}

func TestSkipPaths_Defaults(t *testing.T) {
	expectedPaths := []string{"/health", "/healthz", "/ready", "/readyz"}

	for _, path := range expectedPaths {
		if !SkipPaths[path] {
			t.Errorf("expected %q to be in SkipPaths", path)
		}
	}

	if SkipPaths["/api"] {
		t.Error("/api should not be in SkipPaths")
	}
}

// ----------------------------------------------------------------------------
// Integration Tests
// ----------------------------------------------------------------------------

func TestMiddlewareChain_RequestIDThenLogger(t *testing.T) {
	var capturedID string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedID = GetRequestID(r.Context())
		w.WriteHeader(http.StatusOK)
	})

	// Chain: RequestID -> RequestLogger -> handler
	chain := RequestID(RequestLogger(handler))

	req := httptest.NewRequest(http.MethodGet, "/api/test", nil)
	rr := httptest.NewRecorder()

	chain.ServeHTTP(rr, req)

	// Request ID should be available in handler
	if capturedID == "" {
		t.Error("request ID should be available in handler")
	}
	if !uuidRegex.MatchString(capturedID) {
		t.Errorf("request ID %q should be valid UUID", capturedID)
	}

	// Response header should have request ID
	responseID := rr.Header().Get(RequestIDHeader)
	if responseID != capturedID {
		t.Errorf("response ID %q != context ID %q", responseID, capturedID)
	}
}

func TestMiddlewareChain_PropagatesUpstreamID(t *testing.T) {
	upstreamID := "trace-abc123"

	var capturedID string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedID = GetRequestID(r.Context())
		w.WriteHeader(http.StatusOK)
	})

	chain := RequestID(RequestLogger(handler))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(RequestIDHeader, upstreamID)
	rr := httptest.NewRecorder()

	chain.ServeHTTP(rr, req)

	if capturedID != upstreamID {
		t.Errorf("captured ID = %q, want %q", capturedID, upstreamID)
	}
}

func TestRequestLogger_HTTPMethods(t *testing.T) {
	methods := []string{
		http.MethodGet,
		http.MethodPost,
		http.MethodPut,
		http.MethodPatch,
		http.MethodDelete,
		http.MethodHead,
		http.MethodOptions,
	}

	for _, method := range methods {
		t.Run(method, func(t *testing.T) {
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			})

			middleware := RequestLogger(handler)

			req := httptest.NewRequest(method, "/api", nil)
			rr := httptest.NewRecorder()

			// Should not panic
			middleware.ServeHTTP(rr, req)

			if rr.Code != http.StatusOK {
				t.Errorf("%s: status = %d, want %d", method, rr.Code, http.StatusOK)
			}
		})
	}
}

func TestRequestLogger_NoWriteHeader(t *testing.T) {
	// Handler that writes without explicit WriteHeader
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("data"))
	})

	middleware := RequestLogger(handler)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rr := httptest.NewRecorder()

	middleware.ServeHTTP(rr, req)

	// Should default to 200
	if rr.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusOK)
	}
}

func TestRequestLogger_EmptyResponse(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
		// No body
	})

	middleware := RequestLogger(handler)

	req := httptest.NewRequest(http.MethodDelete, "/resource", nil)
	rr := httptest.NewRecorder()

	middleware.ServeHTTP(rr, req)

	if rr.Code != http.StatusNoContent {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusNoContent)
	}
	if rr.Body.Len() != 0 {
		t.Errorf("body length = %d, want 0", rr.Body.Len())
	}
}

// ----------------------------------------------------------------------------
// Constants Tests
// ----------------------------------------------------------------------------

func TestRequestIDHeader_Constant(t *testing.T) {
	if RequestIDHeader != "X-Request-ID" {
		t.Errorf("RequestIDHeader = %q, want %q", RequestIDHeader, "X-Request-ID")
	}
}

func TestRequestIDKey_Constant(t *testing.T) {
	if RequestIDKey != "request_id" {
		t.Errorf("RequestIDKey = %q, want %q", RequestIDKey, "request_id")
	}
}
