package auth

import (
	"crypto/rand"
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

// The account cookie and tag (api/CLAUDE.md, "Server"): the cookie is set
// and cleared with refresh_token, never apart; the tag names an identity
// user without saying who, and reading it is an HMAC, no database and no
// call to identity.

// accountCookie is the account cookie this server would set for sub.
func (e *testEnv) accountCookie(sub string) *http.Cookie {
	e.t.Helper()
	sealed, ok := e.auth.sealAccount(uuid.MustParse(sub))
	require.True(e.t, ok, "no account cookie key")
	return &http.Cookie{Name: e.auth.cookieName(cookieAccount), Value: sealed}
}

// tagOf is sub's tag under e's secret.
func (e *testEnv) tagOf(sub string) string {
	e.t.Helper()
	tag, ok := e.auth.accountTag(uuid.MustParse(sub))
	require.True(e.t, ok, "no account tag key")
	return tag
}

// tagIn is what AccountTag reads from a request carrying cookies.
func (e *testEnv) tagIn(cookies ...*http.Cookie) string {
	req := httptest.NewRequest(http.MethodGet, testAppBase+"/", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	return e.auth.AccountTag(req)
}

// sameAttributes requires the account cookie to carry refresh_token's
// attributes: the same lifetime, path, flags and prefix.
func sameAttributes(t *testing.T, account, refresh *http.Cookie) {
	t.Helper()
	require.NotNil(t, account, "no account cookie")
	require.NotNil(t, refresh, "no refresh_token cookie")
	assert.Equal(t, refresh.MaxAge, account.MaxAge)
	assert.Equal(t, refresh.Path, account.Path)
	assert.Equal(t, refresh.HttpOnly, account.HttpOnly)
	assert.Equal(t, refresh.Secure, account.Secure)
	assert.Equal(t, refresh.SameSite, account.SameSite)
	assert.Equal(t, refresh.Domain, account.Domain)
	assert.True(t, account.HttpOnly)
	assert.Equal(t, http.SameSiteLaxMode, account.SameSite)
	assert.Equal(t, "/", account.Path)
	assert.Empty(t, account.Domain)
	assert.Equal(t, strings.HasPrefix(refresh.Name, cookieHostPrefix), strings.HasPrefix(account.Name, cookieHostPrefix))
}

// The callback sets the account cookie beside refresh_token, with its
// attributes, holding the signed-in sub's tag.
func TestSignInSetsTheAccountCookie(t *testing.T) {
	for _, c := range []struct {
		name string
		opt  envOption
	}{
		{"https", func(*configT) {}},
		{"plain http", plainHTTP},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, c.opt)
			sub := idptest.NewSub()
			e.idp.SignInAs(sub, "pat")
			rec := e.callback(t, e.login(url.Values{"returnUrl": {"/"}}), nil)
			e.assertRedirect(t, rec, "/")
			account := e.responseCookie(rec, cookieAccount)
			sameAttributes(t, account, e.responseCookie(rec, cookieRefreshToken))
			assert.Equal(t, refreshTokenMaxAge, account.MaxAge)
			assert.Equal(t, e.auth.secureCookies(), account.Secure)
			assert.Equal(t, CookieNames(e.cfg).Account, account.Name)

			assert.Equal(t, e.tagOf(sub), e.tagIn(&http.Cookie{Name: account.Name, Value: account.Value}))
			u, found := e.userRow(sub)
			require.True(t, found)
			for _, who := range []string{sub, strings.ReplaceAll(sub, "-", ""), u.id.String(),
				strings.ReplaceAll(u.id.String(), "-", "")} {
				assert.NotContains(t, account.Value, who, "the cookie says who it is")
			}
		})
	}
}

