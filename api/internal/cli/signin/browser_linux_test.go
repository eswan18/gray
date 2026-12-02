package signin

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// xdg-open is taken only from the system's directories, and only when root
// owns it and no one else can change it; PATH plays no part.
func TestFindXDGOpen(t *testing.T) {
	assert.Equal(t, []string{"/usr/bin", "/bin", "/usr/local/bin"}, xdgOpenDirs)

	dir := t.TempDir()
	fake := filepath.Join(dir, "xdg-open")
	require.NoError(t, os.WriteFile(fake, []byte("#!/bin/sh\n"), 0o755))
	t.Setenv("PATH", dir)
	got, err := findXDGOpen([]string{dir})
	if os.Getuid() == 0 {
		require.NoError(t, err, "root's own file in a directory it owns")
		assert.Equal(t, fake, got)
		require.NoError(t, os.Chmod(fake, 0o775))
		_, err = findXDGOpen([]string{dir})
		assert.Error(t, err, "a group-writable xdg-open is refused")
		return
	}
	assert.Error(t, err, "an xdg-open root does not own is refused")
	_, err = findXDGOpen([]string{filepath.Join(dir, "missing")})
	assert.Error(t, err)
}

func TestNoDisplayNoBrowser(t *testing.T) {
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	err := OpenBrowser("/run/user/1000/gray-sign-in-1/sign-in.html")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "DISPLAY")
}
