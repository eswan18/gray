package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
)

func (e *testEnv) session(t *testing.T, token string) error {
	t.Helper()
	_, err := e.auth.validateSession(context.Background(), token)
	return err
}

func TestKeysAreCachedForTenMinutes(t *testing.T) {
	e := newEnvNoDB(t)
	token := func() string { return e.idp.SessionToken(idptest.NewSub()) }
	require.NoError(t, e.session(t, token()))
	require.NoError(t, e.session(t, token()))
	assert.Equal(t, 1, e.idp.KeysCalls())

	e.clock.Advance(jwksMaxAge - time.Second)
	require.NoError(t, e.session(t, token()))
	assert.Equal(t, 1, e.idp.KeysCalls())

	e.clock.Advance(time.Second)
	require.NoError(t, e.session(t, token()))
	assert.Equal(t, 2, e.idp.KeysCalls(), "keys ten minutes old are fetched again")
}

func TestStaleKeysAreNeverUsed(t *testing.T) {
	e := newEnvNoDB(t)
	require.NoError(t, e.session(t, e.idp.SessionToken(idptest.NewSub())))
	e.idp.FailKeys(true)
	e.clock.Advance(jwksMaxAge)
	err := e.session(t, e.idp.SessionToken(idptest.NewSub()))
	assert.ErrorIs(t, err, errKeysUnreachable)
	assert.Equal(t, 2, e.idp.KeysCalls())

	// Within the failure memory the failure is the answer, with no fetch;
	// the old keys are not used either.
	e.idp.FailKeys(false)
	e.clock.Advance(jwksFailureMemory - time.Second)
	err = e.session(t, e.idp.SessionToken(idptest.NewSub()))
	assert.ErrorIs(t, err, errKeysUnreachable)
	assert.Equal(t, 2, e.idp.KeysCalls())

	e.clock.Advance(time.Second)
	assert.NoError(t, e.session(t, e.idp.SessionToken(idptest.NewSub())))
	assert.Equal(t, 3, e.idp.KeysCalls())
}

// During an outage at identity, many requests make one fetch per failure
// memory, not one each, and the failure is logged once per fetch.
func TestAnOutageCausesOneFetchPerWindow(t *testing.T) {
	var buf bytes.Buffer
	keepLoggers(t)
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))

	assert.Equal(t, 5*time.Second, jwksFailureMemory)
	e := newEnvNoDB(t)
	e.idp.FailKeys(true)
	burst := func() {
		var wg sync.WaitGroup
		for range 25 {
			wg.Go(func() {
				_, err := e.auth.validateBearer(context.Background(), e.idp.BearerToken(idptest.NewSub(), "gray:read"))
				assert.ErrorIs(t, err, errKeysUnreachable)
			})
		}
		wg.Wait()
		for range 25 {
			assert.ErrorIs(t, e.session(t, e.idp.SessionToken(idptest.NewSub())), errKeysUnreachable)
		}
	}
	burst()
	assert.Equal(t, 1, e.idp.KeysCalls(), "50 requests, one fetch")
	e.clock.Advance(jwksFailureMemory)
	burst()
	assert.Equal(t, 2, e.idp.KeysCalls())
	assert.Equal(t, 2, strings.Count(buf.String(), "could not fetch identity's keys"), "logged once per fetch")

	// The same through the middleware: no request logs the outage again.
	buf.Reset()
	for range 10 {
		e.serve(bearerRequest(http.MethodGet, e.idp.BearerToken(idptest.NewSub(), "gray:read")))
		e.serve(sessionRequest(http.MethodGet, e.tokenCookie(e.idp.SessionToken(idptest.NewSub()))))
	}
	assert.Equal(t, 2, e.idp.KeysCalls())
	assert.NotContains(t, buf.String(), "level=ERROR")
}

func TestUnknownKeyIDRefetchesAtMostOncePerCooldown(t *testing.T) {
	e := newEnvNoDB(t)
	require.NoError(t, e.session(t, e.idp.SessionToken(idptest.NewSub())))
	require.Equal(t, 1, e.idp.KeysCalls())

	unknown := func(i int) string {
		return e.idp.Token(idptest.TokenOptions{Kid: fmt.Sprintf("unknown-%d", i)})
	}
	// Within the cooldown of the last fetch: refused without a fetch.
	for i := range 5 {
		assert.ErrorIs(t, e.session(t, unknown(i)), errInvalidToken)
	}
	assert.Equal(t, 1, e.idp.KeysCalls())

	// After it, one fetch; then the cooldown again.
	e.clock.Advance(jwksCooldown)
	for i := range 5 {
		assert.ErrorIs(t, e.session(t, unknown(i)), errInvalidToken)
	}
	assert.Equal(t, 2, e.idp.KeysCalls())
}

