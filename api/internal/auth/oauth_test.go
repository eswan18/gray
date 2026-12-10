package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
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
	return e.route(httptest.NewRequest(http.MethodGet, e.cfg.AppBaseURL+"/oauth/login?"+query.Encode(), nil))
}

// responseCookie is the response cookie with logical name name, under its
// wire name.
func (e *testEnv) responseCookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == e.auth.cookieName(name) {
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
	require.True(t, strings.HasPrefix(back, e.cfg.AppBaseURL+"/oauth/callback?"), back)
	req := httptest.NewRequest(http.MethodGet, back, nil)
	for _, c := range browserCookies(loginRec) {
		req.AddCookie(c)
	}
	if edit != nil {
		edit(req)
	}
	return e.route(req)
}

func (e *testEnv) assertNoSessionCookies(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	assert.Nil(t, e.responseCookie(rec, cookieToken), "no token cookie")
	assert.Nil(t, e.responseCookie(rec, cookieRefreshToken), "no refresh_token cookie")
}

func (e *testEnv) assertRedirect(t *testing.T, rec *httptest.ResponseRecorder, path string) {
	t.Helper()
	assert.Equal(t, http.StatusTemporaryRedirect, rec.Code)
	assert.Equal(t, e.cfg.AppBaseURL+path, rec.Header().Get("Location"))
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

	state := e.responseCookie(rec, cookieState)
	verifier := e.responseCookie(rec, cookieVerifier)
	ret := e.responseCookie(rec, cookieReturnURL)
	tz := e.responseCookie(rec, cookieTimezone)
	signature := e.responseCookie(rec, cookieSignInMAC)
	for _, c := range []*http.Cookie{state, verifier, ret, tz, signature} {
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
	assert.NotEqual(t, state.Value, e.responseCookie(again, cookieState).Value)
	assert.NotEqual(t, verifier.Value, e.responseCookie(again, cookieVerifier).Value)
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
		c := e.responseCookie(rec, cookieReturnURL)
		require.NotNil(t, c, "%q", raw)
		assert.Equal(t, want, mustUnescape(t, c.Value), "%q", raw)
	}
}

func TestLoginTimezoneOfTheWrongShapeIsNotKept(t *testing.T) {
	e := newEnvNoDB(t)
	for _, tz := range []string{"", "Europe/Lon don", "x;y", strings.Repeat("A", 65)} {
		rec := e.login(url.Values{"tz": {tz}})
		c := e.responseCookie(rec, cookieTimezone)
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
				r.AddCookie(&http.Cookie{Name: e.auth.cookieName(cookieBackoff), Value: "1"})
			})

			e.assertRedirect(t, rec, "/projects/1?tab=open")
			tok, ref := e.responseCookie(rec, cookieToken), e.responseCookie(rec, cookieRefreshToken)
			require.NotNil(t, tok)
			require.NotNil(t, ref)
			for _, c := range []*http.Cookie{tok, ref} {
				assert.True(t, c.HttpOnly, c.Name)
				assert.Equal(t, http.SameSiteLaxMode, c.SameSite)
				assert.Equal(t, "/", c.Path)
				assert.Empty(t, c.Domain)
				assert.True(t, c.Secure, "Secure: the app is served over https")
			}
			assert.Equal(t, 3600, tok.MaxAge)
			assert.Equal(t, 30*24*60*60, ref.MaxAge)
			for _, name := range []string{cookieState, cookieVerifier, cookieReturnURL, cookieTimezone, cookieSignInMAC, cookieBackoff} {
				c := e.responseCookie(rec, name)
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
			require.NotNil(t, u.username, "sign-in stores identity's username")
			assert.Equal(t, "alice", *u.username)

			// The code exchange: confidential client, the PKCE verifier, the
			// same redirect_uri. Identity checked the verifier.
			reqs := e.idp.TokenRequests()
			require.Len(t, reqs, 1)
			assert.Equal(t, "authorization_code", reqs[0].Get("grant_type"))
			assert.Equal(t, testAppBase+"/oauth/callback", reqs[0].Get("redirect_uri"))
			assert.Equal(t, e.cfg.IDPClientSecret, reqs[0].Get("client_secret"))
			assert.Equal(t, e.responseCookie(login, cookieVerifier).Value, reqs[0].Get("code_verifier"))
			assert.Equal(t, 0, e.idp.UserinfoCalls())

			// The session works.
			// The refresh cookie carries its code, and round-trips.
			assert.True(t, strings.HasPrefix(ref.Value, e.unseal(ref.Value)+"."))
			res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(tok.Value),
				&http.Cookie{Name: e.auth.cookieName(cookieRefreshToken), Value: ref.Value}))
			require.NotNil(t, res.caller)
			assert.Equal(t, u.id, res.caller.UserID)
		})
	}
}

