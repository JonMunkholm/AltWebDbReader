// Package handlers provides HTTP request handlers for WebDbReader.
// This file contains comprehensive integration tests for all handlers.
package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/JonMunkholm/WebDbReader/internal/config"
	"github.com/JonMunkholm/WebDbReader/internal/cursor"
	"github.com/JonMunkholm/WebDbReader/internal/llm"
	"github.com/JonMunkholm/WebDbReader/internal/response"
	"github.com/JonMunkholm/WebDbReader/internal/schema"
)

// -----------------------------------------------------------------------------
// Test Setup Helpers
// -----------------------------------------------------------------------------

// testConfig creates a minimal config for testing.
func testConfig() *config.Config {
	return &config.Config{
		Query: config.QueryConfig{
			DefaultLimit:           100,
			MaxLimit:               1000,
			MaxExportRows:          100000,
			Timeout:                5 * time.Second,
			DefaultExampleQuery:    "SELECT 1;",
			BlockDangerousKeywords: true, // Secure default: block INSERT, UPDATE, DELETE, etc.
			BlockSystemTables:      true, // Secure default: block pg_shadow, pg_authid, etc.
		},
		Timeouts: config.TimeoutConfig{
			SchemaLoad:          10 * time.Second,
			LLMGeneration:       30 * time.Second,
			ShutdownGracePeriod: 5 * time.Second,
		},
	}
}

// testTemplate creates a minimal template for testing.
func testTemplate() *template.Template {
	return template.Must(template.New("index").Parse(
		`<html><body>Query: {{.DefaultQuery}} Limit: {{.DefaultLimit}}</body></html>`,
	))
}

// setupTestHandler creates a Handler with mock database for testing.
// Returns the handler, sqlmock instance, and cleanup function.
func setupTestHandler(t *testing.T) (*Handler, sqlmock.Sqlmock, func()) {
	t.Helper()

	db, mock, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}

	cfg := testConfig()
	tmpl := testTemplate()
	schemaCache := schema.NewCache()

	h := NewHandler(db, tmpl, schemaCache, nil, cfg)

	return h, mock, func() { db.Close() }
}

// setupTestHandlerWithLLM creates a Handler with mock database and LLM provider.
func setupTestHandlerWithLLM(t *testing.T, llmProvider llm.Provider) (*Handler, sqlmock.Sqlmock, func()) {
	t.Helper()

	db, mock, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}

	cfg := testConfig()
	tmpl := testTemplate()
	schemaCache := schema.NewCache()

	h := NewHandler(db, tmpl, schemaCache, llmProvider, cfg)

	return h, mock, func() { db.Close() }
}

// setupTestHandlerWithSchema creates a Handler with pre-populated schema cache.
func setupTestHandlerWithSchema(t *testing.T, tables []schema.Table) (*Handler, sqlmock.Sqlmock, func()) {
	t.Helper()

	db, mock, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}

	cfg := testConfig()
	tmpl := testTemplate()
	schemaCache := schema.NewCache()

	// Manually set tables in the cache
	schemaCache.Tables = tables
	schemaCache.LastRefresh = time.Now()

	h := NewHandler(db, tmpl, schemaCache, nil, cfg)

	return h, mock, func() { db.Close() }
}

// -----------------------------------------------------------------------------
// Mock LLM Provider
// -----------------------------------------------------------------------------

// mockLLMProvider implements llm.Provider for testing.
type mockLLMProvider struct {
	response llm.GenerateResponse
	err      error
	name     string
}

func (m *mockLLMProvider) GenerateSQL(ctx context.Context, req llm.GenerateRequest) (llm.GenerateResponse, error) {
	if m.err != nil {
		return llm.GenerateResponse{}, m.err
	}
	return m.response, nil
}

func (m *mockLLMProvider) Name() string {
	if m.name != "" {
		return m.name
	}
	return "mock"
}

// -----------------------------------------------------------------------------
// Response Parsing Helpers
// -----------------------------------------------------------------------------

// parseResponse parses a response body into the standard envelope.
func parseResponse(t *testing.T, body []byte) response.Response {
	t.Helper()
	var resp response.Response
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("failed to parse response: %v\nbody: %s", err, body)
	}
	return resp
}

// assertJSONContentType verifies the response has JSON content type.
func assertJSONContentType(t *testing.T, rr *httptest.ResponseRecorder) {
	t.Helper()
	ct := rr.Header().Get("Content-Type")
	if !strings.HasPrefix(ct, "application/json") {
		t.Errorf("expected Content-Type application/json, got %s", ct)
	}
}

// assertHTMLContentType verifies the response has HTML content type.
func assertHTMLContentType(t *testing.T, rr *httptest.ResponseRecorder) {
	t.Helper()
	ct := rr.Header().Get("Content-Type")
	if !strings.HasPrefix(ct, "text/html") {
		t.Errorf("expected Content-Type text/html, got %s", ct)
	}
}

// assertCSVContentType verifies the response has CSV content type.
func assertCSVContentType(t *testing.T, rr *httptest.ResponseRecorder) {
	t.Helper()
	ct := rr.Header().Get("Content-Type")
	if ct != "text/csv" {
		t.Errorf("expected Content-Type text/csv, got %s", ct)
	}
}

// -----------------------------------------------------------------------------
// Query Handler Tests
// -----------------------------------------------------------------------------

func TestQuery_ValidQuery(t *testing.T) {
	h, mock, cleanup := setupTestHandler(t)
	defer cleanup()

	// Expect a read-only transaction
	mock.ExpectBegin()
	rows := sqlmock.NewRows([]string{"id", "name"}).
		AddRow(1, "Alice").
		AddRow(2, "Bob")
	mock.ExpectQuery("SELECT id, name FROM users").WillReturnRows(rows)
	mock.ExpectRollback()

	body := `{"query": "SELECT id, name FROM users", "limit": 10}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/query", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()

	h.Query(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected status %d, got %d: %s", http.StatusOK, rr.Code, rr.Body.String())
	}

	assertJSONContentType(t, rr)
	resp := parseResponse(t, rr.Body.Bytes())

	if !resp.Success {
		t.Errorf("expected success=true, got false: %+v", resp.Error)
	}

	// Verify data structure
	data, ok := resp.Data.(map[string]interface{})
	if !ok {
		t.Fatalf("expected data to be map, got %T", resp.Data)
	}

	columns, ok := data["columns"].([]interface{})
	if !ok || len(columns) != 2 {
		t.Errorf("expected 2 columns, got %v", columns)
	}

	rowsData, ok := data["rows"].([]interface{})
	if !ok || len(rowsData) != 2 {
		t.Errorf("expected 2 rows, got %v", rowsData)
	}

	// Verify meta
	if resp.Meta == nil {
		t.Fatal("expected meta to be present")
	}
	if resp.Meta.RowCount != 2 {
		t.Errorf("expected row_count=2, got %d", resp.Meta.RowCount)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestQuery_InvalidJSON(t *testing.T) {
	h, _, cleanup := setupTestHandler(t)
	defer cleanup()

	body := `{invalid json}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/query", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()

	h.Query(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("expected status %d, got %d", http.StatusBadRequest, rr.Code)
	}

	resp := parseResponse(t, rr.Body.Bytes())
	if resp.Success {
		t.Error("expected success=false")
	}
	if resp.Error == nil || resp.Error.Code != response.CodeInvalidJSON {
		t.Errorf("expected error code %s, got %+v", response.CodeInvalidJSON, resp.Error)
	}
}

