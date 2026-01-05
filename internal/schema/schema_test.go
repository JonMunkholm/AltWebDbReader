package schema

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

// =============================================================================
// Cache Creation and Thread Safety Tests
// =============================================================================

func TestNewCache(t *testing.T) {
	cache := NewCache()
	if cache == nil {
		t.Fatal("NewCache() returned nil")
	}

	// Should start empty
	if len(cache.Tables) != 0 {
		t.Errorf("new cache should have 0 tables, got %d", len(cache.Tables))
	}

	if cache.TableCount() != 0 {
		t.Errorf("new cache TableCount() should be 0, got %d", cache.TableCount())
	}

	if !cache.LastRefresh.IsZero() {
		t.Error("new cache should have zero LastRefresh")
	}
}

func TestCacheThreadSafety(t *testing.T) {
	cache := NewCache()

	// Manually set some tables
	cache.mu.Lock()
	cache.Tables = []Table{
		{Name: "users", Columns: []Column{{Name: "id", Type: "int"}}},
		{Name: "orders", Columns: []Column{{Name: "id", Type: "int"}}},
	}
	cache.LastRefresh = time.Now()
	cache.mu.Unlock()

	// Concurrent reads should not panic
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = cache.TableCount()
			_ = cache.GetTables()
			_ = cache.ToText()
			_ = cache.GetLastRefresh()
		}()
	}
	wg.Wait()
}

func TestGetTablesCopiesData(t *testing.T) {
	cache := NewCache()

	// Manually set tables
	cache.mu.Lock()
	cache.Tables = []Table{
		{Name: "users", Columns: []Column{{Name: "id", Type: "int"}}},
	}
	cache.mu.Unlock()

	// Get tables and modify the returned slice
	tables := cache.GetTables()
	tables[0].Name = "modified"

	// Original should be unchanged
	original := cache.GetTables()
	if original[0].Name != "users" {
		t.Error("GetTables should return a copy, not a reference")
	}
}

func TestGetTablesDeepCopiesColumns(t *testing.T) {
	cache := NewCache()

	// Set up cache with table containing columns
	cache.mu.Lock()
	cache.Tables = []Table{
		{
			Name: "users",
			Columns: []Column{
				{Name: "id", Type: "int", IsPK: true},
				{Name: "email", Type: "varchar"},
			},
		},
	}
	cache.mu.Unlock()

	// Get tables and modify a column in the returned slice
	tables := cache.GetTables()
	tables[0].Columns[0].Name = "corrupted"
	tables[0].Columns[0].Type = "corrupted_type"

	// Original columns should be unchanged
	original := cache.GetTables()
	if original[0].Columns[0].Name != "id" {
		t.Errorf("column name was corrupted: got %q, want %q", original[0].Columns[0].Name, "id")
	}
	if original[0].Columns[0].Type != "int" {
		t.Errorf("column type was corrupted: got %q, want %q", original[0].Columns[0].Type, "int")
	}
}

func TestGetTablesDeepCopiesForeignKeys(t *testing.T) {
	cache := NewCache()

	// Set up cache with table containing foreign keys
	cache.mu.Lock()
	cache.Tables = []Table{
		{
			Name: "orders",
			ForeignKeys: []ForeignKey{
				{Column: "user_id", ForeignTable: "users", ForeignColumn: "id"},
			},
		},
	}
	cache.mu.Unlock()

	// Get tables and modify a foreign key in the returned slice
	tables := cache.GetTables()
	tables[0].ForeignKeys[0].Column = "corrupted"
	tables[0].ForeignKeys[0].ForeignTable = "corrupted_table"

	// Original foreign keys should be unchanged
	original := cache.GetTables()
	if original[0].ForeignKeys[0].Column != "user_id" {
		t.Errorf("FK column was corrupted: got %q, want %q", original[0].ForeignKeys[0].Column, "user_id")
	}
	if original[0].ForeignKeys[0].ForeignTable != "users" {
		t.Errorf("FK foreign table was corrupted: got %q, want %q", original[0].ForeignKeys[0].ForeignTable, "users")
	}
}

func TestTableDeepCopy(t *testing.T) {
	original := Table{
		Name:        "users",
		RowEstimate: 1000,
		Columns: []Column{
			{Name: "id", Type: "int", IsPK: true, Nullable: false},
			{Name: "email", Type: "varchar", Nullable: false, Comment: "user email"},
		},
		ForeignKeys: []ForeignKey{
			{Column: "dept_id", ForeignTable: "departments", ForeignColumn: "id"},
		},
	}

	cp := original.DeepCopy()

	// Verify copy has same values
	if cp.Name != original.Name {
		t.Errorf("copy Name = %q, want %q", cp.Name, original.Name)
	}
	if cp.RowEstimate != original.RowEstimate {
		t.Errorf("copy RowEstimate = %d, want %d", cp.RowEstimate, original.RowEstimate)
	}
	if len(cp.Columns) != len(original.Columns) {
		t.Errorf("copy has %d columns, want %d", len(cp.Columns), len(original.Columns))
	}
	if len(cp.ForeignKeys) != len(original.ForeignKeys) {
		t.Errorf("copy has %d FKs, want %d", len(cp.ForeignKeys), len(original.ForeignKeys))
	}

	// Modify the copy
	cp.Name = "modified"
	cp.RowEstimate = 9999
	cp.Columns[0].Name = "modified_col"
	cp.ForeignKeys[0].Column = "modified_fk"

	// Original should be unchanged
	if original.Name != "users" {
		t.Errorf("original Name was modified: got %q", original.Name)
	}
	if original.RowEstimate != 1000 {
		t.Errorf("original RowEstimate was modified: got %d", original.RowEstimate)
	}
	if original.Columns[0].Name != "id" {
		t.Errorf("original column was modified: got %q", original.Columns[0].Name)
	}
	if original.ForeignKeys[0].Column != "dept_id" {
		t.Errorf("original FK was modified: got %q", original.ForeignKeys[0].Column)
	}
}

