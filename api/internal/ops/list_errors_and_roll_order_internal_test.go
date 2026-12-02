package ops

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/rules"
	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/wire"
)

// logLines are the JSON lines of logs at level.
func logLines(t *testing.T, logs, level string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &m), line)
		if m["level"] == level {
			out = append(out, m)
		}
	}
	return out
}

// A schema that is not what the server expects, as after a broken deploy,
// is the server's error, not the filter's: with api.tasks renamed, the
// default list and a where list are each a DATABASE_ERROR, logged at ERROR
// with the SQLSTATE and routine and nothing else of the database's.
func TestAMissingViewIsTheServersError(t *testing.T) {
	t.Parallel()
	env := newOpsEnv(t)
	ctx := context.Background()
	_, err := env.o.CreateTask(ctx, env.a, wire.TaskCreate{Title: "t"})
	require.NoError(t, err)

	// The view belongs to gray_views, which needs USAGE and CREATE on the
	// schema, neither of which it holds, to rename it; this database is the
	// test's own.
	tx, err := env.tdb.Owner.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	for _, sql := range []string{
		`GRANT USAGE, CREATE ON SCHEMA api TO gray_views`,
		`SET LOCAL ROLE gray_views`,
		`ALTER VIEW api.tasks RENAME TO tasks_renamed`,
		`RESET ROLE`,
		`REVOKE USAGE, CREATE ON SCHEMA api FROM gray_views`,
	} {
		_, err := tx.Exec(ctx, sql)
		require.NoError(t, err, sql)
	}
	require.NoError(t, tx.Commit(ctx))

	where := "title = 't'"
	for _, p := range []wire.TaskListParams{{}, {Where: &where}} {
		_, err := env.o.ListTasks(ctx, env.a, p)
		assert.Equal(t, CodeDatabase, codeOf(t, err).Code)
	}
	errs := logLines(t, env.logs.String(), "ERROR")
	require.Len(t, errs, 1, "one line, through the once-a-second gate")
	assert.Equal(t, "42P01", errs[0]["sqlstate"])
	assert.NotEmpty(t, errs[0]["routine"])
	assert.NotContains(t, env.logs.String(), "tasks_renamed")
	assert.NotContains(t, env.logs.String(), `"api.tasks"`)
}

// The default list runs the server's own filter, so it never reports a
// filter error on where, about a filter the caller did not give. That the
// filter failed for what it says is the server's fault: a DATABASE_ERROR,
// logged at ERROR. That it matched too many tasks or took too long is the
// size of the caller's data: the same VALIDATION_ERROR a where gets, but
// with no fields, saying how to narrow the list, and not logged as an
// error. A where that fails in the same ways is the caller's, on where.
func TestTheDefaultListNeverReportsAFilterError(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		cause   error
		code    string
		message string
	}{
		"run error":     {&store.FilterRunError{Code: "22012", Message: "division by zero"}, CodeDatabase, "Database error"},
		"too many":      {store.ErrTooManyMatches, CodeValidation, "The default filter matches too many tasks; narrow the list with where or project_id"},
		"took too long": {store.ErrFilterTimeout, CodeValidation, "The default filter took too long; narrow the list with where or project_id"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			env := newOpsEnv(t)
			ctx := context.Background()
			env.o.runFilter = func(context.Context, pgx.Tx, filter.Expr, string) ([]uuid.UUID, error) { return nil, c.cause }

			blank := "   "
			for _, p := range []wire.TaskListParams{{}, {Where: &blank}} {
				_, err := env.o.ListTasks(ctx, env.a, p)
				e := codeOf(t, err)
				assert.Equal(t, c.code, e.Code)
				assert.Equal(t, c.message, e.Message)
				assert.Empty(t, e.Fields)
			}
			errs := logLines(t, env.logs.String(), "ERROR")
			if c.code == CodeDatabase {
				require.Len(t, errs, 1)
				assert.Equal(t, "list tasks", errs[0]["op"])
				assert.Equal(t, true, errs[0]["default_filter"])
			} else {
				assert.Empty(t, errs, "the size of the caller's data is no error of the server's")
			}

			where := "true"
			_, err := env.o.ListTasks(ctx, env.a, wire.TaskListParams{Where: &where})
			e := codeOf(t, err)
			assert.Equal(t, CodeValidation, e.Code)
			assert.Contains(t, e.Fields, "where")
		})
	}
}

