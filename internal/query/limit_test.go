package query

import (
	"testing"
)

// =============================================================================
// InjectLimit Tests
// =============================================================================

func TestInjectLimit_NoExistingLimit(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		limit    int
		expected string
	}{
		{
			name:     "simple select",
			query:    "SELECT * FROM users",
			limit:    100,
			expected: "SELECT * FROM users LIMIT 100",
		},
		{
			name:     "select with WHERE",
			query:    "SELECT id, name FROM users WHERE active = true",
			limit:    50,
			expected: "SELECT id, name FROM users WHERE active = true LIMIT 50",
		},
		{
			name:     "select with ORDER BY",
			query:    "SELECT * FROM users ORDER BY id",
			limit:    200,
			expected: "SELECT * FROM users ORDER BY id LIMIT 200",
		},
		{
			name:     "trailing semicolon",
			query:    "SELECT * FROM users;",
			limit:    100,
			expected: "SELECT * FROM users LIMIT 100;",
		},
		{
			name:     "trailing whitespace and semicolon",
			query:    "SELECT * FROM users  ;",
			limit:    100,
			expected: "SELECT * FROM users LIMIT 100;",
		},
		{
			name:     "multiline query",
			query:    "SELECT\n  id,\n  name\nFROM users",
			limit:    100,
			expected: "SELECT\n  id,\n  name\nFROM users LIMIT 100",
		},
		{
			name:     "CTE query",
			query:    "WITH active AS (SELECT * FROM users WHERE active) SELECT * FROM active",
			limit:    100,
			expected: "WITH active AS (SELECT * FROM users WHERE active) SELECT * FROM active LIMIT 100",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := InjectLimit(tt.query, tt.limit)
			if result != tt.expected {
				t.Errorf("\nInjectLimit(%q, %d)\n  got:  %q\n  want: %q",
					tt.query, tt.limit, result, tt.expected)
			}
		})
	}
}

func TestInjectLimit_ExistingLimitSmaller(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		limit    int
		expected string
	}{
		{
			name:     "existing limit is smaller",
			query:    "SELECT * FROM users LIMIT 50",
			limit:    100,
			expected: "SELECT * FROM users LIMIT 50",
		},
		{
			name:     "existing limit equals requested",
			query:    "SELECT * FROM users LIMIT 100",
			limit:    100,
			expected: "SELECT * FROM users LIMIT 100",
		},
		{
			name:     "existing limit of 1",
			query:    "SELECT * FROM users LIMIT 1",
			limit:    1000,
			expected: "SELECT * FROM users LIMIT 1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := InjectLimit(tt.query, tt.limit)
			if result != tt.expected {
				t.Errorf("\nInjectLimit(%q, %d)\n  got:  %q\n  want: %q",
					tt.query, tt.limit, result, tt.expected)
			}
		})
	}
}

func TestInjectLimit_ExistingLimitLarger(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		limit    int
		expected string
	}{
		{
			name:     "existing limit is larger",
			query:    "SELECT * FROM users LIMIT 500",
			limit:    100,
			expected: "SELECT * FROM users LIMIT 100",
		},
		{
			name:     "very large existing limit",
			query:    "SELECT * FROM users LIMIT 999999",
			limit:    1000,
			expected: "SELECT * FROM users LIMIT 1000",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := InjectLimit(tt.query, tt.limit)
			if result != tt.expected {
				t.Errorf("\nInjectLimit(%q, %d)\n  got:  %q\n  want: %q",
					tt.query, tt.limit, result, tt.expected)
			}
		})
	}
}

