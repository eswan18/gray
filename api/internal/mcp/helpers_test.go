package mcp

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
	"time"

	"github.com/google/uuid"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/httpx"
)

// The unit tests run the real Handler behind a stand-in for the gate, which
// takes the claims from test headers, with a fake Operations that records
// every call: no database, no identity.

const (
	headerScopes = "Test-Scopes"
	headerSub    = "Test-Sub"
	testMetadata = "https://gray.test/.well-known/oauth-protected-resource/mcp"
	testClient   = "https://claude.example/client"

	bothScopes = "gray:read gray:write"
)

// The two protocol revisions a client speaks (design 4).
const (
	modern = "2026-07-28"
	legacy = "2025-11-25"
)

type claimsKey struct{}

// stubGate puts claims on the request from its test headers, as
// auth.MCPGate would from a token.
func stubGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sub, err := uuid.Parse(r.Header.Get(headerSub))
		if err != nil {
			sub = testSub
		}
		c := Claims{Sub: sub, ClientID: testClient, Scopes: strings.Fields(r.Header.Get(headerScopes))}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), claimsKey{}, c)))
	})
}

func stubClaims(ctx context.Context) (Claims, bool) {
	c, ok := ctx.Value(claimsKey{}).(Claims)
	return c, ok
}

var (
	testSub  = uuid.MustParse("6f1c2a8e-2b0c-4a51-9b7e-1f6f0d1d4a10")
	testUser = uuid.MustParse("0b7e2f44-91c1-4b8a-8a51-3c2d9e6f7a20")
)

// world is one test's MCP server: the handler, its fake operations, its
// limiter and how its user lookup went.
type world struct {
	t       *testing.T
	ops     *fakeOps
	slots   *httpx.RequestLimiter
	handler *Handler
	srv     *httptest.Server
	clock   *fakeClock

	mu      sync.Mutex
	lookups int
	order   []string // "user" and "slot" and the ops calls, in order
	userErr error
}

type worldOpts struct {
	slots *httpx.RequestLimiter
	log   *slog.Logger
	// wrap, when set, is the Operations the handler is given, around the
	// fake: a test's own faults.
	wrap func(*fakeOps) Operations
}

func newWorld(t *testing.T, opts ...func(*worldOpts)) *world {
	t.Helper()
	o := worldOpts{slots: httpx.NewRequestLimiter(4, 8, 200*time.Millisecond)}
	for _, f := range opts {
		f(&o)
	}
	w := &world{t: t, slots: o.slots, clock: &fakeClock{t: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)}}
	w.ops = newFakeOps(w)
	var operations Operations = w.ops
	if o.wrap != nil {
		operations = o.wrap(w.ops)
	}
	w.handler = NewHandler(Options{
		Ops:    operations,
		Claims: stubClaims,
		User: func(ctx context.Context) (uuid.UUID, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.lookups++
			w.order = append(w.order, "user")
			if w.userErr != nil {
				return uuid.Nil, w.userErr
			}
			return testUser, nil
		},
		Slots:             w.slots,
		InsufficientScope: func(scopes string) string { return `Bearer error="insufficient_scope", scope="` + scopes + `"` },
		Version:           "test",
		Now:               w.clock.Now,
		Log:               o.log,
	})
	// As internal/api wraps every route: the panic recovery outside.
	w.srv = httptest.NewServer(httpx.Recover(httpx.RequestID(OriginRule(stubGate(w.handler)))))
	t.Cleanup(w.srv.Close)
	return w
}

func (w *world) note(s string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.order = append(w.order, s)
}

func (w *world) calls() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.order...)
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// post sends body to /mcp as a client of revision version would, with the
// headers given in pairs after it.
func (w *world) post(version, scopes, body string, headers ...string) *http.Response {
	w.t.Helper()
	req, err := http.NewRequest(http.MethodPost, w.srv.URL+Path, strings.NewReader(body))
	require.NoError(w.t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if version != "" {
		req.Header.Set("MCP-Protocol-Version", version)
	}
	req.Header.Set(headerScopes, scopes)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Add(headers[i], headers[i+1])
	}
	res, err := w.srv.Client().Do(req)
	require.NoError(w.t, err)
	w.t.Cleanup(func() { _ = res.Body.Close() })
	return res
}

