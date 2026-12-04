package ops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/rules"
	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/internal/testdb"
	"github.com/eswan18/gray/api/wire"
)

// syncBuffer is a bytes.Buffer safe for a logger used from several
// goroutines.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// opsEnv is a database, an Ops on a pool in QueryExecModeExec with its log
// in a buffer, and user A.
type opsEnv struct {
	tdb  *testdb.DB
	o    *Ops
	logs *syncBuffer
	a    uuid.UUID
}

func newOpsEnv(t *testing.T) *opsEnv {
	t.Helper()
	tdb := testdb.Fresh(t)
	pool, err := db.Open(context.Background(), tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	o := New(pool)
	// A test that is about the filter's timeout sets its own runner
	// (timeouts_internal_test.go); the rest are not (review M8).
	GenerousFilterTime(o)
	logs := &syncBuffer{}
	o.log = slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	a := tdb.NewUser(t, "UTC")
	// The tests on opsEnv seed and assert dates from A's today, which the
	// roll reads again: keep it away from midnight.
	AwayFromMidnight(t, tdb, a)
	return &opsEnv{tdb: tdb, o: o, logs: logs, a: a}
}

func codeOf(t *testing.T, err error) *Error {
	t.Helper()
	var e *Error
	require.True(t, errors.As(err, &e), "%v", err)
	return e
}

// The run-time mistakes of a valid filter are the user's, and are not
// logged as the server's.
func TestFilterMistakesAreNotLoggedAsErrors(t *testing.T) {
	t.Parallel()
	env := newOpsEnv(t)
	ctx := context.Background()
	_, err := env.o.CreateTask(ctx, env.a, wire.TaskCreate{Title: "t"})
	require.NoError(t, err)
	for _, where := range []string{
		"due_date::integer = 1", "is_ready::date IS NULL", "id::integer = 1", "priority::boolean",
		"date_trunc('week', make_interval(0,0,0,1)) IS NULL", "1/0 = 1", "title::integer = 1",
	} {
		_, err := env.o.ListTasks(ctx, env.a, wire.TaskListParams{Where: &where})
		assert.Equal(t, CodeValidation, codeOf(t, err).Code, where)
	}
	assert.NotContains(t, env.logs.String(), `"level":"ERROR"`)
}

// A filter run that fails for a reason that is the server's is a
// DATABASE_ERROR, logged without the database's message, and at most about
// once a second however often it happens. The clock stands still while ten
// lists fail, as it would on a machine quick enough to run them within a
// second, and then moves on 1.1 s.
func TestServerFilterErrorsAreLoggedAtMostOnceASecond(t *testing.T) {
	t.Parallel()
	env := newOpsEnv(t)
	ctx := context.Background()
	var mu sync.Mutex
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	env.o.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	env.o.runFilter = func(context.Context, pgx.Tx, filter.Expr, string) ([]uuid.UUID, error) {
		return nil, fmt.Errorf("%w: %w", store.ErrFilterFailed,
			&pgconn.PgError{Code: "42501", Message: "permission denied " + marker, Routine: "aclcheck_error"})
	}
	errorLines := func() int { return strings.Count(env.logs.String(), `"level":"ERROR"`) }
	for range 10 {
		_, err := env.o.ListTasks(ctx, env.a, wire.TaskListParams{})
		assert.Equal(t, CodeDatabase, codeOf(t, err).Code)
	}
	assert.Equal(t, 1, errorLines())
	assert.Contains(t, env.logs.String(), `"sqlstate":"42501"`)
	assert.NotContains(t, env.logs.String(), marker)

	mu.Lock()
	now = now.Add(1100 * time.Millisecond)
	mu.Unlock()
	_, err := env.o.ListTasks(ctx, env.a, wire.TaskListParams{})
	assert.Equal(t, CodeDatabase, codeOf(t, err).Code)
	assert.Equal(t, 2, errorLines())
	assert.Contains(t, env.logs.String(), `"suppressed":9`)
}

// A saved filter's timeout and too many matches are reported on filter_id,
// naming it.
func TestSavedFilterLimitsNameTheFilter(t *testing.T) {
	t.Parallel()
	env := newOpsEnv(t)
	ctx := context.Background()
	f, err := env.o.CreateFilter(ctx, env.a, wire.FilterCreate{Name: "Big", Where: "true"})
	require.NoError(t, err)
	for _, cause := range []error{store.ErrFilterTimeout, store.ErrTooManyMatches} {
		env.o.runFilter = func(context.Context, pgx.Tx, filter.Expr, string) ([]uuid.UUID, error) { return nil, cause }
		_, err := env.o.ListTasks(ctx, env.a, wire.TaskListParams{FilterID: &f.ID})
		e := codeOf(t, err)
		assert.Equal(t, CodeValidation, e.Code)
		require.Contains(t, e.Fields, "filter_id")
		assert.NotContains(t, e.Fields, "where")
		assert.Contains(t, e.Message, `"Big"`)
		assert.NotContains(t, e.Fields["filter_id"][0], "Big", "the name once, in the message")
	}
}

// seedOverdue inserts n bump_next tasks for user, due days before today
// with rule, as the owner, and returns their ids.
func seedOverdue(t *testing.T, tdb *testdb.DB, user uuid.UUID, n, days int, rule string) []uuid.UUID {
	t.Helper()
	ctx := context.Background()
	rows, err := tdb.Owner.Query(ctx, `
		INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by, due_date, rrule, repeat_mode)
		SELECT u.personal_project_id, 'o' || g, 'bump_next', u.id,
		       (now() AT TIME ZONE u.timezone)::date - $3::int, $4, 'schedule'
		FROM gray.users u, generate_series(1, $2::int) g WHERE u.id = $1
		RETURNING id`, user, n, days, rule)
	require.NoError(t, err)
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	require.NoError(t, err)
	require.Len(t, ids, n)
	return ids
}

func ownerCount(t *testing.T, tdb *testdb.DB, sql string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, tdb.Owner.QueryRow(context.Background(), sql, args...).Scan(&n))
	return n
}

