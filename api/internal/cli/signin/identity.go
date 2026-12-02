// Package signin signs gray in to a Gray server through identity, the
// owner's OAuth service, and keeps it signed in (design section 8).
//
// Login runs the authorization code flow with PKCE (S256) through a
// listener on 127.0.0.1, as a public client. Session hands the API client
// an access token, refreshing it when it is about to expire, under a lock
// that two gray processes share, because identity's refresh tokens are
// single-use: spending one twice ends the whole sign-in.
//
// Where secrets go. Identity's address, the client id and the API's
// resource come only from the Gray server's GET /api/v1/config, checked by
// CheckPublicConfig. A code, a verifier and a refresh token are sent only to
// the token endpoint under that address, never to one read only from a
// stored record or from anything identity answered, and no request to
// identity follows a redirect. Nothing here prints, logs or puts in an error
// a token, a code, a verifier or a sign-in's state.
package signin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/wire"
)

// Identity is where and as whom gray signs in, as the Gray server's GET
// /api/v1/config gave it and CheckPublicConfig checked it. None of it is
// secret.
type Identity struct {
	PublicURL *url.URL // identity's public address; the authorize and token endpoints are under it
	Issuer    string   // idp_public_url exactly as the server gave it; the callback's iss must equal it
	ClientID  string
	Resource  string // the API's resource URI
}

// The paths of identity's endpoints under its public address, as the server
// itself uses them. Identity's metadata document is not fetched (the plan's
// call): it would be one more answer to trust about where to send secrets.
const (
	authorizePath = "/oauth/authorize"
	tokenPath     = "/oauth/token"
)

// AuthorizeEndpoint is identity's authorization endpoint: PublicURL and
// "/oauth/authorize", as the server builds it.
func (id Identity) AuthorizeEndpoint() string { return id.endpoint(authorizePath) }

// TokenEndpoint is identity's token endpoint: PublicURL and "/oauth/token".
func (id Identity) TokenEndpoint() string { return id.endpoint(tokenPath) }

func (id Identity) endpoint(path string) string {
	if id.PublicURL == nil {
		return ""
	}
	return strings.TrimSuffix(id.PublicURL.String(), "/") + path
}

// maxClientID bounds the client id; identity's are far shorter.
const maxClientID = 256

// CheckPublicConfig applies design 8.1 step 1 to GET /api/v1/config's
// answer from server, which has already passed prefs.ParseServer:
//
//   - the server must name a client id for the command-line client and an
//     API resource;
//   - identity's address must be an absolute URL with no user name,
//     password, query or fragment, on https, or on plain http only when both
//     it and the server are on loopback addresses;
//   - the resource must be on the server's own origin.
//
// Its errors name what is wrong and never repeat a user name, a password or
// a control character.
func CheckPublicConfig(server *url.URL, pc wire.PublicConfig) (Identity, error) {
	if server == nil || server.Scheme == "" || server.Host == "" {
		return Identity{}, errors.New("signin: no server to check the sign-in settings against")
	}
	if pc.CLIClientID == nil || *pc.CLIClientID == "" {
		return Identity{}, errors.New("this server is not set up for the command-line client (CLI_CLIENT_ID is empty)")
	}
	clientID := *pc.CLIClientID
	if !printableASCII(clientID) || len(clientID) > maxClientID {
		return Identity{}, errors.New("this server's client id for the command-line client is not a usable client id " +
			"(it must be 1 to 256 printable ASCII characters)")
	}
	if pc.APIResourceURL == nil || *pc.APIResourceURL == "" {
		return Identity{}, errors.New("this server does not accept command-line sign-ins (API_RESOURCE_URL is empty)")
	}
	idURL, err := checkIdentityURL(server, pc.IDPPublicURL)
	if err != nil {
		return Identity{}, err
	}
	if err := checkResource(server, *pc.APIResourceURL); err != nil {
		return Identity{}, err
	}
	return Identity{PublicURL: idURL, Issuer: pc.IDPPublicURL, ClientID: clientID, Resource: *pc.APIResourceURL}, nil
}

