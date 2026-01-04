package query

import (
	"regexp"
	"strconv"
	"strings"
)

// limitPattern matches LIMIT clause with optional OFFSET.
// Captures: full match, limit value, optional offset clause (including OFFSET keyword).
// Case-insensitive. Uses word boundaries to avoid matching "UNLIMITED".
var limitPattern = regexp.MustCompile(`(?i)\bLIMIT\s+(\d+)(\s+OFFSET\s+\d+)?`)

// InjectLimit adds or adjusts LIMIT clause in a SQL query.
//
// Behavior:
//   - If query has no LIMIT at the outer level, adds "LIMIT n" before any trailing semicolon.
//   - If query has LIMIT m at the outer level, uses min(m, n) to enforce the smaller limit.
//   - LIMIT clauses inside subqueries (within parentheses) are not modified.
//   - OFFSET is preserved when present.
//
// This function uses simple string analysis, not full SQL parsing.
// It is designed for defense-in-depth; the database remains the authoritative limiter.
//
// Examples:
//
//	InjectLimit("SELECT * FROM users", 100)
//	  -> "SELECT * FROM users LIMIT 100"
//
//	InjectLimit("SELECT * FROM users LIMIT 500", 100)
//	  -> "SELECT * FROM users LIMIT 100"
//
//	InjectLimit("SELECT * FROM users LIMIT 50", 100)
//	  -> "SELECT * FROM users LIMIT 50"
//
//	InjectLimit("SELECT * FROM (SELECT * FROM t LIMIT 10) sub", 100)
//	  -> "SELECT * FROM (SELECT * FROM t LIMIT 10) sub LIMIT 100"
func InjectLimit(query string, limit int) string {
	if limit <= 0 {
		return query
	}

	// Find the position of outer LIMIT (not inside parentheses)
	outerLimitMatch := findOuterLimit(query)

	if outerLimitMatch == nil {
		// No outer LIMIT found - add one
		return addLimit(query, limit)
	}

	// Outer LIMIT exists - compare and possibly adjust
	existingLimit, err := strconv.Atoi(outerLimitMatch.value)
	if err != nil {
		// Malformed LIMIT value - add outer LIMIT anyway for safety
		return addLimit(query, limit)
	}

	// Use the smaller of the two limits
	effectiveLimit := min(existingLimit, limit)

	// Replace the LIMIT value in the query
	return replaceLimit(query, outerLimitMatch, effectiveLimit)
}

// limitMatch holds information about a matched LIMIT clause.
type limitMatch struct {
	start  int    // Start position of "LIMIT N" in query
	end    int    // End position (after LIMIT N, before any OFFSET)
	value  string // The limit value as string
	offset string // Optional " OFFSET M" suffix (includes leading space)
}

// findOuterLimit finds a LIMIT clause at the outer level (not inside parentheses,
// strings, identifiers, or comments).
// Returns nil if no outer LIMIT is found.
func findOuterLimit(query string) *limitMatch {
	// Track lexical context to avoid matching LIMIT inside strings/comments
	depth := 0               // Parenthesis depth
	inString := false        // Inside single-quoted string literal
	inIdent := false         // Inside double-quoted identifier
	inLineComment := false   // Inside -- comment
	inBlockComment := false  // Inside /* */ comment
	inDollarQuote := false   // Inside PostgreSQL $tag$...$tag$ string
	dollarTag := ""          // The tag between $ delimiters

	lower := strings.ToLower(query)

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

		// Only look for LIMIT at depth 0 (outside parentheses)
		if depth > 0 {
			continue
		}

		// Check if we're at a LIMIT keyword
		if i+5 <= len(lower) && lower[i:i+5] == "limit" {
			// Ensure it's a word boundary (not "unlimited")
			if i > 0 && isAlphaNum(query[i-1]) {
				continue
			}
			if i+5 < len(query) && isAlphaNum(query[i+5]) {
				continue
			}

			// Found potential LIMIT - extract using regex from this position
			sub := query[i:]
			match := limitPattern.FindStringSubmatchIndex(sub)
			if match != nil && match[0] == 0 {
				// match[0:1] = full match start/end
				// match[2:3] = limit value start/end
				// match[4:5] = offset clause start/end (or -1 if not present)
				result := &limitMatch{
					start: i,
					end:   i + match[1],
					value: sub[match[2]:match[3]],
				}

				// Check for OFFSET
				if match[4] != -1 {
					result.offset = sub[match[4]:match[5]]
					// Adjust end to not include OFFSET (we preserve it separately)
					result.end = i + match[4]
				}

				return result
			}
		}
	}

	return nil
}

// addLimit appends a LIMIT clause to the query.
// Handles trailing semicolons and whitespace.
func addLimit(query string, limit int) string {
	query = strings.TrimRight(query, " \t\n\r")

	// Handle trailing semicolon
	hasSemicolon := strings.HasSuffix(query, ";")
	if hasSemicolon {
		query = strings.TrimSuffix(query, ";")
		query = strings.TrimRight(query, " \t\n\r")
	}

	query = query + " LIMIT " + strconv.Itoa(limit)

	if hasSemicolon {
		query = query + ";"
	}

	return query
}

// replaceLimit modifies an existing LIMIT clause with a new value.
func replaceLimit(query string, match *limitMatch, newLimit int) string {
	before := query[:match.start]
	after := query[match.end:]

	return before + "LIMIT " + strconv.Itoa(newLimit) + after
}

// isAlphaNum returns true if b is a letter, digit, or underscore.
func isAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') ||
		(b >= 'A' && b <= 'Z') ||
		(b >= '0' && b <= '9') ||
		b == '_'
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
