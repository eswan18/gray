// Package idptest is an in-process stand-in for identity, the owner's OAuth
// 2.0 and OpenID Connect service, for tests of sign-in and of anything
// behind it.
//
// It behaves as identity does where Gray depends on it: ES256 access tokens
// with typ at+jwt and a kid; keys at /.well-known/jwks.json; an authorization
// endpoint that records the request and redirects back with a code (and,
// when AuthorizationResponseIss is set, iss, as identity always sends); a
// token endpoint with the authorization code grant (client_secret_post for
// confidential clients, client_id alone for public ones, and mandatory S256
// PKCE) and the refresh grant, whose refresh tokens are single-use: spending
// one twice revokes the whole sign-in; and userinfo.
//
// Its knobs mint any token a test needs (wrong issuer, audience, type or
// algorithm, missing claims, expired, not yet valid, unknown key), make the
// key and token endpoints fail or stall, make the token endpoint never
// answer, and count every call. A call whose client has gone by the time
// the stub would answer it, as when it gives up while the call is stalled
// or held, is dropped: its handler returns at once, having read no setting
// and spent nothing, so none goes on working after its client has gone,
// when the test may have moved on to change the stub.
//
// The issuer, Issuer, is deliberately not the server's own address: tokens
// name identity's public address (IDP_PUBLIC_URL) while keys and tokens are
// fetched from its base address (IDP_BASE_URL), so a test of code that
// confused the two fails. Configure sets both in a config.Config.
package idptest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/internal/config"
)

// Defaults for an IDP. A test may change each before using it, as a field
// of IDP, or the audience at any time, with SetAudience.
const (
	DefaultIssuer       = "https://identity.test"
	DefaultAudience     = "ethanswan:gray"
	DefaultResource     = "https://gray.test/api"
	DefaultClientID     = "gray-web"
	DefaultClientSecret = "idptest-client-secret"
	// DefaultAccessTTL is identity's access token lifetime.
	DefaultAccessTTL = time.Hour
)

// IDP is a running stub identity. Its exported fields are its
// configuration: set them before anything reaches it, and never after,
// since its handlers read them without its lock. Everything else goes
// through its methods, which are safe for concurrent use: whatever a test
// changes while the stub may be serving, the audience included
// (SetAudience), is a method, never a field.
type IDP struct {
	// Issuer is the iss of every token it mints, and where browsers are sent
	// to sign in: IDP_PUBLIC_URL.
	Issuer string
	// Resource is the bearer audience: API_RESOURCE_URL.
	Resource string
	// ClientID and ClientSecret are the confidential client's credentials.
	ClientID, ClientSecret string
	// AccessTTL is the lifetime of the access tokens it issues.
	AccessTTL time.Duration
	// AuthorizationResponseIss, when true, adds iss=<Issuer> to the redirect
	// /oauth/authorize sends back, as identity does (RFC 9207). It is false
	// by default, so that the server's tests see what they always saw; the
	// command-line client's tests set it, since that client requires iss.
	AuthorizationResponseIss bool

	srv *httptest.Server

	mu sync.Mutex
	// audience is the aud of a token issued without a resource parameter
	// (Audience, SetAudience).
	audience string
	now      func() time.Time
	keys     []*signingKey // every key it has had; the last signs
	// keysFail makes the key endpoint answer 500; keysDelay stalls it;
	// keysStatus and keysBody, when keysBody is non-nil, replace its answer.
	keysFail   bool
	keysDelay  time.Duration
	keysStatus int
	keysBody   []byte
	// tokenStatus and tokenError, when tokenStatus is non-zero, replace
	// every token endpoint answer; tokenDelay stalls it. tokenBody, when
	// not nil, replaces it with exactly tokenRawStatus, tokenType and
	// tokenBody. tokenHold, when not nil, holds every call unanswered
	// instead (HoldToken).
	tokenStatus    int
	tokenError     string
	tokenDelay     time.Duration
	tokenRawStatus int
	tokenType      string
	tokenBody      []byte
	tokenHold      *hold

	nextUser user
	clients  map[string]string // further clients: id to secret
	// publicClients are the clients with no secret, such as the
	// command-line client (AddPublicClient).
	publicClients map[string]bool
	codes         map[string]*codeGrant
	refresh       map[string]*refreshGrant

	authorizeRequests []url.Values
	tokenRequests     []url.Values
	calls             map[string]int
}