func TestARotatedKeyIsFoundAfterTheCooldown(t *testing.T) {
	e := newEnvNoDB(t)
	require.NoError(t, e.session(t, e.idp.SessionToken(idptest.NewSub())))
	e.idp.RotateKey(t, false)
	rotated := e.idp.SessionToken(idptest.NewSub())

	assert.ErrorIs(t, e.session(t, rotated), errInvalidToken, "within the cooldown the new kid is not looked for")
	e.clock.Advance(jwksCooldown)
	assert.NoError(t, e.session(t, rotated))
	assert.Equal(t, 2, e.idp.KeysCalls())
}

func TestARetiredKeyIsRefusedOnceTheKeysAreFetchedAgain(t *testing.T) {
	e := newEnvNoDB(t)
	old := e.idp.SessionToken(idptest.NewSub())
	require.NoError(t, e.session(t, old))
	e.idp.RotateKey(t, true)
	e.clock.Advance(jwksMaxAge)
	assert.ErrorIs(t, e.session(t, old), errInvalidToken)
	assert.NoError(t, e.session(t, e.idp.SessionToken(idptest.NewSub())))
}

func TestConcurrentFetchesAreCollapsed(t *testing.T) {
	e := newEnvNoDB(t)
	e.idp.DelayKeys(200 * time.Millisecond)
	var wg sync.WaitGroup
	errs := make([]error, 20)
	for i := range errs {
		wg.Go(func() { errs[i] = e.session(t, e.idp.SessionToken(idptest.NewSub())) })
	}
	wg.Wait()
	for _, err := range errs {
		assert.NoError(t, err)
	}
	assert.Equal(t, 1, e.idp.KeysCalls())
}

// The stub answers with its keys after 5 s, so a fetch that waited for them
// would have found the token good: unreachable means the fetch gave up at
// its own timeout. No bound on the time taken is needed, and none is safe on
// a loaded machine.
func TestKeyFetchTimesOut(t *testing.T) {
	e := newEnvNoDB(t)
	e.auth.keys.timeout = 100 * time.Millisecond
	e.idp.DelayKeys(5 * time.Second)
	err := e.session(t, e.idp.SessionToken(idptest.NewSub()))
	assert.ErrorIs(t, err, errKeysUnreachable)
}

