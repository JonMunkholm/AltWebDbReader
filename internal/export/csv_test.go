package export

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestFormatValue_Nil(t *testing.T) {
	got := FormatValue(nil)
	if got != "" {
		t.Errorf("FormatValue(nil) = %q, want empty string", got)
	}
}

func TestFormatValue_ByteSlice(t *testing.T) {
	tests := []struct {
		name  string
		input []byte
		want  string
	}{
		{"normal bytes", []byte("hello"), "hello"},
		{"empty bytes", []byte{}, ""},
		{"bytes with equals", []byte("=SUM(A1)"), "'=SUM(A1)"},
		{"bytes with plus", []byte("+1234"), "'+1234"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatValue(tt.input)
			if got != tt.want {
				t.Errorf("FormatValue(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestFormatValue_Time(t *testing.T) {
	ts := time.Date(2024, 6, 15, 10, 30, 0, 0, time.UTC)
	got := FormatValue(ts)
	want := "2024-06-15T10:30:00Z"
	if got != want {
		t.Errorf("FormatValue(time) = %q, want %q", got, want)
	}
}

func TestFormatValue_NumericTypes(t *testing.T) {
	tests := []struct {
		name  string
		input any
		want  string
	}{
		{"int", int(42), "42"},
		{"int8", int8(-128), "-128"},
		{"int16", int16(1000), "1000"},
		{"int32", int32(-50000), "-50000"},
		{"int64", int64(9223372036854775807), "9223372036854775807"},
		{"uint", uint(100), "100"},
		{"uint8", uint8(255), "255"},
		{"uint16", uint16(65535), "65535"},
		{"uint32", uint32(4294967295), "4294967295"},
		{"uint64", uint64(18446744073709551615), "18446744073709551615"},
		{"float32", float32(3.14), "3.14"},
		{"float64", float64(2.718281828), "2.718281828"},
		{"negative int", int(-100), "-100"},
		{"zero", int(0), "0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatValue(tt.input)
			if got != tt.want {
				t.Errorf("FormatValue(%v) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestFormatValue_Bool(t *testing.T) {
	if got := FormatValue(true); got != "true" {
		t.Errorf("FormatValue(true) = %q, want %q", got, "true")
	}
	if got := FormatValue(false); got != "false" {
		t.Errorf("FormatValue(false) = %q, want %q", got, "false")
	}
}

func TestFormatValue_SafeStrings(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"normal string", "hello world", "hello world"},
		{"empty string", "", ""},
		{"numeric string", "12345", "12345"},
		{"special chars middle", "hello=world", "hello=world"},
		{"special chars end", "hello+", "hello+"},
		{"email address", "user@example.com", "user@example.com"},
		{"hyphenated word", "well-known", "well-known"},
		{"tab in middle", "col1\tcol2", "col1\tcol2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatValue(tt.input)
			if got != tt.want {
				t.Errorf("FormatValue(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestFormatValue_FormulaInjection(t *testing.T) {
	// These are the CRITICAL security tests - all dangerous prefixes must be escaped
	tests := []struct {
		name  string
		input string
		want  string
	}{
		// Equals sign - standard formula prefix
		{"equals formula", "=SUM(A1:A10)", "'=SUM(A1:A10)"},
		{"equals DDE attack", "=CMD|'/C calc'!A0", "'=CMD|'/C calc'!A0"},
		{"equals hyperlink", "=HYPERLINK(\"http://evil.com\")", "'=HYPERLINK(\"http://evil.com\")"},

		// Plus sign - alternative formula prefix
		{"plus formula", "+1+1", "'+1+1"},
		{"plus simple", "+100", "'+100"},

		// Minus sign - alternative formula prefix, DDE attacks
		{"minus formula", "-1-1", "'-1-1"},
		{"minus simple", "-100", "'-100"},

		// At sign - function syntax in some spreadsheets
		{"at formula", "@SUM(A1:A10)", "'@SUM(A1:A10)"},
		{"at simple", "@mention", "'@mention"},

		// Tab character - cell boundary escape
		{"tab prefix", "\tinjected", "'\tinjected"},

		// Carriage return - adjacent cell injection
		{"cr prefix", "\rinjected", "'\rinjected"},

		// Newline - below cell injection
		{"newline prefix", "\ninjected", "'\ninjected"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatValue(tt.input)
			if got != tt.want {
				t.Errorf("FormatValue(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestFormatValue_CustomType(t *testing.T) {
	// Custom types should be converted via fmt.Sprintf and then protected
	type customID int
	got := FormatValue(customID(42))
	if got != "42" {
		t.Errorf("FormatValue(customID(42)) = %q, want %q", got, "42")
	}
}

func TestWriteCSV_Basic(t *testing.T) {
	var buf bytes.Buffer
	columns := []string{"id", "name", "value"}
	rows := [][]any{
		{1, "alice", 100.5},
		{2, "bob", 200.0},
	}

	err := WriteCSV(&buf, columns, rows)
	if err != nil {
		t.Fatalf("WriteCSV error: %v", err)
	}

	want := "id,name,value\n1,alice,100.5\n2,bob,200\n"
	if got := buf.String(); got != want {
		t.Errorf("WriteCSV output:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestWriteCSV_Empty(t *testing.T) {
	var buf bytes.Buffer
	columns := []string{"a", "b"}
	rows := [][]any{}

	err := WriteCSV(&buf, columns, rows)
	if err != nil {
		t.Fatalf("WriteCSV error: %v", err)
	}

	want := "a,b\n"
	if got := buf.String(); got != want {
		t.Errorf("WriteCSV output:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestWriteCSV_WithFormulaInjection(t *testing.T) {
	var buf bytes.Buffer
	columns := []string{"id", "formula", "data"}
	rows := [][]any{
		{1, "=SUM(A1)", "safe"},
		{2, "+100", "-200"},
		{3, "@mention", "\ttab"},
	}

	err := WriteCSV(&buf, columns, rows)
	if err != nil {
		t.Fatalf("WriteCSV error: %v", err)
	}

	got := buf.String()

	// Verify dangerous values are escaped
	mustContain := []string{
		"'=SUM(A1)",  // equals escaped
		"'+100",      // plus escaped
		"'-200",      // minus escaped (comes from row data)
		"'@mention",  // at escaped
		"'\ttab",     // tab escaped
	}
	for _, s := range mustContain {
		if !strings.Contains(got, s) {
			t.Errorf("WriteCSV output missing %q:\n%s", s, got)
		}
	}
}

func TestWriteCSV_WithNilAndTime(t *testing.T) {
	var buf bytes.Buffer
	ts := time.Date(2024, 1, 15, 12, 0, 0, 0, time.UTC)
	columns := []string{"id", "timestamp", "optional"}
	rows := [][]any{
		{1, ts, nil},
		{2, nil, "value"},
	}

	err := WriteCSV(&buf, columns, rows)
	if err != nil {
		t.Fatalf("WriteCSV error: %v", err)
	}

	got := buf.String()

	// Check timestamp format
	if !strings.Contains(got, "2024-01-15T12:00:00Z") {
		t.Errorf("WriteCSV missing formatted timestamp:\n%s", got)
	}
}

func TestWriteCSV_ShortRow(t *testing.T) {
	var buf bytes.Buffer
	columns := []string{"a", "b", "c"}
	rows := [][]any{
		{1}, // Only one value for three columns
	}

	err := WriteCSV(&buf, columns, rows)
	if err != nil {
		t.Fatalf("WriteCSV error: %v", err)
	}

	want := "a,b,c\n1,,\n"
	if got := buf.String(); got != want {
		t.Errorf("WriteCSV output:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestEscapeIfDangerous(t *testing.T) {
	// Direct test of the internal function
	tests := []struct {
		input string
		want  string
	}{
		{"safe", "safe"},
		{"", ""},
		{"=formula", "'=formula"},
		{"+plus", "'+plus"},
		{"-minus", "'-minus"},
		{"@at", "'@at"},
		{"\ttab", "'\ttab"},
		{"\rcarriage", "'\rcarriage"},
		{"\nnewline", "'\nnewline"},
	}
	for _, tt := range tests {
		got := escapeIfDangerous(tt.input)
		if got != tt.want {
			t.Errorf("escapeIfDangerous(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestEscapeIfDangerous_WhitespaceBypass(t *testing.T) {
	// Critical security tests for whitespace-prefixed formula injection bypass
	// These attacks exploit spreadsheet apps that trim whitespace before evaluating
	tests := []struct {
		name  string
		input string
		want  string
	}{
		// Single space prefix attacks
		{"space before equals", " =CMD|'/C calc'!A0", "' =CMD|'/C calc'!A0"},
		{"space before plus", " +100", "' +100"},
		{"space before minus", " -@evil", "' -@evil"},
		{"space before at", " @SUM(A1:A10)", "' @SUM(A1:A10)"},

		// Multiple spaces
		{"multiple spaces", "   -123", "'   -123"},
		{"many spaces before formula", "     =HYPERLINK(\"http://evil.com\")", "'     =HYPERLINK(\"http://evil.com\")"},

		// Tab character handling
		// Tab at start is immediately dangerous (caught by regex)
		{"tab prefix", "\t=SUM()", "'\t=SUM()"},
		{"tab only", "\tdata", "'\tdata"},
		// Space+tab followed by safe content: after trimming, "injected" is safe
		{"space then tab then safe", " \tinjected", " \tinjected"},
		// Space+tab followed by dangerous content
		{"space then tab then formula", " \t=SUM()", "' \t=SUM()"},

		// Mixed whitespace
		{"mixed whitespace", " \t@SUM", "' \t@SUM"},
		{"space tab space", " \t =CMD", "' \t =CMD"},

		// Unicode whitespace (non-breaking space U+00A0)
		{"non-breaking space", "\u00A0=HYPERLINK", "'\u00A0=HYPERLINK"},
		{"nbsp before at", "\u00A0@function", "'\u00A0@function"},

		// Other Unicode whitespace characters
		{"en space U+2002", "\u2002=formula", "'\u2002=formula"},
		{"em space U+2003", "\u2003+attack", "'\u2003+attack"},
		{"thin space U+2009", "\u2009-value", "'\u2009-value"},
		{"ideographic space U+3000", "\u3000@cmd", "'\u3000@cmd"},

		// Safe values with leading whitespace (should NOT be escaped)
		{"spaces before safe text", "  hello", "  hello"},
		{"nbsp before safe text", "\u00A0world", "\u00A0world"},
		{"whitespace before number", "  12345", "  12345"},
		{"whitespace before letter", " abc", " abc"},

		// Edge cases
		{"only spaces", "   ", "   "},
		{"only nbsp", "\u00A0\u00A0", "\u00A0\u00A0"},
		{"empty string", "", ""},
		{"single dangerous char", "=", "'="},
		{"single space then dangerous", " =", "' ="},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := escapeIfDangerous(tt.input)
			if got != tt.want {
				t.Errorf("escapeIfDangerous(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

// BenchmarkFormatValue measures overhead of formula injection check
func BenchmarkFormatValue(b *testing.B) {
	cases := []struct {
		name string
		val  any
	}{
		{"string_safe", "hello world"},
		{"string_dangerous", "=SUM(A1)"},
		{"string_whitespace_safe", "  hello world"},
		{"string_whitespace_dangerous", "  =SUM(A1)"},
		{"string_unicode_whitespace", "\u00A0=HYPERLINK"},
		{"int", 42},
		{"nil", nil},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				FormatValue(tc.val)
			}
		})
	}
}

// BenchmarkEscapeIfDangerous_FastPath verifies the hot path is optimized
func BenchmarkEscapeIfDangerous_FastPath(b *testing.B) {
	cases := []struct {
		name  string
		input string
	}{
		{"immediate_safe", "hello world"},                // Fast path: printable ASCII
		{"immediate_dangerous", "=SUM(A1)"},              // Fast path: regex match
		{"whitespace_safe", "  hello"},                   // Slow path but safe
		{"whitespace_dangerous", "  =CMD"},               // Slow path, dangerous
		{"unicode_whitespace", "\u00A0=HYPERLINK"},       // Unicode whitespace
		{"long_whitespace_prefix", "          =formula"}, // Many spaces
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				escapeIfDangerous(tc.input)
			}
		})
	}
}
