package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/internal/httpx"
	"github.com/eswan18/gray/api/internal/ops"
)

// newAppEnv is newEnv with cfg.WebDist set to dist, with slog's default
// logger sent to the buffer it returns while the handler is built and until
// the test ends. Tests that use it must not run in parallel (captureLogs).
func newAppEnv(t *testing.T, dist string) (*env, *syncBuffer) {
	t.Helper()
	e := newEnvNoServer(t)
	logs := captureLogs(t)
	e.cfg.WebDist = dist
	e.h = api.Handler(ops.New(e.pool), auth.New(e.cfg, e.pool, nil), e.pool, e.cfg)
	return e, logs
}

// captureStartUp builds a server with change applied to a new env's
// configuration, with slog's default logger sent to the buffer it returns.
// It reaches no database: building one does not.
func captureStartUp(t *testing.T, change func(e *env)) *syncBuffer {
	t.Helper()
	e := &env{t: t, cfg: config.Config{AppBaseURL: appBase, MCPResourceURL: mcpResource,
		IDPPublicURL: "https://identity.test", DatabaseMaxConns: config.DefaultDatabaseMaxConns}}
	change(e)
	logs := captureLogs(t)
	api.Handler(ops.New(nil), auth.New(e.cfg, nil, nil), nil, e.cfg)
	return logs
}

// allMethods are the methods TestServerPathsNeverFallThrough tries.
var allMethods = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "TRACE"}

// With the web app served, no path of the server's own, nor a known path
// called with another method, ever falls through to the app: each answers
// the envelope (checkInvariants), never HTML, whoever asks.
func TestServerPathsNeverFallThrough(t *testing.T) {
	e, _ := newAppEnv(t, api.WriteDist(t))
	clients := []*client{e.anon(), e.sessionClient()}
	check := func(method, path string) {
		t.Helper()
		for _, c := range clients {
			resp := c.do(method, path, nil)
			assert.GreaterOrEqual(t, resp.Code, 400, "%s %s: %s", method, path, resp.Body)
			assert.NotContains(t, resp.Header.Get("Content-Type"), "html", "%s %s", method, path)
			assert.NotContains(t, string(resp.Body), api.DistIndex, "%s %s", method, path)
			assert.Equal(t, "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'",
				resp.Header.Get("Content-Security-Policy"), "%s %s", method, path)
		}
	}

	checked := 0
	for _, r := range api.Routes() {
		path := concrete(r.Path)
		for _, method := range allMethods {
			if method == r.Method || (method == http.MethodHead && r.Method == http.MethodGet) {
				continue
			}
			// A method another route answers on this path is that route's.
			answered := false
			for _, other := range api.Routes() {
				if other.Path == r.Path && (other.Method == method || (method == http.MethodHead && other.Method == http.MethodGet)) {
					answered = true
				}
			}
			if !answered {
				check(method, path)
				checked++
			}
		}
	}
	assert.Greater(t, checked, 150)

	// unknownPaths without the two that are the app's, / and /favicon.ico.
	var serverPaths []string
	for _, p := range unknownPaths {
		if p != "/" && p != "/favicon.ico" {
			serverPaths = append(serverPaths, p)
		}
	}
	require.Len(t, serverPaths, len(unknownPaths)-2)
	paths := slices.Concat(serverPaths, malformedIDPaths(), []string{
		// No route's /.well-known paths: a dot segment is never the app's.
		"/mcp/", "/MCP", "/Mcp", "/mcp/x", "/mcp.js", "/.well-known", "/.well-known/", "/.well-known/x",
		"/.well-known/oauth-protected-resource", "/.well-known/oauth-authorization-server",
		"/.well-known/oauth-protected-resource/mcp/x", "/.WELL-KNOWN/oauth-protected-resource/mcp",
		"/api/internal/nope", "/api/internal/home/x", "/API/internal/home", "/api/internal/home.js", "/API/v1/me", "/Api/v1/tasks", "/Oauth/nope", "/OAUTH/LOGIN",
		"/OAuth", "/API", "/api/x.js", "/api/app-abc123.js", "/oauth/x.png", "/api/v1/tasks/x/y.js",
		"/API/assets/app-abc123.js", "/api/v1/../../assets/app-abc123.js", "/oauth/../theme.js",
		"/api/%2e%2e/theme.js", "/api%2F..%2Ftheme.js", "/api/v1/tasks/%2e%2e/%2e%2e/%2e%2e/",
	})
	for _, path := range paths {
		for _, method := range allMethods {
			check(method, path)
		}
	}
}

