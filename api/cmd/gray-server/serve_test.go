package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/internal/testdb"
	"github.com/eswan18/gray/api/internal/testlog"
)

// The tests in this package do not run in parallel: one of them changes a
// role's attributes, and roles belong to the whole cluster.

// serveConfig is a valid configuration for a server over databaseURL, on a
// port the system chooses, with a stub identity.
func serveConfig(t *testing.T, databaseURL string) config.Config {
	t.Helper()
	idp := idptest.New(t)
	cfg := config.Config{DatabaseURL: databaseURL, AppBaseURL: "https://gray.test", Env: "test",
		LogLevel: "info", Host: "127.0.0.1", Port: 0, DatabaseMaxConns: config.DefaultDatabaseMaxConns}
	idp.Configure(&cfg)
	return cfg
}

// noListen is a listen that fails the test: a refused start must not get
// as far as listening.
func noListen(t *testing.T) func(string, string) (net.Listener, error) {
	return func(string, string) (net.Listener, error) {
		t.Error("the server listened")
		return nil, errors.New("must not listen")
	}
}

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// refused runs serve with cfg and returns its error, which must not be
// nil, having checked that nothing listened, and, unless opts sets its own
// retry, that nothing was tried again: a refusal of the schema safety
// check comes at once.
func refused(t *testing.T, cfg config.Config, opts serveOptions) error {
	t.Helper()
	opts.listen = noListen(t)
	if opts.retry == nil {
		opts.retry = noRetry(t)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	err := serve(ctx, quietLogger(), cfg, opts)
	require.Error(t, err)
	return err
}

// A table whose row-level security the owner has turned off: serve refuses,
// and its error names the table and the rule.
func TestServeRefusesADatabaseWithRLSOff(t *testing.T) {
	tdb := testdb.Fresh(t)
	_, err := tdb.Owner.Exec(context.Background(), `ALTER TABLE gray.comments DISABLE ROW LEVEL SECURITY`)
	require.NoError(t, err)
	err = refused(t, serveConfig(t, tdb.AppURL), serveOptions{})
	assert.Contains(t, err.Error(), "refusing to start")
	assert.Contains(t, err.Error(), "rls:")
	assert.Contains(t, err.Error(), "gray.comments")
}

// A database whose default collation is libc's en_US.utf8, under which a
// text comparison's time cannot be bounded: serve refuses, naming the rule
// and the locale.
func TestServeRefusesADatabaseWithAnUnboundedCollation(t *testing.T) {
	tdb := testdb.FreshLibc(t, "en_US.utf8")
	err := refused(t, serveConfig(t, tdb.AppURL), serveOptions{})
	assert.Contains(t, err.Error(), "refusing to start")
	assert.Contains(t, err.Error(), "collation: the database's default collation is libc")
	assert.Contains(t, err.Error(), "en_US.utf8")
}

// An empty database, never migrated: serve refuses.
func TestServeRefusesAnUnmigratedDatabase(t *testing.T) {
	migrated := testdb.Fresh(t) // so gray_app exists and can log in
	empty := testdb.Unmigrated(t)
	u, err := url.Parse(migrated.AppURL)
	require.NoError(t, err)
	owner, err := url.Parse(empty.OwnerURL)
	require.NoError(t, err)
	u.Path = owner.Path // gray_app, in the empty database
	err = refused(t, serveConfig(t, u.String()), serveOptions{})
	assert.Contains(t, err.Error(), "refusing to start")
	assert.Contains(t, err.Error(), "schema_migrations")
}

// gray_app with an attribute it must never have: serve refuses, naming it.
// The change is to a cluster-wide role, so it is undone when the test ends.
func TestServeRefusesARoleWithAnExtraAttribute(t *testing.T) {
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	_, err := tdb.Owner.Exec(ctx, `ALTER ROLE gray_app BYPASSRLS`)
	require.NoError(t, err)
	t.Cleanup(func() {
		if _, err := tdb.Owner.Exec(context.Background(), `ALTER ROLE gray_app NOBYPASSRLS`); err != nil {
			t.Errorf("undo BYPASSRLS: %v", err)
		}
	})
	err = refused(t, serveConfig(t, tdb.AppURL), serveOptions{})
	assert.Contains(t, err.Error(), "role:")
	assert.Contains(t, err.Error(), "gray_app")
	assert.Contains(t, err.Error(), "BYPASSRLS")
}

// A pool too small for the filters that may run at once beside every other
// request: refused before connecting, whether the configuration came from
// the environment or not.
func TestServeRefusesTooFewConnections(t *testing.T) {
	// Nothing listens at this address, so a connection attempt would show.
	cfg := serveConfig(t, "postgres://gray_app:pw@127.0.0.1:1/gray?sslmode=disable")
	cfg.DatabaseMaxConns = 7
	err := refused(t, cfg, serveOptions{})
	assert.Contains(t, err.Error(), "DATABASE_MAX_CONNS is 7")
	assert.NotContains(t, err.Error(), "reach the database")

	var out bytes.Buffer
	vars := map[string]string{"DATABASE_URL": cfg.DatabaseURL, "IDP_BASE_URL": cfg.IDPBaseURL,
		"IDP_PUBLIC_URL": cfg.IDPPublicURL, "IDP_AUDIENCE": cfg.IDPAudience, "APP_BASE_URL": cfg.AppBaseURL,
		"DATABASE_MAX_CONNS": "7"}
	code := runServe(context.Background(), env(vars), &out, serveOptions{listen: noListen(t)})
	assert.Equal(t, 1, code)
	assert.Contains(t, out.String(), "DATABASE_MAX_CONNS")
	assert.NotContains(t, out.String(), "pw@")
}

// The filter parser's stack check runs first; a failure refuses the start
// before anything else.
func TestServeRefusesASmallParserStack(t *testing.T) {
	cfg := serveConfig(t, "postgres://gray_app:pw@127.0.0.1:1/gray?sslmode=disable")
	err := refused(t, cfg, serveOptions{checkStack: func() error { return errors.New("the stack is 128 KB") }})
	assert.Contains(t, err.Error(), "stack is 128 KB")
	assert.NotContains(t, err.Error(), "reach the database")
}

// A database that cannot be reached for the whole of start-up's budget
// refuses the start, and the error does not hold the password.
func TestServeRefusesAnUnreachableDatabase(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	b := make([]byte, 8)
	_, err = rand.Read(b)
	require.NoError(t, err)
	password := "pw-" + "recognisable-" + hex.EncodeToString(b)
	cfg := serveConfig(t, fmt.Sprintf("postgres://gray_app:%s@%s/gray?sslmode=disable", password, addr))
	err = refused(t, cfg, serveOptions{retry: instantRetry(&fakeClock{})})
	assert.Contains(t, err.Error(), "cannot reach the database: gave up after 20 attempts")
	assert.NotContains(t, err.Error(), password)
}

// The starting line names the build, which a test binary leaves at "dev".
// It is logged before the server connects, so an unreachable database still
// shows it.
func TestStartingLineNamesTheBuild(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close()) // nothing listens there now
	vars, _ := serveEnv(t, fmt.Sprintf("postgres://gray_app@%s/gray?sslmode=disable&connect_timeout=2", addr))
	testlog.Keep(t)

	var out bytes.Buffer
	require.Equal(t, 1, runServe(context.Background(), env(vars), &out,
		serveOptions{listen: noListen(t), retry: instantRetry(&fakeClock{})}))
	var starting map[string]any
	for _, line := range jsonLines(t, out.String()) {
		if line["msg"] == "starting" {
			starting = line
		}
	}
	require.NotNil(t, starting, out.String())
	assert.Equal(t, "dev", starting["build"])
	assert.Contains(t, out.String(), "cannot reach the database")
}

