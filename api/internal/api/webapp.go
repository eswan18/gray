package api

import (
	"bytes"
	"errors"
	"fmt"
	"html"
	"net/http"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/eswan18/gray/api/internal/httpx"
)

// The web app (web design 8.1) is served by the router's fallback: a request
// no route matches comes here, and only GET and HEAD of the app's own paths
// are answered with anything but NOT_FOUND. Every response still passes
// through the outer middleware (security headers, request id, log).

// appPolicy is the Content-Security-Policy of the app's page, index.html. It
// replaces the API's default-src 'none' on that response only: scripts,
// styles, fonts, images, the manifest and requests from this origin, styles
// inline too (the component primitives insert style elements, and a style
// cannot run code), no inline script (the theme's first-paint script is the
// file /theme.js), no framing, no <base>, and forms only to this origin.
// Every other response, a script or a font included, keeps the API's.
const appPolicy = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self'; font-src 'self'; connect-src 'self'; manifest-src 'self'; " +
	"frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

// AppPolicy is appPolicy, for tests outside the package.
func AppPolicy() string { return appPolicy }

const (
	// Vite names everything under assets/ by a hash of its content, so those
	// files never change and may be cached for good.
	cacheImmutable = "public, max-age=31536000, immutable"
	// Other files (the manifest, the icons, theme.js) keep their names
	// across deploys and are revalidated on every use.
	cacheRevalidate = "no-cache"
	// assetsDir is where Vite writes its hashed files.
	assetsDir = "assets"
)

// fileTypes are the files the app serves, by extension, with their
// Content-Type. The image has no system table of types (distroless), so
// each is named here, and a file of any other extension is never served:
// .html among them, so index.html is only ever served as the app's page,
// with its policy, and .map, so a source map left in the build is not.
var fileTypes = map[string]string{
	".js":          "text/javascript; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".woff2":       "font/woff2",
	".svg":         "image/svg+xml",
	".png":         "image/png",
	".ico":         "image/vnd.microsoft.icon",
	".webmanifest": "application/manifest+json",
	".txt":         "text/plain; charset=utf-8",
}

// accountMeta is the element of the built index.html that says whose
// session the browser holds (instant-open design 3.3), exactly as the
// page's source, web/index.html, writes it: serveIndex fills its content
// with the account's tag when the request carries a good account cookie,
// and leaves it empty otherwise. TestTheRepositorysPageHoldsAccountMeta
// holds the source to it.
const accountMeta = `<meta name="gray-account" content="" />`

// accountMetaOpen is accountMeta up to its content's value.
const accountMetaOpen = `<meta name="gray-account" content="`

// webApp is the built web app: a directory no request can leave, and its
// index.html, read once when the server starts, so a deploy (a new
// process) is the only way the page changes. The server only reads it.
type webApp struct {
	root  *os.Root
	index []byte
	// head and tail are index cut where accountMeta's content goes, head
	// ending in accountMetaOpen; both nil when the page does not hold
	// accountMeta exactly once, and it is then served as it is.
	head, tail []byte
	// accountTag is the tag of the request's account cookie, "" for none
	// (auth's AccountTag); nil puts no tag in the page.
	accountTag func(*http.Request) string
}

// openWebApp opens dir, the built web app. It fails, and the server then
// serves no app, when dir is empty or missing or has no regular
// index.html: in tests and under go run, which have not built the app.
func openWebApp(dir string) (*webApp, error) {
	if dir == "" {
		return nil, errors.New("WEB_DIST is empty")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open WEB_DIST: %w", err)
	}
	index, err := readRegular(root, "index.html")
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	app := &webApp{root: root, index: index}
	if bytes.Count(index, []byte(accountMeta)) == 1 {
		at := bytes.Index(index, []byte(accountMeta)) + len(accountMetaOpen)
		app.head, app.tail = index[:at:at], index[at:]
	}
	return app, nil
}

// readRegular reads name from root, which must be a regular file.
func readRegular(root *os.Root, name string) ([]byte, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, fmt.Errorf("WEB_DIST has no %s: %w", name, err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("WEB_DIST's %s is not a regular file", name)
	}
	var b bytes.Buffer
	if _, err := b.ReadFrom(f); err != nil {
		return nil, fmt.Errorf("read WEB_DIST's %s: %w", name, err)
	}
	return b.Bytes(), nil
}

