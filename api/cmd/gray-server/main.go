// Command gray-server runs the Gray Tasks server's operational commands.
//
// Usage:
//
//	gray-server migrate
//
// migrate applies every pending migration to the database named by the
// DATABASE_URL environment variable. It exits 0 on success and 1 on any
// error, including when it is interrupted (SIGINT or SIGTERM) or runs for
// longer than migrateTimeout. Any other invocation prints usage and exits 2.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/eswan18/gray/api/internal/migrate"
)

const usage = "usage: gray-server migrate"

// migrateTimeout bounds the whole migrate command, so that a database host
// that never answers cannot hang it until the platform kills it.
const migrateTimeout = 10 * time.Minute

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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runMigrate(ctx, logger, databaseURL, migrateTimeout, migrate.Up)
}

// upFunc applies the migrations; it is migrate.Up outside tests.
type upFunc func(ctx context.Context, databaseURL string) error

// runMigrate runs up with a context that ends when ctx does or when timeout
// passes, and returns the command's exit code.
//
// migrate.Up honours its context only while it connects and checks the
// migrating role; golang-migrate applies the migrations without one. So when
// the context ends, runMigrate returns without waiting for up, and the
// process then exits, as an unhandled SIGINT or SIGTERM would have ended it.
// If that cuts off a migration partway, the database is left marked dirty;
// README.md says how to recover.
func runMigrate(ctx context.Context, logger *slog.Logger, databaseURL string, timeout time.Duration, up upFunc) int {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	result := make(chan error, 1)
	go func() { result <- up(ctx, databaseURL) }()

	var err error
	finished := true
	select {
	case err = <-result:
	case <-ctx.Done():
		// up may have returned at the same moment.
		select {
		case err = <-result:
		default:
			finished = false
		}
	}

	if finished && err == nil {
		logger.Info("database is up to date", "version", migrate.LatestVersion())
		return 0
	}
	// up's errors never contain the password or the connection string.
	attrs := []any{}
	if finished {
		attrs = append(attrs, "error", err)
	}
	switch ctxErr := ctx.Err(); {
	case errors.Is(ctxErr, context.DeadlineExceeded):
		logger.Error("migration timed out", append([]any{"timeout", timeout}, attrs...)...)
	case ctxErr != nil:
		logger.Error("migration cancelled by a signal", attrs...)
	default:
		logger.Error("migration failed", attrs...)
	}
	return 1
}