// With the app, / and a client-side address are the app's page, with its
// policy and never stored; an asset is served beside it; and the API is as
// it was.
func TestTheAppIsServedBesideTheAPI(t *testing.T) {
	e, _ := newAppEnv(t, api.WriteDist(t))
	browser := e.sessionClient()
	for _, target := range []string{"/", "/task/0123abcd", "/search"} {
		for _, c := range []*client{e.anon(), browser} {
			resp := c.do(http.MethodGet, target, nil)
			require.Equal(t, http.StatusOK, resp.Code, target)
			assert.Equal(t, api.DistIndex, string(resp.Body), target)
			assert.Equal(t, "text/html; charset=utf-8", resp.Header.Get("Content-Type"), target)
			assert.Equal(t, api.AppPolicy(), resp.Header.Get("Content-Security-Policy"), target)
			assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"), target)
		}
	}

	resp := e.anon().do(http.MethodGet, "/assets/app-abc123.js", nil)
	require.Equal(t, http.StatusOK, resp.Code)
	assert.Equal(t, "text/javascript; charset=utf-8", resp.Header.Get("Content-Type"))
	assert.Equal(t, "public, max-age=31536000, immutable", resp.Header.Get("Cache-Control"))
	e.anon().do(http.MethodGet, "/assets/missing.js", nil).requireError(t, http.StatusNotFound, "NOT_FOUND", "Not found")
	e.anon().do(http.MethodGet, "/assets/escape.js", nil).requireError(t, http.StatusNotFound, "NOT_FOUND", "Not found")

	me := browser.do(http.MethodGet, "/api/v1/me", nil)
	require.Equal(t, http.StatusOK, me.Code, "%s", me.Body)
	assert.Equal(t, "application/json; charset=utf-8", me.Header.Get("Content-Type"))
	assert.Equal(t, "no-store", me.Header.Get("Cache-Control"))
	var body map[string]any
	require.NoError(t, json.Unmarshal(me.Body, &body))
	assert.Contains(t, body, "timezone")
	e.anon().do(http.MethodGet, "/api/v1/me", nil).requireError(t, http.StatusUnauthorized, "UNAUTHORIZED")

	// A write to the app's page is NOT_FOUND, never the page.
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		for _, target := range []string{"/", "/task/0123abcd", "/assets/app-abc123.js"} {
			browser.do(method, target, `{}`).requireError(t, http.StatusNotFound, "NOT_FOUND", "Not found")
		}
	}
}

// With no app, an empty WebDist or a missing directory, the app's paths
// are the JSON NOT_FOUND.
func TestNoAppMeansNotFound(t *testing.T) {
	for _, dist := range []string{"", filepath.Join(t.TempDir(), "missing")} {
		e, _ := newAppEnv(t, dist)
		for _, target := range []string{"/", "/task/x", "/search", "/assets/app.js", "/theme.js", "/index.html"} {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				e.anon().do(method, target, nil).requireError(t, http.StatusNotFound, "NOT_FOUND")
			}
		}
		assert.Equal(t, http.StatusOK, e.anon().do(http.MethodGet, "/api/live", nil).Code)
	}
}

// The image's smoke test (scripts/smoke-image.sh) holds the image's page to
// the app's policy and every other response to the API's, each written out
// there as a string: they are exactly the server's.
func TestSmokeTestKnowsTheAppPolicy(t *testing.T) {
	script, err := os.ReadFile(filepath.Join("..", "..", "..", "scripts", "smoke-image.sh"))
	require.NoError(t, err)
	assigned := func(name string) string {
		t.Helper()
		m := regexp.MustCompile(`(?m)^`+name+"=\"([^\"$`\\\\]*)\"$").FindAllSubmatch(script, -1)
		require.Len(t, m, 1, "scripts/smoke-image.sh sets %s once, to a plain double-quoted string", name)
		return string(m[0][1])
	}
	assert.Equal(t, api.AppPolicy(), assigned("app_policy"))

	rec := httptest.NewRecorder()
	httpx.SecurityHeaders(http.NotFoundHandler()).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/nope", nil))
	apiPolicy := rec.Header().Get("Content-Security-Policy")
	require.NotEmpty(t, apiPolicy)
	assert.Equal(t, apiPolicy, assigned("api_policy"))
}