func TestCallbackRefusesABadState(t *testing.T) {
	cases := map[string]func(e *testEnv, r *http.Request){
		"a mismatched state": func(e *testEnv, r *http.Request) {
			q := r.URL.Query()
			q.Set("state", q.Get("state")+"x")
			r.URL.RawQuery = q.Encode()
		},
		"no state parameter": func(e *testEnv, r *http.Request) {
			q := r.URL.Query()
			q.Del("state")
			r.URL.RawQuery = q.Encode()
		},
		"no state cookie":    func(e *testEnv, r *http.Request) { dropCookie(r, e.auth.cookieName(cookieState)) },
		"no verifier cookie": func(e *testEnv, r *http.Request) { dropCookie(r, e.auth.cookieName(cookieVerifier)) },
		"no code": func(e *testEnv, r *http.Request) {
			q := r.URL.Query()
			q.Del("code")
			r.URL.RawQuery = q.Encode()
		},
		"a forged state cookie": func(e *testEnv, r *http.Request) {
			dropCookie(r, e.auth.cookieName(cookieState))
			r.AddCookie(&http.Cookie{Name: e.auth.cookieName(cookieState), Value: "forged"})
		},
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			rec := e.callback(t, e.login(nil), func(r *http.Request) { edit(e, r) })
			e.assertRedirect(t, rec, "/?error=sign_in_failed")
			e.assertNoSessionCookies(t, rec)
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
		"state":             {e.responseCookie(login, cookieState).Value},
	}.Encode(), nil)
	for _, c := range browserCookies(login) {
		req.AddCookie(c)
	}
	rec := e.route(req)
	e.assertRedirect(t, rec, "/?error=sign_in_failed")
	e.assertNoSessionCookies(t, rec)
	assert.NotContains(t, rec.Header().Get("Location"), "script")
	assert.NotContains(t, rec.Header().Get("Location"), "access_denied")
	assert.Equal(t, 0, e.idp.CodeCalls())
}

// An account without access is signed in, to ask for access, and sent to
// /?error=not_invited; it gets no Gray user.
func TestCallbackForAnAccountWithoutAccess(t *testing.T) {
	e := newEnv(t, withOwners(idptest.NewSub()))
	stranger := idptest.NewSub()
	e.idp.SignInAs(stranger, "mallory")
	rec := e.callback(t, e.login(url.Values{"returnUrl": {"/tasks"}}), nil)
	e.assertRedirect(t, rec, "/?error=not_invited")
	assert.NotNil(t, e.responseCookie(rec, cookieToken), "the session is kept")
	assert.NotNil(t, e.responseCookie(rec, cookieRefreshToken), "the session is kept")
	assert.NotNil(t, e.responseCookie(rec, cookieAccount))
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
			e.idp.HoldToken(e.t)
		},
		"the token has the wrong audience": func(e *testEnv) { e.idp.SetAudience("ethanswan:other") },
		"identity's keys are unreachable":  func(e *testEnv) { e.idp.FailKeys(true) },
		"no client secret":                 func(e *testEnv) { e.auth.cfg.IDPClientSecret = "" },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			login := e.login(nil)
			setup(e)
			rec := e.callback(t, login, nil)
			e.assertRedirect(t, rec, "/?error=sign_in_failed")
			e.assertNoSessionCookies(t, rec)
			assert.Equal(t, 0, e.userCount())
		})
	}
}

func TestIncompleteSignInPreservesTheExistingSession(t *testing.T) {
	e := newEnv(t)
	previous := browserCookies(e.callback(t, e.login(nil), nil))
	nextSub := idptest.NewSub()
	access := e.idp.SessionToken(nextSub)
	for _, refresh := range []string{"", "malformed"} {
		body, err := json.Marshal(map[string]string{"access_token": access, "refresh_token": refresh})
		require.NoError(t, err)
		e.idp.SetTokenResponse(http.StatusOK, "application/json", body)
		rec := e.callback(t, e.login(nil), func(r *http.Request) {
			for _, c := range previous {
				r.AddCookie(c)
			}
		})
		e.assertRedirect(t, rec, pathSignInFailed)
		e.assertNoSessionCookies(t, rec)
		assert.Nil(t, e.responseCookie(rec, cookieAccount))
		assert.Nil(t, e.responseCookie(rec, cookieBackoff))
		_, found := e.userRow(nextSub)
		assert.False(t, found, "the incomplete callback never provisioned a user")
	}
}