// A refusal to start that is Postgres's is logged by its SQLSTATE, never by
// its message (design 5.1): here the database refuses gray_app's password,
// which start-up never tries again.
func TestARefusalToStartLogsNoPostgresMessage(t *testing.T) {
	tdb := testdb.Fresh(t)
	u, err := url.Parse(tdb.AppURL)
	require.NoError(t, err)
	wrong := marker(t, "wrong")
	u.User = url.UserPassword(u.User.Username(), wrong)
	vars, _ := serveEnv(t, u.String())
	testlog.Keep(t)

	var out bytes.Buffer
	require.Equal(t, 1, runServe(context.Background(), env(vars), &out, serveOptions{listen: noListen(t), retry: noRetry(t)}))
	assert.NotContains(t, out.String(), `"level":"WARN"`)
	var stopped map[string]any
	for _, line := range jsonLines(t, out.String()) {
		if line["msg"] == "the server stopped" {
			stopped = line
		}
	}
	require.NotNil(t, stopped, out.String())
	assert.Equal(t, "28P01", stopped["sqlstate"], out.String())
	assert.NotContains(t, out.String(), "password authentication failed", "Postgres's message was logged")
	assert.NotContains(t, out.String(), wrong)
}

// The real stack check passes here, as it must wherever the tests run.
func TestTheStackCheckPassesHere(t *testing.T) {
	tdb := testdb.Fresh(t)
	cfg := serveConfig(t, tdb.AppURL)
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan net.Addr, 1)
	done := make(chan error, 1)
	go func() { done <- serve(ctx, quietLogger(), cfg, serveOptions{ready: func(a net.Addr) { ready <- a }}) }()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("serve stopped: %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("serve never listened")
	}
	cancel()
	require.NoError(t, <-done)
}

