package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/httpx"
)

// distIndex is the index.html writeDist writes: like the built page, it
// holds accountMeta once.
const distIndex = `<!doctype html><head>` + accountMeta + `</head><div id="root"></div>`

// outsideSecret is the content of the files outside the built app that its
// symlinks point at: no response may ever carry it.
const outsideSecret = "OUTSIDE-THE-APP-SECRET"

// distFiles are the regular files writeDist writes, by name.
var distFiles = map[string]string{
	"index.html":               distIndex,
	"assets/app-abc123.js":     "console.log('app')\n",
	"assets/app-abc123.css":    "body{margin:0}\n",
	"assets/inter-latin.woff2": "wOF2\x00\x01fontbytes",
	"assets/app-abc123.js.map": `{"version":3}`,
	"assets/sub/inner.js":      "console.log('inner')\n",
	"theme.js":                 "document.documentElement.dataset.theme='light'\n",
	"manifest.webmanifest":     `{"name":"Gray"}`,
	"icons/icon-192.png":       "\x89PNG\r\n\x1a\nicon",
	"icons/.hidden.png":        "\x89PNG\r\n\x1a\nhidden",
	"favicon.ico":              "\x00\x00\x01\x00icon",
	"robots.txt":               "User-agent: *\nDisallow: /\n",
	"other.html":               "<p>other</p>",
	".secret":                  "dot-secret",
	".well-known/x.txt":        "dot-dir",
}

// writeDist makes a built app in a temporary directory and returns it: the
// files of distFiles; assets/sub/ and assets/dir.js/, two directories; and
// symlinks that point outside the directory, assets/escape.js (absolute),
// assets/escape-rel.js (relative, through ..) and assets/out (a directory),
// each skipped where symlinks cannot be made.
func writeDist(t *testing.T) string {
	t.Helper()
	dist := t.TempDir()
	for name, content := range distFiles {
		p := filepath.Join(dist, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
	}
	require.NoError(t, os.MkdirAll(filepath.Join(dist, "assets", "dir.js"), 0o755))

	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.js")
	require.NoError(t, os.WriteFile(secret, []byte(outsideSecret), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(outside, "x.js"), []byte(outsideSecret), 0o644))
	rel, err := filepath.Rel(filepath.Join(dist, "assets"), secret)
	require.NoError(t, err)
	for link, target := range map[string]string{
		"assets/escape.js":     secret,
		"assets/escape-rel.js": rel,
		"assets/out":           outside,
	} {
		if err := os.Symlink(target, filepath.Join(dist, filepath.FromSlash(link))); err != nil {
			t.Logf("no symlink %s: %v", link, err)
		}
	}
	return dist
}

// openTestApp opens dist, closing it when the test ends.
func openTestApp(t *testing.T, dist string) *webApp {
	t.Helper()
	app, err := openWebApp(dist)
	require.NoError(t, err)
	t.Cleanup(func() { _ = app.root.Close() })
	return app
}

// serveReq runs req through app behind the security headers, as Handler
// does.
func serveReq(app *webApp, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	httpx.SecurityHeaders(app).ServeHTTP(rec, req)
	return rec
}

// serveApp sends method target to the app built in dist.
func serveApp(t *testing.T, dist, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	return serveReq(openTestApp(t, dist), httptest.NewRequest(method, "https://gray.test"+target, nil))
}

// apiPolicy is the API's Content-Security-Policy, which every response but
// the app's page keeps.
const apiPolicy = "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"

// requireNotFound holds rec to the JSON NOT_FOUND envelope.
func requireNotFound(t *testing.T, rec *httptest.ResponseRecorder, what string) {
	t.Helper()
	require.Equal(t, http.StatusNotFound, rec.Code, "%s: %s", what, rec.Body)
	assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"), what)
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"), what)
	assert.Equal(t, apiPolicy, rec.Header().Get("Content-Security-Policy"), what)
	var env struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env), "%s: %s", what, rec.Body)
	assert.Equal(t, "NOT_FOUND", env.Error.Code, what)
	assert.NotContains(t, rec.Body.String(), "root", "%s: not the page", what)
	assert.NotContains(t, rec.Body.String(), outsideSecret, what)
}

