package main

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/testdb"
	"github.com/eswan18/gray/api/internal/testlog"
)

// Start-up waits out a database it cannot reach yet (server design 5.3,
// "Reaching the database"). No test here sleeps: each runs production's
// retry on a fake clock, whose sleep moves its time on at once, and makes
// the database unreachable by something that always fails so.

// hang bounds a wait only a bug reaches.
const hang = time.Minute

// fakeClock is a db.Retry's clock that sleeps by moving its time on at
// once, then calling onSleep, if set, with the number of sleeps so far.
type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	sleeps  int
	onSleep func(n int)
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.sleeps++
	n, hook := c.sleeps, c.onSleep
	c.mu.Unlock()
	if hook != nil {
		hook(n)
	}
	return ctx.Err()
}

func (c *fakeClock) Sleeps() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sleeps
}

// instantRetry is production's start-up retry on clock.
func instantRetry(clock *fakeClock) *db.Retry {
	r := startupRetry()
	r.Now, r.Sleep = clock.Now, clock.Sleep
	return &r
}

// noRetry is production's start-up retry on a clock that fails t if it is
// asked to wait: for a refusal that must come at once.
func noRetry(t *testing.T) *db.Retry {
	return instantRetry(&fakeClock{onSleep: func(int) { t.Error("start-up tried again") }})
}

// The numbers production uses, and that they fit: reaching the database
// leaves the schema safety check at least 10 s of the start-up timeout,
// which the start-up probe outlasts (internal/deploytest's TestBaseProbes).
func TestTheStartupRetryIsProductions(t *testing.T) {
	assert.Equal(t, db.Retry{Budget: 35 * time.Second, AttemptTimeout: 10 * time.Second,
		FirstWait: 250 * time.Millisecond, MaxWait: 2 * time.Second}, startupRetry())
	assert.Equal(t, 45*time.Second, startupTimeout)
	assert.LessOrEqual(t, startupRetry().Budget+10*time.Second, startupTimeout)
}

// listenSpy is serveOptions' listen and ready for a test that must know
// whether serve has listened yet.
type listenSpy struct {
	listened atomic.Bool
	ready    chan net.Addr
}

func newListenSpy() *listenSpy { return &listenSpy{ready: make(chan net.Addr, 1)} }

func (s *listenSpy) listen(network, address string) (net.Listener, error) {
	s.listened.Store(true)
	return net.Listen("tcp", "127.0.0.1:0")
}

func (s *listenSpy) readyFunc(a net.Addr) { s.ready <- a }

// A database refused for three attempts, as a host name the cluster's DNS
// cannot resolve yet or a host not yet routed is: serve waits it out, logs
// each attempt as a warning and the wait at INFO, never an error, and
// listens only once it reached the database and its checks passed. Until
// then nothing listens, so nothing answers /api/live.
func TestServeWaitsOutADatabaseItCannotReachYet(t *testing.T) {
	tdb := testdb.Fresh(t)
	host := testdb.NewLateHost(t, tdb.AppURL)
	cfg := serveConfig(t, host.URL(tdb.AppURL))
	spy := newListenSpy()
	clock := &fakeClock{}
	clock.onSleep = func(n int) {
		assert.False(t, spy.listened.Load(), "listened before the database was reached")
		if n == 3 {
			host.Open(t)
		}
	}
	var logs testlog.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, logger, cfg, serveOptions{listen: spy.listen, ready: spy.readyFunc, retry: instantRetry(clock)})
	}()
	var addr net.Addr
	select {
	case addr = <-spy.ready:
	case err := <-done:
		t.Fatalf("serve stopped: %v", err)
	case <-time.After(hang):
		t.Fatal("serve never listened")
	}
	resp, err := http.Get("http://" + addr.String() + "/api/live")
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	cancel()
	require.NoError(t, <-done)

	lines := jsonLines(t, logs.String())
	var msgs []string
	for _, l := range lines {
		assert.NotEqual(t, "ERROR", l["level"], "%v", l)
		if l["level"] == "WARN" {
			msgs = append(msgs, fmt.Sprintf("WARN %v %v", l["msg"], l["attempt"]))
			assert.Contains(t, l["error"], "connection refused")
		} else if l["msg"] == "reached the database after retrying" || l["msg"] == "listening" {
			msgs = append(msgs, fmt.Sprintf("%v %v", l["level"], l["msg"]))
		}
	}
	assert.Equal(t, []string{
		"WARN cannot reach the database yet; trying again 1",
		"WARN cannot reach the database yet; trying again 2",
		"WARN cannot reach the database yet; trying again 3",
		"INFO reached the database after retrying",
		"INFO listening",
	}, msgs)
}

