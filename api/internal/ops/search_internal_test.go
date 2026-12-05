package ops

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/wire"
)

// A title search runs no filter and so takes no filter turn: with every
// turn held, A's own and the rest of the process's, it answers at once
// rather than waiting the limiter's 10 s for BUSY. Like any list, it rolls
// the caller's overdue tasks forward first, and its result shows the roll.
func TestSearchTakesNoFilterTurn(t *testing.T) {
	t.Parallel()
	env := newOpsEnv(t)
	ctx := context.Background()
	o := env.o
	o.filters = newFilterLimiter(maxFiltersPerUser, maxFiltersTotal, 10*time.Second)
	o.runFilter = func(context.Context, pgx.Tx, filter.Expr, string) ([]uuid.UUID, error) {
		t.Error("a title search ran a filter")
		return nil, errors.New("no filter runs here")
	}
	rolled := seedOverdue(t, env.tdb, env.a, 1, 3, "FREQ=DAILY")[0]
	me, err := o.Me(ctx, env.a)
	require.NoError(t, err)

	release, err := o.limiter().acquire(ctx, env.a)
	require.NoError(t, err)
	t.Cleanup(release)
	for range maxFiltersTotal - 1 {
		r, err := o.limiter().acquire(ctx, env.tdb.NewUser(t, "UTC"))
		require.NoError(t, err)
		t.Cleanup(r)
	}

	start := time.Now()
	q := "o1"
	list, err := o.ListTasks(ctx, env.a, wire.TaskListParams{Q: &q})
	require.NoError(t, err)
	assert.Less(t, time.Since(start), 5*time.Second, "the search waited for a turn")
	require.Len(t, list, 1)
	assert.Equal(t, rolled, list[0].ID)
	assert.Equal(t, me.Today, *list[0].DueDate, "the search sees the roll")
	assert.Equal(t, 1, ownerCount(t, env.tdb, `SELECT count(*) FROM gray.task_events`))

	// The limiter is as the test left it: A's one turn, and no waiter.
	o.filters.mu.Lock()
	assert.Equal(t, 1, o.filters.users[env.a].refs)
	o.filters.mu.Unlock()
	assert.Equal(t, maxFiltersTotal, len(o.filters.total))

	// A search's text is never logged, whatever it finds or however it is
	// refused.
	const marker = "zq-search-marker"
	for _, text := range []string{marker, marker + strings.Repeat("x", 101), "%" + marker} {
		_, _ = o.ListTasks(ctx, env.a, wire.TaskListParams{Q: &text})
	}
	assert.NotContains(t, env.logs.String(), marker)
}
