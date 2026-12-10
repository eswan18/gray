package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/httpx"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/testdb"
)

// appBase is the app's origin in every test: https, so cookies are Secure
// and __Host- prefixed, as in production.
const appBase = "https://gray.test"

// mcpResource is the MCP server's resource in every test: APP_BASE_URL
// followed by /mcp, so that /mcp is served.
const mcpResource = appBase + "/mcp"

// mcpRequest is a POST to /mcp as an MCP client of 2025-11-25 sends one,
// with token as its bearer token when there is one.
func mcpRequest(token, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, appBase+"/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-11-25")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}

// listTools is a tools/list request's body.
const listTools = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

// env is one server over its own database and stub identity.
type env struct {
	t    *testing.T
	tdb  *testdb.DB
	idp  *idptest.IDP
	cfg  config.Config
	pool *db.Pool
	h    http.Handler
}

// newEnv builds the server as gray-server serve does, over a fresh
// database (migrated as the non-superuser owner, served as gray_app) and a
// stub identity.
func newEnv(t *testing.T) *env {
	t.Helper()
	e := newEnvNoServer(t)
	e.h = api.Handler(ops.New(e.pool), auth.New(e.cfg, e.pool, nil), e.cfg)
	return e
}

// newOwnedEnv is newEnv with one owner, whose browser session it returns:
// every other identity account then needs an owner's approval.
func newOwnedEnv(t *testing.T, opts ...api.Option) (*env, *client) {
	t.Helper()
	e := newEnvNoServer(t)
	owner := idptest.NewSub()
	e.cfg.OwnerUserIDs = []uuid.UUID{uuid.MustParse(owner)}
	e.h = api.Handler(ops.New(e.pool), auth.New(e.cfg, e.pool, nil), e.cfg, opts...)
	return e, &client{e: e, kind: session, sub: owner, token: e.idp.SessionToken(owner)}
}

// newEnvNoServer is newEnv without the handler, for a test that builds its
// own.
func newEnvNoServer(t *testing.T) *env {
	t.Helper()
	tdb := testdb.Fresh(t)
	idp := idptest.New(t)
	cfg := config.Config{AppBaseURL: appBase, MCPResourceURL: mcpResource, Env: "test", CLIClientID: "gray-cli",
		LogLevel: "info", DatabaseMaxConns: config.DefaultDatabaseMaxConns, OwnerUserIDs: []uuid.UUID{}}
	idp.Configure(&cfg)
	pool, err := db.Open(context.Background(), tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return &env{t: t, tdb: tdb, idp: idp, cfg: cfg, pool: pool}
}

// kind is how a client signs its requests.
type kind int

const (
	anonymous kind = iota
	bearer
	session
)

// client is one signed-in person, or nobody.
type client struct {
	e     *env
	kind  kind
	sub   string
	token string
	// account is a session's account cookie, as the callback set it; ""
	// for none, as for a session from before the cookie existed.
	account string
}

// bearerClient is a CLI user with a new identity and the scope given.
func (e *env) bearerClient(scope string) *client {
	sub := idptest.NewSub()
	return &client{e: e, kind: bearer, sub: sub, token: e.idp.BearerToken(sub, scope)}
}

// user is a CLI user with both scopes.
func (e *env) user() *client { return e.bearerClient("gray:read gray:write") }

// sessionClient is a browser user signed in with a token cookie.
func (e *env) sessionClient() *client {
	sub := idptest.NewSub()
	return &client{e: e, kind: session, sub: sub, token: e.idp.SessionToken(sub)}
}

func (e *env) anon() *client { return &client{e: e, kind: anonymous} }

// sameAs is a client acting as c's person with another kind of credential.
func (c *client) as(k kind, scope string) *client {
	out := &client{e: c.e, kind: k, sub: c.sub}
	switch k {
	case bearer:
		out.token = c.e.idp.BearerToken(c.sub, scope)
	case session:
		out.token = c.e.idp.SessionToken(c.sub)
	}
	return out
}

// newRequest makes a request as c would send it: JSON with a same-origin
// Origin for a browser's write (anonymous or signed in), and its
// credential. body is nil for none,
// a string or []byte as it is, or anything else encoded as JSON.
func (c *client) newRequest(method, target string, body any) *http.Request {
	c.e.t.Helper()
	var r io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		r = strings.NewReader(b)
	case []byte:
		r = bytes.NewReader(b)
	default:
		data, err := json.Marshal(b)
		require.NoError(c.e.t, err)
		r = bytes.NewReader(data)
	}
	req := httptest.NewRequest(method, appBase+target, r)
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("Content-Type", "application/json")
	}
	// A browser, signed in or not, says where a write comes from.
	if c.kind != bearer && method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("Origin", appBase)
	}
	switch c.kind {
	case bearer:
		req.Header.Set("Authorization", "Bearer "+c.token)
	case session:
		req.AddCookie(&http.Cookie{Name: auth.CookieNames(c.e.cfg).Token, Value: c.token})
		if c.account != "" {
			req.AddCookie(&http.Cookie{Name: auth.CookieNames(c.e.cfg).Account, Value: c.account})
		}
	}
	return req
}

