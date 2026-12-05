package idptest_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/config"
)

type tokenAnswer struct {
	status int
	body   map[string]any
}

func postToken(t *testing.T, idp *idptest.IDP, form url.Values) tokenAnswer {
	t.Helper()
	resp, err := http.PostForm(idp.URL()+"/oauth/token", form)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	var body map[string]any
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	if len(raw) > 0 {
		require.NoError(t, json.Unmarshal(raw, &body))
	}
	return tokenAnswer{status: resp.StatusCode, body: body}
}

func refreshForm(idp *idptest.IDP, refresh string) url.Values {
	return url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refresh},
		"client_id":     {idp.ClientID},
		"client_secret": {idp.ClientSecret},
	}
}

func TestRefreshTokensAreSingleUseAndReuseRevokesTheSignIn(t *testing.T) {
	idp := idptest.New(t)
	first := idp.Grant(idptest.GrantOptions{})

	a := postToken(t, idp, refreshForm(idp, first.Refresh))
	require.Equal(t, http.StatusOK, a.status)
	second, _ := a.body["refresh_token"].(string)
	require.NotEmpty(t, second)
	assert.NotEqual(t, first.Refresh, second)
	assert.NotEmpty(t, a.body["access_token"])
	assert.EqualValues(t, 3600, a.body["expires_in"])

	// Spending the first again is theft as identity sees it: refused, and
	// the whole sign-in is revoked, so the second is dead too.
	b := postToken(t, idp, refreshForm(idp, first.Refresh))
	assert.Equal(t, http.StatusBadRequest, b.status)
	assert.Equal(t, "invalid_grant", b.body["error"])
	assert.True(t, idp.Revoked(second))
	c := postToken(t, idp, refreshForm(idp, second))
	assert.Equal(t, http.StatusBadRequest, c.status)
	assert.Equal(t, "invalid_grant", c.body["error"])

	assert.Equal(t, 3, idp.RefreshCalls())
	assert.Equal(t, 3, idp.TokenCalls())
}

func TestRefreshKeepsTheAudience(t *testing.T) {
	idp := idptest.New(t)
	g := idp.Grant(idptest.GrantOptions{Resource: idp.Resource})
	a := postToken(t, idp, refreshForm(idp, g.Refresh))
	require.Equal(t, http.StatusOK, a.status)
	claims := payload(t, a.body["access_token"].(string))
	assert.Equal(t, []any{idp.Resource}, claims["aud"])
}

func TestTokenEndpointRequiresClientSecretPost(t *testing.T) {
	idp := idptest.New(t)
	g := idp.Grant(idptest.GrantOptions{})
	form := refreshForm(idp, g.Refresh)
	form.Set("client_secret", "wrong")
	a := postToken(t, idp, form)
	assert.Equal(t, http.StatusUnauthorized, a.status)
	assert.Equal(t, "invalid_client", a.body["error"])
	assert.False(t, idp.Revoked(g.Refresh), "a refused client spends nothing")

	// The same credentials in a Basic header are not client_secret_post.
	req, err := http.NewRequest(http.MethodPost, idp.URL()+"/oauth/token",
		strings.NewReader(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {g.Refresh}}.Encode()))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(idp.ClientID, idp.ClientSecret)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

// authorize runs /oauth/authorize as a browser would and returns the code.
func authorize(t *testing.T, idp *idptest.IDP, challenge string, extra url.Values) string {
	t.Helper()
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {idp.ClientID},
		"redirect_uri":          {"https://gray.test/oauth/callback"},
		"scope":                 {"openid profile email"},
		"state":                 {"state-1"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}
	for k, v := range extra {
		q[k] = v
	}
	back := idp.Authorize(t, idp.Issuer+"/oauth/authorize?"+q.Encode())
	u, err := url.Parse(back)
	require.NoError(t, err)
	assert.Equal(t, "gray.test", u.Host)
	assert.Equal(t, "/oauth/callback", u.Path)
	assert.Equal(t, "state-1", u.Query().Get("state"))
	return u.Query().Get("code")
}

func codeForm(idp *idptest.IDP, code, verifier string) url.Values {
	return url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {"https://gray.test/oauth/callback"},
		"client_id":     {idp.ClientID},
		"client_secret": {idp.ClientSecret},
		"code_verifier": {verifier},
	}
}

