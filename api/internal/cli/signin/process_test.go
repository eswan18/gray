package signin_test

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/internal/cli/signin"
	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/internal/testlog"
	"github.com/eswan18/gray/api/wire"
)

// TestMain runs this test binary as a helper process when
// GRAY_SIGNIN_HELPER says so: a second gray, as far as the lock and the
// store are concerned.
func TestMain(m *testing.M) {
	if mode := os.Getenv("GRAY_SIGNIN_HELPER"); mode != "" {
		os.Exit(helperMain(mode))
	}
	os.Exit(m.Run())
}

// The helper's environment.
const (
	envHelper   = "GRAY_SIGNIN_HELPER"
	envDir      = "GRAY_TEST_DIR"      // the server's directory
	envGo       = "GRAY_TEST_GO"       // a file whose appearance starts the helper
	envIdentity = "GRAY_TEST_IDENTITY" // identity's public address, as /config gives it
	envLock     = "GRAY_TEST_LOCK"     // the lock a "hold" helper takes
)

func helperMain(mode string) int {
	switch mode {
	case "refresh":
		return helperRefresh()
	case "hold-exit", "hold-kill":
		unlock, err := signin.FileLocker().Lock(context.Background(), os.Getenv(envLock), 10*time.Second)
		if err != nil {
			fmt.Fprintln(os.Stderr, "helper:", err)
			return 1
		}
		_ = unlock // never called: the process ends holding the lock
		fmt.Println("locked")
		if mode == "hold-exit" {
			return 3
		}
		_, _ = io.Copy(io.Discard, os.Stdin) // until killed
		return 4
	}
	fmt.Fprintln(os.Stderr, "helper: unknown mode", mode)
	return 2
}

// helperRefresh opens the file store in GRAY_TEST_DIR, waits for the go
// file, asks its Session for a token, and prints the first 12 hex digits
// of the token's SHA-256. It says "lock busy" on stderr when it finds the
// lock held.
func helperRefresh() int {
	server, err := prefs.ParseServer(testServer)
	if err != nil {
		fmt.Fprintln(os.Stderr, "helper:", err)
		return 1
	}
	id, err := signin.CheckPublicConfig(server, wire.PublicConfig{IDPPublicURL: os.Getenv(envIdentity),
		CLIClientID: ptr(cliClient), APIResourceURL: ptr(testServer + "/api")})
	if err != nil {
		fmt.Fprintln(os.Stderr, "helper:", err)
		return 1
	}
	dir := os.Getenv(envDir)
	st := store.Open(store.Options{ConfigDir: configOf(dir), Dir: dir, Account: prefs.ServerKey(server), Keychain: store.NoKeychain{}})
	for end := time.Now().Add(deadline); ; time.Sleep(time.Millisecond) {
		if _, err := os.Stat(os.Getenv(envGo)); err == nil {
			break
		}
		if time.Now().After(end) {
			fmt.Fprintln(os.Stderr, "helper: no go file")
			return 1
		}
	}
	s := signin.NewSession(signin.SessionOptions{
		Store:    st,
		Identity: func(context.Context) (signin.Identity, error) { return id, nil },
		Locker:   signin.FileLockerNotifying(func() { fmt.Fprintln(os.Stderr, "lock busy") }),
		LockPath: filepath.Join(dir, "lock"),
		HTTP:     fakeapi.LoopbackOnly(),
	})
	tok, err := s.Token(context.Background())
	if err != nil {
		fmt.Fprintln(os.Stderr, "helper:", err)
		return 1
	}
	sum := sha256.Sum256([]byte(tok))
	fmt.Println(hex.EncodeToString(sum[:])[:12])
	return 0
}

// helper is a running helper process.
type helper struct {
	cmd    *exec.Cmd
	stdout testlog.Buffer
	mu     sync.Mutex
	stderr []string
	lines  chan string // stderr, line by line
	done   chan error
}

func startHelper(t *testing.T, mode string, env ...string) *helper {
	t.Helper()
	h := &helper{lines: make(chan string, 64), done: make(chan error, 1)}
	h.cmd = exec.Command(os.Args[0], "-test.run=^$")
	h.cmd.Env = append(os.Environ(), append([]string{envHelper + "=" + mode}, env...)...)
	h.cmd.Stdout = &h.stdout
	stdin, err := h.cmd.StdinPipe()
	require.NoError(t, err)
	t.Cleanup(func() { _ = stdin.Close() })
	stderr, err := h.cmd.StderrPipe()
	require.NoError(t, err)
	require.NoError(t, h.cmd.Start())
	t.Cleanup(func() { _ = h.cmd.Process.Kill() })
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			h.mu.Lock()
			h.stderr = append(h.stderr, sc.Text())
			h.mu.Unlock()
			h.lines <- sc.Text()
		}
		h.done <- h.cmd.Wait()
	}()
	return h
}

