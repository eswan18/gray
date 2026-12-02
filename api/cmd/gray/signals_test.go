package main

import (
	"os"
	"slices"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
)

// gray stops cleanly, finishing a refresh's save first, on Ctrl-C, on
// SIGTERM and on SIGHUP (a terminal closed under it).
func TestStopSignals(t *testing.T) {
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		assert.True(t, slices.Contains(stopSignals, sig), "%v", sig)
	}
}
