package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/eswan18/gray/api/internal/httpx"
)

const (
	// exchangeTimeout bounds the code exchange at sign-in.
	exchangeTimeout = 15 * time.Second
	// stateBytes and verifierBytes are the random bytes in the OAuth state
	// and the PKCE verifier. 64 bytes is 86 characters of base64url, within
	// RFC 7636's 43 to 128.
	stateBytes    = 32
	verifierBytes = 64
	// maxReturnPath bounds the path a sign-in returns to.
	maxReturnPath = 2048

	callbackPath = "/oauth/callback"
	signInScope  = "openid profile email"

	// Where a failed sign-in sends the browser. Identity's own error text
	// is never passed on.
	pathSignInFailed = "/?error=sign_in_failed"
	pathNotInvited   = "/?error=not_invited"

	msgSignInNotConfigured = "Sign-in is not configured on this server"
)

// Routes registers GET /oauth/login and GET /oauth/callback, the browser's
// sign-in. Register them outside Middleware and CrossSite: they are
// top-level navigations, and they set the session themselves.
func (a *Auth) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /oauth/login", a.handleLogin)
	mux.HandleFunc("GET "+callbackPath, a.handleCallback)
}

func (a *Auth) signInConfigured() bool {
	return a.cfg.IDPClientID != "" && a.cfg.IDPClientSecret != ""
}

func (a *Auth) redirectURI() string { return a.cfg.AppBaseURL + callbackPath }

// redirect answers 307 to path on this app's own origin.
func (a *Auth) redirect(w http.ResponseWriter, path string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Location", a.cfg.AppBaseURL+path)
	w.WriteHeader(http.StatusTemporaryRedirect)
}

// handleLogin is GET /oauth/login?returnUrl=&tz=. It starts the
// authorization code flow with S256 PKCE: it keeps the state, the verifier
// and the return path in cookies for ten minutes, and the browser's time
// zone too when it has the shape of one, signs them all with an expiry in
// oauth_mac, and sends the browser to identity's public address. It asks
// for no resource, so the token's audience is IDP_AUDIENCE.
//
// Anyone may call it as often as they like, so it does nothing costly: a
// few random bytes and two hashes, and no call to identity or the database.
func (a *Auth) handleLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !a.signInConfigured() {
		httpx.WriteError(w, r, &httpx.Error{Status: http.StatusServiceUnavailable, Code: httpx.CodeUnknown,
			Message: msgSignInNotConfigured})
		return
	}
	state, err := a.randomString(stateBytes)
	var verifier string
	if err == nil {
		verifier, err = a.randomString(verifierBytes)
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "auth: could not start a sign-in", "error", err)
		httpx.WriteError(w, r, httpx.Unknown())
		return
	}
	q := r.URL.Query()
	sign := signIn{state: state, verifier: verifier, returnPath: safeReturnPath(q.Get("returnUrl"))}
	if tz := q.Get("tz"); timezoneShapeOK(tz) {
		sign.timezone = tz
	}
	a.setCookie(w, cookieState, sign.state, oauthCookieMaxAge)
	a.setCookie(w, cookieVerifier, sign.verifier, oauthCookieMaxAge)
	a.setCookie(w, cookieReturnURL, sign.returnPath, oauthCookieMaxAge)
	if sign.timezone != "" {
		a.setCookie(w, cookieTimezone, sign.timezone, oauthCookieMaxAge)
	} else {
		a.clearCookie(w, cookieTimezone)
	}
	a.setCookie(w, cookieSignInMAC, a.signInCode(sign, a.now().Add(oauthCookieMaxAge*time.Second)), oauthCookieMaxAge)
	params := url.Values{
		"response_type":         {"code"},
		"client_id":             {a.cfg.IDPClientID},
		"redirect_uri":          {a.redirectURI()},
		"scope":                 {signInScope},
		"state":                 {state},
		"code_challenge":        {pkceChallenge(verifier)},
		"code_challenge_method": {"S256"},
	}
	w.Header().Set("Location", strings.TrimSuffix(a.cfg.IDPPublicURL, "/")+"/oauth/authorize?"+params.Encode())
	w.WriteHeader(http.StatusTemporaryRedirect)
}

