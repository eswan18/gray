package clitest

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/cli"
	"github.com/eswan18/gray/api/internal/cli/signin"
	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/wire"
)

func TestLoginAgainstTheServer(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.IDP.SignInAs(sub, "ethan-e2e")
	r := h.RunEnv(func(e *cli.Env) {
		e.StdinTerminal, e.StderrTerminal = true, true
		e.Timezone = "Pacific/Kiritimati"
	}, "login")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "The sign-in is stored in the keychain.\nSigned in to "+h.ServerURL+" as ethan-e2e.\n", r.Stdout)

	// The server made the account, in the machine's time zone.
	var tz, username string
	require.NoError(t, h.DB.Owner.QueryRow(context.Background(),
		`SELECT timezone, username FROM gray.users WHERE idp_user_id = $1`, sub).Scan(&tz, &username))
	assert.Equal(t, "Pacific/Kiritimati", tz)
	assert.Equal(t, "ethan-e2e", username)

	r = h.Run("whoami")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "Server    "+h.ServerURL+"\nUser      ethan-e2e\nTimezone  Pacific/Kiritimati\n", r.Stdout)

	r = h.Run("logout")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, "Signed out of "+h.ServerURL+" on this machine.\n", r.Stdout)
	before := len(h.Requests())
	r = h.Run("whoami")
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Equal(t, "error: not signed in to "+h.ServerURL+"; run \"gray login\"\n", r.Stderr)
	assert.Len(t, h.Requests(), before, "no request is sent when not signed in")
}

func TestNewAccountKeepsItsTimezone(t *testing.T) {
	h := New(t)
	h.LoginEnv(t, idptest.NewSub(), "kiri", func(e *cli.Env) { e.Timezone = "Pacific/Kiritimati" })
	r := h.RunEnv(func(e *cli.Env) { e.Timezone = "Europe/Paris" }, "whoami")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Contains(t, r.Stdout, "Timezone  Pacific/Kiritimati\n", "Gray-Timezone counts only when the account is made")
}

func TestRefreshThroughTheServer(t *testing.T) {
	h := New(t)
	h.Login(t, idptest.NewSub(), "refresher")
	tok, ok := h.Tokens(t)
	require.True(t, ok)
	oldRefresh := tok.Refresh.Reveal()
	tok.ExpiresAt = h.Now().Add(30 * time.Second)
	h.SetTokens(t, tok)

	r := h.Run("whoami")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, 1, h.IDP.RefreshCalls())
	renewed, ok := h.Tokens(t)
	require.True(t, ok)
	assert.True(t, renewed.Refresh.Reveal() != oldRefresh, "the new refresh token is stored")
	assert.False(t, h.IDP.Revoked(renewed.Refresh.Reveal()))

	r = h.Run("whoami")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, 1, h.IDP.RefreshCalls(), "a fresh token is used as it is")
}

func TestRejectedTokenIsRenewedOnce(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "rejected")
	tok, ok := h.Tokens(t)
	require.True(t, ok)
	// An access token the server refuses (expired at identity's clock),
	// that this machine thinks good for an hour more.
	tok.Access = store.NewSecret(h.IDP.Token(idptest.TokenOptions{Sub: sub, Username: "rejected",
		Aud: []string{h.IDP.Resource}, Scope: "gray:read gray:write", ClientID: cliClientID,
		Iat: time.Now().Add(-2 * time.Hour), Exp: time.Now().Add(-time.Hour)}))
	tok.ExpiresAt = h.Now().Add(time.Hour)
	h.SetTokens(t, tok)

	before := len(h.Requests())
	r := h.Run("whoami")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Contains(t, r.Stdout, "User      rejected\n")
	assert.Equal(t, 1, h.IDP.RefreshCalls(), "renewed once")
	assert.Equal(t, []string{"GET /api/v1/me", "GET /api/v1/config", "GET /api/v1/me"}, h.Requests()[before:])
}

// barrierLocker is a signin.Locker over the real file lock whose first
// holder keeps the lock until a second Lock has been asked for: so two
// commands refreshing at once are sure to meet at the lock, the second
// waiting while the first refreshes.
type barrierLocker struct {
	inner  signin.Locker
	calls  atomic.Int32
	second chan struct{}
	once   sync.Once
}

func (l *barrierLocker) Lock(ctx context.Context, path string, wait time.Duration) (func() error, error) {
	n := l.calls.Add(1)
	if n == 2 {
		l.once.Do(func() { close(l.second) })
	}
	unlock, err := l.inner.Lock(ctx, path, wait)
	if err == nil && n == 1 {
		select {
		case <-l.second:
		case <-time.After(deadline):
		}
	}
	return unlock, err
}

