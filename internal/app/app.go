// Package app provides the application container and lifecycle management.
//
// App is the composition root - it wires together all dependencies and
// manages the application lifecycle including graceful shutdown.
//
// Usage:
//
//	cfg, err := config.Load()
//	if err != nil {
//	    log.Fatal(err)
//	}
//
//	app, err := app.New(cfg, indexHTML)
//	if err != nil {
//	    log.Fatal(err)
//	}
//
//	if err := app.Run(); err != nil {
//	    log.Fatal(err)
//	}
package app

import (
	"context"
	"database/sql"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/JonMunkholm/WebDbReader/internal/auth"
	"github.com/JonMunkholm/WebDbReader/internal/config"
	"github.com/JonMunkholm/WebDbReader/internal/handlers"
	"github.com/JonMunkholm/WebDbReader/internal/llm"
	"github.com/JonMunkholm/WebDbReader/internal/metrics"
	"github.com/JonMunkholm/WebDbReader/internal/router"
	"github.com/JonMunkholm/WebDbReader/internal/schema"
	_ "github.com/lib/pq"
)

// App is the main application container. It holds all dependencies
// and manages the application lifecycle.
type App struct {
	cfg     *config.Config
	db      *sql.DB
	server  *http.Server
	handler *handlers.Handler
}

// New creates a new App instance, initializing all dependencies.
// The indexHTML parameter is the embedded HTML template content.
func New(cfg *config.Config, indexHTML string) (*App, error) {
	// SECURITY: Check SSL mode configuration
	if err := checkSSLSecurity(cfg); err != nil {
		return nil, err
	}

	// Initialize database connection
	db, err := sql.Open(cfg.DB.Driver, cfg.DB.DSN)
	if err != nil {
		return nil, err
	}

	// Configure connection pool
	db.SetMaxOpenConns(cfg.DB.MaxOpenConns)
	db.SetMaxIdleConns(cfg.DB.MaxIdleConns)
	db.SetConnMaxLifetime(cfg.DB.ConnMaxLifetime)
	db.SetConnMaxIdleTime(cfg.DB.ConnMaxIdleTime)

	// Verify database connection with timeout
	pingCtx, pingCancel := context.WithTimeout(context.Background(), cfg.Timeouts.Startup)
	defer pingCancel()
	if err := db.PingContext(pingCtx); err != nil {
		db.Close()
		return nil, err
	}
	slog.Info("database connected", "max_conns", cfg.DB.MaxOpenConns, "idle_conns", cfg.DB.MaxIdleConns)

	// Register database connection metrics (GaugeFunc reads from db.Stats())
	metrics.RegisterDBMetrics(db)

	// Initialize schema cache
	schemaCache := schema.NewCache()
	ctx, cancel := context.WithTimeout(context.Background(), cfg.Timeouts.SchemaLoad)
	defer cancel()
	if err := schemaCache.Load(ctx, db); err != nil {
		slog.Warn("failed to load schema", "error", err)
	} else {
		slog.Info("loaded schema", "table_count", schemaCache.TableCount())
	}

	// Initialize LLM provider (optional)
	var llmProvider llm.Provider
	if os.Getenv("LLM_API_KEY") != "" {
		llmProvider, err = llm.NewProviderFromEnv()
		if err != nil {
			slog.Warn("failed to initialize LLM", "error", err)
		} else {
			slog.Info("LLM provider initialized", "provider", llmProvider.Name())
		}
	} else {
		slog.Info("LLM not configured", "hint", "set LLM_API_KEY to enable")
	}

	// Parse template
	tmpl := template.Must(template.New("index").Parse(indexHTML))

	// Create handler
	h := handlers.NewHandler(db, tmpl, schemaCache, llmProvider, cfg)

	// Build router with authentication
	authCfg := auth.ConfigFromEnv()

	// SECURITY: Validate auth configuration at startup - fail fast on misconfig
	if err := authCfg.Validate(); err != nil {
		db.Close()
		return nil, err
	}

	// Log auth status
	if authCfg.Disabled {
		slog.Warn("authentication explicitly disabled", "env", "AUTH_DISABLED=true", "warning", "NOT for production use")
	} else if authCfg.APIKey != "" && authCfg.User != "" {
		slog.Info("authentication enabled", "method", "api_key+basic_auth")
	} else if authCfg.APIKey != "" {
		slog.Info("authentication enabled", "method", "api_key")
	} else {
		slog.Info("authentication enabled", "method", "basic_auth")
	}

	// Load security configuration from environment
	securityCfg := router.SecurityConfigFromEnv()
	if securityCfg.CSRFEnabled {
		slog.Info("CSRF protection enabled", "method", "content_type_enforcement")
	}
	slog.Info("request body size limit configured", "max_bytes", securityCfg.MaxBodySize)

	// Load CORS configuration from environment
	corsCfg := router.CORSConfigFromEnv()
	if corsCfg.Enabled {
		slog.Info("CORS enabled", "origins", corsCfg.Origins, "credentials", corsCfg.Credentials)
	}

	// Load metrics configuration from environment
	metricsCfg := router.MetricsConfigFromEnv()
	if metricsCfg.Enabled {
		slog.Info("metrics enabled", "path", metricsCfg.Path)
	}

	r := router.New(h, router.Config{
		Auth:     authCfg,
		Security: securityCfg,
		CORS:     corsCfg,
		Metrics:  metricsCfg,
	})

	// Create HTTP server
	srv := &http.Server{
		Addr:         cfg.Server.Addr,
		Handler:      r,
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
		IdleTimeout:  cfg.Server.IdleTimeout,
	}

	return &App{
		cfg:     cfg,
		db:      db,
		server:  srv,
		handler: h,
	}, nil
}

