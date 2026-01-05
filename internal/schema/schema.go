// Package schema provides database schema introspection and caching for LLM context.
//
// The schema cache loads table structures, column types, primary keys, and foreign keys
// from the database. This information is used to provide context to LLM providers when
// generating SQL queries, helping them understand the data model.
//
// The cache is populated at startup and can be refreshed via the /api/v1/schema/refresh
// endpoint. It is thread-safe and supports concurrent reads (common case) and occasional
// writes (refresh).
//
// Schema Information Captured:
// - Table names
// - Column names, types (int, varchar, timestamp, etc.), and nullability
// - Primary key columns
// - Foreign key relationships with target table/column
// - Row count estimates (from PostgreSQL statistics)
// - Column comments (from PostgreSQL pg_description)
//
// Thread Safety:
// Cache operations are protected by sync.RWMutex. GetTables, ToText, and other
// read operations can run concurrently. Load() acquires a write lock but is fast
// (runs once at startup and on explicit refresh).
//
// Usage:
//
//	// Create and load at startup
//	cache := schema.NewCache()
//	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
//	defer cancel()
//	if err := cache.Load(ctx, db); err != nil {
//	    log.Fatal(err)
//	}
//
//	// Use in LLM context
//	schemaText := cache.ToText()
//	resp, _ := llmProvider.GenerateSQL(ctx, llm.GenerateRequest{
//	    Prompt: "Find users created today",
//	    Schema: schemaText,
//	})
//
//	// Refresh when schema changes
//	cache.Load(ctx, db)
package schema

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Cache holds the database schema information for LLM context.
// It is safe for concurrent read access (the common case) via RWMutex.
// Write access is serialized (only at startup and during refresh).
type Cache struct {
	Tables      []Table      // Database tables
	LastRefresh time.Time    // When the cache was last loaded
	mu          sync.RWMutex // Protects Tables and LastRefresh
}

// Table represents a database table and its structure.
type Table struct {
	Name             string       // Table name (e.g., "users")
	Columns          []Column     // Columns in the table
	ForeignKeys      []ForeignKey // Foreign key relationships
	RowEstimate      int64        // Approximate row count from PostgreSQL statistics
	CheckConstraints []string     // CHECK constraint expressions (e.g., "age >= 0")
}

// Column represents a table column.
type Column struct {
	Name       string   // Column name (e.g., "id", "email")
	Type       string   // Column data type (e.g., "integer", "text", "timestamp")
	Nullable   bool     // Whether NULL values are allowed
	IsPK       bool     // Whether this column is part of the primary key
	Comment    string   // Column comment from PostgreSQL, if any
	EnumValues []string // For enum types, the list of allowed values
}

// ForeignKey represents a foreign key relationship between tables.
type ForeignKey struct {
	Column        string // Local column name that references another table
	ForeignTable  string // Target table name
	ForeignColumn string // Target column name in the foreign table
}

// FilterOptions controls what schema information is included in LLM exports.
// Use for secure-by-default configuration to minimize data exposure to LLM providers.
type FilterOptions struct {
	IncludeComments  bool     // Include column comments (false = exclude for security)
	IncludeRowCounts bool     // Include row count estimates (false = exclude)
	ExcludeTables    []string // Glob patterns for tables to exclude (e.g., "pg_*", "_*")
}

// MaxCommentLength is the maximum allowed length for column comments.
// Comments longer than this are truncated to prevent prompt injection via excessively long text.
const MaxCommentLength = 200

// DeepCopy returns a deep copy of the Table, including all nested slices.
// This prevents callers from corrupting cached data by modifying returned values.
func (t Table) DeepCopy() Table {
	cp := Table{
		Name:        t.Name,
		RowEstimate: t.RowEstimate,
	}

	// Deep copy columns (Column now has EnumValues slice, so we need to copy each)
	if len(t.Columns) > 0 {
		cp.Columns = make([]Column, len(t.Columns))
		for i, col := range t.Columns {
			cp.Columns[i] = col
			if len(col.EnumValues) > 0 {
				cp.Columns[i].EnumValues = make([]string, len(col.EnumValues))
				copy(cp.Columns[i].EnumValues, col.EnumValues)
			}
		}
	}

	// Deep copy foreign keys (ForeignKey has no slices, so element copy is sufficient)
	if len(t.ForeignKeys) > 0 {
		cp.ForeignKeys = make([]ForeignKey, len(t.ForeignKeys))
		copy(cp.ForeignKeys, t.ForeignKeys)
	}

	// Deep copy check constraints
	if len(t.CheckConstraints) > 0 {
		cp.CheckConstraints = make([]string, len(t.CheckConstraints))
		copy(cp.CheckConstraints, t.CheckConstraints)
	}

	return cp
}