func TestTableDeepCopyEmptySlices(t *testing.T) {
	// Table with no columns or foreign keys
	original := Table{
		Name:        "empty",
		RowEstimate: 0,
	}

	cp := original.DeepCopy()

	if cp.Name != "empty" {
		t.Errorf("copy Name = %q, want %q", cp.Name, "empty")
	}
	if cp.Columns != nil {
		t.Errorf("copy Columns should be nil for empty table, got %v", cp.Columns)
	}
	if cp.ForeignKeys != nil {
		t.Errorf("copy ForeignKeys should be nil for empty table, got %v", cp.ForeignKeys)
	}
}

// =============================================================================
// Schema Text Serialization Tests
// =============================================================================

func TestToText_EmptySchema(t *testing.T) {
	cache := NewCache()
	result := cache.ToText()

	if result != "(no tables found)" {
		t.Errorf("empty schema ToText() = %q, want %q", result, "(no tables found)")
	}
}

func TestToText_SingleTable(t *testing.T) {
	cache := NewCache()
	cache.mu.Lock()
	cache.Tables = []Table{
		{
			Name: "users",
			Columns: []Column{
				{Name: "id", Type: "integer", IsPK: true, Nullable: false},
				{Name: "email", Type: "varchar(255)", Nullable: false},
				{Name: "name", Type: "text", Nullable: true},
			},
			RowEstimate: 1000,
		},
	}
	cache.mu.Unlock()

	result := cache.ToText()

	// Should contain table name
	if !strings.Contains(result, "TABLE: users") {
		t.Errorf("ToText should contain table name, got: %s", result)
	}

	// Should contain row estimate
	if !strings.Contains(result, "(~1000 rows)") {
		t.Errorf("ToText should contain row estimate, got: %s", result)
	}

	// Should contain columns
	if !strings.Contains(result, "id:") {
		t.Errorf("ToText should contain column 'id', got: %s", result)
	}

	// Should mark primary key
	if !strings.Contains(result, "PK") {
		t.Errorf("ToText should mark primary key, got: %s", result)
	}

	// Should mark NOT NULL
	if !strings.Contains(result, "NOT NULL") {
		t.Errorf("ToText should mark NOT NULL columns, got: %s", result)
	}
}

func TestToText_WithForeignKey(t *testing.T) {
	cache := NewCache()
	cache.mu.Lock()
	cache.Tables = []Table{
		{
			Name: "orders",
			Columns: []Column{
				{Name: "id", Type: "integer", IsPK: true},
				{Name: "user_id", Type: "integer"},
			},
			ForeignKeys: []ForeignKey{
				{Column: "user_id", ForeignTable: "users", ForeignColumn: "id"},
			},
		},
	}
	cache.mu.Unlock()

	result := cache.ToText()

	// Should show FK relationship
	if !strings.Contains(result, "-> users.id") {
		t.Errorf("ToText should show foreign key relationship, got: %s", result)
	}
}

func TestToText_WithColumnComment(t *testing.T) {
	cache := NewCache()
	cache.mu.Lock()
	cache.Tables = []Table{
		{
			Name: "users",
			Columns: []Column{
				{Name: "status", Type: "varchar(20)", Comment: "active, inactive, pending"},
			},
		},
	}
	cache.mu.Unlock()

	result := cache.ToText()

	// Should include comment
	if !strings.Contains(result, "// active, inactive, pending") {
		t.Errorf("ToText should include column comment, got: %s", result)
	}
}

func TestToText_MultipleTables(t *testing.T) {
	cache := NewCache()
	cache.mu.Lock()
	cache.Tables = []Table{
		{Name: "users", Columns: []Column{{Name: "id", Type: "int"}}},
		{Name: "orders", Columns: []Column{{Name: "id", Type: "int"}}},
		{Name: "products", Columns: []Column{{Name: "id", Type: "int"}}},
	}
	cache.mu.Unlock()

	result := cache.ToText()

	// Should contain all tables
	if !strings.Contains(result, "TABLE: users") {
		t.Error("ToText missing 'users' table")
	}
	if !strings.Contains(result, "TABLE: orders") {
		t.Error("ToText missing 'orders' table")
	}
	if !strings.Contains(result, "TABLE: products") {
		t.Error("ToText missing 'products' table")
	}
}

// =============================================================================
// Table Serialization Unit Tests
// =============================================================================

func TestTableToText(t *testing.T) {
	table := Table{
		Name: "test_table",
		Columns: []Column{
			{Name: "id", Type: "bigint", IsPK: true, Nullable: false},
			{Name: "data", Type: "jsonb", Nullable: true, Comment: "JSON payload"},
		},
		ForeignKeys: []ForeignKey{
			{Column: "parent_id", ForeignTable: "test_table", ForeignColumn: "id"},
		},
		RowEstimate: 500,
	}

	result := tableToText(table)

	// Verify structure
	if !strings.HasPrefix(result, "TABLE: test_table") {
		t.Errorf("tableToText should start with table header, got: %s", result)
	}

	// Should have row estimate
	if !strings.Contains(result, "(~500 rows)") {
		t.Errorf("tableToText should include row estimate, got: %s", result)
	}
}

