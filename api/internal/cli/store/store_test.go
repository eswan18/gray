package store_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/internal/cli/store/storetest"
)

// noService is how a keychain says that no keychain service exists here, as
// SystemKeychain does on a Linux machine without a session bus.
var noService = fmt.Errorf("%w: no D-Bus session bus", store.ErrKeychainUnavailable)

// refusal is how a keychain that exists says no: locked, or access denied.
var refusal = errors.New("User interaction is not allowed.")

func TestFirstSaveUsesTheKeychain(t *testing.T) {
	kc := storetest.NewMemoryKeychain()
	f := newFixture(t, kc)
	tok := newTokens(t)
	require.NoError(t, f.store.Save(tok))

	entries := kc.Entries()
	require.Len(t, entries, 1)
	value, ok := entries[f.entryKey()]
	require.True(t, ok, "the entry is service gray, account ServerKey: %v", entries)
	var members map[string]any
	require.NoError(t, json.Unmarshal([]byte(value), &members))
	assert.True(t, members["access_token"] == tok.Access.Reveal(), "access_token")

	k, recorded := f.kind(t)
	assert.True(t, recorded)
	assert.Equal(t, store.KindKeychain, k)
	assert.Equal(t, "keychain\n", string(readFile(t, f.recordPath())))
	assert.Equal(t, f.srv.account+"\n", string(readFile(t, filepath.Join(f.srv.dir, "server"))))
	assert.NoFileExists(t, f.tokensPath())
	assert.Empty(t, f.notices.all())
	sameTokens(t, tok, f.mustLoad(t))
}

func TestFirstSaveFallsBackToAFileWithOneNotice(t *testing.T) {
	kc := storetest.NewMemoryKeychain()
	kc.Fail("set", noService)
	f := newFixture(t, kc)
	tok := newTokens(t)
	require.NoError(t, f.store.Save(tok))

	assert.FileExists(t, f.tokensPath())
	k, recorded := f.kind(t)
	assert.True(t, recorded)
	assert.Equal(t, store.KindFile, k)
	assert.Equal(t, "file\n", string(readFile(t, f.recordPath())))
	require.Len(t, f.notices.all(), 1)
	notice := f.notices.all()[0]
	assert.Equal(t, "note: no keychain is available; your sign-in is stored in "+f.tokensPath()+", readable only by you", notice)
	assert.Empty(t, kc.Entries())

	// The second save goes to the file without asking the keychain, and says
	// nothing.
	next := newTokens(t)
	require.NoError(t, f.store.Save(next))
	assert.Len(t, f.notices.all(), 1)
	sameTokens(t, next, f.mustLoad(t))
	for _, n := range f.notices.all() {
		for _, secret := range append(secretsOf(tok), secretsOf(next)...) {
			assert.NotContains(t, n, secret)
		}
	}
}

func TestFirstSaveRefusedByTheKeychainStoresNothing(t *testing.T) {
	// A keychain that exists but refuses (locked, or access denied) is an
	// error. The sign-in is never moved to a file the user did not choose.
	kc := storetest.NewMemoryKeychain()
	kc.Fail("set", refusal)
	f := newFixture(t, kc)
	err := f.store.Save(newTokens(t))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "keychain")
	assert.Contains(t, err.Error(), "User interaction is not allowed.")
	assert.NotErrorIs(t, err, store.ErrKeychainUnavailable)

	assert.NoFileExists(t, f.tokensPath())
	_, recorded := f.kind(t)
	assert.False(t, recorded)
	assert.Empty(t, f.notices.all())
	_, ok, err := f.store.Load()
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestTheRecordIsFollowed(t *testing.T) {
	t.Run("keychain recorded and unreadable", func(t *testing.T) {
		kc := storetest.NewMemoryKeychain()
		f := newFixture(t, kc)
		require.NoError(t, f.store.Save(newTokens(t)))
		// A tokens.json beside it, as an older state might have left.
		other := newTokens(t)
		data, err := json.Marshal(map[string]any{"access_token": other.Access.Reveal(), "refresh_token": other.Refresh.Reveal(),
			"client_id": other.ClientID, "token_url": other.TokenURL})
		require.NoError(t, err)
		writePrivate(t, f.tokensPath(), data)

		for _, cause := range []error{refusal, noService} {
			kc.Fail("get", cause)
			got, ok, err := f.store.Load()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "the keychain could not be read")
			assert.False(t, ok)
			assert.True(t, got.Access.IsEmpty(), "the file is not read")
			for _, secret := range secretsOf(other) {
				assert.NotContains(t, err.Error(), secret)
			}
		}
	})

	t.Run("keychain recorded and the entry gone", func(t *testing.T) {
		// Removed by hand, say: nothing is stored, so gray is signed out.
		kc := storetest.NewMemoryKeychain()
		f := newFixture(t, kc)
		require.NoError(t, f.store.Save(newTokens(t)))
		require.NoError(t, kc.Delete(store.KeychainService, f.srv.account))
		_, ok, err := f.store.Load()
		require.NoError(t, err)
		assert.False(t, ok)
	})

	t.Run("file recorded: the keychain is never called", func(t *testing.T) {
		kc := storetest.NewMemoryKeychain()
		kc.Fail("set", noService)
		f := newFixture(t, kc)
		require.NoError(t, f.store.Save(newTokens(t)))
		kc.Fail("set", nil) // the keychain is back
		before := len(kc.Calls())

		next := newTokens(t)
		require.NoError(t, f.store.Save(next))
		sameTokens(t, next, f.mustLoad(t))
		_, _, err := f.store.Kind()
		require.NoError(t, err)
		assert.Len(t, kc.Calls(), before, "calls: %v", kc.Calls()[before:])
		assert.Empty(t, kc.Entries())
	})
}

