//go:build darwin || linux

package signin

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// pageBase is where the start page's directory is made: the person's
// runtime directory ($XDG_RUNTIME_DIR, on Linux /run/user/<uid>) when it is
// set, absolute, the person's, a directory and not a link, and of mode
// 0700; otherwise the temporary directory ($TMPDIR, on macOS a directory
// of the person's own, or /tmp), where the page's own directory, mode
// 0700, keeps others out.
//
// A browser confined by snap or flatpak may be unable to read either. It
// then shows that the page cannot be found; the address is also shown on
// the person's terminal, to open by hand, and gray login --no-browser
// avoids the page altogether.
func pageBase() string {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(dir) {
		if fi, err := os.Lstat(dir); err == nil && fi.IsDir() && ownedByMe(fi) && fi.Mode().Perm()&0o077 == 0 {
			return dir
		}
	}
	return os.TempDir()
}

// checkPrivate checks that path is the person's, not a link, and a
// directory of mode 0700 (dir) or a regular file of mode 0600.
func checkPrivate(path string, dir bool) error {
	fi, err := os.Lstat(path)
	switch {
	case err != nil:
		return err
	case !ownedByMe(fi):
		return fmt.Errorf("%s is not yours", path)
	case dir && (!fi.IsDir() || fi.Mode().Perm() != 0o700):
		return fmt.Errorf("%s is not a directory only you can use", path)
	case !dir && (!fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600):
		return fmt.Errorf("%s is not a file only you can read", path)
	}
	return nil
}

// ownedByMe reports whether fi, from Lstat, is owned by this process's
// user.
func ownedByMe(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}