// checkIdentityURL checks identity's public address (design 8.1 step 1).
func checkIdentityURL(server *url.URL, raw string) (*url.URL, error) {
	const what = "the identity service's address from the server"
	if raw == "" {
		return nil, errors.New("this server names no identity service (IDP_PUBLIC_URL is empty)")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Opaque != "" || u.Host == "" {
		return nil, errors.New(what + " is not an absolute URL")
	}
	if u.User != nil {
		return nil, errors.New(what + " must not contain a user name or password")
	}
	if strings.ContainsFunc(u.Host, func(r rune) bool { return r >= utf8.RuneSelf }) {
		return nil, errors.New(what + " has a host name that is not ASCII")
	}
	shown := cleanText(prefs.ServerKey(u), 200)
	if u.RawQuery != "" || u.ForceQuery {
		return nil, fmt.Errorf("%s (%s) must have no query", what, shown)
	}
	if u.Fragment != "" || strings.Contains(raw, "#") {
		return nil, fmt.Errorf("%s (%s) must have no fragment", what, shown)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !prefs.IsLoopback(u) || !prefs.IsLoopback(server) {
			return nil, fmt.Errorf("%s, %s, must use https; plain http is allowed only for a loopback "+
				"address, and only when the server is on one too", what, shown)
		}
	default:
		return nil, fmt.Errorf("%s, %s, must use https", what, shown)
	}
	return u, nil
}

// checkResource checks that the API's resource URI is on the server's own
// origin, so that the token identity issues is good only there.
func checkResource(server *url.URL, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Opaque != "" || u.Host == "" {
		return errors.New("this server's API resource (API_RESOURCE_URL) is not an absolute URL")
	}
	if u.User != nil {
		return errors.New("this server's API resource (API_RESOURCE_URL) must not contain a user name or password")
	}
	if u.Fragment != "" || strings.Contains(raw, "#") {
		return errors.New("this server's API resource (API_RESOURCE_URL) must have no fragment")
	}
	got, want := prefs.ServerKey(u), prefs.ServerKey(server)
	if got != want {
		return fmt.Errorf("this server's API resource is on %s, not on the server's own origin %s, "+
			"so a token for it would be good elsewhere; gray will not sign in", cleanText(got, 200), want)
	}
	return nil
}

// printableASCII reports whether s is non-empty and only printable ASCII
// with no space.
func printableASCII(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' || s[i] >= 0x7f {
			return false
		}
	}
	return true
}

// Requests to identity.

// identityHTTP is h for requests to identity: a copy that follows no
// redirect, since Go sends a POST's body again on a 307 or 308, and with it
// a code, a verifier or a refresh token, to wherever the redirect points;
// and that keeps no cookies.
func identityHTTP(h *http.Client) *http.Client {
	c := *h
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c.Jar = nil
	return &c
}

// maxTokenAnswer is the most of identity's answer gray reads. A token
// response is under 3 KiB; anything far larger is not one.
const maxTokenAnswer = 64 << 10

// answer is one answer from identity, read whole.
type answer struct {
	status int
	header http.Header
	body   []byte
}

// postForm sends form to endpoint, an address CheckPublicConfig's identity
// gave, and reads the answer. secrets are what the form carries, redacted
// from any error. A failure with no answer is a *NoAnswerError, whose Sent
// says whether the request was written; an answer too large to read is a
// *TokenEndpointError.
func postForm(ctx context.Context, hc *http.Client, endpoint string, form url.Values, secrets ...string) (answer, error) {
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return answer{}, errors.New("signin: the token endpoint is not an http or https URL")
	}
	origin := prefs.ServerKey(u)
	if u.Scheme == "http" {
		// Only a loopback identity is reached over http (CheckPublicConfig),
		// and Go's environment proxy never proxies one; a transport that
		// would, would show the form to the proxy.
		if p := proxyFor(hc, u); p != nil {
			return answer{}, fmt.Errorf("gray will not send a sign-in to %s through the proxy %s in plain http",
				origin, cleanText(p.Host, 200))
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return answer{}, errors.New("signin: the token request could not be built")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	// sent is set once the request's headers are written: from then on
	// identity may act on it, whatever happens to the answer.
	var sent atomic.Bool
	req = req.WithContext(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		WroteHeaders: func() { sent.Store(true) },
	}))
	resp, err := hc.Do(req)
	if err != nil {
		return answer{}, noAnswer(origin, sent.Load(), err, secrets)
	}
	defer func() { _ = resp.Body.Close() }()
	a := answer{status: resp.StatusCode, header: resp.Header}
	if resp.ContentLength > maxTokenAnswer {
		return a, &TokenEndpointError{Status: resp.StatusCode, Reason: "its answer is larger than 64 KiB"}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenAnswer+1))
	if err != nil {
		// The request was answered, but the answer is lost: identity may
		// have acted on it.
		return a, noAnswer(origin, true, err, secrets)
	}
	if len(body) > maxTokenAnswer {
		return a, &TokenEndpointError{Status: resp.StatusCode, Reason: "its answer is larger than 64 KiB"}
	}
	a.body = body
	return a, nil
}