func TestKeychainFailureAfterARefreshMovesToTheFile(t *testing.T) {
	// The keychain was used, and is no longer there (the session bus went
	// away): the new tokens, whose refresh token is the only good one now,
	// go to the file, the record follows, and the old entry is removed.
	for _, deleteFails := range []bool{false, true} {
		t.Run(fmt.Sprintf("delete fails %v", deleteFails), func(t *testing.T) {
			kc := storetest.NewMemoryKeychain()
			f := newFixture(t, kc)
			require.NoError(t, f.store.Save(newTokens(t)))
			kc.Fail("set", noService)
			if deleteFails {
				kc.Fail("delete", noService)
			}
			next := newTokens(t)
			require.NoError(t, f.store.Save(next))

			assert.FileExists(t, f.tokensPath())
			k, recorded := f.kind(t)
			assert.True(t, recorded)
			assert.Equal(t, store.KindFile, k)
			if !deleteFails {
				assert.Empty(t, kc.Entries())
			}
			// An old entry that could not be removed is said so, not
			// ignored (review S8).
			notices := f.notices.all()
			want := 1
			if deleteFails {
				want = 2
				assert.Contains(t, notices[0], "the old copy of this sign-in in the keychain could not be removed")
			}
			require.Len(t, notices, want)
			assert.Equal(t, "note: the keychain is no longer available; your sign-in is now stored in "+f.tokensPath()+", readable only by you",
				notices[want-1])
			sameTokens(t, next, f.mustLoad(t))
		})
	}
}

func TestKeychainRefusalAfterARefreshKeepsTheRecord(t *testing.T) {
	// The keychain is there but refuses the new tokens: an error, and
	// nothing moves to a file.
	kc := storetest.NewMemoryKeychain()
	f := newFixture(t, kc)
	first := newTokens(t)
	require.NoError(t, f.store.Save(first))
	kc.Fail("set", refusal)
	err := f.store.Save(newTokens(t))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "keychain")

	assert.NoFileExists(t, f.tokensPath())
	k, _ := f.kind(t)
	assert.Equal(t, store.KindKeychain, k)
	assert.Empty(t, f.notices.all())
	sameTokens(t, first, f.mustLoad(t))
}

