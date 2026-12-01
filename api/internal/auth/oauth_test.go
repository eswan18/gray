package auth

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/httpx"
)

func (e *testEnv) route(req *http.Request) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	e.auth.Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) login(query url.Values) *httptest.ResponseRecorder {
	return e.route(httptest.NewRequest(http.MethodGet, testAppBase+"/oauth/login?"+query.Encode(), nil))
}

func responseCookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// browserCookies is what a browser would send back after rec: the cookies
// it set that are not expired.
func browserCookies(rec *httptest.ResponseRecorder) []*http.Cookie {
	var out []*http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.MaxAge >= 0 {
			out = append(out, &http.Cookie{Name: c.Name, Value: c.Value})
		}
	}
	return out
}

// callback sends the browser back from identity to /oauth/callback with
// the cookies the login response set.
func (e *testEnv) callback(t *testing.T, loginRec *httptest.ResponseRecorder, edit func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	require.Equal(t, http.StatusTemporaryRedirect, loginRec.Code)
	back := e.idp.Authorize(t, loginRec.Header().Get("Location"))
	require.True(t, strings.HasPrefix(back, testAppBase+"/oauth/callback?"), back)
	req := httptest.NewRequest(http.MethodGet, back, nil)
	for _, c := range browserCookies(loginRec) {
		req.AddCookie(c)
	}
	if edit != nil {
		edit(req)
	}
	return e.route(req)
}

func assertNoSessionCookies(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	assert.Nil(t, responseCookie(rec, cookieToken), "no token cookie")
	assert.Nil(t, responseCookie(rec, cookieRefreshToken), "no refresh_token cookie")
}

func assertRedirect(t *testing.T, rec *httptest.ResponseRecorder, path string) {
	t.Helper()
	assert.Equal(t, http.StatusTemporaryRedirect, rec.Code)
	assert.Equal(t, testAppBase+path, rec.Header().Get("Location"))
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
}

func TestLoginRedirectsToIdentity(t *testing.T) {
	e := newEnvNoDB(t)
	rec := e.login(url.Values{"returnUrl": {"/tasks?view=today"}, "tz": {"America/Chicago"}})
	require.Equal(t, http.StatusTemporaryRedirect, rec.Code)
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))

	loc, err := url.Parse(rec.Header().Get("Location"))
	require.NoError(t, err)
	assert.Equal(t, idptest.DefaultIssuer+"/oauth/authorize", loc.Scheme+"://"+loc.Host+loc.Path,
		"the browser goes to identity's public address")
	q := loc.Query()
	assert.Equal(t, "code", q.Get("response_type"))
	assert.Equal(t, e.cfg.IDPClientID, q.Get("client_id"))
	assert.Equal(t, testAppBase+"/oauth/callback", q.Get("redirect_uri"))
	assert.Equal(t, "openid profile email", q.Get("scope"))
	assert.Equal(t, "S256", q.Get("code_challenge_method"))
	assert.False(t, q.Has("resource"), "no resource parameter")
	assert.NotContains(t, rec.Header().Get("Location"), e.cfg.IDPClientSecret)

	state := responseCookie(rec, cookieState)
	verifier := responseCookie(rec, cookieVerifier)
	ret := responseCookie(rec, cookieReturnURL)
	tz := responseCookie(rec, cookieTimezone)
	for _, c := range []*http.Cookie{state, verifier, ret, tz} {
		require.NotNil(t, c)
		assert.Equal(t, oauthCookieMaxAge, c.MaxAge, c.Name)
		assert.True(t, c.HttpOnly)
		assert.Equal(t, http.SameSiteLaxMode, c.SameSite)
		assert.Equal(t, "/", c.Path)
	}
	assert.Equal(t, q.Get("state"), state.Value)
	assert.Equal(t, idptest.PKCEChallenge(verifier.Value), q.Get("code_challenge"))
	rawState, err := base64.RawURLEncoding.DecodeString(state.Value)
	require.NoError(t, err)
	assert.Len(t, rawState, 32)
	rawVerifier, err := base64.RawURLEncoding.DecodeString(verifier.Value)
	require.NoError(t, err)
	assert.Len(t, rawVerifier, 64)
	assert.Equal(t, "/tasks?view=today", mustUnescape(t, ret.Value))
	assert.Equal(t, "America/Chicago", mustUnescape(t, tz.Value))

	again := e.login(nil)
	assert.NotEqual(t, state.Value, responseCookie(again, cookieState).Value)
	assert.NotEqual(t, verifier.Value, responseCookie(again, cookieVerifier).Value)
}

