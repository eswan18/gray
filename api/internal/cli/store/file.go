package store

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The files of a server's directory (prefs.ServerDir) that the store
// writes. The directory also holds `lock`, the cross-process lock (Task 4).
const (
	tokensFile = "tokens.json" // the file store
	recordFile = "store"       // which store holds the tokens: "keychain" or "file"
	serverFile = "server"      // the server's key, so a person can tell the directories apart
	// accountFile names the account last signed in to the server, which is
	// no secret: it outlives logout, so that gray login can say when
	// another account signs in.
	accountFile = "account"
	// writingFile is locked shared by every write while its temporary file
	// exists, and exclusively by cleanTemps: it holds nothing.
	writingFile = ".writing"
)

// readPrivate reads a file of the store: a regular file, not a symbolic
// link, of the user's own, that no one else may read or write (on darwin
// and linux; see checkPrivate). It reads at most maxRecord+1 bytes. A file
// that is not there is an error matching fs.ErrNotExist.
func readPrivate(path string) ([]byte, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	if err := checkType(path, fi); err != nil {
		return nil, err
	}
	// noFollow refuses a link swapped in since the Lstat, and does not wait
	// on a FIFO.
	f, err := os.OpenFile(path, os.O_RDONLY|noFollow, 0)
	if err != nil {
		if fi, lerr := os.Lstat(path); lerr == nil && fi.Mode().Type() == fs.ModeSymlink {
			return nil, symlinkError(path)
		}
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	defer f.Close()
	fi, err = f.Stat()
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	if err := checkType(path, fi); err != nil {
		return nil, err
	}
	if err := checkPrivate(path, fi); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxRecord+1))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	return data, nil
}

func checkType(path string, fi fs.FileInfo) error {
	switch {
	case fi.Mode().Type() == fs.ModeSymlink:
		return symlinkError(path)
	case !fi.Mode().IsRegular():
		return fmt.Errorf("%s is not a regular file, so gray will not use it", path)
	}
	return nil
}

// writePrivate replaces dir/name with data, whole: it writes a new file in
// dir, created exclusively with mode 0600 (made exactly 0600 by
// makePrivate before anything is written), syncs it and renames it over
// name. A reader sees the old file or the new one, never part of either,
// and a hard link to the old file keeps the old content. A symbolic link at
// dir/name is refused, never written through or replaced.
//
// From before the temporary file is created until it is renamed, the
// write holds the directory's writing lock shared (holdWriting), so that
// cleanTemps, which needs it exclusively, never takes a file another gray
// is writing for one a gray that died left behind.
func writePrivate(dir, name string, data []byte) error {
	release, err := holdWriting(dir)
	if err != nil {
		return err
	}
	defer release()
	path := filepath.Join(dir, name)
	fi, err := os.Lstat(path)
	switch {
	case err == nil:
		if err := checkType(path, fi); err != nil {
			return err
		}
	case !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("reading %s: %w", path, err)
	}
	tmp, err := createTemp(dir, name)
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	err = makePrivate(tmp)
	if err == nil {
		_, err = tmp.Write(data)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if err == nil && beforeRename != nil {
		beforeRename()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		return errors.Join(fmt.Errorf("writing %s: %w", path, err), removeFile(tmp.Name()))
	}
	return nil
}

// beforeRename, when set (by tests), runs after a temporary file is
// written and synced and before it is renamed into place.
var beforeRename func()

// tempPrefixes are the starts of the names of the store's temporary files.
var tempPrefixes = []string{"." + tokensFile + ".tmp-", "." + recordFile + ".tmp-", "." + serverFile + ".tmp-",
	"." + accountFile + ".tmp-"}

// cleanTemps removes from dir the temporary files that a gray which died
// while writing left behind: the store's names only, regular files of the
// user's own only, never through a symbolic link (removeOrphan). It does so
// only when it can take the writing lock exclusively at once, which no
// write in progress allows, so a file another gray is writing now is left
// alone; otherwise it does nothing this time. A leftover can hold a whole
// record, tokens and all.
func cleanTemps(dir string) error {
	release, ok := tryCleaning(dir)
	if !ok {
		return nil
	}
	defer release()
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading %s: %w", dir, err)
	}
	var errs []error
	for _, e := range entries {
		name := e.Name()
		if !slices.ContainsFunc(tempPrefixes, func(p string) bool { return strings.HasPrefix(name, p) }) {
			continue
		}
		if err := removeOrphan(filepath.Join(dir, name)); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// createTemp creates a new file in dir for name, with O_EXCL and mode 0600,
// so that it is never, even for a moment, a file someone else made or one
// others may read.
func createTemp(dir, name string) (*os.File, error) {
	for range 10 {
		b := make([]byte, 8)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(filepath.Join(dir, "."+name+".tmp-"+hex.EncodeToString(b)), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return f, err
	}
	return nil, errors.New("no unused temporary name")
}

// removeFile removes path, which may be missing.
func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing %s: %w", path, err)
	}
	return nil
}

func symlinkError(path string) error {
	return fmt.Errorf("%s is a symbolic link, which gray will not follow for a sign-in; remove it and run gray login", path)
}

// notPrivateError is a stored file, or the server's directory, that is not
// the user's alone.
type notPrivateError struct {
	path  string
	owner int  // its owner's uid
	known bool // whether owner is known
	mine  bool // owned by the user, but mode lets others in
	mode  fs.FileMode
}

func (e *notPrivateError) Error() string {
	switch {
	case !e.known:
		return fmt.Sprintf("%s: gray cannot tell who owns it, so it will not use it", e.path)
	case !e.mine:
		return fmt.Sprintf("%s belongs to another user (uid %d), so gray will not use it; remove it and run gray login", e.path, e.owner)
	}
	return fmt.Sprintf("%s can be read or changed by other users (mode %#o), so gray will not use it: what it holds may already have been read. "+
		"Run gray login to replace it, or, if no one else can have read it, run `chmod 600 %s`", e.path, uint32(e.mode), e.path)
}
