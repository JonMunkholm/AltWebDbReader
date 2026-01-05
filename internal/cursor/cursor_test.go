package cursor

import (
	"encoding/json"
	"strings"
	"testing"
)

// =============================================================================
// Encode/Decode Tests
// =============================================================================

func TestEncodeDecode_Roundtrip(t *testing.T) {
	tests := []struct {
		name   string
		cursor *Cursor
	}{
		{
			name: "single column ASC",
			cursor: &Cursor{
				Values:    []any{100},
				Columns:   []string{"id"},
				Ascending: []bool{true},
			},
		},
		{
			name: "single column DESC",
			cursor: &Cursor{
				Values:    []any{"zulu"},
				Columns:   []string{"name"},
				Ascending: []bool{false},
			},
		},
		{
			name: "multiple columns mixed direction",
			cursor: &Cursor{
				Values:    []any{42, "hello", 3.14},
				Columns:   []string{"id", "name", "score"},
				Ascending: []bool{true, false, true},
			},
		},
		{
			name: "with nil value",
			cursor: &Cursor{
				Values:    []any{100, nil, "test"},
				Columns:   []string{"id", "deleted_at", "name"},
				Ascending: []bool{true, true, true},
			},
		},
		{
			name: "table.column format",
			cursor: &Cursor{
				Values:    []any{1},
				Columns:   []string{"users.id"},
				Ascending: []bool{true},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			encoded := Encode(tt.cursor)
			if encoded == "" {
				t.Fatal("Encode returned empty string")
			}

			decoded, err := Decode(encoded)
			if err != nil {
				t.Fatalf("Decode error: %v", err)
			}

			if len(decoded.Values) != len(tt.cursor.Values) {
				t.Fatalf("Values length mismatch: got %d, want %d", len(decoded.Values), len(tt.cursor.Values))
			}
			if len(decoded.Columns) != len(tt.cursor.Columns) {
				t.Fatalf("Columns length mismatch: got %d, want %d", len(decoded.Columns), len(tt.cursor.Columns))
			}
			if len(decoded.Ascending) != len(tt.cursor.Ascending) {
				t.Fatalf("Ascending length mismatch: got %d, want %d", len(decoded.Ascending), len(tt.cursor.Ascending))
			}

			for i := range tt.cursor.Columns {
				if decoded.Columns[i] != tt.cursor.Columns[i] {
					t.Errorf("Column[%d] mismatch: got %q, want %q", i, decoded.Columns[i], tt.cursor.Columns[i])
				}
				if decoded.Ascending[i] != tt.cursor.Ascending[i] {
					t.Errorf("Ascending[%d] mismatch: got %v, want %v", i, decoded.Ascending[i], tt.cursor.Ascending[i])
				}
			}
		})
	}
}

func TestEncode_NilCursor(t *testing.T) {
	result := Encode(nil)
	if result != "" {
		t.Errorf("Encode(nil) = %q, want empty string", result)
	}
}

// TestEncodeDecode_LargeInt64Precision verifies that large int64 values
// beyond float64's safe integer range (2^53) are preserved without precision loss.
// This is critical for cursor pagination with large auto-increment IDs.
func TestEncodeDecode_LargeInt64Precision(t *testing.T) {
	tests := []struct {
		name  string
		value int64
	}{
		{
			name:  "just above float64 safe integer",
			value: 9007199254740993, // 2^53 + 1
		},
		{
			name:  "large ID typical in production",
			value: 9223372036854775807, // max int64
		},
		{
			name:  "moderately large ID",
			value: 123456789012345678,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cursor := &Cursor{
				Values:    []any{tt.value},
				Columns:   []string{"id"},
				Ascending: []bool{true},
			}

			encoded := Encode(cursor)
			if encoded == "" {
				t.Fatal("Encode returned empty string")
			}

			decoded, err := Decode(encoded)
			if err != nil {
				t.Fatalf("Decode error: %v", err)
			}

			// The decoded value will be json.Number, which is a string.
			// Verify we can convert it back to the exact int64.
			got, ok := decoded.Values[0].(json.Number)
			if !ok {
				t.Fatalf("decoded value type = %T, want json.Number", decoded.Values[0])
			}

			gotInt, err := got.Int64()
			if err != nil {
				t.Fatalf("Int64() error: %v", err)
			}

			if gotInt != tt.value {
				t.Errorf("value = %d, want %d (precision lost!)", gotInt, tt.value)
			}
		})
	}
}

func TestEncode_EmptyValues(t *testing.T) {
	c := &Cursor{
		Values:    []any{},
		Columns:   []string{},
		Ascending: []bool{},
	}
	result := Encode(c)
	if result != "" {
		t.Errorf("Encode(empty) = %q, want empty string", result)
	}
}

func TestDecode_EmptyString(t *testing.T) {
	result, err := Decode("")
	if err != nil {
		t.Errorf("Decode(\"\") error: %v", err)
	}
	if result != nil {
		t.Errorf("Decode(\"\") = %+v, want nil", result)
	}
}

func TestDecode_InvalidBase64(t *testing.T) {
	_, err := Decode("not-valid-base64!!!")
	if err != ErrInvalidCursor {
		t.Errorf("Decode(invalid base64) error = %v, want ErrInvalidCursor", err)
	}
}

func TestDecode_InvalidJSON(t *testing.T) {
	// Valid base64 but invalid JSON
	encoded := "bm90LWpzb24="
	_, err := Decode(encoded)
	if err != ErrInvalidCursor {
		t.Errorf("Decode(invalid JSON) error = %v, want ErrInvalidCursor", err)
	}
}

func TestDecode_OversizedInput(t *testing.T) {
	// Create a cursor string that exceeds max length (4096 chars)
	oversized := strings.Repeat("A", 5000)
	_, err := Decode(oversized)
	if err != ErrInvalidCursor {
		t.Errorf("Decode(oversized) error = %v, want ErrInvalidCursor", err)
	}
}

func TestDecode_MismatchedLengths(t *testing.T) {
	// Manually create invalid cursor with mismatched lengths
	c := &Cursor{
		Values:    []any{1, 2},
		Columns:   []string{"a"}, // Wrong length
		Ascending: []bool{true},
	}
	encoded := Encode(c)
	// Force encode despite empty check
	if encoded == "" {
		// Create directly via base64
		t.Skip("Cannot create mismatched cursor via Encode")
	}

	_, err := Decode(encoded)
	if err != ErrInvalidCursor {
		t.Errorf("Decode(mismatched) error = %v, want ErrInvalidCursor", err)
	}
}

func TestDecode_InvalidColumnName(t *testing.T) {
	tests := []struct {
		name   string
		column string
	}{
		{"SQL injection attempt", "id; DROP TABLE users"},
		{"special characters", "col$name"},
		{"starts with number", "1column"},
		{"empty column", ""},
		{"too long", strings.Repeat("a", 200)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &Cursor{
				Values:    []any{1},
				Columns:   []string{tt.column},
				Ascending: []bool{true},
			}
			encoded := Encode(c)
			if encoded == "" {
				t.Skip("Encode returned empty")
			}

			_, err := Decode(encoded)
			if err != ErrInvalidColumnName {
				t.Errorf("Decode with column %q error = %v, want ErrInvalidColumnName", tt.column, err)
			}
		})
	}
}

// =============================================================================
// BuildWhereClause Tests
// =============================================================================

func TestBuildWhereClause_NilCursor(t *testing.T) {
	clause, args, _ := BuildWhereClause(nil)
	if clause != "" {
		t.Errorf("BuildWhereClause(nil) clause = %q, want empty", clause)
	}
	if len(args) != 0 {
		t.Errorf("BuildWhereClause(nil) args = %v, want empty", args)
	}
}

func TestBuildWhereClause_SingleColumnASC(t *testing.T) {
	c := &Cursor{
		Values:    []any{100},
		Columns:   []string{"id"},
		Ascending: []bool{true},
	}

	clause, args, _ := BuildWhereClause(c)

	expectedClause := "id > $1"
	if clause != expectedClause {
		t.Errorf("clause = %q, want %q", clause, expectedClause)
	}
	if len(args) != 1 || args[0] != 100 {
		t.Errorf("args = %v, want [100]", args)
	}
}

func TestBuildWhereClause_SingleColumnDESC(t *testing.T) {
	c := &Cursor{
		Values:    []any{"zebra"},
		Columns:   []string{"name"},
		Ascending: []bool{false},
	}

	clause, args, _ := BuildWhereClause(c)

	expectedClause := "name < $1"
	if clause != expectedClause {
		t.Errorf("clause = %q, want %q", clause, expectedClause)
	}
	if len(args) != 1 || args[0] != "zebra" {
		t.Errorf("args = %v, want [zebra]", args)
	}
}

func TestBuildWhereClause_TwoColumnsASC(t *testing.T) {
	c := &Cursor{
		Values:    []any{100, "alice"},
		Columns:   []string{"id", "name"},
		Ascending: []bool{true, true},
	}

	clause, args, _ := BuildWhereClause(c)

	// (id > $1) OR (id = $2 AND name > $3)
	expectedClause := "(id > $1) OR (id = $2 AND name > $3)"
	if clause != expectedClause {
		t.Errorf("clause = %q, want %q", clause, expectedClause)
	}
	if len(args) != 3 {
		t.Fatalf("args length = %d, want 3", len(args))
	}
	if args[0] != 100 || args[1] != 100 || args[2] != "alice" {
		t.Errorf("args = %v, want [100, 100, alice]", args)
	}
}

