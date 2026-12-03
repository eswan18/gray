package signin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
)

// A Locker takes the cross-process lock that serialises everything that
// spends or replaces a server's tokens: a refresh, and login's and
// logout's writes to the store (design 8.3).
type Locker interface {
	// Lock takes the lock at path, creating the file (and its directory,
	// private) if need be. It waits at most wait (0: LockWait) while another
	// process holds it, and no longer than ctx. unlock releases it.
	Lock(ctx context.Context, path string, wait time.Duration) (unlock func() error, err error)
}

// FileLocker is the operating system's advisory file lock: flock(2) on
// macOS and Linux, which the kernel releases when the holding process dies
// however it dies, so a crashed gray never blocks the next one. The lock
// file itself is never deleted: it holds nothing, and a file left behind is
// no obstacle, since only the lock on it counts. Elsewhere it is
// ErrLockUnsupported.
func FileLocker() Locker { return fileLocker{} }

// fileLocker is FileLocker. busy, when set, is called once when the lock is
// found held, before the first wait.
type fileLocker struct{ busy func() }

// LockWait is how long a gray command waits for another to finish with the
// lock.
const LockWait = 30 * time.Second

// lockPoll is the wait between tries while another process holds the lock
// (the plan's call).
const lockPoll = 50 * time.Millisecond

var (
	ErrLockUnsupported = errors.New("this file system does not support locking, so gray cannot refresh safely")
	ErrLockTimedOut    = errors.New("another gray command has held the sign-in lock for 30 seconds")
)

// lockTimeoutError is ErrLockTimedOut with the wait it gave up after.
type lockTimeoutError struct{ wait time.Duration }

func (e *lockTimeoutError) Error() string {
	return fmt.Sprintf("another gray command has held the sign-in lock for %s; try again when it has finished", e.wait)
}

func (e *lockTimeoutError) Is(target error) bool { return target == ErrLockTimedOut }

// errLockBusy is tryLock's error while another process holds the lock.
var errLockBusy = errors.New("the lock is held")

func (l fileLocker) Lock(ctx context.Context, path string, wait time.Duration) (func() error, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("waiting for the sign-in lock: %w", err)
	}
	if wait <= 0 {
		wait = LockWait
	}
	f, err := openLockFile(path)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	told := false
	for {
		err := tryLock(f)
		if err == nil {
			return unlocker(f), nil
		}
		if !errors.Is(err, errLockBusy) {
			_ = f.Close()
			return nil, err
		}
		if !told && l.busy != nil {
			l.busy()
			told = true
		}
		left := time.Until(deadline)
		if left <= 0 {
			_ = f.Close()
			return nil, &lockTimeoutError{wait: wait}
		}
		t := time.NewTimer(min(lockPoll, left))
		select {
		case <-ctx.Done():
			t.Stop()
			_ = f.Close()
			return nil, fmt.Errorf("waiting for the sign-in lock: %w", ctx.Err())
		case <-t.C:
		}
	}
}

// unlocker releases the lock on f and closes it, once; later calls return
// nil.
func unlocker(f *os.File) func() error {
	var once sync.Once
	return func() error {
		var err error
		once.Do(func() {
			err = unlockFile(f)
			if cerr := f.Close(); err == nil && cerr != nil {
				err = fmt.Errorf("closing the sign-in lock: %w", cerr)
			}
		})
		return err
	}
}
