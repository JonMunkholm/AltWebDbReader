// Package cursor provides cursor-based pagination for SQL query results.
//
// Cursor-based pagination is more performant than OFFSET/LIMIT for large datasets
// because it uses indexed lookups (WHERE clauses) instead of scanning and skipping rows.
//
// A cursor encodes the values of the ORDER BY columns from the last row of a result set.
// When the cursor is provided on the next request, those values are used to generate
// a WHERE clause that fetches rows after that position.
//
// Example flow:
//
//	Page 1: SELECT * FROM users ORDER BY id LIMIT 10
//	        -> Returns rows 1-10, cursor encodes id=10
//	Page 2: Request with cursor
//	        -> Executes: SELECT * FROM users WHERE id > 10 ORDER BY id LIMIT 10
package cursor

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
)

// Pagination modes
const (
	ModeKeyset = "keyset" // Keyset pagination (efficient, uses ORDER BY values)
	ModeOffset = "offset" // Offset pagination (fallback for complex queries)
)

// Cursor encodes pagination state for a query result.
// Supports two modes:
//   - Keyset mode: Stores ORDER BY column values for efficient WHERE-based pagination.
//   - Offset mode: Stores the row offset for universal OFFSET/LIMIT pagination.
//
// Keyset mode is preferred for performance on large datasets. Offset mode is
// used as a fallback when ORDER BY cannot be parsed (CTEs, subqueries, etc.).
type Cursor struct {
	// Mode indicates the pagination type: "keyset" or "offset".
	// Empty string defaults to "keyset" for backward compatibility.
	Mode string `json:"m,omitempty"`

	// Keyset mode fields:

	// Values holds the last row's values for each ORDER BY column.
	// Values are stored as JSON-compatible types.
	Values []any `json:"v,omitempty"`

	// Columns holds the ORDER BY column names in order.
	Columns []string `json:"c,omitempty"`

	// Ascending indicates the sort direction for each column.
	// true = ASC, false = DESC
	Ascending []bool `json:"a,omitempty"`

	// Offset mode fields:

	// Offset is the row offset for the next page (offset mode only).
	Offset int `json:"o,omitempty"`
}

// Errors returned by cursor operations.
var (
	ErrInvalidCursor     = fmt.Errorf("invalid cursor format")
	ErrCursorMismatch    = fmt.Errorf("cursor does not match query ORDER BY")
	ErrNoOrderBy         = fmt.Errorf("cursor pagination requires ORDER BY clause")
	ErrInvalidColumnName = fmt.Errorf("invalid column name in cursor")
	ErrAllNullValues     = fmt.Errorf("cursor contains only NULL values, cannot paginate")
)

// Encode serializes a cursor to a URL-safe base64 string.
// Returns an empty string if the cursor is nil or invalid.
//
// For keyset mode: requires non-empty Values.
// For offset mode: requires Offset >= 0.
func Encode(c *Cursor) string {
	if c == nil {
		return ""
	}

	// Validate based on mode
	mode := c.Mode
	if mode == "" {
		mode = ModeKeyset // default
	}

	switch mode {
	case ModeKeyset:
		if len(c.Values) == 0 {
			return ""
		}
	case ModeOffset:
		if c.Offset < 0 {
			return ""
		}
	default:
		return "" // unknown mode
	}

	data, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return base64.URLEncoding.EncodeToString(data)
}

// Decode parses a base64-encoded cursor string.
// Returns an error if the cursor is malformed or invalid.
//
// Uses json.Decoder with UseNumber() to preserve precision for large integers.
// Without this, JSON unmarshals integers into float64 for any types,
// which loses precision for int64 values > 2^53 (~9 quadrillion).
// This would cause cursor pagination to skip or duplicate rows.
func Decode(s string) (*Cursor, error) {
	if s == "" {
		return nil, nil
	}

	// Limit cursor length to prevent DoS via oversized input
	const maxCursorLength = 4096
	if len(s) > maxCursorLength {
		return nil, ErrInvalidCursor
	}

	data, err := base64.URLEncoding.DecodeString(s)
	if err != nil {
		return nil, ErrInvalidCursor
	}

	// Use Decoder with UseNumber to preserve numeric precision.
	// Numbers are decoded as json.Number (a string), not float64.
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.UseNumber()

	var c Cursor
	if err := decoder.Decode(&c); err != nil {
		return nil, ErrInvalidCursor
	}

	// Determine mode (empty defaults to keyset for backward compatibility)
	mode := c.Mode
	if mode == "" {
		mode = ModeKeyset
	}

	// Validate based on mode
	switch mode {
	case ModeKeyset:
		// Validate keyset cursor structure
		if len(c.Values) == 0 || len(c.Columns) == 0 {
			return nil, ErrInvalidCursor
		}
		if len(c.Values) != len(c.Columns) || len(c.Ascending) != len(c.Columns) {
			return nil, ErrInvalidCursor
		}
		// Validate column names (prevent SQL injection)
		for _, col := range c.Columns {
			if !isValidColumnName(col) {
				return nil, ErrInvalidColumnName
			}
		}
	case ModeOffset:
		// Validate offset cursor structure
		if c.Offset < 0 {
			return nil, ErrInvalidCursor
		}
	default:
		return nil, ErrInvalidCursor // unknown mode
	}

	return &c, nil
}