func TestBuildWhereClause_MixedDirections(t *testing.T) {
	c := &Cursor{
		Values:    []any{"2024-01-15", 42},
		Columns:   []string{"created_at", "id"},
		Ascending: []bool{false, true}, // DESC, ASC
	}

	clause, args, _ := BuildWhereClause(c)

	// (created_at < $1) OR (created_at = $2 AND id > $3)
	expectedClause := "(created_at < $1) OR (created_at = $2 AND id > $3)"
	if clause != expectedClause {
		t.Errorf("clause = %q, want %q", clause, expectedClause)
	}
	if len(args) != 3 {
		t.Fatalf("args length = %d, want 3", len(args))
	}
}

func TestBuildWhereClause_ThreeColumns(t *testing.T) {
	c := &Cursor{
		Values:    []any{"A", 10, "x"},
		Columns:   []string{"a", "b", "c"},
		Ascending: []bool{true, true, true},
	}

	clause, args, _ := BuildWhereClause(c)

	// (a > $1) OR (a = $2 AND b > $3) OR (a = $4 AND b = $5 AND c > $6)
	expectedClause := "(a > $1) OR (a = $2 AND b > $3) OR (a = $4 AND b = $5 AND c > $6)"
	if clause != expectedClause {
		t.Errorf("clause = %q, want %q", clause, expectedClause)
	}
	if len(args) != 6 {
		t.Fatalf("args length = %d, want 6", len(args))
	}
}

// =============================================================================
// ParseOrderBy Tests
// =============================================================================

func TestParseOrderBy_Simple(t *testing.T) {
	tests := []struct {
		name              string
		query             string
		expectedColumns   []string
		expectedAscending []bool
	}{
		{
			name:              "single column no direction",
			query:             "SELECT * FROM users ORDER BY id",
			expectedColumns:   []string{"id"},
			expectedAscending: []bool{true},
		},
		{
			name:              "single column ASC",
			query:             "SELECT * FROM users ORDER BY id ASC",
			expectedColumns:   []string{"id"},
			expectedAscending: []bool{true},
		},
		{
			name:              "single column DESC",
			query:             "SELECT * FROM users ORDER BY id DESC",
			expectedColumns:   []string{"id"},
			expectedAscending: []bool{false},
		},
		{
			name:              "two columns",
			query:             "SELECT * FROM users ORDER BY name ASC, id DESC",
			expectedColumns:   []string{"name", "id"},
			expectedAscending: []bool{true, false},
		},
		{
			name:              "three columns mixed",
			query:             "SELECT * FROM users ORDER BY status DESC, created_at ASC, id",
			expectedColumns:   []string{"status", "created_at", "id"},
			expectedAscending: []bool{false, true, true},
		},
		{
			name:              "table qualified column",
			query:             "SELECT * FROM users u ORDER BY u.id ASC",
			expectedColumns:   []string{"u.id"},
			expectedAscending: []bool{true},
		},
		{
			name:              "with LIMIT",
			query:             "SELECT * FROM users ORDER BY id ASC LIMIT 10",
			expectedColumns:   []string{"id"},
			expectedAscending: []bool{true},
		},
		{
			name:              "with OFFSET",
			query:             "SELECT * FROM users ORDER BY id OFFSET 5",
			expectedColumns:   []string{"id"},
			expectedAscending: []bool{true},
		},
		{
			name:              "with LIMIT and OFFSET",
			query:             "SELECT * FROM users ORDER BY id LIMIT 10 OFFSET 5",
			expectedColumns:   []string{"id"},
			expectedAscending: []bool{true},
		},
		{
			name:              "lowercase order by",
			query:             "select * from users order by id desc",
			expectedColumns:   []string{"id"},
			expectedAscending: []bool{false},
		},
		{
			name:              "mixed case ORDER BY",
			query:             "SELECT * FROM users Order By id Desc",
			expectedColumns:   []string{"id"},
			expectedAscending: []bool{false},
		},
		{
			name:              "with WHERE clause",
			query:             "SELECT * FROM users WHERE active = true ORDER BY id",
			expectedColumns:   []string{"id"},
			expectedAscending: []bool{true},
		},
		{
			name:              "multiline query",
			query:             "SELECT *\nFROM users\nORDER BY\n  created_at DESC,\n  id ASC",
			expectedColumns:   []string{"created_at", "id"},
			expectedAscending: []bool{false, true},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ParseOrderBy(tt.query)
			if result == nil {
				t.Fatal("ParseOrderBy returned nil")
			}

			if len(result.Columns) != len(tt.expectedColumns) {
				t.Fatalf("Columns length = %d, want %d", len(result.Columns), len(tt.expectedColumns))
			}

			for i := range tt.expectedColumns {
				if result.Columns[i] != tt.expectedColumns[i] {
					t.Errorf("Columns[%d] = %q, want %q", i, result.Columns[i], tt.expectedColumns[i])
				}
				if result.Ascending[i] != tt.expectedAscending[i] {
					t.Errorf("Ascending[%d] = %v, want %v", i, result.Ascending[i], tt.expectedAscending[i])
				}
			}
		})
	}
}

func TestParseOrderBy_NoOrderBy(t *testing.T) {
	queries := []string{
		"SELECT * FROM users",
		"SELECT * FROM users WHERE id = 1",
		"SELECT * FROM users LIMIT 10",
		"SELECT id, order_by FROM users", // column named order_by
	}

	for _, query := range queries {
		result := ParseOrderBy(query)
		if result != nil {
			t.Errorf("ParseOrderBy(%q) = %+v, want nil", query, result)
		}
	}
}

// =============================================================================
// InjectWhereClause Tests
// =============================================================================

func TestInjectWhereClause_NilCursor(t *testing.T) {
	query := "SELECT * FROM users ORDER BY id"
	result, args, _ := InjectWhereClause(query, nil)

	if result != query {
		t.Errorf("result = %q, want %q", result, query)
	}
	if len(args) != 0 {
		t.Errorf("args = %v, want empty", args)
	}
}

func TestInjectWhereClause_NoExistingWhere(t *testing.T) {
	c := &Cursor{
		Values:    []any{100},
		Columns:   []string{"id"},
		Ascending: []bool{true},
	}
	query := "SELECT * FROM users ORDER BY id"

	result, args, _ := InjectWhereClause(query, c)

	expected := "SELECT * FROM users WHERE id > $1 ORDER BY id"
	if result != expected {
		t.Errorf("result = %q, want %q", result, expected)
	}
	if len(args) != 1 || args[0] != 100 {
		t.Errorf("args = %v, want [100]", args)
	}
}

func TestInjectWhereClause_WithExistingWhere(t *testing.T) {
	c := &Cursor{
		Values:    []any{100},
		Columns:   []string{"id"},
		Ascending: []bool{true},
	}
	query := "SELECT * FROM users WHERE active = true ORDER BY id"

	result, args, _ := InjectWhereClause(query, c)

	expected := "SELECT * FROM users WHERE active = true AND (id > $1) ORDER BY id"
	if result != expected {
		t.Errorf("result = %q, want %q", result, expected)
	}
	if len(args) != 1 || args[0] != 100 {
		t.Errorf("args = %v, want [100]", args)
	}
}

func TestInjectWhereClause_WithExistingPlaceholders(t *testing.T) {
	c := &Cursor{
		Values:    []any{100},
		Columns:   []string{"id"},
		Ascending: []bool{true},
	}
	query := "SELECT * FROM users WHERE status = $1 AND role = $2 ORDER BY id"

	result, args, _ := InjectWhereClause(query, c)

	// Placeholders should be renumbered to $3
	expected := "SELECT * FROM users WHERE status = $1 AND role = $2 AND (id > $3) ORDER BY id"
	if result != expected {
		t.Errorf("result = %q, want %q", result, expected)
	}
	if len(args) != 1 || args[0] != 100 {
		t.Errorf("args = %v, want [100]", args)
	}
}

func TestInjectWhereClause_MultiColumn(t *testing.T) {
	c := &Cursor{
		Values:    []any{"2024-01-15", 42},
		Columns:   []string{"created_at", "id"},
		Ascending: []bool{false, true},
	}
	query := "SELECT * FROM users ORDER BY created_at DESC, id ASC"

	result, args, _ := InjectWhereClause(query, c)

	expected := "SELECT * FROM users WHERE (created_at < $1) OR (created_at = $2 AND id > $3) ORDER BY created_at DESC, id ASC"
	if result != expected {
		t.Errorf("result = %q, want %q", result, expected)
	}
	if len(args) != 3 {
		t.Errorf("args length = %d, want 3", len(args))
	}
}

func TestInjectWhereClause_AllNullValues(t *testing.T) {
	// When all cursor values are NULL, InjectWhereClause should return ErrAllNullValues
	c := &Cursor{
		Values:    []any{nil, nil},
		Columns:   []string{"deleted_at", "updated_at"},
		Ascending: []bool{true, false},
	}
	query := "SELECT * FROM users ORDER BY deleted_at, updated_at DESC"

	result, args, err := InjectWhereClause(query, c)

	// Should return ErrAllNullValues
	if err != ErrAllNullValues {
		t.Errorf("err = %v, want ErrAllNullValues", err)
	}
	// Query should be unchanged
	if result != query {
		t.Errorf("result = %q, want unchanged query %q", result, query)
	}
	// No args should be returned
	if len(args) != 0 {
		t.Errorf("args = %v, want empty", args)
	}
}

// =============================================================================
// CreateFromRow Tests
// =============================================================================

func TestCreateFromRow_Simple(t *testing.T) {
	row := map[string]any{
		"id":   42,
		"name": "alice",
	}
	orderBy := &OrderByInfo{
		Columns:   []string{"id"},
		Ascending: []bool{true},
	}

	cursor := CreateFromRow(row, orderBy)

	if cursor == nil {
		t.Fatal("CreateFromRow returned nil")
	}
	if len(cursor.Values) != 1 || cursor.Values[0] != 42 {
		t.Errorf("Values = %v, want [42]", cursor.Values)
	}
	if len(cursor.Columns) != 1 || cursor.Columns[0] != "id" {
		t.Errorf("Columns = %v, want [id]", cursor.Columns)
	}
}