// isServerPath reports whether p is the server's own, /api, /oauth or /mcp
// or a path under one of them, compared ignoring case: no such path ever
// falls through to the app, so an API or MCP client with a wrong URL, in
// any case, is told so in JSON. /.well-known needs no place here: a
// segment that begins with a dot is never the app's (safeName), so a
// client probing /.well-known/oauth-protected-resource, which no route
// has, already reads the JSON 404.
func isServerPath(p string) bool {
	lower := strings.ToLower(p)
	for _, prefix := range []string{"/api", "/oauth", "/mcp"} {
		if lower == prefix || strings.HasPrefix(lower, prefix+"/") {
			return true
		}
	}
	return false
}

// safeName reports whether name, a request's path without its leading
// slash, may name a file: no segment is empty or begins with a dot (so no
// "..", no dot file, no doubled or trailing slash, no absolute path), and
// it holds no backslash or NUL. The empty name is /, the app's page. The
// router has already refused a path that is not clean; this holds without
// it, and os.Root holds what is left (a symlink out of the directory).
func safeName(name string) bool {
	if name == "" {
		return true
	}
	if strings.ContainsAny(name, "\\\x00") {
		return false
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == "" || strings.HasPrefix(seg, ".") {
			return false
		}
	}
	return true
}

// ServeHTTP answers a request no route matched:
//
//   - anything but GET and HEAD, and any server path: NOT_FOUND;
//   - under /assets (or /assets itself): the file, cached for good, or
//     NOT_FOUND, never the page, which would hand a stale tab HTML where it
//     asked for a script;
//   - a path whose last segment has an extension: the file, revalidated on
//     every use, or NOT_FOUND;
//   - any other path, a client-side address such as / or /task/<id>:
//     index.html, never stored, with the app's policy, carrying the
//     account tag of the request's account cookie.
func (a *webApp) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) || isServerPath(r.URL.Path) {
		httpx.WriteError(w, r, httpx.NotFound())
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	switch {
	case !safeName(name):
		httpx.WriteError(w, r, httpx.NotFound())
	case name == assetsDir || strings.HasPrefix(name, assetsDir+"/"):
		a.serveFile(w, r, name, cacheImmutable)
	case strings.Contains(path.Base("/"+name), "."):
		a.serveFile(w, r, name, cacheRevalidate)
	default:
		a.serveIndex(w, r)
	}
}

// serveFile serves name from the directory with cache, or answers
// NOT_FOUND: an unknown extension, a file that is missing or not regular,
// or a path os.Root refuses (one that would leave the directory, a
// symlink that points outside it included). Directories are never listed.
// Range and the conditional headers that would answer 412 or 416 in plain
// text are dropped first, so every error stays the JSON envelope; a 304
// for If-Modified-Since remains.
func (a *webApp) serveFile(w http.ResponseWriter, r *http.Request, name, cache string) {
	ctype, known := fileTypes[strings.ToLower(path.Ext(name))]
	if !known {
		httpx.WriteError(w, r, httpx.NotFound())
		return
	}
	f, err := a.root.Open(name)
	if err != nil {
		httpx.WriteError(w, r, httpx.NotFound())
		return
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		httpx.WriteError(w, r, httpx.NotFound())
		return
	}
	for _, h := range []string{"Range", "If-Range", "If-Match", "If-Unmodified-Since"} {
		r.Header.Del(h)
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", cache)
	http.ServeContent(w, r, "", info.ModTime(), f)
}

// serveIndex answers with the app's page, its accountMeta holding the tag
// of the request's account cookie, if it has a good one. Reading the
// cookie is an HMAC: no database, no call to identity, so the page is
// answered at once whatever the database is doing. The page is never
// stored, so no cache holds one with a tag in it.
func (a *webApp) serveIndex(w http.ResponseWriter, r *http.Request) {
	page := a.index
	if a.head != nil && a.accountTag != nil {
		if tag := a.accountTag(r); tag != "" {
			// A tag is base64url, which needs no escaping; escaped all the
			// same, so that nothing else could ever leave the attribute.
			page = slices.Concat(a.head, []byte(html.EscapeString(tag)), a.tail)
		}
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", appPolicy)
	h.Set("Content-Length", strconv.Itoa(len(page)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(page)
	}
}