// proxyFor returns the proxy hc's transport sends a request for u through,
// or nil. With a transport that is not an *http.Transport it cannot tell,
// and says none.
func proxyFor(hc *http.Client, u *url.URL) *url.URL {
	rt := hc.Transport
	if rt == nil {
		rt = http.DefaultTransport
	}
	tr, ok := rt.(*http.Transport)
	if !ok || tr.Proxy == nil {
		return nil
	}
	p, err := tr.Proxy(&http.Request{Method: http.MethodPost, URL: u, Header: http.Header{}})
	if err != nil {
		return nil
	}
	return p
}

// NoAnswerError is a request to identity that got no answer gray could
// read: it could not be sent, or it was sent and the answer never came, was
// cut off, or came too late.
type NoAnswerError struct {
	Origin  string // identity's origin, scheme://host[:port]
	Sent    bool   // the request was written, so identity may have acted on it
	Timeout bool
	cause   string // cleaned and redacted
	err     error  // the raw cause, reached only by Is
}

func (e *NoAnswerError) Error() string {
	switch {
	case e.Timeout:
		return "no answer from the identity service at " + e.Origin + " in time"
	case errors.Is(e.err, context.Canceled):
		return "interrupted before the identity service at " + e.Origin + " answered"
	}
	return "no answer from the identity service at " + e.Origin + ": " + e.cause
}

// Is reports context.Canceled and context.DeadlineExceeded beneath, without
// unwrapping to the raw cause, whose text is never shown.
func (e *NoAnswerError) Is(target error) bool { return errors.Is(e.err, target) }

func noAnswer(origin string, sent bool, err error, secrets []string) *NoAnswerError {
	cause := err
	var ue *url.Error
	if errors.As(err, &ue) {
		cause = ue.Err // the URL is identity's endpoint; the cause is what matters
	}
	var ne net.Error
	timeout := errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout())
	return &NoAnswerError{Origin: origin, Sent: sent, Timeout: timeout,
		cause: cleanText(redact(cause.Error(), secrets...), maxIdentityText), err: err}
}

// TokenEndpointError is an answer from identity's token endpoint that gray
// cannot use: an OAuth error, another status, a redirect, or a success that
// is not a usable token response. It never holds a token: Description is
// identity's error_description cleaned, redacted and cut to 200 characters,
// and nothing else of the body is kept.
type TokenEndpointError struct {
	Status      int
	Code        string // the OAuth error code, cleaned; "" when the answer had none
	Description string
	Reason      string // why gray could not use the answer, when that is not identity's own error
}

func (e *TokenEndpointError) Error() string {
	var b strings.Builder
	b.WriteString("the identity service answered ")
	b.WriteString(strconv.Itoa(e.Status))
	if e.Code != "" {
		b.WriteString(" " + e.Code)
	}
	if e.Description != "" {
		b.WriteString(": " + e.Description)
	}
	switch {
	case e.Reason != "":
		b.WriteString(" (" + e.Reason + ")")
	case e.Status == http.StatusTooManyRequests:
		b.WriteString(" (too many requests; try again in a minute)")
	case e.Status >= 500:
		b.WriteString(" (a failure on its side; try again in a moment)")
	}
	return b.String()
}

// InvalidGrant reports whether identity answered that the grant is dead:
// 400 invalid_grant, for a refresh token that is unknown, spent, revoked,
// expired or issued to another client, and for a code likewise. It is the
// one answer that ends a sign-in.
func (e *TokenEndpointError) InvalidGrant() bool {
	return e.Status == http.StatusBadRequest && e.Code == "invalid_grant"
}