// waitForALockWait waits until one of gray_app's statements in tdb's
// database waits on a lock, failing the test after 10 seconds. It asks as
// gray_app, which sees its own sessions' wait events, as the owner does not.
func waitForALockWait(t *testing.T, tdb *testdb.DB, msg string) {
	t.Helper()
	require.Eventually(t, func() bool {
		var waiting int
		require.NoError(t, tdb.App.QueryRow(context.Background(), `
			SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND usename = current_user
			  AND wait_event_type = 'Lock' AND pid <> pg_backend_pid()`).Scan(&waiting))
		return waiting > 0
	}, 10*time.Second, 5*time.Millisecond, msg)
}

// A roll that runs out of its time budget stops searching, and what it
// moved so far is applied and committed; the next roll goes on.
func TestRollBudgetCommitsPartialWork(t *testing.T) {
	t.Parallel()
	env := newOpsEnv(t)
	ctx := context.Background()
	seedOverdue(t, env.tdb, env.a, 10, 3, "FREQ=DAILY")
	env.o.rollBudget = 100 * time.Millisecond
	env.o.rollSearch = func(rule string, due, today time.Time) (time.Time, bool, error) {
		time.Sleep(30 * time.Millisecond)
		return rules.FirstOnOrAfter(rule, due, today)
	}
	n, err := env.o.RollOverdue(ctx, env.a)
	require.NoError(t, err)
	assert.Greater(t, n, 0)
	assert.Less(t, n, 10)
	assert.Equal(t, n, ownerCount(t, env.tdb, `SELECT count(*) FROM gray.task_events`))
	moved := ownerCount(t, env.tdb, `SELECT count(*) FROM gray.tasks t JOIN gray.users u ON u.id = t.created_by
		WHERE t.due_date = (now() AT TIME ZONE u.timezone)::date`)
	assert.Equal(t, n, moved)

	total := n
	for total < 10 {
		n, err := env.o.RollOverdue(ctx, env.a)
		require.NoError(t, err)
		require.Greater(t, n, 0)
		total += n
	}
	assert.Equal(t, 10, ownerCount(t, env.tdb, `SELECT count(*) FROM gray.task_events`))
}

// Only the searches count against the budget, not the time the roll waits
// for the database: a roll whose first page waits on a lock for three times
// its budget still moves every task it finds. When the wait counted, it
// moved one task a roll, which is what a slow CI runner showed.
func TestRollBudgetCountsOnlyTheSearches(t *testing.T) {
	t.Parallel()
	env := newOpsEnv(t)
	ctx := context.Background()
	seedOverdue(t, env.tdb, env.a, 3, 3, "FREQ=DAILY")
	env.o.rollBudget = 100 * time.Millisecond

	// The owner holds a lock on gray.tasks, which the roll's page reads and
	// GetMe, before it, does not.
	lock, err := env.tdb.Owner.Begin(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = lock.Rollback(ctx) })
	_, err = lock.Exec(ctx, `LOCK TABLE gray.tasks IN ACCESS EXCLUSIVE MODE`)
	require.NoError(t, err)
	type result struct {
		n   int
		err error
	}
	done := make(chan result, 1)
	go func() {
		n, err := env.o.RollOverdue(ctx, env.a)
		done <- result{n, err}
	}()
	// Once the roll waits on the lock, it waits 300 ms more.
	waitForALockWait(t, env.tdb, "the roll never waited on the lock")
	time.Sleep(300 * time.Millisecond)
	require.NoError(t, lock.Rollback(ctx))

	got := <-done
	require.NoError(t, got.err)
	assert.Equal(t, 3, got.n)
}