func TestCreateFromRow_MultipleColumns(t *testing.T) {
	row := map[string]any{
		"id":         100,
		"created_at": "2024-01-15T10:30:00Z",
		"name":       "bob",
	}
	orderBy := &OrderByInfo{
		Columns:   []string{"created_at", "id"},
		Ascending: []bool{false, true},
	}

	cursor := CreateFromRow(row, orderBy)

	if cursor == nil {
		t.Fatal("CreateFromRow returned nil")
	}
	if len(cursor.Values) != 2 {
		t.Fatalf("Values length = %d, want 2", len(cursor.Values))
	}
	if cursor.Values[0] != "2024-01-15T10:30:00Z" {
		t.Errorf("Values[0] = %v, want 2024-01-15T10:30:00Z", cursor.Values[0])
	}
	if cursor.Values[1] != 100 {
		t.Errorf("Values[1] = %v, want 100", cursor.Values[1])
	}
}

func TestCreateFromRow_MissingColumn(t *testing.T) {
	row := map[string]any{
		"id": 42,
	}
	orderBy := &OrderByInfo{
		Columns:   []string{"nonexistent"},
		Ascending: []bool{true},
	}

	cursor := CreateFromRow(row, orderBy)

	if cursor != nil {
		t.Errorf("CreateFromRow = %+v, want nil for missing column", cursor)
	}
}

func TestCreateFromRow_NilOrderBy(t *testing.T) {
	row := map[string]any{"id": 42}
	cursor := CreateFromRow(row, nil)

	if cursor != nil {
		t.Errorf("CreateFromRow = %+v, want nil for nil orderBy", cursor)
	}
}

func TestCreateFromRow_QualifiedColumnName(t *testing.T) {
	// Result columns are keyed by label ("id"), but ORDER BY uses "t.id"
	row := map[string]any{
		"id":   42,
		"name": "alice",
	}
	orderBy := &OrderByInfo{
		Columns:   []string{"t.id"},
		Ascending: []bool{true},
	}

	cursor := CreateFromRow(row, orderBy)

	if cursor == nil {
		t.Fatal("CreateFromRow returned nil for qualified column name")
	}
	if len(cursor.Values) != 1 || cursor.Values[0] != 42 {
		t.Errorf("Values = %v, want [42]", cursor.Values)
	}
	// Cursor should preserve the original qualified column name for WHERE clause
	if len(cursor.Columns) != 1 || cursor.Columns[0] != "t.id" {
		t.Errorf("Columns = %v, want [t.id]", cursor.Columns)
	}
}

func TestCreateFromRow_MultipleQualifiedColumns(t *testing.T) {
	// Simulates: SELECT u.id, u.name FROM users u ORDER BY u.name DESC, u.id ASC
	row := map[string]any{
		"id":   100,
		"name": "zara",
	}
	orderBy := &OrderByInfo{
		Columns:   []string{"u.name", "u.id"},
		Ascending: []bool{false, true},
	}

	cursor := CreateFromRow(row, orderBy)

	if cursor == nil {
		t.Fatal("CreateFromRow returned nil")
	}
	if len(cursor.Values) != 2 {
		t.Fatalf("Values length = %d, want 2", len(cursor.Values))
	}
	if cursor.Values[0] != "zara" {
		t.Errorf("Values[0] = %v, want zara", cursor.Values[0])
	}
	if cursor.Values[1] != 100 {
		t.Errorf("Values[1] = %v, want 100", cursor.Values[1])
	}
	// Verify qualified names are preserved
	if cursor.Columns[0] != "u.name" || cursor.Columns[1] != "u.id" {
		t.Errorf("Columns = %v, want [u.name, u.id]", cursor.Columns)
	}
}

func TestCreateFromRow_MixedQualifiedAndUnqualified(t *testing.T) {
	// Some columns qualified, some not
	row := map[string]any{
		"id":         42,
		"created_at": "2024-01-15",
	}
	orderBy := &OrderByInfo{
		Columns:   []string{"t.created_at", "id"},
		Ascending: []bool{false, true},
	}

	cursor := CreateFromRow(row, orderBy)

	if cursor == nil {
		t.Fatal("CreateFromRow returned nil")
	}
	if cursor.Values[0] != "2024-01-15" || cursor.Values[1] != 42 {
		t.Errorf("Values = %v, want [2024-01-15, 42]", cursor.Values)
	}
}

func TestCreateFromRow_SchemaQualifiedColumn(t *testing.T) {
	// Schema-qualified: schema.table.column -> column
	row := map[string]any{
		"id": 99,
	}
	orderBy := &OrderByInfo{
		Columns:   []string{"public.users.id"},
		Ascending: []bool{true},
	}

	cursor := CreateFromRow(row, orderBy)

	if cursor == nil {
		t.Fatal("CreateFromRow returned nil for schema-qualified column")
	}
	if cursor.Values[0] != 99 {
		t.Errorf("Values[0] = %v, want 99", cursor.Values[0])
	}
}

// =============================================================================
// normalizeColumnName Tests
// =============================================================================

func TestNormalizeColumnName(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"id", "id"},
		{"t.id", "id"},
		{"users.id", "id"},
		{"u.created_at", "created_at"},
		{"public.users.id", "id"},
		{"schema.table.column", "column"},
		{"", ""},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			result := normalizeColumnName(tt.input)
			if result != tt.expected {
				t.Errorf("normalizeColumnName(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

// =============================================================================
// splitOrderByColumns Tests
// =============================================================================

func TestSplitOrderByColumns(t *testing.T) {
	tests := []struct {
		input    string
		expected []string
	}{
		{"id", []string{"id"}},
		{"id, name", []string{"id", "name"}},
		{"id ASC, name DESC", []string{"id ASC", "name DESC"}},
		{"LOWER(name), id", []string{"LOWER(name)", "id"}},
		{"COALESCE(a, b), id", []string{"COALESCE(a, b)", "id"}},
		{"a, b, c", []string{"a", "b", "c"}},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			result := splitOrderByColumns(tt.input)
			if len(result) != len(tt.expected) {
				t.Fatalf("length = %d, want %d", len(result), len(tt.expected))
			}
			for i := range tt.expected {
				if result[i] != tt.expected[i] {
					t.Errorf("result[%d] = %q, want %q", i, result[i], tt.expected[i])
				}
			}
		})
	}
}

// =============================================================================
// isValidColumnName Tests
// =============================================================================

func TestIsValidColumnName(t *testing.T) {
	valid := []string{
		"id",
		"user_name",
		"created_at",
		"CamelCase",
		"col123",
		"_private",
		"users.id",               // table.column
		"public.users.id",        // schema.table.column
		"catalog.schema.tbl.col", // multi-level qualification
		"t.created_at",
		"u.name",
	}

	for _, name := range valid {
		if !isValidColumnName(name) {
			t.Errorf("isValidColumnName(%q) = false, want true", name)
		}
	}

	invalid := []string{
		"",
		"123abc",
		"col name",
		"col;drop",
		"col'injection",
		"col\"name",
		strings.Repeat("a", 200),
	}

	for _, name := range invalid {
		if isValidColumnName(name) {
			t.Errorf("isValidColumnName(%q) = true, want false", name)
		}
	}
}

// =============================================================================
// NULL Value Handling Tests
// =============================================================================

func TestBuildWhereClause_SingleNullValue(t *testing.T) {
	// When the only cursor value is NULL, we cannot paginate
	c := &Cursor{
		Values:    []any{nil},
		Columns:   []string{"deleted_at"},
		Ascending: []bool{true},
	}

	clause, args, err := BuildWhereClause(c)

	// Should return ErrAllNullValues when all values are NULL
	if err != ErrAllNullValues {
		t.Errorf("err = %v, want ErrAllNullValues", err)
	}
	if clause != "" {
		t.Errorf("clause = %q, want empty for NULL-only cursor", clause)
	}
	if len(args) != 0 {
		t.Errorf("args = %v, want empty", args)
	}
}

func TestBuildWhereClause_NullInMultiColumn(t *testing.T) {
	// When one value is NULL in a multi-column cursor,
	// that column should be filtered out
	c := &Cursor{
		Values:    []any{100, nil},
		Columns:   []string{"id", "name"},
		Ascending: []bool{true, true},
	}

	clause, args, _ := BuildWhereClause(c)

	// Should only use the non-NULL column (id)
	expectedClause := "id > $1"
	if clause != expectedClause {
		t.Errorf("clause = %q, want %q", clause, expectedClause)
	}
	if len(args) != 1 || args[0] != 100 {
		t.Errorf("args = %v, want [100]", args)
	}
}

func TestBuildWhereClause_AllNullValues(t *testing.T) {
	// When all cursor values are NULL, we cannot paginate
	c := &Cursor{
		Values:    []any{nil, nil},
		Columns:   []string{"deleted_at", "updated_at"},
		Ascending: []bool{true, false},
	}

	clause, args, err := BuildWhereClause(c)

	// Should return ErrAllNullValues when all values are NULL
	if err != ErrAllNullValues {
		t.Errorf("err = %v, want ErrAllNullValues", err)
	}
	if clause != "" {
		t.Errorf("clause = %q, want empty for all-NULL cursor", clause)
	}
	if len(args) != 0 {
		t.Errorf("args = %v, want empty", args)
	}
}

