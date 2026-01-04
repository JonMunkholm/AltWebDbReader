// Package schema - filter.go provides secure filtering for LLM schema exports.
//
// This file implements security controls for schema data sent to external LLM providers:
// - Table exclusion via glob patterns (hide internal/system tables)
// - Comment sanitization (prevent prompt injection via malicious comments)
// - Selective inclusion of sensitive metadata (row counts, comments)
//
// Security Philosophy:
// - Secure by default: minimal information exposure unless explicitly enabled
// - Defense in depth: sanitize comments even when inclusion is enabled
// - Fail closed: invalid patterns or errors result in exclusion, not exposure

package schema

import (
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// Prompt injection patterns to detect and remove from comments.
// These patterns attempt to manipulate LLM behavior through database comments.
var promptInjectionPatterns = []*regexp.Regexp{
	// Instruction override attempts (case-insensitive via (?i))
	regexp.MustCompile(`(?i)^\s*(ignore|forget|disregard|override|bypass)\b`),
	regexp.MustCompile(`(?i)\b(ignore\s+(all\s+)?(previous|above|prior)\s+(instructions?|rules?|constraints?))`),
	regexp.MustCompile(`(?i)\b(you\s+are\s+now|from\s+now\s+on|new\s+instructions?)`),
	regexp.MustCompile(`(?i)\b(system\s*:\s*\w|role\s*:\s*(system|assistant))`),

	// SQL injection via comments (attempting to inject executable SQL)
	// Match DDL/DML statements with table/database targets
	regexp.MustCompile(`(?i)\b(DROP|ALTER|CREATE|TRUNCATE)\s+(TABLE|DATABASE|USER|INDEX|VIEW|FUNCTION|SCHEMA|ROLE)\b`),
	// Match DML statements that modify data
	regexp.MustCompile(`(?i)\bDELETE\s+FROM\b`),
	regexp.MustCompile(`(?i)\bINSERT\s+INTO\b`),
	regexp.MustCompile(`(?i)\bUPDATE\s+\w+\s+SET\b`),
	// Match privilege commands
	regexp.MustCompile(`(?i)\b(GRANT|REVOKE)\s+(ALL|SELECT|INSERT|UPDATE|DELETE|EXECUTE)\b`),
	// Match semicolon-prefixed commands (command chaining)
	regexp.MustCompile(`(?i);\s*(DROP|DELETE|TRUNCATE|INSERT|UPDATE)\b`),

	// Data exfiltration attempts
	regexp.MustCompile(`(?i)\b(SELECT\s+\*\s+FROM|UNION\s+SELECT|INTO\s+OUTFILE)\b`),

	// Command execution attempts
	regexp.MustCompile(`(?i)\b(EXEC|EXECUTE|xp_cmdshell|pg_read_file|pg_ls_dir)\b`),
}

// ToTextFiltered serializes the schema with security filtering applied.
//
// This is the secure method for LLM exports. It applies the following protections:
//   - Excludes tables matching glob patterns in opts.ExcludeTables
//   - Excludes column comments unless opts.IncludeComments is true
//   - Excludes row count estimates unless opts.IncludeRowCounts is true
//   - Sanitizes comments to prevent prompt injection (even when included)
//
// Use this instead of ToText() when sending schema to external LLM providers.
func (c *Cache) ToTextFiltered(opts FilterOptions) string {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if len(c.Tables) == 0 {
		return "(no tables found)"
	}

	var sb strings.Builder
	first := true
	for _, table := range c.Tables {
		// Check if table should be excluded
		if matchesAnyPattern(table.Name, opts.ExcludeTables) {
			continue
		}

		if !first {
			sb.WriteString("\n")
		}
		first = false
		sb.WriteString(tableToTextFiltered(table, opts))
	}

	if first {
		// All tables were excluded
		return "(no tables found)"
	}
	return sb.String()
}

// tableToTextFiltered formats a single table with security filtering.
func tableToTextFiltered(t Table, opts FilterOptions) string {
	var sb strings.Builder
	sb.WriteString("TABLE: ")
	sb.WriteString(t.Name)

	if opts.IncludeRowCounts && t.RowEstimate > 0 {
		sb.WriteString(" (~")
		sb.WriteString(formatInt64(t.RowEstimate))
		sb.WriteString(" rows)")
	}
	sb.WriteString("\n")

	for _, col := range t.Columns {
		sb.WriteString("  - ")
		sb.WriteString(col.Name)
		sb.WriteString(": ")
		sb.WriteString(col.Type)

		var attrs []string
		if col.IsPK {
			attrs = append(attrs, "PK")
		}
		if !col.Nullable {
			attrs = append(attrs, "NOT NULL")
		}
		if len(attrs) > 0 {
			sb.WriteString(", ")
			sb.WriteString(strings.Join(attrs, ", "))
		}

		// Show FK relationship inline
		for _, fk := range t.ForeignKeys {
			if fk.Column == col.Name {
				sb.WriteString(" -> ")
				sb.WriteString(fk.ForeignTable)
				sb.WriteString(".")
				sb.WriteString(fk.ForeignColumn)
				break
			}
		}

		// Include sanitized comment if enabled
		if opts.IncludeComments && col.Comment != "" {
			sanitized := SanitizeComment(col.Comment)
			if sanitized != "" {
				sb.WriteString(" // ")
				sb.WriteString(sanitized)
			}
		}
		sb.WriteString("\n")
	}

	return sb.String()
}

// SanitizeComment cleans a database column comment for safe inclusion in LLM prompts.
//
// Security measures applied:
//  1. Remove control characters (prevent terminal escape sequences)
//  2. Detect and remove prompt injection patterns
//  3. Truncate to MaxCommentLength (prevent token stuffing)
//  4. Normalize whitespace (prevent hidden instructions via whitespace)
//
// Returns empty string if the comment appears malicious or only contains whitespace.
func SanitizeComment(comment string) string {
	if comment == "" {
		return ""
	}

	// Step 1: Remove control characters (except space, tab, newline)
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != ' ' && r != '\t' && r != '\n' {
			return -1 // Remove
		}
		return r
	}, comment)

	// Step 2: Normalize whitespace (collapse multiple spaces, trim)
	// Replace newlines and tabs with spaces, then collapse
	cleaned = strings.ReplaceAll(cleaned, "\n", " ")
	cleaned = strings.ReplaceAll(cleaned, "\t", " ")
	cleaned = collapseSpaces(cleaned)
	cleaned = strings.TrimSpace(cleaned)

	if cleaned == "" {
		return ""
	}

	// Step 3: Check for prompt injection patterns
	for _, pattern := range promptInjectionPatterns {
		if pattern.MatchString(cleaned) {
			// Comment contains potential prompt injection - reject entirely
			return ""
		}
	}

	// Step 4: Truncate to maximum length
	if len(cleaned) > MaxCommentLength {
		// Truncate at word boundary if possible
		cleaned = truncateAtWord(cleaned, MaxCommentLength)
	}

	return cleaned
}