func TestDeleteRemovesEverything(t *testing.T) {
	checkEmpty := func(t *testing.T, f *fixture, kc *storetest.MemoryKeychain) {
		t.Helper()
		assert.NotContains(t, kc.Entries(), f.entryKey())
		assert.NoFileExists(t, f.tokensPath())
		assert.NoFileExists(t, f.recordPath())
		_, ok, err := f.store.Load()
		require.NoError(t, err)
		assert.False(t, ok)
	}

	t.Run("keychain", func(t *testing.T) {
		kc := storetest.NewMemoryKeychain()
		f := newFixture(t, kc)
		require.NoError(t, f.store.Save(newTokens(t)))
		require.NoError(t, f.store.Delete())
		checkEmpty(t, f, kc)
	})

	t.Run("file", func(t *testing.T) {
		kc := storetest.NewMemoryKeychain()
		kc.Fail("set", noService)
		f := newFixture(t, kc)
		require.NoError(t, f.store.Save(newTokens(t)))
		kc.Fail("delete", noService) // no keychain, still: success
		require.NoError(t, f.store.Delete())
		checkEmpty(t, f, kc)
	})

	t.Run("every copy, whatever the record says", func(t *testing.T) {
		kc := storetest.NewMemoryKeychain()
		kc.Fail("set", noService)
		f := newFixture(t, kc)
		require.NoError(t, f.store.Save(newTokens(t)))
		// A stale keychain entry beside the recorded file.
		kc.Fail("set", nil)
		require.NoError(t, kc.Set(store.KeychainService, f.srv.account, "stale-"+randomHex(t, 8)))
		require.NoError(t, f.store.Delete())
		checkEmpty(t, f, kc)
	})

	t.Run("nothing stored", func(t *testing.T) {
		kc := storetest.NewMemoryKeychain()
		f := newFixture(t, kc)
		require.NoError(t, f.store.Delete())
		require.NoError(t, f.store.Delete())
		checkEmpty(t, f, kc)
	})

	t.Run("the keychain recorded but not available here", func(t *testing.T) {
		// Over SSH without a session bus, say: the entry is still there, so
		// signing out here would leave it behind. An error, and the record
		// stays.
		kc := storetest.NewMemoryKeychain()
		f := newFixture(t, kc)
		require.NoError(t, f.store.Save(newTokens(t)))
		kc.Fail("delete", noService)
		err := f.store.Delete()
		require.Error(t, err)
		assert.ErrorIs(t, err, store.ErrKeychainUnavailable)
		k, recorded := f.kind(t)
		assert.True(t, recorded)
		assert.Equal(t, store.KindKeychain, k)
	})

	t.Run("a copy that cannot be removed", func(t *testing.T) {
		// The keychain refuses: an error, and the record stays, so gray still
		// knows where the remaining copy is.
		kc := storetest.NewMemoryKeychain()
		f := newFixture(t, kc)
		require.NoError(t, f.store.Save(newTokens(t)))
		kc.Fail("delete", refusal)
		err := f.store.Delete()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "keychain")
		k, recorded := f.kind(t)
		assert.True(t, recorded)
		assert.Equal(t, store.KindKeychain, k)

		kc.Fail("delete", nil)
		require.NoError(t, f.store.Delete())
		checkEmpty(t, f, kc)
	})
}

func TestServersSideBySide(t *testing.T) {
	configDir := filepath.Join(t.TempDir(), "config")
	kc := storetest.NewMemoryKeychain()
	a := newFixtureAt(t, configDir, "https://a.test", kc)
	b := newFixtureAt(t, configDir, "http://127.0.0.1:8080", kc)
	ta, tb := newTokens(t), newTokens(t)
	require.NoError(t, a.store.Save(ta))
	require.NoError(t, b.store.Save(tb))
	assert.Len(t, kc.Entries(), 2)
	assert.NotEqual(t, a.srv.dir, b.srv.dir)
	sameTokens(t, ta, a.mustLoad(t))
	sameTokens(t, tb, b.mustLoad(t))

	require.NoError(t, a.store.Delete())
	_, ok, err := a.store.Load()
	require.NoError(t, err)
	assert.False(t, ok)
	sameTokens(t, tb, b.mustLoad(t))

	// File stores side by side too.
	none := store.NoKeychain{}
	c := newFixtureAt(t, configDir, "https://c.test", none)
	d := newFixtureAt(t, configDir, "https://d.test", none)
	tc, td := newTokens(t), newTokens(t)
	require.NoError(t, c.store.Save(tc))
	require.NoError(t, d.store.Save(td))
	require.NoError(t, c.store.Delete())
	assert.NoFileExists(t, c.tokensPath())
	sameTokens(t, td, d.mustLoad(t))
	sameTokens(t, tb, b.mustLoad(t))
}