func TestAWaiterThatGoesAwayDoesNotFailTheFetch(t *testing.T) {
	e := newEnvNoDB(t)
	e.idp.DelayKeys(300 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := e.auth.validateSession(ctx, e.idp.SessionToken(idptest.NewSub()))
	assert.ErrorIs(t, err, errKeysUnreachable)
	// The fetch it started carries on and serves the next request.
	assert.NoError(t, e.session(t, e.idp.SessionToken(idptest.NewSub())))
	assert.Equal(t, 1, e.idp.KeysCalls())
}

func jwkJSON(t *testing.T, e *testEnv, mutate func(map[string]any)) map[string]any {
	t.Helper()
	k := keyDoc(t, e)
	mutate(k)
	return k
}

// keyDoc is the stub's current public key as a JWK.
func keyDoc(t *testing.T, e *testEnv) map[string]any {
	t.Helper()
	resp, err := http.Get(e.idp.URL() + "/.well-known/jwks.json")
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	var doc struct {
		Keys []map[string]any `json:"keys"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&doc))
	require.Len(t, doc.Keys, 1)
	return doc.Keys[0]
}

func serveKeys(t *testing.T, e *testEnv, keys ...map[string]any) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"keys": keys})
	require.NoError(t, err)
	e.idp.SetKeysResponse(http.StatusOK, body)
}

func TestOnlySigningP256KeysAreUsed(t *testing.T) {
	for name, mutate := range map[string]func(map[string]any){
		"use enc":            func(k map[string]any) { k["use"] = "enc" },
		"alg ES384":          func(k map[string]any) { k["alg"] = "ES384" },
		"crv P-384":          func(k map[string]any) { k["crv"] = "P-384" },
		"kty RSA":            func(k map[string]any) { k["kty"] = "RSA" },
		"a private key":      func(k map[string]any) { k["d"] = k["x"] },
		"x too short":        func(k map[string]any) { k["x"] = k["x"].(string)[:20] },
		"x not base64url":    func(k map[string]any) { k["x"] = "!!!" },
		"point not on curve": func(k map[string]any) { k["y"] = k["x"] },
		"kid not a string":   func(k map[string]any) { k["kid"] = 1 },
		"use not a string":   func(k map[string]any) { k["use"] = true },
		"x padded":           func(k map[string]any) { k["x"] = k["x"].(string) + "=" },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnvNoDB(t)
			serveKeys(t, e, jwkJSON(t, e, mutate))
			assert.ErrorIs(t, e.session(t, e.idp.SessionToken(idptest.NewSub())), errInvalidToken)
		})
	}
	t.Run("use and alg absent", func(t *testing.T) {
		e := newEnvNoDB(t)
		serveKeys(t, e, jwkJSON(t, e, func(k map[string]any) { delete(k, "use"); delete(k, "alg") }))
		assert.NoError(t, e.session(t, e.idp.SessionToken(idptest.NewSub())))
	})
	t.Run("beside keys it cannot use", func(t *testing.T) {
		e := newEnvNoDB(t)
		good := keyDoc(t, e)
		rsa := map[string]any{"kty": "RSA", "kid": "rsa-1", "n": "AQAB", "e": "AQAB"}
		serveKeys(t, e, rsa, map[string]any{"kty": "oct", "k": "c2VjcmV0"}, good)
		assert.NoError(t, e.session(t, e.idp.SessionToken(idptest.NewSub())))
	})
}

func TestBadKeySetsAreUnreachable(t *testing.T) {
	cases := map[string]func(e *testEnv){
		"status 404":      func(e *testEnv) { e.idp.SetKeysResponse(http.StatusNotFound, []byte(`{"keys":[]}`)) },
		"not JSON":        func(e *testEnv) { e.idp.SetKeysResponse(http.StatusOK, []byte(`<html>`)) },
		"no keys member":  func(e *testEnv) { e.idp.SetKeysResponse(http.StatusOK, []byte(`{}`)) },
		"keys not a list": func(e *testEnv) { e.idp.SetKeysResponse(http.StatusOK, []byte(`{"keys":{}}`)) },
		"a key not an object": func(e *testEnv) {
			e.idp.SetKeysResponse(http.StatusOK, []byte(`{"keys":["x"]}`))
		},
		"over the size cap": func(e *testEnv) {
			pad := strings.Repeat(" ", jwksMaxBytes)
			e.idp.SetKeysResponse(http.StatusOK, []byte(`{"keys":[]`+pad+`}`))
		},
		"over the key cap": func(e *testEnv) {
			t := e.t
			keys := make([]map[string]any, jwksMaxKeys+1)
			for i := range keys {
				keys[i] = jwkJSON(t, e, func(k map[string]any) { k["kid"] = fmt.Sprintf("k%d", i) })
			}
			keys[0] = keyDoc(t, e)
			serveKeys(t, e, keys...)
		},
		"a kid twice": func(e *testEnv) {
			serveKeys(e.t, e, keyDoc(e.t, e), keyDoc(e.t, e))
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnvNoDB(t)
			setup(e)
			assert.ErrorIs(t, e.session(t, e.idp.SessionToken(idptest.NewSub())), errKeysUnreachable)
		})
	}
}

func TestKeySetAtTheKeyCapIsAccepted(t *testing.T) {
	e := newEnvNoDB(t)
	keys := make([]map[string]any, jwksMaxKeys)
	for i := range keys {
		keys[i] = jwkJSON(t, e, func(k map[string]any) { k["kid"] = fmt.Sprintf("k%d", i) })
	}
	keys[0] = keyDoc(t, e)
	serveKeys(t, e, keys...)
	assert.NoError(t, e.session(t, e.idp.SessionToken(idptest.NewSub())))
}

func TestKeysURL(t *testing.T) {
	assert.Equal(t, "http://id.internal:8080/.well-known/jwks.json", endpoint("http://id.internal:8080", jwksPath))
	assert.Equal(t, "http://id.internal/p/.well-known/jwks.json", endpoint("http://id.internal/p/", jwksPath))
	assert.Equal(t, "http://id.internal/p/oauth/token", endpoint("http://id.internal/p", tokenPath))
}