// NewCache creates an empty schema cache.
// You must call Load() before using the cache.
func NewCache() *Cache {
	return &Cache{}
}

// Load fetches the schema from the database and caches it.
//
// This method queries the database to retrieve:
// - Table names from information_schema.tables
// - Column definitions, types, and nullability
// - Primary key constraints
// - Foreign key relationships
// - Row count estimates from PostgreSQL statistics
// - Column comments from PostgreSQL pg_description
//
// Returns an error if any database query fails. Some errors are non-fatal:
// - Row count estimates are optional; missing statistics don't cause failure
//
// Load should be called:
// - Once at application startup (with timeout from app config)
// - Again when schema changes (via /api/v1/schema/refresh endpoint)
// - After migrations that add/remove tables or columns
//
// The operation acquires a write lock on the cache, but is fast
// (typically < 100ms for typical schemas).
func (c *Cache) Load(ctx context.Context, db *sql.DB) error {
	tables, err := loadTables(ctx, db)
	if err != nil {
		return fmt.Errorf("load tables: %w", err)
	}

	c.mu.Lock()
	c.Tables = tables
	c.LastRefresh = time.Now()
	c.mu.Unlock()

	return nil
}

// GetTables returns a deep copy of the cached tables.
// This is a read operation that doesn't block other readers.
// A deep copy is returned to prevent callers from corrupting cached data
// by modifying the returned tables, columns, or foreign keys.
func (c *Cache) GetTables() []Table {
	c.mu.RLock()
	defer c.mu.RUnlock()

	result := make([]Table, len(c.Tables))
	for i, t := range c.Tables {
		result[i] = t.DeepCopy()
	}
	return result
}

// ToText serializes the schema to a human-readable text format suitable for LLM prompts.
//
// Output format:
//
//	TABLE: users (~150 rows)
//	  - id: integer, PK, NOT NULL
//	  - email: text, NOT NULL
//	  - created_at: timestamp, NOT NULL // Account creation time
//	  - age: integer, nullable
//	  - department_id: integer, NOT NULL -> departments.id
//
// The format includes:
// - Table name and row count estimate
// - Column name, type, and constraints (PK, NOT NULL)
// - Foreign key targets (table.column)
// - Column comments (if present)
//
// This output is sent to the LLM to provide context for SQL generation.
// Returns "(no tables found)" if the cache is empty.
func (c *Cache) ToText() string {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if len(c.Tables) == 0 {
		return "(no tables found)"
	}

	var sb strings.Builder
	for i, table := range c.Tables {
		if i > 0 {
			sb.WriteString("\n")
		}
		sb.WriteString(tableToText(table))
	}
	return sb.String()
}

// TableCount returns the number of cached tables.
// This is a fast read operation suitable for monitoring.
func (c *Cache) TableCount() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.Tables)
}

// GetLastRefresh returns the timestamp when the cache was last loaded.
// Useful for monitoring and health checks to detect stale caches.
func (c *Cache) GetLastRefresh() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.LastRefresh
}

func tableToText(t Table) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("TABLE: %s", t.Name))
	if t.RowEstimate > 0 {
		sb.WriteString(fmt.Sprintf(" (~%d rows)", t.RowEstimate))
	}
	sb.WriteString("\n")

	for _, col := range t.Columns {
		sb.WriteString(fmt.Sprintf("  - %s: %s", col.Name, col.Type))

		var attrs []string
		if col.IsPK {
			attrs = append(attrs, "PK")
		}
		if !col.Nullable {
			attrs = append(attrs, "NOT NULL")
		}
		if len(attrs) > 0 {
			sb.WriteString(", " + strings.Join(attrs, ", "))
		}

		// Show FK relationship inline
		for _, fk := range t.ForeignKeys {
			if fk.Column == col.Name {
				sb.WriteString(fmt.Sprintf(" -> %s.%s", fk.ForeignTable, fk.ForeignColumn))
				break
			}
		}

		if col.Comment != "" {
			sb.WriteString(fmt.Sprintf(" // %s", col.Comment))
		}
		sb.WriteString("\n")
	}

	return sb.String()
}