func TestBuildWhereClause_NullInMiddle(t *testing.T) {
	// NULL in the middle of multi-column cursor should be filtered
	c := &Cursor{
		Values:    []any{"2024-01-15", nil, 42},
		Columns:   []string{"created_at", "deleted_at", "id"},
		Ascending: []bool{false, true, true},
	}

	clause, args, _ := BuildWhereClause(c)

	// Should use created_at and id, but not deleted_at
	expectedClause := "(created_at < $1) OR (created_at = $2 AND id > $3)"
	if clause != expectedClause {
		t.Errorf("clause = %q, want %q", clause, expectedClause)
	}
	if len(args) != 3 {
		t.Fatalf("args length = %d, want 3", len(args))
	}
	if args[0] != "2024-01-15" || args[1] != "2024-01-15" || args[2] != 42 {
		t.Errorf("args = %v, want [2024-01-15, 2024-01-15, 42]", args)
	}
}

func TestFilterNonNull(t *testing.T) {
	tests := []struct {
		name         string
		columns      []string
		values       []any
		ascending    []bool
		wantCols     []string
		wantVals     []any
		wantAsc      []bool
		wantNullCols []string
	}{
		{
			name:         "no nulls",
			columns:      []string{"id", "name"},
			values:       []any{1, "alice"},
			ascending:    []bool{true, false},
			wantCols:     []string{"id", "name"},
			wantVals:     []any{1, "alice"},
			wantAsc:      []bool{true, false},
			wantNullCols: nil,
		},
		{
			name:         "one null",
			columns:      []string{"id", "deleted_at"},
			values:       []any{1, nil},
			ascending:    []bool{true, true},
			wantCols:     []string{"id"},
			wantVals:     []any{1},
			wantAsc:      []bool{true},
			wantNullCols: []string{"deleted_at"},
		},
		{
			name:         "all nulls",
			columns:      []string{"a", "b"},
			values:       []any{nil, nil},
			ascending:    []bool{true, true},
			wantCols:     nil,
			wantVals:     nil,
			wantAsc:      nil,
			wantNullCols: []string{"a", "b"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cols, vals, asc, nullCols := filterNonNull(tt.columns, tt.values, tt.ascending)

			if len(cols) != len(tt.wantCols) {
				t.Errorf("cols = %v, want %v", cols, tt.wantCols)
			}
			if len(vals) != len(tt.wantVals) {
				t.Errorf("vals = %v, want %v", vals, tt.wantVals)
			}
			if len(asc) != len(tt.wantAsc) {
				t.Errorf("asc = %v, want %v", asc, tt.wantAsc)
			}
			if len(nullCols) != len(tt.wantNullCols) {
				t.Errorf("nullCols = %v, want %v", nullCols, tt.wantNullCols)
			}
		})
	}
}

// =============================================================================
// Security Tests - Complex Query Handling
// =============================================================================

func TestParseOrderBy_ComplexQueries_Disabled(t *testing.T) {
	// These queries are intentionally rejected by isComplexQuery()
	// to avoid incorrect ORDER BY parsing in subqueries
	queries := []struct {
		name  string
		query string
	}{
		{
			name:  "subquery in FROM",
			query: "SELECT * FROM (SELECT * FROM t ORDER BY x) sub ORDER BY y",
		},
		{
			name:  "subquery in WHERE",
			query: "SELECT * FROM t WHERE id IN (SELECT id FROM other ORDER BY created_at LIMIT 1) ORDER BY name",
		},
		{
			name:  "scalar subquery in SELECT",
			query: "SELECT *, (SELECT x FROM y ORDER BY z LIMIT 1) FROM t ORDER BY id",
		},
		{
			name:  "EXISTS subquery",
			query: "SELECT * FROM t WHERE EXISTS (SELECT 1 FROM other ORDER BY x) ORDER BY id",
		},
		{
			name:  "CTE with UNION - multiple SELECTs at depth 0",
			query: "WITH cte AS (SELECT 1) SELECT * FROM cte UNION SELECT * FROM other ORDER BY id",
		},
	}

	for _, tt := range queries {
		t.Run(tt.name, func(t *testing.T) {
			result := ParseOrderBy(tt.query)
			if result != nil {
				t.Errorf("ParseOrderBy should return nil for complex query, got %+v", result)
			}
		})
	}
}

func TestParseOrderBy_SimpleCTEs(t *testing.T) {
	// Simple CTEs are now supported - the ORDER BY on the final SELECT is parseable
	tests := []struct {
		name            string
		query           string
		expectedColumns []string
		expectedAsc     []bool
	}{
		{
			name:            "simple CTE with order by",
			query:           "WITH ranked AS (SELECT * FROM t ORDER BY score) SELECT * FROM ranked ORDER BY id",
			expectedColumns: []string{"id"},
			expectedAsc:     []bool{true},
		},
		{
			name:            "multiple CTEs",
			query:           "WITH a AS (SELECT 1), b AS (SELECT 2) SELECT * FROM a, b ORDER BY col",
			expectedColumns: []string{"col"},
			expectedAsc:     []bool{true},
		},
		{
			name:            "CTE with DESC order",
			query:           "WITH active AS (SELECT * FROM users WHERE active) SELECT * FROM active ORDER BY created_at DESC, id ASC",
			expectedColumns: []string{"created_at", "id"},
			expectedAsc:     []bool{false, true},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ParseOrderBy(tt.query)
			if result == nil {
				t.Fatal("ParseOrderBy returned nil, expected parsed result")
			}
			if len(result.Columns) != len(tt.expectedColumns) {
				t.Fatalf("Columns = %v, want %v", result.Columns, tt.expectedColumns)
			}
			for i := range tt.expectedColumns {
				if result.Columns[i] != tt.expectedColumns[i] {
					t.Errorf("Columns[%d] = %q, want %q", i, result.Columns[i], tt.expectedColumns[i])
				}
				if result.Ascending[i] != tt.expectedAsc[i] {
					t.Errorf("Ascending[%d] = %v, want %v", i, result.Ascending[i], tt.expectedAsc[i])
				}
			}
		})
	}
}

func TestParseOrderBy_StringLiterals(t *testing.T) {
	tests := []struct {
		name            string
		query           string
		expectedColumns []string
	}{
		{
			name:            "ORDER BY keyword in string literal",
			query:           "SELECT * FROM t WHERE status = 'ORDER BY importance' ORDER BY id",
			expectedColumns: []string{"id"},
		},
		{
			name:            "multiple ORDER BY in strings",
			query:           "SELECT * FROM t WHERE a = 'ORDER BY' AND b = 'ORDER BY' ORDER BY name DESC",
			expectedColumns: []string{"name"},
		},
		{
			name:            "escaped quotes in string",
			query:           "SELECT * FROM t WHERE x = 'it''s ORDER BY' ORDER BY id",
			expectedColumns: []string{"id"},
		},
		{
			name:            "double-quoted identifier",
			query:           `SELECT * FROM t WHERE "ORDER BY" = 1 ORDER BY id`,
			expectedColumns: []string{"id"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ParseOrderBy(tt.query)
			if result == nil {
				t.Fatal("ParseOrderBy returned nil, want parsed result")
			}

			if len(result.Columns) != len(tt.expectedColumns) {
				t.Fatalf("Columns = %v, want %v", result.Columns, tt.expectedColumns)
			}

			for i, expected := range tt.expectedColumns {
				if result.Columns[i] != expected {
					t.Errorf("Columns[%d] = %q, want %q", i, result.Columns[i], expected)
				}
			}
		})
	}
}