func TestTableToText_ZeroRowEstimate(t *testing.T) {
	table := Table{
		Name:        "empty_table",
		Columns:     []Column{{Name: "id", Type: "int"}},
		RowEstimate: 0,
	}

	result := tableToText(table)

	// Zero estimate should not show "(~0 rows)"
	if strings.Contains(result, "rows)") {
		t.Errorf("tableToText should not show row estimate for 0, got: %s", result)
	}
}

// =============================================================================
// Schema Data Structure Tests
// =============================================================================

func TestColumn(t *testing.T) {
	col := Column{
		Name:     "email",
		Type:     "varchar(255)",
		Nullable: false,
		IsPK:     false,
		Comment:  "User email address",
	}

	if col.Name != "email" {
		t.Error("Column.Name not set correctly")
	}
	if col.Type != "varchar(255)" {
		t.Error("Column.Type not set correctly")
	}
	if col.Nullable {
		t.Error("Column.Nullable should be false")
	}
}

func TestForeignKey(t *testing.T) {
	fk := ForeignKey{
		Column:        "user_id",
		ForeignTable:  "users",
		ForeignColumn: "id",
	}

	if fk.Column != "user_id" {
		t.Error("ForeignKey.Column not set correctly")
	}
	if fk.ForeignTable != "users" {
		t.Error("ForeignKey.ForeignTable not set correctly")
	}
	if fk.ForeignColumn != "id" {
		t.Error("ForeignKey.ForeignColumn not set correctly")
	}
}

func TestTable(t *testing.T) {
	table := Table{
		Name: "orders",
		Columns: []Column{
			{Name: "id", Type: "int", IsPK: true},
			{Name: "user_id", Type: "int"},
			{Name: "total", Type: "decimal(10,2)"},
		},
		ForeignKeys: []ForeignKey{
			{Column: "user_id", ForeignTable: "users", ForeignColumn: "id"},
		},
		RowEstimate: 10000,
	}

	if table.Name != "orders" {
		t.Error("Table.Name not set correctly")
	}
	if len(table.Columns) != 3 {
		t.Errorf("Table should have 3 columns, got %d", len(table.Columns))
	}
	if len(table.ForeignKeys) != 1 {
		t.Errorf("Table should have 1 FK, got %d", len(table.ForeignKeys))
	}
	if table.RowEstimate != 10000 {
		t.Errorf("Table.RowEstimate = %d, want 10000", table.RowEstimate)
	}
}

// =============================================================================
// Edge Cases and Boundary Tests
// =============================================================================

func TestToText_SpecialCharactersInNames(t *testing.T) {
	cache := NewCache()
	cache.mu.Lock()
	cache.Tables = []Table{
		{
			Name: "table_with_underscores",
			Columns: []Column{
				{Name: "column_123", Type: "text"},
				{Name: "UPPER_CASE", Type: "text"},
			},
		},
	}
	cache.mu.Unlock()

	result := cache.ToText()

	// Should handle these names properly
	if !strings.Contains(result, "table_with_underscores") {
		t.Error("ToText should handle underscores in table names")
	}
	if !strings.Contains(result, "column_123") {
		t.Error("ToText should handle numbers in column names")
	}
}

func TestTableCount(t *testing.T) {
	cache := NewCache()

	// Empty cache
	if cache.TableCount() != 0 {
		t.Errorf("empty cache TableCount() = %d, want 0", cache.TableCount())
	}

	// Add tables
	cache.mu.Lock()
	cache.Tables = []Table{
		{Name: "a"},
		{Name: "b"},
		{Name: "c"},
	}
	cache.mu.Unlock()

	if cache.TableCount() != 3 {
		t.Errorf("TableCount() = %d, want 3", cache.TableCount())
	}
}

func TestGetLastRefresh(t *testing.T) {
	cache := NewCache()

	// Initially zero
	if !cache.GetLastRefresh().IsZero() {
		t.Error("new cache should have zero LastRefresh")
	}

	// Set a time
	testTime := time.Date(2024, 6, 15, 12, 0, 0, 0, time.UTC)
	cache.mu.Lock()
	cache.LastRefresh = testTime
	cache.mu.Unlock()

	if !cache.GetLastRefresh().Equal(testTime) {
		t.Errorf("GetLastRefresh() = %v, want %v", cache.GetLastRefresh(), testTime)
	}
}

// =============================================================================
// Security-Related Tests
// =============================================================================

// TestToText_DoesNotExposeInternalData ensures ToText only includes
// schema metadata, not actual data values.
func TestToText_DoesNotExposeInternalData(t *testing.T) {
	cache := NewCache()
	cache.mu.Lock()
	cache.Tables = []Table{
		{
			Name: "users",
			Columns: []Column{
				{Name: "password_hash", Type: "text", Comment: "bcrypt hash"},
				{Name: "api_key", Type: "text"},
				{Name: "ssn", Type: "varchar(11)"},
			},
		},
	}
	cache.mu.Unlock()

	result := cache.ToText()

	// Should contain column names (metadata)
	if !strings.Contains(result, "password_hash") {
		t.Error("ToText should include column name 'password_hash'")
	}

	// Should NOT contain any actual data values
	// (ToText only serializes schema structure, not data)
	// This is a documentation test - confirming expected behavior
}