func TestQuery_EmptyQuery(t *testing.T) {
	h, _, cleanup := setupTestHandler(t)
	defer cleanup()

	body := `{"query": ""}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/query", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.Query(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("expected status %d, got %d", http.StatusBadRequest, rr.Code)
	}

	resp := parseResponse(t, rr.Body.Bytes())
	if resp.Error == nil || resp.Error.Code != response.CodeValidationError {
		t.Errorf("expected error code %s, got %+v", response.CodeValidationError, resp.Error)
	}
}

func TestQuery_DangerousKeywords(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{"INSERT", `{"query": "INSERT INTO users VALUES (1)"}`},
		{"UPDATE", `{"query": "UPDATE users SET name = 'x'"}`},
		{"DELETE", `{"query": "DELETE FROM users"}`},
		{"DROP", `{"query": "DROP TABLE users"}`},
		{"TRUNCATE", `{"query": "TRUNCATE users"}`},
		{"ALTER", `{"query": "ALTER TABLE users ADD col INT"}`},
		{"CREATE", `{"query": "CREATE TABLE foo (id INT)"}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, _, cleanup := setupTestHandler(t)
			defer cleanup()

			req := httptest.NewRequest(http.MethodPost, "/api/v1/query", strings.NewReader(tt.query))
			rr := httptest.NewRecorder()

			h.Query(rr, req)

			if rr.Code != http.StatusBadRequest {
				t.Errorf("expected status %d, got %d", http.StatusBadRequest, rr.Code)
			}

			resp := parseResponse(t, rr.Body.Bytes())
			if resp.Success {
				t.Error("expected success=false for dangerous keyword")
			}
		})
	}
}

func TestQuery_NotSelectQuery(t *testing.T) {
	h, _, cleanup := setupTestHandler(t)
	defer cleanup()

	body := `{"query": "DELETE FROM users"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/query", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.Query(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("expected status %d, got %d", http.StatusBadRequest, rr.Code)
	}

	resp := parseResponse(t, rr.Body.Bytes())
	if resp.Error == nil || resp.Error.Code != response.CodeValidationError {
		t.Errorf("expected validation error, got %+v", resp.Error)
	}
}

func TestQuery_SystemTableAccess(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{"pg_shadow", `{"query": "SELECT * FROM pg_shadow"}`},
		{"pg_authid", `{"query": "SELECT * FROM pg_authid"}`},
		{"pg_settings", `{"query": "SELECT * FROM pg_settings"}`},
		{"pg_stat_activity", `{"query": "SELECT * FROM pg_stat_activity"}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, _, cleanup := setupTestHandler(t)
			defer cleanup()

			req := httptest.NewRequest(http.MethodPost, "/api/v1/query", strings.NewReader(tt.query))
			rr := httptest.NewRecorder()

			h.Query(rr, req)

			if rr.Code != http.StatusBadRequest {
				t.Errorf("expected status %d, got %d", http.StatusBadRequest, rr.Code)
			}
		})
	}
}

func TestQuery_DatabaseError(t *testing.T) {
	h, mock, cleanup := setupTestHandler(t)
	defer cleanup()

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT").WillReturnError(errors.New("table does not exist"))
	mock.ExpectRollback()

	body := `{"query": "SELECT * FROM nonexistent"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/query", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.Query(rr, req)

	// "does not exist" errors are client errors (400) with NOT_FOUND code
	if rr.Code != http.StatusBadRequest {
		t.Errorf("expected status %d, got %d: %s", http.StatusBadRequest, rr.Code, rr.Body.String())
	}

	resp := parseResponse(t, rr.Body.Bytes())
	if resp.Error == nil || resp.Error.Code != "NOT_FOUND" {
		t.Errorf("expected NOT_FOUND error, got %+v", resp.Error)
	}
}

func TestQuery_WithLimit(t *testing.T) {
	h, mock, cleanup := setupTestHandler(t)
	defer cleanup()

	// Return 3 rows, but request limit of 2
	mock.ExpectBegin()
	rows := sqlmock.NewRows([]string{"id"}).
		AddRow(1).
		AddRow(2).
		AddRow(3)
	mock.ExpectQuery("SELECT id FROM users").WillReturnRows(rows)
	mock.ExpectRollback()

	body := `{"query": "SELECT id FROM users", "limit": 2}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/query", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.Query(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected status %d, got %d: %s", http.StatusOK, rr.Code, rr.Body.String())
	}

	resp := parseResponse(t, rr.Body.Bytes())
	if resp.Meta == nil {
		t.Fatal("expected meta")
	}
	if resp.Meta.RowCount != 2 {
		t.Errorf("expected row_count=2, got %d", resp.Meta.RowCount)
	}
	if !resp.Meta.HasMore {
		t.Error("expected has_more=true when results exceed limit")
	}
}

func TestQuery_LimitClamping(t *testing.T) {
	tests := []struct {
		name          string
		requestLimit  int
		expectedLimit int
	}{
		{"zero uses default", 0, 100},
		{"negative uses default", -5, 100},
		{"exceeds max gets clamped", 5000, 1000},
		{"valid limit passes through", 50, 50},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mock, cleanup := setupTestHandler(t)
			defer cleanup()

			// Create rows up to expected limit + 1 to test clamping
			rowsData := sqlmock.NewRows([]string{"id"})
			for i := 0; i < tt.expectedLimit+1; i++ {
				rowsData.AddRow(i)
			}

			mock.ExpectBegin()
			mock.ExpectQuery("SELECT id FROM users").WillReturnRows(rowsData)
			mock.ExpectRollback()

			bodyStr := fmt.Sprintf(`{"query": "SELECT id FROM users", "limit": %d}`, tt.requestLimit)
			req := httptest.NewRequest(http.MethodPost, "/api/v1/query", strings.NewReader(bodyStr))
			rr := httptest.NewRecorder()

			h.Query(rr, req)

			if rr.Code != http.StatusOK {
				t.Errorf("expected status %d, got %d: %s", http.StatusOK, rr.Code, rr.Body.String())
			}

			resp := parseResponse(t, rr.Body.Bytes())
			if resp.Meta.RowCount != tt.expectedLimit {
				t.Errorf("expected row_count=%d, got %d", tt.expectedLimit, resp.Meta.RowCount)
			}
		})
	}
}

func TestQuery_WithCursor(t *testing.T) {
	h, mock, cleanup := setupTestHandler(t)
	defer cleanup()

	mock.ExpectBegin()
	rows := sqlmock.NewRows([]string{"id", "name"}).
		AddRow(11, "Charlie").
		AddRow(12, "Diana")
	// With cursor, query should have WHERE clause injected
	mock.ExpectQuery("SELECT").WillReturnRows(rows)
	mock.ExpectRollback()

	// Create a valid cursor for id > 10
	cursorStr := `eyJ2IjpbMTBdLCJjIjpbImlkIl0sImEiOlt0cnVlXX0=` // {"v":[10],"c":["id"],"a":[true]}

	body := `{"query": "SELECT id, name FROM users ORDER BY id", "cursor": "` + cursorStr + `", "limit": 10}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/query", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.Query(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected status %d, got %d: %s", http.StatusOK, rr.Code, rr.Body.String())
	}

	resp := parseResponse(t, rr.Body.Bytes())
	if !resp.Success {
		t.Errorf("expected success, got error: %+v", resp.Error)
	}
}

func TestQuery_InvalidCursor(t *testing.T) {
	h, _, cleanup := setupTestHandler(t)
	defer cleanup()

	body := `{"query": "SELECT * FROM users ORDER BY id", "cursor": "invalid-base64!"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/query", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.Query(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("expected status %d, got %d", http.StatusBadRequest, rr.Code)
	}

	resp := parseResponse(t, rr.Body.Bytes())
	if resp.Error == nil || resp.Error.Code != response.CodeValidationError {
		t.Errorf("expected validation error for invalid cursor, got %+v", resp.Error)
	}
}

