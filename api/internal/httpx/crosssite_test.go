package httpx_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/eswan18/gray/api/internal/httpx"
)

const appBaseURL = "https://gray.example.com"

// passes reports whether CrossSite(base) lets a request through to the
// handler, and checks the refusal's response when it does not.
func passes(t *testing.T, base, method string, header http.Header) bool {
	t.Helper()
	reached := false
	h := httpx.CrossSite(base)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		w.WriteHeader(http.StatusNoContent)
	}))
	r := httptest.NewRequest(method, "/api/v1/tasks", nil)
	for name, values := range header {
		r.Header[name] = values
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if !reached {
		assert.Equal(t, http.StatusForbidden, rec.Code)
		assert.Equal(t, `{"error":{"code":"UNAUTHORIZED","message":"Cross-site request refused"}}`+"\n", rec.Body.String())
	}
	return reached
}

func hdr(pairs ...string) http.Header {
	h := http.Header{}
	for i := 0; i < len(pairs); i += 2 {
		h.Add(pairs[i], pairs[i+1])
	}
	return h
}

func TestCrossSite(t *testing.T) {
	const (
		ct   = "Content-Type"
		json = "application/json"
		sfs  = "Sec-Fetch-Site"
		orig = "Origin"
		auth = "Authorization"
	)
	for _, c := range []struct {
		name   string
		method string
		header http.Header
		pass   bool
	}{
		{"GET with nothing", http.MethodGet, hdr(), true},
		{"GET from another site", http.MethodGet, hdr(sfs, "cross-site", orig, "https://evil.example"), true},
		{"HEAD with nothing", http.MethodHead, hdr(), true},

		{"POST without Content-Type", http.MethodPost, hdr(sfs, "same-origin"), false},
		{"POST as text/plain", http.MethodPost, hdr(ct, "text/plain", sfs, "same-origin"), false},
		{"POST as a form", http.MethodPost, hdr(ct, "application/x-www-form-urlencoded", sfs, "same-origin"), false},
		{"POST as application/jsonx", http.MethodPost, hdr(ct, "application/jsonx", sfs, "same-origin"), false},
		{"POST with an unparseable Content-Type", http.MethodPost, hdr(ct, "application/json; =", sfs, "same-origin"), false},
		{"POST with two Content-Types", http.MethodPost, hdr(ct, json, ct, "text/plain", sfs, "same-origin"), false},

		{"POST with neither header", http.MethodPost, hdr(ct, json), false},
		{"POST same-origin by Sec-Fetch-Site", http.MethodPost, hdr(ct, json, sfs, "same-origin"), true},
		{"POST with a charset", http.MethodPost, hdr(ct, "application/json; charset=utf-8", sfs, "same-origin"), true},
		{"POST with an upper-case media type", http.MethodPost, hdr(ct, "Application/JSON", sfs, "same-origin"), true},
		{"POST same-site", http.MethodPost, hdr(ct, json, sfs, "same-site"), false},
		{"POST cross-site", http.MethodPost, hdr(ct, json, sfs, "cross-site"), false},
		{"POST Sec-Fetch-Site none", http.MethodPost, hdr(ct, json, sfs, "none"), false},
		{"POST Sec-Fetch-Site empty", http.MethodPost, hdr(ct, json, sfs, ""), false},
		{"POST Sec-Fetch-Site upper case", http.MethodPost, hdr(ct, json, sfs, "Same-Origin"), false},
		{"POST two Sec-Fetch-Sites", http.MethodPost, hdr(ct, json, sfs, "same-origin", sfs, "same-origin"), false},

		{"POST same-origin by Origin", http.MethodPost, hdr(ct, json, orig, appBaseURL), true},
		{"POST Origin with the default port", http.MethodPost, hdr(ct, json, orig, "https://gray.example.com:443"), true},
		{"POST Origin in upper case", http.MethodPost, hdr(ct, json, orig, "HTTPS://GRAY.EXAMPLE.COM"), true},
		{"POST Origin of another host", http.MethodPost, hdr(ct, json, orig, "https://evil.example"), false},
		{"POST Origin of a subdomain", http.MethodPost, hdr(ct, json, orig, "https://x.gray.example.com"), false},
		{"POST Origin of a suffix", http.MethodPost, hdr(ct, json, orig, "https://gray.example.com.evil.example"), false},
		{"POST Origin over http", http.MethodPost, hdr(ct, json, orig, "http://gray.example.com"), false},
		{"POST Origin on another port", http.MethodPost, hdr(ct, json, orig, "https://gray.example.com:8443"), false},
		{"POST Origin null", http.MethodPost, hdr(ct, json, orig, "null"), false},
		{"POST Origin empty", http.MethodPost, hdr(ct, json, orig, ""), false},
		{"POST Origin with a path", http.MethodPost, hdr(ct, json, orig, appBaseURL+"/x"), false},
		{"POST Origin with user info", http.MethodPost, hdr(ct, json, orig, "https://u@gray.example.com"), false},
		{"POST two Origins", http.MethodPost, hdr(ct, json, orig, appBaseURL, orig, appBaseURL), false},

		{"POST both same-origin", http.MethodPost, hdr(ct, json, sfs, "same-origin", orig, appBaseURL), true},
		{"POST same-origin but a foreign Origin", http.MethodPost, hdr(ct, json, sfs, "same-origin", orig, "https://evil.example"), false},
		{"POST our Origin but cross-site", http.MethodPost, hdr(ct, json, sfs, "cross-site", orig, appBaseURL), false},

		{"POST with Authorization and no Origin", http.MethodPost, hdr(ct, json, auth, "Bearer t"), true},
		{"POST with Authorization from anywhere", http.MethodPost, hdr(ct, json, auth, "Bearer t", orig, "https://evil.example"), true},
		{"POST with Authorization still needs JSON", http.MethodPost, hdr(ct, "text/plain", auth, "Bearer t"), false},
		{"POST with an empty Authorization", http.MethodPost, hdr(ct, json, auth, ""), false},

		{"PUT", http.MethodPut, hdr(ct, json, sfs, "same-origin"), true},
		{"PATCH without headers", http.MethodPatch, hdr(ct, json), false},
		{"DELETE without Content-Type", http.MethodDelete, hdr(sfs, "same-origin"), false},
		{"DELETE", http.MethodDelete, hdr(ct, json, sfs, "same-origin"), true},
		{"OPTIONS preflight", http.MethodOptions, hdr(orig, "https://evil.example", "Access-Control-Request-Method", "POST"), false},
		{"OPTIONS with nothing", http.MethodOptions, hdr(), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.pass, passes(t, appBaseURL, c.method, c.header))
		})
	}
}

