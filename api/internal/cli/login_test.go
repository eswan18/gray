package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/internal/golden"
	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/internal/cli/signin"
	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/wire"
)

// placeholders replaces, in output, the fake's directory under the
// configuration directory with SERVERDIR, the configuration directory with
// CONFIG and the fake's address with SERVER, so that a golden holds no
// port, no name derived from one, and no temporary path.
func (s *signInEnv) placeholders(out string) string {
	if u, err := prefs.ParseServer(s.fake.URL); err == nil {
		out = strings.ReplaceAll(out, prefs.ServerDir(s.env.ConfigDir, u), "SERVERDIR")
	}
	out = strings.ReplaceAll(out, s.env.ConfigDir, "CONFIG")
	return strings.ReplaceAll(out, s.fake.URL, "SERVER")
}

func TestLoginPrintsWhoIsSignedIn(t *testing.T) {
	t.Run("text", func(t *testing.T) {
		s := newSignInEnv(t)
		s.replyConfig()
		s.replyMe(fakeapi.Me())
		r := s.run("login")
		require.Equal(t, ExitOK, r.code, r.stderr)
		golden.Check(t, "TestLoginPrintsWhoIsSignedIn/text", []byte(s.placeholders(r.stdout)))

		// The keychain holds the sign-in, and the record says so.
		k, recorded, err := s.tokenStore(t).Kind()
		require.NoError(t, err)
		assert.True(t, recorded)
		assert.Equal(t, store.KindKeychain, k)
		assert.Contains(t, s.env.Keychain.(interface{ Entries() map[string]string }).Entries(),
			store.KeychainService+"/"+prefs.ServerKey(s.server(t)))
		tok, ok := s.stored(t)
		require.True(t, ok)
		assert.Equal(t, cliClient, tok.ClientID)
		assert.Equal(t, s.idp.Issuer+"/oauth/token", tok.TokenURL)
		assert.True(t, tok.ExpiresAt.Equal(testNow.Add(time.Hour)), "%s", tok.ExpiresAt)

		// The browser was sent to the listener's /start, and through it to
		// identity and back; GET /me was sent with the new token.
		require.Len(t, s.browser.opened, 1)
		assert.Regexp(t, `^http://127\.0\.0\.1:\d+/start/[A-Za-z0-9_-]{43}$`, s.browser.opened[0])
		assert.Equal(t, []int{http.StatusOK}, s.browser.callbackStatuses(t))
		reqs := s.fake.Requests()
		require.Len(t, reqs, 2)
		assert.Equal(t, "/api/v1/config", reqs[0].Path)
		assert.Empty(t, reqs[0].Header.Get("Authorization"))
		assert.Equal(t, "/api/v1/me", reqs[1].Path)
		assert.True(t, reqs[1].Header.Get("Authorization") == "Bearer "+tok.Access.Reveal(), "GET /me carries the new token")
		assert.Equal(t, 1, s.idp.CodeCalls())
	})

	t.Run("json", func(t *testing.T) {
		s := newSignInEnv(t)
		s.replyConfig()
		body := s.replyMe(fakeapi.Me())
		r := s.run("login", "--json")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, string(body), r.stdout, "--json prints /me's body exactly")
	})

	t.Run("the file store, by GRAY_TOKEN_STORE", func(t *testing.T) {
		s := newSignInEnv(t)
		s.vars[store.EnvTokenStore] = "file"
		s.replyConfig()
		s.replyMe(fakeapi.Me())
		r := s.run("login")
		require.Equal(t, ExitOK, r.code, r.stderr)
		golden.Check(t, "TestLoginPrintsWhoIsSignedIn/file", []byte(s.placeholders(r.stdout)))
		k, _, err := s.tokenStore(t).Kind()
		require.NoError(t, err)
		assert.Equal(t, store.KindFile, k)
		assert.Empty(t, s.env.Keychain.(interface{ Calls() []string }).Calls(), "the keychain is never asked")
	})

	t.Run("--no-browser reads the pasted address", func(t *testing.T) {
		s := newSignInEnv(t)
		s.replyConfig()
		s.replyMe(fakeapi.Me())
		// The person opens the printed address in a browser elsewhere, and
		// pastes the address it ends at.
		pr, pw := io.Pipe()
		s.env.Stdin = pr
		stderr := &lockedBuffer{}
		done := make(chan result, 1)
		go func() {
			var stdout bytes.Buffer
			env := s.env
			env.Stdout, env.Stderr = &stdout, stderr
			code := run(context.Background(), env, []string{"login", "--no-browser"})
			done <- result{code: code, stdout: stdout.String(), stderr: stderr.String()}
		}()
		var authURL string
		waitFor(t, "the authorization address", func() bool {
			for _, line := range strings.Split(stderr.String(), "\n") {
				if strings.Contains(line, "/oauth/authorize?") {
					authURL = strings.TrimSpace(line)
					return true
				}
			}
			return false
		})
		resp, err := noFollow().Get(authURL)
		require.NoError(t, err)
		_ = resp.Body.Close()
		_, err = pw.Write([]byte(resp.Header.Get("Location") + "\n"))
		require.NoError(t, err)
		var r result
		select {
		case r = <-done:
		case <-time.After(deadline):
			t.Fatal("login never returned")
		}
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, "Signed in to "+s.fake.URL+" as ethan.\n", lastLine(r.stdout))
		assert.Empty(t, s.browser.opened, "no browser is opened")
	})
}