func TestQuery_CursorWithoutOrderBy(t *testing.T) {
	h, _, cleanup := setupTestHandler(t)
	defer cleanup()

	cursorStr := `eyJ2IjpbMTBdLCJjIjpbImlkIl0sImEiOlt0cnVlXX0=`

	body := `{"query": "SELECT * FROM users", "cursor": "` + cursorStr + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/query", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.Query(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("expected status %d, got %d", http.StatusBadRequest, rr.Code)
	}

	resp := parseResponse(t, rr.Body.Bytes())
	if resp.Error == nil {
		t.Error("expected error for cursor without ORDER BY")
	}
}

// -----------------------------------------------------------------------------
// Export Handler Tests
// -----------------------------------------------------------------------------

func TestExportCSV_ValidQuery(t *testing.T) {
	h, mock, cleanup := setupTestHandler(t)
	defer cleanup()

	mock.ExpectBegin()
	rows := sqlmock.NewRows([]string{"id", "name", "email"}).
		AddRow(1, "Alice", "alice@example.com").
		AddRow(2, "Bob", "bob@example.com")
	mock.ExpectQuery("SELECT").WillReturnRows(rows)
	mock.ExpectRollback()

	body := `{"query": "SELECT id, name, email FROM users"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/export", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.ExportCSV(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected status %d, got %d: %s", http.StatusOK, rr.Code, rr.Body.String())
	}

	assertCSVContentType(t, rr)

	// Check Content-Disposition header
	cd := rr.Header().Get("Content-Disposition")
	if !strings.Contains(cd, "attachment") || !strings.Contains(cd, "export.csv") {
		t.Errorf("expected attachment disposition with filename, got %s", cd)
	}

	// Verify CSV content
	csvContent := rr.Body.String()
	lines := strings.Split(strings.TrimSpace(csvContent), "\n")
	if len(lines) != 3 { // header + 2 data rows
		t.Errorf("expected 3 lines, got %d: %s", len(lines), csvContent)
	}

	// Check header row
	if lines[0] != "id,name,email" {
		t.Errorf("expected header 'id,name,email', got %s", lines[0])
	}

	// Check data rows
	if lines[1] != "1,Alice,alice@example.com" {
		t.Errorf("unexpected first data row: %s", lines[1])
	}
}

func TestExportCSV_InvalidJSON(t *testing.T) {
	h, _, cleanup := setupTestHandler(t)
	defer cleanup()

	body := `{invalid}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/export", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.ExportCSV(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("expected status %d, got %d", http.StatusBadRequest, rr.Code)
	}

	// Verify JSON error format (consistent with other endpoints)
	assertJSONContentType(t, rr)
	resp := parseResponse(t, rr.Body.Bytes())
	if resp.Success {
		t.Error("expected success=false")
	}
	if resp.Error == nil || resp.Error.Code != response.CodeInvalidJSON {
		t.Errorf("expected error code %s, got %+v", response.CodeInvalidJSON, resp.Error)
	}
}

func TestExportCSV_InvalidQuery(t *testing.T) {
	h, _, cleanup := setupTestHandler(t)
	defer cleanup()

	body := `{"query": "DELETE FROM users"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/export", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.ExportCSV(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("expected status %d, got %d", http.StatusBadRequest, rr.Code)
	}

	// Verify JSON error format (consistent with other endpoints)
	assertJSONContentType(t, rr)
	resp := parseResponse(t, rr.Body.Bytes())
	if resp.Success {
		t.Error("expected success=false")
	}
	if resp.Error == nil || resp.Error.Code != response.CodeValidationError {
		t.Errorf("expected error code %s, got %+v", response.CodeValidationError, resp.Error)
	}
}

func TestExportCSV_DatabaseError(t *testing.T) {
	h, mock, cleanup := setupTestHandler(t)
	defer cleanup()

	// Test with connection refused error - a transient server error (503)
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT").WillReturnError(errors.New("dial tcp: connection refused"))
	mock.ExpectRollback()

	body := `{"query": "SELECT * FROM users"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/export", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.ExportCSV(rr, req)

	// Connection errors return 503 Service Unavailable (transient, clients should retry)
	if rr.Code != http.StatusServiceUnavailable {
		t.Errorf("expected status %d, got %d", http.StatusServiceUnavailable, rr.Code)
	}

	// Verify JSON error format (consistent with other endpoints)
	assertJSONContentType(t, rr)
	resp := parseResponse(t, rr.Body.Bytes())
	if resp.Success {
		t.Error("expected success=false")
	}
	if resp.Error == nil || resp.Error.Code != "DB_UNAVAILABLE" {
		t.Errorf("expected error code DB_UNAVAILABLE, got %+v", resp.Error)
	}
}

func TestExportCSV_EmptyResult(t *testing.T) {
	h, mock, cleanup := setupTestHandler(t)
	defer cleanup()

	mock.ExpectBegin()
	rows := sqlmock.NewRows([]string{"id", "name"}) // No data rows
	mock.ExpectQuery("SELECT").WillReturnRows(rows)
	mock.ExpectRollback()

	body := `{"query": "SELECT id, name FROM users WHERE id < 0"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/export", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.ExportCSV(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected status %d, got %d", http.StatusOK, rr.Code)
	}

	// Should have just the header row
	csvContent := rr.Body.String()
	lines := strings.Split(strings.TrimSpace(csvContent), "\n")
	if len(lines) != 1 {
		t.Errorf("expected 1 line (header only), got %d", len(lines))
	}
}

func TestExportCSV_RowLimitEnforced(t *testing.T) {
	// Create a handler with a low MaxExportRows for testing
	db, mock, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}
	defer db.Close()

	cfg := &config.Config{
		Query: config.QueryConfig{
			DefaultLimit:        100,
			MaxLimit:            1000,
			MaxExportRows:       5, // Low limit for testing
			Timeout:             5 * time.Second,
			DefaultExampleQuery: "SELECT 1;",
		},
		Timeouts: config.TimeoutConfig{
			SchemaLoad:          10 * time.Second,
			LLMGeneration:       30 * time.Second,
			ShutdownGracePeriod: 5 * time.Second,
		},
	}
	tmpl := testTemplate()
	schemaCache := schema.NewCache()
	h := NewHandler(db, tmpl, schemaCache, nil, cfg)

	mock.ExpectBegin()
	// Return 7 rows (more than MaxExportRows of 5)
	rows := sqlmock.NewRows([]string{"id", "name"}).
		AddRow(1, "Row 1").
		AddRow(2, "Row 2").
		AddRow(3, "Row 3").
		AddRow(4, "Row 4").
		AddRow(5, "Row 5").
		AddRow(6, "Row 6") // This row triggers truncation detection
	mock.ExpectQuery("SELECT").WillReturnRows(rows)
	mock.ExpectRollback()

	body := `{"query": "SELECT id, name FROM users"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/export", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.ExportCSV(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected status %d, got %d", http.StatusOK, rr.Code)
	}

	csvContent := rr.Body.String()
	lines := strings.Split(strings.TrimSpace(csvContent), "\n")

	// Should have: 1 header + 5 data rows + 1 truncation note = 7 lines
	if len(lines) != 7 {
		t.Errorf("expected 7 lines (header + 5 rows + truncation note), got %d:\n%s",
			len(lines), csvContent)
	}

	// Verify truncation note is present
	lastLine := lines[len(lines)-1]
	if !strings.Contains(lastLine, "TRUNCATED") {
		t.Errorf("expected last line to contain truncation note, got: %s", lastLine)
	}
	if !strings.Contains(lastLine, "5 rows") {
		t.Errorf("expected truncation note to mention row limit, got: %s", lastLine)
	}
}