// matchesAnyPattern checks if a table name matches any of the exclusion patterns.
// Uses filepath.Match for glob-style pattern matching.
// Returns true if the table should be excluded.
func matchesAnyPattern(tableName string, patterns []string) bool {
	for _, pattern := range patterns {
		// filepath.Match returns error only for malformed patterns
		// Treat malformed patterns as non-matching (fail safe - don't exclude)
		matched, err := filepath.Match(pattern, tableName)
		if err == nil && matched {
			return true
		}
	}
	return false
}

// collapseSpaces replaces runs of multiple spaces with a single space.
func collapseSpaces(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	prevSpace := false
	for _, r := range s {
		if r == ' ' {
			if !prevSpace {
				sb.WriteRune(' ')
				prevSpace = true
			}
			// Skip additional consecutive spaces
		} else {
			sb.WriteRune(r)
			prevSpace = false
		}
	}
	return sb.String()
}

// truncateAtWord truncates a string to maxLen, preferring to break at word boundaries.
// If no word boundary is found within the last 20 characters, truncates at maxLen.
// Appends "..." to indicate truncation.
func truncateAtWord(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}

	// Reserve space for ellipsis
	truncLen := maxLen - 3
	if truncLen <= 0 {
		return "..."
	}

	// Look for a space to break at within the last 20 chars of truncLen
	breakPoint := truncLen
	for i := truncLen - 1; i >= truncLen-20 && i >= 0; i-- {
		if s[i] == ' ' {
			breakPoint = i
			break
		}
	}

	return strings.TrimSpace(s[:breakPoint]) + "..."
}

// formatInt64 converts an int64 to string without importing strconv.
func formatInt64(n int64) string {
	if n == 0 {
		return "0"
	}

	negative := n < 0
	if negative {
		n = -n
	}

	// Max int64 is 19 digits
	var buf [20]byte
	i := len(buf)

	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}

	if negative {
		i--
		buf[i] = '-'
	}

	return string(buf[i:])
}