// Run starts the HTTP server and blocks until shutdown is complete.
// It handles SIGINT and SIGTERM for graceful shutdown.
func (a *App) Run() error {
	// Start server in goroutine
	errChan := make(chan error, 1)
	go func() {
		slog.Info("server listening", "addr", a.cfg.Server.Addr, "driver", a.cfg.DB.Driver)
		if err := a.server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errChan <- err
		}
	}()

	// Wait for interrupt signal or server error
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-errChan:
		return err
	case <-quit:
	}

	slog.Info("shutting down server")

	// Give outstanding requests time to complete
	ctx, cancel := context.WithTimeout(context.Background(), a.cfg.Timeouts.ShutdownGracePeriod)
	defer cancel()

	if err := a.server.Shutdown(ctx); err != nil {
		slog.Error("server shutdown error", "error", err)
	}

	// Close database connection
	if err := a.db.Close(); err != nil {
		slog.Error("database close error", "error", err)
	}

	slog.Info("server stopped")
	return nil
}

// checkSSLSecurity validates database SSL configuration and logs warnings
// or returns an error based on environment and configuration.
//
// Behavior:
//   - If DB_REQUIRE_SSL=true and sslmode=disable: returns error (fail fast)
//   - If production environment and sslmode=disable: logs warning
//   - Otherwise: no action (development with sslmode=disable is acceptable)
func checkSSLSecurity(cfg *config.Config) error {
	sslDisabled := config.HasSSLDisabled(cfg.DB.DSN)
	if !sslDisabled {
		return nil // SSL is enabled or not explicitly disabled, no concerns
	}

	// Strict mode: refuse to start if SSL is required but disabled
	if config.RequireSSL() {
		return errors.New("security: database connection uses sslmode=disable but DB_REQUIRE_SSL=true\n" +
			"  Either:\n" +
			"    1. Update DB_DSN to use sslmode=require or sslmode=verify-full\n" +
			"    2. Remove DB_REQUIRE_SSL=true (not recommended for production)")
	}

	// Production warning: log but don't fail
	if config.IsProduction() {
		slog.Warn("SECURITY: database connection uses sslmode=disable in production environment",
			"recommendation", "use sslmode=require or sslmode=verify-full for production",
			"env_hint", "set DB_REQUIRE_SSL=true to enforce SSL and prevent startup with insecure configuration")
	}

	return nil
}