func (h *helper) wait(t *testing.T) error {
	t.Helper()
	select {
	case err := <-h.done:
		return err
	case <-time.After(deadline):
		t.Fatal("the helper never exited")
		return nil
	}
}

func (h *helper) errText() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.stderr, "\n")
}

// skipWithoutLocks skips where the operating system has no lock.
func skipWithoutLocks(t *testing.T) {
	t.Helper()
	takeLock(t, filepath.Join(t.TempDir(), "probe", "lock"))()
}

// Two gray processes find the token near its expiry at once: one refresh
// reaches identity, both end with the same new token, and the sign-in is
// not revoked.
func TestTwoProcessesRefreshOnce(t *testing.T) {
	skipWithoutLocks(t)
	idp := newIDP(t)
	p := newIdentityProxy(t, idp)
	g := newGate()
	p.setToken(g.hold)
	f := newSessionFixture(t, idp, p.URL)
	st := store.Open(store.Options{ConfigDir: configOf(f.dir), Dir: f.dir, Account: prefs.ServerKey(f.server), Keychain: store.NoKeychain{}})
	seedGrant := f.seed(t, 0) // made at identity; stored again below, in the file, with the real clock
	require.NoError(t, f.store().Delete())
	seed := seedGrant
	seed.ExpiresAt = time.Now().Add(30 * time.Second)
	require.NoError(t, st.Save(seed))

	goFile := filepath.Join(t.TempDir(), "go")
	env := []string{envDir + "=" + f.dir, envGo + "=" + goFile, envIdentity + "=" + p.URL}
	a, b := startHelper(t, "refresh", env...), startHelper(t, "refresh", env...)
	require.NoError(t, os.WriteFile(goFile, nil, 0o600))

	// One refresh is held at identity while the other process waits on the
	// lock; then it is let through.
	g.waitArrival(t)
	busy := func(h *helper) bool {
		for {
			select {
			case l := <-h.lines:
				if l == "lock busy" {
					return true
				}
			default:
				return false
			}
		}
	}
	waitFor(t, "the second process to find the lock held", func() bool { return busy(a) || busy(b) })
	close(g.release)

	require.NoError(t, a.wait(t), a.errText())
	require.NoError(t, b.wait(t), b.errText())
	digestA, digestB := strings.TrimSpace(a.stdout.String()), strings.TrimSpace(b.stdout.String())
	assert.Regexp(t, `^[0-9a-f]{12}$`, digestA)
	assert.True(t, digestA == digestB, "the two processes ended with different tokens")
	assert.Equal(t, 1, p.tokenCalls())
	assert.Equal(t, 1, idp.RefreshCalls())

	stored, ok, err := st.Load()
	require.NoError(t, err)
	require.True(t, ok)
	sum := sha256.Sum256([]byte(stored.Access.Reveal()))
	assert.True(t, hex.EncodeToString(sum[:])[:12] == digestA, "the stored token is not the one they print")
	assert.False(t, idp.Revoked(stored.Refresh.Reveal()), "the sign-in was revoked")
	for _, out := range []string{a.stdout.String(), b.stdout.String(), a.errText(), b.errText()} {
		assert.Empty(t, containsAny(out, map[string]string{
			"old access": seed.Access.Reveal(), "old refresh": seed.Refresh.Reveal(), "new access": stored.Access.Reveal(), "new refresh": stored.Refresh.Reveal(),
		}))
	}
}

// The kernel drops a dead process's lock: the lock file it leaves is no
// obstacle, whether it exited without unlocking or was killed.
func TestLockIsReleasedWhenTheHolderDies(t *testing.T) {
	skipWithoutLocks(t)
	for _, mode := range []string{"hold-exit", "hold-kill"} {
		t.Run(mode, func(t *testing.T) {
			path := lockPath(t)
			h := startHelper(t, mode, envLock+"="+path)
			waitFor(t, "the helper to take the lock", func() bool { return strings.Contains(h.stdout.String(), "locked") })
			if mode == "hold-kill" {
				_, err := signin.FileLocker().Lock(context.Background(), path, time.Millisecond)
				require.ErrorIs(t, err, signin.ErrLockTimedOut, "the helper does not hold the lock")
				require.NoError(t, h.cmd.Process.Kill())
			}
			err := h.wait(t)
			var exit *exec.ExitError
			require.True(t, errors.As(err, &exit), "%v", err)
			if mode == "hold-exit" {
				assert.Equal(t, 3, exit.ExitCode())
			}
			assert.FileExists(t, path, "the lock file is left behind")
			start := time.Now()
			unlock, err := signin.FileLocker().Lock(context.Background(), path, time.Second)
			require.NoError(t, err)
			assert.Less(t, time.Since(start), time.Second)
			require.NoError(t, unlock())
		})
	}
}
