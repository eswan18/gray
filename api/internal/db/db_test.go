package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/migrate"
	"github.com/eswan18/gray/api/internal/schemacheck"
	"github.com/eswan18/gray/api/internal/testdb"
)

// open returns a Pool made by Open, as the server makes it, connected as
// gray_app to a fresh database.
func open(t *testing.T, tdb *testdb.DB) *db.Pool {
	t.Helper()
	pool, err := db.Open(context.Background(), tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}

// oneConn returns a raw gray_app pool with a single connection, so that
// consecutive transactions are known to share it, and a Pool wrapping it.
// The raw pool lets a test look at the connection outside WithUser, which
// the server itself can never do.
func oneConn(t *testing.T, tdb *testdb.DB) (*pgxpool.Pool, *db.Pool) {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(tdb.AppURL)
	require.NoError(t, err)
	cfg.MaxConns = 1
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	raw, err := pgxpool.NewWithConfig(context.Background(), cfg)
	require.NoError(t, err)
	t.Cleanup(raw.Close)
	return raw, db.FromPgxPool(raw)
}

func currentUser(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (*uuid.UUID, int32, error) {
	var id *uuid.UUID
	var pid int32
	err := q.QueryRow(ctx, `SELECT gray.current_user_id(), pg_backend_pid()`).Scan(&id, &pid)
	return id, pid, err
}

func TestWithUserSetsTheCurrentUserForOneTransactionOnly(t *testing.T) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	raw, pool := oneConn(t, tdb)

	var inside *uuid.UUID
	var insidePID int32
	require.NoError(t, pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		var err error
		inside, insidePID, err = currentUser(ctx, tx)
		return err
	}))
	require.NotNil(t, inside)
	assert.Equal(t, user, *inside)

	// The next transaction on the same connection has no current user.
	after, afterPID, err := currentUser(ctx, raw)
	require.NoError(t, err)
	assert.Equal(t, insidePID, afterPID, "not the same connection")
	assert.Nil(t, after, "the setting outlived its transaction")
}

func TestWithUserRefusesTheNilUUID(t *testing.T) {
	tdb := testdb.Fresh(t)
	pool := open(t, tdb)
	called := false
	err := pool.WithUser(context.Background(), uuid.Nil, func(pgx.Tx) error {
		called = true
		return nil
	})
	require.Error(t, err)
	assert.False(t, called)
}

func TestWithNobodyHasNoCurrentUserAndSeesNoTasks(t *testing.T) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	project := tdb.PersonalProject(t, user)
	pool := open(t, tdb)
	require.NoError(t, pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
			VALUES ($1, 'a task', 'stay', $2)`, project, user)
		return err
	}))

	require.NoError(t, pool.WithNobody(ctx, func(tx pgx.Tx) error {
		id, _, err := currentUser(ctx, tx)
		require.NoError(t, err)
		assert.Nil(t, id)
		for _, relation := range []string{"gray.tasks", "gray.tasks_computed"} {
			var n int
			require.NoError(t, tx.QueryRow(ctx, `SELECT count(*) FROM `+relation).Scan(&n))
			assert.Zero(t, n, relation)
		}
		return nil
	}))

	var n int
	require.NoError(t, tdb.Owner.QueryRow(ctx, `SELECT count(*) FROM gray.tasks`).Scan(&n))
	assert.Equal(t, 1, n, "the task was not written")
}

// WithNobody sets the current user to empty for its transaction rather than
// leaving it alone, so a value left on the session, which must never happen
// but would leak between clients of a shared pooler session, is not
// inherited.
func TestWithNobodyOverridesASessionSetting(t *testing.T) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	raw, pool := oneConn(t, tdb)

	_, err := raw.Exec(ctx, `SELECT set_config('app.current_user_id', $1, false)`, user.String())
	require.NoError(t, err)
	id, sessionPID, err := currentUser(ctx, raw)
	require.NoError(t, err)
	require.NotNil(t, id, "the session setting did not take")

	require.NoError(t, pool.WithNobody(ctx, func(tx pgx.Tx) error {
		id, pid, err := currentUser(ctx, tx)
		require.NoError(t, err)
		assert.Equal(t, sessionPID, pid, "not the same connection")
		assert.Nil(t, id, "WithNobody inherited the session's user")
		return nil
	}))
}

func TestWithUserCommitsWhenFnReturnsNil(t *testing.T) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	project := tdb.PersonalProject(t, user)
	pool := open(t, tdb)

	require.NoError(t, pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO gray.labels (project_id, name) VALUES ($1, 'kept')`, project)
		return err
	}))
	assert.Equal(t, 1, countLabels(t, tdb, "kept"))
}

