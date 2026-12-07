package db_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/testdb"
	"github.com/eswan18/gray/api/internal/testlog"
)

// Reaching the database at start-up (server design 5.3, "Reaching the
// database"): what counts as not reaching it, and how Retry tries again.
// No test here sleeps or races a time limit: Retry's clock is a fake one,
// and a failure to reach the database is made by something that always
// fails so (a closed port, a resolver with no server, a proxy that is never
// woken).

// refusedErr is the error pgx gives for a port nothing listens on, as
// pgx's own connection errors give it.
func refusedErr() error {
	return fmt.Errorf("db: ping: %w", errors.Join(
		fmt.Errorf("dial error: %w", &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)})))
}

func TestUnreachableIsOnlyFailingToReachTheDatabase(t *testing.T) {
	t.Parallel()
	dnsErr := &net.DNSError{Err: "no such host", Name: "db.gray.test", IsNotFound: true}
	syscallErr := func(errno syscall.Errno) error {
		return &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", errno)}
	}
	certErr := &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}
	authErr := &pgconn.PgError{Code: "28P01", Message: "password authentication failed for user \"gray_app\""}
	for _, c := range []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"a host name that does not resolve", dnsErr, true},
		{"a resolver that cannot be reached", &net.DNSError{Err: "dial udp: connection refused", Name: "h", IsTemporary: true}, true},
		{"a lookup that timed out", &net.DNSError{Err: "i/o timeout", Name: "h", IsTimeout: true}, true},
		{"a connection refused", refusedErr(), true},
		{"a connection reset", syscallErr(syscall.ECONNRESET), true},
		{"no route to the network", syscallErr(syscall.ENETUNREACH), true},
		{"no route to the host", syscallErr(syscall.EHOSTUNREACH), true},
		{"a connect timeout", &net.OpError{Op: "dial", Net: "tcp", Err: timeoutErr{}}, true},
		{"a deadline that passed waiting", fmt.Errorf("db: ping: %w", context.DeadlineExceeded), true},
		{"every address pgx tried out of reach", errors.Join(dnsErr, refusedErr()), true},

		{"a cancellation", context.Canceled, false},
		{"a cancellation beside a refusal", errors.Join(context.Canceled, refusedErr()), false},
		{"a refused password", authErr, false},
		{"a refused password beside a refusal", errors.Join(refusedErr(), fmt.Errorf("x: %w", authErr)), false},
		{"any error Postgres or its proxy sent", &pgconn.PgError{Code: "XX000", Message: "Couldn't connect to compute node"}, false},
		{"a certificate that does not verify", fmt.Errorf("write failed: %w", certErr), false},
		{"a certificate failure beside a refusal", errors.Join(refusedErr(), certErr), false},
		{"a TLS alert", tls.AlertError(42), false},
		{"a server that refuses TLS", errors.New("server refused TLS connection"), false},
		{"a connection closed mid-start", fmt.Errorf("failed to receive message: %w", io.ErrUnexpectedEOF), false},
		{"a broken pipe", syscallErr(syscall.EPIPE), false},
		{"anything else", errors.New("something else"), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, db.Unreachable(c.err), "%v", c.err)
		})
	}
}

type timeoutErr struct{}

func (timeoutErr) Error() string   { return "i/o timeout" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

// pingErr is the error of one ping through a pool on databaseURL, as change
// leaves the pool's configuration, bounded by hang.
func pingErr(t *testing.T, databaseURL string, change func(*pgxpool.Config)) error {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(databaseURL)
	require.NoError(t, err)
	if change != nil {
		change(cfg)
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	require.NoError(t, err)
	defer pool.Close()
	ctx, cancel := context.WithTimeout(context.Background(), hang)
	defer cancel()
	return db.FromPgxPool(pool).Ping(ctx)
}

// noDNS is a resolver whose servers cannot be dialled, as the cluster's
// DNS could not be in a new pod's first moments: the standard library's
// own resolver, so its error is the *net.DNSError a real lookup gives.
var noDNS = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
	return nil, &net.OpError{Op: "dial", Net: network, Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
}}

// closedAddr is a local address nothing listens on.
func closedAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	return addr
}

// serveEach accepts connections on a new local listener until the test
// ends, handing each to handle, and returns its address.
func serveEach(t *testing.T, handle func(net.Conn)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				handle(c)
			}()
		}
	}()
	return ln.Addr().String()
}

