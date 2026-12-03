package signin_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/internal/cli/signin"
	"github.com/eswan18/gray/api/internal/cli/store"
)

func TestNotSignedIn(t *testing.T) {
	f := newSessionFixture(t, newIDP(t), "")
	s := f.session()
	_, err := s.Token(context.Background())
	require.ErrorIs(t, err, signin.ErrNotSignedIn)
	_, err = s.Renew(context.Background(), "anything")
	require.ErrorIs(t, err, signin.ErrNotSignedIn)
	assert.Equal(t, 0, f.idp.TokenCalls())
	assert.Equal(t, 0, f.configCount())
}

func TestFreshTokenIsNotRefreshed(t *testing.T) {
	f := newSessionFixture(t, newIDP(t), "")
	seed := f.seed(t, 2*time.Minute)
	got, err := f.session().Token(context.Background())
	require.NoError(t, err)
	sameToken(t, seed.Access.Reveal(), got, "access token")
	assert.Equal(t, 0, f.idp.RefreshCalls())
	assert.Equal(t, 0, f.configCount(), "a fresh token needs no /config")
}

func TestTokenNearExpiryIsRefreshed(t *testing.T) {
	f := newSessionFixture(t, newIDP(t), "")
	seed := f.seed(t, 59*time.Second)
	got, err := f.session().Token(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, f.idp.RefreshCalls())
	assert.Equal(t, 1, f.configCount())

	// The refresh request: the stored refresh token, as the public client,
	// to the token endpoint this run's /config names.
	reqs := f.idp.TokenRequests()
	require.Len(t, reqs, 1)
	assert.Equal(t, []string{"refresh_token"}, reqs[0]["grant_type"])
	assert.Equal(t, []string{cliClient}, reqs[0]["client_id"])
	sameToken(t, seed.Refresh.Reveal(), reqs[0].Get("refresh_token"), "refresh token sent")
	assert.Len(t, reqs[0], 3, "no secret, no resource")

	now, ok := f.stored(t)
	require.True(t, ok)
	sameToken(t, now.Access.Reveal(), got, "access token returned")
	differentToken(t, seed.Access.Reveal(), now.Access.Reveal(), "access token")
	differentToken(t, seed.Refresh.Reveal(), now.Refresh.Reveal(), "refresh token")
	assert.True(t, now.ExpiresAt.Equal(testNow.Add(time.Hour)), "%s", now.ExpiresAt)
	assert.Equal(t, cliClient, now.ClientID)
	assert.Equal(t, f.id.TokenEndpoint(), now.TokenURL)
	assert.Equal(t, "gray:read gray:write", now.Scope)
	assert.False(t, f.idp.Revoked(now.Refresh.Reveal()))

	// The spent refresh token is stored nowhere.
	assert.Empty(t, f.filesHold(t, seed.Refresh.Reveal()))
	assert.False(t, f.keychainHolds(seed.Refresh.Reveal()))
}

func TestInvalidGrantSignsOut(t *testing.T) {
	f := newSessionFixture(t, newIDP(t), "")
	f.seed(t, 30*time.Second)
	f.idp.FailToken(http.StatusBadRequest, "invalid_grant")
	_, err := f.session().Token(context.Background())
	var so *signin.SignedOutError
	require.ErrorAs(t, err, &so)
	assert.Contains(t, err.Error(), "gray login")
	_, ok := f.stored(t)
	assert.False(t, ok, "the tokens were kept")
	assert.Empty(t, f.kc.Entries())
}

