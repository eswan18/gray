package main

import (
	"os"
	"slices"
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