func TestInjectLimit_SubqueryLimit(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		limit    int
		expected string
	}{
		{
			name:     "subquery has LIMIT but outer does not",
			query:    "SELECT * FROM (SELECT * FROM users LIMIT 10) sub",
			limit:    100,
			expected: "SELECT * FROM (SELECT * FROM users LIMIT 10) sub LIMIT 100",
		},
		{
			name:     "subquery has LIMIT and outer has larger LIMIT",
			query:    "SELECT * FROM (SELECT * FROM users LIMIT 10) sub LIMIT 500",
			limit:    100,
			expected: "SELECT * FROM (SELECT * FROM users LIMIT 10) sub LIMIT 100",
		},
		{
			name:     "subquery has LIMIT and outer has smaller LIMIT",
			query:    "SELECT * FROM (SELECT * FROM users LIMIT 10) sub LIMIT 50",
			limit:    100,
			expected: "SELECT * FROM (SELECT * FROM users LIMIT 10) sub LIMIT 50",
		},
		{
			name:     "nested subqueries with LIMIT",
			query:    "SELECT * FROM (SELECT * FROM (SELECT * FROM t LIMIT 5) a LIMIT 10) b",
			limit:    100,
			expected: "SELECT * FROM (SELECT * FROM (SELECT * FROM t LIMIT 5) a LIMIT 10) b LIMIT 100",
		},
		{
			name:     "IN subquery with LIMIT",
			query:    "SELECT * FROM users WHERE id IN (SELECT id FROM admins LIMIT 10)",
			limit:    50,
			expected: "SELECT * FROM users WHERE id IN (SELECT id FROM admins LIMIT 10) LIMIT 50",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := InjectLimit(tt.query, tt.limit)
			if result != tt.expected {
				t.Errorf("\nInjectLimit(%q, %d)\n  got:  %q\n  want: %q",
					tt.query, tt.limit, result, tt.expected)
			}
		})
	}
}

func TestInjectLimit_WithOffset(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		limit    int
		expected string
	}{
		{
			name:     "LIMIT with OFFSET preserves offset",
			query:    "SELECT * FROM users LIMIT 500 OFFSET 100",
			limit:    200,
			expected: "SELECT * FROM users LIMIT 200 OFFSET 100",
		},
		{
			name:     "existing LIMIT smaller than requested with OFFSET",
			query:    "SELECT * FROM users LIMIT 50 OFFSET 200",
			limit:    100,
			expected: "SELECT * FROM users LIMIT 50 OFFSET 200",
		},
		{
			name:     "subquery with OFFSET",
			query:    "SELECT * FROM (SELECT * FROM t LIMIT 10 OFFSET 5) sub",
			limit:    100,
			expected: "SELECT * FROM (SELECT * FROM t LIMIT 10 OFFSET 5) sub LIMIT 100",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := InjectLimit(tt.query, tt.limit)
			if result != tt.expected {
				t.Errorf("\nInjectLimit(%q, %d)\n  got:  %q\n  want: %q",
					tt.query, tt.limit, result, tt.expected)
			}
		})
	}
}

func TestInjectLimit_CaseVariations(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		limit    int
		expected string
	}{
		{
			name:     "lowercase limit",
			query:    "SELECT * FROM users limit 500",
			limit:    100,
			expected: "SELECT * FROM users LIMIT 100",
		},
		{
			name:     "mixed case Limit",
			query:    "SELECT * FROM users Limit 500",
			limit:    100,
			expected: "SELECT * FROM users LIMIT 100",
		},
		{
			name:     "uppercase LIMIT",
			query:    "SELECT * FROM users LIMIT 500",
			limit:    100,
			expected: "SELECT * FROM users LIMIT 100",
		},
		{
			name:     "lowercase offset",
			query:    "SELECT * FROM users LIMIT 500 offset 10",
			limit:    100,
			expected: "SELECT * FROM users LIMIT 100 offset 10",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := InjectLimit(tt.query, tt.limit)
			if result != tt.expected {
				t.Errorf("\nInjectLimit(%q, %d)\n  got:  %q\n  want: %q",
					tt.query, tt.limit, result, tt.expected)
			}
		})
	}
}

