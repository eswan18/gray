//go:build !darwin && !linux

package store

import (
	"fmt"
	"io/fs"
	"os"
)

// Windows' access control lists are not handled yet: the file store relies
// on the user's profile directory being private, and these check nothing
// beyond what Go can say on every system.

// noFollow adds nothing: readPrivate's Lstat refuses a link.
const noFollow = 0

func ensureDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("reading %s: %w", dir, err)
	}
	if fi.Mode().Type() == fs.ModeSymlink {
		return symlinkError(dir)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	return nil
}

func checkPrivate(string, fs.FileInfo) error { return nil }

func makePrivate(*os.File) error { return nil }