// -----------------------------------------------------------------------------
// Schema Handler Tests
// -----------------------------------------------------------------------------

func TestSchema_ReturnsSchema(t *testing.T) {
	tables := []schema.Table{
		{
			Name: "users",
			Columns: []schema.Column{
				{Name: "id", Type: "integer", IsPK: true},
				{Name: "name", Type: "text", Nullable: true},
			},
			RowEstimate: 1000,
		},
		{
			Name: "orders",
			Columns: []schema.Column{
				{Name: "id", Type: "integer", IsPK: true},
				{Name: "user_id", Type: "integer"},
			},
			ForeignKeys: []schema.ForeignKey{
				{Column: "user_id", ForeignTable: "users", ForeignColumn: "id"},
			},
		},
	}

	h, _, cleanup := setupTestHandlerWithSchema(t, tables)
	defer cleanup()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/schema", nil)
	rr := httptest.NewRecorder()

	h.Schema(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected status %d, got %d: %s", http.StatusOK, rr.Code, rr.Body.String())
	}

	assertJSONContentType(t, rr)
	resp := parseResponse(t, rr.Body.Bytes())

	if !resp.Success {
		t.Errorf("expected success=true, got error: %+v", resp.Error)
	}

	data, ok := resp.Data.(map[string]interface{})
	if !ok {
		t.Fatalf("expected data to be map, got %T", resp.Data)
	}

	tableCount, ok := data["table_count"].(float64)
	if !ok || int(tableCount) != 2 {
		t.Errorf("expected table_count=2, got %v", data["table_count"])
	}

	tablesData, ok := data["tables"].([]interface{})
	if !ok || len(tablesData) != 2 {
		t.Errorf("expected 2 tables, got %v", data["tables"])
	}
}

func TestSchema_EmptyCache(t *testing.T) {
	h, _, cleanup := setupTestHandlerWithSchema(t, nil)
	defer cleanup()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/schema", nil)
	rr := httptest.NewRecorder()

	h.Schema(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected status %d, got %d", http.StatusOK, rr.Code)
	}

	resp := parseResponse(t, rr.Body.Bytes())
	data := resp.Data.(map[string]interface{})

	if data["table_count"].(float64) != 0 {
		t.Errorf("expected table_count=0 for empty cache")
	}
}

func TestSchemaRefresh_Success(t *testing.T) {
	h, mock, cleanup := setupTestHandler(t)
	defer cleanup()

	// Mock the schema loading queries in order:
	// tableNames -> enumTypes -> columns -> primaryKeys -> foreignKeys -> rowEstimates -> checkConstraints

	// 1. Get table names
	tableRows := sqlmock.NewRows([]string{"table_name"}).
		AddRow("users").
		AddRow("orders")
	mock.ExpectQuery("SELECT table_name").WillReturnRows(tableRows)

	// 2. Get enum types
	enumRows := sqlmock.NewRows([]string{"typname", "enumlabel"})
	mock.ExpectQuery("SELECT t.typname, e.enumlabel").WillReturnRows(enumRows)

	// 3. Get columns (now includes udt_name for enum resolution)
	columnRows := sqlmock.NewRows([]string{"table_name", "column_name", "data_type", "nullable", "comment", "udt_name"}).
		AddRow("users", "id", "integer", false, "", "int4").
		AddRow("users", "name", "text", true, "", "text").
		AddRow("orders", "id", "integer", false, "", "int4").
		AddRow("orders", "user_id", "integer", false, "", "int4")
	mock.ExpectQuery("SELECT").WillReturnRows(columnRows)

	// 4. Get primary keys
	pkRows := sqlmock.NewRows([]string{"table_name", "column_name"}).
		AddRow("users", "id").
		AddRow("orders", "id")
	mock.ExpectQuery("SELECT").WillReturnRows(pkRows)

	// 5. Get foreign keys
	fkRows := sqlmock.NewRows([]string{"table_name", "column_name", "foreign_table", "foreign_column"}).
		AddRow("orders", "user_id", "users", "id")
	mock.ExpectQuery("SELECT").WillReturnRows(fkRows)

	// 6. Get row estimates
	estimateRows := sqlmock.NewRows([]string{"relname", "reltuples"}).
		AddRow("users", int64(1000)).
		AddRow("orders", int64(5000))
	mock.ExpectQuery("SELECT relname").WillReturnRows(estimateRows)

	// 7. Get check constraints
	checkRows := sqlmock.NewRows([]string{"table_name", "check_clause"})
	mock.ExpectQuery("SELECT tc.table_name, cc.check_clause").WillReturnRows(checkRows)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/schema/refresh", nil)
	rr := httptest.NewRecorder()

	h.SchemaRefresh(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected status %d, got %d: %s", http.StatusOK, rr.Code, rr.Body.String())
	}

	resp := parseResponse(t, rr.Body.Bytes())
	if !resp.Success {
		t.Errorf("expected success=true, got error: %+v", resp.Error)
	}

	data := resp.Data.(map[string]interface{})
	if int(data["table_count"].(float64)) != 2 {
		t.Errorf("expected table_count=2, got %v", data["table_count"])
	}
}

func TestSchemaRefresh_Error(t *testing.T) {
	h, mock, cleanup := setupTestHandler(t)
	defer cleanup()

	// Mock a database error
	mock.ExpectQuery("SELECT table_name").WillReturnError(errors.New("database error"))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/schema/refresh", nil)
	rr := httptest.NewRecorder()

	h.SchemaRefresh(rr, req)

	if rr.Code != http.StatusInternalServerError {
		t.Errorf("expected status %d, got %d", http.StatusInternalServerError, rr.Code)
	}

	resp := parseResponse(t, rr.Body.Bytes())
	if resp.Success {
		t.Error("expected success=false for database error")
	}
}

// -----------------------------------------------------------------------------
// Schema Comment Filtering Tests
// -----------------------------------------------------------------------------

func TestSchema_CommentsFilteredByDefault(t *testing.T) {
	// Tables with sensitive comments
	tables := []schema.Table{
		{
			Name: "users",
			Columns: []schema.Column{
				{Name: "id", Type: "integer", IsPK: true},
				{Name: "password", Type: "text", Comment: "Default password: admin123"},
				{Name: "ssn", Type: "text", Comment: "Contains SSN data - encrypt!"},
			},
		},
	}

	h, _, cleanup := setupTestHandlerWithSchema(t, tables)
	defer cleanup()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/schema", nil)
	rr := httptest.NewRecorder()

	h.Schema(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected status %d, got %d: %s", http.StatusOK, rr.Code, rr.Body.String())
	}

	resp := parseResponse(t, rr.Body.Bytes())
	if !resp.Success {
		t.Errorf("expected success=true, got error: %+v", resp.Error)
	}

	// Verify comments are stripped (default behavior)
	// Note: schema structs use Go's default JSON encoding (capitalized field names)
	data := resp.Data.(map[string]interface{})
	tablesData := data["tables"].([]interface{})
	table := tablesData[0].(map[string]interface{})
	columns := table["Columns"].([]interface{})

	for _, col := range columns {
		colMap := col.(map[string]interface{})
		comment, ok := colMap["Comment"].(string)
		if ok && comment != "" {
			t.Errorf("expected empty comment for column %s, got %q", colMap["Name"], comment)
		}
	}
}