// While Neon wakes a suspended compute, its proxy holds the connection:
// serve waits on it, listening on nothing, and listens once it is answered.
func TestServeDoesNotListenWhileTheDatabaseWakes(t *testing.T) {
	tdb := testdb.Fresh(t)
	proxy := testdb.NewProxy(t, tdb.AppURL)
	proxy.Sleep()
	cfg := serveConfig(t, proxy.URL(tdb.AppURL))
	spy := newListenSpy()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, quietLogger(), cfg, serveOptions{listen: spy.listen, ready: spy.readyFunc, retry: instantRetry(&fakeClock{})})
	}()
	proxy.WaitFor(t, hang, "a connection held", func(s testdb.ProxyStats) bool { return s.Held >= 1 })
	assert.False(t, spy.listened.Load(), "listened while the database was waking")
	proxy.Wake()
	select {
	case <-spy.ready:
	case err := <-done:
		t.Fatalf("serve stopped: %v", err)
	case <-time.After(hang):
		t.Fatal("serve never listened")
	}
	cancel()
	require.NoError(t, <-done)
}

// A database out of reach for the whole budget: serve refuses, logging a
// warning for each attempt it tried again, with its number and pgx's error,
// which names the host, the user and the database but never the password,
// and one error, the refusal, saying how many attempts it made.
func TestAnUnreachableDatabaseIsOneErrorAfterItsWarnings(t *testing.T) {
	password := marker(t, "pw")
	vars, _ := serveEnv(t, fmt.Sprintf("postgres://gray_app:%s@%s/gray?sslmode=disable", password, closedAddr(t)))
	testlog.Keep(t)

	var out bytes.Buffer
	clock := &fakeClock{}
	require.Equal(t, 1, runServe(context.Background(), env(vars), &out,
		serveOptions{listen: noListen(t), retry: instantRetry(clock)}))
	assert.NotContains(t, out.String(), password)

	var warns, errs []map[string]any
	for _, l := range jsonLines(t, out.String()) {
		switch l["level"] {
		case "WARN":
			warns = append(warns, l)
		case "ERROR":
			errs = append(errs, l)
		}
	}
	require.Len(t, warns, 19, out.String())
	for i, w := range warns {
		assert.Equal(t, "cannot reach the database yet; trying again", w["msg"])
		assert.EqualValues(t, i+1, w["attempt"])
		assert.Contains(t, w["error"], "failed to connect to `user=gray_app database=gray`")
		assert.Contains(t, w["error"], "connection refused")
	}
	require.Len(t, errs, 1, out.String())
	assert.Equal(t, "the server stopped", errs[0]["msg"])
	assert.Contains(t, errs[0]["error"], "refusing to start: cannot reach the database: gave up after 20 attempts over 33.75s: ")
	assert.Equal(t, 19, clock.Sleeps())
}

// Stopped while it waits to try again, serve stops at once, having
// listened on nothing.
func TestServeStopsAtOnceWhenStoppedWhileWaiting(t *testing.T) {
	cfg := serveConfig(t, "postgres://gray_app:unused@"+closedAddr(t)+"/gray?sslmode=disable")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clock := &fakeClock{onSleep: func(int) { cancel() }}
	err := serve(ctx, quietLogger(), cfg, serveOptions{listen: noListen(t), retry: instantRetry(clock)})
	require.ErrorIs(t, err, context.Canceled)
	assert.ErrorContains(t, err, "refusing to start: cannot reach the database: stopped waiting to try again after 1 attempts")
	assert.Equal(t, 1, clock.Sleeps())
}

// closedAddr is a local address nothing listens on.
func closedAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	return addr
}

// noDNS is a resolver whose servers cannot be dialled, as the cluster's DNS
// could not be in a new pod's first moments: the standard library's own,
// so its error is the *net.DNSError a real lookup gives.
var noDNS = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
	return nil, &net.OpError{Op: "dial", Net: network, Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
}}