type signingKey struct {
	kid       string
	key       *ecdsa.PrivateKey
	published bool
}

type user struct{ sub, username string }

type codeGrant struct {
	user                        user
	clientID                    string // the client it was issued to
	challenge, redirectURI, aud string
	scope                       string
	used                        bool
}

// family is one sign-in: every refresh token issued from one code, or from
// one Grant. Spending a token twice revokes the family.
type family struct{ revoked bool }

type refreshGrant struct {
	user     user
	clientID string // the client it was issued to
	aud      string
	scope    string
	spent    bool
	family   *family
}

// New starts a stub identity, closed when t ends.
func New(t testing.TB) *IDP {
	t.Helper()
	i := &IDP{
		Issuer:        DefaultIssuer,
		audience:      DefaultAudience,
		Resource:      DefaultResource,
		ClientID:      DefaultClientID,
		ClientSecret:  DefaultClientSecret,
		AccessTTL:     DefaultAccessTTL,
		now:           time.Now,
		clients:       map[string]string{},
		publicClients: map[string]bool{},
		codes:         map[string]*codeGrant{},
		refresh:       map[string]*refreshGrant{},
		calls:         map[string]int{},
	}
	i.nextUser = user{sub: NewSub(), username: "idptest-user"}
	i.keys = []*signingKey{newSigningKey(t, "idptest-key-1")}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/jwks.json", i.serveKeys)
	mux.HandleFunc("GET /oauth/authorize", i.serveAuthorize)
	mux.HandleFunc("POST /oauth/token", i.serveToken)
	mux.HandleFunc("GET /oauth/userinfo", i.serveUserinfo)
	i.srv = httptest.NewServer(mux)
	t.Cleanup(i.srv.Close)
	return i
}

func newSigningKey(t testing.TB, kid string) *signingKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("idptest: generate key: %v", err)
	}
	return &signingKey{kid: kid, key: key, published: true}
}

// NewSub returns a new identity user id: a random UUID, as identity's sub
// claims are.
func NewSub() string { return uuid.NewString() }

// URL is the server's address: IDP_BASE_URL.
func (i *IDP) URL() string { return i.srv.URL }

// Configure points cfg at this identity: IDPBaseURL, IDPPublicURL,
// IDPAudience, IDPClientID, IDPClientSecret and APIResourceURL.
func (i *IDP) Configure(cfg *config.Config) {
	cfg.IDPBaseURL = i.URL()
	cfg.IDPPublicURL = i.Issuer
	cfg.IDPAudience = i.Audience()
	cfg.IDPClientID = i.ClientID
	cfg.IDPClientSecret = i.ClientSecret
	cfg.APIResourceURL = i.Resource
}

// Audience is the aud of a token issued without a resource parameter, as
// the browser's are: IDP_AUDIENCE.
func (i *IDP) Audience() string {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.audience
}

// SetAudience makes aud the audience of every code granted and every token
// minted from now on without one of its own, as if identity's audience no
// longer matched the server's IDP_AUDIENCE. A code granted before keeps its
// audience, as does the token it is exchanged for. A test may call it at
// any time, while the stub is serving too: the stub reads the audience only
// under its lock.
func (i *IDP) SetAudience(aud string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.audience = aud
}

// AddClient registers another client, with its secret. A code or refresh
// token is good only for the client it was issued to, as at identity.
func (i *IDP) AddClient(id, secret string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.clients[id] = secret
}

// AddPublicClient registers a public client, one with no secret, as the
// command-line client is registered at identity: its redirect URI is
// http://127.0.0.1/callback on any port (RFC 8252, section 7.3), and at the
// token endpoint it presents its client_id alone, with PKCE. A public client
// that sends a client_secret field or an Authorization header is refused
// (invalid_client) before anything is spent. Identity itself ignores a
// secret from a registered public client; refusing it here catches a client
// that sends one.
func (i *IDP) AddPublicClient(id string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.publicClients[id] = true
}

// isPublicClient reports whether id was registered by AddPublicClient.
func (i *IDP) isPublicClient(id string) bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.publicClients[id]
}

// publicRedirectOK reports whether uri is a public client's redirect URI:
// http://127.0.0.1:<port>/callback with no query or fragment, as identity
// matches a loopback registration, where only the port may differ.
func publicRedirectOK(uri string) bool {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" ||
		u.Path != "/callback" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.User != nil {
		return false
	}
	return u.Host == "127.0.0.1:"+u.Port()
}

