package auth

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
)

// setCookieHeader returns the one Set-Cookie header for name.
func setCookieHeader(t *testing.T, rec *httptest.ResponseRecorder, name string) string {
	t.Helper()
	var found []string
	for _, h := range rec.Header().Values("Set-Cookie") {
		if strings.HasPrefix(h, name+"=") {
			found = append(found, h)
		}
	}
	require.Len(t, found, 1, "Set-Cookie for %s in %v", name, rec.Header().Values("Set-Cookie"))
	return found[0]
}

func attributes(h string) map[string]string {
	out := map[string]string{}
	for i, part := range strings.Split(h, ";") {
		if i == 0 {
			continue
		}
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		out[strings.ToLower(k)] = v
	}
	return out
}

// Secure is set in production, and whenever the app is served over https,
// on setting and on clearing alike.
func TestCookieAttributes(t *testing.T) {
	for _, c := range []struct {
		production bool
		base       string
		secure     bool
	}{
		{false, "http://localhost:3000", false},
		{false, "https://staging.gray.test", true},
		{true, "http://localhost:3000", true},
		{true, "https://gray.test", true},
	} {
		e := newEnvNoDB(t, func(cfg *configT) { cfg.Production, cfg.AppBaseURL = c.production, c.base })
		rec := httptest.NewRecorder()
		e.auth.setCookie(rec, cookieToken, "value", 3600)
		e.auth.clearCookie(rec, cookieRefreshToken)
		for _, name := range []string{cookieToken, cookieRefreshToken} {
			attrs := attributes(setCookieHeader(t, rec, e.auth.cookieName(name)))
			assert.Equal(t, "/", attrs["path"])
			assert.Contains(t, attrs, "httponly")
			assert.Equal(t, "Lax", attrs["samesite"])
			assert.NotContains(t, attrs, "domain")
			_, secure := attrs["secure"]
			assert.Equal(t, c.secure, secure, "%s, production %t, %s", name, c.production, c.base)
		}
		assert.Equal(t, "3600", attributes(setCookieHeader(t, rec, e.auth.cookieName(cookieToken)))["max-age"])
		assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	}
}

func TestClearingACookieKeepsItsAttributes(t *testing.T) {
	e := newEnvNoDB(t, func(c *configT) { c.Production = true })
	rec := httptest.NewRecorder()
	e.auth.clearCookie(rec, cookieRefreshToken)
	h := setCookieHeader(t, rec, e.auth.cookieName(cookieRefreshToken))
	assert.True(t, strings.HasPrefix(h, e.auth.cookieName(cookieRefreshToken)+"=;"), h)
	attrs := attributes(h)
	assert.Equal(t, "0", attrs["max-age"], "net/http writes MaxAge -1 as Max-Age=0")
	assert.Equal(t, "/", attrs["path"])
	assert.Contains(t, attrs, "httponly")
	assert.Contains(t, attrs, "secure")
	assert.Equal(t, "Lax", attrs["samesite"])
}

