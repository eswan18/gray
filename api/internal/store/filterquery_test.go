package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/internal/testdb"
)

// txState is what running a filter changes inside the savepoint and must
// put back: the role, the search path, the time zone, the statement
// timeout, JIT, sequential scans, and, though nothing in the sequence sets
// it, the current user.
type txState struct {
	Role, SearchPath, TimeZone, Timeout, JIT, SeqScan string
	UserID                                            uuid.UUID
}

func readState(t *testing.T, ctx context.Context, tx pgx.Tx) txState {
	t.Helper()
	var s txState
	require.NoError(t, tx.QueryRow(ctx, `
		SELECT current_user, current_setting('search_path'), current_setting('TimeZone'),
		       current_setting('statement_timeout'), current_setting('jit'), current_setting('enable_seqscan'),
		       gray.current_user_id()`).
		Scan(&s.Role, &s.SearchPath, &s.TimeZone, &s.Timeout, &s.JIT, &s.SeqScan, &s.UserID))
	return s
}

func mustParse(t *testing.T, where string) filter.Expr {
	t.Helper()
	expr, err := filter.Parse(where)
	require.NoError(t, err, where)
	return expr
}

// filterDB is a database with users A and B, one task each, and a pool in
// QueryExecModeExec as the server uses.
func filterDB(t *testing.T) (*testdb.DB, *db.Pool, uuid.UUID, uuid.UUID, uuid.UUID) {
	t.Helper()
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	a, b := tdb.NewUser(t, "UTC"), tdb.NewUser(t, "UTC")
	seed := func(u uuid.UUID) uuid.UUID {
		var id uuid.UUID
		require.NoError(t, tdb.AsUser(t, u, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `
				INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by, priority)
				VALUES ($1, 'x', 'stay', gray.current_user_id(), 1) RETURNING id`, tdb.PersonalProject(t, u)).Scan(&id)
		}))
		return id
	}
	aTask := seed(a)
	seed(b)
	return tdb, pool, a, b, aTask
}

// After every outcome of running a filter, success or each kind of
// failure, the next statement in the same transaction runs as gray_app,
// with the search path, time zone, statement timeout, JIT setting and
// sequential-scan setting the transaction had before, and as the same
// current user; and the transaction still commits.
func TestTaskIDsMatchingLeavesTheTransactionAsItWas(t *testing.T) {
	t.Parallel()
	tdb, pool, a, _, aTask := filterDB(t)
	ctx := context.Background()

	cases := []struct {
		where string
		code  string // SQLSTATE of a *store.FilterRunError, or "" for success
	}{
		{"true", ""},
		{"1/0 = 1", "22012"},
		{"make_date(2000, 13, 1) IS NULL", "22008"},
		{"due_date = 'not a date'", "22007"},
		{"lower(priority) = 'x'", "42883"},
		{"CASE WHEN true THEN 1 ELSE CURRENT_DATE END IS NULL", "42804"},
		{"NULL + NULL IS NULL", "42725"},
		{"ARRAY[] IS NULL", "42P18"},
		{"title = 'x' AND due_date IS NULL", ""},
	}
	err := pool.WithUser(ctx, a, func(tx pgx.Tx) error {
		// Settings of the transaction's own, far from the defaults, which no
		// run may disturb.
		for _, s := range []string{
			`SET LOCAL statement_timeout = '7s'`,
			`SELECT set_config('TimeZone', 'Europe/Paris', true)`,
			`SET LOCAL search_path = public`,
			`SET LOCAL jit = on`,
			`SET LOCAL enable_seqscan = on`,
		} {
			_, err := tx.Exec(ctx, s)
			require.NoError(t, err)
		}
		before := readState(t, ctx, tx)
		require.Equal(t, txState{"gray_app", "public", "Europe/Paris", "7s", "on", "on", a}, before)

		for _, tc := range cases {
			ids, err := store.TaskIDsMatching(ctx, tx, mustParse(t, tc.where), "UTC")
			if tc.code == "" {
				require.NoError(t, err, tc.where)
				assert.Equal(t, []uuid.UUID{aTask}, ids, tc.where)
			} else {
				var run *store.FilterRunError
				require.ErrorAs(t, err, &run, tc.where)
				assert.Equal(t, tc.code, run.Code, tc.where)
				assert.NotEmpty(t, run.Message)
				assert.NotContains(t, run.Error(), run.Message, "the message is not in Error(), which may be logged")
				assert.Nil(t, ids)
			}
			assert.Equal(t, before, readState(t, ctx, tx), tc.where)
		}

		// A filter that times out: the owner holds a lock on a table that
		// api.tasks reads, so the filter waits on it until its own 2-second
		// timeout ends it.
		lock, err := tdb.Owner.Begin(ctx)
		require.NoError(t, err)
		_, err = lock.Exec(ctx, `LOCK TABLE gray.labels IN ACCESS EXCLUSIVE MODE`)
		require.NoError(t, err)
		start := time.Now()
		ids, err := store.TaskIDsMatching(ctx, tx, mustParse(t, "true"), "UTC")
		elapsed := time.Since(start)
		require.NoError(t, lock.Rollback(ctx))
		assert.ErrorIs(t, err, store.ErrFilterTimeout)
		assert.Nil(t, ids)
		assert.GreaterOrEqual(t, elapsed, 2*time.Second)
		assert.Less(t, elapsed, 6*time.Second, "the filter's own timeout, not the transaction's 7s")
		assert.Equal(t, before, readState(t, ctx, tx))

		// And a run after all that still works.
		ids, err = store.TaskIDsMatching(ctx, tx, mustParse(t, "true"), "UTC")
		require.NoError(t, err)
		assert.Equal(t, []uuid.UUID{aTask}, ids)
		assert.Equal(t, before, readState(t, ctx, tx))
		return nil
	})
	require.NoError(t, err)
}