func TestCorruptStoreIsAnError(t *testing.T) {
	const msg = "the stored sign-in cannot be read; run gray login"
	garbage := "garbage-" + randomHex(t, 12)
	good := newTokens(t)
	goodJSON, err := json.Marshal(map[string]any{"access_token": good.Access.Reveal(), "client_id": "c", "token_url": "u"})
	require.NoError(t, err)

	type setup func(t *testing.T, f *fixture, kc *storetest.MemoryKeychain)
	inFile := func(content string) setup {
		return func(t *testing.T, f *fixture, kc *storetest.MemoryKeychain) {
			kc.Fail("set", noService)
			require.NoError(t, f.store.Save(newTokens(t)))
			writePrivate(t, f.tokensPath(), []byte(content))
		}
	}
	inKeychain := func(content string) setup {
		return func(t *testing.T, f *fixture, kc *storetest.MemoryKeychain) {
			require.NoError(t, f.store.Save(newTokens(t)))
			require.NoError(t, kc.Set(store.KeychainService, f.srv.account, content))
		}
	}
	record := func(content string) setup {
		return func(t *testing.T, f *fixture, kc *storetest.MemoryKeychain) {
			require.NoError(t, f.store.Save(newTokens(t)))
			writePrivate(t, f.recordPath(), []byte(content))
		}
	}
	tests := []struct {
		name  string
		setup setup
	}{
		{"tokens.json not JSON", inFile(garbage)},
		{"tokens.json cut short", inFile(`{"access_token":"` + garbage)},
		{"tokens.json with more after the JSON", inFile(string(goodJSON) + garbage)},
		{"tokens.json null", inFile("null")},
		{"tokens.json a list", inFile(`["` + garbage + `"]`)},
		{"tokens.json without an access token", inFile(`{"refresh_token":"` + garbage + `"}`)},
		{"tokens.json of the wrong shape", inFile(`{"access_token":["` + garbage + `"]}`)},
		{"tokens.json too large", inFile(`{"access_token":"` + garbage + strings.Repeat("x", 70_000) + `"}`)},
		{"the keychain value not JSON", inKeychain(garbage)},
		{"the keychain value without an access token", inKeychain(`{"scope":"` + garbage + `"}`)},
		{"an unknown record", record("cloud\n")},
		{"an empty record", record("")},
		{"a record of two lines", record("keychain\nfile\n")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kc := storetest.NewMemoryKeychain()
			f := newFixture(t, kc)
			tt.setup(t, f, kc)
			got, ok, err := f.store.Load()
			require.Error(t, err)
			assert.ErrorIs(t, err, store.ErrCorrupt)
			assert.Contains(t, err.Error(), msg)
			assert.NotContains(t, err.Error(), garbage)
			assert.NotContains(t, err.Error(), good.Access.Reveal())
			assert.False(t, ok)
			assert.True(t, got.Access.IsEmpty())

			// gray login stores a sign-in again, whatever was there.
			kc.Fail("set", nil)
			next := newTokens(t)
			require.NoError(t, f.store.Save(next))
			sameTokens(t, next, f.mustLoad(t))
		})
	}
}

func TestNoTokenInAnyError(t *testing.T) {
	// A keychain whose errors quote what it was given: the store's errors
	// and notices still hold no token.
	tok := newTokens(t)
	quoting := &quotingKeychain{MemoryKeychain: storetest.NewMemoryKeychain(), quote: true}
	f := newFixture(t, quoting)
	err := f.store.Save(tok)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "keychain")
	for _, secret := range secretsOf(tok) {
		assert.NotContains(t, err.Error(), secret)
	}

	// The same after a refresh, with the keychain recorded.
	quoting.quote = false
	require.NoError(t, f.store.Save(tok))
	quoting.quote = true
	next := newTokens(t)
	err = f.store.Save(next)
	require.Error(t, err)
	for _, secret := range append(secretsOf(tok), secretsOf(next)...) {
		assert.NotContains(t, err.Error(), secret)
	}
	for _, n := range f.notices.all() {
		for _, secret := range append(secretsOf(tok), secretsOf(next)...) {
			assert.NotContains(t, n, secret)
		}
	}
}

// quotingKeychain refuses every Set with an error that quotes the secret,
// while quote is set.
type quotingKeychain struct {
	*storetest.MemoryKeychain
	quote bool
}

func (q *quotingKeychain) Set(service, account, secret string) error {
	if !q.quote {
		return q.MemoryKeychain.Set(service, account, secret)
	}
	return fmt.Errorf("cannot store %q for %s", secret, account)
}