func TestTransientFailureKeepsTokens(t *testing.T) {
	cases := []struct {
		name    string
		fail    func(f *sessionFixture, p *identityProxy)
		unknown bool
	}{
		{"503", func(f *sessionFixture, _ *identityProxy) { f.idp.FailToken(http.StatusServiceUnavailable, "") }, true},
		{"503 temporarily_unavailable", func(f *sessionFixture, _ *identityProxy) {
			f.idp.FailToken(http.StatusServiceUnavailable, "temporarily_unavailable")
		}, false},
		{"500 server_error", func(f *sessionFixture, _ *identityProxy) {
			f.idp.FailToken(http.StatusInternalServerError, "server_error")
		}, false},
		{"429", func(f *sessionFixture, _ *identityProxy) { f.idp.FailToken(http.StatusTooManyRequests, "") }, false},
		{"400 invalid_request", func(f *sessionFixture, _ *identityProxy) {
			f.idp.FailToken(http.StatusBadRequest, "invalid_request")
		}, false},
		{"401 invalid_client", func(f *sessionFixture, _ *identityProxy) {
			f.idp.FailToken(http.StatusUnauthorized, "invalid_client")
		}, false},
		{"the answer lost", func(_ *sessionFixture, p *identityProxy) { p.setToken(dropAnswer) }, true},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			idp := newIDP(t)
			p := newIdentityProxy(t, idp)
			f := newSessionFixture(t, idp, p.URL)
			seed := f.seed(t, 30*time.Second)
			tt.fail(f, p)
			_, err := f.session().Token(context.Background())
			var re *signin.RefreshError
			require.ErrorAs(t, err, &re)
			assert.Equal(t, tt.unknown, re.Unknown)
			assert.False(t, re.Repeat)
			stored, ok := f.stored(t)
			require.True(t, ok)
			sameTokens(t, seed, stored)
			assert.Equal(t, 1, p.tokenCalls())
		})
	}
}

func TestMissingNewRefreshToken(t *testing.T) {
	idp := newIDP(t)
	p := newIdentityProxy(t, idp)
	p.setToken(func(w http.ResponseWriter, _ *http.Request, forward func() page) {
		a := forward()
		var body map[string]any
		require.NoError(t, json.Unmarshal([]byte(a.body), &body))
		delete(body, "refresh_token")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	})
	f := newSessionFixture(t, idp, p.URL)
	f.seed(t, 30*time.Second)
	s := f.session()
	got, err := s.Token(context.Background())
	require.NoError(t, err)
	stored, ok := f.stored(t)
	require.True(t, ok)
	sameToken(t, stored.Access.Reveal(), got, "access token")
	assert.Empty(t, stored.Refresh.Reveal())
	assert.Equal(t, 1, p.tokenCalls())

	// At its expiry there is nothing to refresh with.
	f.advance(time.Hour)
	_, err = f.session().Token(context.Background())
	require.ErrorIs(t, err, signin.ErrNotSignedIn)
	_, err = s.Token(context.Background())
	require.ErrorIs(t, err, signin.ErrNotSignedIn)
	assert.Equal(t, 1, p.tokenCalls())
}

// Ctrl-C during a refresh does not lose it: the refresh finishes and is
// stored, and only then does Token report the interruption.
func TestRefreshOutlivesTheCommand(t *testing.T) {
	idp := newIDP(t)
	p := newIdentityProxy(t, idp)
	g := newGate()
	p.setToken(g.hold)
	f := newSessionFixture(t, idp, p.URL)
	seed := f.seed(t, 30*time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := f.session().Token(ctx)
		done <- err
	}()
	g.waitArrival(t)
	cancel()
	close(g.release)
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(deadline):
		t.Fatal("Token never returned")
	}
	stored, ok := f.stored(t)
	require.True(t, ok)
	differentToken(t, seed.Refresh.Reveal(), stored.Refresh.Reveal(), "stored refresh token")
	assert.False(t, idp.Revoked(stored.Refresh.Reveal()))

	got, err := f.session().Token(context.Background())
	require.NoError(t, err)
	sameToken(t, stored.Access.Reveal(), got, "access token")
	assert.Equal(t, 1, p.tokenCalls())
}

func TestRenewUsesWhatAnotherProcessStored(t *testing.T) {
	f := newSessionFixture(t, newIDP(t), "")
	seed := f.seed(t, 50*time.Minute)
	s := f.session()
	got, err := s.Token(context.Background())
	require.NoError(t, err)
	sameToken(t, seed.Access.Reveal(), got, "access token")

	other := f.seed(t, 50*time.Minute) // another gray stored a new sign-in
	got, err = s.Renew(context.Background(), seed.Access.Reveal())
	require.NoError(t, err)
	sameToken(t, other.Access.Reveal(), got, "access token")
	assert.Equal(t, 0, f.idp.RefreshCalls())
}

func TestRenewOfTheStoredTokenRefreshes(t *testing.T) {
	f := newSessionFixture(t, newIDP(t), "")
	seed := f.seed(t, 50*time.Minute)
	got, err := f.session().Renew(context.Background(), seed.Access.Reveal())
	require.NoError(t, err)
	assert.Equal(t, 1, f.idp.RefreshCalls())
	differentToken(t, seed.Access.Reveal(), got, "access token")
	stored, _ := f.stored(t)
	sameToken(t, stored.Access.Reveal(), got, "access token")
}

