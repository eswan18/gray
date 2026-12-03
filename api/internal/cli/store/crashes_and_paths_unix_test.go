//go:build darwin || linux

package store_test

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/store"
)

// The child processes these tests start: this test binary, running one
// test, told what to do by the environment.
const (
	envChild   = "GRAY_TEST_STORE_CHILD"
	envConfig  = "GRAY_TEST_CONFIG_DIR"
	envDir     = "GRAY_TEST_SERVER_DIR"
	envAccount = "GRAY_TEST_ACCOUNT"
	envAccess  = "GRAY_TEST_ACCESS"
)

func childStore() *store.Store {
	return store.Open(store.Options{ConfigDir: os.Getenv(envConfig), Dir: os.Getenv(envDir),
		Account: os.Getenv(envAccount), Keychain: store.NoKeychain{}})
}

func childEnv(f *fixture, extra ...string) []string {
	return append(os.Environ(), append([]string{envConfig + "=" + f.srv.configDir, envDir + "=" + f.srv.dir,
		envAccount + "=" + f.srv.account}, extra...)...)
}

// TestKilledSaveChild saves a sign-in and stops after writing its
// temporary file, before renaming it, until it is killed.
func TestKilledSaveChild(t *testing.T) {
	if os.Getenv(envChild) != "killed-save" {
		t.Skip("run by TestLeftoversOfAKilledSaveAreRemoved")
	}
	defer store.SetBeforeRename(func() {
		fmt.Println("paused")
		_, _ = io.Copy(io.Discard, os.Stdin) // until killed
	})()
	tok := newTokens(t)
	tok.Access = store.NewSecret(os.Getenv(envAccess))
	_ = childStore().Save(tok)
	t.Fatal("the save was not killed")
}

// killedSave runs a Save in another process and kills it, SIGKILL, after
// its temporary file is written and before it is renamed: it leaves a file
// holding a whole record behind.
func killedSave(t *testing.T, f *fixture) string {
	t.Helper()
	access := "acc-" + randomHex(t, 24)
	cmd := exec.Command(os.Args[0], "-test.run=^TestKilledSaveChild$", "-test.count=1")
	cmd.Env = childEnv(f, envChild+"=killed-save", envAccess+"="+access)
	stdin, err := cmd.StdinPipe()
	require.NoError(t, err)
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	line, err := bufio.NewReader(stdout).ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, "paused\n", line)
	require.NoError(t, cmd.Process.Kill())
	_ = cmd.Wait()
	return access
}

func TestLeftoversOfAKilledSaveAreRemoved(t *testing.T) {
	for _, then := range []string{"delete", "save"} {
		t.Run(then, func(t *testing.T) {
			f := newFixture(t, store.NoKeychain{})
			first := newTokens(t)
			require.NoError(t, f.store.Save(first))
			access := killedSave(t, f)

			left := f.leftovers(t)
			require.Len(t, left, 1)
			assert.Contains(t, string(readFile(t, left[0])), access, "the leftover holds the killed save's record")
			sameTokens(t, first, f.mustLoad(t)) // Load ignores it

			switch then {
			case "delete":
				require.NoError(t, f.store.Delete())
				_, ok, err := f.store.Load()
				require.NoError(t, err)
				assert.False(t, ok)
			case "save":
				next := newTokens(t)
				require.NoError(t, f.store.Save(next))
				sameTokens(t, next, f.mustLoad(t))
			}
			assert.Empty(t, f.leftovers(t), "a leftover survived")
		})
	}
}

// The cleanup takes regular files only, never follows a link, and leaves
// another user's file alone.
func TestLeftoverCleanupTouchesOnlyItsOwnFiles(t *testing.T) {
	f := newFixture(t, store.NoKeychain{})
	require.NoError(t, f.store.Save(newTokens(t)))
	target := filepath.Join(t.TempDir(), "elsewhere")
	require.NoError(t, os.WriteFile(target, []byte("not gray's"), 0o600))
	link := filepath.Join(f.srv.dir, ".tokens.json.tmp-link")
	require.NoError(t, os.Symlink(target, link))
	dir := filepath.Join(f.srv.dir, ".tokens.json.tmp-dir")
	require.NoError(t, os.Mkdir(dir, 0o700))
	other := filepath.Join(f.srv.dir, ".tokens.json.tmp-other")
	require.NoError(t, os.WriteFile(other, []byte("x"), 0o600))
	root := os.Getuid() == 0
	if root {
		require.NoError(t, os.Lchown(other, 4242, 4242))
	}

	require.NoError(t, f.store.Delete())
	assert.Equal(t, "not gray's", string(readFile(t, target)), "the link was followed")
	_, err := os.Lstat(link)
	assert.NoError(t, err, "the link itself is not a leftover")
	assert.DirExists(t, dir)
	if root {
		assert.FileExists(t, other, "another user's file was removed")
	} else {
		assert.NoFileExists(t, other)
	}
}

