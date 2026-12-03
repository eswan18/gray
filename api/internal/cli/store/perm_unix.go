//go:build darwin || linux

package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// noFollow is added to the flags of every open of a stored file: it refuses
// a symbolic link as the last component, and does not wait on a FIFO.
const noFollow = syscall.O_NOFOLLOW | syscall.O_NONBLOCK

// chmod is os.Chmod; tests replace it to stand for a file system that does
// not keep Unix permissions.
var chmod = os.Chmod

// ensureDir makes dir, a server's directory under configDir, if needed,
// after checkTree has found nothing wrong on the way to it, and makes sure
// it has mode 0700, tightening a broader one and refusing a file system
// where the change does not hold.
func ensureDir(configDir, dir string) error {
	if err := checkTree(configDir, dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	if err := checkTree(configDir, dir); err != nil {
		return err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("reading %s: %w", dir, err)
	}
	if fi.Mode().Perm() == 0o700 {
		return nil
	}
	if err := chmod(dir, 0o700); err != nil {
		return fmt.Errorf("making %s private: %w", dir, err)
	}
	if fi, err = os.Lstat(dir); err != nil {
		return fmt.Errorf("reading %s: %w", dir, err)
	}
	if fi.Mode().Perm() != 0o700 {
		return fmt.Errorf("%s keeps mode %#o after it was made 0700: this file system does not keep Unix permissions, "+
			"so gray will not keep a sign-in there; set GRAY_CONFIG_DIR to a directory on a local disk", dir, uint32(fi.Mode().Perm()))
	}
	return nil
}

// checkTree checks every directory from the root of the file system down
// to dir, a server's directory inside configDir. Directories that do not
// exist yet end the check; ensureDir makes them.
//
//   - Down to configDir: a symbolic link on the way must be the user's or
//     root's, and every directory of the real path the user's or root's,
//     and not writable by others unless it is sticky, as /tmp is.
//   - configDir itself, and every directory below it down to dir: no
//     symbolic link (configDir itself may be one), the user's own, and not
//     writable by others.
//
// So no other local user can swap a directory on the way, or point one at
// a place of their own, to read or replace a stored sign-in.
func checkTree(configDir, dir string) error {
	rel, err := filepath.Rel(configDir, dir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("store: %s is not inside the configuration directory %s", dir, configDir)
	}
	me := os.Getuid()
	existing := ""
	for _, p := range pathPrefixes(configDir) {
		fi, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return fmt.Errorf("reading %s: %w", p, err)
		}
		if fi.Mode().Type() == fs.ModeSymlink {
			if uid, ok := owner(fi); !ok || (uid != me && uid != 0) {
				return &notPrivateError{path: p, owner: uid, known: ok}
			}
		}
		existing = p
	}
	if existing == "" {
		return nil
	}
	real, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return fmt.Errorf("reading %s: %w", existing, err)
	}
	for _, p := range pathPrefixes(real) {
		fi, err := os.Lstat(p)
		if err != nil {
			return fmt.Errorf("reading %s: %w", p, err)
		}
		if !fi.IsDir() {
			return fmt.Errorf("%s is not a directory", p)
		}
		uid, ok := owner(fi)
		if !ok || (uid != me && uid != 0) {
			return &notPrivateError{path: p, owner: uid, known: ok}
		}
		ownTree := existing == configDir && p == real
		if ownTree && uid != me {
			return &notPrivateError{path: configDir, owner: uid, known: true}
		}
		if fi.Mode().Perm()&0o022 != 0 && (ownTree || fi.Mode()&fs.ModeSticky == 0) {
			return openDirError(p, fi.Mode())
		}
	}
	if existing != configDir {
		return nil
	}
	cur := configDir
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading %s: %w", cur, err)
		}
		switch uid, ok := owner(fi); {
		case fi.Mode().Type() == fs.ModeSymlink:
			return symlinkError(cur)
		case !fi.IsDir():
			return fmt.Errorf("%s is not a directory", cur)
		case !ok || uid != me:
			return &notPrivateError{path: cur, owner: uid, known: ok}
		case fi.Mode().Perm()&0o022 != 0:
			return openDirError(cur, fi.Mode())
		}
	}
	return nil
}

// pathPrefixes are "/", then each longer prefix of path, ending in path.
func pathPrefixes(path string) []string {
	path = filepath.Clean(path)
	out := []string{string(filepath.Separator)}
	cur := string(filepath.Separator)
	for _, part := range strings.Split(strings.TrimPrefix(path, string(filepath.Separator)), string(filepath.Separator)) {
		if part == "" {
			continue
		}
		cur = filepath.Join(cur, part)
		out = append(out, cur)
	}
	return out
}

func openDirError(path string, mode fs.FileMode) error {
	return fmt.Errorf("%s can be changed by other users (mode %#o), so gray will not keep a sign-in under it; "+
		"run `chmod go-w %s`", path, uint32(mode.Perm()), path)
}

// fileStoreSupported reports whether a file can be kept private here: on
// macOS and Linux it can.
func fileStoreSupported() error { return nil }

// holdWriting takes dir's writing lock shared, until release. A file
// system without locks takes none, and then cleanTemps never cleans.
func holdWriting(dir string) (release func(), err error) {
	f, err := openWriting(dir)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH); err != nil && !locksUnsupported(err) {
		_ = f.Close()
		return nil, fmt.Errorf("locking %s: %w", f.Name(), err)
	}
	return func() { _ = f.Close() }, nil
}

// tryCleaning takes dir's writing lock exclusively if it can at once: no
// write is in progress.
func tryCleaning(dir string) (release func(), ok bool) {
	f, err := openWriting(dir)
	if err != nil {
		return nil, false
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, false
	}
	return func() { _ = f.Close() }, true
}

// openWriting opens dir's writing lock, creating it empty and 0600, never
// through a symbolic link.
func openWriting(dir string) (*os.File, error) {
	path := filepath.Join(dir, writingFile)
	f, err := os.OpenFile(path, os.O_RDONLY|os.O_CREATE|noFollow, 0o600)
	if err != nil {
		if fi, lerr := os.Lstat(path); lerr == nil && fi.Mode().Type() == fs.ModeSymlink {
			return nil, symlinkError(path)
		}
		return nil, fmt.Errorf("opening %s: %w", path, err)
	}
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("%s is not a regular file, so gray will not use it", path)
	}
	return f, nil
}

func locksUnsupported(err error) bool {
	return errors.Is(err, syscall.ENOLCK) || errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.ENOTSUP) ||
		errors.Is(err, syscall.EINVAL)
}

// removeOrphan removes path, a leftover temporary file, if it is a regular
// file of the user's own: never a link (nor what it points to), a
// directory, or another user's file.
func removeOrphan(path string) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading %s: %w", path, err)
	}
	if uid, ok := owner(fi); !fi.Mode().IsRegular() || !ok || uid != os.Getuid() {
		return nil
	}
	return removeFile(path)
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
// leave a file its owner cannot read back. A file others could reach, or
// one whose mode does not change, is refused before anything is written to
// it.
func makePrivate(f *os.File) error {
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return errors.New("the new file can be reached by other users; nothing was written")
	}
	if fi.Mode().Perm() == 0o600 {
		return nil
	}
	if err := f.Chmod(0o600); err != nil {
		return err
	}
	if fi, err = f.Stat(); err != nil {
		return err
	}
	if fi.Mode().Perm() != 0o600 {
		return errors.New("the new file keeps another mode than 0600: this file system does not keep Unix permissions; nothing was written")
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