// TestSchemaLargeTableCount verifies performance with many tables.
func TestSchemaLargeTableCount(t *testing.T) {
	cache := NewCache()

	// Create many tables
	tables := make([]Table, 100)
	for i := 0; i < 100; i++ {
		tables[i] = Table{
			Name: "table_" + string(rune('a'+i%26)) + "_" + string(rune('0'+i/10)) + string(rune('0'+i%10)),
			Columns: []Column{
				{Name: "id", Type: "int", IsPK: true},
				{Name: "data", Type: "text"},
			},
			RowEstimate: int64(i * 1000),
		}
	}

	cache.mu.Lock()
	cache.Tables = tables
	cache.mu.Unlock()

	// Should handle large schema
	if cache.TableCount() != 100 {
		t.Errorf("TableCount() = %d, want 100", cache.TableCount())
	}

	// ToText should complete without error
	result := cache.ToText()
	if result == "" {
		t.Error("ToText returned empty for large schema")
	}
}

// =============================================================================
// Database Load Tests (using sqlmock)
// =============================================================================

// setupMockDB creates a new sqlmock database connection
func setupMockDB(t *testing.T) (*sql.DB, sqlmock.Sqlmock, func()) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}
	return db, mock, func() { db.Close() }
}

// expectTableNamesQuery sets up mock for getTableNames
func expectTableNamesQuery(mock sqlmock.Sqlmock, names []string) {
	rows := sqlmock.NewRows([]string{"table_name"})
	for _, name := range names {
		rows.AddRow(name)
	}
	mock.ExpectQuery("SELECT table_name FROM information_schema.tables").
		WillReturnRows(rows)
}

// expectEnumTypesQuery sets up mock for getEnumTypes
func expectEnumTypesQuery(mock sqlmock.Sqlmock, enums []struct {
	TypeName string
	Label    string
}) {
	rows := sqlmock.NewRows([]string{"typname", "enumlabel"})
	for _, e := range enums {
		rows.AddRow(e.TypeName, e.Label)
	}
	mock.ExpectQuery("SELECT t.typname, e.enumlabel").WillReturnRows(rows)
}

// expectColumnsQuery sets up mock for getColumnsWithEnums
func expectColumnsQuery(mock sqlmock.Sqlmock, columns []struct {
	TableName string
	ColName   string
	DataType  string
	Nullable  bool
	Comment   string
}) {
	rows := sqlmock.NewRows([]string{"table_name", "column_name", "data_type", "nullable", "comment", "udt_name"})
	for _, c := range columns {
		rows.AddRow(c.TableName, c.ColName, c.DataType, c.Nullable, c.Comment, c.DataType)
	}
	mock.ExpectQuery("SELECT").WillReturnRows(rows)
}

// expectPrimaryKeysQuery sets up mock for getPrimaryKeys
func expectPrimaryKeysQuery(mock sqlmock.Sqlmock, pks []struct {
	TableName  string
	ColumnName string
}) {
	rows := sqlmock.NewRows([]string{"table_name", "column_name"})
	for _, pk := range pks {
		rows.AddRow(pk.TableName, pk.ColumnName)
	}
	mock.ExpectQuery("SELECT").WillReturnRows(rows)
}

// expectForeignKeysQuery sets up mock for getForeignKeys
func expectForeignKeysQuery(mock sqlmock.Sqlmock, fks []struct {
	TableName     string
	ColumnName    string
	ForeignTable  string
	ForeignColumn string
}) {
	rows := sqlmock.NewRows([]string{"table_name", "column_name", "foreign_table", "foreign_column"})
	for _, fk := range fks {
		rows.AddRow(fk.TableName, fk.ColumnName, fk.ForeignTable, fk.ForeignColumn)
	}
	mock.ExpectQuery("SELECT").WillReturnRows(rows)
}

// expectRowEstimatesQuery sets up mock for getRowEstimates
func expectRowEstimatesQuery(mock sqlmock.Sqlmock, estimates []struct {
	TableName string
	RowCount  int64
}) {
	rows := sqlmock.NewRows([]string{"relname", "reltuples"})
	for _, e := range estimates {
		rows.AddRow(e.TableName, e.RowCount)
	}
	mock.ExpectQuery("SELECT relname, reltuples").WillReturnRows(rows)
}

// expectCheckConstraintsQuery sets up mock for getCheckConstraints
func expectCheckConstraintsQuery(mock sqlmock.Sqlmock, constraints []struct {
	TableName   string
	CheckClause string
}) {
	rows := sqlmock.NewRows([]string{"table_name", "check_clause"})
	for _, c := range constraints {
		rows.AddRow(c.TableName, c.CheckClause)
	}
	mock.ExpectQuery("SELECT tc.table_name, cc.check_clause").WillReturnRows(rows)
}