func TestWithUserRollsBackWhenFnFails(t *testing.T) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	project := tdb.PersonalProject(t, user)
	pool := open(t, tdb)

	boom := errors.New("boom")
	err := pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO gray.labels (project_id, name) VALUES ($1, 'dropped')`, project)
		require.NoError(t, err)
		return boom
	})
	assert.ErrorIs(t, err, boom)
	assert.Equal(t, 0, countLabels(t, tdb, "dropped"))
}

func TestWithUserRollsBackAndRepanicsWhenFnPanics(t *testing.T) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	project := tdb.PersonalProject(t, user)
	raw, pool := oneConn(t, tdb)

	assert.PanicsWithValue(t, "boom", func() {
		_ = pool.WithUser(ctx, user, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO gray.labels (project_id, name) VALUES ($1, 'panicked')`, project)
			require.NoError(t, err)
			panic("boom")
		})
	})
	assert.Equal(t, 0, countLabels(t, tdb, "panicked"))
	assert.Zero(t, raw.Stat().AcquiredConns(), "the connection was not released")

	// The pool's one connection is usable, outside any transaction.
	var status string
	require.NoError(t, raw.QueryRow(ctx, `SELECT 'idle'`).Scan(&status))
}

// A failed rollback is reported alongside fn's error, which stays the error
// errors.Is and AsViolation find.
func TestWithUserKeepsFnErrorWhenRollbackFails(t *testing.T) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	pool := open(t, tdb)

	boom := errors.New("boom")
	err := pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		// Ending its own backend makes the rollback fail.
		_, _ = tx.Exec(ctx, `SELECT pg_terminate_backend(pg_backend_pid())`)
		return boom
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, boom)
	assert.Contains(t, err.Error(), "roll back")
	_, isViolation := db.AsViolation(err)
	assert.False(t, isViolation, "the rollback's error was classified instead of fn's")
}

// A cancelled request still rolls back and returns its connection.
func TestWithUserRollsBackOnACancelledContext(t *testing.T) {
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	project := tdb.PersonalProject(t, user)
	raw, pool := oneConn(t, tdb)

	ctx, cancel := context.WithCancel(context.Background())
	err := pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO gray.labels (project_id, name) VALUES ($1, 'cancelled')`, project)
		require.NoError(t, err)
		cancel()
		return ctx.Err()
	})
	assert.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 0, countLabels(t, tdb, "cancelled"))
	assert.Zero(t, raw.Stat().AcquiredConns())
}

// A SET ROLE that buggy code leaves on the session does not carry into the
// next transaction: the first statement also resets the role, for the
// transaction only.
func TestTransactionsResetALeakedRole(t *testing.T) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	raw, pool := oneConn(t, tdb)

	// The leak, as code inside fn could cause it, on the pool's one
	// connection.
	require.NoError(t, pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SET SESSION ROLE gray_filter`)
		return err
	}))
	var session string
	require.NoError(t, raw.QueryRow(ctx, `SELECT current_user`).Scan(&session))
	require.Equal(t, "gray_filter", session, "the role did not leak, so the test proves nothing")

	check := func(tx pgx.Tx) error {
		var current, role string
		require.NoError(t, tx.QueryRow(ctx, `SELECT current_user, current_setting('role')`).Scan(&current, &role))
		assert.Equal(t, "gray_app", current)
		assert.Equal(t, "none", role)
		return nil
	}
	require.NoError(t, pool.WithUser(ctx, user, check))
	require.NoError(t, pool.WithNobody(ctx, check))

	// And it is only for the transaction: SET LOCAL ROLE inside fn, as the
	// filter runner will, still works.
	require.NoError(t, pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		var current string
		_, err := tx.Exec(ctx, `SET LOCAL ROLE gray_filter`)
		require.NoError(t, err)
		require.NoError(t, tx.QueryRow(ctx, `SELECT current_user`).Scan(&current))
		assert.Equal(t, "gray_filter", current)
		return nil
	}))
}