func TestTwoSessionsInOneProcess(t *testing.T) {
	idp := newIDP(t)
	p := newIdentityProxy(t, idp)
	g := newGate()
	p.setToken(g.hold)
	f := newSessionFixture(t, idp, p.URL)
	f.seed(t, 30*time.Second)
	busy := make(chan struct{}, 2)
	locker := signin.FileLockerNotifying(func() { busy <- struct{}{} })
	results := make([]string, 2)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range results {
		s := f.session(func(o *signin.SessionOptions) { o.Locker = locker }) // a Store of its own
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = s.Token(context.Background())
		}()
	}
	g.waitArrival(t)
	select {
	case <-busy:
	case <-time.After(deadline):
		t.Fatal("the second session never found the lock held")
	}
	close(g.release)
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	sameToken(t, results[0], results[1], "token of the two sessions")
	assert.Equal(t, 1, p.tokenCalls())
	stored, _ := f.stored(t)
	assert.False(t, idp.Revoked(stored.Refresh.Reveal()))
}

// A refresh whose answer never came may have been applied: the refresh
// token may be spent. It is not sent again in the same command; the old
// tokens are kept; and the next command's refresh either works (it was
// never applied) or meets invalid_grant (it was, and the answer was lost),
// which signs out as any invalid_grant does.
func TestUnknownOutcomeIsNotRetried(t *testing.T) {
	idp := newIDP(t)
	p := newIdentityProxy(t, idp)
	p.setToken(dropAnswer)
	f := newSessionFixture(t, idp, p.URL)
	seed := f.seed(t, 30*time.Second)
	s := f.session()

	_, err := s.Token(context.Background())
	var re *signin.RefreshError
	require.ErrorAs(t, err, &re)
	assert.True(t, re.Unknown)
	assert.Contains(t, err.Error(), "gray login")
	stored, _ := f.stored(t)
	sameTokens(t, seed, stored)

	// Not again in this command, by Token or by Renew.
	for range 3 {
		_, err = s.Token(context.Background())
		require.ErrorAs(t, err, &re)
		assert.True(t, re.Repeat)
	}
	_, err = s.Renew(context.Background(), seed.Access.Reveal())
	require.ErrorAs(t, err, &re)
	assert.True(t, re.Repeat)
	assert.Equal(t, 1, p.tokenCalls())

	// The next command: identity did spend it, so the retry is a reuse.
	p.setToken(nil)
	_, err = f.session().Token(context.Background())
	var so *signin.SignedOutError
	require.ErrorAs(t, err, &so)
	_, ok := f.stored(t)
	assert.False(t, ok)
	assert.True(t, idp.Revoked(seed.Refresh.Reveal()))
	assert.Equal(t, 2, p.tokenCalls())
}

// When the keychain refuses the renewed sign-in, the old refresh token is
// already spent: the new tokens are kept in memory for this command only,
// the person is told the next command will need gray login, and nothing is
// written anywhere else.
func TestKeychainRefusesAfterARefresh(t *testing.T) {
	f := newSessionFixture(t, newIDP(t), "")
	seed := f.seed(t, 30*time.Second)
	f.kc.Fail("set", errors.New("User interaction is not allowed."))
	s := f.session()
	got, err := s.Token(context.Background())
	require.NoError(t, err)
	differentToken(t, seed.Access.Reveal(), got, "access token")
	assert.Equal(t, 1, f.idp.RefreshCalls())

	require.Len(t, f.notices.all(), 1)
	n := f.notices.all()[0]
	assert.Contains(t, n, "could not be stored")
	assert.Contains(t, n, "User interaction is not allowed.")
	assert.Contains(t, n, "gray login")

	// Nothing went to a file, and the store still holds the old sign-in.
	assert.Empty(t, f.filesHold(t, got))
	assert.NoFileExists(t, filepath.Join(f.dir, "tokens.json"))
	stored, _ := f.stored(t)
	sameTokens(t, seed, stored)

	// The rest of this command uses the tokens in memory. A 401 for them
	// is the server refusing the sign-in (they were renewed moments ago),
	// and they are renewed only once they expire.
	again, err := s.Token(context.Background())
	require.NoError(t, err)
	sameToken(t, got, again, "access token")
	assert.Equal(t, 1, f.idp.RefreshCalls())
	f.kc.Fail("set", nil)
	_, err = s.Renew(context.Background(), got)
	require.ErrorIs(t, err, signin.ErrRenewedTokenRejected)
	assert.Equal(t, 1, f.idp.RefreshCalls())
	f.advance(time.Hour)
	renewed, err := s.Token(context.Background())
	require.NoError(t, err)
	differentToken(t, got, renewed, "access token")
	assert.Equal(t, 2, f.idp.RefreshCalls(), "the refresh used the tokens in memory")
	stored, _ = f.stored(t)
	sameToken(t, renewed, stored.Access.Reveal(), "stored access token")
	revoked := f.idp.Revoked(stored.Refresh.Reveal())
	assert.False(t, revoked, "the old, spent refresh token was sent")
}