func mustUnescape(t *testing.T, s string) string {
	t.Helper()
	v, err := url.PathUnescape(s)
	require.NoError(t, err)
	return v
}

func TestLoginReturnURL(t *testing.T) {
	e := newEnvNoDB(t)
	for raw, want := range map[string]string{
		"":                                       "/",
		"/":                                      "/",
		"/tasks":                                 "/tasks",
		"/tasks?x=1&y=2#top":                     "/tasks?x=1&y=2#top",
		"/a:b":                                   "/a:b",
		"https://evil.example/":                  "/",
		"http://gray.test/x":                     "/",
		"//evil.example":                         "/",
		"///evil.example":                        "/",
		"/\\evil.example":                        "/",
		"\\\\evil.example":                       "/",
		"/a\\b":                                  "/",
		"javascript:alert(1)":                    "/",
		"evil.example":                           "/",
		"tasks":                                  "/",
		" /tasks":                                "/",
		"/tasks\r\nSet-Cookie:":                  "/",
		"/tasks\x00":                             "/",
		"/t\tx":                                  "/",
		"/t x":                                   "/",
		"/tâches":                                "/",
		"/%2F%2Fevil.example":                    "/",
		"/" + strings.Repeat("a", maxReturnPath): "/",
	} {
		rec := e.login(url.Values{"returnUrl": {raw}})
		c := responseCookie(rec, cookieReturnURL)
		require.NotNil(t, c, "%q", raw)
		assert.Equal(t, want, mustUnescape(t, c.Value), "%q", raw)
	}
}

func TestLoginTimezoneOfTheWrongShapeIsNotKept(t *testing.T) {
	e := newEnvNoDB(t)
	for _, tz := range []string{"", "Europe/Lon don", "x;y", strings.Repeat("A", 65)} {
		rec := e.login(url.Values{"tz": {tz}})
		c := responseCookie(rec, cookieTimezone)
		require.NotNil(t, c, "%q", tz)
		assert.Equal(t, -1, c.MaxAge, "a stale zone from an earlier sign-in is cleared")
	}
}

func TestLoginWithoutClientCredentialsIs503(t *testing.T) {
	for name, edit := range map[string]func(*configT){
		"no client id":     func(c *configT) { c.IDPClientID = "" },
		"no client secret": func(c *configT) { c.IDPClientSecret = "" },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnvNoDB(t, edit)
			rec := e.login(nil)
			assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
			assert.Equal(t, httpx.CodeUnknown, decodeEnvelope(t, rec).Error.Code)
			assert.Empty(t, rec.Header().Values("Set-Cookie"))
			assert.Empty(t, rec.Header().Get("Location"))
		})
	}
}