// Against a healthy database, serve listens on HOST:PORT, answers, and on
// cancellation stops accepting, lets a request in flight finish, and
// returns.
func TestServeServesAndDrains(t *testing.T) {
	tdb := testdb.Fresh(t)
	idp := idptest.New(t)
	cfg := serveConfig(t, tdb.AppURL)
	idp.Configure(&cfg)
	var logs testlog.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan net.Addr, 1)
	done := make(chan error, 1)
	go func() { done <- serve(ctx, logger, cfg, serveOptions{ready: func(a net.Addr) { ready <- a }}) }()
	var addr net.Addr
	select {
	case addr = <-ready:
	case err := <-done:
		t.Fatalf("serve stopped: %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("serve never listened")
	}
	base := "http://" + addr.String()
	assert.True(t, strings.HasPrefix(addr.String(), "127.0.0.1:"))

	resp, err := http.Get(base + "/api/live")
	require.NoError(t, err)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.JSONEq(t, `{"status":"ok"}`, string(body))

	// A request in flight: a filter waiting on a lock the owner holds, for
	// up to its two-second timeout.
	lock, err := tdb.Owner.Begin(context.Background())
	require.NoError(t, err)
	defer func() { _ = lock.Rollback(context.Background()) }()
	_, err = lock.Exec(context.Background(), `LOCK TABLE gray.labels IN ACCESS EXCLUSIVE MODE`)
	require.NoError(t, err)
	req, err := http.NewRequest(http.MethodGet, base+"/api/v1/tasks?where=true", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+idp.BearerToken(idptest.NewSub(), "gray:read"))
	inFlight := make(chan *http.Response, 1)
	go func() {
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Errorf("the request in flight failed: %v", err)
			inFlight <- nil
			return
		}
		inFlight <- r
	}()
	waitForAWaitOn(t, tdb, backendOf(t, lock), "the request never reached its filter")

	cancel()
	// It stops accepting at once...
	require.Eventually(t, func() bool {
		c, err := net.DialTimeout("tcp", addr.String(), 100*time.Millisecond)
		if err == nil {
			c.Close()
		}
		return err != nil
	}, 5*time.Second, 20*time.Millisecond, "the server kept accepting connections")
	// ...while the request in flight is answered...
	r := <-inFlight
	require.NotNil(t, r)
	answer, _ := io.ReadAll(r.Body)
	r.Body.Close()
	assert.Contains(t, []int{http.StatusOK, http.StatusBadRequest}, r.StatusCode, "%s", answer)
	assert.Contains(t, string(answer), "took too long", "the filter's own timeout ended it, not the shutdown")
	// ...and then serve returns.
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(drainTimeout + 5*time.Second):
		t.Fatal("serve did not return")
	}
	assert.Contains(t, logs.String(), "shutting down")
	assert.NotContains(t, logs.String(), "gray_app:")
}