func TestInjectLimit_EdgeCases(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		limit    int
		expected string
	}{
		{
			name:     "zero limit returns unchanged",
			query:    "SELECT * FROM users",
			limit:    0,
			expected: "SELECT * FROM users",
		},
		{
			name:     "negative limit returns unchanged",
			query:    "SELECT * FROM users",
			limit:    -10,
			expected: "SELECT * FROM users",
		},
		{
			name:     "column named 'unlimited' not matched",
			query:    "SELECT unlimited FROM plans",
			limit:    100,
			expected: "SELECT unlimited FROM plans LIMIT 100",
		},
		{
			name:     "table named 'rate_limit' not matched",
			query:    "SELECT * FROM rate_limit",
			limit:    100,
			expected: "SELECT * FROM rate_limit LIMIT 100",
		},
		{
			name:     "LIMIT in string literal - not matched",
			query:    "SELECT 'LIMIT 500' AS text",
			limit:    100,
			expected: "SELECT 'LIMIT 500' AS text LIMIT 100",
		},
		{
			name:     "empty query",
			query:    "",
			limit:    100,
			expected: " LIMIT 100",
		},
		{
			name:     "whitespace only query",
			query:    "   ",
			limit:    100,
			expected: " LIMIT 100",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := InjectLimit(tt.query, tt.limit)
			if result != tt.expected {
				t.Errorf("\nInjectLimit(%q, %d)\n  got:  %q\n  want: %q",
					tt.query, tt.limit, result, tt.expected)
			}
		})
	}
}

func TestInjectLimit_ComplexQueries(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		limit    int
		expected string
	}{
		{
			name:     "JOIN query without LIMIT",
			query:    "SELECT u.*, o.id FROM users u JOIN orders o ON u.id = o.user_id",
			limit:    100,
			expected: "SELECT u.*, o.id FROM users u JOIN orders o ON u.id = o.user_id LIMIT 100",
		},
		{
			name:     "GROUP BY with ORDER BY",
			query:    "SELECT user_id, COUNT(*) FROM orders GROUP BY user_id ORDER BY COUNT(*) DESC",
			limit:    50,
			expected: "SELECT user_id, COUNT(*) FROM orders GROUP BY user_id ORDER BY COUNT(*) DESC LIMIT 50",
		},
		{
			name:     "UNION query adds limit to outer",
			query:    "SELECT id FROM users UNION SELECT id FROM admins",
			limit:    100,
			expected: "SELECT id FROM users UNION SELECT id FROM admins LIMIT 100",
		},
		{
			name:     "UNION with subquery LIMITs",
			query:    "(SELECT id FROM users LIMIT 10) UNION (SELECT id FROM admins LIMIT 10)",
			limit:    100,
			expected: "(SELECT id FROM users LIMIT 10) UNION (SELECT id FROM admins LIMIT 10) LIMIT 100",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := InjectLimit(tt.query, tt.limit)
			if result != tt.expected {
				t.Errorf("\nInjectLimit(%q, %d)\n  got:  %q\n  want: %q",
					tt.query, tt.limit, result, tt.expected)
			}
		})
	}
}

// =============================================================================
// Security Tests - Strings, Comments, Identifiers
// =============================================================================