func TestFindOuterKeyword(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		keyword  string
		expected int
	}{
		{
			name:     "simple ORDER BY",
			query:    "SELECT * FROM t ORDER BY id",
			keyword:  "order by",
			expected: 16,
		},
		{
			name:     "ORDER BY in string - should skip",
			query:    "SELECT * FROM t WHERE x = 'ORDER BY' ORDER BY id",
			keyword:  "order by",
			expected: 37, // position of outer ORDER BY (after the closing quote and space)
		},
		{
			name:     "ORDER BY in parentheses - should skip",
			query:    "SELECT * FROM (SELECT 1 ORDER BY x) ORDER BY y",
			keyword:  "order by",
			expected: 36, // position of outer ORDER BY
		},
		{
			name:     "no match",
			query:    "SELECT * FROM t",
			keyword:  "order by",
			expected: -1,
		},
		{
			name:     "WHERE at depth 0",
			query:    "SELECT * FROM t WHERE id = 1 ORDER BY id",
			keyword:  "where",
			expected: 16,
		},
		{
			name:     "WHERE in string - should skip",
			query:    "SELECT * FROM t WHERE x = 'WHERE clause' AND y = 1 ORDER BY id",
			keyword:  "where",
			expected: 16, // first outer WHERE
		},
		{
			name:     "keyword must be word boundary",
			query:    "SELECT orderby FROM t ORDER BY id",
			keyword:  "order by",
			expected: 22, // should not match "orderby"
		},
		// Line comment tests
		{
			name:     "ORDER BY in line comment - should skip",
			query:    "SELECT * FROM t -- ORDER BY commented_out\nORDER BY id",
			keyword:  "order by",
			expected: 42, // position of real ORDER BY after newline
		},
		{
			name:     "line comment at end - should find keyword before",
			query:    "SELECT * FROM t ORDER BY id -- comment",
			keyword:  "order by",
			expected: 16,
		},
		{
			name:     "WHERE in line comment - should skip",
			query:    "SELECT * FROM t -- WHERE ignored\nWHERE id = 1",
			keyword:  "where",
			expected: 33, // position of real WHERE after newline
		},
		// Block comment tests
		{
			name:     "ORDER BY in block comment - should skip",
			query:    "SELECT * FROM t /* ORDER BY commented */ ORDER BY id",
			keyword:  "order by",
			expected: 41, // position of real ORDER BY after comment
		},
		{
			name:     "multiline block comment",
			query:    "SELECT * FROM t /* ORDER BY\ncommented\nout */ ORDER BY id",
			keyword:  "order by",
			expected: 45, // position after the closing */
		},
		{
			name:     "block comment in middle of query",
			query:    "SELECT /* comment */ * FROM t ORDER BY id",
			keyword:  "order by",
			expected: 30,
		},
		{
			name:     "nested-looking block comment",
			query:    "SELECT * FROM t /* ORDER /* BY */ ORDER BY id",
			keyword:  "order by",
			expected: 34, // after first */ closes the comment
		},
		// Dollar-quoted string tests (PostgreSQL)
		{
			name:     "ORDER BY in empty dollar quote - should skip",
			query:    "SELECT * FROM t WHERE body = $$ORDER BY inside$$ ORDER BY id",
			keyword:  "order by",
			expected: 49, // position of real ORDER BY after $$
		},
		{
			name:     "ORDER BY in tagged dollar quote - should skip",
			query:    "SELECT * FROM t WHERE body = $tag$ORDER BY inside$tag$ ORDER BY id",
			keyword:  "order by",
			expected: 55, // position of real ORDER BY after $tag$
		},
		{
			name:     "dollar quote with function body",
			query:    "SELECT $func$ SELECT * FROM t ORDER BY x $func$ AS query ORDER BY id",
			keyword:  "order by",
			expected: 57, // position of outer ORDER BY
		},
		{
			name:     "mismatched dollar tags are not quotes",
			query:    "SELECT * FROM t WHERE $1 = 1 ORDER BY id",
			keyword:  "order by",
			expected: 29, // $1 is a placeholder, not a dollar quote
		},
		{
			name:     "dollar in arithmetic is not quote",
			query:    "SELECT price * $1 FROM t ORDER BY id",
			keyword:  "order by",
			expected: 25,
		},
		// Combined tests
		{
			name:     "comment inside dollar quote",
			query:    "SELECT $$-- not a comment$$ AS x ORDER BY id",
			keyword:  "order by",
			expected: 33,
		},
		{
			name:     "dollar quote inside comment",
			query:    "SELECT /* $$ */ * FROM t ORDER BY id",
			keyword:  "order by",
			expected: 25,
		},
		{
			name:     "real world: function with ORDER BY in body",
			query:    "SELECT id, $body$SELECT * FROM users ORDER BY name$body$ AS query FROM t ORDER BY id",
			keyword:  "order by",
			expected: 73,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := findOuterKeyword(tt.query, tt.keyword)
			if result != tt.expected {
				t.Errorf("findOuterKeyword(%q, %q) = %d, want %d", tt.query, tt.keyword, result, tt.expected)
			}
		})
	}
}

// =============================================================================
// Dollar Quote Helper Tests
// =============================================================================

func TestExtractDollarTag(t *testing.T) {
	tests := []struct {
		name       string
		query      string
		pos        int
		wantTag    string
		wantEndPos int
	}{
		{
			name:       "empty tag $$",
			query:      "$$content$$",
			pos:        0,
			wantTag:    "",
			wantEndPos: 1,
		},
		{
			name:       "simple tag $foo$",
			query:      "$foo$content$foo$",
			pos:        0,
			wantTag:    "foo",
			wantEndPos: 4,
		},
		{
			name:       "tag with numbers $a1$",
			query:      "$a1$content$a1$",
			pos:        0,
			wantTag:    "a1",
			wantEndPos: 3,
		},
		{
			name:       "tag with underscore $_tag_$",
			query:      "$_tag_$content$_tag_$",
			pos:        0,
			wantTag:    "_tag_",
			wantEndPos: 6,
		},
		{
			name:       "not a dollar quote - single $",
			query:      "$1 + $2",
			pos:        0,
			wantTag:    "",
			wantEndPos: 0,
		},
		{
			name:       "not a dollar quote - invalid char",
			query:      "$foo-bar$",
			pos:        0,
			wantTag:    "",
			wantEndPos: 0,
		},
		{
			name:       "dollar quote in middle",
			query:      "SELECT $$test$$",
			pos:        7,
			wantTag:    "",
			wantEndPos: 8,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tag, endPos := extractDollarTag(tt.query, tt.pos)
			if tag != tt.wantTag {
				t.Errorf("tag = %q, want %q", tag, tt.wantTag)
			}
			if endPos != tt.wantEndPos {
				t.Errorf("endPos = %d, want %d", endPos, tt.wantEndPos)
			}
		})
	}
}

func TestMatchesDollarTag(t *testing.T) {
	tests := []struct {
		name   string
		query  string
		pos    int
		tag    string
		expect bool
	}{
		{
			name:   "empty tag matches",
			query:  "content$$more",
			pos:    7,
			tag:    "",
			expect: true,
		},
		{
			name:   "named tag matches",
			query:  "content$foo$more",
			pos:    7,
			tag:    "foo",
			expect: true,
		},
		{
			name:   "wrong tag no match",
			query:  "content$bar$more",
			pos:    7,
			tag:    "foo",
			expect: false,
		},
		{
			name:   "partial tag no match",
			query:  "content$fo$more",
			pos:    7,
			tag:    "foo",
			expect: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := matchesDollarTag(tt.query, tt.pos, tt.tag)
			if result != tt.expect {
				t.Errorf("matchesDollarTag(%q, %d, %q) = %v, want %v",
					tt.query, tt.pos, tt.tag, result, tt.expect)
			}
		})
	}
}

func TestIsComplexQuery(t *testing.T) {
	tests := []struct {
		name    string
		query   string
		complex bool
	}{
		{
			name:    "simple query",
			query:   "SELECT * FROM users ORDER BY id",
			complex: false,
		},
		{
			name:    "with join",
			query:   "SELECT u.* FROM users u JOIN orders o ON u.id = o.user_id ORDER BY u.id",
			complex: false,
		},
		{
			name:    "subquery in FROM",
			query:   "SELECT * FROM (SELECT * FROM t) sub ORDER BY id",
			complex: true,
		},
		{
			name:    "subquery in WHERE",
			query:   "SELECT * FROM t WHERE id IN (SELECT id FROM other)",
			complex: true,
		},
		{
			name:    "simple CTE - not complex",
			query:   "WITH cte AS (SELECT 1) SELECT * FROM cte",
			complex: false,
		},
		{
			name:    "simple CTE with newline - not complex",
			query:   "WITH\ncte AS (SELECT 1) SELECT * FROM cte",
			complex: false,
		},
		{
			name:    "simple CTE with tab - not complex",
			query:   "WITH\tcte AS (SELECT 1) SELECT * FROM cte",
			complex: false,
		},
		{
			name:    "CTE with subquery in final SELECT - complex",
			query:   "WITH cte AS (SELECT 1) SELECT * FROM (SELECT * FROM cte) sub",
			complex: true, // subquery in final SELECT - ORDER BY parsing unreliable
		},
		{
			name:    "CTE with UNION in final SELECT - complex",
			query:   "WITH cte AS (SELECT 1) SELECT * FROM cte UNION SELECT * FROM other",
			complex: true, // UNION creates two SELECTs at depth 0
		},
		// False positive tests - these should NOT be marked as complex
		{
			name:    "table name contains select - user_selection",
			query:   "SELECT * FROM user_selection ORDER BY id",
			complex: false,
		},
		{
			name:    "column name contains select - selection_type",
			query:   "SELECT selection_type FROM users ORDER BY id",
			complex: false,
		},
		{
			name:    "string literal contains select",
			query:   "SELECT * FROM users WHERE status = 'select' ORDER BY id",
			complex: false,
		},
		{
			name:    "double-quoted identifier contains select",
			query:   `SELECT * FROM users WHERE "select" = 1 ORDER BY id`,
			complex: false,
		},
		{
			name:    "multiple table names with select substring",
			query:   "SELECT * FROM user_selection us JOIN preselection p ON us.id = p.id ORDER BY us.id",
			complex: false,
		},
		{
			name:    "select in function argument string",
			query:   "SELECT * FROM users WHERE description LIKE '%select%' ORDER BY id",
			complex: false,
		},
		{
			name:    "column alias contains select",
			query:   "SELECT id AS selection_id FROM users ORDER BY id",
			complex: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isComplexQuery(tt.query)
			if result != tt.complex {
				t.Errorf("isComplexQuery(%q) = %v, want %v", tt.query, result, tt.complex)
			}
		})
	}
}