func TestSchema_CommentsIncludedWhenEnabled(t *testing.T) {
	// Create handler with comments enabled
	db, _, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}
	defer db.Close()

	cfg := &config.Config{
		Query: config.QueryConfig{
			DefaultLimit:        100,
			MaxLimit:            1000,
			MaxExportRows:       100000,
			Timeout:             5 * time.Second,
			DefaultExampleQuery: "SELECT 1;",
		},
		Timeouts: config.TimeoutConfig{
			SchemaLoad:          10 * time.Second,
			LLMGeneration:       30 * time.Second,
			ShutdownGracePeriod: 5 * time.Second,
		},
		SchemaEndpoint: config.SchemaEndpointConfig{
			IncludeComments: true, // Enable comments
		},
	}
	tmpl := testTemplate()
	schemaCache := schema.NewCache()

	// Add tables with comments
	schemaCache.Tables = []schema.Table{
		{
			Name: "users",
			Columns: []schema.Column{
				{Name: "id", Type: "integer", IsPK: true},
				{Name: "email", Type: "text", Comment: "User email address"},
			},
		},
	}
	schemaCache.LastRefresh = time.Now()

	h := NewHandler(db, tmpl, schemaCache, nil, cfg)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/schema", nil)
	rr := httptest.NewRecorder()

	h.Schema(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected status %d, got %d: %s", http.StatusOK, rr.Code, rr.Body.String())
	}

	// Note: schema structs use Go's default JSON encoding (capitalized field names)
	resp := parseResponse(t, rr.Body.Bytes())
	data := resp.Data.(map[string]interface{})
	tablesData := data["tables"].([]interface{})
	table := tablesData[0].(map[string]interface{})
	columns := table["Columns"].([]interface{})

	// Find email column and verify comment is present
	for _, col := range columns {
		colMap := col.(map[string]interface{})
		if colMap["Name"] == "email" {
			comment, ok := colMap["Comment"].(string)
			if !ok || comment != "User email address" {
				t.Errorf("expected comment 'User email address', got %q", comment)
			}
			return
		}
	}
	t.Error("email column not found in response")
}

func TestFilterSchemaComments_RemovesComments(t *testing.T) {
	tables := []schema.Table{
		{
			Name: "users",
			Columns: []schema.Column{
				{Name: "id", Type: "integer", Comment: "Primary key"},
				{Name: "secret", Type: "text", Comment: "Sensitive data here"},
			},
		},
		{
			Name: "orders",
			Columns: []schema.Column{
				{Name: "id", Type: "integer"},
				{Name: "total", Type: "numeric", Comment: "Price in cents"},
			},
		},
	}

	// Test with comments disabled (default)
	filtered := filterSchemaComments(tables, false)

	for _, table := range filtered {
		for _, col := range table.Columns {
			if col.Comment != "" {
				t.Errorf("expected empty comment for %s.%s, got %q", table.Name, col.Name, col.Comment)
			}
		}
	}
}

func TestFilterSchemaComments_PreservesComments(t *testing.T) {
	tables := []schema.Table{
		{
			Name: "users",
			Columns: []schema.Column{
				{Name: "id", Type: "integer", Comment: "Primary key"},
				{Name: "email", Type: "text", Comment: "User email"},
			},
		},
	}

	// Test with comments enabled
	filtered := filterSchemaComments(tables, true)

	if filtered[0].Columns[0].Comment != "Primary key" {
		t.Errorf("expected comment 'Primary key', got %q", filtered[0].Columns[0].Comment)
	}
	if filtered[0].Columns[1].Comment != "User email" {
		t.Errorf("expected comment 'User email', got %q", filtered[0].Columns[1].Comment)
	}
}

func TestFilterSchemaComments_EmptyTables(t *testing.T) {
	var tables []schema.Table

	// Should not panic on empty/nil slice
	filtered := filterSchemaComments(tables, false)

	// Nil input returns nil (which is fine for JSON serialization as empty array)
	if len(filtered) != 0 {
		t.Errorf("expected 0 tables, got %d", len(filtered))
	}
}

// -----------------------------------------------------------------------------
// Health Handler Tests
// -----------------------------------------------------------------------------

func TestHealth_ReturnsOK(t *testing.T) {
	h, _, cleanup := setupTestHandler(t)
	defer cleanup()

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rr := httptest.NewRecorder()

	h.Health(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected status %d, got %d", http.StatusOK, rr.Code)
	}

	assertJSONContentType(t, rr)
	resp := parseResponse(t, rr.Body.Bytes())

	if !resp.Success {
		t.Error("expected success=true")
	}

	data, ok := resp.Data.(map[string]interface{})
	if !ok {
		t.Fatalf("expected data to be map, got %T", resp.Data)
	}

	status, ok := data["status"].(string)
	if !ok || status != StatusOK {
		t.Errorf("expected status=%s, got %v", StatusOK, data["status"])
	}

	// Verify timestamp is present and valid
	timestamp, ok := data["timestamp"].(string)
	if !ok || timestamp == "" {
		t.Error("expected timestamp to be present")
	}
}

// -----------------------------------------------------------------------------
// Ready Handler Tests
// -----------------------------------------------------------------------------

func TestReady_DatabaseHealthy(t *testing.T) {
	h, mock, cleanup := setupTestHandler(t)
	defer cleanup()

	// Expect a ping to the database
	mock.ExpectPing()

	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	rr := httptest.NewRecorder()

	h.Ready(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected status %d, got %d: %s", http.StatusOK, rr.Code, rr.Body.String())
	}

	resp := parseResponse(t, rr.Body.Bytes())
	data := resp.Data.(map[string]interface{})

	status := data["status"].(string)
	if status != StatusOK {
		t.Errorf("expected status=%s, got %s", StatusOK, status)
	}

	checks := data["checks"].(map[string]interface{})
	dbCheck := checks["database"].(map[string]interface{})
	if dbCheck["status"] != StatusOK {
		t.Errorf("expected database status=%s, got %v", StatusOK, dbCheck["status"])
	}
}

func TestReady_DatabaseUnhealthy(t *testing.T) {
	h, mock, cleanup := setupTestHandler(t)
	defer cleanup()

	// Database ping fails
	mock.ExpectPing().WillReturnError(errors.New("connection refused"))

	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	rr := httptest.NewRecorder()

	h.Ready(rr, req)

	if rr.Code != http.StatusServiceUnavailable {
		t.Errorf("expected status %d, got %d", http.StatusServiceUnavailable, rr.Code)
	}

	resp := parseResponse(t, rr.Body.Bytes())
	data := resp.Data.(map[string]interface{})

	status := data["status"].(string)
	if status != StatusUnhealthy {
		t.Errorf("expected status=%s, got %s", StatusUnhealthy, status)
	}

	checks := data["checks"].(map[string]interface{})
	dbCheck := checks["database"].(map[string]interface{})
	if dbCheck["status"] != StatusUnhealthy {
		t.Errorf("expected database status=%s, got %v", StatusUnhealthy, dbCheck["status"])
	}
	if dbCheck["error"] == nil || dbCheck["error"] == "" {
		t.Error("expected error message for unhealthy database")
	}
}

// -----------------------------------------------------------------------------
// Index Handler Tests
// -----------------------------------------------------------------------------

func TestIndex_ReturnsHTML(t *testing.T) {
	h, _, cleanup := setupTestHandler(t)
	defer cleanup()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rr := httptest.NewRecorder()

	h.Index(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected status %d, got %d", http.StatusOK, rr.Code)
	}

	assertHTMLContentType(t, rr)

	body := rr.Body.String()
	if !strings.Contains(body, "<html>") {
		t.Error("expected HTML content")
	}
	if !strings.Contains(body, "SELECT 1;") {
		t.Error("expected default query to be rendered")
	}
	if !strings.Contains(body, "100") {
		t.Error("expected default limit to be rendered")
	}
}