// The roll locks only the rows it moves: a task it looked at and could not
// move, and one whose rule has ended, which it does not even look at, can
// be edited while the roll's transaction is still open; the moved one
// cannot.
func TestRollLocksOnlyWhatItMoves(t *testing.T) {
	t.Parallel()
	env := newOpsEnv(t)
	ctx := context.Background()
	movable := seedOverdue(t, env.tdb, env.a, 1, 3, "FREQ=DAILY")[0]
	unreadable := seedOverdue(t, env.tdb, env.a, 1, 5, "FREQ=HOURLY")[0]
	ended := seedOverdue(t, env.tdb, env.a, 1, 30, "FREQ=DAILY;UNTIL=20000101")[0]
	var searched []string
	env.o.rollSearch = func(rule string, due, today time.Time) (time.Time, bool, error) {
		searched = append(searched, rule)
		return rules.FirstOnOrAfter(rule, due, today)
	}

	edit := func(id uuid.UUID) error {
		tx, err := env.tdb.Owner.Begin(ctx)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback(ctx) }()
		_, err = tx.Exec(ctx, `SET LOCAL lock_timeout = '300ms'`)
		require.NoError(t, err)
		_, err = tx.Exec(ctx, `UPDATE gray.tasks SET title = 'edited' WHERE id = $1`, id)
		return err
	}
	err := env.o.pool.WithUser(ctx, env.a, func(tx pgx.Tx) error {
		me, err := store.GetMe(ctx, tx)
		require.NoError(t, err)
		n, err := env.o.roll(ctx, tx, me.Today)
		require.NoError(t, err)
		assert.Equal(t, 1, n)
		assert.NoError(t, edit(unreadable))
		assert.NoError(t, edit(ended))
		err = edit(movable)
		v, ok := db.AsViolation(err)
		require.True(t, ok, "%v", err)
		var pgErr *pgconn.PgError
		require.True(t, errors.As(err, &pgErr))
		assert.Equal(t, "55P03", pgErr.Code, v.Kind.String())
		return nil
	})
	require.NoError(t, err)
	// Most recently due first: the movable task, due three days ago, then the
	// unreadable one, due five days ago.
	assert.Equal(t, []string{"FREQ=DAILY", "FREQ=HOURLY"}, searched, "the ended rule is never searched")
}

// ListTasks rolls before it takes its turn of the filter limiter, so the
// roll's work never holds a turn.
func TestListRollsBeforeTakingItsTurn(t *testing.T) {
	t.Parallel()
	env := newOpsEnv(t)
	ctx := context.Background()
	seedOverdue(t, env.tdb, env.a, 3, 3, "FREQ=DAILY")
	var held []int
	env.o.rollSearch = func(rule string, due, today time.Time) (time.Time, bool, error) {
		held = append(held, len(env.o.filters.total))
		return rules.FirstOnOrAfter(rule, due, today)
	}
	ran := false
	env.o.runFilter = func(ctx context.Context, tx pgx.Tx, expr filter.Expr, tz string) ([]uuid.UUID, error) {
		ran = true
		assert.Equal(t, 1, len(env.o.filters.total), "the turn is held while the filter runs")
		return store.TaskIDsMatching(ctx, tx, expr, tz)
	}
	_, err := env.o.ListTasks(ctx, env.a, wire.TaskListParams{})
	require.NoError(t, err)
	assert.True(t, ran)
	assert.Equal(t, []int{0, 0, 0}, held)
	assert.Zero(t, len(env.o.filters.total))
}

// A request that ends while its filter runs keeps its turn until the
// database has finished with the filter, so the limiter counts the
// database's work, not the requests still waiting for it. The request ends
// once its filter waits in the database, not at a fixed time: a busy
// machine can take longer than any fixed time to get the filter there.
func TestFilterTurnLastsAsLongAsTheDatabaseWork(t *testing.T) {
	t.Parallel()
	env := newOpsEnv(t)
	env.o.runFilter = nil // the production runner: this test is about its 2-second timeout
	env.o.filters = newFilterLimiter(maxFiltersPerUser, maxFiltersTotal, 300*time.Millisecond)
	ctx := context.Background()

	// The owner holds a lock on a table api.tasks reads, so the filter waits
	// on it until its own 2-second timeout.
	lock, err := env.tdb.Owner.Begin(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = lock.Rollback(ctx) })
	_, err = lock.Exec(ctx, `LOCK TABLE gray.labels IN ACCESS EXCLUSIVE MODE`)
	require.NoError(t, err)

	short, cancel := context.WithCancel(ctx)
	defer cancel()
	start := time.Now()
	done := make(chan time.Duration, 1)
	go func() {
		_, _ = env.o.ListTasks(short, env.a, wire.TaskListParams{})
		done <- time.Since(start)
	}()

	waitForALockWait(t, env.tdb, "the filter never waited on the lock")
	cancel()
	_, err = env.o.ListTasks(ctx, env.a, wire.TaskListParams{})
	e := codeOf(t, err)
	assert.Equal(t, CodeBusy, e.Code, "the first request's turn ended with its context")
	assert.Contains(t, e.Message, "busy")

	elapsed := <-done
	assert.GreaterOrEqual(t, elapsed, 1900*time.Millisecond, "the turn lasted as long as the filter ran")
	assert.Less(t, elapsed, 4*time.Second)
	require.NoError(t, lock.Rollback(ctx))
	assert.Zero(t, len(env.o.filters.total))
}