// clientSecret returns the secret of a registered client.
func (i *IDP) clientSecret(id string) (string, bool) {
	if id == i.ClientID {
		return i.ClientSecret, true
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	secret, ok := i.clients[id]
	return secret, ok
}

// SetClock replaces the clock that dates the tokens it issues.
func (i *IDP) SetClock(now func() time.Time) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.now = now
}

func (i *IDP) clock() time.Time {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.now()
}

// SignInAs makes the next sign-ins at /oauth/authorize sign in as sub, with
// username as the token's username claim.
func (i *IDP) SignInAs(sub, username string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.nextUser = user{sub: sub, username: username}
}

// FailKeys makes the key endpoint answer 500 while fail is true.
func (i *IDP) FailKeys(fail bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.keysFail = fail
}

// DelayKeys makes the key endpoint wait d before answering. A call whose
// client gives up first is dropped.
func (i *IDP) DelayKeys(d time.Duration) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.keysDelay = d
}

// SetKeysResponse makes the key endpoint answer status with body, exactly.
// A nil body restores the real key set.
func (i *IDP) SetKeysResponse(status int, body []byte) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.keysStatus, i.keysBody = status, body
}

// RotateKey makes a new key the signing key and publishes it. The old keys
// stay published unless retireOld is true. It returns the new key's id.
func (i *IDP) RotateKey(t testing.TB, retireOld bool) string {
	t.Helper()
	i.mu.Lock()
	defer i.mu.Unlock()
	if retireOld {
		for _, k := range i.keys {
			k.published = false
		}
	}
	k := newSigningKey(t, fmt.Sprintf("idptest-key-%d", len(i.keys)+1))
	i.keys = append(i.keys, k)
	return k.kid
}

// KeyID is the id of the current signing key.
func (i *IDP) KeyID() string {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.keys[len(i.keys)-1].kid
}

// FailToken makes every token endpoint call answer status, with body
// {"error": oauthError} when oauthError is not empty and no body otherwise.
// A status of 0 restores normal answers.
func (i *IDP) FailToken(status int, oauthError string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.tokenStatus, i.tokenError = status, oauthError
}

// SetTokenResponse makes every token endpoint call answer status, with
// Content-Type contentType and body, exactly: a success identity, or
// something in front of it, could send that is not a token response. A nil
// body restores normal answers.
func (i *IDP) SetTokenResponse(status int, contentType string, body []byte) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.tokenRawStatus, i.tokenType, i.tokenBody = status, contentType, body
}

// DelayToken makes the token endpoint wait d before answering: identity
// answering late. A call whose client gives up first is dropped, having
// spent nothing; for identity that never answers in time, use HoldToken.
func (i *IDP) DelayToken(d time.Duration) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.tokenDelay = d
}

// HoldToken makes the token endpoint answer nothing: every call that
// reaches it is held until its client gives up, and is then dropped, having
// spent nothing, so that the client's own timeout ends it with no wait of
// the stub's. It is identity that never answers. The returned lift ends the
// hold and returns once every call it held has been dropped, so that no
// held call outlives the step of the test that made the hold; HoldToken
// also lifts it when t ends. A held call whose client has not given up
// within holdLimit is answered 504, and lift fails t.
func (i *IDP) HoldToken(t testing.TB) (lift func()) {
	t.Helper()
	h := &hold{}
	i.mu.Lock()
	i.tokenHold = h
	i.mu.Unlock()
	var once sync.Once
	lift = func() {
		once.Do(func() {
			i.mu.Lock()
			if i.tokenHold == h {
				i.tokenHold = nil
			}
			i.mu.Unlock()
			// No call joins h now, so every Add came before this Wait.
			h.held.Wait()
			if n := h.overdue.Load(); n > 0 {
				t.Errorf("idptest: %d held token calls were still waiting after %s: their client never gave up", n, holdLimit)
			}
		})
	}
	t.Cleanup(lift)
	return lift
}

// holdLimit is the longest HoldToken holds a call: it bounds a test whose
// client has no timeout, and is never reached by one that passes.
const holdLimit = time.Minute

// hold is one HoldToken: the calls it holds, and how many of them outlasted
// holdLimit.
type hold struct {
	held    sync.WaitGroup
	overdue atomic.Int32
}