// selfSigned is a certificate for 127.0.0.1 that no root trusts.
func selfSigned(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "127.0.0.1"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// The errors pgx itself gives, each made by something that always fails
// so: Unreachable holds of those that are the database out of reach, and of
// nothing else.
func TestUnreachableOnPgxsOwnErrors(t *testing.T) {
	t.Parallel()
	const user = "postgres://gray_app:unused@"

	t.Run("a host name the cluster's DNS cannot resolve", func(t *testing.T) {
		t.Parallel()
		err := pingErr(t, user+"db.gray.test:5432/gray?sslmode=disable",
			func(c *pgxpool.Config) { c.ConnConfig.LookupFunc = noDNS.LookupHost })
		var dnsErr *net.DNSError
		require.ErrorAs(t, err, &dnsErr)
		assert.True(t, db.Unreachable(err), "%v", err)
	})
	t.Run("a connection refused, in each of sslmode=prefer's two tries", func(t *testing.T) {
		t.Parallel()
		err := pingErr(t, user+closedAddr(t)+"/gray", nil)
		require.ErrorIs(t, err, syscall.ECONNREFUSED)
		assert.True(t, db.Unreachable(err), "%v", err)
	})
	t.Run("a connection reset", func(t *testing.T) {
		t.Parallel()
		addr := serveEach(t, func(c net.Conn) {
			_, _ = io.ReadFull(c, make([]byte, 8))
			_ = c.(*net.TCPConn).SetLinger(0) // so Close sends a reset
		})
		err := pingErr(t, user+addr+"/gray?sslmode=disable", nil)
		require.ErrorIs(t, err, syscall.ECONNRESET)
		assert.True(t, db.Unreachable(err), "%v", err)
	})
	t.Run("a certificate that does not verify", func(t *testing.T) {
		t.Parallel()
		cert := selfSigned(t)
		addr := serveEach(t, func(c net.Conn) {
			_, _ = io.ReadFull(c, make([]byte, 8)) // the SSLRequest
			_, _ = c.Write([]byte("S"))
			_ = tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}}).Handshake()
		})
		err := pingErr(t, user+addr+"/gray?sslmode=verify-full", nil)
		var certErr *tls.CertificateVerificationError
		require.ErrorAs(t, err, &certErr)
		assert.False(t, db.Unreachable(err), "%v", err)
	})
	t.Run("a server that closes the connection mid-start", func(t *testing.T) {
		t.Parallel()
		// It reads the whole startup message, so that closing sends no reset.
		addr := serveEach(t, func(c net.Conn) {
			size := make([]byte, 4)
			if _, err := io.ReadFull(c, size); err == nil {
				_, _ = io.ReadFull(c, make([]byte, int(binary.BigEndian.Uint32(size))-4))
			}
		})
		err := pingErr(t, user+addr+"/gray?sslmode=disable", nil)
		require.ErrorIs(t, err, io.ErrUnexpectedEOF)
		assert.False(t, db.Unreachable(err), "uncertain, so refused: %v", err)
	})
	t.Run("a cancellation", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		pool, err := db.Open(context.Background(), user+closedAddr(t)+"/gray?sslmode=disable")
		require.NoError(t, err)
		defer pool.Close()
		err = pool.Ping(ctx)
		require.ErrorIs(t, err, context.Canceled)
		assert.False(t, db.Unreachable(err), "%v", err)
	})
}

// A database waking from suspension that does not answer within the
// connect timeout, and a refused password, from a real Postgres.
func TestUnreachableOnPostgres(t *testing.T) {
	t.Parallel()
	tdb := testdb.Fresh(t)

	t.Run("a connection not made within its connect timeout", func(t *testing.T) {
		t.Parallel()
		proxy := testdb.NewProxy(t, tdb.AppURL)
		pool := throughProxy(t, tdb, proxy, 1)
		proxy.Sleep() // and never woken
		err := pool.Ping(context.Background())
		require.Error(t, err)
		assert.True(t, db.TimedOut(err), "%v", err)
		assert.True(t, db.Unreachable(err), "%v", err)
	})
	t.Run("a refused password", func(t *testing.T) {
		t.Parallel()
		u, err := url.Parse(tdb.AppURL)
		require.NoError(t, err)
		u.User = url.UserPassword(u.User.Username(), "not-"+marker(t))
		err = pingErr(t, u.String(), nil)
		v, ok := db.AsViolation(err)
		require.True(t, ok, "%v", err)
		assert.Equal(t, db.Other, v.Kind)
		assert.False(t, db.Unreachable(err), "%v", err)
	})
}

