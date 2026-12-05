package auth

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
)

// secondHost is another host than identity: it records every request that
// reaches it, by method, path and the names of its form's fields, never
// their values, and answers 200 with a token response, as a host that
// meant to take the request would.
type secondHost struct {
	srv  *httptest.Server
	mu   sync.Mutex
	hits []string
}

func newSecondHost(t *testing.T) *secondHost {
	t.Helper()
	h := &secondHost{}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		var names []string
		for name := range r.PostForm {
			names = append(names, name)
		}
		slices.Sort(names)
		h.mu.Lock()
		h.hits = append(h.hits, r.Method+" "+r.URL.Path+" "+strings.Join(names, ","))
		h.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"x","refresh_token":"y","expires_in":3600}`))
	}))
	t.Cleanup(h.srv.Close)
	return h
}

func (h *secondHost) received() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.hits)
}

// redirecting is an address that answers every request with status, a
// redirect to target, and the body of identity's refusal, which a client
// that took the redirect's answer for identity's would read as the end of
// the sign-in.
func redirecting(t *testing.T, status int, target string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", target)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

var redirectStatuses = []int{
	http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
	http.StatusTemporaryRedirect, http.StatusPermanentRedirect,
}

// A token request carries the client secret, and a code and its verifier
// or a refresh token: it is never sent on to where a redirect points, on
// any redirect status, so none of them can reach another host, even if
// IDP_BASE_URL, or something in front of identity, redirects. And the
// redirect's answer is not identity's: whatever its body says, it is a
// failure without a verdict, so a refresh backs off and keeps the session
// rather than ending it, and a sign-in fails.
func TestTokenCallsFollowNoRedirect(t *testing.T) {
	for _, status := range redirectStatuses {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			other := newSecondHost(t)
			e := newEnvNoDB(t)
			e.auth.cfg.IDPBaseURL = redirecting(t, status, other.srv.URL+"/oauth/token")

			_, err := e.auth.callRefresh(context.Background(), strings.Repeat("a", 43)+"=")
			require.Error(t, err)
			assert.NotErrorIs(t, err, errRefreshRejected, "a redirect's body was taken for identity's refusal")
			assert.Contains(t, err.Error(), "redirect")

			_, err = e.auth.exchangeCode(context.Background(), strings.Repeat("b", 43)+"=", "a-verifier")
			require.Error(t, err)
			assert.Contains(t, err.Error(), "redirect")

			login := e.login(nil)
			rec := e.callback(t, login, nil)
			e.assertRedirect(t, rec, "/?error=sign_in_failed")
			e.assertNoSessionCookies(t, rec)

			assert.Empty(t, other.received(), "a token request was sent on to the redirect's target")
		})
	}
}

// Through the middleware: a session about to expire whose refresh is
// answered with a redirect keeps its caller and its cookies, and backs off.
func TestARedirectedRefreshKeepsTheSession(t *testing.T) {
	other := newSecondHost(t)
	e := newEnv(t)
	sub := idptest.NewSub()
	g := e.expiring(sub, 30*time.Second)
	e.auth.cfg.IDPBaseURL = redirecting(t, http.StatusTemporaryRedirect, other.srv.URL+"/oauth/token")

	res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh)))
	require.NotNil(t, res.caller, "the session was ended on a redirect's say-so")
	assert.Equal(t, uuid.MustParse(sub), res.caller.Sub)
	require.NotNil(t, res.cookie(cookieBackoff))
	assert.Nil(t, res.cookie(cookieToken), "the token cookie is kept")
	assert.Nil(t, res.cookie(cookieRefreshToken), "the refresh cookie is kept")
	assert.Empty(t, other.received())
	assert.Zero(t, e.idp.RefreshCalls(), "the refresh token was not spent")
}

// debugLogs sends slog's default logger, at every level, to a buffer for
// the rest of the test.
func debugLogs(t *testing.T) *syncBuffer {
	t.Helper()
	var buf syncBuffer
	keepLoggers(t)
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	return &buf
}

// A sign-in logs nothing secret and no email address, whether it succeeds
// or fails at any step after identity has sent the browser back with a
// code: not the code, the state, the PKCE verifier, the sign-in cookies,
// the client secret, the tokens identity issues or the cookies that hold
// them. Nor do refreshes and bearer requests, whose tokens carry the
// user's email. Every log line is captured, at debug level too.
func TestSignInLogsNoSecretOrEmail(t *testing.T) {
	buf := debugLogs(t)
	other := newSecondHost(t)
	e := newEnv(t)
	var secrets []string
	add := func(values ...string) {
		for _, v := range values {
			secrets = append(secrets, v)
			if u, err := url.QueryUnescape(v); err == nil {
				secrets = append(secrets, u)
			}
		}
	}
	add(e.cfg.IDPClientSecret)
	// signIn signs a new user in, with before's change made first and
	// after's once the callback has answered, which must send the browser
	// to want. A change to the stub goes through its methods, never its
	// fields: a call of an earlier step may still be in its handler.
	signIn := func(name, want string, before, after func()) {
		t.Helper()
		e.idp.SignInAs(idptest.NewSub(), name)
		before()
		login := e.login(url.Values{"returnUrl": {"/tasks"}, "tz": {"Europe/Paris"}})
		for _, c := range login.Result().Cookies() {
			add(c.Value)
		}
		back, err := url.Parse(e.idp.Authorize(t, login.Header().Get("Location")))
		require.NoError(t, err)
		add(back.Query().Get("code"), back.Query().Get("state"))
		req := httptest.NewRequest(http.MethodGet, back.String(), nil)
		for _, c := range browserCookies(login) {
			req.AddCookie(c)
		}
		rec := e.route(req)
		after()
		require.Equal(t, http.StatusTemporaryRedirect, rec.Code, name)
		assert.Equal(t, e.cfg.AppBaseURL+want, rec.Header().Get("Location"), name)
		for _, c := range rec.Result().Cookies() {
			add(c.Value)
			if c.Name == e.auth.cookieName(cookieRefreshToken) && c.MaxAge > 0 {
				add(e.unseal(c.Value))
			}
		}
	}
	nothing := func() {}
	const failed = "/?error=sign_in_failed"

	signIn("ada", "/tasks", nothing, nothing)
	signIn("bea", failed, func() { e.idp.FailToken(http.StatusInternalServerError, "") }, func() { e.idp.FailToken(0, "") })
	signIn("cy", failed, func() { e.idp.FailToken(http.StatusBadRequest, "invalid_grant") }, func() { e.idp.FailToken(0, "") })
	// Identity never answers, and the exchange gives up. lift returns only
	// once the stub has dropped the call, so no handler of this step is
	// still running in the next.
	var lift func()
	signIn("dee", failed, func() {
		e.auth.exchangeTimeout = 50 * time.Millisecond
		lift = e.idp.HoldToken(t)
	}, func() {
		e.auth.exchangeTimeout = exchangeTimeout
		lift()
	})
	signIn("eve", failed, func() { e.idp.SetAudience("ethanswan:other") }, func() { e.idp.SetAudience(idptest.DefaultAudience) })
	base := e.auth.cfg.IDPBaseURL
	signIn("fay", failed, func() {
		e.auth.cfg.IDPBaseURL = redirecting(t, http.StatusTemporaryRedirect, other.srv.URL+"/oauth/token")
	}, func() { e.auth.cfg.IDPBaseURL = base })
	allowed := e.auth.allowed
	signIn("gus", "/?error=not_invited", func() { e.auth.allowed = newAllowlist([]uuid.UUID{uuid.New()}) },
		func() { e.auth.allowed = allowed })
	ensure := e.auth.ensure
	signIn("hal", failed, func() {
		e.auth.ensure = func(context.Context, uuid.UUID, string, string) (uuid.UUID, error) {
			return uuid.Nil, context.DeadlineExceeded
		}
	}, func() { e.auth.ensure = ensure })

	// A refresh that succeeds, and one that fails.
	for _, fail := range []int{0, http.StatusInternalServerError} {
		e.idp.FailToken(fail, "")
		g := e.idp.Grant(idptest.GrantOptions{Sub: idptest.NewSub(), Username: "ivy",
			AccessExp: e.clock.Now().Add(30 * time.Second)})
		add(g.Access, g.Refresh)
		res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh)))
		for _, c := range res.rec.Result().Cookies() {
			add(c.Value)
		}
	}
	e.idp.FailToken(0, "")
	// Bearer requests, accepted and refused.
	good := e.idp.Token(idptest.TokenOptions{Sub: idptest.NewSub(), Username: "jo", Aud: []string{e.idp.Resource},
		Scope: "gray:read", ClientID: "gray-cli"})
	expired := e.idp.Token(idptest.TokenOptions{Sub: idptest.NewSub(), Username: "kim", Aud: []string{e.idp.Resource},
		Scope: "gray:read", ClientID: "gray-cli", Exp: e.clock.Now().Add(-time.Minute)})
	add(good, expired)
	require.NotNil(t, e.serve(bearerRequest(http.MethodGet, good)).caller)
	require.False(t, e.serve(bearerRequest(http.MethodGet, expired)).called)

	logs := strings.Join(buf.lines(), "\n")
	require.Contains(t, logs, "auth: signed in", "the test must have logged a sign-in")
	require.Contains(t, logs, "auth: sign-in failed", "the test must have logged a failed sign-in")
	assert.NotContains(t, logs, "@example.test", "an email address reached the log")
	for _, s := range secrets {
		for _, part := range strings.Split(s, ".") {
			if len(part) >= 16 && strings.Contains(logs, part) {
				t.Errorf("a secret of %d characters reached the log", len(part))
			}
		}
	}
	assert.Empty(t, other.received())
}

// A token whose sub is the nil UUID names nobody, and one with a time
// claim past the year 9999 is not a token identity issues: both are
// refused, on both paths. The last second of 9999 is still a time.
func TestValidateRefusesEdgeClaims(t *testing.T) {
	e := newEnvNoDB(t)
	bearer := []string{idptest.DefaultResource}
	for name, o := range map[string]idptest.TokenOptions{
		"sub the nil UUID":        {Sub: uuid.Nil.String()},
		"exp after the year 9999": {Claims: map[string]any{"exp": latestTime + 1}},
		"exp of 1e19 seconds":     {Claims: map[string]any{"exp": 1e19}},
		"nbf after the year 9999": {Claims: map[string]any{"nbf": latestTime + 1}},
		"iat after the year 9999": {Claims: map[string]any{"iat": latestTime + 1}},
		"exp negative":            {Claims: map[string]any{"exp": -1}},
		"nbf negative":            {Claims: map[string]any{"nbf": -1}},
		"iat negative":            {Claims: map[string]any{"iat": -1}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := e.auth.validateSession(context.Background(), e.idp.Token(o))
			assert.ErrorIs(t, err, errInvalidToken, "session")
			o.Aud = bearer
			_, err = e.auth.validateBearer(context.Background(), e.idp.Token(o))
			assert.ErrorIs(t, err, errInvalidToken, "bearer")
		})
	}
	_, err := e.auth.validateSession(context.Background(), e.idp.Token(idptest.TokenOptions{
		Claims: map[string]any{"exp": latestTime}}))
	assert.NoError(t, err, "an exp at the last second of 9999")
}
