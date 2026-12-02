package store_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/internal/cli/store/storetest"
)

// openWith opens another Store on the fixture's server with a choice of
// store, as a gray command run under GRAY_TOKEN_STORE would.
func (f *fixture) openWith(choice store.Choice) *store.Store {
	return store.Open(store.Options{ConfigDir: f.srv.configDir, Dir: f.srv.dir, Account: f.srv.account, Keychain: f.kc,
		Notice: f.notices.add, Choice: choice})
}

func TestParseChoice(t *testing.T) {
	for in, want := range map[string]store.Choice{
		"": store.ChooseAuto, "file": store.ChooseFile, "keychain": store.ChooseKeychain,
		"File": store.ChooseFile, " keychain ": store.ChooseKeychain,
	} {
		got, err := store.ParseChoice(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}
	for _, in := range []string{"disk", "none", "auto", "\x1b[31m"} {
		_, err := store.ParseChoice(in)
		require.Error(t, err, in)
		assert.Contains(t, err.Error(), store.EnvTokenStore)
		assert.Contains(t, err.Error(), `"file" or "keychain"`)
		assert.NotContains(t, err.Error(), "\x1b")
	}
	assert.Equal(t, "GRAY_TOKEN_STORE", store.EnvTokenStore)
}

func TestChooseFileNeverAsksTheKeychain(t *testing.T) {
	kc := storetest.NewMemoryKeychain()
	f := newFixture(t, kc)
	s := f.openWith(store.ChooseFile)
	tok := newTokens(t)
	require.NoError(t, s.Save(tok))
	assert.Empty(t, kc.Calls(), "the keychain was asked")
	assert.FileExists(t, f.tokensPath())
	k, recorded := f.kind(t)
	assert.True(t, recorded)
	assert.Equal(t, store.KindFile, k)
	require.Len(t, f.notices.all(), 1)
	assert.Equal(t, "note: as GRAY_TOKEN_STORE=file asks, your sign-in is stored in "+f.tokensPath()+", readable only by you",
		f.notices.all()[0])
	got, ok, err := s.Load()
	require.NoError(t, err)
	require.True(t, ok)
	sameTokens(t, tok, got)

	// Later saves say nothing more, and Delete leaves the keychain alone.
	require.NoError(t, s.Save(newTokens(t)))
	assert.Len(t, f.notices.all(), 1)
	require.NoError(t, s.Delete())
	assert.Empty(t, kc.Calls())
	assert.NoFileExists(t, f.tokensPath())
	assert.Equal(t, "file", string(store.KindFile))
	assert.Equal(t, filepath.Join(f.srv.dir, "tokens.json"), s.TokensPath())
}

func TestChooseFileMovesASignInOutOfTheKeychain(t *testing.T) {
	kc := storetest.NewMemoryKeychain()
	f := newFixture(t, kc)
	require.NoError(t, f.store.Save(newTokens(t)))
	require.Len(t, kc.Entries(), 1)

	next := newTokens(t)
	s := f.openWith(store.ChooseFile)
	require.NoError(t, s.Save(next))
	assert.Empty(t, kc.Entries(), "the old keychain entry was left")
	k, _ := f.kind(t)
	assert.Equal(t, store.KindFile, k)
	require.Len(t, f.notices.all(), 1)
	assert.Contains(t, f.notices.all()[0], "now stored in "+f.tokensPath())
	sameTokens(t, next, f.mustLoad(t))
}

func TestChooseKeychainNeverFallsBackToAFile(t *testing.T) {
	kc := storetest.NewMemoryKeychain()
	kc.Fail("set", noService)
	f := newFixture(t, kc)
	err := f.openWith(store.ChooseKeychain).Save(newTokens(t))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "GRAY_TOKEN_STORE=keychain")
	assert.Contains(t, err.Error(), "nothing was stored")
	assert.NoFileExists(t, f.tokensPath())
	assert.NoFileExists(t, f.recordPath())
	assert.Empty(t, f.notices.all())
}

func TestChooseKeychainMovesASignInOutOfTheFile(t *testing.T) {
	kc := storetest.NewMemoryKeychain()
	kc.Fail("set", noService)
	f := newFixture(t, kc)
	require.NoError(t, f.store.Save(newTokens(t)))
	require.FileExists(t, f.tokensPath())
	kc.Fail("set", nil)

	next := newTokens(t)
	require.NoError(t, f.openWith(store.ChooseKeychain).Save(next))
	assert.NoFileExists(t, f.tokensPath(), "the file copy was left")
	k, _ := f.kind(t)
	assert.Equal(t, store.KindKeychain, k)
	assert.Len(t, kc.Entries(), 1)
	sameTokens(t, next, f.mustLoad(t))
}

// Whatever was chosen, Load follows the record: a sign-in stored before the
// choice changed is still read, and the next save moves it.
func TestLoadFollowsTheRecordWhateverTheChoice(t *testing.T) {
	kc := storetest.NewMemoryKeychain()
	f := newFixture(t, kc)
	tok := newTokens(t)
	require.NoError(t, f.store.Save(tok))
	got, ok, err := f.openWith(store.ChooseFile).Load()
	require.NoError(t, err)
	require.True(t, ok)
	sameTokens(t, tok, got)
}
