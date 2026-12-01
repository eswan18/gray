package main

import (
	"bytes"
	"context"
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
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/internal/testdb"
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
// nil, having checked that nothing listened.
func refused(t *testing.T, cfg config.Config, opts serveOptions) error {
	t.Helper()
	opts.listen = noListen(t)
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

// A database that cannot be reached refuses the start, and the error does
// not hold the password.
func TestServeRefusesAnUnreachableDatabase(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	const password = "pw-recognisable-7f3a"
	cfg := serveConfig(t, fmt.Sprintf("postgres://gray_app:%s@%s/gray?sslmode=disable", password, addr))
	err = refused(t, cfg, serveOptions{})
	assert.Contains(t, err.Error(), "cannot reach the database")
	assert.NotContains(t, err.Error(), password)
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
	var logs syncBuffer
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

	resp, err := http.Get(base + "/api/health")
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
	require.Eventually(t, func() bool {
		var waiting int
		err := tdb.Owner.QueryRow(context.Background(), `SELECT count(*) FROM pg_locks WHERE NOT granted`).Scan(&waiting)
		return err == nil && waiting > 0
	}, 10*time.Second, 10*time.Millisecond, "the request never reached its filter")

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

// syncBuffer is a bytes.Buffer safe for the server's goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
