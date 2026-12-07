package ops

import (
	"context"
	"errors"
	"sync"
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
	"github.com/eswan18/gray/api/wire"
)

// The filter limiter is wired with its limits, the same for an Ops not
// made by New, and its refusal is errFilterBusy, which ListTasks answers
// as BUSY. How it hands out turns is internal/slots' and its tests'.
func TestLimiterDefaults(t *testing.T) {
	assert.Equal(t, 1, maxFiltersPerUser)
	assert.Equal(t, 4, maxFiltersTotal)
	assert.Equal(t, 2*time.Second, filterWait)
	for _, l := range []*filterLimiter{New(nil).limiter(), (&Ops{}).limiter()} {
		perUser, total, wait := l.Limits()
		assert.Equal(t, 1, perUser)
		assert.Equal(t, 4, total)
		assert.Equal(t, 2*time.Second, wait)
	}

	l := newFilterLimiter(1, 4, 0)
	a := uuid.New()
	release, err := l.acquire(context.Background(), a)
	require.NoError(t, err)
	_, err = l.acquire(context.Background(), a)
	assert.ErrorIs(t, err, errFilterBusy)
	release()
}

// ListTasks takes its turn before it runs a filter, the default filter
// included: with A's first list held inside its filter, A's second is
// refused as busy after the wait, while B's runs; with four users' lists
// held, a fifth user's is refused.
func TestListTasksTakesTurns(t *testing.T) {
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	o := New(pool)
	o.filters = newFilterLimiter(maxFiltersPerUser, maxFiltersTotal, 300*time.Millisecond)
	var mu sync.Mutex
	held := map[uuid.UUID]chan struct{}{} // users whose filter waits on the channel
	entered := make(chan uuid.UUID, 10)
	o.runFilter = func(ctx context.Context, tx pgx.Tx, expr filter.Expr, tz string) ([]uuid.UUID, error) {
		var user uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT gray.current_user_id()`).Scan(&user); err != nil {
			return nil, err
		}
		mu.Lock()
		wait := held[user]
		mu.Unlock()
		if wait != nil {
			entered <- user
			<-wait
		}
		return store.TaskIDsMatching(ctx, tx, expr, tz)
	}
	// Every held filter is let go when the test ends, even when it fails
	// early, so that no goroutine keeps a connection the pool's cleanup
	// would wait for.
	var lets []func()
	t.Cleanup(func() {
		for _, let := range lets {
			let()
		}
	})
	hold := func(user uuid.UUID) (done chan error, proceed func()) {
		ch := make(chan struct{})
		var once sync.Once
		proceed = func() { once.Do(func() { close(ch) }) }
		lets = append(lets, proceed)
		mu.Lock()
		held[user] = ch
		mu.Unlock()
		done = make(chan error, 1)
		go func() {
			_, err := o.ListTasks(ctx, user, wire.TaskListParams{})
			done <- err
		}()
		select {
		case got := <-entered:
			require.Equal(t, user, got)
		case err := <-done:
			t.Fatalf("the list ended before its filter ran: %v", err)
		case <-time.After(10 * time.Second):
			t.Fatal("the list never reached its filter")
		}
		mu.Lock()
		delete(held, user)
		mu.Unlock()
		return done, proceed
	}
	// A list refused for want of a turn is BUSY, not a mistake in the
	// request: no field is blamed, whether the list is the default one or
	// names a filter.
	busyWith := func(user uuid.UUID, p wire.TaskListParams) {
		t.Helper()
		start := time.Now()
		_, err := o.ListTasks(ctx, user, p)
		var e *Error
		require.True(t, errors.As(err, &e), "%v", err)
		assert.Equal(t, CodeBusy, e.Code)
		assert.Equal(t, "BUSY", e.Code)
		assert.Empty(t, e.Fields)
		assert.Contains(t, e.Message, "busy running other filters")
		assert.GreaterOrEqual(t, time.Since(start), 300*time.Millisecond)
		assert.Less(t, time.Since(start), 2*time.Second)
	}
	busy := func(user uuid.UUID) {
		t.Helper()
		busyWith(user, wire.TaskListParams{})
	}

	a, b := tdb.NewUser(t, "UTC"), tdb.NewUser(t, "UTC")
	doneA, proceedA := hold(a)
	busy(a)
	where := "priority = 1"
	busyWith(a, wire.TaskListParams{Where: &where})
	var saved wire.SavedFilter
	saved, err = o.CreateFilter(ctx, a, wire.FilterCreate{Name: "p1", Where: where})
	require.NoError(t, err)
	busyWith(a, wire.TaskListParams{FilterID: &saved.ID})
	_, err = o.ListTasks(ctx, b, wire.TaskListParams{Where: new(string)})
	require.NoError(t, err)

	var proceeds []func()
	var dones []chan error
	for range 3 {
		d, p := hold(tdb.NewUser(t, "UTC"))
		dones, proceeds = append(dones, d), append(proceeds, p)
	}
	busy(b)
	busy(tdb.NewUser(t, "UTC"))

	proceedA()
	require.NoError(t, <-doneA)
	for i := range proceeds {
		proceeds[i]()
		require.NoError(t, <-dones[i])
	}
	_, err = o.ListTasks(ctx, a, wire.TaskListParams{})
	require.NoError(t, err)
	assert.Zero(t, o.filters.Keys())
	assert.Zero(t, o.filters.InUse())
}
