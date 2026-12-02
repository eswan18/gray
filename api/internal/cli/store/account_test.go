package store_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/internal/cli/store/storetest"
)

func TestTheLastAccountOutlivesTheSignIn(t *testing.T) {
	f := newFixture(t, storetest.NewMemoryKeychain())
	_, ok, err := f.store.LastAccount()
	require.NoError(t, err)
	assert.False(t, ok, "none recorded yet")

	require.NoError(t, f.store.Save(newTokens(t)))
	require.NoError(t, f.store.SaveAccount(store.Account{ID: "id-1", Name: "ethan"}))
	require.NoError(t, f.store.Delete())

	// Another gray command, after logout, still knows who signed in last.
	a, ok, err := f.open().LastAccount()
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, store.Account{ID: "id-1", Name: "ethan"}, a)
	fi, err := os.Stat(filepath.Join(f.srv.dir, "account"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm())

	// A record that cannot be read says nothing about who signed in.
	require.NoError(t, os.WriteFile(filepath.Join(f.srv.dir, "account"), []byte("not json"), 0o600))
	_, ok, err = f.store.LastAccount()
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestForgetAccount(t *testing.T) {
	st := newFixture(t, storetest.NewMemoryKeychain()).store
	require.NoError(t, st.ForgetAccount(), "none recorded is no error")
	require.NoError(t, st.SaveAccount(store.Account{ID: "u1", Name: "ethan"}))
	require.NoError(t, st.ForgetAccount())
	_, ok, err := st.LastAccount()
	require.NoError(t, err)
	assert.False(t, ok)
}