func TestCountKeyword(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		keyword  string
		expected int
	}{
		{
			name:     "single SELECT",
			query:    "SELECT * FROM users",
			keyword:  "select",
			expected: 1,
		},
		{
			name:     "two SELECTs - subquery",
			query:    "SELECT * FROM (SELECT * FROM t) sub",
			keyword:  "select",
			expected: 2,
		},
		{
			name:     "SELECT in table name - should not count",
			query:    "SELECT * FROM user_selection",
			keyword:  "select",
			expected: 1,
		},
		{
			name:     "SELECT in column name - should not count",
			query:    "SELECT selection_type FROM users",
			keyword:  "select",
			expected: 1,
		},
		{
			name:     "SELECT in string literal - should not count",
			query:    "SELECT * FROM users WHERE status = 'select'",
			keyword:  "select",
			expected: 1,
		},
		{
			name:     "SELECT in double-quoted identifier - should not count",
			query:    `SELECT * FROM users WHERE "select" = 1`,
			keyword:  "select",
			expected: 1,
		},
		{
			name:     "multiple table names with select substring",
			query:    "SELECT * FROM user_selection JOIN preselection ON 1=1",
			keyword:  "select",
			expected: 1,
		},
		{
			name:     "real subquery with false positive table name",
			query:    "SELECT * FROM user_selection WHERE id IN (SELECT id FROM other)",
			keyword:  "select",
			expected: 2,
		},
		{
			name:     "escaped quote in string with select",
			query:    "SELECT * FROM t WHERE x = 'it''s a select statement'",
			keyword:  "select",
			expected: 1,
		},
		{
			name:     "no SELECT keyword",
			query:    "INSERT INTO users VALUES (1)",
			keyword:  "select",
			expected: 0,
		},
		{
			name:     "SELECT at end with word boundary",
			query:    "SELECT * FROM deselect",
			keyword:  "select",
			expected: 1,
		},
		{
			name:     "SELECTALL - should not match",
			query:    "SELECTALL FROM users",
			keyword:  "select",
			expected: 0,
		},
		// Comment handling tests
		{
			name:     "SELECT in line comment - should not count",
			query:    "SELECT * FROM users -- SELECT in comment",
			keyword:  "select",
			expected: 1,
		},
		{
			name:     "SELECT in block comment - should not count",
			query:    "SELECT * FROM users /* SELECT in comment */",
			keyword:  "select",
			expected: 1,
		},
		{
			name:     "SELECT after line comment on next line",
			query:    "-- comment\nSELECT * FROM users",
			keyword:  "select",
			expected: 1,
		},
		{
			name:     "multiple SELECTs in comments - should not count",
			query:    "SELECT * FROM t /* SELECT */ -- SELECT\nWHERE 1=1",
			keyword:  "select",
			expected: 1,
		},
		// Dollar quote handling tests
		{
			name:     "SELECT in dollar-quoted string - should not count",
			query:    "SELECT $$SELECT * FROM other$$ AS query FROM users",
			keyword:  "select",
			expected: 1,
		},
		{
			name:     "SELECT in tagged dollar quote - should not count",
			query:    "SELECT $tag$SELECT * FROM other$tag$ AS query FROM users",
			keyword:  "select",
			expected: 1,
		},
		{
			name:     "real SELECT after dollar quote",
			query:    "SELECT $$text$$ FROM (SELECT * FROM t) sub",
			keyword:  "select",
			expected: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := countKeyword(tt.query, tt.keyword)
			if result != tt.expected {
				t.Errorf("countKeyword(%q, %q) = %d, want %d", tt.query, tt.keyword, result, tt.expected)
			}
		})
	}
}

func TestCountKeywordAtDepth0(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		keyword  string
		expected int
	}{
		{
			name:     "single SELECT at depth 0",
			query:    "SELECT * FROM users",
			keyword:  "select",
			expected: 1,
		},
		{
			name:     "SELECT in subquery - only count outer",
			query:    "SELECT * FROM (SELECT * FROM t) sub",
			keyword:  "select",
			expected: 1,
		},
		{
			name:     "CTE - SELECT inside parens not counted",
			query:    "WITH cte AS (SELECT 1) SELECT * FROM cte",
			keyword:  "select",
			expected: 1,
		},
		{
			name:     "multiple CTEs - only final SELECT at depth 0",
			query:    "WITH a AS (SELECT 1), b AS (SELECT 2) SELECT * FROM a, b",
			keyword:  "select",
			expected: 1,
		},
		{
			name:     "CTE with subquery in final SELECT - one at depth 0",
			query:    "WITH cte AS (SELECT 1) SELECT * FROM (SELECT * FROM cte) sub",
			keyword:  "select",
			expected: 1, // subquery SELECT is inside () so at depth 1
		},
		{
			name:     "nested subquery - one at depth 0",
			query:    "SELECT * FROM (SELECT * FROM (SELECT * FROM t) a) b",
			keyword:  "select",
			expected: 1,
		},
		{
			name:     "string literal at depth 0 - should not count",
			query:    "SELECT * FROM t WHERE x = 'SELECT'",
			keyword:  "select",
			expected: 1,
		},
		{
			name:     "UNION - two SELECTs at depth 0",
			query:    "SELECT 1 UNION SELECT 2",
			keyword:  "select",
			expected: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := countKeywordAtDepth0(tt.query, tt.keyword)
			if result != tt.expected {
				t.Errorf("countKeywordAtDepth0(%q, %q) = %d, want %d", tt.query, tt.keyword, result, tt.expected)
			}
		})
	}
}

func TestHasWhereClause_Security(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		expected bool
	}{
		{
			name:     "simple WHERE",
			query:    "SELECT * FROM t WHERE id = 1 ORDER BY id",
			expected: true,
		},
		{
			name:     "no WHERE",
			query:    "SELECT * FROM t ORDER BY id",
			expected: false,
		},
		{
			name:     "WHERE in string - should not count",
			query:    "SELECT * FROM t ORDER BY 'WHERE id = 1'",
			expected: false,
		},
		{
			name:     "WHERE in double quotes - should not count",
			query:    `SELECT * FROM t ORDER BY "WHERE"`,
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := hasWhereClause(tt.query)
			if result != tt.expected {
				t.Errorf("hasWhereClause(%q) = %v, want %v", tt.query, result, tt.expected)
			}
		})
	}
}

func TestExtractOrderByClause(t *testing.T) {
	tests := []struct {
		name     string
		input    string // text after "ORDER BY"
		expected string
	}{
		{
			name:     "simple column",
			input:    " id",
			expected: "id",
		},
		{
			name:     "with LIMIT",
			input:    " id LIMIT 10",
			expected: "id",
		},
		{
			name:     "with OFFSET",
			input:    " id OFFSET 5",
			expected: "id",
		},
		{
			name:     "with semicolon",
			input:    " id;",
			expected: "id",
		},
		{
			name:     "multiple columns",
			input:    " created_at DESC, id ASC LIMIT 10",
			expected: "created_at DESC, id ASC",
		},
		{
			name:     "LIMIT in string - should not terminate",
			input:    " 'LIMIT', id LIMIT 10",
			expected: "'LIMIT', id",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := extractOrderByClause(tt.input)
			if result != tt.expected {
				t.Errorf("extractOrderByClause(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

// =============================================================================
// Placeholder Lexical Parsing Tests
// =============================================================================

func TestFindMaxPlaceholder_Basic(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		expected int
	}{
		{
			name:     "no placeholders",
			query:    "SELECT * FROM users",
			expected: 0,
		},
		{
			name:     "single placeholder",
			query:    "SELECT * FROM users WHERE id = $1",
			expected: 1,
		},
		{
			name:     "multiple sequential placeholders",
			query:    "SELECT * FROM users WHERE id = $1 AND name = $2",
			expected: 2,
		},
		{
			name:     "non-sequential placeholders",
			query:    "SELECT * FROM users WHERE id = $3 AND name = $1",
			expected: 3,
		},
		{
			name:     "high placeholder number",
			query:    "SELECT * FROM t WHERE a = $10 AND b = $5",
			expected: 10,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := findMaxPlaceholder(tt.query)
			if result != tt.expected {
				t.Errorf("findMaxPlaceholder(%q) = %d, want %d", tt.query, result, tt.expected)
			}
		})
	}
}

func TestFindMaxPlaceholder_IgnoresStrings(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		expected int
	}{
		{
			name:     "placeholder in single-quoted string only",
			query:    "SELECT '$1 price' FROM t",
			expected: 0,
		},
		{
			name:     "real placeholder after string placeholder",
			query:    "SELECT '$1 price' FROM t WHERE id = $1",
			expected: 1,
		},
		{
			name:     "high placeholder in string, low real",
			query:    "SELECT '$99 price' FROM t WHERE id = $1",
			expected: 1,
		},
		{
			name:     "placeholder in double-quoted identifier",
			query:    `SELECT * FROM t WHERE "$1" = 1 AND id = $2`,
			expected: 2,
		},
		{
			name:     "escaped quote with placeholder after",
			query:    "SELECT 'it''s $1' FROM t WHERE id = $1",
			expected: 1,
		},
		{
			name:     "multiple string placeholders",
			query:    "SELECT '$1', '$2', '$3' FROM t WHERE id = $1",
			expected: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := findMaxPlaceholder(tt.query)
			if result != tt.expected {
				t.Errorf("findMaxPlaceholder(%q) = %d, want %d", tt.query, result, tt.expected)
			}
		})
	}
}

func TestFindMaxPlaceholder_IgnoresComments(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		expected int
	}{
		{
			name:     "placeholder in line comment only",
			query:    "SELECT * FROM t -- $1 placeholder",
			expected: 0,
		},
		{
			name:     "real placeholder after line comment",
			query:    "SELECT * FROM t -- $99 comment\nWHERE id = $1",
			expected: 1,
		},
		{
			name:     "placeholder in block comment only",
			query:    "SELECT * FROM t /* $1 placeholder */",
			expected: 0,
		},
		{
			name:     "real placeholder after block comment",
			query:    "SELECT * FROM t /* $99 */ WHERE id = $1",
			expected: 1,
		},
		{
			name:     "multiline block comment with placeholder",
			query:    "SELECT * FROM t /*\n$99\n*/ WHERE id = $1",
			expected: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := findMaxPlaceholder(tt.query)
			if result != tt.expected {
				t.Errorf("findMaxPlaceholder(%q) = %d, want %d", tt.query, result, tt.expected)
			}
		})
	}
}

func TestFindMaxPlaceholder_IgnoresDollarQuotes(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		expected int
	}{
		{
			name:     "placeholder in empty dollar quote",
			query:    "SELECT $$contains $1$$ FROM t",
			expected: 0,
		},
		{
			name:     "placeholder in tagged dollar quote",
			query:    "SELECT $tag$contains $1$tag$ FROM t",
			expected: 0,
		},
		{
			name:     "real placeholder after dollar quote",
			query:    "SELECT $$contains $99$$ FROM t WHERE id = $1",
			expected: 1,
		},
		{
			name:     "function body with placeholder",
			query:    "SELECT $func$ SELECT * FROM t WHERE x = $1 $func$ AS q WHERE id = $2",
			expected: 2,
		},
		{
			name:     "dollar placeholder is not dollar quote",
			query:    "SELECT * FROM t WHERE price = $1",
			expected: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := findMaxPlaceholder(tt.query)
			if result != tt.expected {
				t.Errorf("findMaxPlaceholder(%q) = %d, want %d", tt.query, result, tt.expected)
			}
		})
	}
}

