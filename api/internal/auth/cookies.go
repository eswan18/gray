package auth

import (
	"net/http"
	"net/url"
	"strings"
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
)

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
