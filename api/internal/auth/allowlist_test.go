package auth

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/httpx"
)

func assertNotInvited(t *testing.T, res result) {
	t.Helper()
	assert.False(t, res.called)
	assert.Equal(t, http.StatusForbidden, res.rec.Code)
	env := decodeEnvelope(t, res.rec)
	assert.Equal(t, httpx.CodeUnauthorized, env.Error.Code)
	assert.Equal(t, "This account has not been invited to Gray yet", env.Error.Message)
}

func TestAllowlistRefusesAnIDOffTheListOnBothPaths(t *testing.T) {
	invited, stranger := idptest.NewSub(), idptest.NewSub()
	e := newEnv(t, withAllowed(invited))

	assertNotInvited(t, e.serve(bearerRequest(http.MethodGet, e.idp.BearerToken(stranger, "gray:read"))))
	assertNotInvited(t, e.serve(sessionRequest(http.MethodGet, tokenCookie(e.idp.SessionToken(stranger)))))

	_, found := e.userRow(stranger)
	assert.False(t, found, "a refused caller gets no user row")
	assert.Equal(t, 0, e.userCount())
}

func TestAllowlistPassesAnIDOnTheList(t *testing.T) {
	a, b := idptest.NewSub(), idptest.NewSub()
	e := newEnv(t, withAllowed(a, b))
	res := e.serve(bearerRequest(http.MethodGet, e.idp.BearerToken(a, "gray:read")))
	require.NotNil(t, res.caller)
	assert.Equal(t, uuid.MustParse(a), res.caller.Sub)
	res = e.serve(sessionRequest(http.MethodGet, tokenCookie(e.idp.SessionToken(b))))
	require.NotNil(t, res.caller)
	assert.Equal(t, uuid.MustParse(b), res.caller.Sub)
}

func TestAllowlistComparesIDsNotSpellings(t *testing.T) {
	sub := idptest.NewSub()
	e := newEnv(t, withAllowed(sub))
	upper := e.idp.BearerToken(toUpper(sub), "gray:read")
	res := e.serve(bearerRequest(http.MethodGet, upper))
	require.NotNil(t, res.caller)
	_, found := e.userRow(sub)
	assert.True(t, found, "the user is stored under the canonical id")
}

func TestAnEmptyAllowlistPassesAnyone(t *testing.T) {
	e := newEnv(t)
	for range 3 {
		res := e.serve(bearerRequest(http.MethodGet, e.idp.BearerToken(idptest.NewSub(), "gray:read")))
		require.NotNil(t, res.caller)
	}
	assert.Equal(t, 3, e.userCount())
}

// The allowlist is checked on every request, before the user cache: a user
// whose mapping is cached is still refused once they are off the list.
func TestACachedMappingDoesNotBypassTheAllowlist(t *testing.T) {
	sub := idptest.NewSub()
	e := newEnv(t, withAllowed(sub))
	bearer := e.idp.BearerToken(sub, "gray:read")
	session := tokenCookie(e.idp.SessionToken(sub))
	require.NotNil(t, e.serve(bearerRequest(http.MethodGet, bearer)).caller)
	require.NotNil(t, e.serve(sessionRequest(http.MethodGet, session)).caller)
	_, cached := e.auth.users.get(uuid.MustParse(sub))
	require.True(t, cached)

	e.auth.allowed = newAllowlist([]uuid.UUID{uuid.New()})
	assertNotInvited(t, e.serve(bearerRequest(http.MethodGet, bearer)))
	assertNotInvited(t, e.serve(sessionRequest(http.MethodGet, session)))
}

func TestAllowlistAllows(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	assert.True(t, newAllowlist(nil).allows(a))
	assert.True(t, newAllowlist([]uuid.UUID{}).allows(a))
	assert.True(t, newAllowlist([]uuid.UUID{a}).allows(a))
	assert.False(t, newAllowlist([]uuid.UUID{a}).allows(b))
	assert.False(t, newAllowlist([]uuid.UUID{a}).allows(uuid.Nil))
}