func TestTwoCommandsRefreshOnceThroughTheServer(t *testing.T) {
	h := New(t)
	h.Login(t, idptest.NewSub(), "twice")
	tok, ok := h.Tokens(t)
	require.True(t, ok)
	tok.ExpiresAt = h.Now().Add(30 * time.Second)
	h.SetTokens(t, tok)

	locks := &barrierLocker{inner: signin.FileLocker(), second: make(chan struct{})}
	var wg sync.WaitGroup
	results := make([]Result, 2)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = h.RunEnv(func(e *cli.Env) { e.Locker = locks }, "whoami")
		}()
	}
	wg.Wait()
	for _, r := range results {
		assert.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assert.Contains(t, r.Stdout, "User      twice\n")
	}
	assert.Equal(t, int32(2), locks.calls.Load(), "both commands went for the lock")
	assert.Equal(t, 1, h.IDP.RefreshCalls(), "one refresh between them")
	renewed, ok := h.Tokens(t)
	require.True(t, ok)
	assert.False(t, h.IDP.Revoked(renewed.Refresh.Reveal()), "the sign-in was not revoked")
}

func TestWhoamiJSONIsTheServersBytes(t *testing.T) {
	h := New(t)
	h.Login(t, idptest.NewSub(), "json")
	r := h.Run("whoami", "--json")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	status, body := h.Get(t, "/api/v1/me")
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, string(body), r.Stdout)
	var me wire.User
	require.NoError(t, json.Unmarshal([]byte(r.Stdout), &me))
	assert.Equal(t, "json", me.Username)
}

func TestNotInvitedThroughTheServer(t *testing.T) {
	invited, uninvited := idptest.NewSub(), idptest.NewSub()
	h := New(t, AllowOnly(invited))
	h.IDP.SignInAs(uninvited, "outsider")
	r := h.RunEnv(func(e *cli.Env) { e.StdinTerminal, e.StderrTerminal = true, true }, "login")
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Equal(t, "error: This account has not been invited to Gray yet; the sign-in was not kept\n", lastLine(r.Stderr))
	assert.Empty(t, r.Stdout)
	_, ok := h.Tokens(t)
	assert.False(t, ok, "no tokens are left")
	assert.Empty(t, h.Keychain.Entries())
	assert.Zero(t, h.OwnCount(t, uninvited, "gray.users"), "no account was made")

	// The invited account signs in.
	h.Login(t, invited, "insider")
}

func TestTheWholeSignInFlow(t *testing.T) {
	// login, whoami, a request of the API's own, a token that comes close
	// to its expiry on this machine's clock (moved on, never waited for)
	// and is refreshed through the server's /config and identity, and
	// logout.
	h := New(t)
	h.IDP.AccessTTL = 2 * time.Minute
	sub := idptest.NewSub()
	h.Login(t, sub, "flow")
	first, ok := h.Tokens(t)
	require.True(t, ok)
	assert.True(t, first.ExpiresAt.Equal(h.Now().Add(2*time.Minute)) || first.ExpiresAt.Before(h.Now().Add(2*time.Minute)))

	r := h.Run("whoami")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Contains(t, r.Stdout, "User      flow\n")
	assert.Zero(t, h.IDP.RefreshCalls())

	// The stored token works on the API's other routes.
	status, body := h.Get(t, "/api/v1/projects")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var projects []wire.Project
	require.NoError(t, json.Unmarshal(body, &projects))
	require.Len(t, projects, 1)
	assert.True(t, projects[0].IsPersonal)

	h.Advance(90 * time.Second)
	r = h.Run("whoami")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, 1, h.IDP.RefreshCalls(), "within a minute of its expiry, the token is refreshed first")
	second, ok := h.Tokens(t)
	require.True(t, ok)
	assert.True(t, second.Access.Reveal() != first.Access.Reveal())
	assert.True(t, second.Refresh.Reveal() != first.Refresh.Reveal())
	assert.False(t, h.IDP.Revoked(second.Refresh.Reveal()))

	r = h.Run("logout")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	_, ok = h.Tokens(t)
	assert.False(t, ok)
	r = h.Run("whoami")
	assert.Equal(t, cli.ExitFailure, r.Code)
	assert.Contains(t, r.Stderr, "not signed in")
}

