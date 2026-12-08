// Command gray-server is the Gray Tasks server.
//
// Usage:
//
//	gray-server serve
//	gray-server migrate
//
// serve runs the HTTP API (see serve.go) with the configuration the
// environment gives (internal/config). It refuses to start against a
// database the schema safety check finds unsafe, and stops gracefully on
// SIGINT or SIGTERM, or at once on a second one. It exits 0 after a clean
// stop and 1 otherwise, a stop cut short by a second signal included.
//
// migrate applies every pending migration to the database named by the
// owner's connection string, given either in DATABASE_URL or in the file
// DATABASE_URL_FILE names (exactly one of the two). It exits 0 on success
// and 1 on any error, including when it is interrupted (SIGINT or SIGTERM)
// or runs for longer than migrateTimeout.
//
// Any other invocation prints usage and exits 2.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/golang-migrate/migrate/v4/database"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/migrate"
)

const usage = "usage: gray-server serve | gray-server migrate"

// version names the build: the short commit SHA it was built from, set at
// build time with
//
//	go build -ldflags "-X main.version=<short commit SHA>"
//
// as the Dockerfile does. Any other build is "dev". Go's own VCS stamping
// cannot stand in for it, because the image's build context excludes .git.
// serve's "starting" line and migrate's success line log it as build.
var version = "dev"

// migrateTimeout bounds the whole migrate command, so that a database host
// that never answers cannot hang it until the platform kills it.
const migrateTimeout = 10 * time.Minute

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, os.Stderr))
}

func run(args []string, getenv func(string) string, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	switch args[0] {
	case "serve":
		sigs := make(chan os.Signal, 2)
		signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
		defer signal.Stop(sigs)
		ctx, abort, stop := shutdownSignals(sigs)
		defer stop()
		return runServe(ctx, getenv, stderr, serveOptions{abort: abort})
	case "migrate":
		logger := slog.New(slog.NewTextHandler(stderr, nil))
		// The connection string holds the owner's password: never log it.
		databaseURL, err := migrateDatabaseURL(getenv, os.ReadFile)
		if err != nil {
			logger.Error("migration not started", "error", err)
			return 1
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runMigrate(ctx, logger, databaseURL, migrateTimeout, migrateUp(logger, startupRetry()))
	default:
		fmt.Fprintln(stderr, usage)
		return 2
	}
}

// shutdownSignals watches sigs for the serve command. The first signal
// ends ctx, which starts the graceful shutdown: the delay, then the drain.
// The second closes abort, which cuts it short (serveOptions.abort): a
// person who presses Ctrl-C twice, or a platform that sends SIGTERM again,
// means now. stop ends the watch.
func shutdownSignals(sigs <-chan os.Signal) (ctx context.Context, abort <-chan struct{}, stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	aborted := make(chan struct{})
	done := make(chan struct{})
	go func() {
		for i := 0; ; i++ {
			select {
			case <-sigs:
			case <-done:
				return
			}
			if i == 0 {
				cancel()
				continue
			}
			close(aborted)
			return
		}
	}()
	var once sync.Once
	return ctx, aborted, func() {
		once.Do(func() {
			close(done)
			cancel()
		})
	}
}

// migrateDatabaseURL is the owner's connection string: DATABASE_URL, or the
// contents of the file DATABASE_URL_FILE names, as a Kubernetes secret
// volume gives it, with one trailing newline ("\n" or "\r\n") removed.
// Exactly one of the two must be set; a value of only white space counts as
// unset. The file is read once. No error holds the file's contents or the
// connection string: at most the variables' names and the file's path.
func migrateDatabaseURL(getenv func(string) string, readFile func(string) ([]byte, error)) (string, error) {
	url, file := strings.TrimSpace(getenv("DATABASE_URL")), strings.TrimSpace(getenv("DATABASE_URL_FILE"))
	switch {
	case url != "" && file != "":
		return "", errors.New("both DATABASE_URL and DATABASE_URL_FILE are set; set exactly one")
	case url == "" && file == "":
		return "", errors.New("neither DATABASE_URL nor DATABASE_URL_FILE is set; set exactly one")
	case url != "":
		return url, nil
	}
	data, err := readFile(file)
	if err != nil {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			// The path and the operating system's reason, nothing more.
			return "", fmt.Errorf("DATABASE_URL_FILE %q cannot be read: %v", file, pathErr.Err)
		}
		return "", fmt.Errorf("DATABASE_URL_FILE %q cannot be read", file)
	}
	value := strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	if strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("DATABASE_URL_FILE %q is empty", file)
	}
	return value, nil
}

// upFunc applies the migrations; it is migrateUp's outside tests.
type upFunc func(ctx context.Context, databaseURL string) error

// migrateUp is migrate.UpReaching, its first connection made through
// retry, as serve's is: a Job's pod starts as cold as the server's, and a
// database it cannot reach yet is waited out, each attempt tried again a
// warning on logger.
func migrateUp(logger *slog.Logger, retry db.Retry) upFunc {
	return func(ctx context.Context, databaseURL string) error {
		return migrate.UpReaching(ctx, databaseURL, func(ctx context.Context, attempt func(context.Context) error) error {
			return retry.Reach(ctx, logger, attempt)
		})
	}
}

// runMigrate runs up with a context that ends when ctx does or when timeout
// passes, and returns the command's exit code.
//
// migrate.Up honours its context only while it connects and checks the
// migrating role; golang-migrate applies the migrations without one. So when
// the context ends, runMigrate returns without waiting for up, and the
// process then exits, as an unhandled SIGINT or SIGTERM would have ended it.
// If that cuts off a migration partway, the database is left marked dirty;
// docs/deploy-runbook.md says how to recover.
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
		// version is the migration reached; build is this binary's commit.
		logger.Info("database is up to date", "version", migrate.LatestVersion(), "build", version)
		return 0
	}
	// up's errors never contain the password or the connection string.
	attrs := []any{}
	if finished {
		attrs = append(attrs, migrateErrorAttrs(err)...)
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

// migrateErrorAttrs are the log attributes of a failed migration's error:
// a Postgres error by its identifiers, never its message or detail, which
// can quote stored values (db.LogAttrs). golang-migrate returns a statement
// Postgres refused as a database.Error, which does not unwrap to the
// Postgres error and copies its message and detail into its own text, with
// the migration's whole SQL; it is logged by the Postgres error's
// identifiers and the migration's line, with its own text cut out. That
// line, the version recorded as dirty and the SQLSTATE are what the
// runbook's "When a migration fails" works from.
func migrateErrorAttrs(err error) []any {
	var value database.Error
	var pointer *database.Error
	var runErr *database.Error
	switch {
	case errors.As(err, &value):
		runErr = &value
	case errors.As(err, &pointer):
		runErr = pointer
	}
	var pgErr *pgconn.PgError
	if runErr == nil || !errors.As(runErr.OrigErr, &pgErr) {
		return db.LogAttrs(err)
	}
	text := strings.ReplaceAll(err.Error(), runErr.Error(),
		fmt.Sprintf("a migration statement failed in line %d (Postgres error %s)", runErr.Line, pgErr.Code))
	return append(db.PgErrorAttrs(pgErr), "line", runErr.Line, "error", db.Redact(text, pgErr))
}
