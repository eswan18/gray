package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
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
// sign-in (design 6.2). Register them outside Middleware and CrossSite:
// they are top-level navigations, and they set the session themselves.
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
// zone too when it has the shape of one, and sends the browser to identity's
// public address. It asks for no resource, so the token's audience is
// IDP_AUDIENCE.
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
	a.setCookie(w, cookieState, state, oauthCookieMaxAge)
	a.setCookie(w, cookieVerifier, verifier, oauthCookieMaxAge)
	a.setCookie(w, cookieReturnURL, safeReturnPath(q.Get("returnUrl")), oauthCookieMaxAge)
	if tz := q.Get("tz"); timezoneShapeOK(tz) {
		a.setCookie(w, cookieTimezone, tz, oauthCookieMaxAge)
	} else {
		a.clearCookie(w, cookieTimezone)
	}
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
// back. It checks the state against its cookie in constant time, exchanges
// the code as a confidential client, validates the access token as a
// session token, applies the allowlist, finds or creates the user, sets the
// session cookies and sends the browser to the return path.
//
// The sign-in's own cookies are cleared whatever happens: an attempt is
// spent once it comes back. Every failure sets no session cookie and sends
// the browser to /?error=sign_in_failed, or /?error=not_invited for someone
// off the allowlist; identity's error text is never passed on.
func (a *Auth) handleCallback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	storedState := cookieValue(r, cookieState)
	verifier := cookieValue(r, cookieVerifier)
	returnPath := safeReturnPath(cookieValue(r, cookieReturnURL)) // checked again: the browser holds it
	timezone := cookieValue(r, cookieTimezone)
	for _, name := range []string{cookieState, cookieVerifier, cookieReturnURL, cookieTimezone} {
		a.clearCookie(w, name)
	}
	fail := func(reason string, err error) {
		slog.WarnContext(ctx, "auth: sign-in failed", "reason", reason, "error", err)
		a.redirect(w, pathSignInFailed)
	}

	if q.Has("error") {
		fail("identity sent an error: "+safeCode(q.Get("error")), nil)
		return
	}
	code, state := q.Get("code"), q.Get("state")
	if code == "" || state == "" || storedState == "" ||
		subtle.ConstantTimeCompare([]byte(state), []byte(storedState)) != 1 {
		fail("the code or the state is missing, or the state does not match", nil)
		return
	}
	if verifier == "" {
		fail("no PKCE verifier", nil)
		return
	}
	if !a.signInConfigured() {
		fail("no client credentials", nil)
		return
	}
	tokens, err := a.exchangeCode(ctx, code, verifier)
	if err != nil {
		fail("the code exchange failed", err)
		return
	}
	claims, err := a.validateSession(ctx, tokens.access)
	if err != nil {
		fail("identity's token was refused", err)
		return
	}
	if !a.allowed.allows(claims.sub) {
		slog.InfoContext(ctx, "auth: refused a sign-in not on the allowlist", "sub", claims.sub)
		a.redirect(w, pathNotInvited)
		return
	}
	if _, err := a.mapUser(ctx, claims.sub, claims.username, timezone); err != nil {
		slog.ErrorContext(ctx, "auth: could not map a sign-in to a Gray user", "error", err, "sub", claims.sub)
		a.redirect(w, pathSignInFailed)
		return
	}
	a.setCookie(w, cookieToken, tokens.access, tokenMaxAge(tokens.expiresIn, claims.exp, a.now()))
	if tokens.refresh != "" {
		a.setCookie(w, cookieRefreshToken, tokens.refresh, refreshTokenMaxAge)
	}
	// A new sign-in may refresh at once.
	a.clearCookie(w, cookieBackoff)
	slog.InfoContext(ctx, "auth: signed in", "sub", claims.sub)
	a.redirect(w, returnPath)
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
