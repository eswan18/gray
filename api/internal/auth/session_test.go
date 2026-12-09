package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/internal/httpx"
)

type configT = config.Config

func TestAGoodSessionTokenGivesACaller(t *testing.T) {
	e := newEnv(t)
	sub := idptest.NewSub()
	res := e.serve(sessionRequest(http.MethodPost, e.tokenCookie(e.idp.SessionToken(sub))))
	require.NotNil(t, res.caller)
	assert.Equal(t, uuid.MustParse(sub), res.caller.Sub)
	assert.False(t, res.caller.Bearer)
	u, found := e.userRow(sub)
	require.True(t, found)
	assert.Equal(t, u.id, res.caller.UserID)
	assert.Empty(t, res.rec.Header().Values("Set-Cookie"))
}

// Each of these leaves the request anonymous, with no error and no user
// row: the session path is silent.
func TestABadSessionTokenGivesNoCallerAndNoError(t *testing.T) {
	e := newEnv(t)
	now := e.clock.Now()
	for name, o := range map[string]idptest.TokenOptions{
		"wrong iss":                       {Iss: "https://other-identity.test"},
		"aud lacking IDP_AUDIENCE":        {Aud: []string{"ethanswan:other"}},
		"aud that is the bearer audience": {Aud: []string{idptest.DefaultResource}, Scope: "gray:read gray:write"},
		"expired":                         {Exp: now.Add(-time.Second)},
		"alg HS256 with the public key":   {Alg: "HS256"},
		"alg none":                        {Alg: "none"},
		"no sub":                          {Omit: []string{"sub"}},
		"unknown kid":                     {Kid: "no-such-key"},
		"another client's token":          {ClientID: "another-app"},
	} {
		t.Run(name, func(t *testing.T) {
			sub := idptest.NewSub()
			if o.Sub == "" && name != "no sub" {
				o.Sub = sub
			}
			res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(e.idp.Token(o))))
			assert.True(t, res.called)
			assert.Nil(t, res.caller)
			assert.Equal(t, http.StatusNoContent, res.rec.Code)
			assert.Empty(t, res.rec.Header().Values("Set-Cookie"))
			_, found := e.userRow(sub)
			assert.False(t, found)
		})
	}
	assert.Equal(t, 0, e.userCount())
}

func TestNoTokenCookieIsAnonymous(t *testing.T) {
	e := newEnvNoDB(t)
	for _, req := range []*http.Request{
		sessionRequest(http.MethodGet),
		sessionRequest(http.MethodGet, e.tokenCookie("")),
		sessionRequest(http.MethodGet, e.tokenCookie("garbage")),
	} {
		res := e.serve(req)
		assert.True(t, res.called)
		assert.Nil(t, res.caller)
	}
}

func TestSessionUnreachableKeysAreUnavailable(t *testing.T) {
	e := newEnvNoDB(t)
	e.idp.FailKeys(true)
	res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(e.idp.SessionToken(idptest.NewSub()))))
	assert.False(t, res.called)
	assert.Equal(t, http.StatusServiceUnavailable, res.rec.Code)
	assert.Nil(t, res.caller)
}

func TestSessionDatabaseFailureIs500(t *testing.T) {
	e := newEnvNoDB(t)
	res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(e.idp.SessionToken(idptest.NewSub()))))
	assert.False(t, res.called, "never treated as signed out")
	assert.Equal(t, http.StatusInternalServerError, res.rec.Code)
	assert.Equal(t, httpx.CodeDatabase, decodeEnvelope(t, res.rec).Error.Code)
}

func TestRequire(t *testing.T) {
	ok := Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) }))

	rec := httptest.NewRecorder()
	ok.ServeHTTP(rec, sessionRequest(http.MethodGet))
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Equal(t, httpx.CodeUnauthorized, decodeEnvelope(t, rec).Error.Code)
	assert.Empty(t, rec.Header().Get("Location"), "never a redirect")
	assert.Empty(t, rec.Header().Values("WWW-Authenticate"), "no challenge for a cookie request")

	rec = httptest.NewRecorder()
	ok.ServeHTTP(rec, bearerRequest(http.MethodGet, "x"))
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Equal(t, "Bearer", rec.Header().Get("WWW-Authenticate"), "a bearer request is challenged")

	rec = httptest.NewRecorder()
	req := sessionRequest(http.MethodGet)
	ok.ServeHTTP(rec, req.WithContext(withCaller(req.Context(), Caller{UserID: uuid.New(), Sub: uuid.New()})))
	assert.Equal(t, http.StatusTeapot, rec.Code)

	_, found := CallerFrom(sessionRequest(http.MethodGet).Context())
	assert.False(t, found)
}
