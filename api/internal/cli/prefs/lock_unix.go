//go:build darwin || linux

package prefs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

// lockFile's waits between tries while another process holds the lock:
// from the first, doubling to the most.
const (
	firstLockPoll = time.Millisecond
	maxLockPoll   = 20 * time.Millisecond
)

// lockFile takes an exclusive flock on f, trying again until ctx ends. The
// kernel releases it if the process dies.
func lockFile(ctx context.Context, f *os.File) error {
	wait := firstLockPoll
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			return fmt.Errorf("flock: %w", err)
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return fmt.Errorf("another gray command is changing the configuration: %w", ctx.Err())
		case <-t.C:
		}
		wait = min(2*wait, maxLockPoll)
	}
}

// unlockFile releases lockFile's lock.
func unlockFile(f *os.File) error {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_UN); err != nil {
		return fmt.Errorf("flock: %w", err)
	}
	return nil
}
