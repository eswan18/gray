package slots

import (
	"context"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// One key holds at most its own slots: another caller of the same key
// waits, at most the wait, and is then refused with ErrNoSlot, while
// another key is not held up. A waiting caller gets the slot as soon as it
// is given back, within the wait; a release given twice gives back once,
// and a key's entry goes once nobody holds or waits for its slots.
func TestOneKeyHoldsAtMostItsOwnSlots(t *testing.T) {
	ctx := context.Background()
	l := New[string](1, 4, 100*time.Millisecond)
	release, err := l.Acquire(ctx, "a")
	require.NoError(t, err)

	start := time.Now()
	_, err = l.Acquire(ctx, "a")
	assert.ErrorIs(t, err, ErrNoSlot)
	assert.GreaterOrEqual(t, time.Since(start), 100*time.Millisecond)
	assert.Less(t, time.Since(start), time.Second, "the wait is bounded")
	assert.Equal(t, 1, l.HeldBy("a"), "the refused caller took nothing")

	releaseB, err := l.Acquire(ctx, "b")
	require.NoError(t, err, "another key is not held up")
	releaseB()

	// The wait is long, so that a busy machine's late release still comes
	// within it, and the release is over before the limiter is read: it
	// gives the slot back before it forgets the key, and the waiter can run
	// in between.
	released := make(chan struct{})
	go func() {
		defer close(released)
		time.Sleep(20 * time.Millisecond)
		release()
	}()
	l.wait = 10 * time.Second
	again, err := l.Acquire(ctx, "a")
	require.NoError(t, err)
	again()
	again() // a second release changes nothing
	<-released

	assert.Zero(t, l.Keys(), "a key's slots are dropped when nobody holds or waits for them")
	assert.Zero(t, l.InUse())
}

// The total bounds every key's callers together; a caller refused for want
// of it leaves nothing held, and a slot given back is another key's.
func TestTheTotalBoundsEveryKey(t *testing.T) {
	ctx := context.Background()
	l := New[int](1, 4, 100*time.Millisecond)
	var releases []func()
	for key := range 4 {
		r, err := l.Acquire(ctx, key)
		require.NoError(t, err)
		releases = append(releases, r)
	}
	start := time.Now()
	_, err := l.Acquire(ctx, 4)
	assert.ErrorIs(t, err, ErrNoSlot)
	assert.Less(t, time.Since(start), time.Second)
	assert.Equal(t, 4, l.Keys())
	assert.Equal(t, 4, l.InUse())

	releases[0]()
	r, err := l.Acquire(ctx, 5)
	require.NoError(t, err)
	r()
	for _, r := range releases[1:] {
		r()
	}
	assert.Zero(t, l.Keys())
	assert.Zero(t, l.InUse())
}

// A key's callers waiting for their own slot hold no slot of the total, so
// they cannot keep another key out.
func TestWaitersHoldNoSlotOfTheTotal(t *testing.T) {
	ctx := context.Background()
	l := New[string](1, 2, 2*time.Second)
	release, err := l.Acquire(ctx, "a")
	require.NoError(t, err)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r, err := l.Acquire(ctx, "a"); err == nil {
				r()
			}
		}()
	}
	require.Eventually(t, func() bool { return l.Waiting("a") == 4 }, 5*time.Second, time.Millisecond,
		"a's callers never all waited")
	assert.Equal(t, 1, l.InUse())

	start := time.Now()
	rb, err := l.Acquire(ctx, "b")
	require.NoError(t, err)
	assert.Less(t, time.Since(start), time.Second, "b waited behind a's queue")
	rb()
	release()
	wg.Wait()
	assert.Zero(t, l.Keys())
	assert.Zero(t, l.InUse())
}

// A free slot is taken even when the wait has run out too, as it has for a
// caller a starved CPU delayed past its wait before it reached the
// limiter: with no wait at all, every caller of an idle limiter gets a
// slot. (select picks at random among ready cases; without taking a free
// slot first, three in four of these were refused.)
func TestAFreeSlotIsTakenWhateverTheWait(t *testing.T) {
	l := New[string](1, 1, 0)
	for i := range 200 {
		release, err := l.Acquire(context.Background(), "a")
		require.NoError(t, err, "caller %d", i)
		release()
	}
	assert.Zero(t, l.Keys())
	assert.Zero(t, l.InUse())
}

// A caller stops waiting when its context ends, for its own slot or for
// one of the total, with the context's error.
func TestACallerStopsWaitingWhenItsContextEnds(t *testing.T) {
	l := New[string](1, 1, time.Minute)
	release, err := l.Acquire(context.Background(), "a")
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err = l.Acquire(ctx, "a")
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	_, err = l.Acquire(ctx, "b") // waiting on the total
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	release()
	assert.Zero(t, l.Keys())
	assert.Zero(t, l.InUse())
}

