//go:build darwin || linux

package signin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// openLockFile opens the lock file at path for flock, creating it 0600, and
// its directory 0700, if need be. It does not follow a symbolic link, wait
// on a FIFO, or take anything but a regular file.
func openLockFile(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("making the sign-in lock's directory: %w", err)
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening the sign-in lock %s: %w", path, err)
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("the sign-in lock %s is not a regular file; remove it and try again", path)
	}
	return f, nil
}

// tryLock takes an exclusive flock on f without waiting: errLockBusy while
// another process (or another open file in this one) holds it, and
// ErrLockUnsupported where the file system has no locks.
func tryLock(f *os.File) error {
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, syscall.EINTR):
			continue
		}
		return flockError(err)
	}
}

// flockError says what flock's error means for gray.
func flockError(err error) error {
	switch {
	case errors.Is(err, syscall.EWOULDBLOCK):
		return errLockBusy
	case errors.Is(err, syscall.ENOLCK), errors.Is(err, syscall.EOPNOTSUPP), errors.Is(err, syscall.ENOTSUP),
		errors.Is(err, syscall.EINVAL):
		return ErrLockUnsupported
	}
	return fmt.Errorf("taking the sign-in lock: %w", err)
}

// unlockFile releases tryLock's lock.
func unlockFile(f *os.File) error {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_UN); err != nil {
		return fmt.Errorf("releasing the sign-in lock: %w", err)
	}
	return nil
}
