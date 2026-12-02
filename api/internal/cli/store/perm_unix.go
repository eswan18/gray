//go:build darwin || linux

package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

// noFollow is added to the flags of every open of a stored file: it refuses
// a symbolic link as the last component, and does not wait on a FIFO.
const noFollow = syscall.O_NOFOLLOW | syscall.O_NONBLOCK

// ensureDir makes dir, a server's directory, if needed, and makes sure it is
// a directory of the user's own, not a link, with mode 0700, tightening a
// broader one.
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
	if uid, ok := owner(fi); !ok || uid != os.Getuid() {
		return &notPrivateError{path: dir, owner: uid, known: ok}
	}
	if fi.Mode().Perm() != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("making %s private: %w", dir, err)
		}
	}
	return nil
}

// checkPrivate refuses a stored file that another user owns or that anyone
// but its owner may read or write: its tokens may already have been read, so
// it is refused rather than tightened and used (the plan's call).
func checkPrivate(path string, fi fs.FileInfo) error {
	uid, ok := owner(fi)
	if !ok || uid != os.Getuid() {
		return &notPrivateError{path: path, owner: uid, known: ok}
	}
	if mode := fi.Mode().Perm(); mode&0o077 != 0 {
		return &notPrivateError{path: path, owner: uid, known: true, mine: true, mode: mode}
	}
	return nil
}

// makePrivate makes f, a file just created with mode 0600, exactly 0600: a
// umask can only have taken bits away, and one that took the owner's would
// leave a file its owner cannot read back. A file others could reach is
// refused before anything is written to it.
func makePrivate(f *os.File) error {
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return errors.New("the new file can be reached by other users; nothing was written")
	}
	if fi.Mode().Perm() != 0o600 {
		return f.Chmod(0o600)
	}
	return nil
}

func owner(fi fs.FileInfo) (int, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return -1, false
	}
	return int(st.Uid), true
}
