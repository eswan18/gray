package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
)

func otherKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	return k
}

func TestValidateSessionAcceptsAGoodToken(t *testing.T) {
	e := newEnvNoDB(t)
	sub := idptest.NewSub()
	c, err := e.auth.validateSession(context.Background(),
		e.idp.Token(idptest.TokenOptions{Sub: sub, Username: "alice"}))
	require.NoError(t, err)
	assert.Equal(t, uuid.MustParse(sub), c.sub)
	assert.Equal(t, "alice", c.username)
}

// sessionAccepted lists variations a session token may have and still pass.
func TestValidateSessionAcceptsVariations(t *testing.T) {
	e := newEnvNoDB(t)
	now := e.clock.Now()
	for name, o := range map[string]idptest.TokenOptions{
		"aud as a string":                      {AudString: idptest.DefaultAudience},
		"aud with another member":              {Aud: []string{"other", idptest.DefaultAudience}},
		"iss with a trailing slash":            {Iss: idptest.DefaultIssuer + "/"},
		"typ application/at+jwt":               {Typ: "application/at+jwt"},
		"typ in upper case":                    {Typ: "AT+JWT"},
		"nbf now":                              {Nbf: now},
		"iat just ahead, within the allowance": {Iat: now.Add(iatAllowance)},
		"no iat":                               {Omit: []string{"iat"}},
		"no username":                          {Omit: []string{"username"}},
		"sub in upper case":                    {Sub: strings.ToUpper(idptest.NewSub())},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := e.auth.validateSession(context.Background(), e.idp.Token(o))
			assert.NoError(t, err)
		})
	}
}

func TestValidateSessionRefuses(t *testing.T) {
	e := newEnvNoDB(t)
	now := e.clock.Now()
	for name, o := range map[string]idptest.TokenOptions{
		"wrong iss":                           {Iss: "https://other-identity.test"},
		"iss with a path":                     {Iss: idptest.DefaultIssuer + "/x"},
		"iss with two trailing slashes":       {Iss: idptest.DefaultIssuer + "//"},
		"no iss":                              {Omit: []string{"iss"}},
		"aud lacking IDP_AUDIENCE":            {Aud: []string{"ethanswan:other"}},
		"aud that is the bearer audience":     {Aud: []string{idptest.DefaultResource}},
		"aud holding both audiences":          {Aud: []string{idptest.DefaultAudience, idptest.DefaultResource}},
		"aud as the bearer string":            {AudString: idptest.DefaultResource},
		"no aud":                              {Omit: []string{"aud"}},
		"aud with a member not a string":      {Claims: map[string]any{"aud": []any{idptest.DefaultAudience, 7}}},
		"aud a number":                        {Claims: map[string]any{"aud": 7}},
		"expired":                             {Exp: now.Add(-time.Second)},
		"expiring this second":                {Exp: now},
		"no exp":                              {Omit: []string{"exp"}},
		"exp a string":                        {Claims: map[string]any{"exp": "9999999999"}},
		"nbf in the future":                   {Nbf: now.Add(time.Second)},
		"nbf a string":                        {Claims: map[string]any{"nbf": "0"}},
		"iat beyond the allowance":            {Iat: now.Add(iatAllowance + time.Second)},
		"iat a string":                        {Claims: map[string]any{"iat": "0"}},
		"alg HS256 signed with the key's PEM": {Alg: "HS256"},
		"alg none":                            {Alg: "none"},
		"alg ES384":                           {Alg: "ES384"},
		"unknown kid":                         {Kid: "no-such-key"},
		"no kid":                              {Omit: []string{"kid"}},
		"signed by another key":               {Key: otherKey(t)},
		"typ JWT":                             {Typ: "JWT"},
		"no typ":                              {Omit: []string{"typ"}},
		"no sub":                              {Omit: []string{"sub"}},
		"sub not a UUID":                      {Sub: "auth0|12345"},
		"sub a braced UUID":                   {Sub: "{" + idptest.NewSub() + "}"},
		"sub a number":                        {Claims: map[string]any{"sub": 12}},
		"sub the nil UUID":                    {Sub: "00000000-0000-0000-0000-000000000000"},
		"exp after the year 9999":             {Claims: map[string]any{"exp": latestTime + 1}},
		"another client's token":              {ClientID: "another-app"},
		"no client_id":                        {Omit: []string{"client_id"}},
		"client_id not a string":              {Claims: map[string]any{"client_id": 7}},
	} {
		t.Run(name, func(t *testing.T) {
			token := e.idp.Token(o)
			_, err := e.auth.validateSession(context.Background(), token)
			require.Error(t, err)
			assert.ErrorIs(t, err, errInvalidToken)
			assert.NotErrorIs(t, err, errKeysUnreachable)
			assertNoSecrets(t, err.Error(), append(strings.Split(token, "."), token)...)
		})
	}
}