func TestLoginHoldsTheLockOnlyToStore(t *testing.T) {
	// The browser's wait spends nothing, so another gray may refresh
	// meanwhile: the lock is free while the browser is out, and taken once,
	// around the store's write.
	s := newSignInEnv(t)
	locks := newLockRecorder()
	s.env.Locker = locks
	free := false
	s.browser.onOpen = func() {
		unlock, err := signin.FileLocker().Lock(context.Background(), s.lockPath(t), time.Nanosecond)
		if err == nil {
			free = true
			_ = unlock()
		}
	}
	s.replyConfig()
	s.replyMe(fakeapi.Me())
	r := s.run("login")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.True(t, free, "the lock was free while the browser was out")
	assert.Equal(t, []string{s.lockPath(t)}, locks.paths)
}

func TestLoginSaysWhenAnotherAccountSignsIn(t *testing.T) {
	s := newSignInEnv(t)
	s.login(t) // ethan
	r := s.run("logout")
	require.Equal(t, ExitOK, r.code, r.stderr)

	// The same account again: no notice.
	s.replyConfig()
	s.replyMe(fakeapi.Me())
	r = s.run("login")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.NotContains(t, r.stderr, "different account")

	// Another account, even after logout: the notice, then the account last.
	other := fakeapi.Me()
	other.ID = uuid.MustParse("0e7a0000-0000-4000-8000-000000000002")
	other.Username = "mallory"
	s.replyConfig()
	s.replyMe(other)
	r = s.run("login")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Contains(t, r.stderr, "This is a different account from the one last signed in here (ethan → mallory).\n")
	assert.Equal(t, "Signed in to "+s.fake.URL+" as mallory.\n", lastLine(r.stdout))

	// --json records the account too, and the notice goes to stderr.
	s.replyConfig()
	s.replyMe(fakeapi.Me())
	r = s.run("login", "--json")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Contains(t, r.stderr, "(mallory → ethan)")
	s.replyConfig()
	s.replyMe(other)
	r = s.run("login")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Contains(t, r.stderr, "(ethan → mallory)")
}

func TestLoginRefusals(t *testing.T) {
	nullClient := func(s *signInEnv) wire.PublicConfig { pc := s.publicConfig(); pc.CLIClientID = nil; return pc }
	nullResource := func(s *signInEnv) wire.PublicConfig { pc := s.publicConfig(); pc.APIResourceURL = nil; return pc }
	otherOrigin := func(s *signInEnv) wire.PublicConfig {
		pc := s.publicConfig()
		other := "https://elsewhere.example/api"
		pc.APIResourceURL = &other
		return pc
	}
	for _, tt := range []struct {
		name   string
		setUp  func(s *signInEnv)
		args   []string
		config func(s *signInEnv) wire.PublicConfig // nil: no request is made
		code   int
		msg    string
	}{
		{name: "--server is not https", args: []string{"--server", "http://example.com"}, code: ExitUsage, msg: "--server: "},
		{name: "GRAY_SERVER is not https", setUp: func(s *signInEnv) { s.vars["GRAY_SERVER"] = "http://example.com" },
			code: ExitFailure, msg: "GRAY_SERVER: "},
		{name: "config.toml's server is not https", setUp: func(s *signInEnv) {
			delete(s.vars, "GRAY_SERVER")
			writeConfig(s.t.(*testing.T), s.testEnv, "server = \"http://example.com\"\n")
		}, code: ExitFailure, msg: "config.toml"},
		{name: "cli_client_id is null", config: nullClient, code: ExitFailure,
			msg: "this server is not set up for the command-line client (CLI_CLIENT_ID is empty)"},
		{name: "api_resource_url is null", config: nullResource, code: ExitFailure,
			msg: "this server does not accept command-line sign-ins (API_RESOURCE_URL is empty)"},
		{name: "the resource is on another origin", config: otherOrigin, code: ExitFailure, msg: "elsewhere.example"},
		{name: "stdin is not a terminal", setUp: func(s *signInEnv) { s.env.StdinTerminal = false },
			code: ExitUsage, msg: "gray login needs a terminal"},
		{name: "stderr is not a terminal", setUp: func(s *signInEnv) { s.env.StderrTerminal = false },
			code: ExitUsage, msg: "gray login needs a terminal"},
		{name: "GRAY_TOKEN_STORE is neither file nor keychain", setUp: func(s *signInEnv) { s.vars[store.EnvTokenStore] = "vault" },
			code: ExitFailure, msg: "GRAY_TOKEN_STORE must be"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newSignInEnv(t)
			if tt.setUp != nil {
				tt.setUp(s)
			}
			if tt.config != nil {
				s.fake.Reply(http.MethodGet, "/api/v1/config", fakeapi.OK(tt.config(s)))
			}
			r := s.run(append([]string{"login"}, tt.args...)...)
			assert.Equal(t, tt.code, r.code, r.stderr)
			assert.Contains(t, r.stderr, tt.msg)
			assert.Empty(t, r.stdout)
			wantRequests := 0
			if tt.config != nil {
				wantRequests = 1
			}
			assert.Len(t, s.fake.Requests(), wantRequests)
			assert.Zero(t, s.idp.AuthorizeCalls()+s.idp.TokenCalls(), "identity is never reached")
			assert.Empty(t, s.browser.opened)
			assert.Empty(t, s.env.Keychain.(interface{ Entries() map[string]string }).Entries())
		})
	}
}