func TestOpenWebApp(t *testing.T) {
	dist := writeDist(t)
	app := openTestApp(t, dist)
	assert.Equal(t, distIndex, string(app.index))

	noIndex := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(noIndex, "theme.js"), []byte("x"), 0o644))
	indexIsDir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(indexIsDir, "index.html"), 0o755))
	indexEscapes := t.TempDir()
	outside := filepath.Join(t.TempDir(), "index.html")
	require.NoError(t, os.WriteFile(outside, []byte(outsideSecret), 0o644))
	symlinked := os.Symlink(outside, filepath.Join(indexEscapes, "index.html")) == nil
	notADir := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(notADir, []byte("x"), 0o644))

	cases := map[string]string{
		"empty":                "",
		"missing":              filepath.Join(t.TempDir(), "nope"),
		"not a directory":      notADir,
		"no index.html":        noIndex,
		"index.html is a dir":  indexIsDir,
		"index.html leaves it": indexEscapes,
	}
	if !symlinked {
		delete(cases, "index.html leaves it")
	}
	for name, dir := range cases {
		app, err := openWebApp(dir)
		if assert.Error(t, err, name) {
			assert.Contains(t, err.Error(), "WEB_DIST", name)
			assert.NotContains(t, err.Error(), outsideSecret, name)
		}
		assert.Nil(t, app, name)
	}
}

func TestIsServerPath(t *testing.T) {
	for _, p := range []string{"/api", "/api/", "/api/v1/me", "/API/v1/me", "/Api", "/aPI/x.js",
		"/api/internal/home", "/oauth", "/oauth/", "/oauth/login", "/OAuth/x", "/OAUTH", "/mcp", "/MCP", "/mcp/x"} {
		assert.True(t, isServerPath(p), p)
	}
	for _, p := range []string{"/", "", "/apiary", "/api.js", "/oauthx", "/oauth2/x", "/task/abc", "/search",
		"/assets/x.js", "/x/api", "/x/oauth/y", "/mcpx", "/mcp.js"} {
		assert.False(t, isServerPath(p), p)
	}
	// /.well-known is not a server path: a dot segment is never a name the
	// app serves.
	for _, p := range []string{"/.well-known", "/.well-known/oauth-protected-resource", "/.WELL-KNOWN/x"} {
		assert.False(t, isServerPath(p), p)
		assert.False(t, safeName(strings.TrimPrefix(p, "/")), p)
	}
}

func TestSafeName(t *testing.T) {
	for _, name := range []string{"", "task/0123abcd", "assets/app-abc123.js", "a/b/c", "x..y.js"} {
		assert.True(t, safeName(name), "%q", name)
	}
	for _, name := range []string{".secret", "a/.b", "..", "../x.js", "a/../b", "./x", "a/./b", "a\\b", "..\\x.js",
		"a\x00b", "/etc/passwd", "a//b", "a/", ".well-known/x.txt"} {
		assert.False(t, safeName(name), "%q", name)
	}
}

func TestTheAppsPageIsIndexHTML(t *testing.T) {
	dist := writeDist(t)
	for _, target := range []string{"/", "/task/0123abcd", "/task/" + strings.Repeat("a", 36), "/search",
		"/search?q=x", "/a/b/c", "/?error=not_invited"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			rec := serveApp(t, dist, method, target)
			what := method + " " + target
			require.Equal(t, http.StatusOK, rec.Code, what)
			if method == http.MethodGet {
				assert.Equal(t, distIndex, rec.Body.String(), what)
			} else {
				assert.Empty(t, rec.Body.String(), what)
			}
			h := rec.Header()
			assert.Equal(t, strconv.Itoa(len(distIndex)), h.Get("Content-Length"), what)
			assert.Equal(t, "text/html; charset=utf-8", h.Get("Content-Type"), what)
			assert.Equal(t, "no-store", h.Get("Cache-Control"), what)
			assert.Equal(t, appPolicy, h.Get("Content-Security-Policy"), what)
			assert.NotEqual(t, apiPolicy, h.Get("Content-Security-Policy"), what)
			// The other security headers stay.
			assert.Equal(t, "nosniff", h.Get("X-Content-Type-Options"), what)
			assert.Equal(t, "DENY", h.Get("X-Frame-Options"), what)
			assert.Equal(t, "no-referrer", h.Get("Referrer-Policy"), what)
			assert.Equal(t, "same-origin", h.Get("Cross-Origin-Resource-Policy"), what)
			assert.Empty(t, h.Get("Last-Modified"), what)
		}
	}
}

