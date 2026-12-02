//go:build !darwin && !linux

package signin

import (
	"errors"
	"os"
)

// pageBase is the temporary directory; gray opens no browser here yet.
func pageBase() string { return os.TempDir() }

// checkPrivate cannot tell here yet who may read path, so no page is
// written.
func checkPrivate(string, bool) error {
	return errors.New("who may read a file cannot be checked on this operating system yet")
}

// ownedByMe cannot be told here yet, so no page is ever trusted: gray
// login shows the authorization address instead.
func ownedByMe(os.FileInfo) bool { return false }
