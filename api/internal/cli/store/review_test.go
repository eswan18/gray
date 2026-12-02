package store_test

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/internal/cli/store/storetest"
)

// leftovers are the temporary files of the store left in the server's
// directory.
func (f *fixture) leftovers(t testing.TB) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(f.srv.dir, ".*.tmp-*"))
	require.NoError(t, err)
	return m
}

// A temporary file whose writer is still writing it is never removed by
// another Save: only one whose writer is gone is a leftover.
func TestATemporaryFileInUseIsKept(t *testing.T) {
	f := newFixture(t, store.NoKeychain{})
	require.NoError(t, f.store.Save(newTokens(t)))
	paused, release := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	defer store.SetBeforeRename(func() {
		if first.CompareAndSwap(false, true) { // the first save only
			close(paused)
			<-release
		}
	})()
	mine := newTokens(t)
	done := make(chan error, 1)
	go func() { done <- f.open().Save(mine) }()
	<-paused
	require.Len(t, f.leftovers(t), 1)

	other := newTokens(t)
	require.NoError(t, f.open().Save(other))
	require.Len(t, f.leftovers(t), 1, "another writer's file was removed")
	close(release)
	require.NoError(t, <-done)
	assert.Empty(t, f.leftovers(t))
	sameTokens(t, mine, f.mustLoad(t))
}

// Every keychain call is bounded: an unlock prompt nobody answers, or a
// Secret Service that never replies, is a refusal after KeychainTimeout,
// and nothing falls back to a file.
func TestKeychainCallsAreBounded(t *testing.T) {
	cases := []struct {
		name  string
		stall string
		setup func(t *testing.T, f *fixture)
		run   func(f *fixture) error
		check func(t *testing.T, f *fixture)
	}{
		{"a first save", "set", nil, func(f *fixture) error { return f.store.Save(newTokens(t)) },
			func(t *testing.T, f *fixture) {
				assert.NoFileExists(t, f.tokensPath())
				assert.NoFileExists(t, f.recordPath())
			}},
		{"a load", "get", func(t *testing.T, f *fixture) { require.NoError(t, f.store.Save(newTokens(t))) },
			func(f *fixture) error { _, _, err := f.store.Load(); return err }, nil},
		{"a delete", "delete", func(t *testing.T, f *fixture) { require.NoError(t, f.store.Save(newTokens(t))) },
			func(f *fixture) error { return f.store.Delete() },
			func(t *testing.T, f *fixture) { assert.FileExists(t, f.recordPath(), "the record was removed") }},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				kc := &stallingKeychain{MemoryKeychain: storetest.NewMemoryKeychain(), stop: make(chan struct{})}
				defer close(kc.stop)
				f := newFixture(t, kc)
				if tt.setup != nil {
					tt.setup(t, f)
				}
				kc.stall(tt.stall)
				start := time.Now()
				err := tt.run(f)
				require.Error(t, err)
				assert.ErrorIs(t, err, store.ErrKeychainTimedOut)
				assert.NotErrorIs(t, err, store.ErrKeychainUnavailable, "a keychain that does not answer is not a missing one")
				assert.Equal(t, store.KeychainTimeout, time.Since(start))
				assert.Contains(t, err.Error(), "unlock")
				if tt.check != nil {
					tt.check(t, f)
				}
			})
		})
	}
	t.Run("a bound of its own", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			kc := &stallingKeychain{MemoryKeychain: storetest.NewMemoryKeychain(), stop: make(chan struct{})}
			defer close(kc.stop)
			f := newFixture(t, kc)
			s := store.Open(store.Options{ConfigDir: f.srv.configDir, Dir: f.srv.dir, Account: f.srv.account, Keychain: kc,
				KeychainTimeout: 5 * time.Second})
			kc.stall("set")
			start := time.Now()
			require.ErrorIs(t, s.Save(newTokens(t)), store.ErrKeychainTimedOut)
			assert.Equal(t, 5*time.Second, time.Since(start))
		})
	})
}

// stallingKeychain waits until stop for the operation it is told to stall.
type stallingKeychain struct {
	*storetest.MemoryKeychain
	mu      sync.Mutex
	stalled string
	stop    chan struct{}
}

func (k *stallingKeychain) stall(op string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.stalled = op
}

func (k *stallingKeychain) wait(op string) bool {
	k.mu.Lock()
	stall := k.stalled == op
	k.mu.Unlock()
	if stall {
		<-k.stop
	}
	return stall
}