// tokenAnswer is a successful token response, checked.
type tokenAnswer struct {
	access, refresh string
	expiresIn       int64 // seconds
	scope           string
	hasScope        bool
	// problem says why an answer whose tokens are usable is not a usable
	// answer: a token type other than Bearer, or no expires_in from a
	// second to a day. A sign-in refuses it; a refresh keeps its refresh
	// token, since the old one is spent (refreshTokens).
	problem string
}

// maxExpiresIn bounds expires_in: identity's access tokens last an hour.
const maxExpiresIn = 24 * 60 * 60

// readTokenAnswer checks a's status and body. A status other than 200 is a
// *TokenEndpointError with identity's code and description; a 200 must be
// one JSON object with an access token that is an RFC 6750 bearer token,
// and a refresh token, if any, that is one too. A token_type other than
// Bearer (in any case) or an expires_in that is not from 1 to a day is the
// answer's problem, which the caller decides about. Whether a refresh token
// and the scopes must be there is the caller's to decide too. The access
// token is never parsed. secrets are redacted from identity's text.
func readTokenAnswer(a answer, secrets ...string) (tokenAnswer, error) {
	if a.status != http.StatusOK {
		return tokenAnswer{}, endpointError(a, secrets)
	}
	bad := func(reason string) (tokenAnswer, error) {
		return tokenAnswer{}, &TokenEndpointError{Status: a.status, Reason: reason}
	}
	var raw struct {
		AccessToken  *string         `json:"access_token"`
		TokenType    *string         `json:"token_type"`
		ExpiresIn    json.RawMessage `json:"expires_in"`
		RefreshToken *string         `json:"refresh_token"`
		Scope        *string         `json:"scope"`
	}
	dec := json.NewDecoder(bytes.NewReader(a.body))
	if err := dec.Decode(&raw); err != nil {
		return bad("its answer is not a JSON token response")
	}
	if dec.More() {
		return bad("there is more after its JSON answer")
	}
	if raw.AccessToken == nil || !bearerToken(*raw.AccessToken) {
		return bad("its answer has no usable access token")
	}
	out := tokenAnswer{access: *raw.AccessToken}
	if raw.RefreshToken != nil {
		if *raw.RefreshToken != "" && !bearerToken(*raw.RefreshToken) {
			return bad("its refresh token is not one gray can keep")
		}
		out.refresh = *raw.RefreshToken
	}
	if raw.Scope != nil {
		out.scope, out.hasScope = *raw.Scope, true
	}
	n, err := strconv.ParseInt(string(raw.ExpiresIn), 10, 64)
	switch {
	case raw.TokenType == nil || !strings.EqualFold(*raw.TokenType, "Bearer"):
		out.problem = "its token is not a Bearer token"
	case err != nil || n < 1 || n > maxExpiresIn:
		out.problem = "its answer has no expires_in from 1 second to a day"
	default:
		out.expiresIn = n
	}
	return out, nil
}

// endpointError is the *TokenEndpointError for an answer that is not a
// success.
func endpointError(a answer, secrets []string) *TokenEndpointError {
	e := &TokenEndpointError{Status: a.status}
	if a.status >= 300 && a.status < 400 {
		e.Reason = "it redirects elsewhere, and gray does not follow redirects"
		return e
	}
	var body struct {
		Error            *string `json:"error"`
		ErrorDescription *string `json:"error_description"`
	}
	if json.Unmarshal(a.body, &body) != nil || body.Error == nil || *body.Error == "" {
		if a.status == http.StatusOK {
			e.Reason = "its answer is not a token response"
		}
		return e
	}
	e.Code = cleanText(redact(*body.Error, secrets...), 64)
	if body.ErrorDescription != nil {
		e.Description = cleanText(redact(*body.ErrorDescription, secrets...), maxIdentityText)
	}
	return e
}

// bearerToken reports whether s is an RFC 6750 b64token, the only kind of
// token the API client sends, of at most 16 KiB.
func bearerToken(s string) bool {
	if s == "" || len(s) > 16<<10 {
		return false
	}
	i := 0
	for i < len(s) {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '-' || c == '.' || c == '_' || c == '~' || c == '+' || c == '/' {
			i++
			continue
		}
		break
	}
	for i < len(s) && s[i] == '=' {
		i++
	}
	return i == len(s) && s[0] != '='
}
