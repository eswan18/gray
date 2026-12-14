package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/filter/pgparse"
	"github.com/eswan18/gray/api/internal/httpx"
	"github.com/eswan18/gray/api/internal/imagebucket"
	"github.com/eswan18/gray/api/internal/migrate"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/report"
	"github.com/eswan18/gray/api/internal/schemacheck"
)

const (
	// startupTimeout bounds the database check at start-up: reaching the
	// database (reachBudget) and then the schema safety check. The
	// Deployment's start-up probe allows 60 s before it restarts the
	// container (internal/deploytest's TestBaseProbes).
	startupTimeout = 45 * time.Second
	// drainTimeout is how long, on SIGTERM or SIGINT, the server waits for
	// requests in flight before it closes their connections.
	drainTimeout = 20 * time.Second
	// defaultShutdownDelay and maxShutdownDelay bound SHUTDOWN_DELAY: how
	// long the server keeps serving, once told to stop, before it stops
	// accepting connections.
	defaultShutdownDelay = 5 * time.Second
	maxShutdownDelay     = time.Minute
)

// The HTTP server's own limits. Every /api/v1 request also has a 10-second
// deadline of its own (internal/api), and the sign-in routes one of 30
// seconds, so the write timeout is longer than both.
const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 30 * time.Second
	writeTimeout      = 45 * time.Second
	idleTimeout       = 2 * time.Minute
	// maxHeaderBytes bounds the request line and headers: a filter in the
	// query string is at most 2,000 bytes before escaping, and the cookies
	// hold a few tokens.
	maxHeaderBytes = 64 << 10
)

// serveOptions are what a test may replace. Their zero value is
// production's except shutdownDelay, which runServe sets from
// SHUTDOWN_DELAY.
type serveOptions struct {
	// shutdownDelay is how long, once ctx ends, the server goes on serving
	// as before, so that the platform takes it out of rotation (Kubernetes
	// removes a terminating pod from the Service's endpoints) before it
	// stops accepting connections.
	shutdownDelay time.Duration
	// listen opens the listener; nil is net.Listen.
	listen func(network, address string) (net.Listener, error)
	// ready, when set, is told the address once the server is listening.
	ready func(addr net.Addr)
	// checkStack checks the C thread stack the filter parser needs; nil is
	// pgparse.CheckStack.
	checkStack func() error
	// retry is how the database check reaches the database; nil is
	// startupRetry().
	retry *db.Retry
	// identity is the HTTP client for calls to identity; nil is a new one.
	identity *http.Client
	// abort, once closed, cuts a shutdown short: the second SIGINT or
	// SIGTERM. nil never closes.
	abort <-chan struct{}
	// reporter sends feedback and errors to Sentry; nil is off. runServe
	// sets it.
	reporter *report.Reporter
}

// runServe is the serve command: it reads the configuration from getenv,
// logs JSON to stderr at its level, and serves until ctx ends. It returns
// the exit code: 0 after a clean shutdown, 1 when the server refuses to
// start or stops on an error.
//
// Besides internal/config's variables it reads SHUTDOWN_DELAY (see
// shutdownDelayFrom), which only this command uses.
func runServe(ctx context.Context, getenv func(string) string, stderr io.Writer, opts serveOptions) int {
	cfg, err := config.Load(getenv)
	if err == nil {
		opts.shutdownDelay, err = shutdownDelayFrom(getenv)
	}
	if err != nil {
		// These errors name variables and never quote a secret.
		slog.New(slog.NewJSONHandler(stderr, nil)).Error("refusing to start: the configuration is not valid", "error", err)
		return 1
	}
	// Every line logged with a request's context carries its id, so that a
	// database error's line can be matched with the request's own; and,
	// when reporting is on, every line at ERROR also becomes an error event
	// for Sentry (internal/report), with its request id.
	reporter, off := newReporter(cfg)
	logger := slog.New(httpx.RequestIDHandler(report.LogHandler(
		slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: cfg.SlogLevel()}), reporter)))
	// The packages log through slog's default.
	slog.SetDefault(logger)
	if reporter.On() {
		logger.Info("reporting feedback and errors to Sentry")
	} else {
		logger.Info("reporting feedback and errors is off", "reason", off)
	}
	opts.reporter = reporter
	err = serve(ctx, logger, cfg, opts)
	if err != nil {
		// A refusal to start can be Postgres's, as a refused password or
		// a failed check is: logged by its SQLSTATE, never its message.
		logger.Error("the server stopped", db.LogAttrs(err)...)
	}
	// What the queue holds, the stop's own line included, has a moment to
	// reach Sentry.
	flush, cancel := context.WithTimeout(context.WithoutCancel(ctx), reportFlushTimeout)
	reporter.Close(flush)
	cancel()
	if err != nil {
		return 1
	}
	return 0
}

// reportFlushTimeout bounds how long, once the server has stopped, the
// error reports still queued are given to reach Sentry.
const reportFlushTimeout = 2 * time.Second

// maxDSNFile is the most of SENTRY_DSN_FILE read: a DSN is under 200
// bytes.
const maxDSNFile = 4 << 10

