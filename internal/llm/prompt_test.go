package llm

import (
	"strings"
	"testing"
)

// =============================================================================
// BuildSystemPrompt Tests
// =============================================================================

func TestBuildSystemPrompt_Structure(t *testing.T) {
	schema := `TABLE: users
  - id: integer, PK
  - email: varchar(255)`

	prompt := BuildSystemPrompt(schema)

	// Should have proper structure
	sections := []string{
		"RULES:",
		"DATABASE SCHEMA:",
		"EXAMPLES:",
		"MISSING:",
	}

	for _, section := range sections {
		if !strings.Contains(prompt, section) {
			t.Errorf("prompt should contain section %q", section)
		}
	}
}

func TestBuildSystemPrompt_RulesOrder(t *testing.T) {
	prompt := BuildSystemPrompt("")

	// RULES should come before SCHEMA
	rulesIndex := strings.Index(prompt, "RULES")
	schemaIndex := strings.Index(prompt, "DATABASE SCHEMA")

	if rulesIndex == -1 {
		t.Fatal("prompt missing RULES section")
	}
	if schemaIndex == -1 {
		t.Fatal("prompt missing DATABASE SCHEMA section")
	}
	if rulesIndex > schemaIndex {
		t.Error("RULES should appear before DATABASE SCHEMA")
	}
}

func TestBuildSystemPrompt_ExamplesProvided(t *testing.T) {
	prompt := BuildSystemPrompt("")

	// Should include practical examples
	expectedExamples := []string{
		"customers",
		"COUNT(*)",
		"JOIN",
		"ORDER BY",
		"LIMIT",
	}

	for _, example := range expectedExamples {
		if !strings.Contains(prompt, example) {
			t.Errorf("prompt examples should include %q", example)
		}
	}
}

func TestBuildSystemPrompt_MissingResponseExample(t *testing.T) {
	prompt := BuildSystemPrompt("")

	// Should show example of MISSING response
	if !strings.Contains(prompt, "MISSING:") {
		t.Error("prompt should include MISSING response format")
	}

	// Should give example context
	if !strings.Contains(prompt, "weather") {
		t.Error("prompt should include 'weather' as example of unanswerable request")
	}
}

func TestBuildSystemPrompt_SchemaPlacement(t *testing.T) {
	testSchema := "UNIQUE_TEST_SCHEMA_MARKER"
	prompt := BuildSystemPrompt(testSchema)

	if !strings.Contains(prompt, testSchema) {
		t.Error("schema should be included in prompt")
	}

	// Schema should appear after "DATABASE SCHEMA:" label
	labelIndex := strings.Index(prompt, "DATABASE SCHEMA:")
	schemaIndex := strings.Index(prompt, testSchema)

	if schemaIndex < labelIndex {
		t.Error("schema should appear after DATABASE SCHEMA label")
	}
}

func TestBuildSystemPrompt_ReadOnlyEmphasis(t *testing.T) {
	prompt := BuildSystemPrompt("")

	// Should emphasize read-only nature multiple times
	selectCount := strings.Count(strings.ToLower(prompt), "select")
	if selectCount < 2 {
		t.Error("prompt should mention SELECT multiple times")
	}
}

func TestBuildSystemPrompt_OutputFormatInstructions(t *testing.T) {
	prompt := BuildSystemPrompt("")

	// Rule 1 should specify output format
	if !strings.Contains(prompt, "ONLY the SQL query") {
		t.Error("prompt should specify SQL-only output")
	}

	if !strings.Contains(prompt, "no markdown") || !strings.Contains(prompt, "no comments") {
		t.Error("prompt should prohibit markdown and comments")
	}
}

func TestBuildSystemPrompt_LimitGuidance(t *testing.T) {
	prompt := BuildSystemPrompt("")

	// Should mention LIMIT clause usage
	if !strings.Contains(prompt, "LIMIT") {
		t.Error("prompt should mention LIMIT clause")
	}

	// Should suggest default limit
	if !strings.Contains(prompt, "100") {
		t.Error("prompt should suggest default limit of 100")
	}
}

func TestBuildSystemPrompt_JoinGuidance(t *testing.T) {
	prompt := BuildSystemPrompt("")

	// Should mention JOINs
	if !strings.Contains(prompt, "JOIN") {
		t.Error("prompt should mention JOINs")
	}

	// Should mention foreign keys
	if !strings.Contains(prompt, "foreign key") {
		t.Error("prompt should mention foreign key relationships")
	}
}