func TestTwoUsersNeverSeeEachOther(t *testing.T) {
	alice := New(t)
	bob := alice.Machine(t)
	aliceSub, bobSub := idptest.NewSub(), idptest.NewSub()
	alice.Login(t, aliceSub, "alice")
	bob.Login(t, bobSub, "bob")

	r := alice.Run("whoami")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Contains(t, r.Stdout, "User      alice\n")
	r = bob.Run("whoami")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Contains(t, r.Stdout, "User      bob\n")
	assert.True(t, alice.Token(t) != bob.Token(t))

	task := uuid.New()
	alice.SeedTask(t, alice.UserID(t, aliceSub), task, "alice's secret plan")
	status, body := alice.Get(t, "/api/v1/tasks/"+task.String())
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), "alice's secret plan")
	status, body = bob.Get(t, "/api/v1/tasks/"+task.String())
	assert.Equal(t, http.StatusNotFound, status)
	assert.NotContains(t, string(body), "secret plan")
	status, body = bob.Get(t, "/api/v1/tasks?where=true")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.NotContains(t, string(body), "secret plan")
	assert.Equal(t, []string{"alice's secret plan"}, alice.OwnTaskTitles(t, aliceSub))
	assert.Empty(t, bob.OwnTaskTitles(t, bobSub))

	// Bob signing out of his machine leaves Alice's signed in.
	r = bob.Run("logout")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	r = alice.Run("whoami")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Contains(t, r.Stdout, "User      alice\n")
}

func TestNoSecretInAnyOutputThroughTheServer(t *testing.T) {
	// The standard logger is where net/http writes what it finds odd,
	// quoting what it was sent: here it is captured, with the server's own
	// request log, which goes there through slog's default.
	var stdlog lockedBuffer
	old := log.Writer()
	log.SetOutput(&stdlog)
	t.Cleanup(func() { log.SetOutput(old) })

	h := New(t)
	h.IDP.AccessTTL = 2 * time.Minute
	sub := idptest.NewSub()
	h.IDP.SignInAs(sub, "secretive")
	var out strings.Builder
	secrets := map[string]string{}
	remember := func() {
		if tok, ok := h.Tokens(t); ok {
			secrets["access "+tok.Access.Reveal()[:8]] = tok.Access.Reveal()
			secrets["refresh "+tok.Refresh.Reveal()[:8]] = tok.Refresh.Reveal()
		}
	}
	step := func(mod func(*cli.Env), args ...string) {
		r := h.RunEnv(mod, append([]string{"--verbose"}, args...)...)
		require.Equal(t, cli.ExitOK, r.Code, "%v: %s", args, r.Stderr)
		if args[0] != "logout" { // which sends nothing, so logs nothing
			assert.Contains(t, r.Stderr, "level=DEBUG")
		}
		out.WriteString(r.Stdout + r.Stderr)
		remember()
	}
	step(func(e *cli.Env) { e.StdinTerminal, e.StderrTerminal = true, true }, "login")
	step(nil, "whoami")
	h.Advance(90 * time.Second)
	step(nil, "whoami") // refreshes
	// A token the server refuses: renewed after the 401.
	tok, _ := h.Tokens(t)
	tok.Access = store.NewSecret(h.IDP.Token(idptest.TokenOptions{Sub: sub, Username: "secretive",
		Aud: []string{h.IDP.Resource}, Scope: "gray:read gray:write", ClientID: cliClientID,
		Iat: time.Now().Add(-2 * time.Hour), Exp: time.Now().Add(-time.Hour)}))
	tok.ExpiresAt = h.Now().Add(time.Hour)
	h.SetTokens(t, tok)
	remember()
	step(nil, "whoami")
	step(nil, "logout")
	require.Equal(t, 2, h.IDP.RefreshCalls())

	for i, form := range h.IDP.TokenRequests() {
		for _, k := range []string{"code", "code_verifier", "refresh_token"} {
			if v := form.Get(k); v != "" {
				secrets[k+string(rune('a'+i))] = v
			}
		}
	}
	for i, q := range h.IDP.AuthorizeRequests() {
		secrets["state"+string(rune('a'+i))] = q.Get("state")
	}
	for i, b := range h.Bearers() {
		secrets["bearer"+string(rune('a'+i))] = b
	}
	require.GreaterOrEqual(t, len(secrets), 8)
	assert.Empty(t, leaks(out.String(), secrets), "%s", out.String())
	assert.Empty(t, leaks(stdlog.String(), secrets), "the standard logger: %s", stdlog.String())
}

func TestHarnessSeedsAndFinds(t *testing.T) {
	h := New(t)
	sub := idptest.NewSub()
	h.Login(t, sub, "seeder")
	user := h.UserID(t, sub)
	id := uuid.New()
	h.SeedTask(t, user, id, "Seeded")
	status, body := h.Get(t, "/api/v1/tasks/"+id.String())
	require.Equal(t, http.StatusOK, status, "%s", body)
	var task wire.Task
	require.NoError(t, json.Unmarshal(body, &task))
	assert.Equal(t, "Seeded", task.Title)
	assert.Equal(t, id, task.ID)
	assert.Equal(t, user, task.CreatedBy)
	assert.Equal(t, 4, task.Priority)
	assert.GreaterOrEqual(t, h.MaxInFlight(), 1)
}