// handleCallback is GET /oauth/callback, where identity sends the browser
// back. Before anything else it checks, locally, that the sign-in cookies
// are the ones /oauth/login set and that they have not expired. Then it
// compares the state with its cookie in constant time, checks that the code
// has the shape of identity's codes, takes a call from the budget's
// exchange share, exchanges the code as a confidential client, validates
// the access token as a session token, finds or creates the user of an
// account with access, sets the session cookies and sends the browser to
// the return path.
//
// Every refusal before the exchange is made without calling identity, so a
// flood of made-up callbacks costs identity nothing, and even callbacks
// with genuine sign-in cookies and made-up codes spend at most the
// exchange share of the budget.
//
// The sign-in's own cookies are cleared whatever happens: an attempt is
// spent once it comes back. Every failure sets no session cookie and sends
// the browser to /?error=sign_in_failed; identity's error text is never
// passed on. An account without access is not a failure: it gets its
// session, and no Gray user, and goes to /?error=not_invited, where the
// web app offers to ask for access.
func (a *Auth) handleCallback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	sign, signed := a.readSignIn(r)
	for _, name := range []string{cookieState, cookieVerifier, cookieReturnURL, cookieTimezone, cookieSignInMAC} {
		a.clearCookie(w, name)
	}
	// refuse is a failure decided here, without calling identity. Anyone
	// can cause one, so it is logged at debug level only.
	refuse := func(reason string) {
		slog.DebugContext(ctx, "auth: sign-in refused", "reason", reason)
		a.redirect(w, pathSignInFailed)
	}
	// fail is a failure after a call to identity, which the budget bounds,
	// so it may be logged each time.
	fail := func(reason string, err error) {
		slog.WarnContext(ctx, "auth: sign-in failed", "reason", reason, "error", err)
		a.redirect(w, pathSignInFailed)
	}

	if !signed {
		refuse("the sign-in cookies are missing, changed or expired")
		return
	}
	if q.Has("error") {
		refuse("identity sent an error: " + safeCode(q.Get("error")))
		return
	}
	code, state := q.Get("code"), q.Get("state")
	if state == "" || sign.state == "" || subtle.ConstantTimeCompare([]byte(state), []byte(sign.state)) != 1 {
		refuse("the state is missing or does not match")
		return
	}
	if !identityTokenShape.MatchString(code) {
		refuse("the code is missing, or is not one of identity's codes")
		return
	}
	if sign.verifier == "" {
		refuse("no PKCE verifier")
		return
	}
	if !a.signInConfigured() {
		refuse("no client credentials")
		return
	}
	if !a.budget.take(kindExchange) {
		// Anyone can replay one sign-in's cookies at any rate, so this is
		// logged at most once a second.
		a.logs.log(ctx, slog.LevelWarn, "auth: sign-in refused: the exchange budget is spent")
		a.redirect(w, pathSignInFailed)
		return
	}
	tokens, err := a.exchangeCode(ctx, code, sign.verifier)
	if err != nil {
		fail("the code exchange failed", err)
		return
	}
	sealed, ok := a.sealRefresh(tokens.refresh)
	if !ok {
		fail("could not seal the refresh token", errors.New("no refresh cookie key"))
		return
	}
	claims, err := a.validateSession(ctx, tokens.access)
	if err != nil {
		fail("identity's token was refused", err)
		return
	}
	_, err = a.mapUser(ctx, claims.sub, claims.username, sign.timezone)
	refused := errors.Is(err, errNotInvited)
	if err != nil && !refused {
		level := slog.LevelError
		if errors.Is(err, errLookupBusy) || ctx.Err() != nil {
			level = slog.LevelWarn
		}
		slog.Log(ctx, level, "auth: could not map a sign-in to a Gray user",
			append(lookupErrorAttrs(err), "sub", claims.sub)...)
		a.redirect(w, pathSignInFailed)
		return
	}
	a.setCookie(w, cookieToken, tokens.access, tokenMaxAge(tokens.expiresIn, claims.exp, a.now()))
	a.setCookie(w, cookieRefreshToken, sealed, refreshTokenMaxAge)
	a.setAccount(w, claims.sub)
	// A new sign-in may refresh at once.
	a.clearCookie(w, cookieBackoff)
	if refused {
		// Signed in, without access: the session is kept, so that the
		// page can offer to ask for access (Applicant), and lets the
		// account in once an owner approves it.
		slog.InfoContext(ctx, "auth: signed in without access", "sub", claims.sub)
		a.redirect(w, pathNotInvited)
		return
	}
	slog.InfoContext(ctx, "auth: signed in", "sub", claims.sub)
	// The return path was signed at login; it is checked again all the same.
	a.redirect(w, safeReturnPath(sign.returnPath))
}

// exchangeCode swaps the authorization code for tokens, within
// exchangeTimeout. Its errors hold neither the code nor the verifier.
func (a *Auth) exchangeCode(ctx context.Context, code, verifier string) (tokenResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, a.exchangeTimeout)
	defer cancel()
	status, body, err := a.postToken(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {a.redirectURI()},
		"client_id":     {a.cfg.IDPClientID},
		"client_secret": {a.cfg.IDPClientSecret},
		"code_verifier": {verifier},
	})
	if err != nil {
		return tokenResponse{}, fmt.Errorf("auth: exchange the code: %w", err)
	}
	if status < 200 || status > 299 {
		return tokenResponse{}, fmt.Errorf("auth: exchange the code: identity answered %d%s", status, oauthErrorSuffix(body))
	}
	tokens, err := parseTokenResponse(body)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("auth: exchange the code: %w", err)
	}
	if !identityTokenShape.MatchString(tokens.refresh) {
		return tokenResponse{}, errors.New("auth: exchange the code: the token response has no usable refresh token")
	}
	return tokens, nil
}

// randomString is n random bytes as unpadded base64url.
func (a *Auth) randomString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(a.random, b); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// pkceChallenge is the S256 challenge: the unpadded base64url SHA-256 of
// the verifier.
func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// safeReturnPath returns raw if it is a path on this app's own origin, and
// "/" otherwise. It must start with exactly one "/" (not "//" or "/\",
// which browsers read as another host), hold only printable ASCII and no
// backslash, be at most maxReturnPath bytes, and parse as a URL with no
// scheme, host or user whose decoded path does not start with "//". The
// redirect then puts APP_BASE_URL in front of it, so it cannot leave the
// origin even if these checks missed something.
func safeReturnPath(raw string) string {
	const home = "/"
	if raw == "" || len(raw) > maxReturnPath || raw[0] != '/' {
		return home
	}
	if len(raw) > 1 && (raw[1] == '/' || raw[1] == '\\') {
		return home
	}
	for i := 0; i < len(raw); i++ {
		if c := raw[i]; c <= ' ' || c >= 0x7f || c == '\\' {
			return home
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" ||
		!strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") {
		return home
	}
	return raw
}