// do sends a request as c and checks what every response must hold.
func (c *client) do(method, target string, body any) *response {
	c.e.t.Helper()
	return c.e.serve(c.newRequest(method, target, body))
}

// response is a recorded response.
type response struct {
	Code   int
	Header http.Header
	Body   []byte
	rec    *httptest.ResponseRecorder
}

// serve runs req through the server and checks what every response must
// hold: the security headers, a request id, Cache-Control: no-store under
// /api and /oauth, and, for any status from 400, exactly the documented
// error envelope.
func (e *env) serve(req *http.Request) *response {
	e.t.Helper()
	return serveWith(e.t, e.h, req)
}

func serveWith(t *testing.T, h http.Handler, req *http.Request) *response {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	resp := &response{Code: rec.Code, Header: rec.Header(), Body: rec.Body.Bytes(), rec: rec}
	checkInvariants(t, req, resp)
	return resp
}

var securityHeaders = map[string]string{
	"X-Content-Type-Options":       "nosniff",
	"X-Frame-Options":              "DENY",
	"Referrer-Policy":              "no-referrer",
	"Content-Security-Policy":      "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'",
	"Cross-Origin-Resource-Policy": "same-origin",
}

// checkInvariants is what serve checks of every response. The one page the
// server sends, the web app's index.html (webapp.go), carries the app's own
// policy in place of the API's and is never stored; a path of the server's
// own, /api or /oauth in any case, never answers HTML.
func checkInvariants(t *testing.T, req *http.Request, resp *response) {
	t.Helper()
	page := strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html")
	for name, value := range securityHeaders {
		if name == "Content-Security-Policy" && page {
			value = api.AppPolicy()
		}
		assert.Equal(t, value, resp.Header.Get(name), "%s %s: header %s", req.Method, req.URL.Path, name)
	}
	assert.Regexp(t, `^[0-9a-f]{32}$`, resp.Header.Get("X-Request-Id"), "%s %s", req.Method, req.URL.Path)
	if strings.HasPrefix(req.URL.Path, "/api/") || strings.HasPrefix(req.URL.Path, "/oauth/") {
		assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"), "%s %s", req.Method, req.URL.Path)
	}
	if page {
		assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"), "%s %s: the page", req.Method, req.URL.Path)
	}
	if lower := strings.ToLower(req.URL.Path); lower == "/api" || lower == "/oauth" ||
		strings.HasPrefix(lower, "/api/") || strings.HasPrefix(lower, "/oauth/") {
		assert.False(t, page, "%s %s: a server path never answers HTML", req.Method, req.URL.Path)
	}
	// Only a response to a cookie caller names an account: never one to a
	// bearer request, to a request with no cookie, or a 401, which has no
	// caller.
	if httpx.HasAuthorization(req) || req.Header.Get("Cookie") == "" || resp.Code == http.StatusUnauthorized {
		assert.Empty(t, resp.Header.Values(auth.AccountHeader), "%s %s: %s with no cookie caller",
			req.Method, req.URL.Path, auth.AccountHeader)
	}
	if resp.Code >= 400 {
		checkEnvelope(t, req, resp)
	}
}

// envelope is the error body, exactly.
type envelope struct {
	Error struct {
		Code    string              `json:"code"`
		Message string              `json:"message"`
		Fields  map[string][]string `json:"fields"`
	} `json:"error"`
}