// fn must not end the transaction. If it tries through pgx, the attempt
// fails and WithUser reports it and rolls back; if it sends COMMIT or
// ROLLBACK itself, WithUser reports it, though by then what fn did before is
// already committed or rolled back.
func TestWithUserRefusesACallbackThatEndsTheTransaction(t *testing.T) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	project := tdb.PersonalProject(t, user)
	raw, pool := oneConn(t, tdb)
	insert := func(tx pgx.Tx, name string) {
		_, err := tx.Exec(ctx, `INSERT INTO gray.labels (project_id, name) VALUES ($1, $2)`, project, name)
		require.NoError(t, err)
	}

	for _, c := range []struct {
		name      string
		end       func(tx pgx.Tx) error
		committed bool // whether the insert before it survives
	}{
		{"tx.Commit", func(tx pgx.Tx) error { return tx.Commit(ctx) }, false},
		{"tx.Rollback", func(tx pgx.Tx) error { return tx.Rollback(ctx) }, false},
		{"COMMIT", func(tx pgx.Tx) error { _, err := tx.Exec(ctx, `COMMIT`); return err }, true},
		{"ROLLBACK", func(tx pgx.Tx) error { _, err := tx.Exec(ctx, `ROLLBACK`); return err }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			label := "ended by " + c.name
			// Whether fn returns the attempt's error or ignores it.
			for _, ignore := range []bool{false, true} {
				err := pool.WithUser(ctx, user, func(tx pgx.Tx) error {
					insert(tx, label)
					endErr := c.end(tx)
					if ignore {
						return nil
					}
					return endErr
				})
				require.Error(t, err, "ignore=%v", ignore)
				assert.Contains(t, err.Error(), "must not end the transaction", "ignore=%v", ignore)
				assert.Zero(t, raw.Stat().AcquiredConns())
				want := 0
				if c.committed {
					want = 1
				}
				assert.Equal(t, want, countLabels(t, tdb, label), "ignore=%v", ignore)
				if c.committed {
					// Remove it as the owner, so the second round starts clean.
					_, err := tdb.Owner.Exec(ctx, `DELETE FROM gray.labels WHERE name = $1`, label)
					require.NoError(t, err)
				}
			}
		})
	}

	// The connection is fine afterwards.
	require.NoError(t, pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		insert(tx, "after")
		return nil
	}))
	assert.Equal(t, 1, countLabels(t, tdb, "after"))
}

// Savepoints, through tx.Begin, are fine.
func TestWithUserAllowsSavepoints(t *testing.T) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	project := tdb.PersonalProject(t, user)
	pool := open(t, tdb)

	require.NoError(t, pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		for name, keep := range map[string]bool{"kept savepoint": true, "dropped savepoint": false} {
			sp, err := tx.Begin(ctx)
			require.NoError(t, err)
			_, err = sp.Exec(ctx, `INSERT INTO gray.labels (project_id, name) VALUES ($1, $2)`, project, name)
			require.NoError(t, err)
			if keep {
				require.NoError(t, sp.Commit(ctx))
			} else {
				require.NoError(t, sp.Rollback(ctx))
			}
		}
		return nil
	}))
	assert.Equal(t, 1, countLabels(t, tdb, "kept savepoint"))
	assert.Equal(t, 0, countLabels(t, tdb, "dropped savepoint"))
}

// The transactions are READ COMMITTED even when the session's default is
// something else.
func TestTransactionsAreReadCommitted(t *testing.T) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	raw, pool := oneConn(t, tdb)
	_, err := raw.Exec(ctx, `SET default_transaction_isolation = 'serializable'`)
	require.NoError(t, err)

	check := func(tx pgx.Tx) error {
		var level string
		require.NoError(t, tx.QueryRow(ctx, `SHOW transaction_isolation`).Scan(&level))
		assert.Equal(t, "read committed", level)
		return nil
	}
	require.NoError(t, pool.WithUser(ctx, user, check))
	require.NoError(t, pool.WithNobody(ctx, check))
}

// FromPgxPool works on a pool in pgx's default exec mode, as testdb's are.
func TestFromPgxPoolWithTheDefaultExecMode(t *testing.T) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	require.Equal(t, pgx.QueryExecModeCacheStatement, tdb.App.Config().ConnConfig.DefaultQueryExecMode)
	pool := db.FromPgxPool(tdb.App)

	require.NoError(t, pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		id, _, err := currentUser(ctx, tx)
		require.NoError(t, err)
		require.NotNil(t, id)
		assert.Equal(t, user, *id)
		return nil
	}))
	require.NoError(t, pool.Ping(ctx))
}

// In QueryExecModeExec nothing is prepared: every statement is sent in one
// round trip, as a transaction-mode pooler needs.
func TestOpenPreparesNoStatements(t *testing.T) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	pool := open(t, tdb)
	require.NoError(t, pool.Ping(ctx))

	prepared := func(pool *db.Pool) int {
		var n int
		require.NoError(t, pool.WithUser(ctx, user, func(tx pgx.Tx) error {
			var id uuid.UUID
			require.NoError(t, tx.QueryRow(ctx, `SELECT id FROM gray.users WHERE id = $1`, user).Scan(&id))
			return tx.QueryRow(ctx, `SELECT count(*) FROM pg_prepared_statements`).Scan(&n)
		}))
		return n
	}
	assert.Zero(t, prepared(pool), "Open's pool prepared statements")
	// The check can tell: pgx's default mode prepares them.
	assert.NotZero(t, prepared(db.FromPgxPool(tdb.App)), "the default mode prepared nothing")
}