// Every directory from the root of the file system down to the server's
// is checked: none below the configuration directory may be a link or
// anyone else's or writable by others, and none above it writable by
// others unless sticky, or anyone's but the user's or root's.
func TestEveryDirectoryOnThePathIsChecked(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, f *fixture)
		want  string
	}{
		{"servers is a link", func(t *testing.T, f *fixture) {
			servers := filepath.Dir(f.srv.dir)
			require.NoError(t, os.RemoveAll(servers))
			elsewhere := t.TempDir()
			require.NoError(t, os.Symlink(elsewhere, servers))
		}, "symbolic link"},
		{"servers can be written by the group", func(t *testing.T, f *fixture) {
			require.NoError(t, os.Chmod(filepath.Dir(f.srv.dir), 0o770))
		}, "other users"},
		{"the configuration directory can be written by anyone", func(t *testing.T, f *fixture) {
			require.NoError(t, os.Chmod(f.srv.configDir, 0o777))
		}, "other users"},
		{"a directory above can be written by anyone", func(t *testing.T, f *fixture) {
			require.NoError(t, os.Chmod(filepath.Dir(f.srv.configDir), 0o777))
		}, "other users"},
	}
	for _, tt := range cases {
		for _, op := range []string{"save", "load"} {
			t.Run(tt.name+", "+op, func(t *testing.T) {
				f := newPathFixture(t)
				require.NoError(t, f.store.Save(newTokens(t)))
				tt.setup(t, f)
				var err error
				switch op {
				case "save":
					err = f.store.Save(newTokens(t))
				case "load":
					_, _, err = f.store.Load()
				}
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.want)
			})
		}
	}

	// A directory above writable by anyone but sticky, as /tmp, is fine.
	f := newPathFixture(t)
	require.NoError(t, os.Chmod(filepath.Dir(f.srv.configDir), 0o777|os.ModeSticky))
	require.NoError(t, f.store.Save(newTokens(t)))
	_, ok, err := f.store.Load()
	require.NoError(t, err)
	assert.True(t, ok)

	// A server directory outside the configuration directory is refused.
	g := newPathFixture(t)
	s := store.Open(store.Options{ConfigDir: g.srv.configDir, Dir: filepath.Join(t.TempDir(), "x"), Account: g.srv.account,
		Keychain: store.NoKeychain{}})
	require.Error(t, s.Save(newTokens(t)))
	s = store.Open(store.Options{Dir: g.srv.dir, Account: g.srv.account, Keychain: store.NoKeychain{}})
	require.Error(t, s.Save(newTokens(t)), "no configuration directory")

	if os.Getuid() == 0 {
		h := newPathFixture(t)
		require.NoError(t, h.store.Save(newTokens(t)))
		require.NoError(t, os.Lchown(filepath.Dir(h.srv.dir), 4242, 4242))
		_, _, err := h.store.Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "another user")
	}
}

// newPathFixture is a fixture whose configuration directory is two levels
// below a test directory, so that a test may change the directory above it.
func newPathFixture(t *testing.T) *fixture {
	t.Helper()
	parent := filepath.Join(t.TempDir(), "home")
	require.NoError(t, os.Mkdir(parent, 0o755))
	return newFixtureAt(t, filepath.Join(parent, "config"), "https://app.test", store.NoKeychain{})
}

// A file system that does not keep Unix permissions (the chmod is ignored)
// is refused, not trusted.
func TestAChmodThatDoesNotTakeIsRefused(t *testing.T) {
	f := newPathFixture(t)
	require.NoError(t, os.MkdirAll(f.srv.dir, 0o755))
	require.NoError(t, os.Chmod(f.srv.dir, 0o755))
	defer store.SetChmod(func(string, os.FileMode) error { return nil })()
	err := f.store.Save(newTokens(t))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "permissions")
	assert.NoFileExists(t, f.tokensPath())
}

// TestStressChild saves and loads a file store 200 times, checking each
// load is one whole record.
func TestStressChild(t *testing.T) {
	if os.Getenv(envChild) != "stress" {
		t.Skip("run by TestManyProcessesNeverTearARecord")
	}
	s := childStore()
	id := os.Getenv(envAccess)
	for i := range 200 {
		if i%2 == 0 {
			suffix := id + "-" + strconv.Itoa(i) + "-" + randomHex(t, 6)
			tok := newTokens(t)
			tok.Access, tok.Refresh = store.NewSecret("acc-"+suffix), store.NewSecret("ref-"+suffix)
			require.NoError(t, s.Save(tok))
			continue
		}
		got, ok, err := s.Load()
		require.NoError(t, err)
		require.True(t, ok)
		a, r := got.Access.Reveal(), got.Refresh.Reveal()
		require.True(t, strings.TrimPrefix(a, "acc-") == strings.TrimPrefix(r, "ref-"), "a load mixed two records")
	}
}

// Eight processes, each saving and loading 200 times at once without the
// lock: no load is torn or a mix of two records, and no temporary file is
// left behind.
func TestManyProcessesNeverTearARecord(t *testing.T) {
	f := newFixture(t, store.NoKeychain{})
	require.NoError(t, f.store.Save(newTokens(t)))
	cmds := make([]*exec.Cmd, 8)
	outs := make([]*strings.Builder, 8)
	start := time.Now()
	for i := range cmds {
		cmds[i] = exec.Command(os.Args[0], "-test.run=^TestStressChild$", "-test.count=1", "-test.v")
		cmds[i].Env = childEnv(f, envChild+"=stress", envAccess+"=p"+strconv.Itoa(i))
		outs[i] = &strings.Builder{}
		cmds[i].Stdout, cmds[i].Stderr = outs[i], outs[i]
		require.NoError(t, cmds[i].Start())
	}
	for i, c := range cmds {
		require.NoError(t, c.Wait(), "%s", outs[i])
		require.Contains(t, outs[i].String(), "--- PASS: TestStressChild")
	}
	t.Logf("8 processes x 200 operations in %s", time.Since(start).Round(time.Millisecond))
	assert.Empty(t, f.leftovers(t))
	_, ok, err := f.store.Load()
	require.NoError(t, err)
	assert.True(t, ok)
}