// Without IDP_CLIENT_ID there is no browser sign-in, so no session token
// is good, even one naming the empty client.
func TestNoSessionTokenIsGoodWithoutAClientID(t *testing.T) {
	e := newEnvNoDB(t, func(c *configT) { c.IDPClientID = "" })
	for _, o := range []idptest.TokenOptions{{}, {Claims: map[string]any{"client_id": ""}}, {Omit: []string{"client_id"}}} {
		_, err := e.auth.validateSession(context.Background(), e.idp.Token(o))
		assert.ErrorIs(t, err, errInvalidToken)
	}
	_, err := e.auth.validateBearer(context.Background(), e.idp.BearerToken(idptest.NewSub(), "gray:read"))
	assert.NoError(t, err, "the bearer path does not need it")
}

func TestValidateRefusesMalformedTokens(t *testing.T) {
	e := newEnvNoDB(t)
	good := e.idp.SessionToken(idptest.NewSub())
	parts := strings.Split(good, ".")
	for name, token := range map[string]string{
		"empty":             "",
		"one part":          "abc",
		"two parts":         parts[0] + "." + parts[1],
		"four parts":        good + ".x",
		"padded":            parts[0] + "=." + parts[1] + "." + parts[2],
		"signature cut":     parts[0] + "." + parts[1] + "." + parts[2][:10],
		"too long":          good + strings.Repeat("A", maxTokenBytes),
		"header not JSON":   "bm90IGpzb24." + parts[1] + "." + parts[2],
		"with a line break": parts[0] + ".\n" + parts[1] + "." + parts[2],
	} {
		t.Run(name, func(t *testing.T) {
			_, err := e.auth.validateSession(context.Background(), token)
			assert.ErrorIs(t, err, errInvalidToken)
			_, err = e.auth.validateBearer(context.Background(), token)
			assert.ErrorIs(t, err, errInvalidToken)
		})
	}
	assert.Equal(t, 0, e.idp.KeysCalls(), "nothing malformed reaches the key set")
}

func TestValidateBearerAcceptsAGoodToken(t *testing.T) {
	e := newEnvNoDB(t)
	sub := idptest.NewSub()
	c, err := e.auth.validateBearer(context.Background(), e.idp.BearerToken(sub, "gray:read gray:write"))
	require.NoError(t, err)
	assert.Equal(t, uuid.MustParse(sub), c.sub)
	assert.Equal(t, []string{"gray:read", "gray:write"}, c.scopes)
	assert.Equal(t, "gray-cli", c.clientID)

	for name, o := range map[string]idptest.TokenOptions{
		"typ application/at+jwt": {Typ: "application/at+jwt"},
		"aud as a string":        {AudString: idptest.DefaultResource},
		"aud with another":       {Aud: []string{"x", idptest.DefaultResource}},
	} {
		t.Run(name, func(t *testing.T) {
			if o.Aud == nil && o.AudString == "" {
				o.Aud = []string{idptest.DefaultResource}
			}
			_, err := e.auth.validateBearer(context.Background(), e.idp.Token(o))
			assert.NoError(t, err)
		})
	}
}

func TestValidateBearerRefuses(t *testing.T) {
	e := newEnvNoDB(t)
	now := e.clock.Now()
	bearer := []string{idptest.DefaultResource}
	for name, o := range map[string]idptest.TokenOptions{
		"aud that is the session audience": {Aud: []string{idptest.DefaultAudience}},
		"aud a prefix of the resource":     {Aud: []string{idptest.DefaultResource + "/x"}},
		"wrong iss":                        {Aud: bearer, Iss: "https://other-identity.test"},
		"wrong typ":                        {Aud: bearer, Typ: "JWT"},
		"no typ":                           {Aud: bearer, Omit: []string{"typ"}},
		"expired":                          {Aud: bearer, Exp: now.Add(-time.Second)},
		"no exp":                           {Aud: bearer, Omit: []string{"exp"}},
		"no iat":                           {Aud: bearer, Omit: []string{"iat"}},
		"no sub":                           {Aud: bearer, Omit: []string{"sub"}},
		"no client_id":                     {Aud: bearer, Omit: []string{"client_id"}},
		"empty client_id":                  {Aud: bearer, Claims: map[string]any{"client_id": ""}},
		"client_id not a string":           {Aud: bearer, Claims: map[string]any{"client_id": 1}},
		"scope not a string":               {Aud: bearer, Claims: map[string]any{"scope": []string{"gray:read"}}},
		"alg HS256":                        {Aud: bearer, Alg: "HS256"},
		"alg none":                         {Aud: bearer, Alg: "none"},
		"unknown kid":                      {Aud: bearer, Kid: "no-such-key"},
	} {
		t.Run(name, func(t *testing.T) {
			token := e.idp.Token(o)
			_, err := e.auth.validateBearer(context.Background(), token)
			assert.ErrorIs(t, err, errInvalidToken)
			assertNoSecrets(t, err.Error(), append(strings.Split(token, "."), token)...)
		})
	}
}

