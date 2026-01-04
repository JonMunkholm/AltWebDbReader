package response

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOK(t *testing.T) {
	data := map[string]string{"message": "hello"}
	resp := OK(data)

	if !resp.Success {
		t.Error("OK() should set Success to true")
	}
	if resp.Data == nil {
		t.Error("OK() should set Data")
	}
	if resp.Error != nil {
		t.Error("OK() should not set Error")
	}
	if resp.Meta != nil {
		t.Error("OK() should not set Meta")
	}
}

func TestOKWithMeta(t *testing.T) {
	data := []string{"a", "b", "c"}
	meta := &Meta{
		RowCount:  3,
		QueryTime: 12.5,
	}
	resp := OKWithMeta(data, meta)

	if !resp.Success {
		t.Error("OKWithMeta() should set Success to true")
	}
	if resp.Data == nil {
		t.Error("OKWithMeta() should set Data")
	}
	if resp.Meta == nil {
		t.Error("OKWithMeta() should set Meta")
	}
	if resp.Meta.RowCount != 3 {
		t.Errorf("OKWithMeta() Meta.RowCount = %d, want 3", resp.Meta.RowCount)
	}
	if resp.Meta.QueryTime != 12.5 {
		t.Errorf("OKWithMeta() Meta.QueryTime = %f, want 12.5", resp.Meta.QueryTime)
	}
}

func TestErr(t *testing.T) {
	resp := Err(CodeValidationError, "field is required")

	if resp.Success {
		t.Error("Err() should set Success to false")
	}
	if resp.Data != nil {
		t.Error("Err() should not set Data")
	}
	if resp.Error == nil {
		t.Fatal("Err() should set Error")
	}
	if resp.Error.Code != CodeValidationError {
		t.Errorf("Err() Error.Code = %s, want %s", resp.Error.Code, CodeValidationError)
	}
	if resp.Error.Message != "field is required" {
		t.Errorf("Err() Error.Message = %s, want 'field is required'", resp.Error.Message)
	}
}

func TestWrite(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		resp       Response
		wantStatus int
		wantBody   map[string]any
	}{
		{
			name:       "success response",
			status:     http.StatusOK,
			resp:       OK(map[string]string{"id": "123"}),
			wantStatus: http.StatusOK,
			wantBody: map[string]any{
				"success": true,
				"data":    map[string]any{"id": "123"},
			},
		},
		{
			name:       "error response",
			status:     http.StatusBadRequest,
			resp:       Err(CodeInvalidJSON, "malformed JSON"),
			wantStatus: http.StatusBadRequest,
			wantBody: map[string]any{
				"success": false,
				"error": map[string]any{
					"code":    CodeInvalidJSON,
					"message": "malformed JSON",
				},
			},
		},
		{
			name:   "success with meta",
			status: http.StatusOK,
			resp: OKWithMeta(
				[]int{1, 2, 3},
				&Meta{RowCount: 3, QueryTime: 5.2, HasMore: true},
			),
			wantStatus: http.StatusOK,
			wantBody: map[string]any{
				"success": true,
				"data":    []any{float64(1), float64(2), float64(3)},
				"meta": map[string]any{
					"row_count":     float64(3),
					"query_time_ms": 5.2,
					"has_more":      true,
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			Write(w, tt.status, tt.resp)

			// Check status code
			if w.Code != tt.wantStatus {
				t.Errorf("Write() status = %d, want %d", w.Code, tt.wantStatus)
			}

			// Check Content-Type header
			ct := w.Header().Get("Content-Type")
			if ct != "application/json" {
				t.Errorf("Write() Content-Type = %s, want application/json", ct)
			}

			// Check JSON body structure
			var got map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatalf("Write() produced invalid JSON: %v", err)
			}

			// Verify success field
			if got["success"] != tt.wantBody["success"] {
				t.Errorf("Write() success = %v, want %v", got["success"], tt.wantBody["success"])
			}
		})
	}
}

func TestResponseJSONOmitEmpty(t *testing.T) {
	// Test that omitempty works correctly
	resp := OK(nil)
	b, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}

	// Should only have "success" field
	if _, ok := decoded["data"]; ok {
		t.Error("Response JSON should omit empty data field")
	}
	if _, ok := decoded["error"]; ok {
		t.Error("Response JSON should omit nil error field")
	}
	if _, ok := decoded["meta"]; ok {
		t.Error("Response JSON should omit nil meta field")
	}
}

func TestMetaJSONOmitEmpty(t *testing.T) {
	// Test that Meta omits zero-valued fields
	meta := &Meta{RowCount: 5}
	resp := OKWithMeta("data", meta)

	b, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}

	metaMap, ok := decoded["meta"].(map[string]any)
	if !ok {
		t.Fatal("Response should have meta field")
	}

	// Should have row_count
	if _, ok := metaMap["row_count"]; !ok {
		t.Error("Meta should include row_count when set")
	}

	// Should NOT have zero-valued fields
	if _, ok := metaMap["cursor"]; ok {
		t.Error("Meta should omit empty cursor")
	}
	if _, ok := metaMap["next_cursor"]; ok {
		t.Error("Meta should omit empty next_cursor")
	}
	if _, ok := metaMap["has_more"]; ok {
		t.Error("Meta should omit false has_more")
	}
	if _, ok := metaMap["query_time_ms"]; ok {
		t.Error("Meta should omit zero query_time_ms")
	}
	if _, ok := metaMap["pagination_disabled"]; ok {
		t.Error("Meta should omit false pagination_disabled")
	}
	if _, ok := metaMap["pagination_reason"]; ok {
		t.Error("Meta should omit empty pagination_reason")
	}
}

func TestMetaPaginationDisabled(t *testing.T) {
	// Test that pagination_disabled and pagination_reason are properly serialized when set
	meta := &Meta{
		RowCount:           5,
		HasMore:            true,
		PaginationDisabled: true,
		PaginationReason:   "duplicate column names prevent cursor creation",
	}
	resp := OKWithMeta("data", meta)

	b, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}

	metaMap, ok := decoded["meta"].(map[string]any)
	if !ok {
		t.Fatal("Response should have meta field")
	}

	// Should have pagination_disabled when true
	if paginationDisabled, ok := metaMap["pagination_disabled"]; !ok || paginationDisabled != true {
		t.Errorf("Meta should include pagination_disabled=true, got %v", paginationDisabled)
	}

	// Should have pagination_reason when set
	reason, ok := metaMap["pagination_reason"].(string)
	if !ok || reason == "" {
		t.Errorf("Meta should include pagination_reason, got %v", metaMap["pagination_reason"])
	}
	if reason != "duplicate column names prevent cursor creation" {
		t.Errorf("pagination_reason = %q, want %q", reason, "duplicate column names prevent cursor creation")
	}
}