// The incident's own shape: the database's host name does not resolve for
// the first attempts, then does. The database check waits it out, and its
// warnings name the lookup that failed.
func TestTheDatabaseCheckWaitsOutAHostNameThatDoesNotResolveYet(t *testing.T) {
	tdb := testdb.Fresh(t)
	u, err := url.Parse(tdb.AppURL)
	require.NoError(t, err)
	realHost := u.Hostname()
	u.Host = net.JoinHostPort("db.gray.test", u.Port())
	var resolves atomic.Bool
	cfg, err := pgxpool.ParseConfig(u.String())
	require.NoError(t, err)
	cfg.ConnConfig.LookupFunc = func(ctx context.Context, host string) ([]string, error) {
		if !resolves.Load() {
			return noDNS.LookupHost(ctx, host)
		}
		return net.DefaultResolver.LookupHost(ctx, realHost)
	}
	pgxPool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	require.NoError(t, err)
	pool := db.FromPgxPool(pgxPool)
	t.Cleanup(pool.Close)

	clock := &fakeClock{onSleep: func(n int) {
		if n == 2 {
			resolves.Store(true)
		}
	}}
	var logs testlog.Buffer
	require.NoError(t, checkDatabase(context.Background(), slog.New(slog.NewJSONHandler(&logs, nil)), pool, instantRetry(clock)))
	assert.Equal(t, 2, strings.Count(logs.String(), `"level":"WARN"`), logs.String())
	assert.Equal(t, 2, strings.Count(logs.String(), "lookup db.gray.test"), logs.String())
	assert.Contains(t, logs.String(), `"msg":"reached the database after retrying"`)
}

// The migrate command reaches the database as serve does: a database it
// cannot reach yet is waited out, each attempt a warning, and then migrated.
func TestMigrateWaitsOutADatabaseItCannotReachYet(t *testing.T) {
	tdb := testdb.Unmigrated(t)
	host := testdb.NewLateHost(t, tdb.OwnerURL)
	clock := &fakeClock{onSleep: func(n int) {
		if n == 2 {
			host.Open(t)
		}
	}}
	logger, logs := bufferLogger()
	code := runMigrate(context.Background(), logger, host.URL(tdb.OwnerURL), time.Minute, migrateUp(logger, *instantRetry(clock)))
	assert.Equal(t, 0, code, logs.String())
	assert.Equal(t, 2, strings.Count(logs.String(), "level=WARN"), logs.String())
	assert.Equal(t, 0, strings.Count(logs.String(), "level=ERROR"), logs.String())
	assert.Contains(t, logs.String(), "database is up to date")
	password, _ := mustURL(t, tdb.OwnerURL).User.Password()
	assert.NotContains(t, logs.String(), password)
}

// A database the migrate command cannot reach at all: it gives up within
// the budget, with one error after its warnings, never the password.
func TestMigrateGivesUpOnAnUnreachableDatabase(t *testing.T) {
	password := marker(t, "pw")
	logger, logs := bufferLogger()
	clock := &fakeClock{}
	code := runMigrate(context.Background(), logger,
		fmt.Sprintf("postgres://gray_owner:%s@%s/gray?sslmode=disable", password, closedAddr(t)),
		time.Minute, migrateUp(logger, *instantRetry(clock)))
	assert.Equal(t, 1, code)
	assert.Equal(t, 19, strings.Count(logs.String(), "level=WARN"), logs.String())
	assert.Equal(t, 1, strings.Count(logs.String(), "level=ERROR"), logs.String())
	assert.Contains(t, logs.String(), "migrate: reach the database: gave up after 20 attempts over 33.75s")
	assert.NotContains(t, logs.String(), password)
}

// A refused password is never tried again by the migrate command: a retry
// would only delay the refusal, and could lock the owner's account.
func TestMigrateDoesNotTryARefusedPasswordAgain(t *testing.T) {
	tdb := testdb.Unmigrated(t)
	u := mustURL(t, tdb.OwnerURL)
	wrong := marker(t, "wrong")
	u.User = url.UserPassword(u.User.Username(), wrong)
	logger, logs := bufferLogger()
	code := runMigrate(context.Background(), logger, u.String(), time.Minute, migrateUp(logger, *noRetry(t)))
	assert.Equal(t, 1, code)
	assert.Contains(t, logs.String(), "sqlstate=28P01")
	assert.NotContains(t, logs.String(), "level=WARN")
	assert.NotContains(t, logs.String(), wrong)
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	require.NoError(t, err)
	return u
}
