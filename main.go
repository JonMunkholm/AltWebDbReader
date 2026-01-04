// WebDbReader - A secure, read-only SQL query interface for PostgreSQL.
//
// This is the entry point. All wiring happens in the app package.
package main

import (
	_ "embed"

	"github.com/JonMunkholm/WebDbReader/internal/app"
	"github.com/JonMunkholm/WebDbReader/internal/config"
	"github.com/JonMunkholm/WebDbReader/internal/logger"
	"github.com/joho/godotenv"
	_ "github.com/lib/pq"
)

//go:embed templates/index.html
var indexHTML string

func main() {
	_ = godotenv.Load() // loads .env if present, silently ignores if not

	cfg, err := config.Load()
	if err != nil {
		logger.Fatal("failed to load config", "error", err)
	}

	application, err := app.New(cfg, indexHTML)
	if err != nil {
		logger.Fatal("failed to initialize app", "error", err)
	}

	if err := application.Run(); err != nil {
		logger.Fatal("application error", "error", err)
	}
}