// newReporter is the reporter for cfg's DSN (SENTRY_DSN, or the file
// SENTRY_DSN_FILE names, one trailing newline dropped), or nil, and why,
// when there is none, the file cannot be read or the DSN does not parse:
// reporting off, which never stops the server. The reason names the
// variable and never quotes its value.
func newReporter(cfg config.Config) (*report.Reporter, string) {
	raw, name := cfg.SentryDSN, "SENTRY_DSN"
	if cfg.SentryDSNFile != "" {
		name = "SENTRY_DSN_FILE"
		f, err := os.Open(cfg.SentryDSNFile)
		if err != nil {
			return nil, "SENTRY_DSN_FILE names a file that cannot be read"
		}
		b, err := io.ReadAll(io.LimitReader(f, maxDSNFile))
		_ = f.Close()
		if err != nil {
			return nil, "SENTRY_DSN_FILE names a file that cannot be read"
		}
		raw = strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
		if raw == "" {
			return nil, "SENTRY_DSN_FILE names an empty file"
		}
	}
	if raw == "" {
		return nil, "neither SENTRY_DSN nor SENTRY_DSN_FILE is set"
	}
	dsn, err := report.ParseDSN(raw)
	if err != nil {
		return nil, name + " is not a Sentry DSN: " + err.Error()
	}
	return report.New(report.Options{DSN: dsn, Version: version, Environment: cfg.Env, AppBaseURL: cfg.AppBaseURL}), ""
}

// shutdownDelayFrom reads SHUTDOWN_DELAY: a Go duration such as 5s or
// 1500ms, from 0 to a minute; unset is 5 s. The platform's grace period for
// stopping the process must exceed it plus the 20-second drain.
func shutdownDelayFrom(getenv func(string) string) (time.Duration, error) {
	raw := strings.TrimSpace(getenv("SHUTDOWN_DELAY"))
	if raw == "" {
		return defaultShutdownDelay, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 || d > maxShutdownDelay {
		return 0, fmt.Errorf("config: SHUTDOWN_DELAY %q must be a duration from 0s to %s, such as 5s", raw, maxShutdownDelay)
	}
	return d, nil
}

// serve starts the server and runs it until ctx ends. In order, it:
//
//  1. refuses a pool too small for the filters that may run at once
//     beside every other request (DATABASE_MAX_CONNS);
//  2. refuses a C thread stack too small for the filter parser
//     (pgparse.CheckStack), which has no guard of its own;
//  3. connects to the database as gray_app, waiting out a database it
//     cannot reach yet (startupRetry);
//  4. runs the schema safety check as that role, and refuses to start on
//     any problem, logging every one;
//  5. listens on HOST:PORT.
//
// It never applies a migration. When ctx ends it first goes on serving, as
// before, for opts.shutdownDelay, so that it is taken out of rotation
// before it refuses anything; then it stops accepting connections, waits up to drainTimeout for requests in flight, and closes
// the pool. If opts.abort closes during the delay or the drain, it closes
// every connection and the pool at once and returns an error. A refusal
// returns an error and listens on nothing.
func serve(ctx context.Context, logger *slog.Logger, cfg config.Config, opts serveOptions) error {
	if cfg.DatabaseMaxConns < config.MinDatabaseMaxConns {
		return fmt.Errorf("refusing to start: DATABASE_MAX_CONNS is %d, under the %d needed for the filters that may run at once and everything else",
			cfg.DatabaseMaxConns, config.MinDatabaseMaxConns)
	}
	checkStack := opts.checkStack
	if checkStack == nil {
		checkStack = pgparse.CheckStack
	}
	if err := checkStack(); err != nil {
		return fmt.Errorf("refusing to start: the filter parser's stack: %w", err)
	}
	logger.Info("starting", "build", version, "config", cfg, "sign_in_open", cfg.SignInOpen(), "migration", migrate.LatestVersion())

	pool, err := db.OpenWith(ctx, cfg.DatabaseURL, db.Options{MaxConns: cfg.DatabaseMaxConns})
	if err != nil {
		return fmt.Errorf("refusing to start: %w", err)
	}
	// An aborted shutdown closes the pool itself, without waiting for it
	// without bound (abortShutdown).
	aborted := false
	defer func() {
		if !aborted {
			pool.Close()
		}
	}()
	if err := checkDatabase(ctx, logger, pool, opts.retry); err != nil {
		return err
	}

	var bucket ops.ImageBucket
	if cfg.ImageBucket != "" {
		bucket, err = imagebucket.New(ctx, cfg.ImageBucket)
		if err != nil {
			return fmt.Errorf("refusing to start: %w", err)
		}
	}
	handler := api.Handler(ops.NewWithImages(pool, bucket), auth.New(cfg, pool, opts.identity), cfg, api.BuildVersion(version),
		api.Reports(opts.reporter))
	listen := opts.listen
	if listen == nil {
		listen = net.Listen
	}
	ln, err := listen("tcp", net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)))
	if err != nil {
		return fmt.Errorf("refusing to start: listen: %w", err)
	}
	srv := newHTTPServer(handler, logger)
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	logger.Info("listening", "address", ln.Addr().String())
	if opts.ready != nil {
		opts.ready(ln.Addr())
	}

	select {
	case err := <-served:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}
	if opts.shutdownDelay > 0 {
		logger.Info("shutting down: still serving while taken out of rotation", "delay", opts.shutdownDelay)
		select {
		case <-time.After(opts.shutdownDelay):
		case <-opts.abort:
			aborted = true
			return abortShutdown(logger, srv, pool, "the shutdown delay")
		}
	}
	logger.Info("shutting down: draining requests in flight", "timeout", drainTimeout)
	drain, cancel := context.WithTimeout(context.WithoutCancel(ctx), drainTimeout)
	defer cancel()
	shutdown := make(chan error, 1)
	go func() { shutdown <- srv.Shutdown(drain) }()
	select {
	case err := <-shutdown:
		if err != nil {
			logger.Error("requests were still in flight when the drain ended; closing them", "error", err)
			_ = srv.Close()
		}
	case <-opts.abort:
		aborted = true
		return abortShutdown(logger, srv, pool, "the drain")
	}
	if err := <-served; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	logger.Info("stopped")
	return nil
}