func TestIndex_TemplateError(t *testing.T) {
	// Create handler with a template that will fail
	db, _, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Template that references a field that doesn't exist
	badTmpl := template.Must(template.New("bad").Parse(`{{.NonExistentField}}`))

	h := NewHandler(db, badTmpl, schema.NewCache(), nil, testConfig())

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rr := httptest.NewRecorder()

	h.Index(rr, req)

	if rr.Code != http.StatusInternalServerError {
		t.Errorf("expected status %d, got %d", http.StatusInternalServerError, rr.Code)
	}
}

// -----------------------------------------------------------------------------
// GenerateSQL Handler Tests
// -----------------------------------------------------------------------------

func TestGenerateSQL_NoLLMConfigured(t *testing.T) {
	h, _, cleanup := setupTestHandler(t) // No LLM provider
	defer cleanup()

	body := `{"prompt": "Show all users"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/generate", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.GenerateSQL(rr, req)

	if rr.Code != http.StatusServiceUnavailable {
		t.Errorf("expected status %d, got %d", http.StatusServiceUnavailable, rr.Code)
	}

	resp := parseResponse(t, rr.Body.Bytes())
	if resp.Error == nil || resp.Error.Code != response.CodeServiceUnavailable {
		t.Errorf("expected service unavailable error, got %+v", resp.Error)
	}
}

func TestGenerateSQL_InvalidJSON(t *testing.T) {
	llmProvider := &mockLLMProvider{response: llm.GenerateResponse{SQL: "SELECT 1"}}
	h, _, cleanup := setupTestHandlerWithLLM(t, llmProvider)
	defer cleanup()

	body := `{invalid}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/generate", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.GenerateSQL(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("expected status %d, got %d", http.StatusBadRequest, rr.Code)
	}

	resp := parseResponse(t, rr.Body.Bytes())
	if resp.Error == nil || resp.Error.Code != response.CodeInvalidJSON {
		t.Errorf("expected invalid JSON error, got %+v", resp.Error)
	}
}

func TestGenerateSQL_EmptyPrompt(t *testing.T) {
	llmProvider := &mockLLMProvider{response: llm.GenerateResponse{SQL: "SELECT 1"}}
	h, _, cleanup := setupTestHandlerWithLLM(t, llmProvider)
	defer cleanup()

	body := `{"prompt": ""}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/generate", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.GenerateSQL(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("expected status %d, got %d", http.StatusBadRequest, rr.Code)
	}

	resp := parseResponse(t, rr.Body.Bytes())
	if resp.Error == nil || resp.Error.Code != response.CodeValidationError {
		t.Errorf("expected validation error, got %+v", resp.Error)
	}
}

func TestGenerateSQL_WhitespaceOnlyPrompt(t *testing.T) {
	llmProvider := &mockLLMProvider{response: llm.GenerateResponse{SQL: "SELECT 1"}}
	h, _, cleanup := setupTestHandlerWithLLM(t, llmProvider)
	defer cleanup()

	body := `{"prompt": "   \t\n  "}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/generate", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.GenerateSQL(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("expected status %d, got %d", http.StatusBadRequest, rr.Code)
	}
}

func TestGenerateSQL_Success(t *testing.T) {
	llmProvider := &mockLLMProvider{
		response: llm.GenerateResponse{
			SQL:    "SELECT id, name FROM users WHERE active = true",
			Tokens: 42,
		},
	}
	h, _, cleanup := setupTestHandlerWithLLM(t, llmProvider)
	defer cleanup()

	body := `{"prompt": "Show all active users"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/generate", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.GenerateSQL(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected status %d, got %d: %s", http.StatusOK, rr.Code, rr.Body.String())
	}

	resp := parseResponse(t, rr.Body.Bytes())
	if !resp.Success {
		t.Errorf("expected success=true, got error: %+v", resp.Error)
	}

	data := resp.Data.(map[string]interface{})
	sql := data["sql"].(string)
	if sql != "SELECT id, name FROM users WHERE active = true" {
		t.Errorf("unexpected SQL: %s", sql)
	}

	tokens := int(data["tokens"].(float64))
	if tokens != 42 {
		t.Errorf("expected tokens=42, got %d", tokens)
	}
}

func TestGenerateSQL_MissingInfo(t *testing.T) {
	llmProvider := &mockLLMProvider{
		response: llm.GenerateResponse{
			Missing: "I need more details about which user field you want to filter on.",
			Tokens:  15,
		},
	}
	h, _, cleanup := setupTestHandlerWithLLM(t, llmProvider)
	defer cleanup()

	body := `{"prompt": "Find users"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/generate", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.GenerateSQL(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected status %d, got %d", http.StatusOK, rr.Code)
	}

	resp := parseResponse(t, rr.Body.Bytes())
	if !resp.Success {
		t.Errorf("expected success=true")
	}

	data := resp.Data.(map[string]interface{})
	if data["sql"] != nil && data["sql"] != "" {
		t.Error("expected no SQL when missing info")
	}
	if data["missing"] == nil || data["missing"] == "" {
		t.Error("expected missing field to be populated")
	}
}

func TestGenerateSQL_LLMError(t *testing.T) {
	llmProvider := &mockLLMProvider{
		err: errors.New("API rate limit exceeded"),
	}
	h, _, cleanup := setupTestHandlerWithLLM(t, llmProvider)
	defer cleanup()

	body := `{"prompt": "Show users"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/generate", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.GenerateSQL(rr, req)

	if rr.Code != http.StatusInternalServerError {
		t.Errorf("expected status %d, got %d", http.StatusInternalServerError, rr.Code)
	}

	resp := parseResponse(t, rr.Body.Bytes())
	if resp.Error == nil || resp.Error.Code != response.CodeLLMError {
		t.Errorf("expected LLM error, got %+v", resp.Error)
	}
}

func TestGenerateSQL_InvalidGeneratedQuery(t *testing.T) {
	// LLM generates a dangerous query that fails validation
	llmProvider := &mockLLMProvider{
		response: llm.GenerateResponse{
			SQL:    "DROP TABLE users; SELECT 1",
			Tokens: 10,
		},
	}
	h, _, cleanup := setupTestHandlerWithLLM(t, llmProvider)
	defer cleanup()

	body := `{"prompt": "Delete all users"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/generate", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.GenerateSQL(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("expected status %d, got %d", http.StatusBadRequest, rr.Code)
	}

	resp := parseResponse(t, rr.Body.Bytes())
	if resp.Error == nil || resp.Error.Code != response.CodeValidationError {
		t.Errorf("expected validation error for invalid generated query, got %+v", resp.Error)
	}
}

// -----------------------------------------------------------------------------
// Helper Function Tests
// -----------------------------------------------------------------------------