// rpc posts one JSON-RPC request as a 2025-11-25 client would, without an
// initialize first (the server is stateless), and returns the message.
func (w *world) rpc(scopes, method string, params any) map[string]any {
	w.t.Helper()
	msg := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method}
	if params != nil {
		msg["params"] = params
	}
	body, err := json.Marshal(msg)
	require.NoError(w.t, err)
	res := w.post(legacy, scopes, string(body))
	require.Equal(w.t, http.StatusOK, res.StatusCode, readAll(w.t, res))
	var out map[string]any
	require.NoError(w.t, json.Unmarshal([]byte(readAll(w.t, res)), &out))
	return out
}

func readAll(t *testing.T, res *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	res.Body = io.NopCloser(bytes.NewReader(b))
	return string(b)
}

// bearer is an HTTP client that sends the test headers a token stands for.
func headerClient(scopes string, sub uuid.UUID) *http.Client {
	return &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.Header.Set(headerScopes, scopes)
		r.Header.Set(headerSub, sub.String())
		return http.DefaultTransport.RoundTrip(r)
	})}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// connect opens an SDK client session with scopes, speaking version.
func (w *world) connect(version, scopes string) *mcpsdk.ClientSession {
	w.t.Helper()
	client := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "test-client", Version: "1"}, nil)
	transport := &mcpsdk.StreamableClientTransport{Endpoint: w.srv.URL + Path,
		HTTPClient: headerClient(scopes, testSub), MaxRetries: -1, DisableStandaloneSSE: true}
	session, err := client.Connect(context.Background(), transport, &mcpsdk.ClientSessionOptions{ProtocolVersion: version})
	require.NoError(w.t, err)
	w.t.Cleanup(func() { _ = session.Close() })
	return session
}

// callTool calls name with args through session and returns the result.
func callTool(t *testing.T, session *mcpsdk.ClientSession, name string, args map[string]any) *mcpsdk.CallToolResult {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	res, err := session.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err, name)
	return res
}

// textOf is a result's one text block.
func textOf(t *testing.T, res *mcpsdk.CallToolResult) string {
	t.Helper()
	require.Len(t, res.Content, 1)
	tc, ok := res.Content[0].(*mcpsdk.TextContent)
	require.True(t, ok)
	return tc.Text
}

// structured is a successful result's structured content, decoded.
func structured(t *testing.T, res *mcpsdk.CallToolResult) map[string]any {
	t.Helper()
	require.False(t, res.IsError, textOf(t, res))
	b, err := json.Marshal(res.StructuredContent)
	require.NoError(t, err)
	var out map[string]any
	require.NoError(t, json.Unmarshal(b, &out))
	return out
}

// toolError is a failed result's text.
func toolError(t *testing.T, res *mcpsdk.CallToolResult) string {
	t.Helper()
	require.True(t, res.IsError, "not a tool error: %s", textOf(t, res))
	return textOf(t, res)
}

// captureLogs sends slog's default logger, and the log package, to a
// buffer for the rest of the test, and puts both back when it ends
// (api/CLAUDE.md, "Tests": keepLoggers).
func captureLogs(t *testing.T) *syncBuffer {
	t.Helper()
	var buf syncBuffer
	keepLoggers(t)
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	return &buf
}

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

// lines are the buffer's lines that hold s.
func (b *syncBuffer) lines(s string) []string {
	var out []string
	for _, l := range strings.Split(b.String(), "\n") {
		if strings.Contains(l, s) {
			out = append(out, l)
		}
	}
	return out
}

// modernBody is a 2026-07-28 request: params with the per-request _meta
// that revision carries in place of initialize.
func modernBody(id int, method string, params map[string]any) string {
	if params == nil {
		params = map[string]any{}
	}
	params["_meta"] = map[string]any{
		"io.modelcontextprotocol/protocolVersion":    modern,
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "test-client", "version": "1"},
	}
	b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		panic(err)
	}
	return string(b)
}

// modernCall posts a 2026-07-28 tools/call of name with args, its Mcp-Name
// header naming header (name, unless the test says otherwise).
func (w *world) modernCall(scopes, name, header string, args map[string]any) *http.Response {
	w.t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	return w.post(modern, scopes, modernBody(1, "tools/call", map[string]any{"name": name, "arguments": args}),
		"Mcp-Method", "tools/call", "Mcp-Name", header)
}
