package signin_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/signin"
)

// lockPath is a lock in a server directory that does not exist yet, as
// before the first sign-in.
func lockPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "config", "servers", "0123456789abcdef", "lock")
}

// takeLock takes the lock at path at once, skipping the test where the
// operating system has no lock gray can use.
func takeLock(t *testing.T, path string) func() error {
	t.Helper()
	unlock, err := signin.FileLocker().Lock(context.Background(), path, time.Second)
	if errors.Is(err, signin.ErrLockUnsupported) {
		t.Skip("no file lock on this operating system")
	}
	require.NoError(t, err)
	return unlock
}

func TestLockIsExclusive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := lockPath(t)
		unlock := takeLock(t, path)
		got := make(chan error, 1)
		go func() {
			second, err := signin.FileLocker().Lock(context.Background(), path, signin.LockWait)
			if err == nil {
				err = second()
			}
			got <- err
		}()
		time.Sleep(5 * time.Second)
		synctest.Wait()
		select {
		case err := <-got:
			t.Fatalf("the second Lock returned while the first was held: %v", err)
		default:
		}
		start := time.Now()
		require.NoError(t, unlock())
		require.NoError(t, <-got)
		assert.LessOrEqual(t, time.Since(start), 50*time.Millisecond, "the waiter tries every 50 ms")
	})
}

func TestLockWaitIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := lockPath(t)
		unlock := takeLock(t, path)
		defer func() { _ = unlock() }()
		start := time.Now()
		_, err := signin.FileLocker().Lock(context.Background(), path, 200*time.Millisecond)
		require.ErrorIs(t, err, signin.ErrLockTimedOut)
		assert.GreaterOrEqual(t, time.Since(start), 200*time.Millisecond)
		assert.Less(t, time.Since(start), 2*time.Second)
		assert.Contains(t, err.Error(), "200ms")

		// The default is LockWait.
		start = time.Now()
		_, err = signin.FileLocker().Lock(context.Background(), path, 0)
		require.ErrorIs(t, err, signin.ErrLockTimedOut)
		assert.GreaterOrEqual(t, time.Since(start), signin.LockWait)
		assert.Less(t, time.Since(start), signin.LockWait+time.Second)
		assert.Equal(t, signin.ErrLockTimedOut.Error(), "another gray command has held the sign-in lock for 30 seconds")
	})
}

func TestLockHonoursCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := lockPath(t)
		unlock := takeLock(t, path)
		defer func() { _ = unlock() }()
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(100 * time.Millisecond)
			cancel()
		}()
		start := time.Now()
		_, err := signin.FileLocker().Lock(ctx, path, signin.LockWait)
		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, 100*time.Millisecond, time.Since(start))

		// Already cancelled: nothing is waited for.
		_, err = signin.FileLocker().Lock(ctx, path, signin.LockWait)
		require.ErrorIs(t, err, context.Canceled)
	})
}

// The lock file is an ordinary file that is never removed: a file left by a
// gray that died is no obstacle, since only the lock on it counts, and the
// kernel drops that lock with the process.
func TestLockFileLeftBehindIsNoObstacle(t *testing.T) {
	path := lockPath(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte("left by a gray that died\n"), 0o600))
	unlock := takeLock(t, path)
	require.NoError(t, unlock())
	require.NoError(t, unlock(), "unlocking twice is harmless")
	assert.FileExists(t, path)
	unlock = takeLock(t, path)
	require.NoError(t, unlock())
}

func TestLockMakesThePrivateDirectory(t *testing.T) {
	path := lockPath(t)
	unlock := takeLock(t, path)
	defer func() { _ = unlock() }()
	info, err := os.Stat(filepath.Dir(path))
	require.NoError(t, err)
	assert.True(t, info.IsDir())
	assertPrivate(t, path)
}