func TestCallbackDatabaseFailureSignsNobodyIn(t *testing.T) {
	e := newEnvNoDB(t)
	rec := e.callback(t, e.login(nil), nil)
	e.assertRedirect(t, rec, "/?error=sign_in_failed")
	e.assertNoSessionCookies(t, rec)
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
	require.NotNil(t, e.responseCookie(send(), cookieToken))
	rec := send()
	e.assertRedirect(t, rec, "/?error=sign_in_failed")
	e.assertNoSessionCookies(t, rec)
}

func TestCallbackFallsBackToUTC(t *testing.T) {
	e := newEnv(t)
	sub := idptest.NewSub()
	e.idp.SignInAs(sub, "bob")
	rec := e.callback(t, e.login(url.Values{"tz": {"EST"}}), nil)
	require.NotNil(t, e.responseCookie(rec, cookieToken))
	u, found := e.userRow(sub)
	require.True(t, found)
	assert.Equal(t, "UTC", u.timezone)
}

// /oauth/login makes no call to identity or the database, however often it
// is called.
func TestLoginMakesNoCall(t *testing.T) {
	e := newEnvNoDB(t)
	for range 200 {
		rec := e.login(url.Values{"returnUrl": {"/x"}, "tz": {"UTC"}})
		require.Equal(t, http.StatusTemporaryRedirect, rec.Code)
		require.NotNil(t, e.responseCookie(rec, cookieSignInMAC))
	}
	assert.Zero(t, e.idp.KeysCalls()+e.idp.TokenCalls()+e.idp.AuthorizeCalls()+e.idp.UserinfoCalls())
}

func setCookie(r *http.Request, name, value string) {
	dropCookie(r, name)
	r.AddCookie(&http.Cookie{Name: name, Value: value})
}

// The callback refuses, before anything else and without a call, sign-in
// cookies that /oauth/login did not set as they are, or that have expired.
func TestCallbackRefusesSignInCookiesItDidNotSet(t *testing.T) {
	other := func(e *testEnv) *Auth {
		c := e.cfg
		c.IDPClientSecret = "another-secret"
		return e.another(c)
	}
	cases := map[string]func(e *testEnv, r *http.Request){
		"no oauth_mac cookie": func(e *testEnv, r *http.Request) { dropCookie(r, e.auth.cookieName(cookieSignInMAC)) },
		"a changed return path": func(e *testEnv, r *http.Request) {
			setCookie(r, e.auth.cookieName(cookieReturnURL), url.PathEscape("/elsewhere"))
		},
		"a return path to elsewhere": func(e *testEnv, r *http.Request) {
			setCookie(r, e.auth.cookieName(cookieReturnURL), url.PathEscape("//evil.example/"))
		},
		"a changed time zone": func(e *testEnv, r *http.Request) { setCookie(r, e.auth.cookieName(cookieTimezone), "Asia/Tokyo") },
		"a removed time zone": func(e *testEnv, r *http.Request) { dropCookie(r, e.auth.cookieName(cookieTimezone)) },
		"a changed verifier": func(e *testEnv, r *http.Request) {
			setCookie(r, e.auth.cookieName(cookieVerifier), strings.Repeat("v", 86))
		},
		"the attacker's own state, in cookie and query": func(e *testEnv, r *http.Request) {
			setCookie(r, e.auth.cookieName(cookieState), "attacker-state")
			q := r.URL.Query()
			q.Set("state", "attacker-state")
			r.URL.RawQuery = q.Encode()
		},
		"a changed expiry": func(e *testEnv, r *http.Request) {
			c, _ := r.Cookie(e.auth.cookieName(cookieSignInMAC))
			_, code, _ := strings.Cut(c.Value, ".")
			setCookie(r, e.auth.cookieName(cookieSignInMAC), "99999999999."+code)
		},
		"signed with another secret": func(e *testEnv, r *http.Request) {
			a := other(e)
			s := signIn{state: e.auth.cookieValue(r, cookieState), verifier: e.auth.cookieValue(r, cookieVerifier),
				returnPath: e.auth.cookieValue(r, cookieReturnURL), timezone: e.auth.cookieValue(r, cookieTimezone)}
			setCookie(r, e.auth.cookieName(cookieSignInMAC), a.signInCode(s, e.clock.Now().Add(time.Minute)))
		},
		"expired": func(e *testEnv, _ *http.Request) { e.clock.Advance(oauthCookieMaxAge * time.Second) },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			login := e.login(url.Values{"returnUrl": {"/tasks"}, "tz": {"Europe/Paris"}})
			rec := e.callback(t, login, func(r *http.Request) { edit(e, r) })
			e.assertRedirect(t, rec, "/?error=sign_in_failed")
			e.assertNoSessionCookies(t, rec)
			assert.Equal(t, 0, e.idp.TokenCalls(), "refused without a call")
			assert.Equal(t, 0, e.userCount())
		})
	}
}