// logLines parses a JSON log, one record a line.
func logLines(t *testing.T, logs *syncBuffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		if line == "" {
			continue
		}
		var rec map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &rec), line)
		out = append(out, rec)
	}
	return out
}

// Handler, which runs once at start-up, says whether the app is served.
func TestTheAppIsLoggedAtStartUp(t *testing.T) {
	dist := api.WriteDist(t)
	_, logs := newAppEnv(t, dist)
	lines := logLines(t, logs)
	require.Len(t, lines, 2, "%s", logs)
	assert.Equal(t, "api: serving MCP", lines[0]["msg"], "the MCP line comes first")
	assert.Equal(t, "INFO", lines[1]["level"])
	assert.Equal(t, "api: serving the web app", lines[1]["msg"])
	assert.Equal(t, dist, lines[1]["web_dist"])

	for _, missing := range []string{filepath.Join(t.TempDir(), "missing"), ""} {
		_, logs := newAppEnv(t, missing)
		lines := logLines(t, logs)
		require.Len(t, lines, 2, "%s", logs)
		assert.Equal(t, "WARN", lines[1]["level"])
		assert.Equal(t, "api: the web app is not served; its pages answer NOT_FOUND", lines[1]["msg"])
		assert.Equal(t, missing, lines[1]["web_dist"])
		assert.Contains(t, lines[1]["reason"], "WEB_DIST")
	}
}

// Handler, which runs once at start-up, says whether it serves MCP, and,
// when not, why (design 6.7): unset, or on another origin, as a preview's
// inherited MCP_RESOURCE_URL is.
func TestMCPIsLoggedAtStartUp(t *testing.T) {
	for _, c := range []struct{ resource, msg, attr, want string }{
		{mcpResource, "api: serving MCP", "resource", mcpResource},
		{"", "api: MCP is off; /mcp answers 503", "reason", "MCP_RESOURCE_URL is not set"},
		{"https://staging.gray.test/mcp", "api: MCP is off; /mcp answers 503", "reason",
			"MCP_RESOURCE_URL is not on APP_BASE_URL's origin"},
	} {
		logs := captureStartUp(t, func(e *env) { e.cfg.MCPResourceURL = c.resource })
		lines := logLines(t, logs)
		require.NotEmpty(t, lines)
		assert.Equal(t, "INFO", lines[0]["level"])
		assert.Equal(t, c.msg, lines[0]["msg"])
		assert.Equal(t, c.want, lines[0][c.attr])
	}

	// A malformed value, as config.Load reads it, turns MCP off and the
	// server still starts; the line says what is wrong, never the value.
	for value, reason := range map[string]string{
		"https://gray.test/mcp/": "MCP_RESOURCE_URL must be an http or https URL whose path is exactly /mcp, " +
			"with no query or fragment",
		"https://u:SENTINEL@gray.test/mcp": "MCP_RESOURCE_URL must not contain a user name or password",
	} {
		vars := map[string]string{"DATABASE_URL": "postgres://localhost/gray", "IDP_BASE_URL": "https://identity.test",
			"IDP_PUBLIC_URL": "https://identity.test", "IDP_AUDIENCE": "gray", "APP_BASE_URL": appBase,
			"MCP_RESOURCE_URL": value}
		cfg, err := config.Load(func(k string) string { return vars[k] })
		require.NoError(t, err, value)
		logs := captureStartUp(t, func(e *env) { e.cfg = cfg })
		lines := logLines(t, logs)
		require.NotEmpty(t, lines)
		assert.Equal(t, "api: MCP is off; /mcp answers 503", lines[0]["msg"], value)
		assert.Equal(t, reason, lines[0]["reason"], value)
		assert.NotContains(t, logs.String(), "SENTINEL")
		assert.NotContains(t, logs.String(), "gray.test/mcp/")
	}
}