func TestInjectLimit_StringsAndComments(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		limit    int
		expected string
	}{
		// String literal tests
		{
			name:     "LIMIT in single-quoted string",
			query:    "SELECT * FROM t WHERE name = 'LIMIT 5'",
			limit:    100,
			expected: "SELECT * FROM t WHERE name = 'LIMIT 5' LIMIT 100",
		},
		{
			name:     "LIMIT in string with escaped quotes",
			query:    "SELECT * FROM t WHERE x = 'it''s LIMIT 10'",
			limit:    100,
			expected: "SELECT * FROM t WHERE x = 'it''s LIMIT 10' LIMIT 100",
		},
		{
			name:     "string before real LIMIT",
			query:    "SELECT 'hello' FROM t LIMIT 50",
			limit:    100,
			expected: "SELECT 'hello' FROM t LIMIT 50",
		},
		{
			name:     "string with LIMIT then real LIMIT",
			query:    "SELECT 'LIMIT 999' FROM t LIMIT 50",
			limit:    100,
			expected: "SELECT 'LIMIT 999' FROM t LIMIT 50",
		},
		{
			name:     "multiple strings with LIMIT keywords",
			query:    "SELECT 'LIMIT 1', 'LIMIT 2' FROM t",
			limit:    100,
			expected: "SELECT 'LIMIT 1', 'LIMIT 2' FROM t LIMIT 100",
		},

		// Double-quoted identifier tests
		{
			name:     "LIMIT in double-quoted identifier",
			query:    `SELECT * FROM "LIMIT"`,
			limit:    100,
			expected: `SELECT * FROM "LIMIT" LIMIT 100`,
		},
		{
			name:     "column named LIMIT",
			query:    `SELECT "LIMIT 10" FROM t`,
			limit:    100,
			expected: `SELECT "LIMIT 10" FROM t LIMIT 100`,
		},
		{
			name:     "identifier with escaped double quotes",
			query:    `SELECT * FROM "table""LIMIT"`,
			limit:    100,
			expected: `SELECT * FROM "table""LIMIT" LIMIT 100`,
		},

		// Single-line comment tests
		{
			name:     "LIMIT in line comment",
			query:    "SELECT * FROM t -- LIMIT 5\nLIMIT 10",
			limit:    100,
			expected: "SELECT * FROM t -- LIMIT 5\nLIMIT 10",
		},
		{
			name:     "LIMIT only in line comment",
			query:    "SELECT * FROM t -- LIMIT 5",
			limit:    100,
			expected: "SELECT * FROM t -- LIMIT 5 LIMIT 100",
		},
		{
			name:     "line comment after real LIMIT",
			query:    "SELECT * FROM t LIMIT 50 -- max rows",
			limit:    100,
			expected: "SELECT * FROM t LIMIT 50 -- max rows",
		},
		{
			name:     "multiple line comments with LIMIT",
			query:    "SELECT * FROM t -- LIMIT 1\nWHERE x = 1 -- LIMIT 2",
			limit:    100,
			expected: "SELECT * FROM t -- LIMIT 1\nWHERE x = 1 -- LIMIT 2 LIMIT 100",
		},

		// Block comment tests
		{
			name:     "LIMIT in block comment",
			query:    "SELECT /* LIMIT 5 */ * FROM t",
			limit:    100,
			expected: "SELECT /* LIMIT 5 */ * FROM t LIMIT 100",
		},
		{
			name:     "LIMIT in multiline block comment",
			query:    "SELECT * FROM t /* this has\nLIMIT 500\ninside */",
			limit:    100,
			expected: "SELECT * FROM t /* this has\nLIMIT 500\ninside */ LIMIT 100",
		},
		{
			name:     "block comment before real LIMIT",
			query:    "SELECT /* comment */ * FROM t LIMIT 50",
			limit:    100,
			expected: "SELECT /* comment */ * FROM t LIMIT 50",
		},
		{
			name:     "LIMIT in block comment then real LIMIT",
			query:    "SELECT /* LIMIT 999 */ * FROM t LIMIT 50",
			limit:    100,
			expected: "SELECT /* LIMIT 999 */ * FROM t LIMIT 50",
		},

		// Combined scenarios
		{
			name:     "string and comment both with LIMIT",
			query:    "SELECT 'LIMIT 1' FROM t -- LIMIT 2",
			limit:    100,
			expected: "SELECT 'LIMIT 1' FROM t -- LIMIT 2 LIMIT 100",
		},
		{
			name:     "complex query with multiple contexts",
			query:    `SELECT "LIMIT", 'LIMIT 1' /* LIMIT 2 */ FROM t -- LIMIT 3`,
			limit:    100,
			expected: `SELECT "LIMIT", 'LIMIT 1' /* LIMIT 2 */ FROM t -- LIMIT 3 LIMIT 100`,
		},
		{
			name:     "subquery with string containing LIMIT",
			query:    "SELECT * FROM (SELECT 'LIMIT 10' FROM t) sub",
			limit:    100,
			expected: "SELECT * FROM (SELECT 'LIMIT 10' FROM t) sub LIMIT 100",
		},
		{
			name:     "real LIMIT with OFFSET after string with LIMIT",
			query:    "SELECT 'LIMIT 999' FROM t LIMIT 50 OFFSET 10",
			limit:    100,
			expected: "SELECT 'LIMIT 999' FROM t LIMIT 50 OFFSET 10",
		},

		// Edge cases
		{
			name:     "unclosed string at end - defensive behavior",
			query:    "SELECT * FROM t WHERE x = 'unclosed",
			limit:    100,
			expected: "SELECT * FROM t WHERE x = 'unclosed LIMIT 100",
		},
		{
			name:     "unclosed block comment - defensive behavior",
			query:    "SELECT * FROM t /* unclosed",
			limit:    100,
			expected: "SELECT * FROM t /* unclosed LIMIT 100",
		},
		{
			name:     "dash not starting comment",
			query:    "SELECT * FROM t WHERE x = 5-3",
			limit:    100,
			expected: "SELECT * FROM t WHERE x = 5-3 LIMIT 100",
		},
		{
			name:     "slash not starting comment",
			query:    "SELECT 10/5 FROM t",
			limit:    100,
			expected: "SELECT 10/5 FROM t LIMIT 100",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := InjectLimit(tt.query, tt.limit)
			if result != tt.expected {
				t.Errorf("\nInjectLimit(%q, %d)\n  got:  %q\n  want: %q",
					tt.query, tt.limit, result, tt.expected)
			}
		})
	}
}