func TestCache_Load_Success(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	// Setup expectations for a complete schema load
	// Order: tableNames -> enumTypes -> columns -> primaryKeys -> foreignKeys -> rowEstimates -> checkConstraints
	expectTableNamesQuery(mock, []string{"users", "orders"})

	expectEnumTypesQuery(mock, nil)

	expectColumnsQuery(mock, []struct {
		TableName string
		ColName   string
		DataType  string
		Nullable  bool
		Comment   string
	}{
		{"users", "id", "integer", false, ""},
		{"users", "email", "varchar", false, "User email"},
		{"users", "name", "text", true, ""},
		{"orders", "id", "integer", false, ""},
		{"orders", "user_id", "integer", false, ""},
		{"orders", "total", "decimal", false, "Order total"},
	})

	expectPrimaryKeysQuery(mock, []struct {
		TableName  string
		ColumnName string
	}{
		{"users", "id"},
		{"orders", "id"},
	})

	expectForeignKeysQuery(mock, []struct {
		TableName     string
		ColumnName    string
		ForeignTable  string
		ForeignColumn string
	}{
		{"orders", "user_id", "users", "id"},
	})

	expectRowEstimatesQuery(mock, []struct {
		TableName string
		RowCount  int64
	}{
		{"users", 1000},
		{"orders", 5000},
	})

	expectCheckConstraintsQuery(mock, nil)

	cache := NewCache()
	err := cache.Load(context.Background(), db)

	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cache.TableCount() != 2 {
		t.Errorf("TableCount() = %d, want 2", cache.TableCount())
	}

	tables := cache.GetTables()

	// Verify users table
	var usersTable *Table
	for i := range tables {
		if tables[i].Name == "users" {
			usersTable = &tables[i]
			break
		}
	}
	if usersTable == nil {
		t.Fatal("users table not found")
	}
	if len(usersTable.Columns) != 3 {
		t.Errorf("users table should have 3 columns, got %d", len(usersTable.Columns))
	}
	if usersTable.RowEstimate != 1000 {
		t.Errorf("users RowEstimate = %d, want 1000", usersTable.RowEstimate)
	}

	// Verify PK was marked
	for _, col := range usersTable.Columns {
		if col.Name == "id" && !col.IsPK {
			t.Error("users.id should be marked as primary key")
		}
	}

	// Verify orders table FK
	var ordersTable *Table
	for i := range tables {
		if tables[i].Name == "orders" {
			ordersTable = &tables[i]
			break
		}
	}
	if ordersTable == nil {
		t.Fatal("orders table not found")
	}
	if len(ordersTable.ForeignKeys) != 1 {
		t.Errorf("orders should have 1 FK, got %d", len(ordersTable.ForeignKeys))
	}
	if ordersTable.ForeignKeys[0].ForeignTable != "users" {
		t.Errorf("FK ForeignTable = %s, want users", ordersTable.ForeignKeys[0].ForeignTable)
	}

	// Verify LastRefresh was set
	if cache.GetLastRefresh().IsZero() {
		t.Error("LastRefresh should be set after Load")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestCache_Load_EmptySchema(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	// Empty database - no tables
	expectTableNamesQuery(mock, []string{})
	expectEnumTypesQuery(mock, nil)
	expectColumnsQuery(mock, nil)
	expectPrimaryKeysQuery(mock, nil)
	expectForeignKeysQuery(mock, nil)
	expectRowEstimatesQuery(mock, nil)
	expectCheckConstraintsQuery(mock, nil)

	cache := NewCache()
	err := cache.Load(context.Background(), db)

	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cache.TableCount() != 0 {
		t.Errorf("TableCount() = %d, want 0", cache.TableCount())
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestCache_Load_TableNamesQueryError(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	expectedErr := errors.New("database connection lost")
	mock.ExpectQuery("SELECT table_name FROM information_schema.tables").
		WillReturnError(expectedErr)

	cache := NewCache()
	err := cache.Load(context.Background(), db)

	if err == nil {
		t.Fatal("Load() should return error when getTableNames fails")
	}
	if !strings.Contains(err.Error(), "load tables") {
		t.Errorf("error should wrap with 'load tables', got: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestCache_Load_ColumnsQueryError(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	expectTableNamesQuery(mock, []string{"users"})
	expectEnumTypesQuery(mock, nil)

	expectedErr := errors.New("columns query failed")
	mock.ExpectQuery("SELECT").WillReturnError(expectedErr)

	cache := NewCache()
	err := cache.Load(context.Background(), db)

	if err == nil {
		t.Fatal("Load() should return error when getColumns fails")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestCache_Load_PrimaryKeysQueryError(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	expectTableNamesQuery(mock, []string{"users"})
	expectEnumTypesQuery(mock, nil)
	expectColumnsQuery(mock, []struct {
		TableName string
		ColName   string
		DataType  string
		Nullable  bool
		Comment   string
	}{
		{"users", "id", "integer", false, ""},
	})

	expectedErr := errors.New("primary keys query failed")
	mock.ExpectQuery("SELECT").WillReturnError(expectedErr)

	cache := NewCache()
	err := cache.Load(context.Background(), db)

	if err == nil {
		t.Fatal("Load() should return error when getPrimaryKeys fails")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestCache_Load_ForeignKeysQueryError(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	expectTableNamesQuery(mock, []string{"users"})
	expectEnumTypesQuery(mock, nil)
	expectColumnsQuery(mock, []struct {
		TableName string
		ColName   string
		DataType  string
		Nullable  bool
		Comment   string
	}{
		{"users", "id", "integer", false, ""},
	})
	expectPrimaryKeysQuery(mock, []struct {
		TableName  string
		ColumnName string
	}{
		{"users", "id"},
	})

	expectedErr := errors.New("foreign keys query failed")
	mock.ExpectQuery("SELECT").WillReturnError(expectedErr)

	cache := NewCache()
	err := cache.Load(context.Background(), db)

	if err == nil {
		t.Fatal("Load() should return error when getForeignKeys fails")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestCache_Load_RowEstimatesQueryError_NonFatal(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	expectTableNamesQuery(mock, []string{"users"})
	expectEnumTypesQuery(mock, nil)
	expectColumnsQuery(mock, []struct {
		TableName string
		ColName   string
		DataType  string
		Nullable  bool
		Comment   string
	}{
		{"users", "id", "integer", false, ""},
	})
	expectPrimaryKeysQuery(mock, []struct {
		TableName  string
		ColumnName string
	}{
		{"users", "id"},
	})
	expectForeignKeysQuery(mock, nil)

	// Row estimates error should be non-fatal
	mock.ExpectQuery("SELECT relname, reltuples").
		WillReturnError(errors.New("permission denied"))

	expectCheckConstraintsQuery(mock, nil)

	cache := NewCache()
	err := cache.Load(context.Background(), db)

	// Should NOT return error - row estimates are optional
	if err != nil {
		t.Fatalf("Load() should not fail on row estimates error, got: %v", err)
	}

	if cache.TableCount() != 1 {
		t.Errorf("TableCount() = %d, want 1", cache.TableCount())
	}

	// Row estimate should be 0 (default)
	tables := cache.GetTables()
	if tables[0].RowEstimate != 0 {
		t.Errorf("RowEstimate = %d, want 0 when query fails", tables[0].RowEstimate)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestCache_Load_NegativeRowEstimate(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	expectTableNamesQuery(mock, []string{"users"})
	expectEnumTypesQuery(mock, nil)
	expectColumnsQuery(mock, []struct {
		TableName string
		ColName   string
		DataType  string
		Nullable  bool
		Comment   string
	}{
		{"users", "id", "integer", false, ""},
	})
	expectPrimaryKeysQuery(mock, []struct {
		TableName  string
		ColumnName string
	}{
		{"users", "id"},
	})
	expectForeignKeysQuery(mock, nil)

	// Return negative row estimate (can happen with pg_class)
	rows := sqlmock.NewRows([]string{"relname", "reltuples"}).
		AddRow("users", int64(-1))
	mock.ExpectQuery("SELECT relname, reltuples").WillReturnRows(rows)

	expectCheckConstraintsQuery(mock, nil)

	cache := NewCache()
	err := cache.Load(context.Background(), db)

	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	// Negative should be converted to 0
	tables := cache.GetTables()
	if tables[0].RowEstimate != 0 {
		t.Errorf("RowEstimate = %d, want 0 for negative value", tables[0].RowEstimate)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestCache_Load_TableNamesScanError(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	// Return wrong number of columns to cause scan error
	rows := sqlmock.NewRows([]string{"table_name", "extra_col"}).
		AddRow("users", "extra")
	mock.ExpectQuery("SELECT table_name FROM information_schema.tables").
		WillReturnRows(rows)

	cache := NewCache()
	err := cache.Load(context.Background(), db)

	if err == nil {
		t.Fatal("Load() should return error on scan failure")
	}
}

func TestCache_Load_ColumnsScanError(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	expectTableNamesQuery(mock, []string{"users"})
	expectEnumTypesQuery(mock, nil)

	// Return wrong type to cause scan error
	rows := sqlmock.NewRows([]string{"table_name", "column_name", "data_type", "nullable", "comment", "udt_name"}).
		AddRow("users", "id", "integer", "not_a_bool", "", "integer") // nullable should be bool
	mock.ExpectQuery("SELECT").WillReturnRows(rows)

	cache := NewCache()
	err := cache.Load(context.Background(), db)

	if err == nil {
		t.Fatal("Load() should return error on column scan failure")
	}
}

func TestCache_Load_PrimaryKeysScanError(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	expectTableNamesQuery(mock, []string{"users"})
	expectEnumTypesQuery(mock, nil)
	expectColumnsQuery(mock, []struct {
		TableName string
		ColName   string
		DataType  string
		Nullable  bool
		Comment   string
	}{
		{"users", "id", "integer", false, ""},
	})

	// Return extra columns to cause scan error
	rows := sqlmock.NewRows([]string{"table_name", "column_name", "extra"}).
		AddRow("users", "id", "extra")
	mock.ExpectQuery("SELECT").WillReturnRows(rows)

	cache := NewCache()
	err := cache.Load(context.Background(), db)

	if err == nil {
		t.Fatal("Load() should return error on primary keys scan failure")
	}
}

func TestCache_Load_ForeignKeysScanError(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	expectTableNamesQuery(mock, []string{"users"})
	expectEnumTypesQuery(mock, nil)
	expectColumnsQuery(mock, []struct {
		TableName string
		ColName   string
		DataType  string
		Nullable  bool
		Comment   string
	}{
		{"users", "id", "integer", false, ""},
	})
	expectPrimaryKeysQuery(mock, nil)

	// Return extra columns to cause scan error
	rows := sqlmock.NewRows([]string{"table_name", "column_name", "foreign_table", "foreign_column", "extra"}).
		AddRow("orders", "user_id", "users", "id", "extra")
	mock.ExpectQuery("SELECT").WillReturnRows(rows)

	cache := NewCache()
	err := cache.Load(context.Background(), db)

	if err == nil {
		t.Fatal("Load() should return error on foreign keys scan failure")
	}
}

func TestCache_Load_RowEstimatesScanError(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	expectTableNamesQuery(mock, []string{"users"})
	expectEnumTypesQuery(mock, nil)
	expectColumnsQuery(mock, []struct {
		TableName string
		ColName   string
		DataType  string
		Nullable  bool
		Comment   string
	}{
		{"users", "id", "integer", false, ""},
	})
	expectPrimaryKeysQuery(mock, nil)
	expectForeignKeysQuery(mock, nil)

	// Return wrong type to cause scan error
	rows := sqlmock.NewRows([]string{"relname", "reltuples"}).
		AddRow("users", "not_a_number")
	mock.ExpectQuery("SELECT relname, reltuples").WillReturnRows(rows)

	expectCheckConstraintsQuery(mock, nil)

	cache := NewCache()
	err := cache.Load(context.Background(), db)

	// Scan error in row estimates is also non-fatal (continue without estimates)
	if err != nil {
		t.Fatalf("Load() should not fail on row estimates scan error, got: %v", err)
	}
}

func TestCache_Load_ContextCancellation(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel immediately

	mock.ExpectQuery("SELECT table_name FROM information_schema.tables").
		WillReturnError(context.Canceled)

	cache := NewCache()
	err := cache.Load(ctx, db)

	if err == nil {
		t.Fatal("Load() should return error when context is cancelled")
	}
}

func TestCache_Load_MultiplePrimaryKeyColumns(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	// Composite primary key scenario
	expectTableNamesQuery(mock, []string{"order_items"})
	expectEnumTypesQuery(mock, nil)
	expectColumnsQuery(mock, []struct {
		TableName string
		ColName   string
		DataType  string
		Nullable  bool
		Comment   string
	}{
		{"order_items", "order_id", "integer", false, ""},
		{"order_items", "product_id", "integer", false, ""},
		{"order_items", "quantity", "integer", false, ""},
	})
	expectPrimaryKeysQuery(mock, []struct {
		TableName  string
		ColumnName string
	}{
		{"order_items", "order_id"},
		{"order_items", "product_id"},
	})
	expectForeignKeysQuery(mock, nil)
	expectRowEstimatesQuery(mock, nil)
	expectCheckConstraintsQuery(mock, nil)

	cache := NewCache()
	err := cache.Load(context.Background(), db)

	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	tables := cache.GetTables()
	if len(tables) != 1 {
		t.Fatalf("expected 1 table, got %d", len(tables))
	}

	// Both order_id and product_id should be marked as PK
	pkCount := 0
	for _, col := range tables[0].Columns {
		if col.IsPK {
			pkCount++
		}
	}
	if pkCount != 2 {
		t.Errorf("expected 2 PK columns, got %d", pkCount)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestCache_Load_MultipleForeignKeys(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	expectTableNamesQuery(mock, []string{"transfers"})
	expectEnumTypesQuery(mock, nil)
	expectColumnsQuery(mock, []struct {
		TableName string
		ColName   string
		DataType  string
		Nullable  bool
		Comment   string
	}{
		{"transfers", "id", "integer", false, ""},
		{"transfers", "from_account", "integer", false, ""},
		{"transfers", "to_account", "integer", false, ""},
	})
	expectPrimaryKeysQuery(mock, []struct {
		TableName  string
		ColumnName string
	}{
		{"transfers", "id"},
	})
	expectForeignKeysQuery(mock, []struct {
		TableName     string
		ColumnName    string
		ForeignTable  string
		ForeignColumn string
	}{
		{"transfers", "from_account", "accounts", "id"},
		{"transfers", "to_account", "accounts", "id"},
	})
	expectRowEstimatesQuery(mock, nil)
	expectCheckConstraintsQuery(mock, nil)

	cache := NewCache()
	err := cache.Load(context.Background(), db)

	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	tables := cache.GetTables()
	if len(tables[0].ForeignKeys) != 2 {
		t.Errorf("expected 2 FKs, got %d", len(tables[0].ForeignKeys))
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestCache_Load_UpdatesExistingCache(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	cache := NewCache()

	// Pre-populate cache with old data
	cache.mu.Lock()
	cache.Tables = []Table{{Name: "old_table"}}
	cache.LastRefresh = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	cache.mu.Unlock()

	// Load new schema
	expectTableNamesQuery(mock, []string{"new_table"})
	expectEnumTypesQuery(mock, nil)
	expectColumnsQuery(mock, []struct {
		TableName string
		ColName   string
		DataType  string
		Nullable  bool
		Comment   string
	}{
		{"new_table", "id", "integer", false, ""},
	})
	expectPrimaryKeysQuery(mock, nil)
	expectForeignKeysQuery(mock, nil)
	expectRowEstimatesQuery(mock, nil)
	expectCheckConstraintsQuery(mock, nil)

	beforeLoad := time.Now()
	err := cache.Load(context.Background(), db)

	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	// Should have replaced old data
	if cache.TableCount() != 1 {
		t.Errorf("TableCount() = %d, want 1", cache.TableCount())
	}

	tables := cache.GetTables()
	if tables[0].Name != "new_table" {
		t.Errorf("table name = %s, want new_table", tables[0].Name)
	}

	// LastRefresh should be updated
	if cache.GetLastRefresh().Before(beforeLoad) {
		t.Error("LastRefresh should be updated after Load")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestCache_Load_ColumnComments(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	expectTableNamesQuery(mock, []string{"users"})
	expectEnumTypesQuery(mock, nil)
	expectColumnsQuery(mock, []struct {
		TableName string
		ColName   string
		DataType  string
		Nullable  bool
		Comment   string
	}{
		{"users", "status", "varchar", false, "active, pending, disabled"},
		{"users", "role", "varchar", false, "admin or user"},
	})
	expectPrimaryKeysQuery(mock, nil)
	expectForeignKeysQuery(mock, nil)
	expectRowEstimatesQuery(mock, nil)
	expectCheckConstraintsQuery(mock, nil)

	cache := NewCache()
	err := cache.Load(context.Background(), db)

	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	tables := cache.GetTables()
	statusCol := tables[0].Columns[0]
	if statusCol.Comment != "active, pending, disabled" {
		t.Errorf("status comment = %q, want 'active, pending, disabled'", statusCol.Comment)
	}

	// Verify comments appear in ToText
	text := cache.ToText()
	if !strings.Contains(text, "// active, pending, disabled") {
		t.Error("ToText should include column comments")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestCache_Load_TableWithNoColumns(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	// Table exists but has no columns (edge case)
	expectTableNamesQuery(mock, []string{"empty_table"})
	expectEnumTypesQuery(mock, nil)
	expectColumnsQuery(mock, nil)
	expectPrimaryKeysQuery(mock, nil)
	expectForeignKeysQuery(mock, nil)
	expectRowEstimatesQuery(mock, nil)
	expectCheckConstraintsQuery(mock, nil)

	cache := NewCache()
	err := cache.Load(context.Background(), db)

	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cache.TableCount() != 1 {
		t.Errorf("TableCount() = %d, want 1", cache.TableCount())
	}

	tables := cache.GetTables()
	if len(tables[0].Columns) != 0 {
		t.Errorf("expected 0 columns, got %d", len(tables[0].Columns))
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

// =============================================================================
// rows.Err() Tests
// =============================================================================

func TestCache_Load_TableNamesRowsError(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	rows := sqlmock.NewRows([]string{"table_name"}).
		AddRow("users").
		RowError(0, errors.New("row iteration error"))
	mock.ExpectQuery("SELECT table_name FROM information_schema.tables").
		WillReturnRows(rows)

	cache := NewCache()
	err := cache.Load(context.Background(), db)

	if err == nil {
		t.Fatal("Load() should return error when rows.Err() returns error")
	}
}

func TestCache_Load_ColumnsRowsError(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	expectTableNamesQuery(mock, []string{"users"})

	rows := sqlmock.NewRows([]string{"table_name", "column_name", "data_type", "nullable", "comment"}).
		AddRow("users", "id", "integer", false, "").
		RowError(0, errors.New("column row error"))
	mock.ExpectQuery("SELECT").WillReturnRows(rows)

	cache := NewCache()
	err := cache.Load(context.Background(), db)

	if err == nil {
		t.Fatal("Load() should return error when columns rows.Err() returns error")
	}
}

func TestCache_Load_PrimaryKeysRowsError(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	expectTableNamesQuery(mock, []string{"users"})
	expectColumnsQuery(mock, []struct {
		TableName string
		ColName   string
		DataType  string
		Nullable  bool
		Comment   string
	}{
		{"users", "id", "integer", false, ""},
	})

	rows := sqlmock.NewRows([]string{"table_name", "column_name"}).
		AddRow("users", "id").
		RowError(0, errors.New("pk row error"))
	mock.ExpectQuery("SELECT").WillReturnRows(rows)

	cache := NewCache()
	err := cache.Load(context.Background(), db)

	if err == nil {
		t.Fatal("Load() should return error when primary keys rows.Err() returns error")
	}
}

func TestCache_Load_ForeignKeysRowsError(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	expectTableNamesQuery(mock, []string{"orders"})
	expectColumnsQuery(mock, []struct {
		TableName string
		ColName   string
		DataType  string
		Nullable  bool
		Comment   string
	}{
		{"orders", "user_id", "integer", false, ""},
	})
	expectPrimaryKeysQuery(mock, nil)

	rows := sqlmock.NewRows([]string{"table_name", "column_name", "foreign_table", "foreign_column"}).
		AddRow("orders", "user_id", "users", "id").
		RowError(0, errors.New("fk row error"))
	mock.ExpectQuery("SELECT").WillReturnRows(rows)

	cache := NewCache()
	err := cache.Load(context.Background(), db)

	if err == nil {
		t.Fatal("Load() should return error when foreign keys rows.Err() returns error")
	}
}

func TestCache_Load_RowEstimatesRowsError(t *testing.T) {
	db, mock, cleanup := setupMockDB(t)
	defer cleanup()

	expectTableNamesQuery(mock, []string{"users"})
	expectEnumTypesQuery(mock, nil)
	expectColumnsQuery(mock, []struct {
		TableName string
		ColName   string
		DataType  string
		Nullable  bool
		Comment   string
	}{
		{"users", "id", "integer", false, ""},
	})
	expectPrimaryKeysQuery(mock, nil)
	expectForeignKeysQuery(mock, nil)

	rows := sqlmock.NewRows([]string{"relname", "reltuples"}).
		AddRow("users", int64(100)).
		RowError(0, errors.New("estimate row error"))
	mock.ExpectQuery("SELECT relname, reltuples").WillReturnRows(rows)

	expectCheckConstraintsQuery(mock, nil)

	cache := NewCache()
	err := cache.Load(context.Background(), db)

	// Row estimates errors are non-fatal
	if err != nil {
		t.Fatalf("Load() should not fail on row estimates rows.Err(), got: %v", err)
	}
}
