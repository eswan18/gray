package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setCookieHeader returns the one Set-Cookie header for name.
func setCookieHeader(t *testing.T, rec *httptest.ResponseRecorder, name string) string {
	t.Helper()
	var found []string
	for _, h := range rec.Header().Values("Set-Cookie") {
		if strings.HasPrefix(h, name+"=") {
			found = append(found, h)
		}
	}
	require.Len(t, found, 1, "Set-Cookie for %s in %v", name, rec.Header().Values("Set-Cookie"))
	return found[0]
}

func attributes(h string) map[string]string {
	out := map[string]string{}
	for i, part := range strings.Split(h, ";") {
		if i == 0 {
			continue
		}
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		out[strings.ToLower(k)] = v
	}
	return out
}

func TestCookieAttributes(t *testing.T) {
	for _, production := range []bool{false, true} {
		e := newEnvNoDB(t, func(c *configT) { c.Production = production })
		rec := httptest.NewRecorder()
		e.auth.setCookie(rec, cookieToken, "value", 3600)
		h := setCookieHeader(t, rec, cookieToken)
		attrs := attributes(h)
		assert.Equal(t, "/", attrs["path"])
		assert.Contains(t, attrs, "httponly")
		assert.Equal(t, "Lax", attrs["samesite"])
		assert.Equal(t, "3600", attrs["max-age"])
		assert.NotContains(t, attrs, "domain")
		_, secure := attrs["secure"]
		assert.Equal(t, production, secure, "Secure only in production")
		assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	}
}

func TestClearingACookieKeepsItsAttributes(t *testing.T) {
	e := newEnvNoDB(t, func(c *configT) { c.Production = true })
	rec := httptest.NewRecorder()
	e.auth.clearCookie(rec, cookieRefreshToken)
	h := setCookieHeader(t, rec, cookieRefreshToken)
	assert.True(t, strings.HasPrefix(h, cookieRefreshToken+"=;"), h)
	attrs := attributes(h)
	assert.Equal(t, "0", attrs["max-age"], "net/http writes MaxAge -1 as Max-Age=0")
	assert.Equal(t, "/", attrs["path"])
	assert.Contains(t, attrs, "httponly")
	assert.Contains(t, attrs, "secure")
	assert.Equal(t, "Lax", attrs["samesite"])
}

func TestCookieValuesArePercentEncoded(t *testing.T) {
	e := newEnvNoDB(t)
	for _, v := range []string{
		"plain", "a b", `a"b`, "a;b", "a,b", `a\b`, "a%b", "a+b=c/d", "é", "/tasks?x=1&y=2#top", "%zz",
	} {
		rec := httptest.NewRecorder()
		e.auth.setCookie(rec, cookieReturnURL, v, oauthCookieMaxAge)
		h := setCookieHeader(t, rec, cookieReturnURL)
		raw := strings.TrimPrefix(strings.SplitN(h, ";", 2)[0], cookieReturnURL+"=")
		assert.NotContains(t, raw, " ")
		assert.NotContains(t, raw, ";")
		assert.NotContains(t, raw, `"`)
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Cookie", cookieReturnURL+"="+raw)
		assert.Equal(t, v, cookieValue(req, cookieReturnURL), "round trip of %q", v)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Cookie", cookieToken+"=%zz")
	assert.Equal(t, "", cookieValue(req, cookieToken), "a value that does not decode is absent")
}

func TestLogoutExpiresBothSessionCookies(t *testing.T) {
	e := newEnvNoDB(t, func(c *configT) { c.Production = true })
	rec := httptest.NewRecorder()
	e.auth.Logout(rec)
	for _, name := range []string{cookieToken, cookieRefreshToken} {
		attrs := attributes(setCookieHeader(t, rec, name))
		assert.Equal(t, "0", attrs["max-age"], name)
		assert.Equal(t, "/", attrs["path"])
		assert.Contains(t, attrs, "httponly")
		assert.Contains(t, attrs, "secure")
	}
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
}
