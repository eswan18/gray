//go:build !darwin && !linux

package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Here (Windows today) gray cannot check who owns a file or who may read
// it, so the file store refuses (fileStoreSupported) rather than run
// without its checks. The keychain is used where go-keyring supports one,
// and the record and server files, which hold no secret, are written
// without the checks.

// noFollow adds nothing: readPrivate's Lstat refuses a link.
const noFollow = 0

// errFileStoreUnsupported is the file store's refusal here.
var errFileStoreUnsupported = errors.New("keeping a sign-in in a file is not supported on this operating system yet, " +
	"since gray cannot check who may read the file; a keychain is needed")

func fileStoreSupported() error { return errFileStoreUnsupported }

func ensureDir(configDir, dir string) error {
	if err := checkTree(configDir, dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	return checkTree(configDir, dir)
}

// checkTree checks that dir is inside configDir and that no directory
// between them is a link.
func checkTree(configDir, dir string) error {
	rel, err := filepath.Rel(configDir, dir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("store: %s is not inside the configuration directory %s", dir, configDir)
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
		if fi.Mode().Type() == fs.ModeSymlink {
			return symlinkError(cur)
		}
		if !fi.IsDir() {
			return fmt.Errorf("%s is not a directory", cur)
		}
	}
	return nil
}

func checkPrivate(string, fs.FileInfo) error { return nil }

func makePrivate(*os.File) error { return nil }

// holdWriting takes no lock here, and tryCleaning never cleans: without
// locks, a file another process is writing cannot be told from a leftover.
func holdWriting(string) (func(), error) { return func() {}, nil }

func tryCleaning(string) (func(), bool) { return nil, false }

func removeOrphan(string) error { return nil }