func TestSignIn(t *testing.T) {
	for _, production := range []bool{false, true} {
		t.Run(map[bool]string{false: "local", true: "production"}[production], func(t *testing.T) {
			e := newEnv(t, func(c *configT) { c.Production = production })
			sub := idptest.NewSub()
			e.idp.SignInAs(sub, "alice")
			login := e.login(url.Values{"returnUrl": {"/projects/1?tab=open"}, "tz": {"Europe/Paris"}})
			rec := e.callback(t, login, func(r *http.Request) {
				r.AddCookie(&http.Cookie{Name: cookieBackoff, Value: "1"})
			})

			assertRedirect(t, rec, "/projects/1?tab=open")
			tok, ref := responseCookie(rec, cookieToken), responseCookie(rec, cookieRefreshToken)
			require.NotNil(t, tok)
			require.NotNil(t, ref)
			for _, c := range []*http.Cookie{tok, ref} {
				assert.True(t, c.HttpOnly, c.Name)
				assert.Equal(t, http.SameSiteLaxMode, c.SameSite)
				assert.Equal(t, "/", c.Path)
				assert.Empty(t, c.Domain)
				assert.Equal(t, production, c.Secure, "Secure only in production")
			}
			assert.Equal(t, 3600, tok.MaxAge)
			assert.Equal(t, 30*24*60*60, ref.MaxAge)
			for _, name := range []string{cookieState, cookieVerifier, cookieReturnURL, cookieTimezone, cookieBackoff} {
				c := responseCookie(rec, name)
				require.NotNil(t, c, name)
				assert.Equal(t, -1, c.MaxAge, "%s is cleared", name)
			}

			claims, err := e.auth.validateSession(context.Background(), tok.Value)
			require.NoError(t, err)
			assert.Equal(t, uuid.MustParse(sub), claims.sub)
			u, found := e.userRow(sub)
			require.True(t, found)
			assert.Equal(t, "Europe/Paris", u.timezone)
			require.NotNil(t, u.displayName)
			assert.Equal(t, "alice", *u.displayName)

			// The code exchange: confidential client, the PKCE verifier, the
			// same redirect_uri. Identity checked the verifier.
			reqs := e.idp.TokenRequests()
			require.Len(t, reqs, 1)
			assert.Equal(t, "authorization_code", reqs[0].Get("grant_type"))
			assert.Equal(t, testAppBase+"/oauth/callback", reqs[0].Get("redirect_uri"))
			assert.Equal(t, e.cfg.IDPClientSecret, reqs[0].Get("client_secret"))
			assert.Equal(t, responseCookie(login, cookieVerifier).Value, reqs[0].Get("code_verifier"))
			assert.Equal(t, 0, e.idp.UserinfoCalls())

			// The session works.
			res := e.serve(sessionRequest(http.MethodGet, tokenCookie(tok.Value), refreshCookie(ref.Value)))
			require.NotNil(t, res.caller)
			assert.Equal(t, u.id, res.caller.UserID)
		})
	}
}

func TestCallbackRefusesABadState(t *testing.T) {
	cases := map[string]func(r *http.Request){
		"a mismatched state": func(r *http.Request) {
			q := r.URL.Query()
			q.Set("state", q.Get("state")+"x")
			r.URL.RawQuery = q.Encode()
		},
		"no state parameter": func(r *http.Request) {
			q := r.URL.Query()
			q.Del("state")
			r.URL.RawQuery = q.Encode()
		},
		"no state cookie":    func(r *http.Request) { dropCookie(r, cookieState) },
		"no verifier cookie": func(r *http.Request) { dropCookie(r, cookieVerifier) },
		"no code": func(r *http.Request) {
			q := r.URL.Query()
			q.Del("code")
			r.URL.RawQuery = q.Encode()
		},
		"a forged state cookie": func(r *http.Request) {
			dropCookie(r, cookieState)
			r.AddCookie(&http.Cookie{Name: cookieState, Value: "forged"})
		},
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			rec := e.callback(t, e.login(nil), edit)
			assertRedirect(t, rec, "/?error=sign_in_failed")
			assertNoSessionCookies(t, rec)
			assert.Equal(t, 0, e.idp.CodeCalls(), "the code is never exchanged")
			assert.Equal(t, 0, e.userCount())
		})
	}
}

func dropCookie(r *http.Request, name string) {
	cookies := r.Cookies()
	r.Header.Del("Cookie")
	for _, c := range cookies {
		if c.Name != name {
			r.AddCookie(c)
		}
	}
}

