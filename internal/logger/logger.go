// Package logger provides structured logging using the standard library slog package.
//
// It initializes a default logger based on environment variables and provides
// convenience functions that mirror slog's API for consistent logging across
// the application.
//
// Environment Variables:
//   - LOG_LEVEL: debug, info, warn, error (default: info)
//   - LOG_FORMAT: json, text (default: text)
//
// Usage:
//
//	// Package-level functions use the default logger
//	logger.Info("server started", "port", 8080)
//	logger.Error("connection failed", "error", err, "host", "localhost")
//
//	// Create a contextual logger with preset attributes
//	log := logger.With("component", "database")
//	log.Info("connected", "pool_size", 10)
package logger

import (
	"log/slog"
	"os"
	"strings"
)

// init initializes the default logger based on environment configuration.
// This runs automatically when the package is imported.
func init() {
	Setup()
}

// Setup configures the default slog logger based on environment variables.
// It can be called multiple times if configuration changes at runtime.
func Setup() {
	handler := newHandler()
	slog.SetDefault(slog.New(handler))
}

// newHandler creates the appropriate slog.Handler based on LOG_FORMAT.
func newHandler() slog.Handler {
	opts := &slog.HandlerOptions{
		Level: parseLevel(os.Getenv("LOG_LEVEL")),
	}

	if strings.ToLower(os.Getenv("LOG_FORMAT")) == "json" {
		return slog.NewJSONHandler(os.Stdout, opts)
	}
	return slog.NewTextHandler(os.Stdout, opts)
}

// parseLevel converts a string log level to slog.Level.
// Defaults to Info if the level is unrecognized or empty.
func parseLevel(s string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		// "info" or any unrecognized value defaults to Info
		return slog.LevelInfo
	}
}

// With returns a new logger with the given attributes attached.
// Useful for creating component-specific loggers.
//
//	dbLog := logger.With("component", "database")
//	dbLog.Info("query executed", "duration_ms", 42)
func With(args ...any) *slog.Logger {
	return slog.Default().With(args...)
}

// Debug logs at debug level.
func Debug(msg string, args ...any) {
	slog.Debug(msg, args...)
}

// Info logs at info level.
func Info(msg string, args ...any) {
	slog.Info(msg, args...)
}

// Warn logs at warn level.
func Warn(msg string, args ...any) {
	slog.Warn(msg, args...)
}

// Error logs at error level.
func Error(msg string, args ...any) {
	slog.Error(msg, args...)
}

// Fatal logs at error level and then calls os.Exit(1).
// Use sparingly - only for unrecoverable errors during startup.
//
// Note: slog intentionally has no Fatal level because it encourages
// improper error handling. This function is provided for startup errors
// where there's no alternative to exiting.
func Fatal(msg string, args ...any) {
	slog.Error(msg, args...)
	os.Exit(1)
}