func TestLoginWhenNotInvited(t *testing.T) {
	t.Run("403: the account is not on the server's allowlist", func(t *testing.T) {
		s := newSignInEnv(t)
		s.replyConfig()
		s.fake.Reply(http.MethodGet, "/api/v1/me",
			fakeapi.Err(http.StatusForbidden, "UNAUTHORIZED", "This account has not been invited to Gray yet", nil))
		r := s.run("login")
		assert.Equal(t, ExitFailure, r.code)
		assert.Equal(t, "error: This account has not been invited to Gray yet; the sign-in was not kept\n",
			lastLine(r.stderr))
		assert.Empty(t, r.stdout)
		_, ok := s.stored(t)
		assert.False(t, ok, "the new tokens are removed")
		assert.Empty(t, s.env.Keychain.(interface{ Entries() map[string]string }).Entries())
	})

	t.Run("401 even after renewing: the server refuses the sign-in", func(t *testing.T) {
		s := newSignInEnv(t)
		s.replyConfig()
		s.fake.Reply(http.MethodGet, "/api/v1/me",
			fakeapi.Err(http.StatusUnauthorized, "UNAUTHORIZED", "Token not accepted", nil),
			fakeapi.Err(http.StatusUnauthorized, "UNAUTHORIZED", "Token not accepted", nil))
		r := s.run("login")
		assert.Equal(t, ExitFailure, r.code)
		assert.Contains(t, r.stderr, "Token not accepted")
		assert.Contains(t, r.stderr, "the sign-in was not kept")
		_, ok := s.stored(t)
		assert.False(t, ok)
	})

	t.Run("another failure of /me keeps nothing either", func(t *testing.T) {
		// The review's ruling: a sign-in whose account the server did not
		// confirm, for whatever reason, is not kept
		// (TestLoginStoresNothingUnlessTheServerConfirmsTheAccount).
		s := newSignInEnv(t)
		s.replyConfig()
		s.fake.Reply(http.MethodGet, "/api/v1/me", fakeapi.Err(http.StatusInternalServerError, "UNKNOWN_ERROR", "Something went wrong", nil))
		r := s.run("login")
		assert.Equal(t, ExitFailure, r.code)
		assert.Contains(t, r.stderr, "Something went wrong")
		assert.Contains(t, r.stderr, "could not confirm which account signed in; nothing was stored")
		_, ok := s.stored(t)
		assert.False(t, ok)
	})
}

// lockRecorder is a signin.Locker over the real file lock that records each
// lock asked for.
type lockRecorder struct {
	inner signin.Locker
	mu    chan struct{}
	paths []string
	waits []time.Duration
}

func newLockRecorder() *lockRecorder {
	return &lockRecorder{inner: signin.FileLocker(), mu: make(chan struct{}, 1)}
}

func (l *lockRecorder) Lock(ctx context.Context, path string, wait time.Duration) (func() error, error) {
	l.mu <- struct{}{}
	l.paths = append(l.paths, path)
	l.waits = append(l.waits, wait)
	<-l.mu
	return l.inner.Lock(ctx, path, wait)
}

func TestLogout(t *testing.T) {
	t.Run("signed in", func(t *testing.T) {
		s := newSignInEnv(t)
		s.login(t)
		locks := newLockRecorder()
		s.env.Locker = locks
		s.env.LockWait = 7 * time.Second
		requests, idpCalls := len(s.fake.Requests()), s.idp.TokenCalls()+s.idp.AuthorizeCalls()
		r := s.run("logout")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, "Signed out of SERVER on this machine.\n", s.placeholders(r.stdout))
		assert.Empty(t, r.stderr)
		_, ok := s.stored(t)
		assert.False(t, ok)
		assert.Empty(t, s.env.Keychain.(interface{ Entries() map[string]string }).Entries(), "every copy is removed")
		assert.Len(t, s.fake.Requests(), requests, "no request to the server")
		assert.Equal(t, idpCalls, s.idp.TokenCalls()+s.idp.AuthorizeCalls(), "no request to identity")
		assert.Equal(t, []string{s.lockPath(t)}, locks.paths, "the sign-in lock is held around the removal")
		assert.Equal(t, []time.Duration{7 * time.Second}, locks.waits)
	})

	t.Run("not signed in", func(t *testing.T) {
		s := newSignInEnv(t)
		r := s.run("logout")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, "Not signed in to SERVER.\n", s.placeholders(r.stdout))
		assert.Empty(t, s.fake.Requests())
	})

	t.Run("--json prints nothing", func(t *testing.T) {
		s := newSignInEnv(t)
		s.login(t)
		r := s.run("logout", "--json")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Empty(t, r.stdout)
		_, ok := s.stored(t)
		assert.False(t, ok)
	})

	t.Run("the lock is held by another gray", func(t *testing.T) {
		s := newSignInEnv(t)
		s.login(t)
		unlock, err := signin.FileLocker().Lock(context.Background(), s.lockPath(t), time.Second)
		require.NoError(t, err)
		defer func() { _ = unlock() }()
		// The smallest wait: one try, then the timeout, with no waiting.
		s.env.LockWait = time.Nanosecond
		r := s.run("logout")
		assert.Equal(t, ExitFailure, r.code)
		assert.Contains(t, r.stderr, "sign-in lock")
		_, ok := s.stored(t)
		assert.True(t, ok, "the tokens are still stored")
	})

	t.Run("the keychain refuses, in file mode", func(t *testing.T) {
		s := newSignInEnv(t)
		s.vars[store.EnvTokenStore] = "file"
		s.login(t)
		kc := s.env.Keychain.(interface {
			Fail(string, error)
			Calls() []string
		})
		kc.Fail("get", errors.New("the keychain is locked"))
		kc.Fail("delete", errors.New("the keychain is locked"))
		r := s.run("logout")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, "Signed out of SERVER on this machine.\n", s.placeholders(r.stdout))
		_, err := os.Stat(s.tokenStore(t).TokensPath())
		assert.ErrorIs(t, err, os.ErrNotExist)
		assert.Empty(t, kc.Calls(), "in file mode the keychain is never asked")
	})

	t.Run("with a broken config file", func(t *testing.T) {
		s := newSignInEnv(t)
		s.login(t)
		writeConfig(t, s.testEnv, "server = \ncolor = [\n")
		r := s.run("logout")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, "Signed out of SERVER on this machine.\n", s.placeholders(r.stdout))
		_, ok := s.stored(t)
		assert.False(t, ok)

		// With no server but the broken file's, it says how to name one.
		delete(s.vars, "GRAY_SERVER")
		r = s.run("logout")
		assert.Equal(t, ExitFailure, r.code)
		assert.Contains(t, r.stderr, "pass --server URL or set GRAY_SERVER")
	})

	t.Run("help", func(t *testing.T) {
		r := newTestEnv(t).run("logout", "--help")
		require.Equal(t, ExitOK, r.code, r.stderr)
		golden.Check(t, "TestLogout/help", []byte(r.stdout))
		assert.Contains(t, strings.Join(strings.Fields(r.stdout), " "), "Removes this machine's stored sign-in for the server. "+
			"The session at the identity service is not revoked; it ends when its refresh token expires.")
	})
}