func TestRenumberPlaceholders_Basic(t *testing.T) {
	tests := []struct {
		name     string
		clause   string
		offset   int
		expected string
	}{
		{
			name:     "single placeholder offset 0",
			clause:   "id > $1",
			offset:   0,
			expected: "id > $1",
		},
		{
			name:     "single placeholder offset 2",
			clause:   "id > $1",
			offset:   2,
			expected: "id > $3",
		},
		{
			name:     "multiple placeholders",
			clause:   "(a > $1) OR (a = $2 AND b > $3)",
			offset:   5,
			expected: "(a > $6) OR (a = $7 AND b > $8)",
		},
		{
			name:     "no placeholders",
			clause:   "id > 100",
			offset:   5,
			expected: "id > 100",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := renumberPlaceholders(tt.clause, tt.offset)
			if result != tt.expected {
				t.Errorf("renumberPlaceholders(%q, %d) = %q, want %q", tt.clause, tt.offset, result, tt.expected)
			}
		})
	}
}

func TestRenumberPlaceholders_PreservesStrings(t *testing.T) {
	tests := []struct {
		name     string
		clause   string
		offset   int
		expected string
	}{
		{
			name:     "placeholder in string preserved",
			clause:   "label = '$1 price' AND id > $1",
			offset:   2,
			expected: "label = '$1 price' AND id > $3",
		},
		{
			name:     "placeholder in double quotes preserved",
			clause:   `"$1" = 1 AND id > $1`,
			offset:   2,
			expected: `"$1" = 1 AND id > $3`,
		},
		{
			name:     "escaped quote handled correctly",
			clause:   "x = 'it''s $1' AND id > $1",
			offset:   2,
			expected: "x = 'it''s $1' AND id > $3",
		},
		{
			name:     "multiple strings with placeholders",
			clause:   "a = '$1' AND b = '$2' AND id > $1",
			offset:   5,
			expected: "a = '$1' AND b = '$2' AND id > $6",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := renumberPlaceholders(tt.clause, tt.offset)
			if result != tt.expected {
				t.Errorf("renumberPlaceholders(%q, %d) = %q, want %q", tt.clause, tt.offset, result, tt.expected)
			}
		})
	}
}

func TestRenumberPlaceholders_PreservesComments(t *testing.T) {
	tests := []struct {
		name     string
		clause   string
		offset   int
		expected string
	}{
		{
			name:     "placeholder in line comment preserved",
			clause:   "id > $1 -- was $2",
			offset:   2,
			expected: "id > $3 -- was $2",
		},
		{
			name:     "line comment ends at newline",
			clause:   "-- $1\nid > $1",
			offset:   2,
			expected: "-- $1\nid > $3",
		},
		{
			name:     "placeholder in block comment preserved",
			clause:   "id > $1 /* $2 placeholder */",
			offset:   2,
			expected: "id > $3 /* $2 placeholder */",
		},
		{
			name:     "multiline block comment",
			clause:   "/* $1\n$2\n$3 */ id > $1",
			offset:   2,
			expected: "/* $1\n$2\n$3 */ id > $3",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := renumberPlaceholders(tt.clause, tt.offset)
			if result != tt.expected {
				t.Errorf("renumberPlaceholders(%q, %d) = %q, want %q", tt.clause, tt.offset, result, tt.expected)
			}
		})
	}
}

func TestRenumberPlaceholders_PreservesDollarQuotes(t *testing.T) {
	tests := []struct {
		name     string
		clause   string
		offset   int
		expected string
	}{
		{
			name:     "placeholder in empty dollar quote preserved",
			clause:   "body = $$contains $1$$ AND id > $1",
			offset:   2,
			expected: "body = $$contains $1$$ AND id > $3",
		},
		{
			name:     "placeholder in tagged dollar quote preserved",
			clause:   "body = $tag$contains $1$tag$ AND id > $1",
			offset:   2,
			expected: "body = $tag$contains $1$tag$ AND id > $3",
		},
		{
			name:     "function body placeholder preserved",
			clause:   "$func$ SELECT $1 $func$ AND x > $1",
			offset:   5,
			expected: "$func$ SELECT $1 $func$ AND x > $6",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := renumberPlaceholders(tt.clause, tt.offset)
			if result != tt.expected {
				t.Errorf("renumberPlaceholders(%q, %d) = %q, want %q", tt.clause, tt.offset, result, tt.expected)
			}
		})
	}
}

func TestExtractPlaceholderNumber(t *testing.T) {
	tests := []struct {
		name       string
		s          string
		pos        int
		wantNum    int
		wantEndPos int
	}{
		{
			name:       "simple $1",
			s:          "$1",
			pos:        0,
			wantNum:    1,
			wantEndPos: 2,
		},
		{
			name:       "multi-digit $123",
			s:          "$123",
			pos:        0,
			wantNum:    123,
			wantEndPos: 4,
		},
		{
			name:       "placeholder in middle",
			s:          "WHERE id = $5 AND",
			pos:        11,
			wantNum:    5,
			wantEndPos: 13,
		},
		{
			name:       "not a placeholder - no digits",
			s:          "$abc",
			pos:        0,
			wantNum:    0,
			wantEndPos: 0,
		},
		{
			name:       "not at $ position",
			s:          "SELECT $1",
			pos:        0,
			wantNum:    0,
			wantEndPos: 0,
		},
		{
			name:       "empty string",
			s:          "",
			pos:        0,
			wantNum:    0,
			wantEndPos: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			num, endPos := extractPlaceholderNumber(tt.s, tt.pos)
			if num != tt.wantNum {
				t.Errorf("num = %d, want %d", num, tt.wantNum)
			}
			if endPos != tt.wantEndPos {
				t.Errorf("endPos = %d, want %d", endPos, tt.wantEndPos)
			}
		})
	}
}

// =============================================================================
// Integration Tests - InjectWhereClause with Complex Queries
// =============================================================================

func TestInjectWhereClause_PlaceholdersInStrings(t *testing.T) {
	c := &Cursor{
		Values:    []any{100},
		Columns:   []string{"id"},
		Ascending: []bool{true},
	}

	// Query has $1 in a string literal - should NOT count as existing placeholder
	query := "SELECT '$1 price' FROM users WHERE active = $1 ORDER BY id"
	result, args, _ := InjectWhereClause(query, c)

	// The cursor's WHERE clause should be renumbered after $1 (the real one)
	expected := "SELECT '$1 price' FROM users WHERE active = $1 AND (id > $2) ORDER BY id"
	if result != expected {
		t.Errorf("result = %q\nwant   = %q", result, expected)
	}
	if len(args) != 1 || args[0] != 100 {
		t.Errorf("args = %v, want [100]", args)
	}
}

func TestInjectWhereClause_PlaceholdersInComments(t *testing.T) {
	c := &Cursor{
		Values:    []any{100},
		Columns:   []string{"id"},
		Ascending: []bool{true},
	}

	// Query has $99 in a comment - should NOT count as existing placeholder
	query := "SELECT * FROM users -- $99 comment\nWHERE active = $1 ORDER BY id"
	result, args, _ := InjectWhereClause(query, c)

	// The cursor's WHERE clause should be renumbered after $1 (ignoring $99 in comment)
	expected := "SELECT * FROM users -- $99 comment\nWHERE active = $1 AND (id > $2) ORDER BY id"
	if result != expected {
		t.Errorf("result = %q\nwant   = %q", result, expected)
	}
	if len(args) != 1 || args[0] != 100 {
		t.Errorf("args = %v, want [100]", args)
	}
}

func TestInjectWhereClause_PlaceholdersInDollarQuotes(t *testing.T) {
	c := &Cursor{
		Values:    []any{100},
		Columns:   []string{"id"},
		Ascending: []bool{true},
	}

	// Query has $99 in a dollar quote - should NOT count as existing placeholder
	query := "SELECT $$contains $99$$ FROM users WHERE active = $1 ORDER BY id"
	result, args, _ := InjectWhereClause(query, c)

	// The cursor's WHERE clause should be renumbered after $1 (ignoring $99 in dollar quote)
	expected := "SELECT $$contains $99$$ FROM users WHERE active = $1 AND (id > $2) ORDER BY id"
	if result != expected {
		t.Errorf("result = %q\nwant   = %q", result, expected)
	}
	if len(args) != 1 || args[0] != 100 {
		t.Errorf("args = %v, want [100]", args)
	}
}

// =============================================================================
// json.Number Normalization Tests
// =============================================================================