// The server's start-up check runs inside WithNobody, in exec mode.
func TestSchemaCheckPassesInsideWithNobody(t *testing.T) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	pool := open(t, tdb)
	require.NoError(t, pool.WithNobody(ctx, func(tx pgx.Tx) error {
		return schemacheck.Check(ctx, tx, migrate.LatestVersion())
	}))
}

func TestOpenRefusesABadURLWithoutQuotingIt(t *testing.T) {
	const password = "SECRET-PASSWORD"
	for _, url := range []string{
		"postgres://gray_app:" + password + "@db.example:notaport/gray",
		"postgres://gray_app:" + password + "@db.example/gray?sslmode=bogus",
		"host=db.example password=" + password + " port=notaport",
	} {
		_, err := db.Open(context.Background(), url)
		require.Error(t, err)
		assert.NotContains(t, err.Error(), password)
		assert.NotContains(t, err.Error(), "db.example")
	}
}

// In QueryExecModeExec, pgx sends every parameter as text with no type, and
// Postgres infers the type from the statement. These are the kinds of value
// the server sends and reads back: uuid, uuid[], text[], date and
// timestamptz, against the real columns and view.
func TestExecModeRoundTripsTheServersTypes(t *testing.T) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "America/Chicago")
	project := tdb.PersonalProject(t, user)
	pool := open(t, tdb)

	completed := time.Date(2026, 12, 1, 15, 4, 5, 123456000, time.FixedZone("x", -6*3600))
	due := "2026-12-25"

	err := pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		var labelA, labelB uuid.UUID
		require.NoError(t, tx.QueryRow(ctx,
			`INSERT INTO gray.labels (project_id, name) VALUES ($1, $2) RETURNING id`,
			project, "alpha").Scan(&labelA))
		require.NoError(t, tx.QueryRow(ctx,
			`INSERT INTO gray.labels (project_id, name) VALUES ($1, $2) RETURNING id`,
			project, "beta").Scan(&labelB))

		// A date as a "YYYY-MM-DD" string, a timestamptz as a time.Time in
		// any zone, uuids as uuid.UUID, and an optional value as a nil
		// pointer.
		var noTime *string
		var taskID uuid.UUID
		require.NoError(t, tx.QueryRow(ctx, `
			INSERT INTO gray.tasks (project_id, title, due_date, due_time, overdue_mode, completed_at, created_by)
			VALUES ($1, $2, $3, $4, 'stay', $5, $6)
			RETURNING id`,
			project, "round trip", due, noTime, completed, user).Scan(&taskID))

		// A []uuid.UUID inserted by unnest and matched by = ANY.
		_, err := tx.Exec(ctx, `
			INSERT INTO gray.task_labels (task_id, label_id, project_id)
			SELECT $1, l, $3 FROM unnest($2::uuid[]) AS l`,
			taskID, []uuid.UUID{labelA, labelB}, project)
		require.NoError(t, err)

		var (
			gotID        uuid.UUID
			gotDue       time.Time
			gotDueDate   pgtype.Date
			gotDueText   string
			gotCompleted time.Time
			gotLabels    []string
			gotLabelIDs  []uuid.UUID
		)
		require.NoError(t, tx.QueryRow(ctx, `
			SELECT id, due_date, due_date, due_date::text, completed_at, labels, label_ids
			FROM gray.tasks_computed
			WHERE id = ANY($1) AND labels @> $2 AND due_date = $3 AND completed_at = $4`,
			[]uuid.UUID{taskID, uuid.New()}, []string{"alpha"}, due, completed).
			Scan(&gotID, &gotDue, &gotDueDate, &gotDueText, &gotCompleted, &gotLabels, &gotLabelIDs))

		assert.Equal(t, taskID, gotID)
		assert.Equal(t, time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC), gotDue)
		assert.True(t, gotDueDate.Valid)
		assert.Equal(t, due, gotDueText)
		assert.True(t, completed.Equal(gotCompleted), "%v != %v", completed, gotCompleted)
		assert.Equal(t, []string{"alpha", "beta"}, gotLabels)
		assert.Equal(t, []uuid.UUID{labelA, labelB}, gotLabelIDs)

		// A text[] parameter compared with a text[] column, and a
		// pgtype.Date parameter.
		var n int
		require.NoError(t, tx.QueryRow(ctx,
			`SELECT count(*) FROM gray.tasks_computed WHERE labels = $1 AND due_date = $2`,
			[]string{"alpha", "beta"},
			pgtype.Date{Time: time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC), Valid: true}).Scan(&n))
		assert.Equal(t, 1, n)
		return nil
	})
	require.NoError(t, err)
}