// A refresh whose new token validates sets the account cookie for the
// token's sub, beside the new refresh_token.
func TestARefreshSetsTheAccountCookie(t *testing.T) {
	e := newEnv(t)
	sub := idptest.NewSub()
	g := e.expiring(sub, 30*time.Second)
	res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh)))
	require.NotNil(t, res.caller, res.why())
	account := res.cookie(cookieAccount)
	sameAttributes(t, account, res.cookie(cookieRefreshToken))
	assert.Equal(t, e.tagOf(sub), e.tagIn(&http.Cookie{Name: account.Name, Value: account.Value}))

	// A session from before the cookie existed gets it at its next
	// refresh; one that has it gets it again, with a new lifetime.
	g = e.expiring(sub, 30*time.Second)
	res = e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh),
		e.accountCookie(sub)))
	require.NotNil(t, res.caller, res.why())
	require.NotNil(t, res.cookie(cookieAccount))
	assert.Equal(t, refreshTokenMaxAge, res.cookie(cookieAccount).MaxAge)
}

// A refresh whose new token fails validation keeps the new refresh token,
// since identity spent the old one, but changes nothing about the account:
// the sub is not known.
func TestARefreshedTokenThatFailsValidationLeavesTheAccountCookie(t *testing.T) {
	e := newEnv(t)
	sub := idptest.NewSub()
	g := e.idp.Grant(idptest.GrantOptions{Sub: sub, Resource: idptest.DefaultResource})
	res := e.serve(sessionRequest(http.MethodGet, e.refreshCookie(g.Refresh), e.accountCookie(sub)))
	assert.Nil(t, res.caller)
	require.NotNil(t, res.cookie(cookieRefreshToken), "the new refresh token is kept")
	assert.Nil(t, res.cookie(cookieAccount), "the account cookie is neither set nor cleared")
}

// A refresh without a verdict backs off and keeps every cookie, the
// account cookie included.
func TestARefreshThatBacksOffLeavesTheAccountCookie(t *testing.T) {
	e := newEnv(t)
	e.idp.FailToken(http.StatusInternalServerError, "")
	sub := idptest.NewSub()
	g := e.expiring(sub, 30*time.Second)
	res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh),
		e.accountCookie(sub)))
	require.NotNil(t, res.cookie(cookieBackoff))
	assert.Nil(t, res.cookie(cookieAccount))
	assert.Nil(t, res.cookie(cookieRefreshToken))
}

// A refusal ends the session, and clears the account cookie with
// refresh_token; so does a refresh cookie this server did not set.
func TestARefusedRefreshClearsTheAccountCookie(t *testing.T) {
	e := newEnv(t)
	e.idp.FailToken(http.StatusBadRequest, "invalid_grant")
	sub := idptest.NewSub()
	g := e.expiring(sub, 30*time.Second)
	res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh),
		e.accountCookie(sub)))
	assert.Nil(t, res.caller)
	assert.Equal(t, -1, maxAge(t, res.cookie(cookieRefreshToken)))
	sameAttributes(t, res.cookie(cookieAccount), res.cookie(cookieRefreshToken))
	assert.Empty(t, res.cookie(cookieAccount).Value)
	assert.Empty(t, res.rec.Header().Values(AccountHeader), "no caller, no account")

	forged := e.serve(sessionRequest(http.MethodGet,
		&http.Cookie{Name: e.auth.cookieName(cookieRefreshToken), Value: "forged.x"}, e.accountCookie(sub)))
	assert.Equal(t, -1, maxAge(t, forged.cookie(cookieRefreshToken)))
	assert.Equal(t, -1, maxAge(t, forged.cookie(cookieAccount)))
}