// wait holds r unanswered until its client gives up, or for holdLimit, when
// it answers 504 and counts r as overdue.
func (h *hold) wait(w http.ResponseWriter, r *http.Request) {
	if stall(r, holdLimit) {
		h.overdue.Add(1)
		http.Error(w, "idptest: the token endpoint held this call for "+holdLimit.String(), http.StatusGatewayTimeout)
	}
}

// Call counters, by endpoint and grant.
const (
	callKeys      = "keys"
	callAuthorize = "authorize"
	callToken     = "token"
	callCode      = "code"
	callRefresh   = "refresh"
	callUserinfo  = "userinfo"
)

func (i *IDP) count(name string) int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.calls[name]
}

// KeysCalls is how many times the key endpoint was called.
func (i *IDP) KeysCalls() int { return i.count(callKeys) }

// AuthorizeCalls is how many times /oauth/authorize was called.
func (i *IDP) AuthorizeCalls() int { return i.count(callAuthorize) }

// TokenCalls is how many times /oauth/token was called, any grant.
func (i *IDP) TokenCalls() int { return i.count(callToken) }

// CodeCalls is how many token calls used the authorization_code grant.
func (i *IDP) CodeCalls() int { return i.count(callCode) }

// RefreshCalls is how many token calls used the refresh_token grant.
func (i *IDP) RefreshCalls() int { return i.count(callRefresh) }

// UserinfoCalls is how many times /oauth/userinfo was called.
func (i *IDP) UserinfoCalls() int { return i.count(callUserinfo) }

// AuthorizeRequests returns the query of every /oauth/authorize request.
func (i *IDP) AuthorizeRequests() []url.Values {
	i.mu.Lock()
	defer i.mu.Unlock()
	return slices.Clone(i.authorizeRequests)
}

// TokenRequests returns the form of every /oauth/token request.
func (i *IDP) TokenRequests() []url.Values {
	i.mu.Lock()
	defer i.mu.Unlock()
	return slices.Clone(i.tokenRequests)
}

// TokenOptions chooses everything about a minted token. The zero value is a
// good browser session token for a new user.
type TokenOptions struct {
	// Sub is the user; empty is a new random UUID.
	Sub string
	// Username is the username claim; empty is "user-" and the start of Sub.
	Username string
	// Aud is the audience, as a JSON array; nil is [Audience]. AudString,
	// when set, replaces it with a JSON string.
	Aud       []string
	AudString string
	// Scope is the space-separated scope claim, omitted when empty.
	Scope string
	// ClientID is the client_id claim; empty is ClientID.
	ClientID string
	// Typ is the typ header; empty is "at+jwt".
	Typ string
	// Iss is the iss claim; empty is Issuer.
	Iss string
	// Exp, Iat and Nbf are the time claims. Zero Exp is now plus AccessTTL
	// and zero Iat is now; zero Nbf omits nbf.
	Exp, Iat, Nbf time.Time
	// Alg is the algorithm: "ES256" (the default), "HS256", signed with
	// HMACKey, "ES384", signed with a P-384 key, or "none", with an empty
	// signature.
	Alg string
	// HMACKey is the HS256 key; nil is the PEM of the signing key's public
	// half, the classic algorithm-confusion attack.
	HMACKey []byte
	// Kid is the kid header; empty is the current signing key's.
	Kid string
	// Key, when set, signs an ES256 token instead of the signing key: a
	// key identity never published.
	Key *ecdsa.PrivateKey
	// Omit names claims and header fields to leave out, such as "sub",
	// "exp", "iat", "client_id", "aud", "iss", "typ" or "kid".
	Omit []string
	// Claims and Header set or override any claim or header field, after
	// everything above.
	Claims map[string]any
	Header map[string]any
}