// Roll-forward looks at the most recently overdue tasks first, so tasks
// overdue for a long time, slow to search, cannot keep it from moving the
// rest: with each search slowed to 30ms and a 100ms budget, a task two days
// overdue moves in the first roll although ten tasks are overdue longer.
func TestRollLooksAtTheMostRecentlyOverdueFirst(t *testing.T) {
	t.Parallel()
	env := newOpsEnv(t)
	ctx := context.Background()
	seedOverdue(t, env.tdb, env.a, 10, 1000, "FREQ=DAILY")
	recent := seedOverdue(t, env.tdb, env.a, 1, 2, "FREQ=DAILY")[0]
	env.o.rollBudget = 100 * time.Millisecond
	env.o.rollSearch = func(rule string, due, today time.Time) (time.Time, bool, error) {
		time.Sleep(30 * time.Millisecond)
		return rules.FirstOnOrAfter(rule, due, today)
	}
	n, err := env.o.RollOverdue(ctx, env.a)
	require.NoError(t, err)
	assert.Less(t, n, 11)
	assert.Equal(t, 1, ownerCount(t, env.tdb, `SELECT count(*) FROM gray.task_events WHERE task_id = $1`, recent))

	// Unslowed, the next roll moves the rest.
	env.o.rollSearch = nil
	_, err = env.o.RollOverdue(ctx, env.a)
	require.NoError(t, err)
	assert.Equal(t, 11, ownerCount(t, env.tdb, `SELECT count(*) FROM gray.task_events`))
}

// The roll pages through the overdue tasks in its order: 260 tasks whose
// rules it cannot read, due one to three days ago, fill more than its first
// page, and the five movable tasks due five days ago, on the second page,
// still move in the same roll.
func TestRollPagesInItsOrder(t *testing.T) {
	t.Parallel()
	env := newOpsEnv(t)
	ctx := context.Background()
	seedOverdue(t, env.tdb, env.a, 100, 1, "FREQ=HOURLY")
	seedOverdue(t, env.tdb, env.a, 100, 2, "FREQ=HOURLY")
	seedOverdue(t, env.tdb, env.a, 60, 3, "FREQ=HOURLY")
	movable := seedOverdue(t, env.tdb, env.a, 5, 5, "FREQ=DAILY")
	// 265 searches: the paging is under test, not the time budget, which
	// they can use up under the race detector on a slow machine.
	env.o.rollBudget = time.Hour
	n, err := env.o.RollOverdue(ctx, env.a)
	require.NoError(t, err)
	assert.Equal(t, 5, n)
	assert.Equal(t, 5, ownerCount(t, env.tdb, `SELECT count(*) FROM gray.task_events WHERE task_id = ANY($1)`, movable))
}

// A filter's own mistake is the caller's, and is logged only at DEBUG, by
// its SQLSTATE.
func TestAFiltersMistakeIsLoggedAtDebug(t *testing.T) {
	t.Parallel()
	env := newOpsEnv(t)
	ctx := context.Background()
	_, err := env.o.CreateTask(ctx, env.a, wire.TaskCreate{Title: "secret title"})
	require.NoError(t, err)
	where := "title::integer = 1"
	_, err = env.o.ListTasks(ctx, env.a, wire.TaskListParams{Where: &where})
	assert.Equal(t, CodeValidation, codeOf(t, err).Code)

	assert.Empty(t, logLines(t, env.logs.String(), "ERROR"))
	var found bool
	for _, line := range logLines(t, env.logs.String(), "DEBUG") {
		if line["sqlstate"] == "22P02" {
			found = true
			assert.Equal(t, "list tasks", line["op"])
		}
	}
	assert.True(t, found, "a DEBUG line with the SQLSTATE: %s", env.logs.String())
	assert.NotContains(t, env.logs.String(), "secret")
	assert.NotContains(t, env.logs.String(), "integer")
}
