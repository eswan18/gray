package ops

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// heldBy is how many of user's own turns are taken now, by lists holding a
// turn and by lists that took their own and wait for one of the total.
func heldBy(l *filterLimiter, user uuid.UUID) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if u := l.users[user]; u != nil {
		return len(u.slots)
	}
	return 0
}

// A list takes its user's own turn first and then waits for one of the
// total. One that stops waiting, because the wait ran out or because its
// request ended, gives back its user's turn as well: kept, the user would
// be a turn short, their next list BUSY, until every list of theirs ended.
// Each case runs with b holding one turn, so b's entry, and a turn kept by
// mistake, outlive the list that gave up.
func TestAListThatStopsWaitingGivesBackItsOwnTurn(t *testing.T) {
	for name, wait := range map[string]func(t *testing.T, l *filterLimiter, b uuid.UUID) error{
		"the wait runs out": func(t *testing.T, l *filterLimiter, b uuid.UUID) error {
			_, err := l.acquire(context.Background(), b)
			assert.ErrorIs(t, err, errFilterBusy)
			return err
		},
		"the request ends": func(t *testing.T, l *filterLimiter, b uuid.UUID) error {
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() {
				_, err := l.acquire(ctx, b)
				done <- err
			}()
			// It has taken b's second turn, and the total has none: it waits.
			require.Eventually(t, func() bool { return heldBy(l, b) == 2 }, 5*time.Second, time.Millisecond,
				"b's second list never took its own turn")
			cancel()
			select {
			case err := <-done:
				assert.ErrorIs(t, err, context.Canceled)
				return err
			case <-time.After(5 * time.Second):
				t.Fatal("the list whose request ended was still waiting after 5s")
				return nil
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := newFilterLimiter(2, 2, 200*time.Millisecond)
			if name == "the request ends" {
				l.wait = time.Minute
			}
			a, b := uuid.New(), uuid.New()
			relA, err := l.acquire(context.Background(), a)
			require.NoError(t, err)
			relB, err := l.acquire(context.Background(), b)
			require.NoError(t, err)
			defer relB()
			require.Equal(t, 1, heldBy(l, b))

			require.Error(t, wait(t, l, b))
			assert.Equal(t, 1, heldBy(l, b), "b's list that stopped waiting kept the turn it took")

			relA()
			l.wait = 200 * time.Millisecond
			relB2, err := l.acquire(context.Background(), b)
			require.NoError(t, err, "b's turn was not given back")
			relB2()
		})
	}
}

// A list whose request has already ended takes no turn, not even a free
// one, and leaves no entry for its user: it would hold a turn for a filter
// nobody will read, and store's own check (TaskIDsMatching) would be all
// that kept the filter from running.
func TestAnEndedRequestTakesNoTurn(t *testing.T) {
	l := newFilterLimiter(1, 1, time.Minute)
	user := uuid.New()
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	release, err := l.acquire(ended, user)
	require.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, release)
	assert.Zero(t, heldBy(l, user))
	assert.Empty(t, l.total, "the ended request holds a turn of the total")
	l.mu.Lock()
	assert.Empty(t, l.users, "the ended request left its user's entry")
	l.mu.Unlock()
}