func TestWhoami(t *testing.T) {
	named := func(username string, display *string) wire.User {
		u := fakeapi.Me()
		u.Username, u.DisplayName = username, display
		return u
	}
	display := "Ethan"
	empty := ""
	for _, tt := range []struct {
		name string
		me   wire.User
	}{
		{name: "username", me: named("ethan", &display)},
		{name: "display name, before usernames", me: named("", &display)},
		{name: "neither", me: named("", &empty)},
		{name: "neither, display name null", me: named("", nil)},
		{name: "control characters", me: func() wire.User {
			u := named("eth\x1b[31man\u202E\r\n", &display)
			u.Timezone = "America/\x07Chicago"
			return u
		}()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newSignInEnv(t)
			s.login(t)
			s.replyMe(tt.me)
			r := s.run("whoami")
			require.Equal(t, ExitOK, r.code, r.stderr)
			golden.Check(t, "TestWhoami/"+strings.ReplaceAll(tt.name, " ", "_"), []byte(s.placeholders(r.stdout)))
			assert.Empty(t, r.stderr)
		})
	}

	t.Run("json", func(t *testing.T) {
		s := newSignInEnv(t)
		s.login(t)
		body := s.replyMe(named("eth\x1b[31man", &display))
		r := s.run("whoami", "--json")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, string(body), r.stdout, "--json is /me's bytes, never cleaned")
	})

	t.Run("not signed in", func(t *testing.T) {
		s := newSignInEnv(t)
		r := s.run("whoami")
		assert.Equal(t, ExitFailure, r.code)
		assert.Equal(t, "error: not signed in to SERVER; run \"gray login\"\n", s.placeholders(r.stderr))
		assert.Empty(t, r.stdout)
		assert.Empty(t, s.fake.Requests(), "no request is sent")
	})

	t.Run("signed in to another server", func(t *testing.T) {
		s := newSignInEnv(t)
		s.login(t)
		other := fakeapi.New(t)
		s.vars["GRAY_SERVER"] = other.URL
		r := s.run("whoami")
		assert.Equal(t, ExitFailure, r.code)
		assert.Equal(t, "error: not signed in to "+other.URL+"; run \"gray login\" (this machine is signed in to "+
			s.fake.URL+": pass --server "+s.fake.URL+" to use it)\n", r.stderr)
		assert.Empty(t, other.Requests())
	})

	t.Run("the server rejects the sign-in even after renewing it", func(t *testing.T) {
		s := newSignInEnv(t)
		s.login(t)
		s.replyConfig()
		s.fake.Reply(http.MethodGet, "/api/v1/me",
			fakeapi.Err(http.StatusUnauthorized, "UNAUTHORIZED", "Token not accepted", nil),
			fakeapi.Err(http.StatusUnauthorized, "UNAUTHORIZED", "Token not accepted", nil))
		r := s.run("whoami")
		assert.Equal(t, ExitFailure, r.code)
		assert.Equal(t, "error: "+s.fake.URL+" refused this machine's sign-in (Token not accepted), even after renewing it; "+
			"run \"gray login\" to sign in again\n", r.stderr)
		assert.Equal(t, 1, s.idp.RefreshCalls(), "renewed once")
	})

	t.Run("the server rejects a sign-in renewed moments ago", func(t *testing.T) {
		s := newSignInEnv(t)
		s.login(t)
		s.env.Now = func() time.Time { return testNow.Add(time.Hour) }
		s.replyConfig()
		s.fake.Reply(http.MethodGet, "/api/v1/me", fakeapi.Err(http.StatusUnauthorized, "UNAUTHORIZED", "Token not accepted", nil))
		r := s.run("whoami")
		assert.Equal(t, ExitFailure, r.code)
		assert.Equal(t, "error: "+s.fake.URL+" refused this machine's sign-in, even after renewing it; "+
			"run \"gray login\" to sign in again\n", r.stderr)
		assert.Equal(t, 1, s.idp.RefreshCalls(), "the new token is not renewed again")
	})

	t.Run("identity changed since login", func(t *testing.T) {
		s := newSignInEnv(t)
		s.login(t)
		s.env.Now = func() time.Time { return testNow.Add(time.Hour) }
		pc := s.publicConfig()
		other := "gray-cli-2"
		pc.CLIClientID = &other
		s.fake.Reply(http.MethodGet, "/api/v1/config", fakeapi.OK(pc))
		r := s.run("whoami")
		assert.Equal(t, ExitFailure, r.code)
		assert.Contains(t, r.stderr, "error: the server now signs in through")
		assert.Contains(t, r.stderr, "run gray login to sign in again")
		assert.Zero(t, s.idp.RefreshCalls())
	})
}