// A caller takes its key's own slot first and then waits for one of the
// total. One that stops waiting, because the wait ran out or because its
// context ended, gives back its key's slot as well: kept, the key would be
// a slot short, and refused, until every caller of it had ended. Each case
// runs with b holding one slot, so b's entry, and a slot kept by mistake,
// outlive the caller that gave up.
func TestACallerThatStopsWaitingGivesBackItsOwnSlot(t *testing.T) {
	for name, wait := range map[string]func(t *testing.T, l *Limiter[string]) error{
		"the wait runs out": func(t *testing.T, l *Limiter[string]) error {
			_, err := l.Acquire(context.Background(), "b")
			assert.ErrorIs(t, err, ErrNoSlot)
			return err
		},
		"the context ends": func(t *testing.T, l *Limiter[string]) error {
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() {
				_, err := l.Acquire(ctx, "b")
				done <- err
			}()
			// It has taken b's second slot, and the total has none: it waits.
			require.Eventually(t, func() bool { return l.HeldBy("b") == 2 }, 5*time.Second, time.Millisecond,
				"b's second caller never took its own slot")
			cancel()
			select {
			case err := <-done:
				assert.ErrorIs(t, err, context.Canceled)
				return err
			case <-time.After(5 * time.Second):
				t.Fatal("the caller whose context ended was still waiting after 5s")
				return nil
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := New[string](2, 2, 200*time.Millisecond)
			if name == "the context ends" {
				l.wait = time.Minute
			}
			relA, err := l.Acquire(context.Background(), "a")
			require.NoError(t, err)
			relB, err := l.Acquire(context.Background(), "b")
			require.NoError(t, err)
			defer relB()
			require.Equal(t, 1, l.HeldBy("b"))

			require.Error(t, wait(t, l))
			assert.Equal(t, 1, l.HeldBy("b"), "b's caller that stopped waiting kept the slot it took")

			relA()
			l.wait = 200 * time.Millisecond
			relB2, err := l.Acquire(context.Background(), "b")
			require.NoError(t, err, "b's slot was not given back")
			assert.Equal(t, 2, l.HeldBy("b"))
			relB2()
		})
	}
}

// A caller whose context has already ended takes nothing, not even a free
// slot, and leaves no entry for its key.
func TestAnEndedContextTakesNothing(t *testing.T) {
	l := New[string](1, 1, time.Minute)
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	release, err := l.Acquire(ended, "a")
	require.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, release)
	assert.Zero(t, l.HeldBy("a"))
	assert.Zero(t, l.InUse(), "the ended caller holds a slot of the total")
	assert.Zero(t, l.Keys(), "the ended caller left its key's entry")
}

// A size under one counts as one, so a limiter always lets a caller
// through eventually; nothing panics outside main.
func TestASizeUnderOneCountsAsOne(t *testing.T) {
	for _, c := range [][2]int{{0, 0}, {-1, -5}} {
		l := New[string](c[0], c[1], 50*time.Millisecond)
		perKey, total, wait := l.Limits()
		assert.Equal(t, [3]any{1, 1, 50 * time.Millisecond}, [3]any{perKey, total, wait}, "%v", c)
		release, err := l.Acquire(context.Background(), "a")
		require.NoError(t, err, "%v", c)
		_, err = l.Acquire(context.Background(), "b")
		assert.ErrorIs(t, err, ErrNoSlot, "%v", c)
		release()
	}
}

// However many callers come at once, no key ever has more than its own
// slots' worth inside, and all keys together never more than the total.
func TestManyCallersNeverPassTheLimits(t *testing.T) {
	const perKey, total, keys = 2, 5, 4
	l := New[int](perKey, total, 20*time.Millisecond)
	var inside atomic.Int32
	var insideKey [keys]atomic.Int32
	var most, mostKey atomic.Int32
	raise := func(m *atomic.Int32, n int32) {
		for {
			old := m.Load()
			if n <= old || m.CompareAndSwap(old, n) {
				return
			}
		}
	}
	var wg sync.WaitGroup
	for i := range 200 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			key := i % keys
			release, err := l.Acquire(context.Background(), key)
			if err != nil {
				return
			}
			raise(&most, inside.Add(1))
			raise(&mostKey, insideKey[key].Add(1))
			time.Sleep(time.Duration(rand.IntN(3)) * time.Millisecond)
			insideKey[key].Add(-1)
			inside.Add(-1)
			release()
		}()
	}
	wg.Wait()
	assert.LessOrEqual(t, most.Load(), int32(total))
	assert.LessOrEqual(t, mostKey.Load(), int32(perKey))
	assert.Positive(t, most.Load())
	assert.Zero(t, l.Keys())
	assert.Zero(t, l.InUse())
}
