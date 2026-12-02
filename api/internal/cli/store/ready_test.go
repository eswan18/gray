package store_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/internal/cli/store/storetest"
)

// TestReady: before a sign-in, a store says whether it could keep one,
// asking the keychain only whether it exists, never for a secret.
func TestReady(t *testing.T) {
	open := func(t *testing.T, choice store.Choice, kc store.Keychain) *store.Store {
		dir := t.TempDir()
		return store.Open(store.Options{ConfigDir: dir, Dir: filepath.Join(dir, "servers", "x"), Account: "https://x",
			Keychain: kc, Choice: choice})
	}
	missing := func() *storetest.MemoryKeychain {
		kc := storetest.NewMemoryKeychain()
		for _, op := range []string{"get", "set", "delete"} {
			kc.Fail(op, store.ErrKeychainUnavailable)
		}
		return kc
	}

	t.Run("a keychain", func(t *testing.T) {
		kc := storetest.NewMemoryKeychain()
		for _, c := range []store.Choice{store.ChooseAuto, store.ChooseKeychain, store.ChooseFile} {
			assert.NoError(t, open(t, c, kc).Ready())
		}
		for _, call := range kc.Calls() {
			assert.Equal(t, "probe", call, "nothing but a probe")
		}
	})
	t.Run("no keychain, and the keychain chosen", func(t *testing.T) {
		err := open(t, store.ChooseKeychain, missing()).Ready()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "GRAY_TOKEN_STORE=keychain, but no keychain is available here")
		assert.Contains(t, err.Error(), "set GRAY_TOKEN_STORE=file")
		assert.ErrorIs(t, err, store.ErrKeychainUnavailable)
	})
	t.Run("no keychain, chosen automatically: the file", func(t *testing.T) {
		assert.NoError(t, open(t, store.ChooseAuto, missing()).Ready())
		assert.NoError(t, open(t, store.ChooseAuto, store.NoKeychain{}).Ready())
	})
	t.Run("a keychain that refuses is found out only when storing", func(t *testing.T) {
		kc := storetest.NewMemoryKeychain()
		kc.Fail("set", errors.New("User interaction is not allowed."))
		assert.NoError(t, open(t, store.ChooseKeychain, kc).Ready())
	})
	t.Run("a directory that is not the configuration directory's", func(t *testing.T) {
		st := store.Open(store.Options{ConfigDir: t.TempDir(), Dir: t.TempDir(), Account: "https://x",
			Keychain: storetest.NewMemoryKeychain()})
		assert.Error(t, st.Ready())
	})
}
