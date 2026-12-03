package auth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/internal/httpx"
)

type envelope struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func decodeEnvelope(t *testing.T, rec *httptest.ResponseRecorder) envelope {
	t.Helper()
	var env envelope
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env), rec.Body.String())
	return env
}

func TestBearerScopes(t *testing.T) {
	e := newEnv(t)
	sub := idptest.NewSub()
	read := e.idp.BearerToken(sub, "gray:read")
	write := e.idp.BearerToken(sub, "gray:write")
	both := e.idp.BearerToken(sub, "openid gray:read gray:write")

	for _, c := range []struct {
		method, token string
		ok            bool
		scope         string
	}{
		{http.MethodGet, read, true, ""},
		{http.MethodHead, read, true, ""},
		{http.MethodPost, read, false, "gray:write"},
		{http.MethodPatch, read, false, "gray:write"},
		{http.MethodDelete, read, false, "gray:write"},
		{http.MethodPost, write, true, ""},
		{http.MethodPut, write, true, ""},
		{http.MethodGet, write, false, "gray:read"},
		{http.MethodGet, both, true, ""},
		{http.MethodPost, both, true, ""},
	} {
		res := e.serve(bearerRequest(c.method, c.token))
		if c.ok {
			require.NotNil(t, res.caller, "%s %s", c.method, c.token[:10])
			assert.True(t, res.caller.Bearer)
			assert.Equal(t, uuid.MustParse(sub), res.caller.Sub)
			assert.NotEqual(t, uuid.Nil, res.caller.UserID)
			continue
		}
		assert.False(t, res.called, "%s refused", c.method)
		assert.Equal(t, http.StatusForbidden, res.rec.Code)
		assert.Equal(t, httpx.CodeUnauthorized, decodeEnvelope(t, res.rec).Error.Code)
		assert.Equal(t, `Bearer error="insufficient_scope", scope="`+c.scope+`"`,
			res.rec.Header().Get("WWW-Authenticate"))
	}
	u, ok := e.userRow(sub)
	require.True(t, ok)
	res := e.serve(bearerRequest(http.MethodGet, read))
	assert.Equal(t, u.id, res.caller.UserID)
}

func TestBearerScopeRefusalCreatesNoUser(t *testing.T) {
	e := newEnv(t)
	sub := idptest.NewSub()
	res := e.serve(bearerRequest(http.MethodPost, e.idp.BearerToken(sub, "gray:read")))
	assert.Equal(t, http.StatusForbidden, res.rec.Code)
	_, found := e.userRow(sub)
	assert.False(t, found)
}

func TestBearerRefusals(t *testing.T) {
	e := newEnvNoDB(t) // none of these gets as far as the database
	now := e.clock.Now()
	sub := idptest.NewSub()
	res := []string{idptest.DefaultResource}
	scope := "gray:read gray:write"
	tok := func(o idptest.TokenOptions) string {
		o.Sub, o.Scope = sub, scope
		if o.Aud == nil {
			o.Aud = res
		}
		return e.idp.Token(o)
	}
	good := e.idp.BearerToken(sub, scope)
	cases := map[string]string{
		"no token after Bearer":     "Bearer",
		"only a space after Bearer": "Bearer ",
		"expired":                   "Bearer " + tok(idptest.TokenOptions{Exp: now.Add(-time.Second)}),
		"wrong typ":                 "Bearer " + tok(idptest.TokenOptions{Typ: "JWT"}),
		"the session audience":      "Bearer " + e.idp.Token(idptest.TokenOptions{Sub: sub, Scope: scope}),
		"wrong iss":                 "Bearer " + tok(idptest.TokenOptions{Iss: "https://other.test"}),
		"no client_id":              "Bearer " + tok(idptest.TokenOptions{Omit: []string{"client_id"}}),
		"alg HS256":                 "Bearer " + tok(idptest.TokenOptions{Alg: "HS256"}),
		"alg none":                  "Bearer " + tok(idptest.TokenOptions{Alg: "none"}),
		"another scheme":            "Basic " + good,
		"two tokens":                "Bearer " + good + " " + good,
		"a token with a comma":      "Bearer " + good + ",x",
		"scheme run into the token": "Bearer" + good,
		"garbage":                   "Bearer not-a-token",
	}
	noBearerToken := map[string]bool{
		"no token after Bearer":     true,
		"only a space after Bearer": true,
		"another scheme":            true,
		"scheme run into the token": true,
	}
	for name, header := range cases {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, testAppBase+"/api/v1/tasks", nil)
			req.Header.Set("Authorization", header)
			r := e.serve(req)
			assert.False(t, r.called)
			assert.Equal(t, http.StatusUnauthorized, r.rec.Code)
			want := `Bearer error="invalid_token"`
			if noBearerToken[name] {
				// No Bearer token was presented: no error attribute
				// (RFC 6750, section 3.1).
				want = "Bearer"
			}
			assert.Equal(t, want, r.rec.Header().Get("WWW-Authenticate"))
			env := decodeEnvelope(t, r.rec)
			assert.Equal(t, httpx.CodeUnauthorized, env.Error.Code)
			if _, token, found := strings.Cut(header, " "); found && len(token) > 20 {
				assertNoSecrets(t, r.rec.Body.String()+r.rec.Header().Get("WWW-Authenticate"), token)
			}
		})
	}
	t.Run("two Authorization headers", func(t *testing.T) {
		req := bearerRequest(http.MethodGet, good)
		req.Header.Add("Authorization", "Bearer "+good)
		r := e.serve(req)
		assert.Equal(t, http.StatusUnauthorized, r.rec.Code)
		assert.Equal(t, `Bearer error="invalid_token"`, r.rec.Header().Get("WWW-Authenticate"))
	})
}