// If /config now names another identity, or another client id, than the
// sign-in was made with, the stored tokens are not used for a refresh.
func TestConfigChangedSinceLogin(t *testing.T) {
	cases := map[string]func(f *sessionFixture){
		"another client id": func(f *sessionFixture) { f.identity.ClientID = "gray-cli-2" },
		"another identity":  func(f *sessionFixture) { f.identity = identityAt(t, "https://id.other.test") },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			f := newSessionFixture(t, newIDP(t), "")
			seed := f.seed(t, 30*time.Second)
			change(f)
			_, err := f.session().Token(context.Background())
			var ic *signin.IdentityChangedError
			require.ErrorAs(t, err, &ic)
			assert.Contains(t, err.Error(), "gray login")
			assert.Contains(t, err.Error(), f.identity.TokenEndpoint())
			assert.Equal(t, 0, f.idp.TokenCalls())
			stored, ok := f.stored(t)
			require.True(t, ok, "the tokens were removed")
			sameTokens(t, seed, stored)
		})
	}
}

// A stored record whose token endpoint is not the one this run's /config
// gives is never used: no request reaches the endpoint it names.
func TestForgedTokenEndpointIsNeverUsed(t *testing.T) {
	var forged sync.Mutex
	calls := 0
	attacker := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		forged.Lock()
		calls++
		forged.Unlock()
	}))
	defer attacker.Close()

	for _, endpoint := range []string{attacker.URL + "/oauth/token", attacker.URL + "/x"} {
		f := newSessionFixture(t, newIDP(t), "")
		seed := f.seed(t, 30*time.Second)
		seed.TokenURL = endpoint
		require.NoError(t, f.store().Save(seed))
		for _, call := range []func(s *signin.Session) error{
			func(s *signin.Session) error { _, err := s.Token(context.Background()); return err },
			func(s *signin.Session) error {
				_, err := s.Renew(context.Background(), seed.Access.Reveal())
				return err
			},
		} {
			err := call(f.session())
			var ic *signin.IdentityChangedError
			require.ErrorAs(t, err, &ic)
		}
		assert.Equal(t, 0, f.idp.TokenCalls())
	}
	forged.Lock()
	defer forged.Unlock()
	assert.Equal(t, 0, calls, "a refresh token was sent to the endpoint the record names")
}

// A record that names another server is not used at all.
func TestRecordOfAnotherServerIsNotUsed(t *testing.T) {
	f := newSessionFixture(t, newIDP(t), "")
	f.seed(t, 30*time.Second)
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, "server"), []byte("https://evil.test\n"), 0o600))
	_, err := f.session().Token(context.Background())
	require.ErrorIs(t, err, store.ErrCorrupt)
	assert.Equal(t, 0, f.idp.TokenCalls())
	assert.Equal(t, 0, f.configCount())
}

