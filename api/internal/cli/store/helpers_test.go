package store_test

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/internal/cli/store"
)

// No token-like literal is written in these tests: every token is made at
// run time from a recognisable prefix and random hex, so that a test can
// look for it in output and the secret scanner has nothing to find.

func randomHex(t testing.TB, n int) string {
	t.Helper()
	b := make([]byte, n)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return hex.EncodeToString(b)
}

// expiry is every test token's expiry: a fixed instant, so that no test
// depends on the clock.
var expiry = time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC)

// newTokens returns tokens no other call returns.
func newTokens(t testing.TB) store.Tokens {
	t.Helper()
	return store.Tokens{
		Access:    "acc-" + randomHex(t, 24),
		Refresh:   "ref-" + randomHex(t, 16),
		ExpiresAt: expiry,
		Scope:     "gray:read gray:write",
		ClientID:  "gray-cli",
		TokenURL:  "https://id.test/oauth/token",
	}
}

// secretsOf are the strings of t that must never be shown.
func secretsOf(t store.Tokens) []string {
	out := []string{t.Access}
	if t.Refresh != "" {
		out = append(out, t.Refresh)
	}
	return out
}

// server is one server's place in a configuration directory, as the CLI
// computes it.
type server struct {
	url     *url.URL
	account string // prefs.ServerKey
	dir     string // prefs.ServerDir
}

func newServer(t testing.TB, configDir, raw string) server {
	t.Helper()
	u, err := prefs.ParseServer(raw)
	require.NoError(t, err)
	return server{url: u, account: prefs.ServerKey(u), dir: prefs.ServerDir(configDir, u)}
}

// notices collects what a Store tells the user.
type notices struct {
	mu    sync.Mutex
	lines []string
}

func (n *notices) add(msg string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.lines = append(n.lines, msg)
}

func (n *notices) all() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.lines...)
}

// fixture is a Store for one server in a fresh configuration directory.
type fixture struct {
	srv     server
	kc      store.Keychain
	notices *notices
	store   *store.Store
}

func newFixture(t testing.TB, kc store.Keychain) *fixture {
	t.Helper()
	return newFixtureAt(t, filepath.Join(t.TempDir(), "config"), "https://app.test", kc)
}

func newFixtureAt(t testing.TB, configDir, rawServer string, kc store.Keychain) *fixture {
	t.Helper()
	f := &fixture{srv: newServer(t, configDir, rawServer), kc: kc, notices: &notices{}}
	f.store = f.open()
	return f
}

// open opens another Store on the fixture's server, as another gray command
// would.
func (f *fixture) open() *store.Store {
	return store.Open(store.Options{Dir: f.srv.dir, Account: f.srv.account, Keychain: f.kc, Notice: f.notices.add})
}

func (f *fixture) tokensPath() string { return filepath.Join(f.srv.dir, "tokens.json") }
func (f *fixture) recordPath() string { return filepath.Join(f.srv.dir, "store") }
func (f *fixture) entryKey() string   { return store.KeychainService + "/" + f.srv.account }

// mustLoad loads tokens that must be there.
func (f *fixture) mustLoad(t testing.TB) store.Tokens {
	t.Helper()
	got, ok, err := f.store.Load()
	require.NoError(t, err)
	require.True(t, ok, "nothing is stored")
	return got
}

func readFile(t testing.TB, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return data
}

// writePrivate replaces the file at path with data, readable only by its
// owner, as a person editing it by hand might.
func writePrivate(t testing.TB, path string, data []byte) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	if err := os.Remove(path); err != nil {
		require.ErrorIs(t, err, fs.ErrNotExist)
	}
	require.NoError(t, os.WriteFile(path, data, 0o600))
}

// readTokensAt returns the access token of the record in the file at path.
func readTokensAt(t testing.TB, path string) string {
	t.Helper()
	var r struct {
		Access string `json:"access_token"`
	}
	require.NoError(t, json.Unmarshal(readFile(t, path), &r))
	return r.Access
}

// kind returns the recorded kind, failing the test when the record cannot be
// read.
func (f *fixture) kind(t testing.TB) (store.Kind, bool) {
	t.Helper()
	k, recorded, err := f.store.Kind()
	require.NoError(t, err)
	return k, recorded
}