// A token is valid on one path only: a session token is never a bearer
// token, and a bearer token is never a session token.
func TestTheTwoPathsRefuseEachOthersTokens(t *testing.T) {
	e := newEnvNoDB(t)
	sub := idptest.NewSub()
	_, err := e.auth.validateBearer(context.Background(), e.idp.SessionToken(sub))
	assert.ErrorIs(t, err, errInvalidToken)
	_, err = e.auth.validateSession(context.Background(), e.idp.BearerToken(sub, "gray:read gray:write"))
	assert.ErrorIs(t, err, errInvalidToken)
}

func TestValidateReportsUnreachableKeys(t *testing.T) {
	e := newEnvNoDB(t)
	e.idp.FailKeys(true)
	sub := idptest.NewSub()
	_, err := e.auth.validateSession(context.Background(), e.idp.SessionToken(sub))
	assert.ErrorIs(t, err, errKeysUnreachable)
	_, err = e.auth.validateBearer(context.Background(), e.idp.BearerToken(sub, "gray:read"))
	assert.ErrorIs(t, err, errKeysUnreachable)
	assert.False(t, errors.Is(err, errInvalidToken))
}

func TestIssuerComparison(t *testing.T) {
	for _, c := range []struct {
		configured, token string
		ok                bool
	}{
		{"https://id.test", "https://id.test", true},
		{"https://id.test/", "https://id.test", true},
		{"https://id.test", "https://id.test/", true},
		{"https://id.test/", "https://id.test/", true},
		{"https://id.test", "https://id.test//", false},
		{"https://id.test", "https://ID.test", false},
		{"https://id.test", "http://id.test", false},
		{"https://id.test", "", false},
		{"", "", false},
	} {
		assert.Equal(t, c.ok, issuerMatches(c.configured, c.token), "%q vs %q", c.configured, c.token)
	}
}

func TestUnverifiedExp(t *testing.T) {
	idp := idptest.New(t)
	exp := time.Now().Add(time.Hour).Truncate(time.Second)
	got, ok := unverifiedExp(idp.Token(idptest.TokenOptions{Exp: exp}))
	require.True(t, ok)
	assert.True(t, got.Equal(exp))
	for _, bad := range []string{"", "x", "a.b.c", idp.Token(idptest.TokenOptions{Omit: []string{"exp"}}),
		idp.Token(idptest.TokenOptions{Claims: map[string]any{"exp": "soon"}})} {
		_, ok := unverifiedExp(bad)
		assert.False(t, ok, bad)
	}
}

// A token whose alg is not ES256 is refused by the parser's method
// allowlist before its key is looked for, even one shaped to pass every
// other check before the key function's lookup: typ at+jwt, a kid the key
// set does not hold, and a signature of ES256's 64 bytes. Looking for that
// kid would fetch the key set again, which anyone could cause with tokens
// of any alg; the cooldown since the last fetch is over, so only the
// allowlist stands in the way.
func TestOtherAlgsFetchNoKey(t *testing.T) {
	e := newEnvNoDB(t)
	_, err := e.auth.validateSession(context.Background(), e.idp.SessionToken(idptest.NewSub()))
	require.NoError(t, err)
	before := e.idp.KeysCalls()
	require.Equal(t, 1, before)
	e.clock.Advance(jwksCooldown)

	enc := base64.RawURLEncoding.EncodeToString
	for _, alg := range []string{"HS256", "HS512", "RS256", "ES384", "PS256", "EdDSA", "none"} {
		tok := enc([]byte(`{"alg":"`+alg+`","typ":"at+jwt","kid":"rotated"}`)) + "." + enc([]byte(`{}`)) + "." + enc(make([]byte, 64))
		_, err := e.auth.validateSession(context.Background(), tok)
		assert.ErrorIs(t, err, errInvalidToken, alg)
		_, err = e.auth.validateBearer(context.Background(), tok)
		assert.ErrorIs(t, err, errInvalidToken, alg)
	}
	assert.Equal(t, before, e.idp.KeysCalls(), "a token of another alg made the key set be fetched")

	// The same token with ES256 does reach the key set, so the cooldown is
	// indeed over and the test would see a fetch.
	tok := enc([]byte(`{"alg":"ES256","typ":"at+jwt","kid":"rotated"}`)) + "." + enc([]byte(`{}`)) + "." + enc(make([]byte, 64))
	_, err = e.auth.validateSession(context.Background(), tok)
	assert.Error(t, err)
	assert.Equal(t, before+1, e.idp.KeysCalls())
}