// AccountTag reads the tag of a cookie this server set, and nothing else.
func TestAccountTag(t *testing.T) {
	e := newEnvNoDB(t)
	sub := idptest.NewSub()
	good := e.accountCookie(sub)
	tag := e.tagOf(sub)
	require.Len(t, tag, accountTagLength)
	require.Regexp(t, `^[A-Za-z0-9_-]{22}$`, tag)
	assert.Equal(t, tag, e.tagIn(good))

	name := good.Name
	value := func(v string) *http.Cookie { return &http.Cookie{Name: name, Value: v} }
	gotTag, code, found := strings.Cut(good.Value, ".")
	require.True(t, found)
	require.Equal(t, tag, gotTag)
	other := e.tagOf(idptest.NewSub())
	flip := func(s string, i int) string {
		b := []byte(s)
		if b[i] == 'A' {
			b[i] = 'B'
		} else {
			b[i] = 'A'
		}
		return string(b)
	}
	codeBytes, err := base64.RawURLEncoding.DecodeString(code)
	require.NoError(t, err)
	codeBytes[0] ^= 1
	for what, c := range map[string]*http.Cookie{
		"no cookie":                  nil,
		"empty":                      value(""),
		"no dot":                     value(tag + code),
		"tag only":                   value(tag),
		"tag and a dot":              value(tag + "."),
		"code only":                  value("." + code),
		"a changed tag":              value(flip(tag, 0) + "." + code),
		"another tag, this code":     value(other + "." + code),
		"a changed code":             value(tag + "." + base64.RawURLEncoding.EncodeToString(codeBytes)),
		"a padded code":              value(tag + "." + base64.URLEncoding.EncodeToString(codeBytes)),
		"a code of another sub":      value(tag + "." + strings.SplitN(e.accountCookie(idptest.NewSub()).Value, ".", 2)[1]),
		"a tag one short":            value(tag[:21] + "." + base64.RawURLEncoding.EncodeToString(mac(e.auth.accountKey, tag[:21]))),
		"a tag one long":             value(tag + "x." + base64.RawURLEncoding.EncodeToString(mac(e.auth.accountKey, tag+"x"))),
		"a tag outside the alphabet": value(tag[:21] + "+." + base64.RawURLEncoding.EncodeToString(mac(e.auth.accountKey, tag[:21]+"+"))),
		"a second dot":               value(tag + "." + code + "." + code),
		"the sub itself":             value(sub),
		"the refresh cookie's name":  {Name: e.auth.cookieName(cookieRefreshToken), Value: good.Value},
		"the unprefixed name":        {Name: cookieAccount, Value: good.Value},
	} {
		if c == nil {
			assert.Empty(t, e.tagIn(), what)
			continue
		}
		assert.Empty(t, e.tagIn(c), what)
	}

	// A MAC'd tag of the wrong length is refused for its length alone,
	// even with a good code: only a 22-character tag is one.
	for _, n := range []int{0, 21, 23, 43} {
		v := strings.Repeat("A", n)
		assert.Empty(t, e.tagIn(value(v+"."+base64.RawURLEncoding.EncodeToString(mac(e.auth.accountKey, v)))), n)
	}
}

// Over plain http the cookie has no prefix, and is read under that name.
func TestAccountTagOverPlainHTTP(t *testing.T) {
	e := newEnvNoDB(t, plainHTTP)
	sub := idptest.NewSub()
	c := e.accountCookie(sub)
	assert.Equal(t, cookieAccount, c.Name)
	assert.Equal(t, e.tagOf(sub), e.tagIn(c))
}

