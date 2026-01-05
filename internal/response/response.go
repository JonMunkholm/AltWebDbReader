// Package response provides a standardized JSON response envelope for WebDbReader API.
//
// All API endpoints return responses in this consistent format:
//
//	{
//	    "success": true,
//	    "data": {...},
//	    "meta": {...}  // optional
//	}
//
// Error responses use the same envelope:
//
//	{
//	    "success": false,
//	    "error": {
//	        "code": "VALIDATION_ERROR",
//	        "message": "query is required"
//	    }
//	}
package response

import (
	"encoding/json"
	"net/http"
)

// Response is the standard API response envelope.
// All JSON API responses use this structure for consistency.
type Response struct {
	Success bool       `json:"success"`
	Data    any        `json:"data,omitempty"`
	Error   *ErrorInfo `json:"error,omitempty"`
	Meta    *Meta      `json:"meta,omitempty"`
}

// ErrorInfo contains error details for failed requests.
type ErrorInfo struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Meta contains optional metadata about the response.
// Fields are omitted when zero-valued.
type Meta struct {
	// Pagination fields (for cursor-based pagination)
	Cursor     string `json:"cursor,omitempty"`
	NextCursor string `json:"next_cursor,omitempty"`
	HasMore    bool   `json:"has_more,omitempty"`
	Count      int    `json:"count,omitempty"`

	// PaginationMode indicates which pagination strategy is used.
	// Values: "keyset" (efficient, ORDER BY-based) or "offset" (fallback for complex queries).
	PaginationMode string `json:"pagination_mode,omitempty"`

	// Pagination unavailability fields (explains why pagination cannot continue)
	PaginationDisabled bool   `json:"pagination_disabled,omitempty"`
	PaginationReason   string `json:"pagination_reason,omitempty"`

	// Query response fields
	RowCount  int     `json:"row_count,omitempty"`
	QueryTime float64 `json:"query_time_ms,omitempty"`
}

// OK creates a successful response with data.
func OK(data any) Response {
	return Response{
		Success: true,
		Data:    data,
	}
}

// OKWithMeta creates a successful response with data and metadata.
func OKWithMeta(data any, meta *Meta) Response {
	return Response{
		Success: true,
		Data:    data,
		Meta:    meta,
	}
}

// Err creates an error response.
func Err(code, message string) Response {
	return Response{
		Success: false,
		Error: &ErrorInfo{
			Code:    code,
			Message: message,
		},
	}
}

// Write sends a JSON response with the given HTTP status code.
func Write(w http.ResponseWriter, status int, resp Response) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(resp)
}

// Common error codes for consistent error identification across the API.
const (
	CodeInvalidJSON        = "INVALID_JSON"
	CodeValidationError    = "VALIDATION_ERROR"
	CodeQueryError         = "QUERY_ERROR"
	CodeInternalError      = "INTERNAL_ERROR"
	CodeAuthRequired       = "AUTH_REQUIRED"
	CodeInvalidContentType = "INVALID_CONTENT_TYPE"
	CodeBodyTooLarge       = "BODY_TOO_LARGE"
	CodeServiceUnavailable = "SERVICE_UNAVAILABLE"
	CodeLLMError           = "LLM_ERROR"
)