func TestCodeGrantChecksThePKCEVerifier(t *testing.T) {
	idp := idptest.New(t)
	verifier := strings.Repeat("v", 64)
	sub := idptest.NewSub()
	idp.SignInAs(sub, "alice")

	code := authorize(t, idp, idptest.PKCEChallenge(verifier), nil)
	a := postToken(t, idp, codeForm(idp, code, strings.Repeat("w", 64)))
	assert.Equal(t, http.StatusBadRequest, a.status)
	assert.Equal(t, "invalid_grant", a.body["error"])
	// The failed attempt spent the code.
	a = postToken(t, idp, codeForm(idp, code, verifier))
	assert.Equal(t, http.StatusBadRequest, a.status)

	code = authorize(t, idp, idptest.PKCEChallenge(verifier), nil)
	a = postToken(t, idp, codeForm(idp, code, verifier))
	require.Equal(t, http.StatusOK, a.status)
	claims := payload(t, a.body["access_token"].(string))
	assert.Equal(t, sub, claims["sub"])
	assert.Equal(t, "alice", claims["username"])
	assert.Equal(t, []any{idp.Audience()}, claims["aud"], "no resource parameter: the client's audience")
	assert.NotEmpty(t, a.body["refresh_token"])

	// A code is single-use.
	a = postToken(t, idp, codeForm(idp, code, verifier))
	assert.Equal(t, http.StatusBadRequest, a.status)

	// With a resource parameter the audience is the resource.
	code = authorize(t, idp, idptest.PKCEChallenge(verifier), url.Values{"resource": {idp.Resource}})
	a = postToken(t, idp, codeForm(idp, code, verifier))
	require.Equal(t, http.StatusOK, a.status)
	assert.Equal(t, []any{idp.Resource}, payload(t, a.body["access_token"].(string))["aud"])

	assert.Equal(t, 3, idp.AuthorizeCalls())
	assert.Equal(t, 5, idp.CodeCalls())
	require.Len(t, idp.AuthorizeRequests(), 3)
	assert.Equal(t, "S256", idp.AuthorizeRequests()[0].Get("code_challenge_method"))
}

func TestCodeGrantChecksTheRedirectURI(t *testing.T) {
	idp := idptest.New(t)
	verifier := strings.Repeat("v", 64)
	code := authorize(t, idp, idptest.PKCEChallenge(verifier), nil)
	form := codeForm(idp, code, verifier)
	form.Set("redirect_uri", "https://evil.test/oauth/callback")
	a := postToken(t, idp, form)
	assert.Equal(t, http.StatusBadRequest, a.status)
}

func TestAuthorizeRefusesPlainPKCE(t *testing.T) {
	idp := idptest.New(t)
	q := url.Values{
		"response_type": {"code"}, "client_id": {idp.ClientID},
		"redirect_uri": {"https://gray.test/oauth/callback"}, "state": {"s"},
		"code_challenge": {"abc"}, "code_challenge_method": {"plain"},
	}
	resp, err := http.Get(idp.URL() + "/oauth/authorize?" + q.Encode())
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func payload(t *testing.T, token string) map[string]any {
	t.Helper()
	parts := strings.Split(token, ".")
	require.Len(t, parts, 3)
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err)
	var claims map[string]any
	require.NoError(t, json.Unmarshal(raw, &claims))
	return claims
}

func header(t *testing.T, token string) map[string]any {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[0])
	require.NoError(t, err)
	var h map[string]any
	require.NoError(t, json.Unmarshal(raw, &h))
	return h
}