// Token mints an access token.
func (i *IDP) Token(o TokenOptions) string {
	i.mu.Lock()
	now := i.now()
	signer := i.keys[len(i.keys)-1]
	ttl := i.AccessTTL
	aud := i.audience
	i.mu.Unlock()

	if o.Sub == "" {
		o.Sub = NewSub()
	}
	if o.Username == "" {
		o.Username = "user-" + o.Sub[:min(8, len(o.Sub))]
	}
	header := map[string]any{"alg": "ES256", "typ": "at+jwt", "kid": signer.kid}
	if o.Alg != "" {
		header["alg"] = o.Alg
	}
	if o.Typ != "" {
		header["typ"] = o.Typ
	}
	if o.Kid != "" {
		header["kid"] = o.Kid
	}
	claims := map[string]any{
		"sub":            o.Sub,
		"iss":            i.Issuer,
		"aud":            []string{aud},
		"client_id":      i.ClientID,
		"username":       o.Username,
		"email":          o.Username + "@example.test",
		"email_verified": true,
		"iat":            now.Unix(),
		"exp":            now.Add(ttl).Unix(),
		"jti":            uuid.NewString(),
	}
	if o.Aud != nil {
		claims["aud"] = o.Aud
	}
	if o.AudString != "" {
		claims["aud"] = o.AudString
	}
	if o.Scope != "" {
		claims["scope"] = o.Scope
	}
	if o.ClientID != "" {
		claims["client_id"] = o.ClientID
	}
	if o.Iss != "" {
		claims["iss"] = o.Iss
	}
	if !o.Exp.IsZero() {
		claims["exp"] = o.Exp.Unix()
	}
	if !o.Iat.IsZero() {
		claims["iat"] = o.Iat.Unix()
	}
	if !o.Nbf.IsZero() {
		claims["nbf"] = o.Nbf.Unix()
	}
	for _, name := range o.Omit {
		delete(claims, name)
		delete(header, name)
	}
	for k, v := range o.Claims {
		claims[k] = v
	}
	for k, v := range o.Header {
		header[k] = v
	}
	return sign(header, claims, signer.key, o)
}

// SessionToken is a good browser session token for sub.
func (i *IDP) SessionToken(sub string) string {
	return i.Token(TokenOptions{Sub: sub})
}

// BearerToken is a good bearer token for sub, as the command-line client
// gets one: audience Resource and the given scope.
func (i *IDP) BearerToken(sub, scope string) string {
	return i.Token(TokenOptions{Sub: sub, Aud: []string{i.Resource}, Scope: scope, ClientID: "gray-cli"})
}

// MCPToken is a good token for /mcp for sub, as an MCP client such as
// claude.ai gets one: audience resource, the MCP server's own
// (MCP_RESOURCE_URL), which Configure leaves alone since it is the
// harness's APP_BASE_URL followed by /mcp; the given scope; and a client
// id that is a URL, as a client identified by its metadata document has.
func (i *IDP) MCPToken(resource, sub, scope string) string {
	return i.Token(TokenOptions{Sub: sub, Aud: []string{resource}, Scope: scope, ClientID: MCPClientID})
}

// MCPClientID is the client id of the tokens MCPToken mints: a URL, as
// identity's clients identified by a metadata document have.
const MCPClientID = "https://claude.example/oauth/mcp-client-metadata"

func sign(header, claims map[string]any, key *ecdsa.PrivateKey, o TokenOptions) string {
	enc := base64.RawURLEncoding
	h, _ := json.Marshal(header) // maps of JSON values always encode
	c, _ := json.Marshal(claims)
	input := enc.EncodeToString(h) + "." + enc.EncodeToString(c)
	alg, _ := header["alg"].(string)
	var sig []byte
	switch alg {
	case "none":
		sig = nil
	case "HS256":
		secret := o.HMACKey
		if secret == nil {
			secret = publicPEM(&key.PublicKey)
		}
		m := hmac.New(sha256.New, secret)
		m.Write([]byte(input))
		sig = m.Sum(nil)
	case "ES384":
		other, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
		if err != nil {
			panic(err) // crypto/rand does not fail
		}
		sig = ecdsaSign(other, input, 48)
	default:
		if o.Key != nil {
			key = o.Key
		}
		sig = ecdsaSign(key, input, 32)
	}
	return input + "." + enc.EncodeToString(sig)
}

// ecdsaSign signs input in JWS form: r and s, each size bytes, big-endian.
func ecdsaSign(key *ecdsa.PrivateKey, input string, size int) []byte {
	var digest []byte
	if size == 48 {
		d := sha512.Sum384([]byte(input))
		digest = d[:]
	} else {
		d := sha256.Sum256([]byte(input))
		digest = d[:]
	}
	r, s, err := ecdsa.Sign(rand.Reader, key, digest)
	if err != nil {
		panic(err) // crypto/rand does not fail
	}
	out := make([]byte, 2*size)
	r.FillBytes(out[:size])
	s.FillBytes(out[size:])
	return out
}