func TestCookieValuesArePercentEncoded(t *testing.T) {
	e := newEnvNoDB(t)
	for _, v := range []string{
		"plain", "a b", `a"b`, "a;b", "a,b", `a\b`, "a%b", "a+b=c/d", "é", "/tasks?x=1&y=2#top", "%zz",
	} {
		rec := httptest.NewRecorder()
		e.auth.setCookie(rec, cookieReturnURL, v, oauthCookieMaxAge)
		h := setCookieHeader(t, rec, e.auth.cookieName(cookieReturnURL))
		raw := strings.TrimPrefix(strings.SplitN(h, ";", 2)[0], e.auth.cookieName(cookieReturnURL)+"=")
		assert.NotContains(t, raw, " ")
		assert.NotContains(t, raw, ";")
		assert.NotContains(t, raw, `"`)
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Cookie", e.auth.cookieName(cookieReturnURL)+"="+raw)
		assert.Equal(t, v, e.auth.cookieValue(req, cookieReturnURL), "round trip of %q", v)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Cookie", e.auth.cookieName(cookieToken)+"=%zz")
	assert.Equal(t, "", e.auth.cookieValue(req, cookieToken), "a value that does not decode is absent")
}

func TestLogoutExpiresTheSessionCookies(t *testing.T) {
	e := newEnvNoDB(t, func(c *configT) { c.Production = true })
	rec := httptest.NewRecorder()
	e.auth.Logout(rec, sessionRequest(http.MethodPost))
	for _, name := range []string{cookieToken, cookieRefreshToken, cookieAccount} {
		assert.True(t, strings.HasPrefix(e.auth.cookieName(name), "__Host-"), "Logout clears the prefixed name")
		attrs := attributes(setCookieHeader(t, rec, e.auth.cookieName(name)))
		assert.Equal(t, "0", attrs["max-age"], name)
		assert.Equal(t, "/", attrs["path"])
		assert.Contains(t, attrs, "httponly")
		assert.Contains(t, attrs, "secure")
	}
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
}

const localBase = "http://localhost:3000"

func plainHTTP(c *configT) { c.AppBaseURL, c.Production = localBase, false }

// allSetCookies runs a whole session's life: sign-in, a request, a
// refresh, a failed refresh's backoff, a refusal and logout, and returns
// every Set-Cookie header it produced.
func allSetCookies(t *testing.T, e *testEnv) []string {
	t.Helper()
	var headers []string
	collect := func(rec *httptest.ResponseRecorder) { headers = append(headers, rec.Header().Values("Set-Cookie")...) }

	sub := idptest.NewSub()
	e.idp.SignInAs(sub, "pat")
	login := e.login(url.Values{"returnUrl": {"/tasks"}, "tz": {"Europe/Paris"}})
	collect(login)
	cb := e.callback(t, login, nil)
	collect(cb)
	tok, ref := e.responseCookie(cb, cookieToken), e.responseCookie(cb, cookieRefreshToken)
	require.NotNil(t, tok, "signed in")
	require.NotNil(t, ref)

	// The session works, then refreshes as it nears expiry.
	res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(tok.Value),
		&http.Cookie{Name: e.auth.cookieName(cookieRefreshToken), Value: ref.Value}))
	require.NotNil(t, res.caller)
	e.clock.Advance(time.Hour - 30*time.Second)
	res = e.serve(sessionRequest(http.MethodGet, e.tokenCookie(tok.Value),
		&http.Cookie{Name: e.auth.cookieName(cookieRefreshToken), Value: ref.Value}))
	require.NotNil(t, res.caller, "refreshed")
	require.NotNil(t, res.cookie(cookieToken))
	collect(res.rec)

	// A failed refresh sets the backoff; a refusal clears the session.
	g := e.expiring(idptest.NewSub(), 30*time.Second)
	e.idp.FailToken(http.StatusInternalServerError, "")
	res = e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh)))
	require.NotNil(t, res.cookie(cookieBackoff))
	collect(res.rec)
	e.idp.FailToken(http.StatusBadRequest, "invalid_grant")
	g = e.expiring(idptest.NewSub(), 30*time.Second)
	res = e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh)))
	require.NotNil(t, res.cookie(cookieRefreshToken))
	collect(res.rec)
	e.idp.FailToken(0, "")

	rec := httptest.NewRecorder()
	e.auth.Logout(rec, sessionRequest(http.MethodPost))
	collect(rec)
	return headers
}

// In any https deployment every cookie is __Host- prefixed, with the
// attributes a browser demands of one; over plain http none is.
func TestCookiesAreHostPrefixedWheneverSecure(t *testing.T) {
	for _, c := range []struct {
		name   string
		opt    envOption
		secure bool
	}{
		{"https", func(*configT) {}, true},
		{"production", func(c *configT) { c.Production = true }, true},
		{"plain http", plainHTTP, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, c.opt)
			headers := allSetCookies(t, e)
			names := map[string]bool{}
			for _, h := range headers {
				name, _, _ := strings.Cut(h, "=")
				names[name] = true
				attrs := attributes(h)
				_, secure := attrs["secure"]
				assert.Equal(t, c.secure, strings.HasPrefix(name, "__Host-"), h)
				assert.Equal(t, c.secure, secure, h)
				assert.Equal(t, "/", attrs["path"], h)
				assert.Contains(t, attrs, "httponly", h)
				assert.Equal(t, "Lax", attrs["samesite"], h)
				assert.NotContains(t, attrs, "domain", h)
			}
			// Every cookie the package has appeared, set or cleared.
			for _, logical := range []string{cookieToken, cookieRefreshToken, cookieAccount, cookieBackoff, cookieState,
				cookieVerifier, cookieReturnURL, cookieTimezone, cookieSignInMAC} {
				assert.True(t, names[wireName(e.cfg, logical)], "%s in %v", logical, names)
			}
		})
	}
}