func loadTables(ctx context.Context, db *sql.DB) ([]Table, error) {
	tableNames, err := getTableNames(ctx, db)
	if err != nil {
		return nil, err
	}

	// Load enum types first (non-fatal if fails) - needed for column loading
	enumTypes, err := getEnumTypes(ctx, db)
	if err != nil {
		enumTypes = make(map[string][]string)
	}

	// Load columns with enum resolution
	columns, err := getColumnsWithEnums(ctx, db, enumTypes)
	if err != nil {
		return nil, err
	}

	primaryKeys, err := getPrimaryKeys(ctx, db)
	if err != nil {
		return nil, err
	}

	foreignKeys, err := getForeignKeys(ctx, db)
	if err != nil {
		return nil, err
	}

	rowEstimates, err := getRowEstimates(ctx, db)
	if err != nil {
		// Non-fatal: continue without estimates
		rowEstimates = make(map[string]int64)
	}

	// Load check constraints (non-fatal if fails)
	checkConstraints, err := getCheckConstraints(ctx, db)
	if err != nil {
		checkConstraints = make(map[string][]string)
	}

	tables := make([]Table, 0, len(tableNames))
	for _, name := range tableNames {
		table := Table{
			Name:             name,
			Columns:          columns[name],
			ForeignKeys:      foreignKeys[name],
			RowEstimate:      rowEstimates[name],
			CheckConstraints: checkConstraints[name],
		}

		// Mark primary key columns
		pkCols := primaryKeys[name]
		for i := range table.Columns {
			for _, pk := range pkCols {
				if table.Columns[i].Name == pk {
					table.Columns[i].IsPK = true
					break
				}
			}
		}

		tables = append(tables, table)
	}

	return tables, nil
}