func (k *stallingKeychain) Get(service, account string) (string, error) {
	if k.wait("get") {
		return "", errors.New("stopped")
	}
	return k.MemoryKeychain.Get(service, account)
}

func (k *stallingKeychain) Set(service, account, secret string) error {
	if k.wait("set") {
		return errors.New("stopped")
	}
	return k.MemoryKeychain.Set(service, account, secret)
}

func (k *stallingKeychain) Delete(service, account string) error {
	if k.wait("delete") {
		return errors.New("stopped")
	}
	return k.MemoryKeychain.Delete(service, account)
}

// With the record saying the file holds the sign-in, a keychain that
// refuses or does not answer during a delete is a notice: the file and the
// record are still removed, and logout succeeds.
func TestDeleteOfAFileSignInSurvivesTheKeychain(t *testing.T) {
	for name, kcErr := range map[string]error{"refuses": refusal, "times out": store.ErrKeychainTimedOut} {
		t.Run(name, func(t *testing.T) {
			kc := storetest.NewMemoryKeychain()
			kc.Fail("set", noService)
			f := newFixture(t, kc)
			require.NoError(t, f.store.Save(newTokens(t)))
			kc.Fail("delete", kcErr)
			before := len(f.notices.all())
			require.NoError(t, f.store.Delete())
			assert.NoFileExists(t, f.tokensPath())
			assert.NoFileExists(t, f.recordPath())
			notes := f.notices.all()[before:]
			require.Len(t, notes, 1)
			assert.Contains(t, notes[0], "keychain")
		})
	}
	// The record saying keychain, a refusal is still an error.
	kc := storetest.NewMemoryKeychain()
	f := newFixture(t, kc)
	require.NoError(t, f.store.Save(newTokens(t)))
	kc.Fail("delete", refusal)
	require.Error(t, f.store.Delete())
	assert.FileExists(t, f.recordPath())
}

// On a system where gray cannot check who may read a file, the file store
// refuses rather than running without its checks; the keychain still works.
func TestFileStoreRefusesWhereItCannotCheck(t *testing.T) {
	unsupported := errors.New("the file store is not supported on this operating system yet")
	defer store.SetFileStoreCheck(func() error { return unsupported })()

	f := newFixture(t, store.NoKeychain{})
	err := f.store.Save(newTokens(t))
	require.ErrorIs(t, err, unsupported)
	assert.NoFileExists(t, f.tokensPath())
	assert.NoFileExists(t, f.recordPath())
	require.ErrorIs(t, f.openWith(store.ChooseFile).Save(newTokens(t)), unsupported)
	assert.NoFileExists(t, f.tokensPath())

	kc := storetest.NewMemoryKeychain()
	g := newFixture(t, kc)
	tok := newTokens(t)
	require.NoError(t, g.store.Save(tok), "the keychain is not affected")
	sameTokens(t, tok, g.mustLoad(t))

	// A sign-in recorded in the file before is not read.
	restore := store.SetFileStoreCheck(func() error { return nil })
	h := newFixture(t, store.NoKeychain{})
	require.NoError(t, h.store.Save(newTokens(t)))
	restore()
	_, _, err = h.store.Load()
	require.ErrorIs(t, err, unsupported)
}

// When a save moves a sign-in from one store to the other, an old copy that
// cannot be removed is reported, not ignored.
func TestAMoveReportsAnOldCopyLeftBehind(t *testing.T) {
	kc := storetest.NewMemoryKeychain()
	f := newFixture(t, kc)
	require.NoError(t, f.store.Save(newTokens(t)))
	kc.Fail("delete", refusal)
	require.NoError(t, f.openWith(store.ChooseFile).Save(newTokens(t)))
	notes := strings.Join(f.notices.all(), "\n")
	assert.Contains(t, notes, "could not be removed")
	assert.Contains(t, notes, "keychain")

	// The same when the keychain has gone away.
	kc2 := storetest.NewMemoryKeychain()
	g := newFixture(t, kc2)
	require.NoError(t, g.store.Save(newTokens(t)))
	kc2.Fail("set", noService)
	kc2.Fail("delete", refusal)
	require.NoError(t, g.store.Save(newTokens(t)))
	assert.Contains(t, strings.Join(g.notices.all(), "\n"), "could not be removed")
}
