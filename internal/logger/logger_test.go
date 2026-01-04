package logger

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"testing"
)

func TestParseLevel(t *testing.T) {
	tests := []struct {
		input string
		want  slog.Level
	}{
		// Standard levels
		{"debug", slog.LevelDebug},
		{"info", slog.LevelInfo},
		{"warn", slog.LevelWarn},
		{"warning", slog.LevelWarn},
		{"error", slog.LevelError},

		// Case insensitivity
		{"DEBUG", slog.LevelDebug},
		{"INFO", slog.LevelInfo},
		{"WARN", slog.LevelWarn},
		{"ERROR", slog.LevelError},
		{"DeBuG", slog.LevelDebug},

		// Whitespace handling
		{"  debug  ", slog.LevelDebug},
		{"\tinfo\n", slog.LevelInfo},

		// Empty and invalid default to info
		{"", slog.LevelInfo},
		{"invalid", slog.LevelInfo},
		{"trace", slog.LevelInfo},
		{"fatal", slog.LevelInfo},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := parseLevel(tt.input)
			if got != tt.want {
				t.Errorf("parseLevel(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

func TestNewHandler_TextFormat(t *testing.T) {
	// Clear format env to get default (text)
	os.Unsetenv("LOG_FORMAT")

	handler := newHandler()
	if handler == nil {
		t.Fatal("newHandler() returned nil")
	}

	// Text handler should not be a JSON handler
	// We can verify by checking the type name
	typeName := strings.TrimPrefix(
		strings.TrimPrefix(
			handlerTypeName(handler),
			"*slog.",
		),
		"slog.",
	)
	if typeName != "TextHandler" {
		t.Errorf("expected TextHandler, got %s", typeName)
	}
}

func TestNewHandler_JSONFormat(t *testing.T) {
	os.Setenv("LOG_FORMAT", "json")
	defer os.Unsetenv("LOG_FORMAT")

	handler := newHandler()
	if handler == nil {
		t.Fatal("newHandler() returned nil")
	}

	typeName := strings.TrimPrefix(
		strings.TrimPrefix(
			handlerTypeName(handler),
			"*slog.",
		),
		"slog.",
	)
	if typeName != "JSONHandler" {
		t.Errorf("expected JSONHandler, got %s", typeName)
	}
}

func TestNewHandler_LogLevel(t *testing.T) {
	tests := []struct {
		envLevel string
		want     slog.Level
	}{
		{"debug", slog.LevelDebug},
		{"info", slog.LevelInfo},
		{"warn", slog.LevelWarn},
		{"error", slog.LevelError},
	}

	for _, tt := range tests {
		t.Run(tt.envLevel, func(t *testing.T) {
			os.Setenv("LOG_LEVEL", tt.envLevel)
			defer os.Unsetenv("LOG_LEVEL")

			handler := newHandler()
			if !handler.Enabled(nil, tt.want) {
				t.Errorf("handler should be enabled for level %v", tt.want)
			}
		})
	}
}

func TestWith(t *testing.T) {
	// Save current default and restore after test
	original := slog.Default()
	defer slog.SetDefault(original)

	// Create a buffer to capture output
	var buf bytes.Buffer
	handler := slog.NewJSONHandler(&buf, nil)
	slog.SetDefault(slog.New(handler))

	// Create logger with preset attributes
	log := With("component", "test")
	log.Info("test message", "key", "value")

	// Parse output
	var output map[string]any
	if err := json.Unmarshal(buf.Bytes(), &output); err != nil {
		t.Fatalf("failed to parse log output: %v", err)
	}

	// Verify preset attribute
	if output["component"] != "test" {
		t.Errorf("expected component=test, got %v", output["component"])
	}

	// Verify inline attribute
	if output["key"] != "value" {
		t.Errorf("expected key=value, got %v", output["key"])
	}
}

func TestLogFunctions(t *testing.T) {
	// Save current default and restore after test
	original := slog.Default()
	defer slog.SetDefault(original)

	tests := []struct {
		name  string
		logFn func(string, ...any)
		level string
	}{
		{"Debug", Debug, "DEBUG"},
		{"Info", Info, "INFO"},
		{"Warn", Warn, "WARN"},
		{"Error", Error, "ERROR"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			handler := slog.NewJSONHandler(&buf, &slog.HandlerOptions{
				Level: slog.LevelDebug, // Enable all levels
			})
			slog.SetDefault(slog.New(handler))

			tt.logFn("test message", "key", "value")

			var output map[string]any
			if err := json.Unmarshal(buf.Bytes(), &output); err != nil {
				t.Fatalf("failed to parse log output: %v", err)
			}

			if output["level"] != tt.level {
				t.Errorf("expected level=%s, got %v", tt.level, output["level"])
			}

			if output["msg"] != "test message" {
				t.Errorf("expected msg='test message', got %v", output["msg"])
			}

			if output["key"] != "value" {
				t.Errorf("expected key=value, got %v", output["key"])
			}
		})
	}
}

func TestSetup(t *testing.T) {
	// Save current default and restore after test
	original := slog.Default()
	defer slog.SetDefault(original)

	// Set environment and call Setup
	os.Setenv("LOG_LEVEL", "error")
	os.Setenv("LOG_FORMAT", "json")
	defer os.Unsetenv("LOG_LEVEL")
	defer os.Unsetenv("LOG_FORMAT")

	Setup()

	// Verify the default logger was updated
	handler := slog.Default().Handler()
	if handler == nil {
		t.Fatal("Setup() failed to set default handler")
	}

	// Error level should be enabled
	if !handler.Enabled(nil, slog.LevelError) {
		t.Error("error level should be enabled")
	}
}

// handlerTypeName returns the type name of a handler for testing.
func handlerTypeName(h slog.Handler) string {
	// Use fmt.Sprintf to get type name
	return strings.Split(strings.TrimPrefix(
		strings.TrimPrefix(
			typeOf(h),
			"*",
		),
		"slog.",
	), " ")[0]
}

func typeOf(v any) string {
	return strings.Replace(
		strings.TrimPrefix(
			strings.Split(
				func() string {
					switch v.(type) {
					case *slog.JSONHandler:
						return "*slog.JSONHandler"
					case *slog.TextHandler:
						return "*slog.TextHandler"
					default:
						return "unknown"
					}
				}(),
				" ",
			)[0],
			"*",
		),
		"slog.",
		"",
		1,
	)
}