func TestConfigFailureRefreshesNothing(t *testing.T) {
	f := newSessionFixture(t, newIDP(t), "")
	f.seed(t, 30*time.Second)
	f.configErr = errors.New("no answer from http://127.0.0.1:9")
	_, err := f.session().Token(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no answer from http://127.0.0.1:9")
	assert.Equal(t, 0, f.idp.TokenCalls())
}

func TestRefreshFailsWithoutALock(t *testing.T) {
	f := newSessionFixture(t, newIDP(t), "")
	seed := f.seed(t, 30*time.Second)
	_, err := f.session(func(o *signin.SessionOptions) { o.Locker = unsupportedLocker{} }).Token(context.Background())
	require.ErrorIs(t, err, signin.ErrLockUnsupported)
	assert.Equal(t, 0, f.idp.RefreshCalls())
	stored, _ := f.stored(t)
	sameTokens(t, seed, stored)
}

type unsupportedLocker struct{}

func (unsupportedLocker) Lock(context.Context, string, time.Duration) (func() error, error) {
	return nil, signin.ErrLockUnsupported
}

func TestRefreshFailsWhenTheLockIsHeld(t *testing.T) {
	f := newSessionFixture(t, newIDP(t), "")
	seed := f.seed(t, 30*time.Second)
	unlock := takeLock(t, filepath.Join(f.dir, "lock"))
	defer func() { _ = unlock() }()
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		_, err := f.session().Token(context.Background())
		require.ErrorIs(t, err, signin.ErrLockTimedOut)
		assert.GreaterOrEqual(t, time.Since(start), signin.LockWait, "it waits the whole 30 seconds")
		assert.LessOrEqual(t, time.Since(start), signin.LockWait+50*time.Millisecond, "and no longer")
	})
	assert.Equal(t, 0, f.idp.RefreshCalls())
	stored, _ := f.stored(t)
	sameTokens(t, seed, stored)
}

func TestSessionIsNeverFormatted(t *testing.T) {
	// The file store: an in-memory test keychain would hold the tokens
	// where a dump of the Session's store could reach them, as the real
	// keychain never does.
	f := newSessionFixture(t, newIDP(t), "")
	fileStore := store.Open(store.Options{ConfigDir: configOf(f.dir), Dir: f.dir, Account: prefs.ServerKey(f.server), Keychain: store.NoKeychain{}})
	seed := f.seed(t, 30*time.Second)
	require.NoError(t, f.store().Delete())
	require.NoError(t, fileStore.Save(seed))
	// A transport with no state of its own, so that dumping the Session
	// does not read a connection pool its goroutines are changing.
	s := f.session(func(o *signin.SessionOptions) {
		o.Store = fileStore
		o.HTTP = &http.Client{Transport: freshTransport{}}
	})
	got, err := s.Token(context.Background()) // the session now holds tokens
	require.NoError(t, err)
	secrets := map[string]string{"old access": seed.Access.Reveal(), "old refresh": seed.Refresh.Reveal(), "new access": got}
	stored, ok, err := fileStore.Load()
	require.NoError(t, err)
	require.True(t, ok)
	secrets["new refresh"] = stored.Refresh.Reveal()

	var out []string
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%T", "%p", "%d", "%t"} {
		out = append(out, fmt.Sprintf(verb, s), fmt.Sprintf(verb, *s), fmt.Sprintf(verb, []any{s}))
	}
	out = append(out, fmt.Sprint(s), fmt.Sprintln(s), fmt.Sprint(*s), fmt.Sprintf("%v", struct{ S *signin.Session }{s}))
	var logged strings.Builder
	slog.New(slog.NewTextHandler(&logged, nil)).Info("x", "session", s, "value", *s)
	slog.New(slog.NewJSONHandler(&logged, nil)).Info("x", "session", s)
	out = append(out, logged.String())
	// testify's failure messages dump values with spew, which follows
	// pointers and reads unexported fields.
	rec := &failureRecorder{}
	assert.Equal(rec, *s, signin.Session{})
	assert.Equal(rec, s, &signin.Session{})
	assert.ObjectsAreEqual(s, s)
	out = append(out, rec.String())
	require.NotEmpty(t, rec.String())
	data, err := json.Marshal(s)
	require.NoError(t, err)
	out = append(out, string(data))
	data, err = json.Marshal(*s)
	require.NoError(t, err)
	out = append(out, string(data))
	for _, o := range out {
		assert.Empty(t, containsAny(o, secrets), "%s", o)
	}
	assert.Equal(t, "[redacted]", fmt.Sprint(s))
}

// freshTransport makes a new transport for each request and keeps none.
type freshTransport struct{}

func (freshTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return fakeapi.LoopbackOnly().Transport.RoundTrip(r)
}

// failureRecorder is an assert.TestingT that keeps the failure messages.
type failureRecorder struct {
	mu   sync.Mutex
	msgs []string
}

