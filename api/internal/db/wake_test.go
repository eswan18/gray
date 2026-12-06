package db_test

import (
	"context"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/testdb"
)

// The database waking from suspension, imitated by testdb.Proxy, which
// holds every new connection while it sleeps (server design 5.3, "Waking
// the database"). Every wait a test makes on the proxy or on a transaction
// is bounded by hang, which only a bug reaches; no test here races a time
// limit of the server's.

const hang = time.Minute

// throughProxy is a Pool made by Open, as the server makes it, on tdb
// through proxy, with a connect_timeout of connectSeconds.
func throughProxy(t *testing.T, tdb *testdb.DB, proxy *testdb.Proxy, connectSeconds int) *db.Pool {
	t.Helper()
	u, err := url.Parse(proxy.URL(tdb.AppURL))
	require.NoError(t, err)
	q := u.Query()
	q.Set("connect_timeout", strconv.Itoa(connectSeconds))
	u.RawQuery = q.Encode()
	pool, err := db.Open(context.Background(), u.String())
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}

func selectOne(tx pgx.Tx) error {
	_, err := tx.Exec(context.Background(), `SELECT 1`)
	return err
}

// within waits for the transaction's error on done, failing t on a hang.
func within(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(hang):
		t.Fatal("the transaction never ended")
		return nil
	}
}

// expiring is a context whose deadline passes when expire is called, not
// at a time: what a request's or a lookup's deadline is, made to pass at
// the step a test chooses.
type expiring struct {
	context.Context
	done chan struct{}
}

func newExpiring() *expiring {
	return &expiring{Context: context.Background(), done: make(chan struct{})}
}

func (c *expiring) Done() <-chan struct{} { return c.done }

func (c *expiring) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func (c *expiring) expire() { close(c.done) }

// A transaction begun while the database is asleep waits for it to wake,
// on the one connection it set out to make, and then runs.
func TestATransactionWaitsForTheDatabaseToWake(t *testing.T) {
	t.Parallel()
	tdb := testdb.Fresh(t)
	proxy := testdb.NewProxy(t, tdb.AppURL)
	pool := throughProxy(t, tdb, proxy, int(hang/time.Second))
	proxy.Sleep()

	done := make(chan error, 1)
	go func() { done <- pool.WithNobody(context.Background(), selectOne) }()
	proxy.WaitFor(t, hang, "a connection held", func(s testdb.ProxyStats) bool { return s.Held == 1 })
	proxy.Wake()
	require.NoError(t, within(t, done))
	assert.Equal(t, 1, proxy.Stats().Accepted, "one connection")
}

// A connection the database does not answer within its connect timeout
// fails the transaction as time run out (db.TimedOut), not as an error
// Postgres sent, and goes: nothing is left open or held.
func TestAConnectionNotMadeInTimeHasTimedOut(t *testing.T) {
	t.Parallel()
	tdb := testdb.Fresh(t)
	proxy := testdb.NewProxy(t, tdb.AppURL)
	pool := throughProxy(t, tdb, proxy, 1)
	proxy.Sleep() // and never woken

	err := pool.WithNobody(context.Background(), selectOne)
	require.Error(t, err)
	assert.True(t, db.TimedOut(err), "%v", err)
	_, fromPostgres := db.AsViolation(err)
	assert.False(t, fromPostgres)
	proxy.WaitFor(t, hang, "the held connection gone", func(s testdb.ProxyStats) bool { return s.Open == 0 })
	acquired, idle, _ := pool.Stats()
	assert.Zero(t, acquired)
	assert.Zero(t, idle)
}

// A deadline that passes while the database wakes fails the transaction as
// time run out, at once; the connection the pool set out to make goes on
// to its own connect timeout, and, made once the database wakes, is kept
// for the next transaction, which then opens none.
func TestADeadlineThatPassesWhileTheDatabaseWakesHasTimedOut(t *testing.T) {
	t.Parallel()
	tdb := testdb.Fresh(t)
	proxy := testdb.NewProxy(t, tdb.AppURL)
	pool := throughProxy(t, tdb, proxy, int(hang/time.Second))
	proxy.Sleep()

	ctx := newExpiring()
	done := make(chan error, 1)
	go func() { done <- pool.WithNobody(ctx, selectOne) }()
	proxy.WaitFor(t, hang, "a connection held", func(s testdb.ProxyStats) bool { return s.Held == 1 })
	ctx.expire()
	err := within(t, done)
	require.Error(t, err)
	assert.True(t, db.TimedOut(err), "%v", err)

	proxy.Wake()
	require.Eventually(t, func() bool {
		_, idle, _ := pool.Stats()
		return idle == 1
	}, hang, time.Millisecond, "the connection made after its caller left is kept")
	require.NoError(t, pool.WithNobody(context.Background(), selectOne))
	assert.Equal(t, 1, proxy.Stats().Accepted, "the next transaction used the connection already made")
}

// TimedOut is time running out before the database answered, and nothing
// else: not a cancellation, not an error Postgres sent (its statement
// timeout included, which is AsViolation's Timeout), not a connection
// refused.
func TestTimedOutIsOnlyTimeRunningOut(t *testing.T) {
	t.Parallel()
	tdb := testdb.Fresh(t)
	pool := open(t, tdb)
	user := tdb.NewUser(t, "UTC")
	ctx := context.Background()

	assert.False(t, db.TimedOut(nil))
	assert.True(t, db.TimedOut(context.DeadlineExceeded))
	assert.False(t, db.TimedOut(context.Canceled))

	// The shape production saw: the first statement found its context
	// already past its deadline.
	expired := newExpiring()
	expired.expire()
	conn, err := tdb.App.Acquire(ctx)
	require.NoError(t, err)
	_, err = conn.Exec(expired, `SELECT 1`)
	conn.Release()
	require.ErrorContains(t, err, "context already done")
	assert.True(t, db.TimedOut(err), "%v", err)

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	err = pool.WithNobody(cancelled, selectOne)
	require.Error(t, err)
	assert.False(t, db.TimedOut(err), "a cancellation: %v", err)

	err = pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL statement_timeout = '10ms'`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `SELECT pg_sleep(5)`)
		return err
	})
	v, ok := db.AsViolation(err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, db.Timeout, v.Kind)
	assert.False(t, db.TimedOut(err), "Postgres's own statement timeout: %v", err)

	refused, err := db.Open(ctx, "postgres://gray_app:unused@127.0.0.1:1/gray?sslmode=disable&connect_timeout=30")
	require.NoError(t, err)
	t.Cleanup(refused.Close)
	err = refused.WithNobody(ctx, selectOne)
	require.Error(t, err)
	assert.False(t, db.TimedOut(err), "a connection refused: %v", err)
}