func TestFindOuterLimit_StringsAndComments(t *testing.T) {
	tests := []struct {
		name        string
		query       string
		expectFound bool
		expectValue string
	}{
		{
			name:        "LIMIT in string - not found",
			query:       "SELECT 'LIMIT 5' FROM t",
			expectFound: false,
		},
		{
			name:        "LIMIT in identifier - not found",
			query:       `SELECT * FROM "LIMIT 5"`,
			expectFound: false,
		},
		{
			name:        "LIMIT in line comment - not found",
			query:       "SELECT * FROM t -- LIMIT 5",
			expectFound: false,
		},
		{
			name:        "LIMIT in block comment - not found",
			query:       "SELECT /* LIMIT 5 */ FROM t",
			expectFound: false,
		},
		{
			name:        "real LIMIT after string",
			query:       "SELECT 'x' FROM t LIMIT 42",
			expectFound: true,
			expectValue: "42",
		},
		{
			name:        "real LIMIT after line comment",
			query:       "SELECT * FROM t -- comment\nLIMIT 42",
			expectFound: true,
			expectValue: "42",
		},
		{
			name:        "real LIMIT after block comment",
			query:       "SELECT /* comment */ * FROM t LIMIT 42",
			expectFound: true,
			expectValue: "42",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			match := findOuterLimit(tt.query)
			if tt.expectFound {
				if match == nil {
					t.Errorf("expected to find LIMIT, got nil")
					return
				}
				if match.value != tt.expectValue {
					t.Errorf("expected value %q, got %q", tt.expectValue, match.value)
				}
			} else {
				if match != nil {
					t.Errorf("expected no match, got value %q at position %d", match.value, match.start)
				}
			}
		})
	}
}

// =============================================================================
// PostgreSQL Dollar-Quoted Strings Tests
// =============================================================================