// A tag is stable for a sub, differs between subs, says nothing of the
// sub, and changes with the secret; without a secret there is none.
func TestTagsFollowTheSubAndTheSecret(t *testing.T) {
	e := newEnvNoDB(t)
	subs := []string{idptest.NewSub(), idptest.NewSub(), idptest.NewSub()}
	seen := map[string]bool{}
	for _, sub := range subs {
		tag := e.tagOf(sub)
		assert.Equal(t, tag, e.tagOf(sub), "stable")
		assert.Equal(t, tag, e.tagOf(strings.ToUpper(sub)), "one tag for one uuid, however written")
		assert.False(t, seen[tag], "two subs share a tag")
		seen[tag] = true
		assert.NotContains(t, tag, strings.ReplaceAll(sub, "-", "")[:8])
		assert.NotContains(t, sub, tag)
	}
	assert.Len(t, e.auth.accountKey, 32)
	assert.Len(t, e.auth.tagKey, 32)
	for _, k := range [][]byte{e.auth.refreshKey, e.auth.signInKey, e.auth.tagKey} {
		assert.NotEqual(t, e.auth.accountKey, k, "each purpose has its own key")
	}
	assert.NotEqual(t, e.auth.tagKey, e.auth.refreshKey)
	assert.NotEqual(t, e.auth.tagKey, e.auth.signInKey)

	rotatedCfg := e.cfg
	rotatedCfg.IDPClientSecret = rand.Text()
	rotated := testAuth(rotatedCfg, e.pool, e.clock)
	sealed := e.accountCookie(subs[0])
	req := httptest.NewRequest(http.MethodGet, testAppBase+"/", nil)
	req.AddCookie(sealed)
	assert.Empty(t, rotated.AccountTag(req), "rotating the secret refuses the old cookie")
	rotatedTag, ok := rotated.accountTag(uuid.MustParse(subs[0]))
	require.True(t, ok)
	assert.NotEqual(t, e.tagOf(subs[0]), rotatedTag, "rotating the secret changes every tag")

	noneCfg := e.cfg
	noneCfg.IDPClientSecret = ""
	none := testAuth(noneCfg, e.pool, e.clock)
	_, ok = none.accountTag(uuid.MustParse(subs[0]))
	assert.False(t, ok)
	_, ok = none.sealAccount(uuid.MustParse(subs[0]))
	assert.False(t, ok)
	assert.Empty(t, none.AccountTag(req))
}

// accountHeader is the Gray-Account a response carries; "" for none, and
// never more than one.
func accountHeader(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	values := rec.Header().Values(AccountHeader)
	require.LessOrEqual(t, len(values), 1, "%v", values)
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

// Every response to a cookie caller names its account, an error the
// handler answers included; a request with no caller, and every bearer
// request, never does.
func TestGrayAccountNamesACookieCallersAccount(t *testing.T) {
	e := newEnv(t)
	sub := idptest.NewSub()

	res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(e.idp.SessionToken(sub))))
	require.NotNil(t, res.caller)
	assert.Equal(t, e.tagOf(sub), accountHeader(t, res.rec), "with no account cookie, from the token's sub")
	assert.Empty(t, res.rec.Header().Values("Set-Cookie"), "the header sets no cookie")

	// The handler's error answer keeps the header set before it ran.
	h := e.auth.Middleware(auth404{})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, sessionRequest(http.MethodGet, e.tokenCookie(e.idp.SessionToken(sub))))
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, e.tagOf(sub), accountHeader(t, rec))

	// A refreshed session: the header names the refreshed token's sub.
	g := e.expiring(sub, -time.Minute)
	res = e.serve(sessionRequest(http.MethodGet, e.refreshCookie(g.Refresh)))
	require.NotNil(t, res.caller, res.why())
	assert.Equal(t, e.tagOf(sub), accountHeader(t, res.rec))

	// The header follows the session, not the account cookie: a cookie of
	// another account changes nothing.
	res = e.serve(sessionRequest(http.MethodGet, e.tokenCookie(e.idp.SessionToken(sub)),
		e.accountCookie(idptest.NewSub())))
	assert.Equal(t, e.tagOf(sub), accountHeader(t, res.rec))

	for what, req := range map[string]*http.Request{
		"no cookie":               sessionRequest(http.MethodGet),
		"an account cookie alone": sessionRequest(http.MethodGet, e.accountCookie(sub)),
		"a bad token":             sessionRequest(http.MethodGet, e.tokenCookie("not-a-token"), e.accountCookie(sub)),
		"a bearer caller":         bearerRequest(http.MethodGet, e.idp.BearerToken(sub, "gray:read")),
		"a bearer caller with the cookies": func() *http.Request {
			r := bearerRequest(http.MethodGet, e.idp.BearerToken(sub, "gray:read"))
			r.AddCookie(e.tokenCookie(e.idp.SessionToken(sub)))
			r.AddCookie(e.accountCookie(sub))
			return r
		}(),
		"a refused bearer": bearerRequest(http.MethodGet, "not-a-token"),
	} {
		res := e.serve(req)
		assert.Empty(t, accountHeader(t, res.rec), what)
	}
	// A request Require refuses, 401, has no caller and no header.
	rec = httptest.NewRecorder()
	e.auth.Middleware(Require(auth404{})).ServeHTTP(rec, sessionRequest(http.MethodGet, e.accountCookie(sub)))
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Empty(t, accountHeader(t, rec))
}