func TestBearerSchemeIsCaseInsensitive(t *testing.T) {
	e := newEnv(t)
	token := e.idp.BearerToken(idptest.NewSub(), "gray:read")
	for _, scheme := range []string{"bearer", "BEARER", "Bearer"} {
		req := httptest.NewRequest(http.MethodGet, testAppBase+"/api/v1/tasks", nil)
		req.Header.Set("Authorization", scheme+" "+token)
		assert.NotNil(t, e.serve(req).caller, scheme)
	}
}

func TestBearerUnreachableKeysAre503WithRetryAfter(t *testing.T) {
	e := newEnvNoDB(t)
	e.idp.FailKeys(true)
	res := e.serve(bearerRequest(http.MethodGet, e.idp.BearerToken(idptest.NewSub(), "gray:read")))
	assert.False(t, res.called)
	assert.Equal(t, http.StatusServiceUnavailable, res.rec.Code)
	assert.Equal(t, "30", res.rec.Header().Get("Retry-After"))
	assert.Equal(t, httpx.CodeUnknown, decodeEnvelope(t, res.rec).Error.Code)
}

func TestBearerWithoutAPIResourceURLIs503(t *testing.T) {
	e := newEnvNoDB(t, func(c *config.Config) { c.APIResourceURL = "" })
	for _, header := range []string{"Bearer " + e.idp.BearerToken(idptest.NewSub(), "gray:read"), "Bearer", "Basic x"} {
		req := httptest.NewRequest(http.MethodGet, testAppBase+"/api/v1/tasks", nil)
		req.Header.Set("Authorization", header)
		res := e.serve(req)
		assert.False(t, res.called)
		assert.Equal(t, http.StatusServiceUnavailable, res.rec.Code)
		assert.Equal(t, httpx.CodeUnknown, decodeEnvelope(t, res.rec).Error.Code)
	}
	assert.Equal(t, 0, e.idp.KeysCalls())
}

