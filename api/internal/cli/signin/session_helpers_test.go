package signin_test

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/internal/cli/signin"
	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/internal/cli/store/storetest"
)

// Token values are never compared with testify's Equal: on a failure its
// diff would print them. sameToken compares and says only which differs.
func sameToken(t testing.TB, want, got, what string) {
	t.Helper()
	assert.True(t, want == got, "the %s differs", what)
}

func differentToken(t testing.TB, a, b, what string) {
	t.Helper()
	assert.True(t, a != b, "the %s did not change", what)
}

// configOf is the configuration directory of a server's directory,
// <config>/servers/<hash> (prefs.ServerDir).
func configOf(serverDir string) string { return filepath.Dir(filepath.Dir(serverDir)) }

// sameTokens compares two sign-ins member by member.
func sameTokens(t testing.TB, want, got store.Tokens) {
	t.Helper()
	sameToken(t, want.Access.Reveal(), got.Access.Reveal(), "access token")
	sameToken(t, want.Refresh.Reveal(), got.Refresh.Reveal(), "refresh token")
	assert.True(t, want.ExpiresAt.Equal(got.ExpiresAt), "expiry: want %s, got %s", want.ExpiresAt, got.ExpiresAt)
	assert.Equal(t, want.Scope, got.Scope)
	assert.Equal(t, want.ClientID, got.ClientID)
	assert.Equal(t, want.TokenURL, got.TokenURL)
}

// notices collects a Session's notices.
type notices struct {
	mu    sync.Mutex
	lines []string
}

func (n *notices) add(s string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.lines = append(n.lines, s)
}

func (n *notices) all() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.lines...)
}

// sessionFixture is one server's stored sign-in and the Sessions over it,
// against a stub identity.
type sessionFixture struct {
	idp     *idptest.IDP
	id      signin.Identity
	server  *url.URL
	dir     string
	kc      *storetest.MemoryKeychain
	notices *notices

	mu          sync.Mutex
	now         time.Time
	configCalls int
	configErr   error
	identity    signin.Identity // what /config says now
}

// newSessionFixture signs in against idp, or against a proxy in front of
// it when publicURL is given.
func newSessionFixture(t *testing.T, idp *idptest.IDP, publicURL string) *sessionFixture {
	t.Helper()
	if publicURL == "" {
		publicURL = idp.URL()
	}
	server := mustServer(t, testServer)
	f := &sessionFixture{
		idp:     idp,
		id:      identityAt(t, publicURL),
		server:  server,
		dir:     prefs.ServerDir(filepath.Join(t.TempDir(), "config"), server),
		kc:      storetest.NewMemoryKeychain(),
		notices: &notices{},
		now:     testNow,
	}
	f.identity = f.id
	return f
}

func (f *sessionFixture) store() *store.Store {
	return store.Open(store.Options{ConfigDir: configOf(f.dir), Dir: f.dir, Account: prefs.ServerKey(f.server), Keychain: f.kc})
}

func (f *sessionFixture) clock() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *sessionFixture) advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(d)
}

// config is SessionOptions.Identity: what this run's GET /api/v1/config,
// checked, gives.
func (f *sessionFixture) config(context.Context) (signin.Identity, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.configCalls++
	return f.identity, f.configErr
}

func (f *sessionFixture) configCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.configCalls
}

// seed stores a sign-in made at the stub identity whose access token
// expires in left.
func (f *sessionFixture) seed(t *testing.T, left time.Duration) store.Tokens {
	t.Helper()
	g := f.idp.Grant(idptest.GrantOptions{ClientID: cliClient, Resource: f.idp.Resource, Scope: "gray:read gray:write"})
	tok := store.Tokens{
		Access: store.NewSecret(g.Access), Refresh: store.NewSecret(g.Refresh), ExpiresAt: f.clock().Add(left), Scope: "gray:read gray:write",
		ClientID: f.id.ClientID, TokenURL: f.id.TokenEndpoint(),
	}
	require.NoError(t, f.store().Save(tok))
	return tok
}

// stored is what the store holds now.
func (f *sessionFixture) stored(t *testing.T) (store.Tokens, bool) {
	t.Helper()
	tok, ok, err := f.store().Load()
	require.NoError(t, err)
	return tok, ok
}

func (f *sessionFixture) options(mod ...func(*signin.SessionOptions)) signin.SessionOptions {
	o := signin.SessionOptions{
		Store:    f.store(),
		Identity: f.config,
		Locker:   signin.FileLocker(),
		LockPath: filepath.Join(f.dir, "lock"),
		HTTP:     fakeapi.LoopbackOnly(),
		Now:      f.clock,
		Notice:   f.notices.add,
	}
	for _, m := range mod {
		m(&o)
	}
	return o
}

func (f *sessionFixture) session(mod ...func(*signin.SessionOptions)) *signin.Session {
	return signin.NewSession(f.options(mod...))
}

// filesHold reports the files under the server's directory that hold s.
func (f *sessionFixture) filesHold(t *testing.T, s string) []string {
	t.Helper()
	var found []string
	_ = filepath.WalkDir(f.dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		data, rerr := os.ReadFile(p)
		if rerr == nil && strings.Contains(string(data), s) {
			found = append(found, p)
		}
		return nil
	})
	return found
}

// keychainHolds reports whether any keychain entry holds s.
func (f *sessionFixture) keychainHolds(s string) bool {
	for _, v := range f.kc.Entries() {
		if strings.Contains(v, s) {
			return true
		}
	}
	return false
}