func TestCookieNames(t *testing.T) {
	https := CookieNames(configT{AppBaseURL: "https://app.graytasks.com"})
	assert.Equal(t, CookieNameSet{
		Token: "__Host-token", RefreshToken: "__Host-refresh_token", Account: "__Host-account",
		RefreshBackoff: "__Host-refresh_backoff",
		State:          "__Host-oauth_state", CodeVerifier: "__Host-oauth_code_verifier", ReturnURL: "__Host-oauth_return_url",
		Timezone: "__Host-tz", SignInCheck: "__Host-oauth_mac",
	}, https)
	assert.Equal(t, "__Host-token", CookieNames(configT{AppBaseURL: localBase, Production: true}).Token)
	plain := CookieNames(configT{AppBaseURL: localBase})
	assert.Equal(t, "token", plain.Token)
	assert.Equal(t, "oauth_mac", plain.SignInCheck)
	assert.Equal(t, "account", plain.Account)
}

// In secure mode a cookie under its unprefixed name, which a sibling
// subdomain could have planted, is never read.
func TestUnprefixedCookiesAreIgnoredWhenSecure(t *testing.T) {
	e := newEnv(t)
	require.True(t, e.auth.secureCookies())
	plain := func(name, value string) *http.Cookie { return &http.Cookie{Name: name, Value: value} }

	t.Run("a session", func(t *testing.T) {
		res := e.serve(sessionRequest(http.MethodGet, plain(cookieToken, e.idp.SessionToken(idptest.NewSub()))))
		assert.True(t, res.called)
		assert.Nil(t, res.caller)
	})
	t.Run("a refresh cookie", func(t *testing.T) {
		g := e.expiring(idptest.NewSub(), -time.Minute)
		before := e.idp.RefreshCalls()
		res := e.serve(sessionRequest(http.MethodGet, plain(cookieRefreshToken, e.refreshCookie(g.Refresh).Value)))
		assert.Nil(t, res.caller)
		assert.Equal(t, before, e.idp.RefreshCalls(), "no refresh attempted")
		assert.Empty(t, res.rec.Header().Values("Set-Cookie"))
	})
	t.Run("a backoff cookie", func(t *testing.T) {
		g := e.expiring(idptest.NewSub(), 30*time.Second)
		before := e.idp.RefreshCalls()
		res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh),
			plain(cookieBackoff, "1")))
		require.NotNil(t, res.caller)
		assert.Equal(t, before+1, e.idp.RefreshCalls(), "a planted backoff does not stop the refresh")
		assert.NotNil(t, res.cookie(cookieToken))
	})
	t.Run("sign-in cookies", func(t *testing.T) {
		before := e.idp.TokenCalls()
		rec := e.callback(t, e.login(nil), func(r *http.Request) {
			// The same cookies, under their unprefixed names.
			cookies := r.Cookies()
			r.Header.Del("Cookie")
			for _, c := range cookies {
				r.AddCookie(plain(strings.TrimPrefix(c.Name, cookieHostPrefix), c.Value))
			}
		})
		e.assertRedirect(t, rec, "/?error=sign_in_failed")
		e.assertNoSessionCookies(t, rec)
		assert.Equal(t, before, e.idp.TokenCalls())
	})
}

// The whole life of a session works over plain http too, with plain
// names.
func TestSignInAndRefreshOverPlainHTTP(t *testing.T) {
	e := newEnv(t, plainHTTP)
	require.False(t, e.auth.secureCookies())
	headers := allSetCookies(t, e)
	for _, h := range headers {
		assert.False(t, strings.HasPrefix(h, "__Host-"), h)
	}
	assert.Equal(t, 3, e.idp.RefreshCalls(), "a refresh, a failure and a refusal")
}