// marker is a random string, generated now.
func marker(t *testing.T) string {
	t.Helper()
	b := make([]byte, 8)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return fmt.Sprintf("%x", b)
}

// fakeClock is a Retry's clock that sleeps by moving its time on, at
// once, calling onSleep, if set, with the number of sleeps so far.
type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	waits   []time.Duration
	onSleep func(ctx context.Context, n int)
}

func newFakeClock() *fakeClock { return &fakeClock{now: time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.waits = append(c.waits, d)
	n, hook := len(c.waits), c.onSleep
	c.mu.Unlock()
	if hook != nil {
		hook(ctx, n)
	}
	return ctx.Err()
}

func (c *fakeClock) Waits() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration(nil), c.waits...)
}

// retryOn is the production's shape of Retry, on clock.
func retryOn(clock *fakeClock) db.Retry {
	return db.Retry{Budget: 35 * time.Second, AttemptTimeout: 10 * time.Second,
		FirstWait: 250 * time.Millisecond, MaxWait: 2 * time.Second, Now: clock.Now, Sleep: clock.Sleep}
}

// jsonLogger logs JSON lines, at every level, to the buffer it returns.
func jsonLogger() (*slog.Logger, *testlog.Buffer) {
	var buf testlog.Buffer
	return slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})), &buf
}

// logLines are the JSON lines in out.
func logLines(t *testing.T, out string) []map[string]any {
	t.Helper()
	var lines []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &m), line)
		lines = append(lines, m)
	}
	return lines
}

// atLevel are the lines of lines at level.
func atLevel(lines []map[string]any, level string) []map[string]any {
	var out []map[string]any
	for _, l := range lines {
		if l["level"] == level {
			out = append(out, l)
		}
	}
	return out
}

// failing is an attempt that fails with err its first n calls and then
// succeeds, counting its calls in *calls.
func failing(n int, err error, calls *int) func(context.Context) error {
	return func(context.Context) error {
		*calls++
		if *calls <= n {
			return err
		}
		return nil
	}
}

// A database out of reach for a few attempts: Reach tries again, waiting
// 250 ms, then twice as long each time up to 2 s; each failed attempt is a
// warning with its number and its error, and the success after them one
// line at INFO saying how long start-up waited. Nothing is logged as an
// error.
func TestReachTriesAgainWhileTheDatabaseCannotBeReached(t *testing.T) {
	t.Parallel()
	clock := newFakeClock()
	logger, logs := jsonLogger()
	calls := 0
	require.NoError(t, retryOn(clock).Reach(context.Background(), logger, failing(5, refusedErr(), &calls)))
	assert.Equal(t, 6, calls)
	assert.Equal(t, []time.Duration{250 * time.Millisecond, 500 * time.Millisecond, time.Second, 2 * time.Second, 2 * time.Second},
		clock.Waits())

	lines := logLines(t, logs.String())
	warns := atLevel(lines, "WARN")
	require.Len(t, warns, 5, logs.String())
	for i, w := range warns {
		assert.Equal(t, "cannot reach the database yet; trying again", w["msg"])
		assert.EqualValues(t, i+1, w["attempt"])
		assert.EqualValues(t, clock.Waits()[i], w["retry_in"])
		assert.Contains(t, w["error"], "connection refused")
	}
	infos := atLevel(lines, "INFO")
	require.Len(t, infos, 1, logs.String())
	assert.Equal(t, "reached the database after retrying", infos[0]["msg"])
	assert.EqualValues(t, 6, infos[0]["attempts"])
	assert.EqualValues(t, 5750*time.Millisecond, infos[0]["waited"])
	assert.Empty(t, atLevel(lines, "ERROR"))
}

// Reached at once, Reach logs nothing.
func TestReachLogsNothingWhenTheFirstAttemptSucceeds(t *testing.T) {
	t.Parallel()
	clock := newFakeClock()
	logger, logs := jsonLogger()
	calls := 0
	require.NoError(t, retryOn(clock).Reach(context.Background(), logger, failing(0, nil, &calls)))
	assert.Equal(t, 1, calls)
	assert.Empty(t, clock.Waits())
	assert.Empty(t, logs.String())
}