// A time.Time sent for a date is sent as a UTC timestamp, so Postgres takes
// its UTC date, which is not the date it shows in its own zone. This test
// records the trap that makes the server send dates as strings.
func TestExecModeSendsATimeForADateAsItsUTCDate(t *testing.T) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	pool := open(t, tdb)

	lateEvening := time.Date(2026, 12, 25, 23, 0, 0, 0, time.FixedZone("CST", -6*3600))
	require.NoError(t, pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		var got string
		require.NoError(t, tx.QueryRow(ctx,
			`SELECT d::text FROM (VALUES (DATE '2026-12-26')) AS v(d) WHERE d = $1`,
			lateEvening).Scan(&got))
		assert.Equal(t, "2026-12-26", got)
		return nil
	}))
}

func countLabels(t *testing.T, tdb *testdb.DB, name string) int {
	t.Helper()
	var n int
	require.NoError(t, tdb.Owner.QueryRow(context.Background(),
		`SELECT count(*) FROM gray.labels WHERE name = $1`, name).Scan(&n))
	return n
}

// asking reads the identity account and owner flag a transaction acts as,
// and its current user.
func asking(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (account *string, owner bool, user *uuid.UUID, err error) {
	err = q.QueryRow(ctx, `SELECT gray.current_account(), gray.current_account_is_owner(), gray.current_user_id()`).
		Scan(&account, &owner, &user)
	return account, owner, user, err
}

// WithAccount names an identity account and no user; WithOwner an account
// that is an owner; WithUser and WithNobody neither. Each sets every one of
// these for its transaction, so none inherits a session's value, and none
// outlives its transaction.
func TestEachWayOfAskingSetsWhoAsksAndNothingElse(t *testing.T) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	raw, pool := oneConn(t, tdb)
	sub := uuid.New()

	// A session left as an owner's account and a user, which must never
	// happen, is not inherited.
	_, err := raw.Exec(ctx, `SELECT set_config('app.current_account', $1, false),
		set_config('app.account_owner', 'on', false), set_config('app.current_user_id', $2, false)`,
		uuid.NewString(), user.String())
	require.NoError(t, err)

	check := func(name string, wantAccount *string, wantOwner bool, wantUser *uuid.UUID) func(tx pgx.Tx) error {
		return func(tx pgx.Tx) error {
			account, owner, u, err := asking(ctx, tx)
			require.NoError(t, err)
			assert.Equal(t, wantAccount, account, name)
			assert.Equal(t, wantOwner, owner, name)
			assert.Equal(t, wantUser, u, name)
			return nil
		}
	}
	s := sub.String()
	require.NoError(t, pool.WithAccount(ctx, sub, check("WithAccount", &s, false, nil)))
	require.NoError(t, pool.WithOwner(ctx, sub, check("WithOwner", &s, true, nil)))
	require.NoError(t, pool.WithUser(ctx, user, check("WithUser", nil, false, &user)))
	require.NoError(t, pool.WithNobody(ctx, check("WithNobody", nil, false, nil)))

	// After WithOwner, the connection is as the session left it.
	require.NoError(t, pool.WithOwner(ctx, sub, func(pgx.Tx) error { return nil }))
	_, err = raw.Exec(ctx, `SELECT set_config('app.current_account', '', false),
		set_config('app.account_owner', '', false), set_config('app.current_user_id', '', false)`)
	require.NoError(t, err)
	require.NoError(t, pool.WithOwner(ctx, sub, func(pgx.Tx) error { return nil }))
	account, owner, u, err := asking(ctx, raw)
	require.NoError(t, err)
	assert.Nil(t, account, "WithOwner's account outlived its transaction")
	assert.False(t, owner, "WithOwner's flag outlived its transaction")
	assert.Nil(t, u)
}

func TestWithAccountAndWithOwnerRefuseTheNilUUID(t *testing.T) {
	pool := open(t, testdb.Fresh(t))
	called := false
	fn := func(pgx.Tx) error { called = true; return nil }
	require.Error(t, pool.WithAccount(context.Background(), uuid.Nil, fn))
	require.Error(t, pool.WithOwner(context.Background(), uuid.Nil, fn))
	assert.False(t, called)
}
