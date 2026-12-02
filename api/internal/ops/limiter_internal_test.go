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

func TestLimiterDefaults(t *testing.T) {
	assert.Equal(t, 1, maxFiltersPerUser)
	assert.Equal(t, 4, maxFiltersTotal)
	assert.Equal(t, 2*time.Second, filterWait)
	l := New(nil).limiter()
	assert.Equal(t, 1, l.perUser)
	assert.Equal(t, 4, cap(l.total))
	assert.Equal(t, 2*time.Second, l.wait)
	// An Ops not made by New gets the same.
	assert.Equal(t, 4, cap((&Ops{}).limiter().total))
}

func TestLimiterOnePerUser(t *testing.T) {
	ctx := context.Background()
	l := newFilterLimiter(1, 4, 100*time.Millisecond)
	a, b := uuid.New(), uuid.New()
	release, err := l.acquire(ctx, a)
	require.NoError(t, err)

	start := time.Now()
	_, err = l.acquire(ctx, a)
	assert.ErrorIs(t, err, errFilterBusy)
	assert.GreaterOrEqual(t, time.Since(start), 100*time.Millisecond)
	assert.Less(t, time.Since(start), time.Second, "the wait is bounded")

	// Another user is not held up.
	releaseB, err := l.acquire(ctx, b)
	require.NoError(t, err)
	releaseB()

	// A waiting request gets the turn when it is given back. The wait is
	// long, so that a busy machine's late release still comes within it,
	// and the release is over before the limiter is read: it gives the slot
	// back before it forgets the user, and the waiter can run in between.
	released := make(chan struct{})
	go func() {
		defer close(released)
		time.Sleep(20 * time.Millisecond)
		release()
	}()
	l.wait = 10 * time.Second
	again, err := l.acquire(ctx, a)
	require.NoError(t, err)
	again()
	again() // a second release changes nothing
	<-released

	assert.Empty(t, l.users, "a user's slots are dropped when nobody holds or waits for them")
	assert.Zero(t, len(l.total))
}

func TestLimiterFourInAll(t *testing.T) {
	ctx := context.Background()
	l := newFilterLimiter(1, 4, 100*time.Millisecond)
	var releases []func()
	for range 4 {
		r, err := l.acquire(ctx, uuid.New())
		require.NoError(t, err)
		releases = append(releases, r)
	}
	start := time.Now()
	_, err := l.acquire(ctx, uuid.New())
	assert.ErrorIs(t, err, errFilterBusy)
	assert.Less(t, time.Since(start), time.Second)
	// A refused request leaves nothing held.
	assert.Len(t, l.users, 4)
	assert.Equal(t, 4, len(l.total))

	releases[0]()
	r, err := l.acquire(ctx, uuid.New())
	require.NoError(t, err)
	r()
	for _, r := range releases[1:] {
		r()
	}
	assert.Empty(t, l.users)
	assert.Zero(t, len(l.total))
}

// A free slot is taken even when the wait has run out too, as it has for a
// list a starved CPU delayed past its wait before it reached the limiter:
// with no wait at all, every turn of an idle limiter is given. (select picks
// at random among ready cases; without taking a free slot first, three in
// four of these were refused.)
func TestLimiterTakesAFreeSlotWhateverTheWait(t *testing.T) {
	l := newFilterLimiter(1, 1, 0)
	for i := range 200 {
		release, err := l.acquire(context.Background(), uuid.New())
		require.NoError(t, err, "turn %d", i)
		release()
	}
	assert.Empty(t, l.users)
	assert.Zero(t, len(l.total))
}

func TestLimiterStopsWaitingWhenTheRequestEnds(t *testing.T) {
	l := newFilterLimiter(1, 1, time.Minute)
	a := uuid.New()
	release, err := l.acquire(context.Background(), a)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err = l.acquire(ctx, a)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	_, err = l.acquire(ctx, uuid.New()) // waiting on the total
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	release()
	assert.Empty(t, l.users)
	assert.Zero(t, len(l.total))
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
	assert.Empty(t, o.filters.users)
	assert.Zero(t, len(o.filters.total))
}
