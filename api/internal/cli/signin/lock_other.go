//go:build !darwin && !linux

package signin

import "os"

// openLockFile has no lock to open here yet: without one two gray commands
// could spend one refresh token, so nothing refreshes.
func openLockFile(string) (*os.File, error) { return nil, ErrLockUnsupported }

func tryLock(*os.File) error    { return ErrLockUnsupported }
func unlockFile(*os.File) error { return nil }
