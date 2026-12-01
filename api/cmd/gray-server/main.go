// Command gray-server runs the Gray Tasks server's operational commands.
//
// Usage:
//
//	gray-server migrate
//
// migrate applies every pending migration to the database named by the
// DATABASE_URL environment variable. It exits 0 on success and 1 on any
// error. Any other invocation prints usage and exits 2.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/eswan18/gray/api/internal/migrate"
)

const usage = "usage: gray-server migrate"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) != 1 || args[0] != "migrate" {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	// The connection string holds the owner's password: never log it.
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		logger.Error("DATABASE_URL is not set")
		return 1
	}
	if err := migrate.Up(context.Background(), databaseURL); err != nil {
		logger.Error("migration failed", "error", err)
		return 1
	}
	logger.Info("database is up to date", "version", migrate.LatestVersion())
	return 0
}