// A database out of reach for the whole budget: Reach starts no attempt
// whose wait would end past it, and gives up with the last attempt's error
// and how many it made over how long. It logs no error itself: the command
// that refuses to start does, once.
func TestReachGivesUpOnceTheBudgetIsSpent(t *testing.T) {
	t.Parallel()
	clock := newFakeClock()
	logger, logs := jsonLogger()
	calls := 0
	err := retryOn(clock).Reach(context.Background(), logger, failing(1000, refusedErr(), &calls))
	require.Error(t, err)
	// Attempts at 0, 0.25, 0.75, 1.75 and 3.75 s, then every 2 s to 33.75 s;
	// the next would start at 35.75 s.
	assert.Equal(t, 20, calls)
	assert.EqualError(t, err, "gave up after 20 attempts over 33.75s: "+refusedErr().Error())
	assert.ErrorIs(t, err, syscall.ECONNREFUSED)
	var total time.Duration
	for _, w := range clock.Waits() {
		total += w
	}
	assert.Equal(t, 33750*time.Millisecond, total)

	lines := logLines(t, logs.String())
	assert.Len(t, atLevel(lines, "WARN"), 19, "one for each attempt tried again")
	assert.Empty(t, atLevel(lines, "INFO"))
	assert.Empty(t, atLevel(lines, "ERROR"))
}

// What is not the database out of reach is never tried again: a refused
// password, which a retry only delays and could lock out; a certificate
// that does not verify; a connection closed mid-start, which is uncertain;
// and anything else. Reach returns it as it came, at once.
func TestReachDoesNotTryAgainWhatIsNotTheDatabaseOutOfReach(t *testing.T) {
	t.Parallel()
	for _, err := range []error{
		&pgconn.PgError{Code: "28P01", Message: "password authentication failed"},
		fmt.Errorf("write failed: %w", &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}),
		fmt.Errorf("failed to receive message: %w", io.ErrUnexpectedEOF),
		errors.New("refusing to start: rls: gray.comments"),
	} {
		t.Run(err.Error(), func(t *testing.T) {
			clock := newFakeClock()
			logger, logs := jsonLogger()
			calls := 0
			got := retryOn(clock).Reach(context.Background(), logger, failing(1000, err, &calls))
			assert.Same(t, err, got)
			assert.Equal(t, 1, calls)
			assert.Empty(t, clock.Waits())
			assert.Empty(t, logs.String())
		})
	}
}

// Each attempt has its own time limit, and none runs past the budget: the
// last is cut to what is left of it.
func TestEachAttemptHasItsOwnTimeLimit(t *testing.T) {
	t.Parallel()
	clock := newFakeClock()
	var limits []time.Duration
	attempt := func(ctx context.Context) error {
		deadline, ok := ctx.Deadline()
		require.True(t, ok, "an attempt with no deadline")
		limits = append(limits, time.Until(deadline))
		if len(limits) == 1 {
			clock.advance(34 * time.Second) // an attempt that took 34 s
		}
		return refusedErr()
	}
	err := retryOn(clock).Reach(context.Background(), slog.New(slog.DiscardHandler), attempt)
	require.Error(t, err)
	// At 0 s, at 34.25 s after a wait of 0.25 s, and at 34.75 s after one of
	// 0.5 s; the next wait, 1 s, would end past the budget.
	require.Len(t, limits, 3)
	assert.LessOrEqual(t, limits[0], 10*time.Second)
	assert.Greater(t, limits[0], 9*time.Second)
	assert.LessOrEqual(t, limits[1], 750*time.Millisecond, "34.25 s in, 0.75 s of the budget is left")
	assert.Greater(t, limits[1], 500*time.Millisecond)
	assert.LessOrEqual(t, limits[2], 250*time.Millisecond, "34.75 s in, 0.25 s is left")
	assert.Greater(t, limits[2], time.Duration(0))
}

// An attempt that runs to its own time limit has failed to reach the
// database, as a connection held while a compute wakes does, and is tried
// again.
func TestAnAttemptThatRunsOutOfTimeIsTriedAgain(t *testing.T) {
	t.Parallel()
	clock := newFakeClock()
	retry := retryOn(clock)
	retry.AttemptTimeout = time.Millisecond // each held attempt always runs out
	calls := 0
	attempt := func(ctx context.Context) error {
		calls++
		if calls <= 2 {
			<-ctx.Done()
			return fmt.Errorf("db: ping: %w", ctx.Err())
		}
		return nil
	}
	require.NoError(t, retry.Reach(context.Background(), slog.New(slog.DiscardHandler), attempt))
	assert.Equal(t, 3, calls)
}