// With any Authorization header, cookies are ignored entirely: a good
// session beside a bad bearer token is refused, not signed in.
func TestBearerRequestsIgnoreCookies(t *testing.T) {
	e := newEnv(t)
	sessionSub, bearerSub := idptest.NewSub(), idptest.NewSub()
	session := e.tokenCookie(e.idp.SessionToken(sessionSub))

	req := bearerRequest(http.MethodGet, "not-a-token")
	req.AddCookie(session)
	res := e.serve(req)
	assert.False(t, res.called)
	assert.Equal(t, http.StatusUnauthorized, res.rec.Code)

	req = bearerRequest(http.MethodGet, e.idp.BearerToken(bearerSub, "gray:read"))
	req.AddCookie(session)
	res = e.serve(req)
	require.NotNil(t, res.caller)
	assert.Equal(t, uuid.MustParse(bearerSub), res.caller.Sub)
	assert.True(t, res.caller.Bearer)

	// Nor does a bearer request refresh anything.
	g := e.idp.Grant(idptest.GrantOptions{AccessExp: e.clock.Now().Add(10 * time.Second)})
	req = bearerRequest(http.MethodGet, e.idp.BearerToken(bearerSub, "gray:read"))
	req.AddCookie(e.tokenCookie(g.Access))
	req.AddCookie(e.refreshCookie(g.Refresh))
	res = e.serve(req)
	require.NotNil(t, res.caller)
	assert.Equal(t, 0, e.idp.RefreshCalls())
	assert.Empty(t, res.rec.Result().Cookies())
}

// A session token is not a bearer token, and a bearer token in the token
// cookie is not a session.
func TestTokensDoNotCrossPaths(t *testing.T) {
	e := newEnv(t)
	sub := idptest.NewSub()

	res := e.serve(bearerRequest(http.MethodGet, e.idp.SessionToken(sub)))
	assert.False(t, res.called)
	assert.Equal(t, http.StatusUnauthorized, res.rec.Code)

	res = e.serve(sessionRequest(http.MethodGet, e.tokenCookie(e.idp.BearerToken(sub, "gray:read gray:write"))))
	assert.True(t, res.called)
	assert.Nil(t, res.caller)

	_, found := e.userRow(sub)
	assert.False(t, found)
}

func TestBearerDatabaseFailureIs500(t *testing.T) {
	e := newEnvNoDB(t)
	res := e.serve(bearerRequest(http.MethodGet, e.idp.BearerToken(idptest.NewSub(), "gray:read")))
	assert.False(t, res.called)
	assert.Equal(t, http.StatusInternalServerError, res.rec.Code)
	assert.Equal(t, httpx.CodeDatabase, decodeEnvelope(t, res.rec).Error.Code)
}

// The test for "this is a bearer request" must be exactly the test
// httpx.CrossSite uses to skip its origin check. If CrossSite skipped the
// check for a request whose cookies this package then used, a page on
// another site could make a signed-in request.
func TestBearerDetectionAgreesWithCrossSite(t *testing.T) {
	e := newEnv(t)
	session := e.tokenCookie(e.idp.SessionToken(idptest.NewSub()))
	crossSite := httpx.CrossSite(testAppBase)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	for name, values := range map[string][]string{
		"absent":               nil,
		"empty":                {""},
		"a space":              {" "},
		"white space":          {" \t "},
		"Bearer":               {"Bearer"},
		"Bearer x":             {"Bearer x"},
		"Basic x":              {"Basic x"},
		"x":                    {"x"},
		"empty then Bearer x":  {"", "Bearer x"},
		"Bearer x then empty":  {"Bearer x", ""},
		"a non-breaking space": {"\U000000A0"},
		"a vertical tab":       {"\v"},
	} {
		t.Run(name, func(t *testing.T) {
			// CrossSite's decision: a POST with a JSON body and no Origin or
			// Sec-Fetch-Site passes only if it skips the origin check.
			post := httptest.NewRequest(http.MethodPost, testAppBase+"/api/v1/tasks", strings.NewReader("{}"))
			post.Header.Set("Content-Type", "application/json")
			for _, v := range values {
				post.Header.Add("Authorization", v)
			}
			rec := httptest.NewRecorder()
			crossSite.ServeHTTP(rec, post)
			skipsOriginCheck := rec.Code != http.StatusForbidden

			// This package's decision: a request with a good session cookie
			// that does not come out signed in by that cookie ignored it.
			get := sessionRequest(http.MethodGet, session)
			for _, v := range values {
				get.Header.Add("Authorization", v)
			}
			res := e.serve(get)
			ignoresCookies := res.caller == nil || res.caller.Bearer

			assert.Equal(t, skipsOriginCheck, ignoresCookies,
				"CrossSite skips the origin check: %t; auth ignores cookies: %t", skipsOriginCheck, ignoresCookies)
			assert.Equal(t, skipsOriginCheck, httpx.HasAuthorization(get))
		})
	}
}