func TestCursorMatchesOrderBy(t *testing.T) {
	tests := []struct {
		name      string
		columns   []string
		ascending []bool
		values    []any
		obColumns []string
		obAsc     []bool
		expected  bool
	}{
		{
			name:      "matching single column",
			columns:   []string{"id"},
			ascending: []bool{true},
			values:    []any{10},
			obColumns: []string{"id"},
			obAsc:     []bool{true},
			expected:  true,
		},
		{
			name:      "mismatched column count",
			columns:   []string{"id", "name"},
			ascending: []bool{true, true},
			values:    []any{10, "test"},
			obColumns: []string{"id"},
			obAsc:     []bool{true},
			expected:  false,
		},
		{
			name:      "mismatched column name",
			columns:   []string{"user_id"},
			ascending: []bool{true},
			values:    []any{10},
			obColumns: []string{"id"},
			obAsc:     []bool{true},
			expected:  false,
		},
		{
			name:      "mismatched sort direction",
			columns:   []string{"id"},
			ascending: []bool{false},
			values:    []any{10},
			obColumns: []string{"id"},
			obAsc:     []bool{true},
			expected:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &cursor.Cursor{
				Columns:   tt.columns,
				Ascending: tt.ascending,
				Values:    tt.values,
			}
			orderBy := &cursor.OrderByInfo{
				Columns:   tt.obColumns,
				Ascending: tt.obAsc,
			}

			result := cursorMatchesOrderBy(c, orderBy)
			if result != tt.expected {
				t.Errorf("expected %v, got %v", tt.expected, result)
			}
		})
	}
}

func TestRowToMap(t *testing.T) {
	columns := []string{"id", "name", "email"}
	values := []any{1, "Alice", "alice@example.com"}

	result, duplicates := rowToMap(columns, values)

	if duplicates != nil {
		t.Errorf("expected no duplicates, got %v", duplicates)
	}
	if len(result) != 3 {
		t.Errorf("expected 3 entries, got %d", len(result))
	}
	if result["id"] != 1 {
		t.Errorf("expected id=1, got %v", result["id"])
	}
	if result["name"] != "Alice" {
		t.Errorf("expected name=Alice, got %v", result["name"])
	}
	if result["email"] != "alice@example.com" {
		t.Errorf("expected email=alice@example.com, got %v", result["email"])
	}
}

func TestRowToMap_MismatchedLengths(t *testing.T) {
	columns := []string{"id", "name", "email", "extra"}
	values := []any{1, "Alice"} // Fewer values than columns

	result, duplicates := rowToMap(columns, values)

	if duplicates != nil {
		t.Errorf("expected no duplicates, got %v", duplicates)
	}
	// Should handle gracefully - only map columns that have values
	if result["id"] != 1 {
		t.Errorf("expected id=1, got %v", result["id"])
	}
	if result["name"] != "Alice" {
		t.Errorf("expected name=Alice, got %v", result["name"])
	}
	// These should not be in the map or be nil
	if _, ok := result["email"]; ok && result["email"] != nil {
		t.Errorf("expected email to be missing or nil, got %v", result["email"])
	}
}

// -----------------------------------------------------------------------------
// NewHandler Tests
// -----------------------------------------------------------------------------

func TestNewHandler(t *testing.T) {
	db, _, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	tmpl := testTemplate()
	schemaCache := schema.NewCache()
	cfg := testConfig()

	h := NewHandler(db, tmpl, schemaCache, nil, cfg)

	if h == nil {
		t.Fatal("expected non-nil handler")
	}
	if h.db != db {
		t.Error("db not set correctly")
	}
	if h.tmpl != tmpl {
		t.Error("template not set correctly")
	}
	if h.schema != schemaCache {
		t.Error("schema cache not set correctly")
	}
	if h.cfg != cfg {
		t.Error("config not set correctly")
	}
	if h.llm != nil {
		t.Error("expected nil LLM provider")
	}
}

func TestNewHandler_WithLLM(t *testing.T) {
	db, _, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	tmpl := testTemplate()
	schemaCache := schema.NewCache()
	cfg := testConfig()
	llmProvider := &mockLLMProvider{name: "test-provider"}

	h := NewHandler(db, tmpl, schemaCache, llmProvider, cfg)

	if h.llm == nil {
		t.Fatal("expected non-nil LLM provider")
	}
	if h.llm.Name() != "test-provider" {
		t.Errorf("expected LLM name 'test-provider', got %s", h.llm.Name())
	}
}

// -----------------------------------------------------------------------------
// Duplicate Column Detection Tests
// -----------------------------------------------------------------------------

func TestRowToMap_DuplicateColumns(t *testing.T) {
	// Simulates a JOIN result like: SELECT a.id, b.id FROM ...
	// The duplicate "id" column should return nil map and duplicate list
	columns := []string{"id", "name", "id"} // Duplicate "id"
	values := []any{1, "Alice", 2}

	result, duplicates := rowToMap(columns, values)

	// Should return nil map when duplicates exist
	if result != nil {
		t.Errorf("expected nil map when duplicates exist, got %v", result)
	}

	// Should return list of duplicate columns
	if duplicates == nil {
		t.Fatal("expected duplicates list, got nil")
	}
	if len(duplicates) != 1 {
		t.Errorf("expected 1 duplicate, got %d: %v", len(duplicates), duplicates)
	}
	if duplicates[0] != "id" {
		t.Errorf("expected duplicate column 'id', got %s", duplicates[0])
	}
}

func TestRowToMap_MultipleDuplicates(t *testing.T) {
	// Multiple columns duplicated
	columns := []string{"id", "name", "id", "status", "name"}
	values := []any{1, "Alice", 2, "active", "Bob"}

	result, duplicates := rowToMap(columns, values)

	// Should return nil map when duplicates exist
	if result != nil {
		t.Errorf("expected nil map when duplicates exist, got %v", result)
	}

	// Should return list of all duplicate columns
	if duplicates == nil {
		t.Fatal("expected duplicates list, got nil")
	}
	if len(duplicates) != 2 {
		t.Errorf("expected 2 duplicates, got %d: %v", len(duplicates), duplicates)
	}
	// Verify both id and name are reported
	foundID, foundName := false, false
	for _, dup := range duplicates {
		if dup == "id" {
			foundID = true
		}
		if dup == "name" {
			foundName = true
		}
	}
	if !foundID {
		t.Error("expected 'id' in duplicates list")
	}
	if !foundName {
		t.Error("expected 'name' in duplicates list")
	}
}