func TestInjectLimit_DollarQuotedStrings(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		limit    int
		expected string
	}{
		{
			name:     "dollar quote empty tag",
			query:    "SELECT $$ LIMIT 5 $$",
			limit:    100,
			expected: "SELECT $$ LIMIT 5 $$ LIMIT 100",
		},
		{
			name:     "dollar quote with tag",
			query:    "SELECT $tag$LIMIT 5$tag$",
			limit:    100,
			expected: "SELECT $tag$LIMIT 5$tag$ LIMIT 100",
		},
		{
			name:     "dollar quote alphanumeric tag",
			query:    "SELECT $abc123$LIMIT 5$abc123$",
			limit:    100,
			expected: "SELECT $abc123$LIMIT 5$abc123$ LIMIT 100",
		},
		{
			name:     "dollar quote with underscore tag",
			query:    "SELECT $my_tag$LIMIT 5$my_tag$",
			limit:    100,
			expected: "SELECT $my_tag$LIMIT 5$my_tag$ LIMIT 100",
		},
		{
			name:     "nested dollar quote and limit",
			query:    "SELECT $$ test $$ FROM t LIMIT 50",
			limit:    100,
			expected: "SELECT $$ test $$ FROM t LIMIT 50",
		},
		{
			name:     "dollar quote then larger limit",
			query:    "SELECT $$content$$ FROM t LIMIT 500",
			limit:    100,
			expected: "SELECT $$content$$ FROM t LIMIT 100",
		},
		{
			name:     "unclosed dollar quote - defensive behavior",
			query:    "SELECT $$ LIMIT 5",
			limit:    100,
			expected: "SELECT $$ LIMIT 5 LIMIT 100",
		},
		{
			name:     "dollar sign not starting quote",
			query:    "SELECT $1 FROM t",
			limit:    100,
			expected: "SELECT $1 FROM t LIMIT 100",
		},
		{
			name:     "dollar sign in expression",
			query:    "SELECT price * $rate FROM t",
			limit:    100,
			expected: "SELECT price * $rate FROM t LIMIT 100",
		},
		{
			name:     "multiple dollar quoted strings",
			query:    "SELECT $$a$$, $tag$b$tag$ FROM t",
			limit:    100,
			expected: "SELECT $$a$$, $tag$b$tag$ FROM t LIMIT 100",
		},
		{
			name:     "dollar quote in subquery",
			query:    "SELECT * FROM (SELECT $$LIMIT 10$$ FROM t) sub",
			limit:    100,
			expected: "SELECT * FROM (SELECT $$LIMIT 10$$ FROM t) sub LIMIT 100",
		},
		{
			name:     "mismatched dollar tags",
			query:    "SELECT $foo$content$bar$ FROM t",
			limit:    100,
			expected: "SELECT $foo$content$bar$ FROM t LIMIT 100",
		},
		{
			name:     "dollar quote with OFFSET inside",
			query:    "SELECT $$LIMIT 5 OFFSET 10$$ FROM t",
			limit:    100,
			expected: "SELECT $$LIMIT 5 OFFSET 10$$ FROM t LIMIT 100",
		},
		{
			name:     "case sensitive tag matching",
			query:    "SELECT $Tag$LIMIT 5$Tag$ FROM t",
			limit:    100,
			expected: "SELECT $Tag$LIMIT 5$Tag$ FROM t LIMIT 100",
		},
		{
			name:     "dollar quote and regular string",
			query:    "SELECT $$LIMIT 1$$, 'LIMIT 2' FROM t",
			limit:    100,
			expected: "SELECT $$LIMIT 1$$, 'LIMIT 2' FROM t LIMIT 100",
		},
		{
			name:     "dollar quote and comment",
			query:    "SELECT $$LIMIT 1$$ FROM t -- LIMIT 2",
			limit:    100,
			expected: "SELECT $$LIMIT 1$$ FROM t -- LIMIT 2 LIMIT 100",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := InjectLimit(tt.query, tt.limit)
			if result != tt.expected {
				t.Errorf("\nInjectLimit(%q, %d)\n  got:  %q\n  want: %q",
					tt.query, tt.limit, result, tt.expected)
			}
		})
	}
}