// The time zone a run is given is the one CURRENT_DATE uses, whatever the
// transaction's own.
func TestTaskIDsMatchingUsesTheGivenTimeZone(t *testing.T) {
	t.Parallel()
	_, pool, a, _, aTask := filterDB(t)
	ctx := context.Background()
	err := pool.WithUser(ctx, a, func(tx pgx.Tx) error {
		var kiritimati, west string
		require.NoError(t, tx.QueryRow(ctx, `
			SELECT (now() AT TIME ZONE 'Pacific/Kiritimati')::date::text, (now() AT TIME ZONE 'Etc/GMT+12')::date::text`).
			Scan(&kiritimati, &west))
		_, err := tx.Exec(ctx, `UPDATE gray.tasks SET due_date = $1::date WHERE id = $2`, kiritimati, aTask)
		require.NoError(t, err)
		expr := mustParse(t, "due_date = CURRENT_DATE")
		ids, err := store.TaskIDsMatching(ctx, tx, expr, "Pacific/Kiritimati")
		require.NoError(t, err)
		assert.Equal(t, []uuid.UUID{aTask}, ids)
		ids, err = store.TaskIDsMatching(ctx, tx, expr, "Etc/GMT+12")
		require.NoError(t, err)
		assert.Empty(t, ids)
		return nil
	})
	require.NoError(t, err)
}

// At most 50,000 ids: one more is ErrTooManyMatches, and the transaction is
// left as it was. The runs have a minute, not 2 and 3 seconds: reading
// 50,001 rows through api.tasks takes about 0.3 s on one idle core of an
// Apple M4, but took over 2 s on a busy CI runner, where the timeout
// answered first and this tested the wrong limit.
func TestTaskIDsMatchingCapsTheMatches(t *testing.T) {
	t.Parallel()
	tdb, pool, a, _, _ := filterDB(t)
	ctx := context.Background()
	project := tdb.PersonalProject(t, a)
	_, err := tdb.Owner.Exec(ctx, `
		INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
		SELECT $1, 'many', 'stay', $2 FROM generate_series(1, $3::int)`, project, a, store.MaxFilterMatches-1)
	require.NoError(t, err)
	expr := mustParse(t, "true")
	err = pool.WithUser(ctx, a, func(tx pgx.Tx) error {
		before := readState(t, ctx, tx)
		ids, err := store.TaskIDsMatchingWithin(ctx, tx, expr, "UTC", time.Minute)
		require.NoError(t, err)
		assert.Len(t, ids, store.MaxFilterMatches)
		assert.Equal(t, before, readState(t, ctx, tx))

		_, err = tx.Exec(ctx, `
			INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
			VALUES ($1, 'one more', 'stay', gray.current_user_id())`, project)
		require.NoError(t, err)
		ids, err = store.TaskIDsMatchingWithin(ctx, tx, expr, "UTC", time.Minute)
		assert.ErrorIs(t, err, store.ErrTooManyMatches)
		assert.Nil(t, ids)
		assert.Equal(t, before, readState(t, ctx, tx))
		return nil
	})
	require.NoError(t, err)
}

