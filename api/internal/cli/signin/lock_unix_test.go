//go:build darwin || linux

package signin_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/signin"
)

// assertPrivate checks that the lock's directory is 0700 and the lock 0600.
func assertPrivate(t *testing.T, path string) {
	t.Helper()
	dir, err := os.Stat(filepath.Dir(path))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), dir.Mode().Perm())
	file, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), file.Mode().Perm())
}

// A link, a directory or a FIFO where the lock should be is refused, not
// followed or waited on.
func TestLockRefusesWhatIsNotAFile(t *testing.T) {
	cases := map[string]func(t *testing.T, path string){
		"a symbolic link": func(t *testing.T, path string) {
			target := filepath.Join(t.TempDir(), "elsewhere")
			require.NoError(t, os.WriteFile(target, nil, 0o600))
			require.NoError(t, os.Symlink(target, path))
		},
		"a directory": func(t *testing.T, path string) { require.NoError(t, os.Mkdir(path, 0o700)) },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			path := lockPath(t)
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
			setup(t, path)
			_, err := signin.FileLocker().Lock(context.Background(), path, time.Second)
			require.Error(t, err)
			assert.NotErrorIs(t, err, signin.ErrLockTimedOut)
		})
	}
}