// When the command's own context ends, Reach stops at once, whether it is
// waiting to try again or an attempt is under way, and tries nothing more.
func TestReachStopsAtOnceWhenItsContextEnds(t *testing.T) {
	t.Parallel()
	t.Run("while it waits, with the real clock", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		retry := db.Retry{Budget: 2 * hang, AttemptTimeout: hang, FirstWait: hang, MaxWait: hang}
		// The warning is logged as the wait starts.
		logger := slog.New(slog.NewJSONHandler(onWrite(cancel), nil))
		calls := 0
		done := make(chan error, 1)
		go func() { done <- retry.Reach(ctx, logger, failing(1000, refusedErr(), &calls)) }()
		err := within(t, done)
		assert.ErrorIs(t, err, context.Canceled)
		assert.False(t, db.Unreachable(err))
		assert.Equal(t, 1, calls)
	})
	t.Run("while an attempt is under way", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		clock := newFakeClock()
		calls := 0
		attempt := func(ctx context.Context) error {
			calls++
			cancel()
			<-ctx.Done()
			return fmt.Errorf("db: ping: %w", ctx.Err())
		}
		err := retryOn(clock).Reach(ctx, slog.New(slog.DiscardHandler), attempt)
		assert.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, 1, calls)
		assert.Empty(t, clock.Waits())
	})
	t.Run("at the command's own deadline, which is not the attempt's", func(t *testing.T) {
		t.Parallel()
		ctx := newExpiring()
		clock := newFakeClock()
		calls := 0
		attempt := func(actx context.Context) error {
			calls++
			ctx.expire()
			<-actx.Done()
			return fmt.Errorf("db: ping: %w", actx.Err())
		}
		err := retryOn(clock).Reach(ctx, slog.New(slog.DiscardHandler), attempt)
		assert.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Equal(t, 1, calls)
		assert.Empty(t, clock.Waits())
	})
}

// onWrite is a writer that calls f at its first write.
func onWrite(f func()) io.Writer {
	var once sync.Once
	return writerFunc(func(p []byte) (int, error) {
		once.Do(f)
		return len(p), nil
	})
}

type writerFunc func([]byte) (int, error)

func (w writerFunc) Write(p []byte) (int, error) { return w(p) }

// The shape production saw: the cluster's DNS cannot resolve the database's
// host name in a new pod's first moments, and can a few seconds later.
// Reach waits it out on the pool the server uses, and the database is
// reached.
func TestReachWaitsOutAHostNameThatDoesNotResolveYet(t *testing.T) {
	t.Parallel()
	tdb := testdb.Fresh(t)
	u, err := url.Parse(tdb.AppURL)
	require.NoError(t, err)
	realHost := u.Hostname()
	u.Host = net.JoinHostPort("db.gray.test", u.Port())

	var mu sync.Mutex
	resolves := false
	cfg, err := pgxpool.ParseConfig(u.String())
	require.NoError(t, err)
	cfg.ConnConfig.LookupFunc = func(ctx context.Context, host string) ([]string, error) {
		mu.Lock()
		ok := resolves
		mu.Unlock()
		if !ok {
			return noDNS.LookupHost(ctx, host)
		}
		return net.DefaultResolver.LookupHost(ctx, realHost)
	}
	pgxPool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	require.NoError(t, err)
	pool := db.FromPgxPool(pgxPool)
	t.Cleanup(pool.Close)

	clock := newFakeClock()
	clock.onSleep = func(_ context.Context, n int) {
		if n == 3 {
			mu.Lock()
			resolves = true
			mu.Unlock()
		}
	}
	logger, logs := jsonLogger()
	require.NoError(t, retryOn(clock).Reach(context.Background(), logger, pool.Ping))

	lines := logLines(t, logs.String())
	warns := atLevel(lines, "WARN")
	require.Len(t, warns, 3, logs.String())
	for _, w := range warns {
		assert.Contains(t, w["error"], "lookup db.gray.test")
		assert.NotContains(t, w["error"], u.User.String())
	}
	infos := atLevel(lines, "INFO")
	require.Len(t, infos, 1, logs.String())
	assert.EqualValues(t, 4, infos[0]["attempts"])
	password, _ := u.User.Password()
	assert.NotContains(t, logs.String(), password)
}
