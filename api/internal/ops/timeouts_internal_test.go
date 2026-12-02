package ops

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/wire"
)

// A filter runs under its own 2-second statement timeout, set inside its
// savepoint; rolling the savepoint back, whether the filter succeeded,
// failed or timed out, leaves the list's transaction with its own 9-second
// statement timeout and 5-second lock timeout (internal/db), not with none.
func TestAFiltersTimeoutGivesWayToTheTransactions(t *testing.T) {
	t.Parallel()
	env := newOpsEnv(t)
	ctx := context.Background()
	_, err := env.o.CreateTask(ctx, env.a, wire.TaskCreate{Title: "t"})
	require.NoError(t, err)

	type settings struct{ statement, lock string }
	var seen []settings
	env.o.runFilter = func(ctx context.Context, tx pgx.Tx, expr filter.Expr, tz string) ([]uuid.UUID, error) {
		var s settings
		ids, err := store.TaskIDsMatching(ctx, tx, expr, tz)
		require.NoError(t, tx.QueryRow(ctx,
			`SELECT current_setting('statement_timeout'), current_setting('lock_timeout')`).Scan(&s.statement, &s.lock))
		seen = append(seen, s)
		return ids, err
	}
	for _, where := range []string{"true", "1/0 = 1"} {
		_, _ = env.o.ListTasks(ctx, env.a, wire.TaskListParams{Where: &where})
	}

	// And one that times out: the owner holds a lock on a table api.tasks
	// reads, so the filter waits until its own 2-second timeout, well before
	// the transaction's lock timeout.
	lock, err := env.tdb.Owner.Begin(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = lock.Rollback(ctx) })
	_, err = lock.Exec(ctx, `LOCK TABLE gray.labels IN ACCESS EXCLUSIVE MODE`)
	require.NoError(t, err)
	start := time.Now()
	where := "true"
	_, err = env.o.ListTasks(ctx, env.a, wire.TaskListParams{Where: &where})
	require.Error(t, err)
	assert.Less(t, time.Since(start), 4*time.Second, "the filter's own timeout ended it")
	// Its own 2-second timeout, normally; under heavy load the store's
	// 3-second bound from the server's side can end it first, which is the
	// server's error. Either way the savepoint is rolled back.
	if e := codeOf(t, err); e.Code == CodeValidation {
		assert.Contains(t, e.Fields["where"], "This filter took too long", "%v", err)
	} else {
		assert.Equal(t, CodeDatabase, e.Code, "%v", err)
	}
	require.NoError(t, lock.Rollback(ctx))

	require.Len(t, seen, 3)
	for _, s := range seen {
		assert.Equal(t, settings{statement: "9s", lock: "5s"}, s)
	}
}