func TestNormalizeValue(t *testing.T) {
	tests := []struct {
		name     string
		input    any
		expected any
	}{
		{
			name:     "json.Number integer",
			input:    json.Number("12345"),
			expected: int64(12345),
		},
		{
			name:     "json.Number large integer",
			input:    json.Number("9223372036854775807"), // max int64
			expected: int64(9223372036854775807),
		},
		{
			name:     "json.Number negative integer",
			input:    json.Number("-42"),
			expected: int64(-42),
		},
		{
			name:     "json.Number float",
			input:    json.Number("3.14159"),
			expected: float64(3.14159),
		},
		{
			name:     "json.Number negative float",
			input:    json.Number("-2.5"),
			expected: float64(-2.5),
		},
		{
			name:     "json.Number scientific notation",
			input:    json.Number("1.5e10"),
			expected: float64(1.5e10),
		},
		{
			name:     "regular int passes through",
			input:    42,
			expected: 42,
		},
		{
			name:     "regular int64 passes through",
			input:    int64(12345),
			expected: int64(12345),
		},
		{
			name:     "regular float64 passes through",
			input:    float64(3.14),
			expected: float64(3.14),
		},
		{
			name:     "string passes through",
			input:    "hello",
			expected: "hello",
		},
		{
			name:     "nil passes through",
			input:    nil,
			expected: nil,
		},
		{
			name:     "bool passes through",
			input:    true,
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := normalizeValue(tt.input)
			if result != tt.expected {
				t.Errorf("normalizeValue(%v) = %v (%T), want %v (%T)",
					tt.input, result, result, tt.expected, tt.expected)
			}
		})
	}
}

func TestBuildWhereClause_NormalizesJsonNumber(t *testing.T) {
	// When a cursor is decoded, numeric values are json.Number.
	// BuildWhereClause should normalize these to int64/float64 for SQL drivers.
	c := &Cursor{
		Values:    []any{json.Number("12345")},
		Columns:   []string{"id"},
		Ascending: []bool{true},
	}

	clause, args, err := BuildWhereClause(c)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expectedClause := "id > $1"
	if clause != expectedClause {
		t.Errorf("clause = %q, want %q", clause, expectedClause)
	}
	if len(args) != 1 {
		t.Fatalf("args length = %d, want 1", len(args))
	}

	// The arg should be int64, not json.Number
	if _, ok := args[0].(json.Number); ok {
		t.Error("args[0] is json.Number, should be normalized to int64")
	}
	if v, ok := args[0].(int64); !ok || v != 12345 {
		t.Errorf("args[0] = %v (%T), want int64(12345)", args[0], args[0])
	}
}

func TestBuildWhereClause_NormalizesJsonNumberMultiColumn(t *testing.T) {
	// Multi-column cursor with json.Number values
	c := &Cursor{
		Values:    []any{json.Number("100"), json.Number("3.14")},
		Columns:   []string{"id", "score"},
		Ascending: []bool{true, false},
	}

	clause, args, err := BuildWhereClause(c)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// (id > $1) OR (id = $2 AND score < $3)
	expectedClause := "(id > $1) OR (id = $2 AND score < $3)"
	if clause != expectedClause {
		t.Errorf("clause = %q, want %q", clause, expectedClause)
	}
	if len(args) != 3 {
		t.Fatalf("args length = %d, want 3", len(args))
	}

	// All args should be normalized
	if v, ok := args[0].(int64); !ok || v != 100 {
		t.Errorf("args[0] = %v (%T), want int64(100)", args[0], args[0])
	}
	if v, ok := args[1].(int64); !ok || v != 100 {
		t.Errorf("args[1] = %v (%T), want int64(100)", args[1], args[1])
	}
	if v, ok := args[2].(float64); !ok || v != 3.14 {
		t.Errorf("args[2] = %v (%T), want float64(3.14)", args[2], args[2])
	}
}

func TestBuildWhereClause_EndToEnd_DecodedCursor(t *testing.T) {
	// Full end-to-end test: encode a cursor with int64, decode it,
	// and verify BuildWhereClause returns properly typed args.
	original := &Cursor{
		Values:    []any{int64(9007199254740993)}, // Just above float64 safe integer
		Columns:   []string{"id"},
		Ascending: []bool{true},
	}

	encoded := Encode(original)
	decoded, err := Decode(encoded)
	if err != nil {
		t.Fatalf("Decode error: %v", err)
	}

	// After decoding, the value is json.Number
	if _, ok := decoded.Values[0].(json.Number); !ok {
		t.Fatalf("decoded value type = %T, expected json.Number", decoded.Values[0])
	}

	// BuildWhereClause should normalize it back to int64
	_, args, err := BuildWhereClause(decoded)
	if err != nil {
		t.Fatalf("BuildWhereClause error: %v", err)
	}
	if len(args) != 1 {
		t.Fatalf("args length = %d, want 1", len(args))
	}

	v, ok := args[0].(int64)
	if !ok {
		t.Fatalf("args[0] type = %T, want int64", args[0])
	}
	if v != 9007199254740993 {
		t.Errorf("args[0] = %d, want 9007199254740993 (precision lost!)", v)
	}
}

// =============================================================================
// Offset Mode Tests
// =============================================================================

func TestCreateOffsetCursor(t *testing.T) {
	c := CreateOffsetCursor(100)

	if c.Mode != ModeOffset {
		t.Errorf("Mode = %q, want %q", c.Mode, ModeOffset)
	}
	if c.Offset != 100 {
		t.Errorf("Offset = %d, want 100", c.Offset)
	}
	if len(c.Values) != 0 {
		t.Errorf("Values should be empty for offset cursor, got %v", c.Values)
	}
}

func TestOffsetCursor_EncodeDecode(t *testing.T) {
	tests := []struct {
		name   string
		offset int
	}{
		{"zero offset", 0},
		{"small offset", 10},
		{"large offset", 10000},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original := CreateOffsetCursor(tt.offset)
			encoded := Encode(original)

			if encoded == "" {
				t.Fatal("Encode returned empty string")
			}

			decoded, err := Decode(encoded)
			if err != nil {
				t.Fatalf("Decode error: %v", err)
			}

			if decoded.Mode != ModeOffset {
				t.Errorf("Mode = %q, want %q", decoded.Mode, ModeOffset)
			}
			if decoded.Offset != tt.offset {
				t.Errorf("Offset = %d, want %d", decoded.Offset, tt.offset)
			}
		})
	}
}

func TestOffsetCursor_DecodeRejectsNegativeOffset(t *testing.T) {
	// Manually create a cursor with negative offset (shouldn't happen in practice)
	c := &Cursor{
		Mode:   ModeOffset,
		Offset: -1,
	}

	// Encoding should return empty string for invalid offset
	encoded := Encode(c)
	if encoded != "" {
		t.Error("Encode should return empty string for negative offset")
	}
}

func TestCursor_IsOffsetMode(t *testing.T) {
	tests := []struct {
		name     string
		cursor   *Cursor
		expected bool
	}{
		{"nil cursor", nil, false},
		{"keyset cursor", &Cursor{Mode: ModeKeyset, Values: []any{1}, Columns: []string{"id"}, Ascending: []bool{true}}, false},
		{"empty mode (defaults to keyset)", &Cursor{Values: []any{1}, Columns: []string{"id"}, Ascending: []bool{true}}, false},
		{"offset cursor", &Cursor{Mode: ModeOffset, Offset: 10}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.cursor.IsOffsetMode(); got != tt.expected {
				t.Errorf("IsOffsetMode() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestCursor_IsKeysetMode(t *testing.T) {
	tests := []struct {
		name     string
		cursor   *Cursor
		expected bool
	}{
		{"nil cursor", nil, false},
		{"keyset cursor", &Cursor{Mode: ModeKeyset, Values: []any{1}, Columns: []string{"id"}, Ascending: []bool{true}}, true},
		{"empty mode (defaults to keyset)", &Cursor{Values: []any{1}, Columns: []string{"id"}, Ascending: []bool{true}}, true},
		{"offset cursor", &Cursor{Mode: ModeOffset, Offset: 10}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.cursor.IsKeysetMode(); got != tt.expected {
				t.Errorf("IsKeysetMode() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestWrapForOffsetPagination(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		limit    int
		offset   int
		expected string
	}{
		{
			name:     "basic query",
			query:    "SELECT * FROM users",
			limit:    10,
			offset:   0,
			expected: "SELECT * FROM (SELECT * FROM users) AS _paged LIMIT 10",
		},
		{
			name:     "with offset",
			query:    "SELECT * FROM users",
			limit:    10,
			offset:   20,
			expected: "SELECT * FROM (SELECT * FROM users) AS _paged LIMIT 10 OFFSET 20",
		},
		{
			name:     "query with existing ORDER BY",
			query:    "SELECT * FROM users ORDER BY id",
			limit:    5,
			offset:   10,
			expected: "SELECT * FROM (SELECT * FROM users ORDER BY id) AS _paged LIMIT 5 OFFSET 10",
		},
		{
			name:     "query with trailing semicolon",
			query:    "SELECT * FROM users;",
			limit:    10,
			offset:   0,
			expected: "SELECT * FROM (SELECT * FROM users) AS _paged LIMIT 10",
		},
		{
			name:     "query with trailing whitespace and semicolon",
			query:    "SELECT * FROM users  ; ",
			limit:    10,
			offset:   0,
			expected: "SELECT * FROM (SELECT * FROM users) AS _paged LIMIT 10",
		},
		{
			name:     "CTE query",
			query:    "WITH active AS (SELECT * FROM users WHERE active) SELECT * FROM active",
			limit:    10,
			offset:   5,
			expected: "SELECT * FROM (WITH active AS (SELECT * FROM users WHERE active) SELECT * FROM active) AS _paged LIMIT 10 OFFSET 5",
		},
		{
			name:     "zero limit and offset",
			query:    "SELECT * FROM users",
			limit:    0,
			offset:   0,
			expected: "SELECT * FROM (SELECT * FROM users) AS _paged",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := WrapForOffsetPagination(tt.query, tt.limit, tt.offset)
			if result != tt.expected {
				t.Errorf("WrapForOffsetPagination() = %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestDecode_UnknownModeRejected(t *testing.T) {
	// Create a cursor with unknown mode
	c := &Cursor{
		Mode:   "invalid",
		Offset: 10,
	}

	// Encoding should fail for unknown mode
	encoded := Encode(c)
	if encoded != "" {
		t.Error("Encode should return empty string for unknown mode")
	}
}