func TestQuery_DuplicateColumnsFallsBackToOffsetMode(t *testing.T) {
	h, mock, cleanup := setupTestHandler(t)
	defer cleanup()

	// Setup mock to return duplicate column names (simulates JOIN without aliases)
	// e.g., SELECT a.id, b.id FROM a JOIN b - both columns named "id"
	mock.ExpectBegin()
	rows := sqlmock.NewRows([]string{"id", "name", "id"}). // Duplicate "id" column
									AddRow(1, "Alice", 10).
									AddRow(2, "Bob", 20).
									AddRow(3, "Charlie", 30) // Third row triggers hasMore
	mock.ExpectQuery("SELECT").WillReturnRows(rows)
	mock.ExpectRollback()

	// Query with ORDER BY to enable cursor pagination
	body := `{"query": "SELECT a.id, name, b.id FROM users a JOIN orders b ON a.id = b.user_id ORDER BY id", "limit": 2}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/query", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()

	h.Query(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected status %d, got %d: %s", http.StatusOK, rr.Code, rr.Body.String())
	}

	resp := parseResponse(t, rr.Body.Bytes())

	if !resp.Success {
		t.Errorf("expected success=true, got error: %+v", resp.Error)
	}

	// Verify data is returned
	data, ok := resp.Data.(map[string]interface{})
	if !ok {
		t.Fatalf("expected data to be map, got %T", resp.Data)
	}

	rowsData, ok := data["rows"].([]interface{})
	if !ok || len(rowsData) != 2 {
		t.Errorf("expected 2 rows, got %v", rowsData)
	}

	// Key assertion: hasMore should be true, and offset cursor should be returned
	// (dual-mode pagination falls back to offset mode when keyset fails)
	if resp.Meta == nil {
		t.Fatal("expected meta to be present")
	}
	if !resp.Meta.HasMore {
		t.Error("expected has_more=true when results exceed limit")
	}
	if resp.Meta.NextCursor == "" {
		t.Error("expected offset cursor when duplicate columns cause keyset fallback")
	}

	// Verify offset mode was selected and reason is explained
	if resp.Meta.PaginationMode != "offset" {
		t.Errorf("expected pagination_mode=offset for duplicate columns, got %s", resp.Meta.PaginationMode)
	}
	if resp.Meta.PaginationReason == "" {
		t.Error("expected pagination_reason to explain offset mode selection")
	}
	if !strings.Contains(resp.Meta.PaginationReason, "duplicate column") {
		t.Errorf("expected pagination_reason to mention duplicate columns, got: %s", resp.Meta.PaginationReason)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

// -----------------------------------------------------------------------------
// Dual-Mode Pagination Tests
// -----------------------------------------------------------------------------

func TestQuery_KeysetModeForSimpleQuery(t *testing.T) {
	h, mock, cleanup := setupTestHandler(t)
	defer cleanup()

	// Query with ORDER BY should use keyset mode
	rows := sqlmock.NewRows([]string{"id", "name"}).
		AddRow(1, "Alice").
		AddRow(2, "Bob").
		AddRow(3, "Charlie") // 3rd row triggers hasMore

	mock.ExpectBegin()
	// Simple query with ORDER BY - keyset pagination injects LIMIT
	mock.ExpectQuery(`SELECT \* FROM users ORDER BY id LIMIT 3`).WillReturnRows(rows)
	mock.ExpectRollback()

	body := `{"query": "SELECT * FROM users ORDER BY id", "limit": 2}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/query", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.Query(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rr.Code, rr.Body.String())
	}

	resp := parseResponse(t, rr.Body.Bytes())
	if !resp.Success {
		t.Fatalf("expected success, got error: %+v", resp.Error)
	}

	// Verify keyset mode
	if resp.Meta.PaginationMode != "keyset" {
		t.Errorf("expected pagination_mode=keyset, got %s", resp.Meta.PaginationMode)
	}

	// Verify cursor was created
	if resp.Meta.HasMore && resp.Meta.NextCursor == "" {
		t.Error("expected next_cursor when has_more=true in keyset mode")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestQuery_OffsetModeForQueryWithoutOrderBy(t *testing.T) {
	h, mock, cleanup := setupTestHandler(t)
	defer cleanup()

	// Query without ORDER BY should use offset mode
	rows := sqlmock.NewRows([]string{"id", "name"}).
		AddRow(1, "Alice").
		AddRow(2, "Bob").
		AddRow(3, "Charlie") // 3rd row triggers hasMore

	mock.ExpectBegin()
	// Offset mode wraps the query
	mock.ExpectQuery(`SELECT \* FROM \(SELECT \* FROM users\) AS _paged LIMIT 3`).WillReturnRows(rows)
	mock.ExpectRollback()

	body := `{"query": "SELECT * FROM users", "limit": 2}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/query", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.Query(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rr.Code, rr.Body.String())
	}

	resp := parseResponse(t, rr.Body.Bytes())
	if !resp.Success {
		t.Fatalf("expected success, got error: %+v", resp.Error)
	}

	// Verify offset mode
	if resp.Meta.PaginationMode != "offset" {
		t.Errorf("expected pagination_mode=offset, got %s", resp.Meta.PaginationMode)
	}

	// Verify cursor was created (offset mode can always create cursors)
	if resp.Meta.HasMore && resp.Meta.NextCursor == "" {
		t.Error("expected next_cursor when has_more=true in offset mode")
	}

	// Pagination should NOT be disabled in offset mode
	if resp.Meta.PaginationDisabled {
		t.Error("pagination_disabled should be false in offset mode")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestQuery_OffsetCursorContinuation(t *testing.T) {
	h, mock, cleanup := setupTestHandler(t)
	defer cleanup()

	// Create an offset cursor for page 2 (offset=2)
	offsetCursor := cursor.CreateOffsetCursor(2)
	cursorStr := cursor.Encode(offsetCursor)

	rows := sqlmock.NewRows([]string{"id", "name"}).
		AddRow(3, "Charlie").
		AddRow(4, "Diana").
		AddRow(5, "Eve") // 3rd row triggers hasMore

	mock.ExpectBegin()
	// Offset cursor should wrap with OFFSET
	mock.ExpectQuery(`SELECT \* FROM \(SELECT \* FROM users\) AS _paged LIMIT 3 OFFSET 2`).WillReturnRows(rows)
	mock.ExpectRollback()

	body := `{"query": "SELECT * FROM users", "cursor": "` + cursorStr + `", "limit": 2}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/query", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.Query(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rr.Code, rr.Body.String())
	}

	resp := parseResponse(t, rr.Body.Bytes())
	if !resp.Success {
		t.Fatalf("expected success, got error: %+v", resp.Error)
	}

	// Verify offset mode
	if resp.Meta.PaginationMode != "offset" {
		t.Errorf("expected pagination_mode=offset, got %s", resp.Meta.PaginationMode)
	}

	// Verify has_more and next_cursor
	if !resp.Meta.HasMore {
		t.Error("expected has_more=true")
	}
	if resp.Meta.NextCursor == "" {
		t.Error("expected next_cursor for page 3")
	}

	// Decode next cursor and verify offset is 4 (2 + 2 rows returned)
	nextCursor, err := cursor.Decode(resp.Meta.NextCursor)
	if err != nil {
		t.Fatalf("failed to decode next cursor: %v", err)
	}
	if nextCursor.Offset != 4 {
		t.Errorf("expected next cursor offset=4, got %d", nextCursor.Offset)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestQuery_HasMoreOnlyTrueWhenNextCursorExists(t *testing.T) {
	h, mock, cleanup := setupTestHandler(t)
	defer cleanup()

	// Return exactly limit rows (no hasMore)
	rows := sqlmock.NewRows([]string{"id", "name"}).
		AddRow(1, "Alice").
		AddRow(2, "Bob")

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT \* FROM users ORDER BY id LIMIT 3`).WillReturnRows(rows)
	mock.ExpectRollback()

	body := `{"query": "SELECT * FROM users ORDER BY id", "limit": 2}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/query", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.Query(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rr.Code, rr.Body.String())
	}

	resp := parseResponse(t, rr.Body.Bytes())

	// Verify has_more is false and no cursor
	if resp.Meta.HasMore {
		t.Error("expected has_more=false when no more rows")
	}
	if resp.Meta.NextCursor != "" {
		t.Errorf("expected no next_cursor when has_more=false, got %s", resp.Meta.NextCursor)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestQuery_KeysetCursorWithoutOrderByFails(t *testing.T) {
	h, _, cleanup := setupTestHandler(t)
	defer cleanup()

	// Create a keyset cursor (has Values, Columns, Ascending)
	keysetCursor := &cursor.Cursor{
		Values:    []any{10},
		Columns:   []string{"id"},
		Ascending: []bool{true},
	}
	cursorStr := cursor.Encode(keysetCursor)

	// Query without ORDER BY - keyset cursor should fail
	body := `{"query": "SELECT * FROM users", "cursor": "` + cursorStr + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/query", strings.NewReader(body))
	rr := httptest.NewRecorder()

	h.Query(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("expected status 400, got %d: %s", rr.Code, rr.Body.String())
	}

	resp := parseResponse(t, rr.Body.Bytes())
	if resp.Error == nil {
		t.Error("expected error for keyset cursor without ORDER BY")
	}
	if resp.Error != nil && !strings.Contains(resp.Error.Message, "keyset cursor requires parseable ORDER BY") {
		t.Errorf("expected error about keyset cursor needing ORDER BY, got: %s", resp.Error.Message)
	}
}