func TestConcurrentSavesNeverTear(t *testing.T) {
	// Several gray commands saving and loading one file store at once: every
	// load is one whole saved record, never part of one or a mix of two.
	f := newFixture(t, store.NoKeychain{})
	first := newTokens(t)
	require.NoError(t, f.store.Save(first))

	const writers, saves, readers = 4, 8, 4
	saved := map[string]store.Tokens{first.Access.Reveal(): first}
	batches := make([][]store.Tokens, writers)
	for w := range batches {
		for range saves {
			tok := newTokens(t)
			batches[w] = append(batches[w], tok)
			saved[tok.Access.Reveal()] = tok
		}
	}
	var writing sync.WaitGroup
	errs := make(chan error, writers*saves+readers)
	for _, batch := range batches {
		writing.Go(func() {
			s := f.open()
			for _, tok := range batch {
				if err := s.Save(tok); err != nil {
					errs <- err
				}
			}
		})
	}
	done := make(chan struct{})
	var reading sync.WaitGroup
	for range readers {
		reading.Go(func() {
			s := f.open()
			for {
				got, ok, err := s.Load()
				switch {
				case err != nil:
					errs <- err
					return
				case !ok:
					errs <- errors.New("a load found nothing stored")
					return
				case !equalTokens(saved[got.Access.Reveal()], got):
					errs <- errors.New("a load returned a record that was never saved")
					return
				}
				select {
				case <-done:
					return
				default:
				}
			}
		})
	}
	writing.Wait()
	close(done)
	reading.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestARelativeDirectoryIsRefused(t *testing.T) {
	// prefs.ServerDir of an empty configuration directory is relative, and
	// would put tokens in the working directory.
	s := store.Open(store.Options{Dir: filepath.Join("servers", "0123456789abcdef"), Account: "https://app.test", Keychain: store.NoKeychain{}})
	assert.ErrorContains(t, s.Save(newTokens(t)), "absolute path")
	_, _, err := s.Load()
	assert.ErrorContains(t, err, "absolute path")
	_, _, err = s.Kind()
	assert.ErrorContains(t, err, "absolute path")
	assert.ErrorContains(t, s.Delete(), "absolute path")
	assert.NoDirExists(t, "servers")
}

// A stored sign-in names its server in <dir>/server. One that names another
// server, or none, is not used: it was not written by this gray for this
// server, and its tokens or token endpoint could be anyone's.
func TestARecordForAnotherServerIsNotUsed(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, f *fixture)
	}{
		{"another server", func(t *testing.T, f *fixture) {
			writePrivate(t, filepath.Join(f.srv.dir, "server"), []byte("https://evil.test\n"))
		}},
		{"a server with no newline", func(t *testing.T, f *fixture) {
			writePrivate(t, filepath.Join(f.srv.dir, "server"), []byte(f.srv.account))
		}},
		{"no server file", func(t *testing.T, f *fixture) {
			require.NoError(t, os.Remove(filepath.Join(f.srv.dir, "server")))
		}},
	} {
		for _, kind := range []string{"keychain", "file"} {
			t.Run(tc.name+" in the "+kind, func(t *testing.T) {
				kc := storetest.NewMemoryKeychain()
				if kind == "file" {
					kc.Fail("set", noService)
				}
				f := newFixture(t, kc)
				tok := newTokens(t)
				require.NoError(t, f.store.Save(tok))
				tc.setup(t, f)

				_, ok, err := f.store.Load()
				require.Error(t, err)
				assert.ErrorIs(t, err, store.ErrCorrupt)
				assert.False(t, ok)
				assert.Contains(t, err.Error(), filepath.Join(f.srv.dir, "server"))
				assert.Contains(t, err.Error(), f.srv.account)
				assert.NotContains(t, err.Error(), "evil.test")
				for _, s := range secretsOf(tok) {
					assert.NotContains(t, err.Error(), s)
				}

				// gray login's save repairs it.
				next := newTokens(t)
				require.NoError(t, f.store.Save(next))
				sameTokens(t, next, f.mustLoad(t))
				assert.Equal(t, f.srv.account+"\n", string(readFile(t, filepath.Join(f.srv.dir, "server"))))
			})
		}
	}
}