// The app's policy is exactly design 8.1's: nothing from another origin,
// no inline script, no framing, no <base>, forms only to this origin.
func TestTheAppsPolicy(t *testing.T) {
	directives := map[string]string{}
	for _, d := range strings.Split(appPolicy, "; ") {
		name, value, _ := strings.Cut(d, " ")
		_, repeated := directives[name]
		require.False(t, repeated, name)
		directives[name] = value
	}
	assert.Equal(t, map[string]string{
		"default-src":     "'none'",
		"script-src":      "'self'",
		"style-src":       "'self' 'unsafe-inline'",
		"img-src":         "'self'",
		"font-src":        "'self'",
		"connect-src":     "'self'",
		"manifest-src":    "'self'",
		"frame-ancestors": "'none'",
		"base-uri":        "'none'",
		"form-action":     "'self'",
	}, directives)
	assert.Equal(t, appPolicy, AppPolicy())
}

func TestAssetsAreImmutable(t *testing.T) {
	dist := writeDist(t)
	for name, ctype := range map[string]string{
		"assets/app-abc123.js":     "text/javascript; charset=utf-8",
		"assets/app-abc123.css":    "text/css; charset=utf-8",
		"assets/inter-latin.woff2": "font/woff2",
		"assets/sub/inner.js":      "text/javascript; charset=utf-8",
	} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			rec := serveApp(t, dist, method, "/"+name)
			what := method + " " + name
			require.Equal(t, http.StatusOK, rec.Code, what)
			if method == http.MethodGet {
				assert.Equal(t, distFiles[name], rec.Body.String(), what)
			} else {
				assert.Empty(t, rec.Body.String(), what)
			}
			assert.Equal(t, strconv.Itoa(len(distFiles[name])), rec.Header().Get("Content-Length"), what)
			assert.Equal(t, ctype, rec.Header().Get("Content-Type"), what)
			assert.Equal(t, "public, max-age=31536000, immutable", rec.Header().Get("Cache-Control"), what)
			assert.Equal(t, apiPolicy, rec.Header().Get("Content-Security-Policy"), what)
		}
	}
}

func TestOtherFilesRevalidate(t *testing.T) {
	dist := writeDist(t)
	app := openTestApp(t, dist)
	for name, ctype := range map[string]string{
		"theme.js":             "text/javascript; charset=utf-8",
		"manifest.webmanifest": "application/manifest+json",
		"icons/icon-192.png":   "image/png",
		"favicon.ico":          "image/vnd.microsoft.icon",
		"robots.txt":           "text/plain; charset=utf-8",
	} {
		rec := serveReq(app, httptest.NewRequest(http.MethodGet, "https://gray.test/"+name, nil))
		require.Equal(t, http.StatusOK, rec.Code, name)
		assert.Equal(t, distFiles[name], rec.Body.String(), name)
		assert.Equal(t, ctype, rec.Header().Get("Content-Type"), name)
		assert.Equal(t, "no-cache", rec.Header().Get("Cache-Control"), name)
		assert.Equal(t, apiPolicy, rec.Header().Get("Content-Security-Policy"), name)

		modified := rec.Header().Get("Last-Modified")
		require.NotEmpty(t, modified, name)
		req := httptest.NewRequest(http.MethodGet, "https://gray.test/"+name, nil)
		req.Header.Set("If-Modified-Since", modified)
		again := serveReq(app, req)
		assert.Equal(t, http.StatusNotModified, again.Code, name)
		assert.Empty(t, again.Body.String(), name)
		assert.Equal(t, "no-cache", again.Header().Get("Cache-Control"), name)
	}
}