func TestBuildSystemPrompt_AmbiguityHandling(t *testing.T) {
	prompt := BuildSystemPrompt("")

	// Should mention how to handle ambiguous requests
	if !strings.Contains(prompt, "ambiguous") {
		t.Error("prompt should mention ambiguous request handling")
	}

	if !strings.Contains(prompt, "reasonable assumptions") {
		t.Error("prompt should mention making reasonable assumptions")
	}
}

func TestBuildSystemPrompt_NoHallucination(t *testing.T) {
	prompt := BuildSystemPrompt("")

	// Should warn against hallucinating schema elements
	if !strings.Contains(prompt, "hallucinate") {
		t.Error("prompt should warn against hallucinating")
	}

	if !strings.Contains(prompt, "don't exist") {
		t.Error("prompt should mention not using non-existent elements")
	}
}

// =============================================================================
// Security-Related Prompt Tests
// =============================================================================

func TestBuildSystemPrompt_ExplicitlyProhibitsWrites(t *testing.T) {
	prompt := BuildSystemPrompt("")

	// Must mention each write operation (to prohibit it)
	writeOperations := []string{
		"INSERT",
		"UPDATE",
		"DELETE",
		"DROP",
	}

	for _, op := range writeOperations {
		if !strings.Contains(prompt, op) {
			t.Errorf("prompt must mention %s (to prohibit it)", op)
		}
	}

	// Must use "never" to indicate prohibition
	if !strings.Contains(prompt, "never") {
		t.Error("prompt should use 'never' to prohibit operations")
	}

	// The actual format is: "never INSERT, UPDATE, DELETE, DROP"
	// which mentions all in a single phrase
	if !strings.Contains(prompt, "never INSERT") {
		t.Error("prompt should start prohibition with 'never INSERT'")
	}
}

func TestBuildSystemPrompt_NoSystemAccessHints(t *testing.T) {
	prompt := BuildSystemPrompt("")

	// Should not give hints about accessing system tables or escalating privileges
	dangerousHints := []string{
		"pg_shadow",
		"information_schema", // Don't teach LLM to query this
		"pg_catalog",
		"superuser",
		"GRANT",
		"REVOKE",
	}

	for _, hint := range dangerousHints {
		if strings.Contains(strings.ToLower(prompt), strings.ToLower(hint)) {
			t.Errorf("prompt should not mention %q to avoid security hints", hint)
		}
	}
}

// =============================================================================
// Prompt Length and Quality Tests
// =============================================================================

func TestBuildSystemPrompt_ReasonableLength(t *testing.T) {
	// With a typical schema
	schema := `TABLE: users
  - id: integer, PK
  - email: varchar(255)
TABLE: orders
  - id: integer, PK
  - user_id: integer -> users.id
  - total: decimal(10,2)`

	prompt := BuildSystemPrompt(schema)

	// Should be reasonable length (not too short, not too long)
	if len(prompt) < 500 {
		t.Error("prompt seems too short to be effective")
	}
	if len(prompt) > 10000 {
		t.Error("prompt seems too long, may waste tokens")
	}
}

func TestBuildSystemPrompt_EmptySchema(t *testing.T) {
	prompt := BuildSystemPrompt("")

	// Should still be valid with empty schema
	if !strings.Contains(prompt, "DATABASE SCHEMA:") {
		t.Error("prompt should still have schema section even if empty")
	}
}

func TestBuildSystemPrompt_LargeSchema(t *testing.T) {
	// Build a large schema
	var sb strings.Builder
	for i := 0; i < 50; i++ {
		sb.WriteString("TABLE: table_")
		sb.WriteString(string(rune('a' + i%26)))
		sb.WriteString("\n")
		for j := 0; j < 10; j++ {
			sb.WriteString("  - column_")
			sb.WriteString(string(rune('0' + j)))
			sb.WriteString(": text\n")
		}
	}

	largeSchema := sb.String()
	prompt := BuildSystemPrompt(largeSchema)

	// Should handle large schema
	if !strings.Contains(prompt, largeSchema) {
		t.Error("large schema should be included in prompt")
	}
}