// publicPEM is the PEM of key's SubjectPublicKeyInfo.
func publicPEM(key *ecdsa.PublicKey) []byte {
	der, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		panic(err) // a P-256 key always marshals
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
}

// PublicKeyPEM is the PEM of the current signing key's public half.
func (i *IDP) PublicKeyPEM() []byte {
	i.mu.Lock()
	defer i.mu.Unlock()
	return publicPEM(&i.keys[len(i.keys)-1].key.PublicKey)
}

// Tokens is a token response.
type Tokens struct {
	Access    string
	Refresh   string
	ExpiresIn int
}

// GrantOptions describes a sign-in made with Grant.
type GrantOptions struct {
	// Sub is the user; empty is a new random UUID.
	Sub string
	// Username is the username claim; empty is derived from Sub.
	Username string
	// Resource, when set, is the access token's audience instead of
	// Audience, as for the command-line client.
	Resource string
	// ClientID is the client the sign-in belongs to; empty is ClientID.
	ClientID string
	// Scope is the scope claim; empty is "openid profile email".
	Scope string
	// AccessExp is the first access token's expiry; zero is now plus
	// AccessTTL. Later tokens from refreshes always get AccessTTL.
	AccessExp time.Time
}

// Grant signs a user in without the browser dance: it starts a sign-in
// whose refresh token works at the token endpoint, and returns its first
// tokens.
func (i *IDP) Grant(o GrantOptions) Tokens {
	if o.Sub == "" {
		o.Sub = NewSub()
	}
	if o.Username == "" {
		o.Username = "user-" + o.Sub[:min(8, len(o.Sub))]
	}
	if o.Scope == "" {
		o.Scope = "openid profile email"
	}
	if o.ClientID == "" {
		o.ClientID = i.ClientID
	}
	u := user{sub: o.Sub, username: o.Username}
	i.mu.Lock()
	aud := i.audience
	if o.Resource != "" {
		aud = o.Resource
	}
	refresh := i.newRefreshLocked(u, o.ClientID, aud, o.Scope, &family{})
	ttl := i.AccessTTL
	i.mu.Unlock()
	access := i.Token(TokenOptions{Sub: u.sub, Username: u.username, Aud: []string{aud}, Scope: o.Scope,
		Exp: o.AccessExp, ClientID: o.ClientID})
	return Tokens{Access: access, Refresh: refresh, ExpiresIn: int(ttl / time.Second)}
}

func (i *IDP) newRefreshLocked(u user, clientID, aud, scope string, f *family) string {
	token := randomToken()
	i.refresh[token] = &refreshGrant{user: u, clientID: clientID, aud: aud, scope: scope, family: f}
	return token
}

// randomToken makes codes and refresh tokens as identity does
// (generateRandomString(32) in its pkg/httpserver/credentials.go): 32
// random bytes in padded base64url, 44 characters ending in "=".
func randomToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails; see crypto/rand.Read
	return base64.URLEncoding.EncodeToString(b)
}

// Revoked reports whether refreshToken's sign-in has been revoked.
func (i *IDP) Revoked(refreshToken string) bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	g, ok := i.refresh[refreshToken]
	return ok && g.family.revoked
}

// stall waits d, or until r goes away, and reports whether r is still
// there to answer. A handler drops a call that is not, returning at once
// without reading a setting or spending a code or token: its client has
// given up, and the test may since have moved on to change the stub.
func stall(r *http.Request, d time.Duration) bool {
	if d > 0 {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-r.Context().Done():
		}
	}
	return r.Context().Err() == nil
}

// JWK is the public JWK of key, as identity publishes it.
func JWK(kid string, key *ecdsa.PublicKey) map[string]any {
	b64 := base64.RawURLEncoding.EncodeToString
	raw, err := key.Bytes() // 0x04 || X || Y
	if err != nil {
		panic(err) // a valid P-256 key always encodes
	}
	return map[string]any{
		"kty": "EC", "crv": "P-256", "kid": kid, "use": "sig", "alg": "ES256",
		"x": b64(raw[1:33]), "y": b64(raw[33:65]),
	}
}

