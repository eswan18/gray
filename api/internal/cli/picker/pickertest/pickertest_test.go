package pickertest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// bound is how long these tests let a wait run before they call it hung:
// far beyond every wait they ask for but the hour-long ones, and far
// inside the package's timeout.
const bound = 10 * time.Second

// within runs wait, and fails t if it has not returned within bound.
func within(t *testing.T, what string, wait func() bool) bool {
	t.Helper()
	got := make(chan bool, 1)
	go func() { got <- wait() }()
	select {
	case ok := <-got:
		return ok
	case <-time.After(bound):
		t.Fatalf("%s: still waiting after %s", what, bound)
		return false
	}
}

// firingAtOnce is afterFunc for a timer that fires before the waiter
// begins to wait: as on a slow machine, where the waiter is held up
// between setting the timer and taking the lock for longer than its wait.
// The wait itself is an hour, so only the flag can end it.
func firingAtOnce(t *testing.T) {
	t.Cleanup(func() { afterFunc = time.AfterFunc })
	afterFunc = func(_ time.Duration, f func()) *time.Timer {
		f()
		return time.AfterFunc(time.Hour, func() {})
	}
}

// A timer that fires before the waiter waits still ends the wait: the
// waits of CI's pty tests hung so, in a 20 ms wait, for ten minutes.
func TestAWaitEndsWhenItsTimerFiredFirst(t *testing.T) {
	firingAtOnce(t)
	b := NewBuffer()
	assert.False(t, within(t, "Buffer.WaitFor", func() bool { return b.WaitFor("never", time.Hour) }))
	assert.False(t, within(t, "Buffer.WaitForCount", func() bool { return b.WaitForCount("never", 2, time.Hour) }))
	term := NewTerminal()
	assert.False(t, within(t, "Terminal.WaitReads", func() bool { return term.WaitReads(1, time.Hour) }))
}

// What is already there ends a wait at once, whatever the timer does.
func TestAWaitForWhatIsThereEndsAtOnce(t *testing.T) {
	firingAtOnce(t)
	b := NewBuffer()
	_, _ = b.Write([]byte("Enter picks"))
	assert.True(t, within(t, "Buffer.WaitFor", func() bool { return b.WaitFor("Enter picks", time.Hour) }))
}

// A wait ends when what it waits for is written, and when its time is up
// on its real timer (each of a few short waits, within the bound).
func TestAWaitEndsEitherWay(t *testing.T) {
	b := NewBuffer()
	go func() { _, _ = b.Write([]byte("one two")) }()
	assert.True(t, within(t, "Buffer.WaitFor", func() bool { return b.WaitFor("two", bound/2) }))
	for i := range 20 {
		if within(t, "a short Buffer.WaitFor", func() bool { return b.WaitFor("never", time.Millisecond) }) {
			t.Fatalf("iteration %d: a wait for what never comes reported it came", i)
		}
	}
	term := NewTerminal()
	go term.Type("x")
	assert.True(t, within(t, "Terminal.WaitReads", func() bool {
		go func() { _, _ = term.Read(make([]byte, 1)) }()
		return term.WaitReads(1, bound/2)
	}))
}
