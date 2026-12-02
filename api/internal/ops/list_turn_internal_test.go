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
	"github.com/eswan18/gray/api/wire"
)

// A list waits for its filter's turn holding no database connection, so one
// user's burst of lists cannot take the pool from everyone else. With A's
// one turn held, fifty of A's filtered lists wait for it with no
// transaction open, and B's list runs at once. Each of A's lists, once it
// has its turn, still sees what the roll before it moved.
func TestListWaitsForItsTurnHoldingNoConnection(t *testing.T) {
	t.Parallel()
	env := newOpsEnv(t)
	ctx := context.Background()
	o := env.o
	o.filters = newFilterLimiter(maxFiltersPerUser, maxFiltersTotal, 10*time.Second)
	b := env.tdb.NewUser(t, "UTC")
	rolled := seedOverdue(t, env.tdb, env.a, 1, 3, "FREQ=DAILY")[0]
	me, err := o.Me(ctx, env.a)
	require.NoError(t, err)

	release, err := o.limiter().acquire(ctx, env.a)
	require.NoError(t, err)
	t.Cleanup(release) // a second release changes nothing

	const n = 50
	type result struct {
		list []wire.Task
		err  error
	}
	results := make(chan result, n)
	where := "true"
	for range n {
		go func() {
			list, err := o.ListTasks(ctx, env.a, wire.TaskListParams{Where: &where})
			results <- result{list, err}
		}()
	}
	// Every one of them gets as far as waiting for the turn.
	waiting := func() int {
		o.filters.mu.Lock()
		defer o.filters.mu.Unlock()
		if u := o.filters.users[env.a]; u != nil {
			return u.refs - 1 // less the holder
		}
		return 0
	}
	for deadline := time.Now().Add(10 * time.Second); waiting() < n && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	assert.Equal(t, n, waiting(), "lists waiting for the turn")

	// gray_app sees the state of its own sessions: count those in this
	// database inside a transaction, other than this one.
	var inTx int
	require.NoError(t, env.tdb.App.QueryRow(ctx, `
		SELECT count(*) FROM pg_stat_activity
		WHERE datname = current_database() AND usename = current_user
		  AND xact_start IS NOT NULL AND pid <> pg_backend_pid()`).Scan(&inTx))
	assert.LessOrEqual(t, inTx, maxFiltersPerUser, "connections in a transaction while the lists wait")

	// Had it waited for A's turn, which A holds until release below, it would
	// have waited the limiter's 10 s; 5 s leaves a busy machine room.
	start := time.Now()
	_, err = o.ListTasks(ctx, b, wire.TaskListParams{})
	require.NoError(t, err)
	assert.Less(t, time.Since(start), 5*time.Second, "B's list waited for A's")

	release()
	for range n {
		r := <-results
		require.NoError(t, r.err)
		require.Len(t, r.list, 1)
		assert.Equal(t, rolled, r.list[0].ID)
		assert.Equal(t, me.Today, *r.list[0].DueDate, "the list sees the roll")
	}
	assert.Equal(t, 1, ownerCount(t, env.tdb, `SELECT count(*) FROM gray.task_events`))
	assert.Empty(t, o.filters.users)
	assert.Zero(t, len(o.filters.total))
}

// A list whose filter run panics gives its turn back as the panic passes,
// so the next list is not refused as busy.
func TestListGivesItsTurnBackWhenItPanics(t *testing.T) {
	t.Parallel()
	env := newOpsEnv(t)
	ctx := context.Background()
	o := env.o
	o.filters = newFilterLimiter(maxFiltersPerUser, maxFiltersTotal, 300*time.Millisecond)
	o.runFilter = func(context.Context, pgx.Tx, filter.Expr, string) ([]uuid.UUID, error) {
		panic("the filter runner failed")
	}
	func() {
		defer func() { assert.Equal(t, "the filter runner failed", recover()) }()
		_, _ = o.ListTasks(ctx, env.a, wire.TaskListParams{})
	}()
	assert.Empty(t, o.filters.users)
	assert.Zero(t, len(o.filters.total))

	o.runFilter = nil
	_, err := o.ListTasks(ctx, env.a, wire.TaskListParams{})
	require.NoError(t, err)
}