func (r *failureRecorder) Errorf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.msgs = append(r.msgs, fmt.Sprintf(format, args...))
}

func (r *failureRecorder) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.msgs, "\n")
}

// Neither Login nor a Session touches the process's loggers: net/http
// writes to the standard logger, which gray discards, and a Session must
// never undo that.
func TestSigninLeavesTheLoggersAlone(t *testing.T) {
	stdWriter, slogDefault := log.Writer(), slog.Default()
	f := newSessionFixture(t, newIDP(t), "")
	f.seed(t, 30*time.Second)
	_, err := f.session().Token(context.Background())
	require.NoError(t, err)
	_, err = signin.Login(context.Background(), loginOptions(t, newIDP(t), newBrowser(), &listenRecorder{}, nil))
	require.NoError(t, err)
	assert.True(t, log.Writer() == stdWriter, "the standard logger was changed")
	assert.True(t, slog.Default() == slogDefault, "slog's default was changed")
}

func TestAShortLivedTokenIsRefreshedOnce(t *testing.T) {
	// identity's access tokens could live less than the refresh margin: one
	// this Session has just obtained is used, not refreshed again at each
	// request.
	idp := newIDP(t)
	idp.AccessTTL = 30 * time.Second
	f := newSessionFixture(t, idp, "")
	f.seed(t, 10*time.Second)
	s := f.session()
	first, err := s.Token(context.Background())
	require.NoError(t, err)
	for range 4 {
		got, err := s.Token(context.Background())
		require.NoError(t, err)
		sameToken(t, first, got, "access token")
	}
	assert.Equal(t, 1, idp.RefreshCalls())

	// Once it has expired, it is refreshed again.
	f.advance(31 * time.Second)
	_, err = s.Token(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 2, idp.RefreshCalls())
}

func TestRenewDoesNotRefreshATokenJustRefreshed(t *testing.T) {
	// Token refreshed, and the server refused the new token: refreshing it
	// again would only spend another refresh token. The server is refusing
	// the sign-in.
	f := newSessionFixture(t, newIDP(t), "")
	f.seed(t, 30*time.Second)
	s := f.session()
	tok, err := s.Token(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, f.idp.RefreshCalls())
	_, err = s.Renew(context.Background(), tok)
	require.ErrorIs(t, err, signin.ErrRenewedTokenRejected)
	assert.Equal(t, 1, f.idp.RefreshCalls())
	stored, ok := f.stored(t)
	require.True(t, ok, "the sign-in is kept")
	sameToken(t, tok, stored.Access.Reveal(), "access token")
}

func TestAMemorySessionNeverTouchesTheStore(t *testing.T) {
	// gray login checks a new sign-in with the server before storing it:
	// the Session it uses holds the tokens in memory, and a refresh it
	// makes meanwhile is kept there too, never written, and takes no lock.
	f := newSessionFixture(t, newIDP(t), "")
	g := f.idp.Grant(idptest.GrantOptions{ClientID: cliClient, Resource: f.idp.Resource, Scope: "gray:read gray:write"})
	tok := store.Tokens{Access: store.NewSecret(g.Access), Refresh: store.NewSecret(g.Refresh),
		ExpiresAt: f.clock().Add(10 * time.Second), Scope: "gray:read gray:write",
		ClientID: f.id.ClientID, TokenURL: f.id.TokenEndpoint()}
	s := signin.NewMemorySession(tok, f.options(func(o *signin.SessionOptions) {
		o.Store, o.Locker, o.LockPath = nil, nil, ""
	}))
	got, err := s.Token(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, f.idp.RefreshCalls(), "near its expiry, it was refreshed")
	differentToken(t, g.Access, got, "access token")
	cur, ok := s.Tokens()
	require.True(t, ok)
	sameToken(t, got, cur.Access.Reveal(), "access token held")
	differentToken(t, g.Refresh, cur.Refresh.Reveal(), "refresh token held")

	_, stored := f.stored(t)
	assert.False(t, stored, "nothing was stored")
	assert.NoDirExists(t, f.dir, "nothing was written, not even the lock")
	assert.Empty(t, f.kc.Calls(), "the keychain was never asked")

	// A fresh token is used as it is.
	again, err := s.Token(context.Background())
	require.NoError(t, err)
	sameToken(t, got, again, "access token")
	assert.Equal(t, 1, f.idp.RefreshCalls())
}