func TestCallbackWithAnErrorFromIdentity(t *testing.T) {
	e := newEnv(t)
	login := e.login(nil)
	req := httptest.NewRequest(http.MethodGet, testAppBase+"/oauth/callback?"+url.Values{
		"error":             {"access_denied"},
		"error_description": {"<script>alert(1)</script>"},
		"state":             {responseCookie(login, cookieState).Value},
	}.Encode(), nil)
	for _, c := range browserCookies(login) {
		req.AddCookie(c)
	}
	rec := e.route(req)
	assertRedirect(t, rec, "/?error=sign_in_failed")
	assertNoSessionCookies(t, rec)
	assert.NotContains(t, rec.Header().Get("Location"), "script")
	assert.NotContains(t, rec.Header().Get("Location"), "access_denied")
	assert.Equal(t, 0, e.idp.CodeCalls())
}

func TestCallbackForAUserOffTheAllowlist(t *testing.T) {
	e := newEnv(t, withAllowed(idptest.NewSub()))
	stranger := idptest.NewSub()
	e.idp.SignInAs(stranger, "mallory")
	rec := e.callback(t, e.login(url.Values{"returnUrl": {"/tasks"}}), nil)
	assertRedirect(t, rec, "/?error=not_invited")
	assertNoSessionCookies(t, rec)
	_, found := e.userRow(stranger)
	assert.False(t, found)
	assert.Equal(t, 0, e.userCount())
}

func TestCallbackFailures(t *testing.T) {
	cases := map[string]func(e *testEnv){
		"identity answers 500": func(e *testEnv) { e.idp.FailToken(http.StatusInternalServerError, "") },
		"identity refuses the code": func(e *testEnv) {
			e.idp.FailToken(http.StatusBadRequest, "invalid_grant")
		},
		"the exchange times out": func(e *testEnv) {
			e.auth.exchangeTimeout = 100 * time.Millisecond
			e.idp.DelayToken(2 * time.Second)
		},
		"the token has the wrong audience": func(e *testEnv) { e.idp.Audience = "ethanswan:other" },
		"identity's keys are unreachable":  func(e *testEnv) { e.idp.FailKeys(true) },
		"no client secret":                 func(e *testEnv) { e.auth.cfg.IDPClientSecret = "" },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			assert.Equal(t, 15*time.Second, e.auth.exchangeTimeout, "the production timeout")
			login := e.login(nil)
			setup(e)
			rec := e.callback(t, login, nil)
			assertRedirect(t, rec, "/?error=sign_in_failed")
			assertNoSessionCookies(t, rec)
			assert.Equal(t, 0, e.userCount())
		})
	}
}

func TestCallbackDatabaseFailureSignsNobodyIn(t *testing.T) {
	e := newEnvNoDB(t)
	rec := e.callback(t, e.login(nil), nil)
	assertRedirect(t, rec, "/?error=sign_in_failed")
	assertNoSessionCookies(t, rec)
}

func TestACodeIsExchangedOnce(t *testing.T) {
	e := newEnv(t)
	login := e.login(nil)
	back := e.idp.Authorize(t, login.Header().Get("Location"))
	send := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, back, nil)
		for _, c := range browserCookies(login) {
			req.AddCookie(c)
		}
		return e.route(req)
	}
	require.NotNil(t, responseCookie(send(), cookieToken))
	rec := send()
	assertRedirect(t, rec, "/?error=sign_in_failed")
	assertNoSessionCookies(t, rec)
}

func TestCallbackChecksTheReturnPathAgain(t *testing.T) {
	e := newEnv(t)
	rec := e.callback(t, e.login(url.Values{"returnUrl": {"/tasks"}}), func(r *http.Request) {
		dropCookie(r, cookieReturnURL)
		r.AddCookie(&http.Cookie{Name: cookieReturnURL, Value: url.PathEscape("//evil.example/")})
	})
	assertRedirect(t, rec, "/")
	assert.NotNil(t, responseCookie(rec, cookieToken))
}

func TestCallbackFallsBackToUTC(t *testing.T) {
	e := newEnv(t)
	sub := idptest.NewSub()
	e.idp.SignInAs(sub, "bob")
	rec := e.callback(t, e.login(url.Values{"tz": {"EST"}}), nil)
	require.NotNil(t, responseCookie(rec, cookieToken))
	u, found := e.userRow(sub)
	require.True(t, found)
	assert.Equal(t, "UTC", u.timezone)
}