// abortCloseTimeout bounds how long a shutdown cut short waits for the pool
// to close. Closing the connections ends the requests' contexts, which
// cancels their statements, so it is usually at once.
const abortCloseTimeout = 2 * time.Second

// abortShutdown stops the server at once, during phase, on a second signal:
// it closes every connection, so the requests in flight end and their
// statements are cancelled, then closes the pool, waiting at most
// abortCloseTimeout, and returns the error that makes the process exit 1.
func abortShutdown(logger *slog.Logger, srv *http.Server, pool *db.Pool, phase string) error {
	logger.Warn("shutting down at once: a second signal during " + phase)
	_ = srv.Close()
	closed := make(chan struct{})
	go func() {
		pool.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(abortCloseTimeout):
		logger.Error("the database pool did not close in time; exiting anyway", "timeout", abortCloseTimeout)
	}
	return errors.New("stopped at once by a second signal during " + phase)
}

// How start-up reaches the database (startupRetry; api/CLAUDE.md,
// "Server"). In a new pod's first moments the cluster's DNS has failed to
// resolve the database's host name for some seconds, and a suspended Neon
// compute takes up to about 8 s to wake (internal/db's connectTimeout), so
// both commands try again while the database cannot be reached
// (db.Unreachable), and only then.
const (
	// reachBudget bounds the attempts: within it the server, refused at
	// once each time, makes 20 (at 0, 0.25, 0.75, 1.75 and 3.75 s, then
	// every 2 s to 33.75 s), and, held each time to the 8-second connect
	// timeout, 4. It leaves the schema safety check 10 s of startupTimeout.
	reachBudget = 35 * time.Second
	// reachAttemptTimeout bounds one attempt: longer than the connect
	// timeout, so that a wake that takes all of it still has its ping
	// answered.
	reachAttemptTimeout = 10 * time.Second
	// reachFirstWait is the wait before the second attempt; each wait after
	// it doubles, up to reachMaxWait.
	reachFirstWait = 250 * time.Millisecond
	reachMaxWait   = 2 * time.Second
)

// startupRetry is how serve and migrate reach the database as they start.
func startupRetry() db.Retry {
	return db.Retry{Budget: reachBudget, AttemptTimeout: reachAttemptTimeout,
		FirstWait: reachFirstWait, MaxWait: reachMaxWait}
}

// checkDatabase connects, waiting out a database it cannot reach yet as
// retry says (nil is startupRetry()), then runs the schema safety check as
// the role the server serves with. Any problem refuses the start, and the
// error lists every problem the check found, each naming its rule and
// object; a database still out of reach when retry gives up, a refused
// password, and anything else that is not the database out of reach
// (db.Unreachable) refuse it too, the last two at once. Each attempt tried
// again is a warning on logger; the refusal is the caller's one error.
func checkDatabase(ctx context.Context, logger *slog.Logger, pool *db.Pool, retry *db.Retry) error {
	ctx, cancel := context.WithTimeout(ctx, startupTimeout)
	defer cancel()
	r := startupRetry()
	if retry != nil {
		r = *retry
	}
	if err := r.Reach(ctx, logger, pool.Ping); err != nil {
		// pgx's connection errors name the host, user and database, never
		// the password.
		return fmt.Errorf("refusing to start: cannot reach the database: %w", err)
	}
	err := pool.WithNobody(ctx, func(tx pgx.Tx) error {
		return schemacheck.Check(ctx, tx, migrate.LatestVersion())
	})
	var unsafe *schemacheck.Error
	if errors.As(err, &unsafe) {
		return fmt.Errorf("refusing to start: %w", unsafe)
	}
	if err != nil {
		return fmt.Errorf("refusing to start: the schema safety check could not run: %w", err)
	}
	return nil
}

// newHTTPServer is the server for handler, with every timeout and limit
// set: none of net/http's defaults bounds a slow client.
func newHTTPServer(handler http.Handler, logger *slog.Logger) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
}
