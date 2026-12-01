package auth

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Cookie names (design 6.2).
const (
	cookieToken        = "token"               // identity's access token
	cookieRefreshToken = "refresh_token"       // identity's refresh token
	cookieBackoff      = "refresh_backoff"     // present while refreshes pause
	cookieState        = "oauth_state"         // sign-in in progress
	cookieVerifier     = "oauth_code_verifier" // sign-in in progress
	cookieReturnURL    = "oauth_return_url"    // sign-in in progress
	cookieTimezone     = "tz"                  // sign-in in progress: the browser's zone
	cookieSignInMAC    = "oauth_mac"           // sign-in in progress: expiry and code over the others
)

// The purposes the client secret keys, each with its own key derived by
// HKDF-SHA256: the secret itself is never a MAC key, and a further use
// gets a further key. Changing IDP_CLIENT_SECRET changes both keys, so every
// refresh cookie and sign-in in progress stops being accepted: everyone
// signs in again, once, in the usual way.
const (
	keyInfoRefresh = "gray/auth: refresh_token cookie MAC v1"
	keyInfoSignIn  = "gray/auth: sign-in cookies MAC v1"
)

// deriveKey derives the key for info from the client secret; nil when
// there is no secret, which refuses everything the key would check.
func deriveKey(secret, info string) []byte {
	if secret == "" {
		return nil
	}
	key, err := hkdf.Key(sha256.New, []byte(secret), nil, info, sha256.Size)
	if err != nil {
		return nil // cannot happen for a 32-byte key; refusing is the safe answer
	}
	return key
}

// mac is HMAC-SHA256 over fields, each written with its length first, so
// no two different lists of fields give one input.
func mac(key []byte, fields ...string) []byte {
	m := hmac.New(sha256.New, key)
	var n [8]byte
	for _, f := range fields {
		binary.BigEndian.PutUint64(n[:], uint64(len(f)))
		m.Write(n[:])
		m.Write([]byte(f))
	}
	return m.Sum(nil)
}

// sealRefresh is the refresh_token cookie's value for token: the token, a
// dot, and the base64url HMAC of the token. Only a cookie this server set
// can then ever cause a call to identity. ok is false without a key.
func (a *Auth) sealRefresh(token string) (string, bool) {
	if a.refreshKey == nil || token == "" {
		return "", false
	}
	return token + "." + base64.RawURLEncoding.EncodeToString(mac(a.refreshKey, token)), true
}

// openRefresh returns the refresh token from a refresh_token cookie's
// value if this server sealed it, checked in constant time, and the token
// has identity's shape. Anything else, a token with no code or a wrong
// one, or any cookie at all when there is no key, is refused.
func (a *Auth) openRefresh(value string) (string, bool) {
	if a.refreshKey == nil {
		return "", false
	}
	i := strings.LastIndexByte(value, '.')
	if i < 0 {
		return "", false
	}
	token, code := value[:i], value[i+1:]
	got, err := base64.RawURLEncoding.Strict().DecodeString(code)
	if err != nil || !hmac.Equal(got, mac(a.refreshKey, token)) || !identityTokenShape.MatchString(token) {
		return "", false
	}
	return token, true
}

// signIn is a sign-in in progress, as /oauth/login left it in cookies.
type signIn struct {
	state, verifier, returnPath, timezone string
}

// signInCode is the oauth_mac cookie's value: when the sign-in expires, a
// dot, and the base64url HMAC over the expiry and every sign-in cookie.
func (a *Auth) signInCode(s signIn, expires time.Time) string {
	exp := strconv.FormatInt(expires.Unix(), 10)
	return exp + "." + base64.RawURLEncoding.EncodeToString(
		mac(a.signInKey, exp, s.state, s.verifier, s.returnPath, s.timezone))
}

// readSignIn returns the sign-in in progress from r's cookies, if
// /oauth/login set them, unchanged, and less than oauthCookieMaxAge ago.
// The callback calls it before anything else: whoever made up their own
// state and verifier cookies is refused here, without a call.
func (a *Auth) readSignIn(r *http.Request) (signIn, bool) {
	s := signIn{
		state:      cookieValue(r, cookieState),
		verifier:   cookieValue(r, cookieVerifier),
		returnPath: cookieValue(r, cookieReturnURL),
		timezone:   cookieValue(r, cookieTimezone),
	}
	if a.signInKey == nil {
		return signIn{}, false
	}
	exp, code, found := strings.Cut(cookieValue(r, cookieSignInMAC), ".")
	if !found {
		return signIn{}, false
	}
	unix, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || !a.now().Before(time.Unix(unix, 0)) {
		return signIn{}, false
	}
	got, err := base64.RawURLEncoding.Strict().DecodeString(code)
	if err != nil || !hmac.Equal(got, mac(a.signInKey, exp, s.state, s.verifier, s.returnPath, s.timezone)) {
		return signIn{}, false
	}
	return s, true
}

// Cookie lifetimes, in seconds. The token cookie's is the token
// response's expires_in.
const (
	// refreshTokenMaxAge is identity's refresh token lifetime.
	refreshTokenMaxAge = 30 * 24 * 60 * 60
	backoffMaxAge      = 30
	// oauthCookieMaxAge is the lifetime of the oauth_* and tz cookies: a
	// sign-in in progress.
	oauthCookieMaxAge = 600
)

// secureCookies reports whether cookies carry Secure: in production, and
// whenever the app is served over https, so that an https staging server
// never sends a session cookie without it.
func (a *Auth) secureCookies() bool {
	return a.cfg.Production || strings.HasPrefix(strings.ToLower(a.cfg.AppBaseURL), "https://")
}

// setCookie writes a cookie with the attributes every cookie here shares:
// Path=/, HttpOnly, SameSite=Lax, no Domain, and Secure as secureCookies
// says. The
// value is percent-encoded, so that any value survives the round trip;
// cookieValue decodes it. A response that sets a cookie is never cached.
func (a *Auth) setCookie(w http.ResponseWriter, name, value string, maxAge int) {
	w.Header().Set("Cache-Control", "no-store")
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    url.PathEscape(value),
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   a.secureCookies(),
		SameSite: http.SameSiteLaxMode,
	})
}

// clearCookie expires a cookie: the same attributes, an empty value and
// MaxAge -1, which net/http writes as Max-Age=0.
func (a *Auth) clearCookie(w http.ResponseWriter, name string) {
	a.setCookie(w, name, "", -1)
}

// Logout expires the token and refresh_token cookies (design 6.2). It
// writes headers only; the handler answers the request.
func (a *Auth) Logout(w http.ResponseWriter) {
	a.clearCookie(w, cookieToken)
	a.clearCookie(w, cookieRefreshToken)
}

// cookieValue is the request cookie's value, percent-decoded, or "" when
// the cookie is absent, empty or not validly encoded.
func cookieValue(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	v, err := url.PathUnescape(c.Value)
	if err != nil {
		return ""
	}
	return v
}

// hasCookie reports whether the request carries the cookie at all.
func hasCookie(r *http.Request, name string) bool {
	_, err := r.Cookie(name)
	return err == nil
}