// The HTTP server bounds every slow client.
func TestTheHTTPServerHasEveryLimit(t *testing.T) {
	srv := newHTTPServer(http.NotFoundHandler(), quietLogger())
	assert.Equal(t, 5*time.Second, srv.ReadHeaderTimeout)
	assert.Equal(t, 30*time.Second, srv.ReadTimeout)
	assert.Equal(t, 45*time.Second, srv.WriteTimeout)
	assert.Equal(t, 2*time.Minute, srv.IdleTimeout)
	assert.Equal(t, 64<<10, srv.MaxHeaderBytes)
	assert.NotNil(t, srv.ErrorLog)
	assert.Equal(t, 20*time.Second, drainTimeout)
}

// DATABASE_MAX_CONNS's minimum is the filter limiter's total, read from
// internal/ops's source, plus four for every other request: so the two
// cannot drift apart.
func TestMinDatabaseMaxConnsCoversTheFilterLimiter(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "../../internal/ops/limiter.go", nil, 0)
	require.NoError(t, err)
	total := -1
	ast.Inspect(f, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		for i, name := range spec.Names {
			if name.Name == "maxFiltersTotal" {
				lit, ok := spec.Values[i].(*ast.BasicLit)
				require.True(t, ok, "maxFiltersTotal is not a literal")
				total, err = strconv.Atoi(lit.Value)
				require.NoError(t, err)
			}
		}
		return true
	})
	require.Equal(t, 4, total, "internal/ops's limiter changed; recheck the pool's minimum")
	assert.Equal(t, total+4, config.MinDatabaseMaxConns)
	assert.GreaterOrEqual(t, config.DefaultDatabaseMaxConns, config.MinDatabaseMaxConns)
}

// listenAnywhere listens on a loopback port the system chooses, whatever
// HOST and PORT say.
func listenAnywhere(string, string) (net.Listener, error) { return net.Listen("tcp", "127.0.0.1:0") }

// serveEnv is the environment of a server over databaseURL, with a stub
// identity, and a bearer token for it.
func serveEnv(t *testing.T, databaseURL string) (map[string]string, string) {
	t.Helper()
	idp := idptest.New(t)
	var cfg config.Config
	idp.Configure(&cfg)
	return map[string]string{
		"DATABASE_URL": databaseURL, "IDP_BASE_URL": cfg.IDPBaseURL, "IDP_PUBLIC_URL": cfg.IDPPublicURL,
		"IDP_AUDIENCE": cfg.IDPAudience, "API_RESOURCE_URL": cfg.APIResourceURL, "APP_BASE_URL": "https://gray.test",
		"SHUTDOWN_DELAY": "0",
	}, idp.BearerToken(idptest.NewSub(), "gray:read gray:write")
}

// startServe runs the serve command with vars until the test ends, and
// returns its base URL, what it logs, and a stop function that returns its
// exit code.
func startServe(t *testing.T, vars map[string]string, opts serveOptions) (string, *testlog.Buffer, func() int) {
	t.Helper()
	testlog.Keep(t)
	var logs testlog.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan net.Addr, 1)
	opts.listen, opts.ready = listenAnywhere, func(a net.Addr) { ready <- a }
	code := make(chan int, 1)
	go func() { code <- runServe(ctx, env(vars), &logs, opts) }()
	select {
	case addr := <-ready:
		stopped := false
		var exit int
		stop := func() int {
			if !stopped {
				cancel()
				exit, stopped = <-code, true
			}
			return exit
		}
		t.Cleanup(func() { stop() })
		return "http://" + addr.String(), &logs, stop
	case c := <-code:
		cancel()
		t.Fatalf("serve exited %d: %s", c, logs.String())
	case <-time.After(30 * time.Second):
		cancel()
		t.Fatal("serve never listened")
	}
	return "", nil, nil
}

// jsonLines decodes the server's JSON log lines.
func jsonLines(t *testing.T, logs string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, raw := range strings.Split(strings.TrimSpace(logs), "\n") {
		var line map[string]any
		require.NoError(t, json.Unmarshal([]byte(raw), &line), raw)
		out = append(out, line)
	}
	return out
}