func TestNoSecretInAnyOutput(t *testing.T) {
	// The standard logger is where net/http writes what it finds odd,
	// quoting what it was sent; here it is captured too.
	var stdlog lockedBuffer
	old := log.Writer()
	log.SetOutput(&stdlog)
	t.Cleanup(func() { log.SetOutput(old) })

	later := func(s *signInEnv) {
		s.env.Now = func() time.Time { return testNow.Add(59*time.Minute + 30*time.Second) }
	}
	for _, tt := range []struct {
		name string
		// before runs after a sign-in (unless noLogin), and queues the
		// command's answers.
		noLogin bool
		before  func(t *testing.T, s *signInEnv)
		args    []string
		code    int
	}{
		{name: "login", noLogin: true, before: func(t *testing.T, s *signInEnv) { s.replyConfig(); s.replyMe(fakeapi.Me()) },
			args: []string{"login"}},
		{name: "login with a wrong state first", noLogin: true, before: func(t *testing.T, s *signInEnv) {
			s.browser.wrongStateFirst = true
			s.replyConfig()
			s.replyMe(fakeapi.Me())
		}, args: []string{"login"}},
		{name: "login whose code exchange fails", noLogin: true, before: func(t *testing.T, s *signInEnv) {
			s.idp.FailToken(http.StatusBadRequest, "invalid_grant")
			s.replyConfig()
		}, args: []string{"login"}, code: ExitFailure},
		{name: "whoami with a fresh token", before: func(t *testing.T, s *signInEnv) { s.replyMe(fakeapi.Me()) },
			args: []string{"whoami"}},
		{name: "whoami needing a refresh", before: func(t *testing.T, s *signInEnv) {
			later(s)
			s.replyConfig()
			s.replyMe(fakeapi.Me())
		}, args: []string{"whoami"}},
		{name: "whoami whose refresh gets invalid_grant", before: func(t *testing.T, s *signInEnv) {
			later(s)
			s.replyConfig()
			s.idp.FailToken(http.StatusBadRequest, "invalid_grant")
		}, args: []string{"whoami"}, code: ExitFailure},
		{name: "whoami whose refresh gets 503", before: func(t *testing.T, s *signInEnv) {
			later(s)
			s.replyConfig()
			s.idp.FailToken(http.StatusServiceUnavailable, "temporarily_unavailable")
		}, args: []string{"whoami"}, code: ExitFailure},
		{name: "whoami whose keychain refuses to save", before: func(t *testing.T, s *signInEnv) {
			later(s)
			s.replyConfig()
			s.replyMe(fakeapi.Me())
			s.env.Keychain.(interface{ Fail(string, error) }).Fail("set", errors.New("the keychain refused"))
		}, args: []string{"whoami"}},
		{name: "whoami answered 401 twice", before: func(t *testing.T, s *signInEnv) {
			s.replyConfig()
			s.fake.Reply(http.MethodGet, "/api/v1/me",
				fakeapi.Err(http.StatusUnauthorized, "UNAUTHORIZED", "Token not accepted", nil),
				fakeapi.Err(http.StatusUnauthorized, "UNAUTHORIZED", "Token not accepted", nil))
		}, args: []string{"whoami"}, code: ExitFailure},
		{name: "logout", before: func(t *testing.T, s *signInEnv) {}, args: []string{"logout"}},
		{name: "add with labels, timed out", before: func(t *testing.T, s *signInEnv) {
			s.replyMe(fakeapi.Me())
			s.fake.Reply(http.MethodGet, "/api/v1/projects/"+fakeapi.Inbox.ID.String()+"/labels",
				fakeapi.OK([]wire.Label{label("errand", fakeapi.Inbox)}))
			s.fake.Reply(http.MethodPost, "/api/v1/tasks", timeout())
		}, args: []string{"add", "x", "-l", "errand", "--due", "fri"}, code: ExitFailure},
		{name: "ls with a filter refused", before: func(t *testing.T, s *signInEnv) {
			s.replyMe(fakeapi.Me())
			s.fake.Reply(http.MethodGet, "/api/v1/tasks", invalid("Invalid filter", map[string][]string{"where": {"x"}}))
			s.fake.Reply(http.MethodPost, "/api/v1/filters/validate", refusal("syntax", "syntax error at end of input", 11))
		}, args: []string{"ls", "--where", "due_date <"}, code: ExitFailure},
		{name: "show of an ambiguous reference", before: func(t *testing.T, s *signInEnv) {
			s.replyMe(fakeapi.Me())
			s.fake.Reply(http.MethodGet, "/api/v1/tasks/a3f9", invalid("That reference matches more than one task",
				map[string][]string{"task": {"that reference matches 2 tasks; use more of the id:", "a3f9a x", "a3f9b y"}}))
		}, args: []string{"show", "a3f9"}, code: ExitFailure},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newSignInEnv(t)
			var out strings.Builder
			if !tt.noLogin {
				s.replyConfig()
				s.replyMe(fakeapi.Me())
				r := s.run("--verbose", "login")
				require.Equal(t, ExitOK, r.code, r.stderr)
				out.WriteString(r.stdout + r.stderr)
			}
			if tt.before != nil {
				tt.before(t, s)
			}
			before := s.secrets(t)
			r := s.run(append([]string{"--verbose"}, tt.args...)...)
			assert.Equal(t, tt.code, r.code, r.stderr)
			if tt.args[0] != "logout" { // which sends nothing, so logs nothing
				assert.Contains(t, r.stderr, "level=DEBUG", "the verbose log is on")
			}
			out.WriteString(r.stdout + r.stderr)
			secrets := s.secrets(t)
			for k, v := range before {
				secrets["before: "+k] = v
			}
			require.NotEmpty(t, secrets)
			assert.Empty(t, leaks(out.String(), secrets), "%s", out.String())
			assert.Empty(t, leaks(stdlog.String(), secrets), "the standard logger: %s", stdlog.String())
		})
	}
}