// keySet fetches the published keys.
func keySet(t *testing.T, idp *idptest.IDP) []map[string]any {
	t.Helper()
	resp, err := http.Get(idp.URL() + "/.well-known/jwks.json")
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var doc struct {
		Keys []map[string]any `json:"keys"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&doc))
	return doc.Keys
}

func TestMintedTokensVerifyAgainstThePublishedKey(t *testing.T) {
	idp := idptest.New(t)
	token := idp.SessionToken(idptest.NewSub())
	h := header(t, token)
	assert.Equal(t, "ES256", h["alg"])
	assert.Equal(t, "at+jwt", h["typ"])
	assert.Equal(t, idp.KeyID(), h["kid"])

	keys := keySet(t, idp)
	require.Len(t, keys, 1)
	assert.Equal(t, idp.KeyID(), keys[0]["kid"])
	assert.True(t, verifies(t, keys[0], token))

	// Userinfo accepts it.
	req, err := http.NewRequest(http.MethodGet, idp.URL()+"/oauth/userinfo", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, 1, idp.UserinfoCalls())

	// A key rotated in is published beside the old; retired, the old goes.
	kid2 := idp.RotateKey(t, false)
	assert.Len(t, keySet(t, idp), 2)
	assert.Equal(t, kid2, header(t, idp.SessionToken(idptest.NewSub()))["kid"])
	idp.RotateKey(t, true)
	assert.Len(t, keySet(t, idp), 1)
}

func verifies(t *testing.T, jwk map[string]any, token string) bool {
	t.Helper()
	x, err := base64.RawURLEncoding.DecodeString(jwk["x"].(string))
	require.NoError(t, err)
	y, err := base64.RawURLEncoding.DecodeString(jwk["y"].(string))
	require.NoError(t, err)
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, x...), y...))
	require.NoError(t, err)
	parts := strings.Split(token, ".")
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	require.NoError(t, err)
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	return ecdsa.Verify(pub, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:]))
}

func TestTokenOptions(t *testing.T) {
	idp := idptest.New(t)
	tok := idp.Token(idptest.TokenOptions{Omit: []string{"sub", "kid"}, Typ: "JWT", AudString: "x",
		Claims: map[string]any{"extra": 1}})
	assert.NotContains(t, payload(t, tok), "sub")
	assert.NotContains(t, header(t, tok), "kid")
	assert.Equal(t, "JWT", header(t, tok)["typ"])
	assert.Equal(t, "x", payload(t, tok)["aud"])
	assert.EqualValues(t, 1, payload(t, tok)["extra"])

	none := idp.Token(idptest.TokenOptions{Alg: "none"})
	assert.True(t, strings.HasSuffix(none, "."), "alg none has an empty signature")
	hs := idp.Token(idptest.TokenOptions{Alg: "HS256"})
	assert.Equal(t, "HS256", header(t, hs)["alg"])
	assert.Contains(t, string(idp.PublicKeyPEM()), "PUBLIC KEY")

	bearer := idp.BearerToken(idptest.NewSub(), "gray:read")
	assert.Equal(t, []any{idp.Resource}, payload(t, bearer)["aud"])
	assert.Equal(t, "gray:read", payload(t, bearer)["scope"])
	assert.Equal(t, "gray-cli", payload(t, bearer)["client_id"])
}

func TestFailureKnobs(t *testing.T) {
	idp := idptest.New(t)
	idp.FailKeys(true)
	resp, err := http.Get(idp.URL() + "/.well-known/jwks.json")
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	idp.FailKeys(false)
	assert.Len(t, keySet(t, idp), 1)
	assert.Equal(t, 2, idp.KeysCalls())

	idp.FailToken(http.StatusServiceUnavailable, "temporarily_unavailable")
	g := idp.Grant(idptest.GrantOptions{})
	a := postToken(t, idp, refreshForm(idp, g.Refresh))
	assert.Equal(t, http.StatusServiceUnavailable, a.status)
	assert.Equal(t, "temporarily_unavailable", a.body["error"])
	idp.FailToken(0, "")
	a = postToken(t, idp, refreshForm(idp, g.Refresh))
	assert.Equal(t, http.StatusOK, a.status, "a failed call spent nothing")
}

// A held token call is never answered: its client's own timeout ends it,
// and the stub drops it, having spent nothing. lift returns only once the
// held call has gone from its handler, and then the endpoint answers again.
func TestHoldToken(t *testing.T) {
	idp := idptest.New(t)
	g := idp.Grant(idptest.GrantOptions{})
	lift := idp.HoldToken(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan error, 1)
	go func() {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, idp.URL()+"/oauth/token",
			strings.NewReader(refreshForm(idp, g.Refresh).Encode()))
		if err == nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			var resp *http.Response
			if resp, err = http.DefaultClient.Do(req); err == nil {
				_ = resp.Body.Close()
			}
		}
		ended <- err
	}()
	// A call is counted as it joins the hold.
	require.Eventually(t, func() bool { return idp.RefreshCalls() == 1 }, 10*time.Second, time.Millisecond)
	assert.Len(t, keySet(t, idp), 1, "the key endpoint is not held")
	cancel()
	require.ErrorIs(t, <-ended, context.Canceled)
	lift()

	a := postToken(t, idp, refreshForm(idp, g.Refresh))
	assert.Equal(t, http.StatusOK, a.status, "the held call spent nothing")
	assert.False(t, idp.Revoked(g.Refresh))
	assert.Equal(t, 2, idp.RefreshCalls())
}

// SetAudience changes the audience of what the stub issues from then on: a
// code, the token it is exchanged for, a minted token, a Grant, and what
// Configure gives the server. A code granted before keeps its audience.
func TestSetAudience(t *testing.T) {
	idp := idptest.New(t)
	assert.Equal(t, idptest.DefaultAudience, idp.Audience())
	verifier := strings.Repeat("v", 64)
	earlier := authorize(t, idp, idptest.PKCEChallenge(verifier), nil)

	idp.SetAudience("ethanswan:other")
	other := []any{"ethanswan:other"}
	assert.Equal(t, "ethanswan:other", idp.Audience())
	var cfg config.Config
	idp.Configure(&cfg)
	assert.Equal(t, "ethanswan:other", cfg.IDPAudience)
	assert.Equal(t, other, payload(t, idp.Token(idptest.TokenOptions{}))["aud"])
	assert.Equal(t, other, payload(t, idp.Grant(idptest.GrantOptions{}).Access)["aud"])
	a := postToken(t, idp, codeForm(idp, authorize(t, idp, idptest.PKCEChallenge(verifier), nil), verifier))
	require.Equal(t, http.StatusOK, a.status)
	assert.Equal(t, other, payload(t, a.body["access_token"].(string))["aud"])

	a = postToken(t, idp, codeForm(idp, earlier, verifier))
	require.Equal(t, http.StatusOK, a.status)
	assert.Equal(t, []any{idptest.DefaultAudience}, payload(t, a.body["access_token"].(string))["aud"])
}

func TestConfigure(t *testing.T) {
	idp := idptest.New(t)
	var cfg config.Config
	idp.Configure(&cfg)
	assert.Equal(t, idp.URL(), cfg.IDPBaseURL)
	assert.Equal(t, idptest.DefaultIssuer, cfg.IDPPublicURL)
	assert.Equal(t, idptest.DefaultAudience, cfg.IDPAudience)
	assert.Equal(t, idptest.DefaultResource, cfg.APIResourceURL)
	assert.Equal(t, idptest.DefaultClientID, cfg.IDPClientID)
	assert.Equal(t, idptest.DefaultClientSecret, cfg.IDPClientSecret)
}

// A code or refresh token is good only for the client it was issued to, as
// at identity; refused, it is not spent.
func TestGrantsAreBoundToTheirClient(t *testing.T) {
	idp := idptest.New(t)
	idp.AddClient("other-client", "other-secret")

	g := idp.Grant(idptest.GrantOptions{})
	form := refreshForm(idp, g.Refresh)
	form.Set("client_id", "other-client")
	form.Set("client_secret", "other-secret")
	a := postToken(t, idp, form)
	assert.Equal(t, http.StatusBadRequest, a.status)
	assert.Equal(t, "invalid_grant", a.body["error"])
	a = postToken(t, idp, refreshForm(idp, g.Refresh))
	assert.Equal(t, http.StatusOK, a.status, "the refused attempt did not spend it")

	verifier := strings.Repeat("v", 64)
	code := authorize(t, idp, idptest.PKCEChallenge(verifier), nil)
	form = codeForm(idp, code, verifier)
	form.Set("client_id", "other-client")
	form.Set("client_secret", "other-secret")
	a = postToken(t, idp, form)
	assert.Equal(t, http.StatusBadRequest, a.status)
	assert.Equal(t, "invalid_grant", a.body["error"])

	// A grant made for the other client works for it, and carries its id.
	g = idp.Grant(idptest.GrantOptions{ClientID: "other-client"})
	assert.Equal(t, "other-client", payload(t, g.Access)["client_id"])
	form = refreshForm(idp, g.Refresh)
	form.Set("client_id", "other-client")
	form.Set("client_secret", "other-secret")
	a = postToken(t, idp, form)
	require.Equal(t, http.StatusOK, a.status)
	assert.Equal(t, "other-client", payload(t, a.body["access_token"].(string))["client_id"])
}

// Refresh tokens and codes have identity's shape: 32 random bytes in padded
// base64url.
func TestRefreshTokensHaveIdentitysShape(t *testing.T) {
	idp := idptest.New(t)
	g := idp.Grant(idptest.GrantOptions{})
	assert.Regexp(t, `^[A-Za-z0-9_-]{43}=$`, g.Refresh)
	a := postToken(t, idp, refreshForm(idp, g.Refresh))
	require.Equal(t, http.StatusOK, a.status)
	assert.Regexp(t, `^[A-Za-z0-9_-]{43}=$`, a.body["refresh_token"])
}

// The command-line client's sign-in, as a public client: a loopback
// redirect URI on any port, S256 PKCE, and no secret.
const publicClient = "gray-cli"

func publicAuthorize(t *testing.T, idp *idptest.IDP, challenge, redirectURI string) *http.Response {
	t.Helper()
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {publicClient},
		"redirect_uri":          {redirectURI},
		"scope":                 {"gray:read gray:write"},
		"state":                 {"state-2"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"resource":              {idp.Resource},
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(idp.URL() + "/oauth/authorize?" + q.Encode())
	require.NoError(t, err)
	_ = resp.Body.Close()
	return resp
}

func publicCodeForm(code, verifier, redirectURI string) url.Values {
	return url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {publicClient},
		"code_verifier": {verifier},
	}
}

func TestPublicClientSignIn(t *testing.T) {
	idp := idptest.New(t)
	idp.AddPublicClient(publicClient)
	verifier := strings.Repeat("p", 43)
	const redirectURI = "http://127.0.0.1:49152/callback"

	resp := publicAuthorize(t, idp, idptest.PKCEChallenge(verifier), redirectURI)
	require.Equal(t, http.StatusFound, resp.StatusCode)
	back, err := url.Parse(resp.Header.Get("Location"))
	require.NoError(t, err)
	assert.Equal(t, "127.0.0.1:49152", back.Host)
	assert.Equal(t, "/callback", back.Path)
	assert.Equal(t, "state-2", back.Query().Get("state"))

	a := postToken(t, idp, publicCodeForm(back.Query().Get("code"), verifier, redirectURI))
	require.Equal(t, http.StatusOK, a.status)
	assert.Equal(t, "Bearer", a.body["token_type"])
	assert.Equal(t, "gray:read gray:write", a.body["scope"])
	assert.NotEmpty(t, a.body["refresh_token"])
	claims := payload(t, a.body["access_token"].(string))
	assert.Equal(t, []any{idp.Resource}, claims["aud"])
	assert.Equal(t, publicClient, claims["client_id"])
	assert.Equal(t, 1, idp.CodeCalls())

	// A loopback redirect on another port is the same registration; one on
	// another host or path is not, and identity shows an error page rather
	// than redirecting there.
	resp = publicAuthorize(t, idp, idptest.PKCEChallenge(verifier), "http://127.0.0.1:50000/callback")
	assert.Equal(t, http.StatusFound, resp.StatusCode)
	for _, bad := range []string{
		"http://localhost:49152/callback",
		"http://127.0.0.1:49152/other",
		"https://127.0.0.1:49152/callback",
		"http://127.0.0.1/callback?x=1",
		"http://evil.test:49152/callback",
	} {
		resp = publicAuthorize(t, idp, idptest.PKCEChallenge(verifier), bad)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, bad)
	}
}

func TestPublicClientMustNotSendASecret(t *testing.T) {
	idp := idptest.New(t)
	idp.AddPublicClient(publicClient)
	verifier := strings.Repeat("p", 43)
	const redirectURI = "http://127.0.0.1:49152/callback"

	code := func() string {
		resp := publicAuthorize(t, idp, idptest.PKCEChallenge(verifier), redirectURI)
		require.Equal(t, http.StatusFound, resp.StatusCode)
		back, err := url.Parse(resp.Header.Get("Location"))
		require.NoError(t, err)
		return back.Query().Get("code")
	}

	// A client_secret field, even an empty one.
	for _, secret := range []string{"anything", ""} {
		form := publicCodeForm(code(), verifier, redirectURI)
		form["client_secret"] = []string{secret}
		a := postToken(t, idp, form)
		assert.Equal(t, http.StatusUnauthorized, a.status, "secret %q", secret)
		assert.Equal(t, "invalid_client", a.body["error"])
	}

	// Basic authentication.
	req, err := http.NewRequest(http.MethodPost, idp.URL()+"/oauth/token",
		strings.NewReader(publicCodeForm(code(), verifier, redirectURI).Encode()))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(publicClient, "")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	// Refused, the code was not spent: the same code still works without
	// a secret.
	c := code()
	form := publicCodeForm(c, verifier, redirectURI)
	form.Set("client_secret", "x")
	assert.Equal(t, http.StatusUnauthorized, postToken(t, idp, form).status)
	assert.Equal(t, http.StatusOK, postToken(t, idp, publicCodeForm(c, verifier, redirectURI)).status)

	// An unknown client is refused whatever it sends.
	form = publicCodeForm(code(), verifier, redirectURI)
	form.Set("client_id", "not-registered")
	assert.Equal(t, http.StatusUnauthorized, postToken(t, idp, form).status)
}

func TestPublicClientRefreshIsSingleUse(t *testing.T) {
	idp := idptest.New(t)
	idp.AddPublicClient(publicClient)
	g := idp.Grant(idptest.GrantOptions{ClientID: publicClient, Resource: idp.Resource, Scope: "gray:read gray:write"})
	form := func(refresh string) url.Values {
		return url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {publicClient}}
	}

	a := postToken(t, idp, form(g.Refresh))
	require.Equal(t, http.StatusOK, a.status)
	next, _ := a.body["refresh_token"].(string)
	require.NotEmpty(t, next)
	assert.Equal(t, "gray:read gray:write", a.body["scope"])
	assert.False(t, idp.Revoked(next))

	b := postToken(t, idp, form(g.Refresh))
	assert.Equal(t, http.StatusBadRequest, b.status)
	assert.Equal(t, "invalid_grant", b.body["error"])
	assert.True(t, idp.Revoked(next), "reuse revokes the whole sign-in")
	assert.True(t, idp.Revoked(g.Refresh))
	assert.Equal(t, http.StatusBadRequest, postToken(t, idp, form(next)).status)

	// With a secret it is refused before anything is spent.
	g = idp.Grant(idptest.GrantOptions{ClientID: publicClient, Resource: idp.Resource, Scope: "gray:read gray:write"})
	withSecret := form(g.Refresh)
	withSecret.Set("client_secret", "x")
	assert.Equal(t, http.StatusUnauthorized, postToken(t, idp, withSecret).status)
	assert.Equal(t, http.StatusOK, postToken(t, idp, form(g.Refresh)).status)
}

func TestAuthorizationResponseIss(t *testing.T) {
	for _, withIss := range []bool{false, true} {
		idp := idptest.New(t)
		idp.AddPublicClient(publicClient)
		idp.AuthorizationResponseIss = withIss
		resp := publicAuthorize(t, idp, idptest.PKCEChallenge(strings.Repeat("p", 43)), "http://127.0.0.1:49152/callback")
		require.Equal(t, http.StatusFound, resp.StatusCode)
		back, err := url.Parse(resp.Header.Get("Location"))
		require.NoError(t, err)
		if withIss {
			assert.Equal(t, []string{idp.Issuer}, back.Query()["iss"])
		} else {
			assert.NotContains(t, back.Query(), "iss")
		}
		// The confidential client's redirects follow the same rule.
		code := authorize(t, idp, idptest.PKCEChallenge(strings.Repeat("v", 64)), nil)
		assert.NotEmpty(t, code)
	}
}