// Every line logged for a request carries its id, including a database
// error's line from internal/ops, so the two can be matched.
func TestLogLinesCarryTheRequestID(t *testing.T) {
	tdb := testdb.Fresh(t)
	vars, token := serveEnv(t, tdb.AppURL)
	base, logs, stop := startServe(t, vars, serveOptions{})

	// A privilege gray_app should have, revoked in this database only: the
	// next read of projects is a database error the server logs.
	_, err := tdb.Owner.Exec(context.Background(), `REVOKE SELECT ON gray.projects FROM gray_app`)
	require.NoError(t, err)
	req, err := http.NewRequest(http.MethodGet, base+"/api/v1/projects", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	id := resp.Header.Get("X-Request-Id")
	require.NotEmpty(t, id)
	require.Equal(t, 0, stop())

	var access, dbErr map[string]any
	for _, line := range jsonLines(t, logs.String()) {
		switch {
		case line["msg"] == "http request" && line["path"] == "/api/v1/projects":
			access = line
		case line["msg"] == "ops: database error":
			dbErr = line
		}
	}
	require.NotNil(t, access, logs.String())
	require.NotNil(t, dbErr, logs.String())
	assert.Equal(t, id, access["request_id"])
	assert.Equal(t, id, dbErr["request_id"], "the error line names the request")
	assert.NotContains(t, logs.String(), token)
}

// SHUTDOWN_DELAY: unset is 5 s; a Go duration from 0 to 60 s; anything
// else refuses the start, naming the variable.
func TestShutdownDelayFromTheEnvironment(t *testing.T) {
	for value, want := range map[string]time.Duration{"": 5 * time.Second, "0": 0, "0s": 0, "1500ms": 1500 * time.Millisecond,
		" 10s ": 10 * time.Second, "60s": time.Minute} {
		got, err := shutdownDelayFrom(env(map[string]string{"SHUTDOWN_DELAY": value}))
		require.NoError(t, err, value)
		assert.Equal(t, want, got, value)
	}
	for _, value := range []string{"5", "abc", "-1s", "61s", "1h"} {
		_, err := shutdownDelayFrom(env(map[string]string{"SHUTDOWN_DELAY": value}))
		require.Error(t, err, value)
		assert.Contains(t, err.Error(), "SHUTDOWN_DELAY")
	}

	var out bytes.Buffer
	vars, _ := serveEnv(t, "postgres://gray_app:pw@127.0.0.1:1/gray?sslmode=disable")
	vars["SHUTDOWN_DELAY"] = "forever"
	assert.Equal(t, 1, runServe(context.Background(), env(vars), &out, serveOptions{listen: noListen(t)}))
	assert.Contains(t, out.String(), "SHUTDOWN_DELAY")
}

// On shutdown the server first goes on serving for the delay, as before,
// while the platform takes it out of rotation: live answers 200 and
// requests are still served; only then does it stop accepting and drain.
func TestShutdownServesThroughTheDelayFirst(t *testing.T) {
	tdb := testdb.Fresh(t)
	cfg := serveConfig(t, tdb.AppURL)
	const delay = 1500 * time.Millisecond
	var logs testlog.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan net.Addr, 1)
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, logger, cfg, serveOptions{shutdownDelay: delay, ready: func(a net.Addr) { ready <- a }})
	}()
	var base string
	select {
	case a := <-ready:
		base = "http://" + a.String()
	case err := <-done:
		t.Fatalf("serve stopped: %v", err)
	}
	status := func(p string) int {
		resp, err := http.Get(base + p)
		if err != nil {
			return -1
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	require.Equal(t, http.StatusOK, status("/api/live"))

	stopping := time.Now()
	cancel()
	require.Eventually(t, func() bool { return strings.Contains(logs.String(), "shutting down: still serving") },
		500*time.Millisecond, 10*time.Millisecond, "the delay never began")
	assert.Equal(t, http.StatusOK, status("/api/live"), "live during the delay")
	assert.Equal(t, http.StatusOK, status("/api/v1/config"), "still serving during the delay")

	require.NoError(t, <-done)
	assert.GreaterOrEqual(t, time.Since(stopping), delay, "the delay came before the drain")
	assert.Equal(t, -1, status("/api/live"), "stopped")
}

// gray_app's connections to tdb's database, as the owner sees them.
// backendOf is the backend process id of tx, an open transaction.
func backendOf(t *testing.T, tx pgx.Tx) int {
	t.Helper()
	var pid int
	require.NoError(t, tx.QueryRow(context.Background(), `SELECT pg_backend_pid()`).Scan(&pid))
	return pid
}

// waitForAWaitOn waits until a backend waits on a lock that the backend
// holder holds, failing the test after 10 seconds with msg. It counts only
// the waits holder causes, not every lock wait in the cluster, which
// another test's could be.
func waitForAWaitOn(t *testing.T, tdb *testdb.DB, holder int, msg string) {
	t.Helper()
	require.Eventually(t, func() bool {
		var waiting int
		err := tdb.Owner.QueryRow(context.Background(),
			`SELECT count(*) FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid))`, holder).Scan(&waiting)
		return err == nil && waiting > 0
	}, 10*time.Second, 10*time.Millisecond, msg)
}

func appBackends(t *testing.T, tdb *testdb.DB) int {
	t.Helper()
	var n int
	require.NoError(t, tdb.Owner.QueryRow(context.Background(), `
		SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND usename = 'gray_app'`).Scan(&n))
	return n
}

// A second SIGTERM or SIGINT, during the shutdown delay or during the
// drain, stops the server at once: serve closes the connections and the
// pool and returns an error, so the process exits non-zero, rather than
// swallowing the signal and waiting out the delay and the drain.
func TestASecondSignalStopsAtOnce(t *testing.T) {
	for _, phase := range []string{"delay", "drain"} {
		t.Run(phase, func(t *testing.T) {
			tdb := testdb.Fresh(t)
			idp := idptest.New(t)
			cfg := serveConfig(t, tdb.AppURL)
			idp.Configure(&cfg)
			before := appBackends(t, tdb)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			abort := make(chan struct{})
			ready := make(chan net.Addr, 1)
			done := make(chan error, 1)
			opts := serveOptions{abort: abort, ready: func(a net.Addr) { ready <- a }}
			if phase == "delay" {
				opts.shutdownDelay = time.Minute
			}
			go func() { done <- serve(ctx, quietLogger(), cfg, opts) }()
			var base string
			select {
			case a := <-ready:
				base = "http://" + a.String()
			case err := <-done:
				t.Fatalf("serve stopped: %v", err)
			}

			if phase == "drain" {
				// A request in flight that would take five seconds: a task
				// read waiting on a lock the owner holds until the lock
				// timeout ends it.
				token := idp.BearerToken(idptest.NewSub(), "gray:read gray:write")
				req, err := http.NewRequest(http.MethodPost, base+"/api/v1/tasks", strings.NewReader(`{"title":"t"}`))
				require.NoError(t, err)
				req.Header.Set("Authorization", "Bearer "+token)
				req.Header.Set("Content-Type", "application/json")
				resp, err := http.DefaultClient.Do(req)
				require.NoError(t, err)
				var task struct {
					ID string `json:"id"`
				}
				require.NoError(t, json.NewDecoder(resp.Body).Decode(&task))
				resp.Body.Close()
				lock, err := tdb.Owner.Begin(context.Background())
				require.NoError(t, err)
				defer func() { _ = lock.Rollback(context.Background()) }()
				_, err = lock.Exec(context.Background(), `LOCK TABLE gray.task_labels IN ACCESS EXCLUSIVE MODE`)
				require.NoError(t, err)
				read, err := http.NewRequest(http.MethodGet, base+"/api/v1/tasks/"+task.ID, nil)
				require.NoError(t, err)
				read.Header.Set("Authorization", "Bearer "+token)
				go func() {
					if r, err := http.DefaultClient.Do(read); err == nil {
						r.Body.Close()
					}
				}()
				waitForAWaitOn(t, tdb, backendOf(t, lock), "the request never waited on the lock")
			}

			cancel()
			time.Sleep(300 * time.Millisecond)
			select {
			case err := <-done:
				t.Fatalf("serve returned on the first signal: %v", err)
			default:
			}
			aborted := time.Now()
			close(abort)
			select {
			case err := <-done:
				require.Error(t, err)
				assert.Contains(t, err.Error(), "second signal")
			case <-time.After(10 * time.Second):
				t.Fatal("serve did not return on the second signal")
			}
			assert.Less(t, time.Since(aborted), 3*time.Second, "serve waited out the %s", phase)
			// The pool is closed: gray_app holds no more connections than
			// before the server started.
			require.Eventually(t, func() bool { return appBackends(t, tdb) <= before },
				3*time.Second, 20*time.Millisecond, "the server's connections outlived it")
		})
	}
}