// A code that is not of identity's shape is refused without a call.
func TestCallbackRefusesACodeOfTheWrongShape(t *testing.T) {
	e := newEnv(t)
	for _, code := range []string{"abc", strings.Repeat("A", 44), strings.Repeat("A", 43) + "==",
		strings.Repeat("A", 42) + "=", strings.Repeat("+", 43) + "=", strings.Repeat("A", 4096)} {
		rec := e.callback(t, e.login(nil), func(r *http.Request) {
			q := r.URL.Query()
			q.Set("code", code)
			r.URL.RawQuery = q.Encode()
		})
		e.assertRedirect(t, rec, "/?error=sign_in_failed")
		e.assertNoSessionCookies(t, rec)
	}
	assert.Equal(t, 0, e.idp.TokenCalls())
}

// A flood of made-up callbacks, with the attacker's own state and verifier
// cookies and well-shaped codes, makes no call to identity at all.
func TestAFloodOfMadeUpCallbacksMakesNoCall(t *testing.T) {
	e := newEnvNoDB(t)
	var wg sync.WaitGroup
	for i := range 500 {
		code := strings.Repeat("J", 39) + fmt.Sprintf("%04d", i) + "="
		req := httptest.NewRequest(http.MethodGet, testAppBase+"/oauth/callback?"+url.Values{
			"code": {code}, "state": {"s"}}.Encode(), nil)
		req.AddCookie(&http.Cookie{Name: e.auth.cookieName(cookieState), Value: "s"})
		req.AddCookie(&http.Cookie{Name: e.auth.cookieName(cookieVerifier), Value: strings.Repeat("v", 86)})
		if i%2 == 0 {
			req.AddCookie(&http.Cookie{Name: e.auth.cookieName(cookieSignInMAC), Value: "99999999999.AAAA"})
		}
		wg.Go(func() {
			rec := e.route(req)
			assert.Equal(t, testAppBase+"/?error=sign_in_failed", rec.Header().Get("Location"))
		})
	}
	wg.Wait()
	assert.Equal(t, 0, e.idp.TokenCalls())
	all, share := e.auth.budget.left(kindExchange)
	assert.Equal(t, tokenEndpointBurst, all, "no budget spent")
	assert.Equal(t, callShareBurst, share)
}

// Genuine sign-in cookies from /oauth/login with made-up codes do reach
// identity, but only within the exchange share of the budget; past it the
// callback fails without a call, and refreshes keep their own share.
func TestExchangesDrawOnTheirShareOfTheBudget(t *testing.T) {
	e := newEnv(t)
	share := int(callShareBurst)
	for i := range share + 5 {
		madeUp := strings.Repeat("K", 39) + fmt.Sprintf("%04d", i) + "="
		rec := e.callback(t, e.login(nil), func(r *http.Request) {
			q := r.URL.Query()
			q.Set("code", madeUp)
			r.URL.RawQuery = q.Encode()
		})
		e.assertRedirect(t, rec, "/?error=sign_in_failed")
	}
	assert.Equal(t, share, e.idp.CodeCalls(), "identity was called only within the exchange share")

	// A real sign-in now fails too, without a call, until the budget refills.
	rec := e.callback(t, e.login(nil), nil)
	e.assertRedirect(t, rec, "/?error=sign_in_failed")
	assert.Equal(t, share, e.idp.CodeCalls())
	e.clock.Advance(time.Second)
	rec = e.callback(t, e.login(nil), nil)
	assert.NotNil(t, e.responseCookie(rec, cookieToken), "the share refills")

	// Refreshes were never short of budget.
	g := e.expiring(idptest.NewSub(), 30*time.Second)
	res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh)))
	assert.NotNil(t, res.cookie(cookieToken))
	assert.Equal(t, 1, e.idp.RefreshCalls())
}
