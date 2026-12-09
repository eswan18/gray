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

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/internal/httpx"
)

// Cookie names. These are the logical names; on the wire every one may
// carry the __Host- prefix, as wireName says. Code here uses only the
// logical names, through setCookie, clearCookie, cookieValue and hasCookie,
// which apply the prefix, so no call site can use the wrong one.
const (
	cookieToken        = "token"               // identity's access token
	cookieRefreshToken = "refresh_token"       // identity's refresh token
	cookieAccount      = "account"             // the session's account tag, set and cleared with refresh_token
	cookieBackoff      = "refresh_backoff"     // present while refreshes pause
	cookieState        = "oauth_state"         // sign-in in progress
	cookieVerifier     = "oauth_code_verifier" // sign-in in progress
	cookieReturnURL    = "oauth_return_url"    // sign-in in progress
	cookieTimezone     = "tz"                  // sign-in in progress: the browser's zone
	cookieSignInMAC    = "oauth_mac"           // sign-in in progress: expiry and code over the others
)

// The purposes the client secret keys, each with its own key derived by
// HKDF-SHA256: the secret itself is never a MAC key, and a further use
// gets a further key. Changing IDP_CLIENT_SECRET changes every key, so every
// refresh cookie, account cookie and sign-in in progress stops being
// accepted, and every account's tag changes: everyone signs in again, once,
// in the usual way.
const (
	keyInfoRefresh    = "gray/auth: refresh_token cookie MAC v1"
	keyInfoSignIn     = "gray/auth: sign-in cookies MAC v1"
	keyInfoAccountMAC = "gray/auth: account cookie MAC v1"
	keyInfoAccountTag = "gray/auth: account tag v1"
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

// AccountHeader is the response header that names a cookie caller's account
// by its tag: set on every response to a request signed in by the session
// cookie, never to a bearer request or a request with no caller.
const AccountHeader = "Gray-Account"

// accountTagLength is a tag's length: 22 characters of base64url, 128 bits
// of the HMAC.
const accountTagLength = 22

// accountTag is sub's account tag: the unpadded base64url HMAC-SHA256 of
// the sub under its own key, cut to accountTagLength characters. It names
// one identity user, stably, says nothing of who, and grants nothing:
// nothing accepts it as a credential. ok is false without a key.
func (a *Auth) accountTag(sub uuid.UUID) (string, bool) {
	if a.tagKey == nil {
		return "", false
	}
	return base64.RawURLEncoding.EncodeToString(mac(a.tagKey, sub.String()))[:accountTagLength], true
}

// sealAccount is the account cookie's value for sub: its tag, a dot, and
// the base64url HMAC of the tag. ok is false without a key.
func (a *Auth) sealAccount(sub uuid.UUID) (string, bool) {
	tag, ok := a.accountTag(sub)
	if !ok || a.accountKey == nil {
		return "", false
	}
	return tag + "." + base64.RawURLEncoding.EncodeToString(mac(a.accountKey, tag)), true
}

// setAccount sets the account cookie for sub, with refresh_token's
// lifetime; without a key it sets nothing. Call it only where
// refresh_token is set, so that the two expire together.
func (a *Auth) setAccount(w http.ResponseWriter, sub uuid.UUID) {
	if sealed, ok := a.sealAccount(sub); ok {
		a.setCookie(w, cookieAccount, sealed, refreshTokenMaxAge)
	}
}

// AccountTag is the account tag of the request's account cookie, when this
// server set it, checked in constant time, and "" for anything else: no
// cookie, a changed one, one under another name, or any cookie at all
// when there is no key. It reads neither the database nor identity, so the
// web app's page can carry it at no cost (api's webapp.go). It says whose
// session the browser holds, never that the session is good.
func (a *Auth) AccountTag(r *http.Request) string {
	if a.accountKey == nil {
		return ""
	}
	tag, code, found := strings.Cut(a.cookieValue(r, cookieAccount), ".")
	if !found || !isAccountTag(tag) {
		return ""
	}
	got, err := base64.RawURLEncoding.Strict().DecodeString(code)
	if err != nil || !hmac.Equal(got, mac(a.accountKey, tag)) {
		return ""
	}
	return tag
}

// isAccountTag reports whether s has a tag's shape: accountTagLength
// characters of the base64url alphabet.
func isAccountTag(s string) bool {
	if len(s) != accountTagLength {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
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
		state:      a.cookieValue(r, cookieState),
		verifier:   a.cookieValue(r, cookieVerifier),
		returnPath: a.cookieValue(r, cookieReturnURL),
		timezone:   a.cookieValue(r, cookieTimezone),
	}
	if a.signInKey == nil {
		return signIn{}, false
	}
	exp, code, found := strings.Cut(a.cookieValue(r, cookieSignInMAC), ".")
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

// cookieHostPrefix is the prefix browsers keep for a host's own cookies.
// A browser accepts a __Host- cookie only if it is Secure, has Path=/ and
// has no Domain, and lets no other host, a sibling subdomain included, set
// or overwrite it. Production and staging are sibling subdomains of one
// domain, and staging is less trusted; without the prefix staging could
// plant a session, a refresh backoff or a sign-in in progress on
// production's visitors.
const cookieHostPrefix = "__Host-"

// secureCookies reports whether cookies carry Secure: in production, and
// whenever the app is served over https, so that an https staging server
// never sends a session cookie without it.
func secureCookies(cfg config.Config) bool {
	return cfg.Production || strings.HasPrefix(strings.ToLower(cfg.AppBaseURL), "https://")
}

// wireName is the name a cookie has on the wire: logical with the __Host-
// prefix whenever cookies are Secure, and as it is otherwise (plain-http
// local development, where a browser would refuse a __Host- cookie). It is
// the one place a cookie's name is decided, for setting, clearing and
// reading alike; a read looks only at the name for the current mode, so in
// an https deployment an unprefixed cookie, which anyone on a sibling
// subdomain could have planted, is never even seen.
func wireName(cfg config.Config, logical string) string {
	if secureCookies(cfg) {
		return cookieHostPrefix + logical
	}
	return logical
}

func (a *Auth) secureCookies() bool { return secureCookies(a.cfg) }

func (a *Auth) cookieName(logical string) string { return wireName(a.cfg, logical) }

// CookieNameSet is the wire name of each cookie this package sets.
type CookieNameSet struct {
	Token, RefreshToken, Account, RefreshBackoff          string
	State, CodeVerifier, ReturnURL, Timezone, SignInCheck string
}

// CookieNames returns the names cookies have on the wire under cfg:
// "__Host-token" and so on in any https deployment, "token" and so on
// over plain http. Handlers and tests elsewhere must use it rather than
// write a cookie name themselves.
func CookieNames(cfg config.Config) CookieNameSet {
	return CookieNameSet{
		Token:          wireName(cfg, cookieToken),
		RefreshToken:   wireName(cfg, cookieRefreshToken),
		Account:        wireName(cfg, cookieAccount),
		RefreshBackoff: wireName(cfg, cookieBackoff),
		State:          wireName(cfg, cookieState),
		CodeVerifier:   wireName(cfg, cookieVerifier),
		ReturnURL:      wireName(cfg, cookieReturnURL),
		Timezone:       wireName(cfg, cookieTimezone),
		SignInCheck:    wireName(cfg, cookieSignInMAC),
	}
}

// setCookie writes the cookie with logical name name, under its wire name,
// with the attributes every cookie here shares: Path=/, HttpOnly,
// SameSite=Lax, no Domain, and Secure as secureCookies says. The
// value is percent-encoded, so that any value survives the round trip;
// cookieValue decodes it. A response that sets a cookie is never cached.
func (a *Auth) setCookie(w http.ResponseWriter, name, value string, maxAge int) {
	w.Header().Set("Cache-Control", "no-store")
	http.SetCookie(w, &http.Cookie{
		Name:     a.cookieName(name),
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

// Logout expires the token, refresh_token and account cookies. It writes
// a 204 even if the session expired or Identity is unavailable.
func (a *Auth) Logout(w http.ResponseWriter, r *http.Request) {
	// Even a refused user must be able to sign out. The signed account
	// cookie lets a stale tab detect a switch without contacting Identity.
	if tag := a.AccountTag(r); tag != "" {
		if err := checkPageAccount(r, tag); err != nil {
			w.Header().Set(AccountHeader, tag)
			httpx.WriteError(w, r, err)
			return
		}
	}
	a.clearCookie(w, cookieToken)
	a.clearCookie(w, cookieRefreshToken)
	a.clearCookie(w, cookieAccount)
	w.WriteHeader(http.StatusNoContent)
}

// cookieValue is the value of the request cookie with logical name name,
// read under its wire name only, percent-decoded; "" when the cookie is
// absent, empty or not validly encoded.
func (a *Auth) cookieValue(r *http.Request, name string) string {
	c, err := r.Cookie(a.cookieName(name))
	if err != nil {
		return ""
	}
	v, err := url.PathUnescape(c.Value)
	if err != nil {
		return ""
	}
	return v
}

// hasCookie reports whether the request carries the cookie with logical
// name name, under its wire name, at all.
func (a *Auth) hasCookie(r *http.Request, name string) bool {
	_, err := r.Cookie(a.cookieName(name))
	return err == nil
}