// An account without access is signed in, and refused: its own tag is
// sent with the refusal, as with any answer to a signed-in cookie caller,
// since its page holds the account too.
func TestGrayAccountNamesARefusedCallersOwnAccount(t *testing.T) {
	allowed := idptest.NewSub()
	e := newEnv(t, withOwners(allowed))
	outsider := idptest.NewSub()
	res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(e.idp.SessionToken(outsider))))
	assert.Equal(t, http.StatusForbidden, res.rec.Code)
	assert.Equal(t, e.tagOf(outsider), accountHeader(t, res.rec))
	res = e.serve(sessionRequest(http.MethodGet, e.tokenCookie(e.idp.SessionToken(allowed))))
	require.NotNil(t, res.caller)
	assert.Equal(t, e.tagOf(allowed), accountHeader(t, res.rec))
}

func TestWriteChecksThePageAccountBeforeUserLookup(t *testing.T) {
	e := newEnvNoDB(t)
	sub := idptest.NewSub()
	tag := e.tagOf(sub)
	req := sessionRequest(http.MethodPost, e.tokenCookie(e.idp.SessionToken(sub)))
	req.Header.Set(AccountHeader, e.tagOf(idptest.NewSub()))
	res := e.serve(req)
	require.Equal(t, http.StatusConflict, res.rec.Code)
	assert.Equal(t, tag, accountHeader(t, res.rec))
	assert.False(t, res.called)
	assert.Empty(t, res.rec.Result().Cookies())

	// Sign-out likewise protects a newly signed-in account, even if its
	// access cookie has since expired. It needs neither Identity nor a DB.
	req = sessionRequest(http.MethodPost, e.accountCookie(sub))
	req.Header.Set(AccountHeader, e.tagOf(idptest.NewSub()))
	rec := httptest.NewRecorder()
	e.auth.Logout(rec, req)
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, tag, accountHeader(t, rec))
	assert.Empty(t, rec.Result().Cookies())
	req.Header.Set(AccountHeader, tag)
	rec = httptest.NewRecorder()
	e.auth.Logout(rec, req)
	assert.Equal(t, http.StatusNoContent, rec.Code)
	require.NotNil(t, e.responseCookie(rec, cookieRefreshToken))
	assert.Negative(t, e.responseCookie(rec, cookieRefreshToken).MaxAge)
}

// The MCP gate never names an account.
func TestMCPGateSendsNoAccount(t *testing.T) {
	e := newEnvNoDB(t)
	sub := idptest.NewSub()
	req := mcpRequest("Bearer " + e.idp.MCPToken(testMCPResource, sub, "gray:read gray:write"))
	req.AddCookie(e.tokenCookie(e.idp.SessionToken(sub)))
	req.AddCookie(e.accountCookie(sub))
	res := e.serveMCP(req)
	require.NotNil(t, res.claims)
	assert.Empty(t, accountHeader(t, res.rec))
}

// Without a client secret there is no tag: a session still works, with no
// header and no cookie.
func TestNoSecretNoAccount(t *testing.T) {
	e := newEnv(t, func(c *configT) { c.IDPClientSecret = "" })
	sub := idptest.NewSub()
	res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(e.idp.SessionToken(sub))))
	require.NotNil(t, res.caller, res.why())
	assert.Empty(t, accountHeader(t, res.rec))
	assert.Empty(t, res.rec.Header().Values("Set-Cookie"))
}

// auth404 answers every request NOT_FOUND, as a handler that found no row
// does.
type auth404 struct{}

func (auth404) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	httpx.WriteError(w, r, httpx.NotFound())
}