func TestFindOuterLimit_DollarQuotedStrings(t *testing.T) {
	tests := []struct {
		name        string
		query       string
		expectFound bool
		expectValue string
	}{
		{
			name:        "LIMIT in dollar quote - not found",
			query:       "SELECT $$ LIMIT 5 $$ FROM t",
			expectFound: false,
		},
		{
			name:        "LIMIT in tagged dollar quote - not found",
			query:       "SELECT $tag$LIMIT 5$tag$ FROM t",
			expectFound: false,
		},
		{
			name:        "real LIMIT after dollar quote",
			query:       "SELECT $$content$$ FROM t LIMIT 42",
			expectFound: true,
			expectValue: "42",
		},
		{
			name:        "dollar sign parameter - not a quote",
			query:       "SELECT * FROM t WHERE id = $1 LIMIT 42",
			expectFound: true,
			expectValue: "42",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			match := findOuterLimit(tt.query)
			if tt.expectFound {
				if match == nil {
					t.Errorf("expected to find LIMIT, got nil")
					return
				}
				if match.value != tt.expectValue {
					t.Errorf("expected value %q, got %q", tt.expectValue, match.value)
				}
			} else {
				if match != nil {
					t.Errorf("expected no match, got value %q at position %d", match.value, match.start)
				}
			}
		})
	}
}

// =============================================================================
// findOuterLimit Tests
// =============================================================================

func TestFindOuterLimit_Basic(t *testing.T) {
	tests := []struct {
		name          string
		query         string
		expectFound   bool
		expectedValue string
	}{
		{
			name:        "no LIMIT",
			query:       "SELECT * FROM users",
			expectFound: false,
		},
		{
			name:          "simple LIMIT",
			query:         "SELECT * FROM users LIMIT 100",
			expectFound:   true,
			expectedValue: "100",
		},
		{
			name:          "LIMIT with OFFSET",
			query:         "SELECT * FROM users LIMIT 50 OFFSET 10",
			expectFound:   true,
			expectedValue: "50",
		},
		{
			name:        "LIMIT only in subquery",
			query:       "SELECT * FROM (SELECT * FROM t LIMIT 10) sub",
			expectFound: false,
		},
		{
			name:          "LIMIT in subquery and outer",
			query:         "SELECT * FROM (SELECT * FROM t LIMIT 10) sub LIMIT 100",
			expectFound:   true,
			expectedValue: "100",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			match := findOuterLimit(tt.query)
			if tt.expectFound {
				if match == nil {
					t.Errorf("expected to find LIMIT, got nil")
					return
				}
				if match.value != tt.expectedValue {
					t.Errorf("expected value %q, got %q", tt.expectedValue, match.value)
				}
			} else {
				if match != nil {
					t.Errorf("expected no match, got value %q", match.value)
				}
			}
		})
	}
}

// =============================================================================
// Benchmark Tests
// =============================================================================

func BenchmarkInjectLimit_NoExisting(b *testing.B) {
	query := "SELECT id, name, email FROM users WHERE active = true ORDER BY created_at DESC"
	for i := 0; i < b.N; i++ {
		InjectLimit(query, 100)
	}
}

func BenchmarkInjectLimit_WithExisting(b *testing.B) {
	query := "SELECT id, name, email FROM users WHERE active = true ORDER BY created_at DESC LIMIT 500"
	for i := 0; i < b.N; i++ {
		InjectLimit(query, 100)
	}
}

func BenchmarkInjectLimit_Subquery(b *testing.B) {
	query := "SELECT * FROM (SELECT * FROM users WHERE status = 'active' LIMIT 1000) sub WHERE id > 100"
	for i := 0; i < b.N; i++ {
		InjectLimit(query, 100)
	}
}