func TestWhatIsNeverServed(t *testing.T) {
	dist := writeDist(t)
	app := openTestApp(t, dist)
	for _, target := range []string{
		// Directories, never listed, and what is missing.
		"/assets", "/assets/sub", "/assets/dir.js", "/assets/out", "/assets/missing.js", "/missing.png",
		"/assets/missing.css", "/assets/app-abc123", "/assets/app-abc123.JS.map",
		// Files of an extension the app does not serve: its page under its
		// own name, other pages, source maps.
		"/index.html", "/INDEX.HTML", "/other.html", "/assets/app-abc123.js.map", "/assets/app-abc123.js%20",
		// Dot files and dot directories.
		"/.secret", "/icons/.hidden.png", "/.well-known/x.txt",
		// Symlinks that leave the directory.
		"/assets/escape.js", "/assets/escape-rel.js", "/assets/out/x.js", "/assets/out/secret.js",
		// Paths that would leave it, encoded or not, and other tricks the
		// router refuses before the app sees them (defence in depth).
		"/../x.js", "/assets/../../x.js", "/%2e%2e/x.js", "/assets/%2e%2e/%2e%2e/x.js", "/assets/..%2f..%2fx.js",
		"/assets/%2e%2e%2f%2e%2e%2fx.js", "/assets/./app-abc123.js", "/./theme.js", "//etc/passwd.txt",
		"/assets//app-abc123.js", "/a\\b", "/a%5Cb", "/assets%5Capp-abc123.js", "/..%5Ctheme.js",
		"/x%00", "/assets/app-abc123.js%00", "/theme.js%00.png",
		// The server's own paths, in any case.
		"/api", "/api/v1/me", "/API/v1/ME", "/oauth/login", "/OAuth/callback", "/api/app.js", "/oauth/x.png",
	} {
		requireNotFound(t, serveReq(app, httptest.NewRequest(http.MethodGet, "https://gray.test"+target, nil)), target)
	}
	// A path ending in a slash, which the router refuses too.
	for _, target := range []string{"/task/", "/assets/", "/search/", "/icons/"} {
		requireNotFound(t, serveReq(app, httptest.NewRequest(http.MethodGet, "https://gray.test"+target, nil)), target)
	}
	// A directory outside /assets whose name has no extension is a
	// client-side address like any other: the page, never a listing.
	rec := serveReq(app, httptest.NewRequest(http.MethodGet, "https://gray.test/icons", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, distIndex, rec.Body.String())
	assert.Equal(t, appPolicy, rec.Header().Get("Content-Security-Policy"))
}

// Range and the preconditions that would answer 412 or 416 in plain text
// are ignored: the whole file, 200.
func TestRangeAndPreconditionsAreIgnored(t *testing.T) {
	dist := writeDist(t)
	app := openTestApp(t, dist)
	const name = "assets/app-abc123.js"
	for header, value := range map[string]string{
		"Range":               "bytes=0-3",
		"If-Range":            "Mon, 01 Jan 1990 00:00:00 GMT",
		"If-Match":            `"x"`,
		"If-Unmodified-Since": "Mon, 01 Jan 1990 00:00:00 GMT",
	} {
		for _, rng := range []string{"", "bytes=0-3", "bytes=9999-", "bytes=x"} {
			req := httptest.NewRequest(http.MethodGet, "https://gray.test/"+name, nil)
			req.Header.Set(header, value)
			if rng != "" {
				req.Header.Set("Range", rng)
			}
			rec := serveReq(app, req)
			what := header + ": " + value + " Range: " + rng
			require.Equal(t, http.StatusOK, rec.Code, what)
			assert.Equal(t, distFiles[name], rec.Body.String(), what)
			assert.Equal(t, "text/javascript; charset=utf-8", rec.Header().Get("Content-Type"), what)
			assert.Empty(t, rec.Header().Get("Content-Range"), what)
		}
	}
}

func TestOnlyGetAndHead(t *testing.T) {
	dist := writeDist(t)
	app := openTestApp(t, dist)
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE", "OPTIONS", "TRACE", "PROPFIND"} {
		for _, target := range []string{"/", "/task/x", "/search", "/assets/app-abc123.js", "/theme.js"} {
			req := httptest.NewRequest(method, "https://gray.test"+target, strings.NewReader(`{}`))
			req.Header.Set("Content-Type", "application/json")
			requireNotFound(t, serveReq(app, req), method+" "+target)
		}
	}
}

// The app reads index.html once: a change on disk after the server starts
// is not served until it restarts.
func TestTheIndexIsReadOnce(t *testing.T) {
	dist := writeDist(t)
	app := openTestApp(t, dist)
	require.NoError(t, os.WriteFile(filepath.Join(dist, "index.html"), []byte("changed"), 0o644))
	rec := serveReq(app, httptest.NewRequest(http.MethodGet, "https://gray.test/", nil))
	assert.Equal(t, distIndex, rec.Body.String())
}

// pageWithTag is distIndex with tag in its accountMeta.
func pageWithTag(tag string) string {
	return strings.Replace(distIndex, accountMeta, `<meta name="gray-account" content="`+tag+`" />`, 1)
}

// tagFromHeader is an account tag function for the tests: the request's
// X-Test-Tag, standing for the tag of a good account cookie.
func tagFromHeader(r *http.Request) string { return r.Header.Get("X-Test-Tag") }

