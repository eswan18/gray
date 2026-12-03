package main

import (
	"errors"
	"os"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// gray stops cleanly, finishing a refresh's save first, on Ctrl-C, on
// SIGTERM and on SIGHUP (a terminal closed under it).
func TestStopSignals(t *testing.T) {
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		assert.True(t, slices.Contains(stopSignals, sig), "%v", sig)
	}
}

func TestASecondStopSignalExitsAtOnce(t *testing.T) {
	sigs := make(chan os.Signal, 2)
	cancelled := make(chan struct{})
	exited := make(chan struct{})
	go watchSignals(sigs, func() { close(cancelled) }, func() { close(exited) })

	sigs <- os.Interrupt
	select { // the first ends the command, which finishes storing a refresh
	case <-cancelled:
	case <-time.After(10 * time.Second):
		t.Fatal("the first signal did not end the command")
	}
	select {
	case <-exited:
		t.Fatal("one signal must not exit")
	default:
	}
	sigs <- syscall.SIGTERM
	select { // the second stops gray at once
	case <-exited:
	case <-time.After(10 * time.Second):
		t.Fatal("the second signal did not stop gray")
	}
}

// blockedWriter is a stderr nobody reads: a write says it began, on
// writing, and waits until release is closed.
type blockedWriter struct{ writing, release chan struct{} }

func (w blockedWriter) Write(p []byte) (int, error) {
	close(w.writing)
	<-w.release
	return len(p), nil
}

// A second stop signal ends gray within hardStop however it is held up:
// the terminal restored first, then the message, whose write can wait for
// ever on a terminal nobody reads, with an exit already set to come.
func TestASecondStopSignalCannotBeHeldUp(t *testing.T) {
	var mu sync.Mutex
	var order []string
	note := func(s string) {
		mu.Lock()
		defer mu.Unlock()
		order = append(order, s)
	}
	timer := make(chan time.Duration, 1)
	var fire func()
	exits := make(chan int, 2)
	w := blockedWriter{writing: make(chan struct{}), release: make(chan struct{})}
	defer close(w.release)
	go stopNow(func() { note("restore") }, w, func(code int) { exits <- code },
		func(d time.Duration, f func()) {
			note("timer")
			fire = f
			timer <- d
		})
	select {
	case d := <-timer:
		assert.Equal(t, time.Second, d)
		assert.Equal(t, hardStop, d)
	case <-time.After(10 * time.Second):
		t.Fatal("no exit was set to come")
	}
	select {
	case <-w.writing:
	case <-time.After(10 * time.Second):
		t.Fatal("the message was never written")
	}
	select {
	case <-exits:
		t.Fatal("exited while the message's write waits")
	default:
	}
	fire() // the message's write still waits
	select {
	case code := <-exits:
		assert.Equal(t, 1, code)
	case <-time.After(10 * time.Second):
		t.Fatal("the exit set to come did not exit")
	}
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{"timer", "restore"}, order)
}

// SIGQUIT, whose default action is a stack dump and exit 2, finds the
// terminal restored first; gray then raises it again, for the default
// action. If it cannot, it exits 2 itself.
func TestQuitRestoresTheTerminalFirst(t *testing.T) {
	var order []string
	exited := -1
	quit(func() { order = append(order, "restore") }, func() error { order = append(order, "raise"); return nil },
		func(code int) { exited = code })
	assert.Equal(t, []string{"restore", "raise"}, order)
	assert.Equal(t, -1, exited)

	order = nil
	quit(func() { order = append(order, "restore") }, func() error { return errors.New("not supported") },
		func(code int) { exited = code })
	assert.Equal(t, []string{"restore"}, order)
	assert.Equal(t, 2, exited)
}