func getTableNames(ctx context.Context, db *sql.DB) ([]string, error) {
	query := `
		SELECT table_name
		FROM information_schema.tables
		WHERE table_schema = 'public'
		  AND table_type = 'BASE TABLE'
		ORDER BY table_name`

	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

// columnWithUDT holds column info plus the user-defined type name for enum resolution
type columnWithUDT struct {
	Column
	UDTName string // User-defined type name (for enums)
}

func getColumns(ctx context.Context, db *sql.DB) (map[string][]Column, error) {
	return getColumnsWithEnums(ctx, db, nil)
}

func getColumnsWithEnums(ctx context.Context, db *sql.DB, enumTypes map[string][]string) (map[string][]Column, error) {
	query := `
		SELECT
			c.table_name,
			c.column_name,
			c.data_type,
			c.is_nullable = 'YES' AS nullable,
			COALESCE(pgd.description, '') AS comment,
			c.udt_name
		FROM information_schema.columns c
		LEFT JOIN pg_catalog.pg_statio_all_tables st
			ON st.schemaname = c.table_schema AND st.relname = c.table_name
		LEFT JOIN pg_catalog.pg_description pgd
			ON pgd.objoid = st.relid AND pgd.objsubid = c.ordinal_position
		WHERE c.table_schema = 'public'
		ORDER BY c.table_name, c.ordinal_position`

	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	columns := make(map[string][]Column)
	for rows.Next() {
		var tableName, udtName string
		var col Column
		if err := rows.Scan(&tableName, &col.Name, &col.Type, &col.Nullable, &col.Comment, &udtName); err != nil {
			return nil, err
		}
		// If this is a USER-DEFINED type, check if it's an enum
		if col.Type == "USER-DEFINED" && enumTypes != nil {
			if values, ok := enumTypes[udtName]; ok {
				col.EnumValues = values
				col.Type = udtName // Use the actual enum type name
			}
		}
		columns[tableName] = append(columns[tableName], col)
	}
	return columns, rows.Err()
}

func getPrimaryKeys(ctx context.Context, db *sql.DB) (map[string][]string, error) {
	query := `
		SELECT
			tc.table_name,
			kcu.column_name
		FROM information_schema.table_constraints tc
		JOIN information_schema.key_column_usage kcu
			ON tc.constraint_name = kcu.constraint_name
			AND tc.table_schema = kcu.table_schema
		WHERE tc.constraint_type = 'PRIMARY KEY'
		  AND tc.table_schema = 'public'
		ORDER BY tc.table_name, kcu.ordinal_position`

	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	pks := make(map[string][]string)
	for rows.Next() {
		var tableName, colName string
		if err := rows.Scan(&tableName, &colName); err != nil {
			return nil, err
		}
		pks[tableName] = append(pks[tableName], colName)
	}
	return pks, rows.Err()
}

func getForeignKeys(ctx context.Context, db *sql.DB) (map[string][]ForeignKey, error) {
	query := `
		SELECT
			tc.table_name,
			kcu.column_name,
			ccu.table_name AS foreign_table,
			ccu.column_name AS foreign_column
		FROM information_schema.table_constraints tc
		JOIN information_schema.key_column_usage kcu
			ON tc.constraint_name = kcu.constraint_name
			AND tc.table_schema = kcu.table_schema
		JOIN information_schema.constraint_column_usage ccu
			ON tc.constraint_name = ccu.constraint_name
			AND tc.table_schema = ccu.table_schema
		WHERE tc.constraint_type = 'FOREIGN KEY'
		  AND tc.table_schema = 'public'`

	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	fks := make(map[string][]ForeignKey)
	for rows.Next() {
		var tableName string
		var fk ForeignKey
		if err := rows.Scan(&tableName, &fk.Column, &fk.ForeignTable, &fk.ForeignColumn); err != nil {
			return nil, err
		}
		fks[tableName] = append(fks[tableName], fk)
	}
	return fks, rows.Err()
}

func getRowEstimates(ctx context.Context, db *sql.DB) (map[string]int64, error) {
	query := `
		SELECT relname, reltuples::bigint
		FROM pg_class
		WHERE relnamespace = 'public'::regnamespace
		  AND relkind = 'r'`

	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	estimates := make(map[string]int64)
	for rows.Next() {
		var name string
		var count int64
		if err := rows.Scan(&name, &count); err != nil {
			return nil, err
		}
		if count < 0 {
			count = 0
		}
		estimates[name] = count
	}
	return estimates, rows.Err()
}

// getEnumTypes returns a map of enum type name -> list of enum labels.
// This allows columns with enum types to display their allowed values.
func getEnumTypes(ctx context.Context, db *sql.DB) (map[string][]string, error) {
	query := `
		SELECT t.typname, e.enumlabel
		FROM pg_type t
		JOIN pg_enum e ON t.oid = e.enumtypid
		ORDER BY t.typname, e.enumsortorder`

	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	enums := make(map[string][]string)
	for rows.Next() {
		var typeName, label string
		if err := rows.Scan(&typeName, &label); err != nil {
			return nil, err
		}
		enums[typeName] = append(enums[typeName], label)
	}
	return enums, rows.Err()
}

// getCheckConstraints returns a map of table name -> list of check constraint expressions.
// These constraints help the LLM understand valid value ranges.
func getCheckConstraints(ctx context.Context, db *sql.DB) (map[string][]string, error) {
	query := `
		SELECT tc.table_name, cc.check_clause
		FROM information_schema.table_constraints tc
		JOIN information_schema.check_constraints cc
			ON tc.constraint_name = cc.constraint_name
			AND tc.constraint_schema = cc.constraint_schema
		WHERE tc.constraint_type = 'CHECK'
		  AND tc.table_schema = 'public'`

	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	constraints := make(map[string][]string)
	for rows.Next() {
		var tableName, checkClause string
		if err := rows.Scan(&tableName, &checkClause); err != nil {
			return nil, err
		}
		constraints[tableName] = append(constraints[tableName], checkClause)
	}
	return constraints, rows.Err()
}