func TestEveryCommandReachesOnlyItsServer(t *testing.T) {
	// The default server is a real one. A test Env that names none reaches
	// nothing: its HTTP client refuses every host that is not a loopback
	// address, before any dial, so login and whoami fail instead of
	// reaching app.graytasks.com.
	e := newTestEnv(t)
	delete(e.vars, "GRAY_SERVER")
	e.env.StdinTerminal, e.env.StderrTerminal = true, true
	e.env.OpenBrowser = func(string) error { t.Error("no browser may be opened"); return nil }
	r := e.run("login")
	assert.Equal(t, ExitFailure, r.code)
	assert.Contains(t, r.stderr, "app.graytasks.com")
	assert.Contains(t, r.stderr, "only a loopback address")

	// A sign-in stored for the default server: whoami's request is refused
	// the same way.
	u, err := prefs.ParseServer(prefs.DefaultServer)
	require.NoError(t, err)
	st := store.Open(store.Options{ConfigDir: e.env.ConfigDir, Dir: prefs.ServerDir(e.env.ConfigDir, u),
		Account: prefs.ServerKey(u), Keychain: e.env.Keychain})
	require.NoError(t, st.Save(store.Tokens{Access: store.NewSecret("acc-" + randomHex(t, 16)),
		Refresh: store.NewSecret("ref-" + randomHex(t, 16)), ExpiresAt: testNow.Add(time.Hour),
		Scope: "gray:read gray:write", ClientID: cliClient, TokenURL: "https://identity.example/oauth/token"}))
	r = e.run("whoami")
	assert.Equal(t, ExitFailure, r.code)
	assert.Contains(t, r.stderr, "only a loopback address")
}

func TestCommandsThatNeedNoServerBuildNoClient(t *testing.T) {
	// version, config and the completion scripts never resolve a sign-in:
	// with GRAY_TOKEN_STORE unusable, which only building a store reads,
	// they still succeed.
	for _, args := range [][]string{{"version"}, {"config", "get"}, {"completion", "bash"}, {"--help"}, {"login", "--help"}} {
		e := newTestEnv(t)
		e.vars[store.EnvTokenStore] = "vault"
		e.env.Locker = refusingLocker{t: t}
		r := e.run(args...)
		assert.Equal(t, ExitOK, r.code, "%v: %s", args, r.stderr)
	}
}

// refusingLocker fails the test if any lock is taken.
type refusingLocker struct{ t *testing.T }

func (l refusingLocker) Lock(context.Context, string, time.Duration) (func() error, error) {
	l.t.Error("a command that needs no server took the sign-in lock")
	return nil, errors.New("no lock here")
}

func TestLoginHelpNamesTheTokenStore(t *testing.T) {
	r := newTestEnv(t).run("login", "--help")
	require.Equal(t, ExitOK, r.code, r.stderr)
	golden.Check(t, "TestLoginHelpNamesTheTokenStore/help", []byte(r.stdout))
	assert.Contains(t, r.stdout, "GRAY_TOKEN_STORE=file")
	assert.Contains(t, r.stdout, "GRAY_TOKEN_STORE=keychain")
	assert.Contains(t, strings.Join(strings.Fields(r.stdout), " "), "On macOS gray cannot tell before you sign in "+
		"whether the keychain is locked", "what gray cannot check first, and what to do (review M4)")
}

func TestWhoName(t *testing.T) {
	display, blank := "Ethan", "   "
	for _, tt := range []struct {
		u    wire.User
		want string
	}{
		{wire.User{Username: "ethan", DisplayName: &display}, "ethan"},
		{wire.User{DisplayName: &display}, "Ethan"},
		{wire.User{DisplayName: &blank}, "(no username)"},
		{wire.User{}, "(no username)"},
		{wire.User{Username: "a\u202Eb\x00c\td"}, "a\uFFFDb\uFFFDc d"},
		{wire.User{Username: "\xff"}, "(no username)"}, // only what cleaning replaced shows nothing
	} {
		assert.Equal(t, tt.want, whoName(tt.u), "%q", tt.u.Username)
	}
}