// statusesOf are the statuses each code may come with.
var statusesOf = map[string][]int{
	"VALIDATION_ERROR": {400, 405},
	"UNAUTHORIZED":     {401, 403},
	"NOT_FOUND":        {404},
	"CONFLICT":         {409},
	"BUSY":             {429},
	"TIMEOUT":          {503},
	"DATABASE_ERROR":   {500, 503},
	"UNKNOWN_ERROR":    {500, 503},
}

// checkEnvelope holds an error response to the envelope:
// {"error":{"code","message","fields"?}}, nothing else, a known code that
// fits the status, a message, fields only as a map of lists, and nothing
// from Postgres.
func checkEnvelope(t *testing.T, req *http.Request, resp *response) {
	t.Helper()
	where := req.Method + " " + req.URL.Path
	assert.Equal(t, "application/json; charset=utf-8", resp.Header.Get("Content-Type"), where)
	dec := json.NewDecoder(bytes.NewReader(resp.Body))
	dec.DisallowUnknownFields()
	var env envelope
	if !assert.NoError(t, dec.Decode(&env), "%s: %s", where, resp.Body) {
		return
	}
	var top map[string]map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(resp.Body, &top))
	assert.Len(t, top, 1, where)
	for member := range top["error"] {
		assert.Contains(t, []string{"code", "message", "fields"}, member, where)
	}
	if fields, present := top["error"]["fields"]; present {
		assert.NotEqual(t, "null", string(fields), "%s: fields is left out, never null", where)
	}
	statuses, known := statusesOf[env.Error.Code]
	if assert.True(t, known, "%s: unknown code %q", where, env.Error.Code) {
		assert.Contains(t, statuses, resp.Code, "%s: code %s with status %d", where, env.Error.Code, resp.Code)
	}
	assert.NotEmpty(t, env.Error.Message, where)
	for _, leak := range []string{"SQLSTATE", "pgx", "postgres", "violates", "constraint", "gray.", "goroutine"} {
		assert.NotContains(t, strings.ToLower(string(resp.Body)), strings.ToLower(leak), "%s: %s", where, resp.Body)
	}
}

// errorOf decodes an error response.
func (r *response) errorOf(t *testing.T) envelope {
	t.Helper()
	var env envelope
	require.NoError(t, json.Unmarshal(r.Body, &env), "%s", r.Body)
	return env
}

// decode decodes a success response into v, requiring status 200.
func (r *response) decode(t *testing.T, v any) {
	t.Helper()
	require.Equal(t, http.StatusOK, r.Code, "%s", r.Body)
	require.NoError(t, json.Unmarshal(r.Body, v), "%s", r.Body)
}

// requireError checks an error response's status, code and, when given,
// message.
func (r *response) requireError(t *testing.T, status int, code string, message ...string) envelope {
	t.Helper()
	require.Equal(t, status, r.Code, "%s", r.Body)
	env := r.errorOf(t)
	assert.Equal(t, code, env.Error.Code, "%s", r.Body)
	if len(message) > 0 {
		assert.Equal(t, message[0], env.Error.Message, "%s", r.Body)
	}
	return env
}

// syncBuffer is a bytes.Buffer safe for concurrent writers.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// captureLogs sends slog's default logger to a buffer until the test ends.
// Tests that use it must not run in parallel.
func captureLogs(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	keepLoggers(t)
	slog.SetDefault(slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	return buf
}

// keepLoggers puts back, when the test ends, slog's default logger and the
// log package's output, flags and prefix as they are now. Putting back
// slog's default alone is not enough: slog.SetDefault, given a logger with
// a handler of its own, also sends the log package's output to that
// handler, and setting the original default back does not undo it, since
// that default writes through the log package. Every later log line in the
// test binary, slog's included, would then go to this test's handler,
// where nobody reads it, and a later test's failure would lose its log:
// TestTwentyConcurrentRefreshesMakeOneCall (internal/auth) once failed
// under load with no line saying why.
func keepLoggers(t testing.TB) {
	t.Helper()
	prev, out, flags, prefix := slog.Default(), log.Writer(), log.Flags(), log.Prefix()
	t.Cleanup(func() {
		slog.SetDefault(prev)
		log.SetOutput(out)
		log.SetFlags(flags)
		log.SetPrefix(prefix)
	})
}
