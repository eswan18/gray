package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/testdb"
)

// timeouts reads the transaction's statement and lock timeouts.
func timeouts(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (statement, lock string, err error) {
	err = q.QueryRow(ctx, `SELECT current_setting('statement_timeout'), current_setting('lock_timeout')`).
		Scan(&statement, &lock)
	return statement, lock, err
}

// Every transaction, WithUser's and WithNobody's, bounds its statements and
// its lock waits from its first statement, and only for the transaction: the
// session keeps its own values, so nothing outlives the transaction on a
// pooled connection.
func TestTransactionsHaveStatementAndLockTimeouts(t *testing.T) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	raw, pool := oneConn(t, tdb)

	check := func(tx pgx.Tx) error {
		statement, lock, err := timeouts(ctx, tx)
		require.NoError(t, err)
		assert.Equal(t, "9s", statement)
		assert.Equal(t, "5s", lock)
		return nil
	}
	require.NoError(t, pool.WithUser(ctx, user, check))
	require.NoError(t, pool.WithNobody(ctx, check))

	statement, lock, err := timeouts(ctx, raw)
	require.NoError(t, err)
	assert.Equal(t, "0", statement, "the statement timeout outlived its transaction")
	assert.Equal(t, "0", lock, "the lock timeout outlived its transaction")

	// A shorter timeout set inside a savepoint, as a filter sets one, is
	// undone with the savepoint, back to the transaction's own.
	require.NoError(t, pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		sp, err := tx.Begin(ctx)
		require.NoError(t, err)
		_, err = sp.Exec(ctx, `SET LOCAL statement_timeout = '2s'`)
		require.NoError(t, err)
		statement, _, err := timeouts(ctx, sp)
		require.NoError(t, err)
		assert.Equal(t, "2s", statement)
		require.NoError(t, sp.Rollback(ctx))
		return check(tx)
	}))
}

// Every transaction, WithUser's and WithNobody's, turns JIT and sequential
// scans off from its first statement, for the transaction only: the
// session keeps the server's defaults, so nothing outlives the transaction
// on a pooled connection (membership design, D6 and D9).
func TestTransactionsTurnOffJITAndSequentialScans(t *testing.T) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	raw, pool := oneConn(t, tdb)
	read := func(q interface {
		QueryRow(context.Context, string, ...any) pgx.Row
	}) (jit, seqscan string) {
		require.NoError(t, q.QueryRow(ctx, `SELECT current_setting('jit'), current_setting('enable_seqscan')`).
			Scan(&jit, &seqscan))
		return jit, seqscan
	}
	check := func(tx pgx.Tx) error {
		jit, seqscan := read(tx)
		assert.Equal(t, "off", jit)
		assert.Equal(t, "off", seqscan)
		return nil
	}
	require.NoError(t, pool.WithUser(ctx, user, check))
	require.NoError(t, pool.WithNobody(ctx, check))

	jit, seqscan := read(raw)
	assert.Equal(t, "on", jit, "JIT stayed off after its transaction")
	assert.Equal(t, "on", seqscan, "sequential scans stayed off after their transaction")
}

// activeBackends counts gray_app's backends, other than the asking one,
// that are running a statement containing marker.
func activeBackends(t *testing.T, tdb *testdb.DB, marker string) int {
	t.Helper()
	var n int
	require.NoError(t, tdb.App.QueryRow(context.Background(), `
		SELECT count(*) FROM pg_stat_activity
		WHERE datname = current_database() AND pid <> pg_backend_pid()
		  AND state <> 'idle' AND strpos(query, $1) > 0`, marker).Scan(&n))
	return n
}

// eventuallyNoBackend waits up to grace for no backend to be running a
// statement containing marker.
func eventuallyNoBackend(t *testing.T, tdb *testdb.DB, marker string, grace time.Duration) {
	t.Helper()
	deadline := time.Now().Add(grace)
	for {
		n := activeBackends(t, tdb, marker)
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d backends still run the statement %s after %s", n, marker, grace)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func sqlState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

// A statement that waits on a row lock another connection holds ends at
// the lock timeout, as db.Timeout, and leaves no backend behind.
func TestALockWaitEndsAtTheLockTimeout(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	pool := open(t, tdb)

	lock, err := tdb.Owner.Begin(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = lock.Rollback(ctx) })
	_, err = lock.Exec(ctx, `SELECT id FROM gray.users WHERE id = $1 FOR UPDATE`, user)
	require.NoError(t, err)

	// The marker is in the statement's text, which is what
	// pg_stat_activity shows; parameters are not.
	marker := "lock-wait-" + uuid.NewString()
	start := time.Now()
	err = pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE gray.users SET display_name = 'waited' WHERE id = $1 /* `+marker+` */`, user)
		return err
	})
	elapsed := time.Since(start)
	require.Error(t, err)
	assert.Equal(t, "55P03", sqlState(err), "%v", err)
	v, ok := db.AsViolation(err)
	require.True(t, ok)
	assert.Equal(t, db.Timeout, v.Kind)
	assert.Greater(t, elapsed, 4500*time.Millisecond)
	assert.Less(t, elapsed, 7*time.Second)
	assert.Zero(t, activeBackends(t, tdb, marker), "a backend still runs the statement")
}

// A statement that runs too long ends at the statement timeout, as
// db.Timeout, and leaves no backend behind.
func TestASlowStatementEndsAtTheStatementTimeout(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	pool := open(t, tdb)

	marker := "slow-" + uuid.NewString()
	start := time.Now()
	err := pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SELECT pg_sleep(30) /* `+marker+` */`)
		return err
	})
	elapsed := time.Since(start)
	require.Error(t, err)
	assert.Equal(t, "57014", sqlState(err), "%v", err)
	v, ok := db.AsViolation(err)
	require.True(t, ok)
	assert.Equal(t, db.Timeout, v.Kind)
	assert.Greater(t, elapsed, 8500*time.Millisecond)
	assert.Less(t, elapsed, 12*time.Second)
	assert.Zero(t, activeBackends(t, tdb, marker), "a backend still runs the statement")
}

// When a request's context ends during a statement, the pool asks Postgres
// to cancel the statement at once and keeps the connection: shortly after,
// no backend runs the statement, and the next transaction runs on the same
// backend. (pgx's default gives up on the socket and closes the
// connection, cancelling as it closes, so the pool must open another.)
func TestAnEndedContextCancelsTheStatement(t *testing.T) {
	t.Parallel()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	// One connection, so every transaction is known to share it.
	pool, err := db.OpenWith(context.Background(), tdb.AppURL, db.Options{MaxConns: 1})
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	backend := func() int32 {
		var pid int32
		require.NoError(t, pool.WithUser(context.Background(), user, func(tx pgx.Tx) error {
			return tx.QueryRow(context.Background(), `SELECT pg_backend_pid()`).Scan(&pid)
		}))
		return pid
	}
	before := backend()

	for name, end := range map[string]func() (context.Context, context.CancelFunc){
		"cancelled": func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(300*time.Millisecond, cancel)
			return ctx, cancel
		},
		"deadline": func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 300*time.Millisecond)
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := end()
			defer cancel()
			marker := "ended-" + uuid.NewString()
			start := time.Now()
			err := pool.WithUser(ctx, user, func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, `SELECT pg_sleep(30) /* `+marker+` */`)
				return err
			})
			require.Error(t, err)
			assert.Less(t, time.Since(start), 3*time.Second, "the statement was not ended")
			eventuallyNoBackend(t, tdb, marker, time.Second)
			assert.Equal(t, before, backend(), "the connection was closed, not kept")
		})
	}
}