// HasAuthorization is the test CrossSite exempts by: the first
// Authorization header value, trimmed, is not empty.
func TestHasAuthorization(t *testing.T) {
	for _, c := range []struct {
		name   string
		values []string
		want   bool
	}{
		{"none", nil, false},
		{"bearer", []string{"Bearer t"}, true},
		{"any scheme", []string{"Basic x"}, true},
		{"empty", []string{""}, false},
		{"white space", []string{" \t "}, false},
		{"first empty, second set", []string{"", "Bearer t"}, false},
		{"first set, second empty", []string{"Bearer t", ""}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/", nil)
			if c.values != nil {
				r.Header["Authorization"] = c.values
			}
			assert.Equal(t, c.want, httpx.HasAuthorization(r))
			// CrossSite exempts exactly the requests HasAuthorization accepts.
			h := http.Header{"Content-Type": {"application/json"}}
			if c.values != nil {
				h["Authorization"] = c.values
			}
			assert.Equal(t, c.want, passes(t, appBaseURL, http.MethodPost, h))
		})
	}
}

func TestCrossSiteComparesPortsAndLocalhost(t *testing.T) {
	const local = "http://localhost:3000"
	json := "application/json"
	assert.True(t, passes(t, local, http.MethodPost, hdr("Content-Type", json, "Origin", "http://localhost:3000")))
	assert.False(t, passes(t, local, http.MethodPost, hdr("Content-Type", json, "Origin", "http://localhost")))
	assert.False(t, passes(t, local, http.MethodPost, hdr("Content-Type", json, "Origin", "http://127.0.0.1:3000")))

	// An explicit default port on either side is the same origin.
	assert.True(t, passes(t, "http://gray.test:80", http.MethodPost, hdr("Content-Type", json, "Origin", "http://gray.test")))
	assert.True(t, passes(t, "http://[::1]:3000", http.MethodPost, hdr("Content-Type", json, "Origin", "http://[::1]:3000")))
}

// A base URL that is not an origin matches no Origin, so it fails closed.
func TestCrossSiteWithABadBaseURLFailsClosed(t *testing.T) {
	for _, base := range []string{"", "not a url", "gray.example.com", "https://"} {
		t.Run(base, func(t *testing.T) {
			assert.False(t, passes(t, base, http.MethodPost, hdr("Content-Type", "application/json", "Origin", "https://gray.example.com")))
			assert.False(t, passes(t, base, http.MethodPost, hdr("Content-Type", "application/json", "Origin", "null")))
			// Sec-Fetch-Site needs no base URL to compare against.
			assert.True(t, passes(t, base, http.MethodPost, hdr("Content-Type", "application/json", "Sec-Fetch-Site", "same-origin")))
		})
	}
}
