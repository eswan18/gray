//go:build darwin || linux

package store_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/internal/cli/store/storetest"
)

// These tests read and set permission bits, so they run on darwin and linux
// only, as the file store's permission checks do.

// withUmask runs f with the process's umask set to mask. The umask belongs
// to the whole process, so no test here runs in parallel.
func withUmask(mask int, f func()) {
	old := syscall.Umask(mask)
	defer syscall.Umask(old)
	f()
}

func perm(t *testing.T, path string) fs.FileMode {
	t.Helper()
	fi, err := os.Lstat(path)
	require.NoError(t, err)
	return fi.Mode().Perm()
}

func TestFilePermissions(t *testing.T) {
	t.Run("umask 0: a 0700 directory and 0600 files", func(t *testing.T) {
		withUmask(0, func() {
			f := newFixture(t, store.NoKeychain{})
			require.NoError(t, f.store.Save(newTokens(t)))
			assert.Equal(t, fs.FileMode(0o700), perm(t, f.srv.dir))
			for _, name := range []string{"tokens.json", "store", "server"} {
				assert.Equal(t, fs.FileMode(0o600), perm(t, filepath.Join(f.srv.dir, name)), name)
			}
			entries, err := os.ReadDir(f.srv.dir)
			require.NoError(t, err)
			var names []string
			for _, e := range entries {
				names = append(names, e.Name())
			}
			assert.ElementsMatch(t, []string{"tokens.json", "store", "server", ".writing"}, names,
				"no temporary file is left behind")
			assert.Equal(t, fs.FileMode(0o600), perm(t, filepath.Join(f.srv.dir, ".writing")))
		})
	})

	t.Run("a 0755 directory is tightened", func(t *testing.T) {
		f := newFixture(t, store.NoKeychain{})
		require.NoError(t, os.MkdirAll(f.srv.dir, 0o755))
		require.NoError(t, os.Chmod(f.srv.dir, 0o755))
		require.NoError(t, f.store.Save(newTokens(t)))
		assert.Equal(t, fs.FileMode(0o700), perm(t, f.srv.dir))
	})

	t.Run("a umask that takes the owner's bits still gives 0600", func(t *testing.T) {
		f := newFixture(t, store.NoKeychain{})
		require.NoError(t, os.MkdirAll(f.srv.dir, 0o700))
		withUmask(0o277, func() {
			tok := newTokens(t)
			require.NoError(t, f.store.Save(tok))
			assert.Equal(t, fs.FileMode(0o600), perm(t, f.tokensPath()))
			sameTokens(t, tok, f.mustLoad(t))
		})
	})

	t.Run("the keychain store makes the directory 0700 too", func(t *testing.T) {
		withUmask(0, func() {
			f := newFixture(t, storetest.NewMemoryKeychain())
			require.NoError(t, f.store.Save(newTokens(t)))
			assert.Equal(t, fs.FileMode(0o700), perm(t, f.srv.dir))
			assert.Equal(t, fs.FileMode(0o600), perm(t, f.recordPath()))
		})
	})
}

func TestLoadRefusesAFileOthersCanRead(t *testing.T) {
	for _, mode := range []fs.FileMode{0o640, 0o604, 0o660, 0o620, 0o602, 0o644} {
		t.Run(mode.String(), func(t *testing.T) {
			f := newFixture(t, store.NoKeychain{})
			tok := newTokens(t)
			require.NoError(t, f.store.Save(tok))
			require.NoError(t, os.Chmod(f.tokensPath(), mode))

			got, ok, err := f.store.Load()
			require.Error(t, err)
			assert.False(t, ok)
			assert.True(t, got.Access.IsEmpty())
			assert.Contains(t, err.Error(), f.tokensPath())
			assert.Contains(t, err.Error(), "chmod 600 "+f.tokensPath())
			for _, secret := range secretsOf(tok) {
				assert.NotContains(t, err.Error(), secret)
			}
			assert.Equal(t, mode, perm(t, f.tokensPath()), "refused, not tightened")
		})
	}

	t.Run("the record too", func(t *testing.T) {
		f := newFixture(t, store.NoKeychain{})
		require.NoError(t, f.store.Save(newTokens(t)))
		require.NoError(t, os.Chmod(f.recordPath(), 0o644))
		_, _, err := f.store.Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "chmod 600 "+f.recordPath())
	})
}

func TestSymlinksAreRefused(t *testing.T) {
	// A token file is never read or written through a symbolic link, even
	// one to a private file of the user's own.
	t.Run("tokens.json", func(t *testing.T) {
		f := newFixture(t, store.NoKeychain{})
		tok := newTokens(t)
		require.NoError(t, f.store.Save(tok))
		elsewhere := filepath.Join(t.TempDir(), "elsewhere.json")
		require.NoError(t, os.Rename(f.tokensPath(), elsewhere))
		require.NoError(t, os.Symlink(elsewhere, f.tokensPath()))

		got, ok, err := f.store.Load()
		require.Error(t, err)
		assert.False(t, ok)
		assert.True(t, got.Access.IsEmpty())
		assert.Contains(t, err.Error(), "symbolic link")
		assert.Contains(t, err.Error(), f.tokensPath())

		err = f.store.Save(newTokens(t))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "symbolic link")
		fi, err := os.Lstat(f.tokensPath())
		require.NoError(t, err)
		assert.Equal(t, fs.ModeSymlink, fi.Mode().Type(), "the link is left as it was")
		assert.True(t, tok.Access.Reveal() == readTokensAt(t, elsewhere), "nothing is written through it")
	})

	t.Run("the record", func(t *testing.T) {
		f := newFixture(t, store.NoKeychain{})
		require.NoError(t, f.store.Save(newTokens(t)))
		elsewhere := filepath.Join(t.TempDir(), "record")
		require.NoError(t, os.Rename(f.recordPath(), elsewhere))
		require.NoError(t, os.Symlink(elsewhere, f.recordPath()))
		_, _, err := f.store.Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "symbolic link")
	})

	t.Run("the server's directory", func(t *testing.T) {
		f := newFixture(t, store.NoKeychain{})
		elsewhere := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Dir(f.srv.dir), 0o700))
		require.NoError(t, os.Symlink(elsewhere, f.srv.dir))
		err := f.store.Save(newTokens(t))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "symbolic link")
		entries, err := os.ReadDir(elsewhere)
		require.NoError(t, err)
		assert.Empty(t, entries, "nothing is written through it")
	})
}

func TestSaveReplacesTheFileWhole(t *testing.T) {
	// Save writes a new file and renames it over tokens.json; it never
	// writes into the old one. A hard link to the old file keeps the old
	// content, which writing in place would have changed.
	f := newFixture(t, store.NoKeychain{})
	first := newTokens(t)
	require.NoError(t, f.store.Save(first))
	link := filepath.Join(f.srv.dir, "old")
	require.NoError(t, os.Link(f.tokensPath(), link))

	require.NoError(t, f.store.Save(newTokens(t)))
	assert.True(t, first.Access.Reveal() == readTokensAt(t, link), "the link was replaced")
}

func TestOnlyRegularFilesAreRead(t *testing.T) {
	// A FIFO in tokens.json's place is refused at once, not waited on.
	f := newFixture(t, store.NoKeychain{})
	require.NoError(t, f.store.Save(newTokens(t)))
	require.NoError(t, os.Remove(f.tokensPath()))
	require.NoError(t, syscall.Mkfifo(f.tokensPath(), 0o600))
	_, ok, err := f.store.Load()
	require.Error(t, err)
	assert.False(t, ok)
	assert.Contains(t, err.Error(), "not a regular file")
}
