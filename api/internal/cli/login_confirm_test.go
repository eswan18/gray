package cli

import (
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/signin"
	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/wire"
)

// TestLoginStoresNothingUnlessTheServerConfirmsTheAccount: GET /me is how
// gray learns whose sign-in it has, and it names that account on its last
// line. A sign-in whose account the server did not confirm, for any
// reason, is not kept: a stranger who substituted their account could
// otherwise make /me fail (keeping their own account's requests busy) and
// so silence the only sign of it.
func TestLoginStoresNothingUnlessTheServerConfirmsTheAccount(t *testing.T) {
	reply := func(status int, code, message string) func(w http.ResponseWriter) {
		return func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":{"code":"`+code+`","message":"`+message+`"}}`)
		}
	}
	for _, tt := range []struct {
		name   string
		answer func(w http.ResponseWriter)
	}{
		{"500", reply(http.StatusInternalServerError, "UNKNOWN_ERROR", "Something went wrong")},
		{"a dropped connection", func(w http.ResponseWriter) {
			if conn, _, err := http.NewResponseController(w).Hijack(); err == nil {
				_ = conn.Close()
			}
		}},
		{"BUSY twice", reply(http.StatusTooManyRequests, "BUSY", "Too many requests at once; try again in a moment")},
		{"503: sign-ins cannot be verified", reply(http.StatusServiceUnavailable, "UNKNOWN_ERROR", "Unknown error")},
		{"TIMEOUT twice", reply(http.StatusServiceUnavailable, "TIMEOUT", "The request took too long; try again in a moment")},
		{"an answer cut short", func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"`)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newSignInEnv(t)
			st := s.meFront(t, func(w http.ResponseWriter, _ *http.Request) bool {
				tt.answer(w)
				return true
			})
			r := s.run("login")
			assert.Equal(t, ExitFailure, r.code)
			assert.Contains(t, r.stderr, "could not confirm which account signed in; nothing was stored; run gray login again")
			assert.Empty(t, r.stdout, "no account is named, and nothing claims success")
			_, ok, err := st.Load()
			require.NoError(t, err)
			assert.False(t, ok, "nothing is stored")
			assert.Zero(t, s.keychainSets(), "the keychain was never written")
			assert.NoFileExists(t, st.TokensPath())
			_, recorded, err := st.LastAccount()
			require.NoError(t, err)
			assert.False(t, recorded, "no account is recorded")
		})
	}
}

// TestNothingCanArriveAfterTheDecision: the listener is closed, and the
// last word on whether the sign-in address was asked for twice taken,
// before anything is stored. A request for the address after that finds
// nothing listening; the sign-in is stored once and never removed again.
func TestNothingCanArriveAfterTheDecision(t *testing.T) {
	s := newSignInEnv(t)
	st := s.meFront(t, func(http.ResponseWriter, *http.Request) bool { return false })
	s.replyMe(fakeapi.Me())
	var late error
	asked := false
	s.env.Locker = watchingLocker{inner: signin.FileLocker(), before: func() error {
		if !asked {
			asked = true
			resp, err := noFollow().Get(s.browser.opened[0])
			if err == nil {
				_ = resp.Body.Close()
			}
			late = err
		}
		return nil
	}}
	r := s.run("login")
	require.Equal(t, ExitOK, r.code, r.stderr)
	require.True(t, asked)
	assert.Error(t, late, "the listener still answered as the sign-in was stored")
	_, ok, err := st.Load()
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, 1, s.keychainSets())
	for _, c := range s.env.Keychain.(interface{ Calls() []string }).Calls() {
		assert.False(t, strings.HasPrefix(c, "delete "), "the stored sign-in was removed again: %s", c)
	}
}