// validColumnNameRegex matches valid SQL identifiers.
// Allows: letters, digits, underscores, and dot-qualified names (table.col, schema.table.col).
// This is a security measure to prevent SQL injection via cursor tampering.
var validColumnNameRegex = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*(\.[a-zA-Z_][a-zA-Z0-9_]*)*$`)

// isValidColumnName checks if a column name is a valid SQL identifier.
func isValidColumnName(name string) bool {
	if name == "" || len(name) > 128 {
		return false
	}
	return validColumnNameRegex.MatchString(name)
}

// normalizeValue converts json.Number values to appropriate Go types.
// After JSON decoding with UseNumber(), numeric values are stored as json.Number
// (a string type). SQL drivers may bind these as TEXT instead of the appropriate
// numeric type, causing type mismatches or preventing index usage.
//
// This function converts:
//   - json.Number to int64 if it represents an integer
//   - json.Number to float64 if it represents a floating-point number
//   - json.Number to string as a fallback (should be rare)
//   - All other types pass through unchanged
func normalizeValue(v any) any {
	jn, ok := v.(json.Number)
	if !ok {
		return v
	}
	// Try integer first (most common for cursor values like IDs)
	if i, err := jn.Int64(); err == nil {
		return i
	}
	// Then float
	if f, err := jn.Float64(); err == nil {
		return f
	}
	// Fallback to string (shouldn't happen for valid numbers)
	return jn.String()
}

// filterNonNull removes columns with NULL values from cursor data.
// NULL values break SQL comparisons (col > NULL is UNKNOWN, not TRUE/FALSE),
// so we exclude them from the WHERE clause.
//
// Returns filtered columns, values, and ascending flags.
// Also returns a list of column names that had NULL values (for logging).
func filterNonNull(columns []string, values []any, ascending []bool) ([]string, []any, []bool, []string) {
	var filteredCols []string
	var filteredVals []any
	var filteredAsc []bool
	var nullCols []string

	for i := range columns {
		if values[i] == nil {
			nullCols = append(nullCols, columns[i])
			continue
		}
		filteredCols = append(filteredCols, columns[i])
		filteredVals = append(filteredVals, values[i])
		filteredAsc = append(filteredAsc, ascending[i])
	}

	return filteredCols, filteredVals, filteredAsc, nullCols
}

// BuildWhereClause generates a WHERE clause for cursor-based pagination.
// The clause selects rows that come after the cursor position in sort order.
//
// For single-column ORDER BY (id ASC), generates: WHERE id > $1
// For multi-column ORDER BY (a ASC, b DESC), generates:
//
//	WHERE (a > $1) OR (a = $1 AND b < $2)
//
// NULL values in the cursor are filtered out because SQL comparisons with NULL
// evaluate to UNKNOWN (not TRUE or FALSE), which would skip rows incorrectly.
// A warning is logged when NULL values are encountered.
//
// Returns the WHERE clause (without the "WHERE" keyword) and parameter values.
// Returns empty string and nil slice if cursor is nil or all values are NULL.
func BuildWhereClause(c *Cursor) (string, []any, error) {
	if c == nil || len(c.Values) == 0 {
		return "", nil, ErrAllNullValues
	}

	// Filter out NULL values - they break SQL comparisons
	columns, values, ascending, nullCols := filterNonNull(c.Columns, c.Values, c.Ascending)

	if len(nullCols) > 0 {
		slog.Warn("cursor contains NULL values which cannot be used for comparison",
			"null_columns", nullCols,
			"remaining_columns", columns)
	}

	if len(columns) == 0 {
		// All values were NULL - cannot paginate
		return "", nil, ErrAllNullValues
	}

	// Single column case - simple and common
	if len(columns) == 1 {
		op := ">"
		if !ascending[0] {
			op = "<"
		}
		clause := fmt.Sprintf("%s %s $1", columns[0], op)
		return clause, []any{normalizeValue(values[0])}, nil
	}

	// Multi-column case: build OR-based expansion
	// For (a ASC, b DESC) with values [10, 'foo']:
	// (a > 10) OR (a = 10 AND b < 'foo')
	var parts []string
	var args []any
	paramIdx := 1

	for i := range columns {
		var conditions []string

		// Equality conditions for all preceding columns
		for j := 0; j < i; j++ {
			conditions = append(conditions, fmt.Sprintf("%s = $%d", columns[j], paramIdx))
			args = append(args, normalizeValue(values[j]))
			paramIdx++
		}

		// Comparison for current column
		op := ">"
		if !ascending[i] {
			op = "<"
		}
		conditions = append(conditions, fmt.Sprintf("%s %s $%d", columns[i], op, paramIdx))
		args = append(args, normalizeValue(values[i]))
		paramIdx++

		parts = append(parts, "("+strings.Join(conditions, " AND ")+")")
	}

	return strings.Join(parts, " OR "), args, nil
}

// columnPartRegex matches individual column specifications in ORDER BY.
// Captures: column_name [ASC|DESC]
var columnPartRegex = regexp.MustCompile(`(?i)^\s*([a-zA-Z_][a-zA-Z0-9_.]*)\s*(ASC|DESC)?\s*$`)

// OrderByInfo contains parsed ORDER BY clause information.
type OrderByInfo struct {
	Columns   []string
	Ascending []bool
}

// ParseOrderBy extracts ORDER BY columns and their sort directions from a SQL query.
// Returns nil if:
//   - No ORDER BY clause is found
//   - The query is too complex to safely parse (see below)
//   - ORDER BY uses expressions we can't handle
//
// Query complexity rules:
//   - Simple queries: Fully supported
//   - CTEs (WITH ... SELECT): Supported - the final SELECT's ORDER BY is parsed
//   - Subqueries in non-CTE queries: Not supported - ORDER BY parsing is unreliable
//   - CTEs with nested subqueries: Not supported - too complex to safely parse
//
// Examples of supported queries:
//   - SELECT * FROM users ORDER BY id
//   - SELECT * FROM users ORDER BY created_at DESC, id ASC
//   - WITH active AS (SELECT * FROM users WHERE active) SELECT * FROM active ORDER BY id
//
// Examples of unsupported queries (returns nil):
//   - SELECT * FROM (SELECT * FROM t ORDER BY x) sub ORDER BY y
//   - WITH cte AS (...) SELECT * FROM (SELECT ...) sub ORDER BY id
//
// Handles common patterns:
//   - ORDER BY id
//   - ORDER BY id ASC
//   - ORDER BY created_at DESC, id ASC
//   - ORDER BY users.id
func ParseOrderBy(query string) *OrderByInfo {
	// Reject complex queries where ORDER BY parsing is unreliable
	if isComplexQuery(query) {
		return nil
	}

	// Find ORDER BY at depth 0, outside string literals
	pos := findOuterKeyword(query, "order by")
	if pos < 0 {
		return nil
	}

	// Extract the clause after ORDER BY until LIMIT, OFFSET, or end
	afterOrderBy := query[pos+8:] // len("order by") = 8
	columnList := extractOrderByClause(afterOrderBy)
	if columnList == "" {
		return nil
	}

	parts := splitOrderByColumns(columnList)
	if len(parts) == 0 {
		return nil
	}

	info := &OrderByInfo{
		Columns:   make([]string, 0, len(parts)),
		Ascending: make([]bool, 0, len(parts)),
	}

	for _, part := range parts {
		colMatch := columnPartRegex.FindStringSubmatch(part)
		if len(colMatch) < 2 {
			// Invalid column specification - skip this ORDER BY
			return nil
		}

		column := colMatch[1]
		ascending := true // Default is ASC
		if len(colMatch) >= 3 && strings.EqualFold(colMatch[2], "DESC") {
			ascending = false
		}

		info.Columns = append(info.Columns, column)
		info.Ascending = append(info.Ascending, ascending)
	}

	return info
}

// isComplexQuery returns true if the query has complexity that makes
// ORDER BY parsing unreliable. This includes:
//   - Non-CTE queries with subqueries (multiple SELECT statements)
//   - CTEs with subqueries in the final SELECT
//
// Simple CTEs like "WITH cte AS (...) SELECT * FROM cte ORDER BY id" are NOT
// considered complex because their ORDER BY is at depth 0 and safe to parse.
// The CTE definition's SELECT is inside parentheses (depth > 0) and doesn't
// interfere with finding the outer ORDER BY.
func isComplexQuery(query string) bool {
	trimmed := strings.TrimSpace(strings.ToLower(query))

	// Check if this is a CTE (starts with WITH)
	isCTE := strings.HasPrefix(trimmed, "with ") ||
		strings.HasPrefix(trimmed, "with\t") ||
		strings.HasPrefix(trimmed, "with\n")

	if isCTE {
		// For CTEs, find the final SELECT (first SELECT at depth 0) and check
		// if there are any additional SELECTs after it. Additional SELECTs
		// indicate subqueries in the final SELECT or UNION constructs.
		finalSelectPos := findOuterKeyword(query, "select")
		if finalSelectPos < 0 {
			return true // No SELECT at depth 0 - malformed, treat as complex
		}

		// Check for SELECTs after the final SELECT keyword
		restOfQuery := query[finalSelectPos+len("select"):]
		extraSelects := countKeyword(restOfQuery, "select")
		return extraSelects > 0
	}

	// Non-CTE: multiple SELECTs indicate subqueries
	selectCount := countKeyword(query, "select")
	return selectCount > 1
}

// countKeyword counts occurrences of a keyword outside of string literals,
// respecting word boundaries. This counts keywords at any parenthesis depth,
// which is needed for detecting subqueries.
//
// This avoids false positives from:
//   - Substrings in identifiers: "user_selection" does not contain SELECT
//   - String literals: WHERE status = 'select' does not count as SELECT
//
// The keyword parameter should be lowercase.
func countKeyword(query string, keyword string) int {
	lowerQuery := strings.ToLower(query)
	keywordLen := len(keyword)
	count := 0

	// Track lexical context - must handle all SQL string/comment types
	inSingleQuote := false
	inDoubleQuote := false
	inLineComment := false
	inBlockComment := false
	inDollarQuote := false
	dollarTag := ""

	for i := 0; i < len(query); i++ {
		ch := query[i]

		// Handle line comment state
		if inLineComment {
			if ch == '\n' {
				inLineComment = false
			}
			continue
		}

		// Handle block comment state
		if inBlockComment {
			if ch == '*' && i+1 < len(query) && query[i+1] == '/' {
				inBlockComment = false
				i++ // Skip the closing /
			}
			continue
		}

		// Handle single-quoted string state
		if inSingleQuote {
			if ch == '\'' {
				if i+1 < len(query) && query[i+1] == '\'' {
					i++ // Skip escaped quote
				} else {
					inSingleQuote = false
				}
			}
			continue
		}

		// Handle double-quoted identifier state
		if inDoubleQuote {
			if ch == '"' {
				if i+1 < len(query) && query[i+1] == '"' {
					i++ // Skip escaped quote
				} else {
					inDoubleQuote = false
				}
			}
			continue
		}

		// Handle dollar-quoted string state
		if inDollarQuote {
			if ch == '$' && matchesDollarTag(query, i, dollarTag) {
				inDollarQuote = false
				i += len(dollarTag) + 1 // Skip past $tag$
			}
			continue
		}

		// State transitions from normal parsing mode
		switch ch {
		case '\'':
			inSingleQuote = true
			continue
		case '"':
			inDoubleQuote = true
			continue
		case '-':
			if i+1 < len(query) && query[i+1] == '-' {
				inLineComment = true
				i++ // Skip second -
				continue
			}
		case '/':
			if i+1 < len(query) && query[i+1] == '*' {
				inBlockComment = true
				i++ // Skip *
				continue
			}
		case '$':
			tag, end := extractDollarTag(query, i)
			if end > i {
				inDollarQuote = true
				dollarTag = tag
				i = end // After loop increment, we'll be past the opening $tag$
				continue
			}
		}

		// Match keyword with word boundary checks
		if i+keywordLen <= len(lowerQuery) && lowerQuery[i:i+keywordLen] == keyword {
			// Verify word boundary before
			if i > 0 && isWordChar(lowerQuery[i-1]) {
				continue
			}
			// Verify word boundary after
			if i+keywordLen < len(lowerQuery) && isWordChar(lowerQuery[i+keywordLen]) {
				continue
			}
			count++
		}
	}

	return count
}

// findFirstKeywordAtDepth0 finds the position of the first occurrence of a keyword
// at parenthesis depth 0, outside of string literals.
//
// Used for CTE analysis to find the final SELECT statement (which is at depth 0,
// while SELECTs in CTE definitions are inside parentheses at depth > 0).
//
// The keyword parameter should be lowercase.
// Returns -1 if not found.
func findFirstKeywordAtDepth0(query string, keyword string) int {
	lowerQuery := strings.ToLower(query)
	keywordLen := len(keyword)
	depth := 0

	inString := ' ' // Quote character if in string, space otherwise

	for i := 0; i < len(lowerQuery); i++ {
		ch := lowerQuery[i]

		// Handle string literals
		if inString != ' ' {
			if ch == byte(inString) {
				// Check for escaped quote (doubled quote in SQL)
				if i+1 < len(lowerQuery) && lowerQuery[i+1] == byte(inString) {
					i++ // Skip the escaped quote
					continue
				}
				inString = ' ' // End of string
			}
			continue
		}

		// Check for start of string literal
		if ch == '\'' || ch == '"' {
			inString = rune(ch)
			continue
		}

		// Track parenthesis depth
		if ch == '(' {
			depth++
			continue
		}
		if ch == ')' {
			if depth > 0 {
				depth--
			}
			continue
		}

		// Only match at depth 0
		if depth == 0 && i+keywordLen <= len(lowerQuery) && lowerQuery[i:i+keywordLen] == keyword {
			// Verify word boundary before
			if i > 0 && isWordChar(lowerQuery[i-1]) {
				continue
			}
			// Verify word boundary after
			if i+keywordLen < len(lowerQuery) && isWordChar(lowerQuery[i+keywordLen]) {
				continue
			}
			return i
		}
	}

	return -1
}

// countKeywordAtDepth0 counts occurrences of a keyword at parenthesis depth 0,
// outside of string literals. This is stricter than countKeyword which counts
// at any depth.
//
// Used for CTE analysis where we only care about the outer SELECT statements,
// not the SELECT statements inside CTE definitions (which are in parentheses).
//
// The keyword parameter should be lowercase.
func countKeywordAtDepth0(query string, keyword string) int {
	lowerQuery := strings.ToLower(query)
	keywordLen := len(keyword)
	count := 0
	depth := 0

	inString := ' ' // Quote character if in string, space otherwise

	for i := 0; i < len(lowerQuery); i++ {
		ch := lowerQuery[i]

		// Handle string literals
		if inString != ' ' {
			if ch == byte(inString) {
				// Check for escaped quote (doubled quote in SQL)
				if i+1 < len(lowerQuery) && lowerQuery[i+1] == byte(inString) {
					i++ // Skip the escaped quote
					continue
				}
				inString = ' ' // End of string
			}
			continue
		}

		// Check for start of string literal
		if ch == '\'' || ch == '"' {
			inString = rune(ch)
			continue
		}

		// Track parenthesis depth
		if ch == '(' {
			depth++
			continue
		}
		if ch == ')' {
			if depth > 0 {
				depth--
			}
			continue
		}

		// Only count at depth 0
		if depth == 0 && i+keywordLen <= len(lowerQuery) && lowerQuery[i:i+keywordLen] == keyword {
			// Verify word boundary before
			if i > 0 && isWordChar(lowerQuery[i-1]) {
				continue
			}
			// Verify word boundary after
			if i+keywordLen < len(lowerQuery) && isWordChar(lowerQuery[i+keywordLen]) {
				continue
			}
			count++
		}
	}

	return count
}

// findOuterKeyword finds a keyword at parenthesis depth 0, outside of string literals.
// The keyword parameter should be lowercase.
// Returns the position of the keyword, or -1 if not found.
//
// This properly handles:
//   - Nested parentheses (subqueries, function calls)
//   - Single-quoted string literals (SQL standard)
//   - Double-quoted identifiers (some SQL dialects)
//   - Escaped quotes within strings
//   - SQL line comments (-- to end of line)
//   - SQL block comments (/* ... */)
//   - PostgreSQL dollar-quoted strings ($tag$...$tag$)
func findOuterKeyword(query string, keyword string) int {
	lowerQuery := strings.ToLower(query)
	keywordLen := len(keyword)

	// Track lexical context to avoid matching keywords inside strings/comments
	depth := 0              // Parenthesis depth
	inString := false       // Inside single-quoted string literal
	inIdent := false        // Inside double-quoted identifier
	inLineComment := false  // Inside -- comment
	inBlockComment := false // Inside /* */ comment
	inDollarQuote := false  // Inside PostgreSQL $tag$...$tag$ string
	dollarTag := ""         // The tag between $ delimiters

	for i := 0; i < len(query); i++ {
		c := query[i]

		// Handle line comment state
		if inLineComment {
			if c == '\n' {
				inLineComment = false
			}
			continue
		}

		// Handle block comment state
		if inBlockComment {
			if c == '*' && i+1 < len(query) && query[i+1] == '/' {
				inBlockComment = false
				i++ // Skip the closing /
			}
			continue
		}

		// Handle single-quoted string state
		if inString {
			if c == '\'' {
				// Check for escaped quote '' (SQL standard escape)
				if i+1 < len(query) && query[i+1] == '\'' {
					i++ // Skip escaped quote
				} else {
					inString = false
				}
			}
			continue
		}

		// Handle double-quoted identifier state
		if inIdent {
			if c == '"' {
				// Check for escaped quote "" (SQL standard escape)
				if i+1 < len(query) && query[i+1] == '"' {
					i++ // Skip escaped quote
				} else {
					inIdent = false
				}
			}
			continue
		}

		// Handle PostgreSQL dollar-quoted string state
		if inDollarQuote {
			if c == '$' && matchesDollarTag(query, i, dollarTag) {
				inDollarQuote = false
				i += len(dollarTag) + 1 // Skip past $tag$
			}
			continue
		}

		// Check for dollar quote start (PostgreSQL $tag$...$tag$ strings)
		if c == '$' {
			tag, end := extractDollarTag(query, i)
			if end > i {
				inDollarQuote = true
				dollarTag = tag
				i = end // After loop increment, we'll be past the opening $tag$
				continue
			}
		}

		// State transitions from normal parsing mode
		switch c {
		case '\'':
			inString = true
			continue
		case '"':
			inIdent = true
			continue
		case '-':
			if i+1 < len(query) && query[i+1] == '-' {
				inLineComment = true
				i++ // Skip second -
				continue
			}
		case '/':
			if i+1 < len(query) && query[i+1] == '*' {
				inBlockComment = true
				i++ // Skip *
				continue
			}
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		}

		// Only match keyword at depth 0
		if depth == 0 && i+keywordLen <= len(lowerQuery) {
			if lowerQuery[i:i+keywordLen] == keyword {
				// Verify word boundary before
				if i > 0 && isWordChar(lowerQuery[i-1]) {
					continue
				}
				// Verify word boundary after
				if i+keywordLen < len(lowerQuery) && isWordChar(lowerQuery[i+keywordLen]) {
					continue
				}
				return i
			}
		}
	}

	return -1
}

// extractDollarTag extracts a PostgreSQL dollar quote delimiter starting at pos.
// Returns the tag (between the $s) and the position of the closing $.
// If no valid dollar quote delimiter is found, returns ("", pos).
//
// Dollar quote format: $tag$ where tag is empty or [a-zA-Z0-9_]+
// Examples: $$ (empty tag), $foo$, $a1_b2$
func extractDollarTag(query string, pos int) (tag string, endPos int) {
	if pos >= len(query) || query[pos] != '$' {
		return "", pos
	}

	end := pos + 1
	for end < len(query) {
		c := query[end]
		if c == '$' {
			// Found closing $ - valid dollar quote delimiter
			return query[pos+1 : end], end
		}
		if !isDollarTagChar(c) {
			// Invalid tag character - not a dollar quote
			return "", pos
		}
		end++
	}
	return "", pos // No closing $ found
}

// isDollarTagChar returns true if c is valid in a dollar quote tag.
// Tags can contain letters, digits, and underscores.
func isDollarTagChar(c byte) bool {
	return (c >= 'a' && c <= 'z') ||
		(c >= 'A' && c <= 'Z') ||
		(c >= '0' && c <= '9') ||
		c == '_'
}

// matchesDollarTag checks if query[pos:] starts with $tag$ (the closing delimiter).
func matchesDollarTag(query string, pos int, tag string) bool {
	expected := "$" + tag + "$"
	return strings.HasPrefix(query[pos:], expected)
}

// isWordChar returns true if the byte is a word character (letter, digit, underscore)
func isWordChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

// extractOrderByClause extracts the column list from after "ORDER BY"
// until LIMIT, OFFSET, semicolon, or end of string.
func extractOrderByClause(afterOrderBy string) string {
	lower := strings.ToLower(afterOrderBy)

	// Find the end of the ORDER BY clause
	// We need to find LIMIT or OFFSET at depth 0, outside strings
	endPos := len(afterOrderBy)

	depth := 0
	inString := ' '

	for i := 0; i < len(lower); i++ {
		ch := lower[i]

		// Handle string literals
		if inString != ' ' {
			if ch == byte(inString) {
				if i+1 < len(lower) && lower[i+1] == byte(inString) {
					i++
					continue
				}
				inString = ' '
			}
			continue
		}

		if ch == '\'' || ch == '"' {
			inString = rune(ch)
			continue
		}

		if ch == '(' {
			depth++
			continue
		}
		if ch == ')' {
			depth--
			continue
		}

		if ch == ';' && depth == 0 {
			endPos = i
			break
		}

		// Check for LIMIT or OFFSET at depth 0
		if depth == 0 {
			// Check for LIMIT
			if i+5 <= len(lower) && lower[i:i+5] == "limit" {
				if (i == 0 || !isWordChar(lower[i-1])) && (i+5 >= len(lower) || !isWordChar(lower[i+5])) {
					endPos = i
					break
				}
			}
			// Check for OFFSET
			if i+6 <= len(lower) && lower[i:i+6] == "offset" {
				if (i == 0 || !isWordChar(lower[i-1])) && (i+6 >= len(lower) || !isWordChar(lower[i+6])) {
					endPos = i
					break
				}
			}
		}
	}

	result := strings.TrimSpace(afterOrderBy[:endPos])
	return result
}

// splitOrderByColumns splits a comma-separated column list, respecting parentheses.
// This handles cases like: "col1, LOWER(col2), col3"
func splitOrderByColumns(s string) []string {
	var result []string
	var current strings.Builder
	depth := 0

	for _, ch := range s {
		switch ch {
		case '(':
			depth++
			current.WriteRune(ch)
		case ')':
			depth--
			current.WriteRune(ch)
		case ',':
			if depth == 0 {
				if str := strings.TrimSpace(current.String()); str != "" {
					result = append(result, str)
				}
				current.Reset()
			} else {
				current.WriteRune(ch)
			}
		default:
			current.WriteRune(ch)
		}
	}

	if str := strings.TrimSpace(current.String()); str != "" {
		result = append(result, str)
	}

	return result
}

// normalizeColumnName strips table/schema qualifiers from a column name.
// This handles the mismatch between ORDER BY columns (which may be qualified
// like "t.id" or "schema.table.col") and result column labels (which are
// typically just the base column name like "id").
//
// Examples:
//   - "t.id" -> "id"
//   - "schema.table.col" -> "col"
//   - "id" -> "id"
func normalizeColumnName(col string) string {
	if lastDot := strings.LastIndex(col, "."); lastDot >= 0 {
		return col[lastDot+1:]
	}
	return col
}

// CreateFromRow builds a cursor from the last row of a result set.
// Uses the ORDER BY info to extract the relevant column values.
//
// Parameters:
//   - lastRow: map of column name -> value for the last row
//   - orderBy: parsed ORDER BY information
//
// Returns nil if orderBy is nil or lastRow doesn't contain required columns.
//
// Note: This function handles qualified column names (e.g., "t.id") by
// falling back to the unqualified name ("id") when looking up values in lastRow.
// The cursor still stores the original qualified column name for WHERE clause
// generation, ensuring compatibility with the original query.
func CreateFromRow(lastRow map[string]any, orderBy *OrderByInfo) *Cursor {
	if orderBy == nil || len(orderBy.Columns) == 0 {
		return nil
	}

	values := make([]any, len(orderBy.Columns))
	for i, col := range orderBy.Columns {
		val, ok := lastRow[col]
		if !ok {
			// Try normalized column name (strip table/schema qualifiers)
			// ORDER BY might use "t.id" but result columns are keyed by "id"
			normalizedCol := normalizeColumnName(col)
			val, ok = lastRow[normalizedCol]
			if !ok {
				// Column not found - can't create cursor
				return nil
			}
		}
		values[i] = val
	}

	return &Cursor{
		Mode:      ModeKeyset,
		Values:    values,
		Columns:   orderBy.Columns,
		Ascending: orderBy.Ascending,
	}
}

// CreateOffsetCursor creates an offset-mode cursor for the next page.
// The offset should be the cumulative number of rows fetched so far.
func CreateOffsetCursor(offset int) *Cursor {
	return &Cursor{
		Mode:   ModeOffset,
		Offset: offset,
	}
}

// IsOffsetMode returns true if the cursor uses offset-based pagination.
func (c *Cursor) IsOffsetMode() bool {
	return c != nil && c.Mode == ModeOffset
}

// IsKeysetMode returns true if the cursor uses keyset-based pagination.
// Empty mode defaults to keyset for backward compatibility.
func (c *Cursor) IsKeysetMode() bool {
	if c == nil {
		return false
	}
	return c.Mode == "" || c.Mode == ModeKeyset
}

// InjectWhereClause modifies a SQL query to include cursor-based pagination.
// It inserts a WHERE clause (or appends to existing WHERE) before ORDER BY.
//
// The function re-parameterizes the WHERE clause to use appropriate
// placeholder numbers based on existing placeholders in the query.
//
// Returns the modified query and the values to append to query parameters.
// Returns the original query unchanged if cursor is nil.
func InjectWhereClause(query string, c *Cursor) (string, []any, error) {
	if c == nil || len(c.Values) == 0 {
		return query, nil, nil
	}

	whereClause, values, err := BuildWhereClause(c)
	if err != nil || whereClause == "" {
		return query, nil, err
	}

	// Find the highest existing placeholder number
	maxPlaceholder := findMaxPlaceholder(query)

	// Re-number placeholders in WHERE clause
	whereClause = renumberPlaceholders(whereClause, maxPlaceholder)

	// Find ORDER BY position to insert WHERE clause before it
	orderByIdx := findOrderByIndex(query)
	if orderByIdx == -1 {
		// No ORDER BY - append to end (unusual but handle gracefully)
		if hasWhereClause(query) {
			return query + " AND (" + whereClause + ")", values, nil
		}
		return query + " WHERE " + whereClause, values, nil
	}

	// Insert WHERE clause before ORDER BY
	beforeOrderBy := strings.TrimRight(query[:orderByIdx], " \t\n")
	afterOrderBy := query[orderByIdx:]

	if hasWhereClause(beforeOrderBy) {
		return beforeOrderBy + " AND (" + whereClause + ") " + afterOrderBy, values, nil
	}
	return beforeOrderBy + " WHERE " + whereClause + " " + afterOrderBy, values, nil
}

// WrapForOffsetPagination wraps a query for offset-based pagination.
// The wrapped query uses a subquery to apply LIMIT and OFFSET.
//
// Format: SELECT * FROM (original_query) AS _paged LIMIT limit OFFSET offset
//
// This is used as a fallback for complex queries where ORDER BY parsing
// is not possible (CTEs with subqueries, UNION constructs, etc.).
//
// Note: Any existing LIMIT/OFFSET in the original query will be preserved
// in the subquery. The outer LIMIT/OFFSET controls pagination.
func WrapForOffsetPagination(query string, limit, offset int) string {
	// Strip trailing semicolons and whitespace
	query = strings.TrimRight(query, " \t\n\r;")

	// Wrap the query
	wrapped := fmt.Sprintf("SELECT * FROM (%s) AS _paged", query)

	// Add LIMIT
	if limit > 0 {
		wrapped = fmt.Sprintf("%s LIMIT %d", wrapped, limit)
	}

	// Add OFFSET
	if offset > 0 {
		wrapped = fmt.Sprintf("%s OFFSET %d", wrapped, offset)
	}

	return wrapped
}

// findMaxPlaceholder returns the highest $N placeholder number in the query,
// only counting placeholders outside of strings, comments, and dollar-quoted strings.
//
// This correctly handles:
//   - Single-quoted strings: '$1 price' is NOT a placeholder
//   - Double-quoted identifiers: "$1" is NOT a placeholder
//   - Line comments: -- $1 is NOT a placeholder
//   - Block comments: /* $1 */ is NOT a placeholder
//   - Dollar-quoted strings: $$contains $1$$ is NOT a placeholder
func findMaxPlaceholder(query string) int {
	max := 0

	// Track lexical context using the same state machine as findOuterKeyword
	inString := false       // Inside single-quoted string literal
	inIdent := false        // Inside double-quoted identifier
	inLineComment := false  // Inside -- comment
	inBlockComment := false // Inside /* */ comment
	inDollarQuote := false  // Inside PostgreSQL $tag$...$tag$ string
	dollarTag := ""         // The tag between $ delimiters

	for i := 0; i < len(query); i++ {
		c := query[i]

		// Handle line comment state
		if inLineComment {
			if c == '\n' {
				inLineComment = false
			}
			continue
		}

		// Handle block comment state
		if inBlockComment {
			if c == '*' && i+1 < len(query) && query[i+1] == '/' {
				inBlockComment = false
				i++ // Skip the closing /
			}
			continue
		}

		// Handle single-quoted string state
		if inString {
			if c == '\'' {
				if i+1 < len(query) && query[i+1] == '\'' {
					i++ // Skip escaped quote
				} else {
					inString = false
				}
			}
			continue
		}

		// Handle double-quoted identifier state
		if inIdent {
			if c == '"' {
				if i+1 < len(query) && query[i+1] == '"' {
					i++ // Skip escaped quote
				} else {
					inIdent = false
				}
			}
			continue
		}

		// Handle PostgreSQL dollar-quoted string state
		if inDollarQuote {
			if c == '$' && matchesDollarTag(query, i, dollarTag) {
				inDollarQuote = false
				i += len(dollarTag) + 1 // Skip past $tag$
			}
			continue
		}

		// Check for dollar quote start or placeholder
		if c == '$' {
			// First check if it's a dollar quote delimiter
			tag, end := extractDollarTag(query, i)
			if end > i {
				inDollarQuote = true
				dollarTag = tag
				i = end // After loop increment, we'll be past the opening $tag$
				continue
			}

			// Not a dollar quote - check if it's a placeholder $N
			n, digitEnd := extractPlaceholderNumber(query, i)
			if n > 0 && n > max {
				max = n
			}
			if digitEnd > i {
				i = digitEnd - 1 // -1 because loop will increment
			}
			continue
		}

		// State transitions from normal parsing mode
		switch c {
		case '\'':
			inString = true
		case '"':
			inIdent = true
		case '-':
			if i+1 < len(query) && query[i+1] == '-' {
				inLineComment = true
				i++ // Skip second -
			}
		case '/':
			if i+1 < len(query) && query[i+1] == '*' {
				inBlockComment = true
				i++ // Skip *
			}
		}
	}

	return max
}

// extractPlaceholderNumber extracts the number from a $N placeholder at position pos.
// Returns the number and the position after the last digit.
// Returns (0, pos) if there's no valid placeholder at pos.
func extractPlaceholderNumber(s string, pos int) (int, int) {
	if pos >= len(s) || s[pos] != '$' {
		return 0, pos
	}

	// Read digits after $
	start := pos + 1
	end := start
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}

	if end == start {
		return 0, pos // No digits found
	}

	var n int
	fmt.Sscanf(s[start:end], "%d", &n)
	return n, end
}

// renumberPlaceholders adjusts $N placeholders by adding an offset,
// only modifying placeholders outside of strings, comments, and dollar-quoted strings.
//
// This correctly preserves:
//   - Single-quoted strings: '$1 price' stays as '$1 price'
//   - Double-quoted identifiers: "$1" stays as "$1"
//   - Line comments: -- $1 stays as -- $1
//   - Block comments: /* $1 */ stays as /* $1 */
//   - Dollar-quoted strings: $$contains $1$$ stays as $$contains $1$$
func renumberPlaceholders(clause string, offset int) string {
	var result strings.Builder
	result.Grow(len(clause) + 16) // Pre-allocate with some extra space

	// Track lexical context using the same state machine as findOuterKeyword
	inString := false       // Inside single-quoted string literal
	inIdent := false        // Inside double-quoted identifier
	inLineComment := false  // Inside -- comment
	inBlockComment := false // Inside /* */ comment
	inDollarQuote := false  // Inside PostgreSQL $tag$...$tag$ string
	dollarTag := ""         // The tag between $ delimiters

	for i := 0; i < len(clause); i++ {
		c := clause[i]

		// Handle line comment state
		if inLineComment {
			result.WriteByte(c)
			if c == '\n' {
				inLineComment = false
			}
			continue
		}

		// Handle block comment state
		if inBlockComment {
			result.WriteByte(c)
			if c == '*' && i+1 < len(clause) && clause[i+1] == '/' {
				inBlockComment = false
				i++
				result.WriteByte('/') // Write closing /
			}
			continue
		}

		// Handle single-quoted string state
		if inString {
			result.WriteByte(c)
			if c == '\'' {
				if i+1 < len(clause) && clause[i+1] == '\'' {
					i++
					result.WriteByte('\'') // Write escaped quote
				} else {
					inString = false
				}
			}
			continue
		}

		// Handle double-quoted identifier state
		if inIdent {
			result.WriteByte(c)
			if c == '"' {
				if i+1 < len(clause) && clause[i+1] == '"' {
					i++
					result.WriteByte('"') // Write escaped quote
				} else {
					inIdent = false
				}
			}
			continue
		}

		// Handle PostgreSQL dollar-quoted string state
		if inDollarQuote {
			result.WriteByte(c)
			if c == '$' && matchesDollarTag(clause, i, dollarTag) {
				// Write the rest of the closing tag
				for j := 1; j <= len(dollarTag)+1; j++ {
					result.WriteByte(clause[i+j])
				}
				inDollarQuote = false
				i += len(dollarTag) + 1 // Skip past $tag$
			}
			continue
		}

		// Check for dollar quote start or placeholder
		if c == '$' {
			// First check if it's a dollar quote delimiter
			tag, end := extractDollarTag(clause, i)
			if end > i {
				// Write the opening $tag$
				result.WriteString(clause[i : end+1])
				inDollarQuote = true
				dollarTag = tag
				i = end // After loop increment, we'll be past the opening $tag$
				continue
			}

			// Not a dollar quote - check if it's a placeholder $N
			n, digitEnd := extractPlaceholderNumber(clause, i)
			if n > 0 {
				// Renumber and write the placeholder
				result.WriteString(fmt.Sprintf("$%d", n+offset))
				i = digitEnd - 1 // -1 because loop will increment
				continue
			}

			// Just a $ character, not a placeholder
			result.WriteByte(c)
			continue
		}

		// State transitions from normal parsing mode
		switch c {
		case '\'':
			inString = true
			result.WriteByte(c)
		case '"':
			inIdent = true
			result.WriteByte(c)
		case '-':
			result.WriteByte(c)
			if i+1 < len(clause) && clause[i+1] == '-' {
				inLineComment = true
				i++
				result.WriteByte('-') // Write second -
			}
		case '/':
			result.WriteByte(c)
			if i+1 < len(clause) && clause[i+1] == '*' {
				inBlockComment = true
				i++
				result.WriteByte('*') // Write *
			}
		default:
			result.WriteByte(c)
		}
	}

	return result.String()
}

// findOrderByIndex returns the position of ORDER BY in the query at depth 0.
// Uses the state-machine approach to skip string literals and nested parentheses.
// Returns -1 if not found.
func findOrderByIndex(query string) int {
	return findOuterKeyword(query, "order by")
}

// hasWhereClause checks if the query contains a WHERE clause at depth 0.
// Uses the state-machine approach to skip string literals and nested parentheses.
func hasWhereClause(query string) bool {
	return findOuterKeyword(query, "where") >= 0
}