// pageRequest is method / carrying tag, if any.
func pageRequest(method, target, tag string) *http.Request {
	req := httptest.NewRequest(method, "https://gray.test"+target, nil)
	if tag != "" {
		req.Header.Set("X-Test-Tag", tag)
	}
	return req
}

// The page carries the tag of the request's account cookie in its
// accountMeta, and an empty one without; either way never stored, with the
// app's policy, and a Content-Length of its own, for HEAD too.
func TestThePageCarriesTheAccountTag(t *testing.T) {
	dist := writeDist(t)
	app := openTestApp(t, dist)
	app.accountTag = tagFromHeader
	const tag = "AbCdEfGhIjKlMnOpQr-_09"
	for _, target := range []string{"/", "/task/0123abcd", "/search"} {
		for _, c := range []struct{ sent, want string }{{tag, pageWithTag(tag)}, {"", distIndex}} {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				rec := serveReq(app, pageRequest(method, target, c.sent))
				what := method + " " + target + " tag " + c.sent
				require.Equal(t, http.StatusOK, rec.Code, what)
				h := rec.Header()
				assert.Equal(t, strconv.Itoa(len(c.want)), h.Get("Content-Length"), what)
				assert.Equal(t, "text/html; charset=utf-8", h.Get("Content-Type"), what)
				assert.Equal(t, "no-store", h.Get("Cache-Control"), what)
				assert.Equal(t, appPolicy, h.Get("Content-Security-Policy"), what)
				if method == http.MethodGet {
					assert.Equal(t, c.want, rec.Body.String(), what)
				} else {
					assert.Empty(t, rec.Body.String(), what)
				}
			}
		}
	}
	// The page read at start-up is unchanged: the next request without a
	// tag gets the empty one.
	assert.Equal(t, distIndex, string(app.index))
	assert.Equal(t, distIndex, serveReq(app, pageRequest(http.MethodGet, "/", "")).Body.String())

	// Escaped, whatever the function gives, though a tag needs none.
	rec := serveReq(app, pageRequest(http.MethodGet, "/", `x" onload="y<&>'`))
	assert.Equal(t, pageWithTag(`x&#34; onload=&#34;y&lt;&amp;&gt;&#39;`), rec.Body.String())
	assert.Equal(t, strconv.Itoa(rec.Body.Len()), rec.Header().Get("Content-Length"))

	// Only the page: a file and a 404 carry no tag.
	for _, target := range []string{"/theme.js", "/assets/app-abc123.js", "/assets/missing.js"} {
		assert.NotContains(t, serveReq(app, pageRequest(http.MethodGet, target, tag)).Body.String(), tag, target)
	}
}

// A page without accountMeta exactly once, as a test's own minimal build
// may be, is served as it is, tag or not; so is any page when the server
// has no tag function.
func TestAPageWithoutThePlaceholderIsServedAsItIs(t *testing.T) {
	for name, index := range map[string]string{
		"none":                    `<!doctype html><div id="root"></div>`,
		"twice":                   `<!doctype html>` + accountMeta + accountMeta + `<div id="root"></div>`,
		"another form":            `<!doctype html><meta name="gray-account" content=""><div id="root"></div>`,
		"another account's value": `<!doctype html><meta name="gray-account" content="x" /><div id="root"></div>`,
	} {
		dist := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dist, "index.html"), []byte(index), 0o644))
		app := openTestApp(t, dist)
		app.accountTag = tagFromHeader
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			rec := serveReq(app, pageRequest(method, "/", "AbCdEfGhIjKlMnOpQr-_09"))
			require.Equal(t, http.StatusOK, rec.Code, name)
			assert.Equal(t, strconv.Itoa(len(index)), rec.Header().Get("Content-Length"), name)
			if method == http.MethodGet {
				assert.Equal(t, index, rec.Body.String(), name)
			}
		}
	}
	app := openTestApp(t, writeDist(t))
	assert.Equal(t, distIndex, serveReq(app, pageRequest(http.MethodGet, "/", "AbCdEfGhIjKlMnOpQr-_09")).Body.String(),
		"no tag function")
}

// The page's source holds accountMeta exactly once, byte for byte, so the
// built page has the place the server fills: the Go constant and the page
// cannot drift apart.
func TestTheRepositorysPageHoldsAccountMeta(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("..", "..", "..", "web", "index.html"))
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(string(page), accountMeta),
		"web/index.html holds %s exactly once", accountMeta)
	assert.Equal(t, 1, strings.Count(string(page), `name="gray-account"`), "and no other gray-account element")
}