// Only an Expr from filter.Parse runs; the zero Expr is refused before any
// statement.
func TestTaskIDsMatchingNeedsAParsedFilter(t *testing.T) {
	t.Parallel()
	_, pool, a, _, _ := filterDB(t)
	ctx := context.Background()
	err := pool.WithUser(ctx, a, func(tx pgx.Tx) error {
		before := readState(t, ctx, tx)
		_, err := store.TaskIDsMatching(ctx, tx, filter.Expr{}, "UTC")
		assert.Error(t, err)
		assert.Equal(t, before, readState(t, ctx, tx))
		return nil
	})
	require.NoError(t, err)
}

// setAPIGrant grants or revokes role's SELECT on api.tasks in this test's
// database only: a grant belongs to the database's object, not to the
// cluster's roles. api.tasks belongs to gray_views, which the owner may SET
// ROLE to; gray_views needs USAGE on the schema for that moment, which the
// owner, owning the schema, grants and takes back in the same transaction.
func setAPIGrant(t *testing.T, tdb *testdb.DB, grant bool, role string) {
	t.Helper()
	ctx := context.Background()
	stmt := map[bool]map[string]string{
		true:  {"gray_app": `GRANT SELECT ON api.tasks TO gray_app`, "gray_filter": `GRANT SELECT ON api.tasks TO gray_filter`},
		false: {"gray_app": `REVOKE SELECT ON api.tasks FROM gray_app`, "gray_filter": `REVOKE SELECT ON api.tasks FROM gray_filter`},
	}[grant][role]
	tx, err := tdb.Owner.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	for _, s := range []string{`GRANT USAGE ON SCHEMA api TO gray_views`, `SET LOCAL ROLE gray_views`, stmt,
		`RESET ROLE`, `REVOKE USAGE ON SCHEMA api FROM gray_views`} {
		_, err = tx.Exec(ctx, s)
		require.NoError(t, err, s)
	}
	require.NoError(t, tx.Commit(ctx))
}

// The filter runs as gray_filter, not as gray_app: it still runs when
// gray_app may not read api.tasks, and fails with 42501 when gray_filter
// may not. Row-level security alone could not tell, since it shows both
// roles the same rows.
func TestTaskIDsMatchingRunsAsTheFilterRole(t *testing.T) {
	t.Parallel()
	tdb, pool, a, _, aTask := filterDB(t)
	ctx := context.Background()
	expr := mustParse(t, "true")
	run := func() ([]uuid.UUID, error) {
		var ids []uuid.UUID
		err := pool.WithUser(ctx, a, func(tx pgx.Tx) error {
			var err error
			ids, err = store.TaskIDsMatching(ctx, tx, expr, "UTC")
			return err
		})
		return ids, err
	}

	setAPIGrant(t, tdb, false, "gray_app")
	ids, err := run()
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{aTask}, ids)
	setAPIGrant(t, tdb, true, "gray_app")

	setAPIGrant(t, tdb, false, "gray_filter")
	_, err = run()
	v, ok := db.AsViolation(err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, db.PermissionDenied, v.Kind)
	setAPIGrant(t, tdb, true, "gray_filter")
	_, err = run()
	require.NoError(t, err)
}

// A request that has already ended runs no filter: TaskIDsMatching answers
// with the request's error before it sends a statement, and leaves the
// transaction as it was. The filter's statements run on a context of their
// own, cut from the request's so that a cancel cannot stop its savepoint's
// rollback, so without the check an ended request would run its whole
// filter, for nobody, and get its matches back.
func TestTaskIDsMatchingRunsNothingForAnEndedRequest(t *testing.T) {
	t.Parallel()
	_, pool, a, _, _ := filterDB(t)
	ctx := context.Background()
	err := pool.WithUser(ctx, a, func(tx pgx.Tx) error {
		before := readState(t, ctx, tx)
		ended, cancel := context.WithCancel(ctx)
		cancel()
		ids, err := store.TaskIDsMatching(ended, tx, mustParse(t, "true"), "UTC")
		assert.ErrorIs(t, err, context.Canceled)
		assert.Nil(t, ids)
		assert.Equal(t, before, readState(t, ctx, tx))
		return nil
	})
	require.NoError(t, err)
}