func TestLoginRemovesASignInTakenOverDuringIt(t *testing.T) {
	// The sign-in address asked for a second time before login has its
	// result means what answered may not be this person's browser: nothing
	// is kept, whether the second request comes while the code is
	// exchanged or while the new sign-in is checked with the server.
	second := func(t *testing.T, s *signInEnv) {
		t.Helper()
		require.Len(t, s.browser.opened, 1)
		p, err := noFollow().Get(s.browser.opened[0])
		require.NoError(t, err)
		_ = p.Body.Close()
	}

	t.Run("while the code is exchanged", func(t *testing.T) {
		s := newSignInEnv(t)
		s.ident.onCode = func() { second(t, s) }
		s.replyConfig()
		r := s.run("login")
		assert.Equal(t, ExitFailure, r.code)
		assert.Contains(t, r.stderr, "something else on this machine asked for the sign-in address")
		assert.NotContains(t, r.stdout, "Signed in")
		_, ok := s.stored(t)
		assert.False(t, ok, "nothing is stored")
		assert.Empty(t, s.env.Keychain.(interface{ Entries() map[string]string }).Entries())
	})

	t.Run("while the server is asked who signed in", func(t *testing.T) {
		s := newSignInEnv(t)
		// GET /me goes through a front that first asks for the sign-in
		// address again.
		fakeURL, err := url.Parse(s.fake.URL)
		require.NoError(t, err)
		toFake := httputil.NewSingleHostReverseProxy(fakeURL)
		front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/me" {
				second(t, s)
			}
			toFake.ServeHTTP(w, r)
		}))
		t.Cleanup(front.Close)
		s.vars["GRAY_SERVER"] = front.URL
		pc := s.publicConfig()
		resource := front.URL + "/api"
		pc.APIResourceURL = &resource
		s.fake.Reply(http.MethodGet, "/api/v1/config", fakeapi.OK(pc))
		s.replyMe(fakeapi.Me())

		r := s.run("login")
		assert.Equal(t, ExitFailure, r.code)
		assert.Contains(t, r.stderr, "something else on this machine asked for the sign-in address")
		assert.NotContains(t, r.stdout, "Signed in")
		u, err := prefs.ParseServer(front.URL)
		require.NoError(t, err)
		st := store.Open(store.Options{ConfigDir: s.env.ConfigDir, Dir: prefs.ServerDir(s.env.ConfigDir, u),
			Account: prefs.ServerKey(u), Keychain: s.env.Keychain})
		_, ok, err := st.Load()
		require.NoError(t, err)
		assert.False(t, ok, "the sign-in stored meanwhile is removed")
		assert.Empty(t, s.env.Keychain.(interface{ Entries() map[string]string }).Entries())
		_, recorded, err := st.LastAccount()
		require.NoError(t, err)
		assert.False(t, recorded, "the account is not recorded as this machine's")
	})
}

func TestLoginWhenAStrangerWinsTheRace(t *testing.T) {
	// The residual: a stranger who read the sign-in address, asked for it
	// first and was faster than the browser all the way, while the browser
	// took longer than the hold to start, has its account signed in. What
	// the person sees then is the account named on the last line, and the
	// notice that it is not the account last signed in here.
	s := newSignInEnv(t)
	s.login(t) // ethan, earlier
	r := s.run("logout")
	require.Equal(t, ExitOK, r.code, r.stderr)

	mallory := fakeapi.Me()
	mallory.ID = uuid.MustParse("0e7a0000-0000-4000-8000-00000000000f")
	mallory.Username = "mallory"
	s.replyConfig()
	s.replyMe(mallory)
	r = s.run("login")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Contains(t, r.stderr, "This is a different account from the one last signed in here (ethan → mallory).")
	assert.Equal(t, "Signed in to "+s.fake.URL+" as mallory.\n", lastLine(r.stdout))
}

// meFront puts a server in front of the fake, as GRAY_SERVER, whose GET
// /api/v1/me runs hook first: hook may answer itself (true) or let the fake
// answer. It queues /config for the front and returns the front's store.
func (s *signInEnv) meFront(t *testing.T, hook func(w http.ResponseWriter, r *http.Request) bool) *store.Store {
	t.Helper()
	fakeURL, err := url.Parse(s.fake.URL)
	require.NoError(t, err)
	toFake := httputil.NewSingleHostReverseProxy(fakeURL)
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/me" && hook(w, r) {
			return
		}
		toFake.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)
	s.vars["GRAY_SERVER"] = front.URL
	pc := s.publicConfig()
	resource := front.URL + "/api"
	pc.APIResourceURL = &resource
	s.fake.Reply(http.MethodGet, "/api/v1/config", fakeapi.OK(pc))
	u, err := prefs.ParseServer(front.URL)
	require.NoError(t, err)
	return store.Open(store.Options{ConfigDir: s.env.ConfigDir, Dir: prefs.ServerDir(s.env.ConfigDir, u),
		Account: prefs.ServerKey(u), Keychain: s.env.Keychain})
}

// askAgain asks for the sign-in address a second time, as a stranger, or
// the person's browser after a stranger, would.
func (s *signInEnv) askAgain(t *testing.T) {
	t.Helper()
	require.Len(t, s.browser.opened, 1)
	resp, err := noFollow().Get(s.browser.opened[0])
	require.NoError(t, err)
	_ = resp.Body.Close()
}