func (i *IDP) serveKeys(w http.ResponseWriter, r *http.Request) {
	i.mu.Lock()
	i.calls[callKeys]++
	delay, fail, status, body := i.keysDelay, i.keysFail, i.keysStatus, i.keysBody
	var keys []map[string]any
	for _, k := range i.keys {
		if k.published {
			keys = append(keys, JWK(k.kid, &k.key.PublicKey))
		}
	}
	i.mu.Unlock()

	if !stall(r, delay) {
		return
	}
	switch {
	case fail:
		http.Error(w, "keys unavailable", http.StatusInternalServerError)
	case body != nil:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(body)
	default:
		if keys == nil {
			keys = []map[string]any{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func oauthError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": "idptest: " + code})
}

// serveAuthorize signs in as the user SignInAs chose, at once, and sends
// the browser back to redirect_uri with a code and the state.
func (i *IDP) serveAuthorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	i.mu.Lock()
	i.calls[callAuthorize]++
	i.authorizeRequests = append(i.authorizeRequests, q)
	u, aud := i.nextUser, i.audience
	i.mu.Unlock()

	redirectURI := q.Get("redirect_uri")
	_, knownClient := i.clientSecret(q.Get("client_id"))
	public := i.isPublicClient(q.Get("client_id"))
	switch {
	case q.Get("response_type") != "code",
		!knownClient && !public,
		redirectURI == "",
		public && !publicRedirectOK(redirectURI),
		q.Get("state") == "",
		q.Get("code_challenge") == "",
		q.Get("code_challenge_method") != "S256":
		http.Error(w, "idptest: bad authorization request", http.StatusBadRequest)
		return
	}
	target, err := url.Parse(redirectURI)
	if err != nil || !target.IsAbs() {
		http.Error(w, "idptest: bad redirect_uri", http.StatusBadRequest)
		return
	}
	if res := q.Get("resource"); res != "" {
		aud = res
	}
	code := randomToken()
	i.mu.Lock()
	i.codes[code] = &codeGrant{user: u, clientID: q.Get("client_id"), challenge: q.Get("code_challenge"),
		redirectURI: redirectURI, aud: aud, scope: q.Get("scope")}
	i.mu.Unlock()

	back := target.Query()
	back.Set("code", code)
	back.Set("state", q.Get("state"))
	if i.AuthorizationResponseIss {
		back.Set("iss", i.Issuer)
	}
	target.RawQuery = back.Encode()
	http.Redirect(w, r, target.String(), http.StatusFound)
}

// Authorize plays the browser at identity: given the Location that
// /oauth/login redirected to, which must be at Issuer, it makes that
// request to this server and returns the Location identity sends the
// browser back to, the app's callback with a code and the state.
func (i *IDP) Authorize(t testing.TB, location string) string {
	t.Helper()
	prefix := strings.TrimSuffix(i.Issuer, "/") + "/oauth/authorize?"
	if !strings.HasPrefix(location, prefix) {
		t.Fatalf("idptest: %q is not identity's authorization endpoint %q", location, prefix)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(i.URL() + "/oauth/authorize?" + strings.TrimPrefix(location, prefix))
	if err != nil {
		t.Fatalf("idptest: authorize: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("idptest: authorize answered %d", resp.StatusCode)
	}
	return resp.Header.Get("Location")
}

func (i *IDP) serveToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	form := r.PostForm
	i.mu.Lock()
	i.calls[callToken]++
	switch form.Get("grant_type") {
	case "authorization_code":
		i.calls[callCode]++
	case "refresh_token":
		i.calls[callRefresh]++
	}
	i.tokenRequests = append(i.tokenRequests, form)
	delay, status, failCode := i.tokenDelay, i.tokenStatus, i.tokenError
	rawStatus, rawType, rawBody := i.tokenRawStatus, i.tokenType, i.tokenBody
	h := i.tokenHold
	if h != nil {
		h.held.Add(1)
	}
	i.mu.Unlock()

	if h != nil {
		defer h.held.Done()
		h.wait(w, r)
		return
	}
	if !stall(r, delay) {
		return
	}
	if rawBody != nil {
		w.Header().Set("Content-Type", rawType)
		w.WriteHeader(rawStatus)
		_, _ = w.Write(rawBody)
		return
	}
	if status != 0 {
		if failCode != "" {
			oauthError(w, status, failCode)
		} else {
			w.WriteHeader(status)
		}
		return
	}
	switch id := form.Get("client_id"); {
	case i.isPublicClient(id):
		// A public client presents its client_id alone: no secret in the
		// form, even an empty one, and no Authorization header.
		if r.Header.Get("Authorization") != "" || form.Has("client_secret") {
			oauthError(w, http.StatusUnauthorized, "invalid_client")
			return
		}
	default:
		// client_secret_post only: the credentials are form fields.
		secret, known := i.clientSecret(id)
		if r.Header.Get("Authorization") != "" || !known ||
			subtle.ConstantTimeCompare([]byte(form.Get("client_secret")), []byte(secret)) != 1 {
			oauthError(w, http.StatusUnauthorized, "invalid_client")
			return
		}
	}
	switch form.Get("grant_type") {
	case "authorization_code":
		i.codeGrant(w, form)
	case "refresh_token":
		i.refreshGrant(w, form)
	default:
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type")
	}
}

// PKCEChallenge is the S256 challenge for verifier.
func PKCEChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (i *IDP) codeGrant(w http.ResponseWriter, form url.Values) {
	i.mu.Lock()
	g, ok := i.codes[form.Get("code")]
	valid := ok && !g.used && g.clientID == form.Get("client_id") && g.redirectURI == form.Get("redirect_uri") &&
		subtle.ConstantTimeCompare([]byte(PKCEChallenge(form.Get("code_verifier"))), []byte(g.challenge)) == 1
	if ok {
		// A code is spent by any attempt, as identity's are.
		g.used = true
	}
	var refresh string
	if valid {
		refresh = i.newRefreshLocked(g.user, g.clientID, g.aud, g.scope, &family{})
	}
	i.mu.Unlock()
	if !valid {
		oauthError(w, http.StatusBadRequest, "invalid_grant")
		return
	}
	i.issue(w, g.user, g.clientID, g.aud, g.scope, refresh)
}

func (i *IDP) refreshGrant(w http.ResponseWriter, form url.Values) {
	i.mu.Lock()
	g, ok := i.refresh[form.Get("refresh_token")]
	var refresh string
	switch {
	case !ok:
	case g.clientID != form.Get("client_id"):
		// Issued to another client: refused, and not spent.
		ok = false
	case g.family.revoked:
		ok = false
	case g.spent:
		// Reuse: identity takes it for theft and ends the whole sign-in,
		// with no grace period.
		g.family.revoked = true
		ok = false
	default:
		g.spent = true
		refresh = i.newRefreshLocked(g.user, g.clientID, g.aud, g.scope, g.family)
	}
	i.mu.Unlock()
	if !ok {
		oauthError(w, http.StatusBadRequest, "invalid_grant")
		return
	}
	i.issue(w, g.user, g.clientID, g.aud, g.scope, refresh)
}

func (i *IDP) issue(w http.ResponseWriter, u user, clientID, aud, scope, refresh string) {
	i.mu.Lock()
	ttl := i.AccessTTL
	i.mu.Unlock()
	access := i.Token(TokenOptions{Sub: u.sub, Username: u.username, Aud: []string{aud}, Scope: scope,
		ClientID: clientID})
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  access,
		"token_type":    "Bearer",
		"expires_in":    int(ttl / time.Second),
		"refresh_token": refresh,
		"scope":         scope,
	})
}

// serveUserinfo answers for any token this identity signed with a key it
// still publishes. It checks the signature and nothing else.
func (i *IDP) serveUserinfo(w http.ResponseWriter, r *http.Request) {
	i.mu.Lock()
	i.calls[callUserinfo]++
	i.mu.Unlock()
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	claims, verified := i.verify(token)
	if !ok || !verified {
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sub": claims["sub"], "username": claims["username"],
		"email": claims["email"], "email_verified": claims["email_verified"],
	})
}

func (i *IDP) verify(token string) (map[string]any, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, false
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if !decodePart(parts[0], &header) || header.Alg != "ES256" {
		return nil, false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sig) != 64 {
		return nil, false
	}
	i.mu.Lock()
	var pub *ecdsa.PublicKey
	for _, k := range i.keys {
		if k.kid == header.Kid && k.published {
			pub = &k.key.PublicKey
		}
	}
	i.mu.Unlock()
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r, ss := new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])
	if pub == nil || !ecdsa.Verify(pub, digest[:], r, ss) {
		return nil, false
	}
	var claims map[string]any
	if !decodePart(parts[1], &claims) {
		return nil, false
	}
	return claims, true
}

func decodePart(part string, v any) bool {
	raw, err := base64.RawURLEncoding.DecodeString(part)
	return err == nil && json.Unmarshal(raw, v) == nil
}