// TestLoginRefusesAStoreItCannotUse: a sign-in that could not be kept is
// refused before the browser opens, so no code is spent on it.
func TestLoginRefusesAStoreItCannotUse(t *testing.T) {
	s := newSignInEnv(t)
	s.vars[store.EnvTokenStore] = "keychain"
	kc := s.env.Keychain.(interface{ Fail(string, error) })
	for _, op := range []string{"get", "set", "delete"} {
		kc.Fail(op, store.ErrKeychainUnavailable)
	}
	s.env.OpenBrowser = func(string) error { t.Error("no browser may be opened"); return nil }
	r := s.run("login")
	assert.Equal(t, ExitFailure, r.code)
	assert.Contains(t, r.stderr, "GRAY_TOKEN_STORE=keychain, but no keychain is available here")
	assert.Contains(t, r.stderr, "GRAY_TOKEN_STORE=file")
	assert.Zero(t, s.idp.AuthorizeCalls())
	assert.Zero(t, s.idp.TokenCalls())
	assert.Empty(t, s.fake.Requests(), "the server was not asked anything")

	// Without the setting, no keychain means the file.
	delete(s.vars, store.EnvTokenStore)
	s.env.OpenBrowser = s.browser.open
	s.login(t)
	_, ok := s.stored(t)
	assert.True(t, ok)
	assert.FileExists(t, s.tokenStore(t).TokensPath())
}

// TestLogoutIgnoresABadTokenStoreSetting: logout removes every copy
// whatever GRAY_TOKEN_STORE says, so a value it cannot read does not stop
// it; it says so.
func TestLogoutIgnoresABadTokenStoreSetting(t *testing.T) {
	s := newSignInEnv(t)
	s.login(t)
	s.vars[store.EnvTokenStore] = "sometimes"
	r := s.run("logout")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Equal(t, "Signed out of SERVER on this machine.\n", s.placeholders(r.stdout))
	assert.Contains(t, r.stderr, `GRAY_TOKEN_STORE`)
	assert.Contains(t, r.stderr, `"sometimes"`)
	_, ok := s.stored(t)
	assert.False(t, ok)
	assert.Empty(t, s.env.Keychain.(interface{ Entries() map[string]string }).Entries())
}

// TestLogoutForget: logout keeps the account last signed in here, which
// is what tells the next gray login that another account signed in;
// --forget removes it too.
func TestLogoutForget(t *testing.T) {
	s := newSignInEnv(t)
	s.login(t)
	r := s.run("logout")
	require.Equal(t, ExitOK, r.code, r.stderr)
	_, recorded, err := s.tokenStore(t).LastAccount()
	require.NoError(t, err)
	assert.True(t, recorded, "plain logout keeps the account")

	s.login(t)
	r = s.run("logout", "--forget")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Equal(t, "Signed out of SERVER on this machine, and forgot the account last signed in here.\n", s.placeholders(r.stdout))
	_, recorded, err = s.tokenStore(t).LastAccount()
	require.NoError(t, err)
	assert.False(t, recorded)
	_, ok := s.stored(t)
	assert.False(t, ok)

	// Not signed in: it still forgets.
	require.NoError(t, s.tokenStore(t).SaveAccount(store.Account{ID: "x", Name: "x"}))
	r = s.run("logout", "--forget")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Equal(t, "Not signed in to SERVER; forgot the account last signed in here.\n", s.placeholders(r.stdout))
	_, recorded, err = s.tokenStore(t).LastAccount()
	require.NoError(t, err)
	assert.False(t, recorded)
}

func TestWhoNameNeedsAVisibleCharacter(t *testing.T) {
	display, zw := "Ethan", "\u200b"
	for _, tt := range []struct {
		u    wire.User
		want string
	}{
		{wire.User{Username: "\u200b", DisplayName: &display}, "Ethan"},
		{wire.User{Username: "\u200b\u2060\ufeff", DisplayName: &zw}, "(no username)"},
		{wire.User{Username: "\u202e"}, "(no username)"},
		{wire.User{Username: "\x1b\x07"}, "(no username)"},
		{wire.User{Username: "\u0301\u0302"}, "(no username)"},
		{wire.User{Username: "\u3164"}, "(no username)"},
		{wire.User{Username: "e\u200bthan"}, "e\ufffdthan"},
	} {
		assert.Equal(t, tt.want, whoName(tt.u), "%q", tt.u.Username)
	}
}

// keep imports used where a row is removed.
var _ = errors.New
var _ = os.Stat