// keychainSets counts the keychain's writes so far.
func (s *signInEnv) keychainSets() int {
	n := 0
	for _, c := range s.env.Keychain.(interface{ Calls() []string }).Calls() {
		if strings.HasPrefix(c, "set ") {
			n++
		}
	}
	return n
}

func TestAnIntrudedSignInIsNeverStored(t *testing.T) {
	// The sign-in address asked for again while the server is asked who
	// signed in, and that request failing: whatever the failure, an
	// intruded sign-in ends with nothing stored.
	for _, tt := range []struct {
		name   string
		answer func(w http.ResponseWriter)
	}{
		{"500", func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"error":{"code":"UNKNOWN_ERROR","message":"Something went wrong"}}`)
		}},
		{"403 not invited", func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"code":"UNAUTHORIZED","message":"This account has not been invited to Gray yet"}}`)
		}},
		{"no answer", func(w http.ResponseWriter) {
			conn, _, err := http.NewResponseController(w).Hijack()
			if err == nil {
				_ = conn.Close()
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newSignInEnv(t)
			st := s.meFront(t, func(w http.ResponseWriter, _ *http.Request) bool {
				s.askAgain(t)
				tt.answer(w)
				return true
			})
			r := s.run("login")
			assert.Equal(t, ExitFailure, r.code)
			assert.Contains(t, r.stderr, "something else on this machine asked for the sign-in address")
			assert.NotContains(t, r.stdout, "Signed in")
			_, ok, err := st.Load()
			require.NoError(t, err)
			assert.False(t, ok, "nothing is stored")
			assert.Zero(t, s.keychainSets(), "nothing was ever written")
		})
	}
}

// watchingLocker is a signin.Locker over the real file lock that runs
// before first at each Lock.
type watchingLocker struct {
	inner  signin.Locker
	before func() error
}

func (l watchingLocker) Lock(ctx context.Context, path string, wait time.Duration) (func() error, error) {
	if err := l.before(); err != nil {
		return nil, err
	}
	return l.inner.Lock(ctx, path, wait)
}

// successWatch is a stdout that checks the store when the success line
// is written.
type successWatch struct {
	bytes.Buffer
	onSuccess func()
}

func (w *successWatch) Write(p []byte) (int, error) {
	if strings.Contains(string(p), "Signed in to") {
		w.onSuccess()
	}
	return w.Buffer.Write(p)
}

func TestNoOtherGraySeesTheSignInBeforeItIsConfirmed(t *testing.T) {
	// Another gray reads the store at every step of a login: while the
	// code is exchanged, while the server is asked who signed in, and as
	// the lock is taken to store it. It finds nothing until the sign-in is
	// confirmed; it is stored exactly once, before the success line.
	s := newSignInEnv(t)
	var other *store.Store
	signedIn := func() bool {
		_, ok, err := other.Load()
		require.NoError(t, err)
		return ok
	}
	looked := map[string]bool{}
	s.ident.onCode = func() { looked["exchange"] = signedIn() }
	other = s.meFront(t, func(http.ResponseWriter, *http.Request) bool {
		looked["/me"] = signedIn()
		return false
	})
	s.replyMe(fakeapi.Me())
	s.env.Locker = watchingLocker{inner: signin.FileLocker(), before: func() error {
		looked["the lock to store"] = signedIn()
		return nil
	}}
	stdout := &successWatch{onSuccess: func() { looked["the success line"] = signedIn() }}
	env := s.env
	env.Stdout, env.Stderr = stdout, io.Discard
	code := run(context.Background(), env, []string{"login"})
	require.Equal(t, ExitOK, code)
	assert.Equal(t, map[string]bool{"exchange": false, "/me": false, "the lock to store": false, "the success line": true}, looked)
	assert.Equal(t, 1, s.keychainSets(), "stored exactly once")
}

func TestACrashBeforeTheSaveLeavesNothing(t *testing.T) {
	// gray dies after the server confirmed the account and before the
	// sign-in was stored (here: taking the lock to store it fails): nothing
	// is stored, since nothing was written before.
	s := newSignInEnv(t)
	st := s.meFront(t, func(http.ResponseWriter, *http.Request) bool { return false })
	s.replyMe(fakeapi.Me())
	s.env.Locker = watchingLocker{inner: signin.FileLocker(), before: func() error {
		return errors.New("killed")
	}}
	r := s.run("login")
	assert.Equal(t, ExitFailure, r.code)
	_, ok, err := st.Load()
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Zero(t, s.keychainSets())
}

func TestLoginWhenTheKeychainRefuses(t *testing.T) {
	// The confirmed sign-in cannot be stored: login fails saying so, and
	// nothing is stored anywhere else.
	s := newSignInEnv(t)
	s.env.Keychain.(interface{ Fail(string, error) }).Fail("set", errors.New("User interaction is not allowed."))
	s.replyConfig()
	s.replyMe(fakeapi.Me())
	r := s.run("login")
	assert.Equal(t, ExitFailure, r.code)
	assert.Contains(t, r.stderr, "error: storing the sign-in: the keychain refused to store the sign-in")
	assert.Contains(t, r.stderr, "nothing was stored")
	assert.NotContains(t, r.stdout, "Signed in")
	_, ok := s.stored(t)
	assert.False(t, ok)
	assert.NoFileExists(t, s.tokenStore(t).TokensPath())
}
