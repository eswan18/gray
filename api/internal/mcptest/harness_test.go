// Package mcptest is the MCP server's end-to-end suite: the real
// api.Handler on a test database, idptest minting MCP tokens, and the MCP
// SDK's own client over HTTP with a bearer header, speaking the protocol's
// 2026-07-28 revision and its 2025-11-25 one. It is test files only, and
// nothing imports it.
//
// Every test of the binary shares one database and one server, as clitest
// does, so none runs in parallel (New refuses one), and every assertion is
// scoped to the test's own user: each test signs in as a new person.
package mcptest

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/testdb"
)

// The two protocol revisions a client speaks.
const (
	Modern = "2026-07-28"
	Legacy = "2025-11-25"
)

// Harness is one test's view of the shared server.
type Harness struct {
	T *testing.T
	// DB is the database every test of the binary shares. Its Owner
	// bypasses row-level security: use it only to seed and assert.
	DB *testdb.DB
	// Pool is the server's own pool.
	Pool *db.Pool
	// Ops runs operations on the same database, for seeding and reading
	// back as a user, as the server would.
	Ops *ops.Ops
	IDP *idptest.IDP
	// URL is the server's address; Resource the MCP server's resource,
	// URL followed by /mcp.
	URL, Resource string
	// Server is the server's handler, for a test that makes its own
	// requests.
	Server http.Handler
}

// Option changes the server's configuration before it is built.
type Option func(*config.Config)

// Owners is OWNER_USER_IDS: these identity subjects are the owners, and
// any other may use Gray only once an owner approves it.
func Owners(subs ...string) Option {
	return func(c *config.Config) {
		for _, s := range subs {
			c.OwnerUserIDs = append(c.OwnerUserIDs, uuid.MustParse(s))
		}
	}
}

// New starts the real server, on the shared database, for t, with MCP on:
// APP_BASE_URL is the server's own address and MCP_RESOURCE_URL that
// followed by /mcp.
func New(t *testing.T, opts ...Option) *Harness {
	t.Helper()
	notParallel(t)
	tdb, pool := shared(t)
	var handler http.Handler
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		h := handler
		mu.Unlock()
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	idp := idptest.New(t)
	cfg := config.Config{AppBaseURL: srv.URL, MCPResourceURL: srv.URL + "/mcp", Env: "test", LogLevel: "info",
		DatabaseMaxConns: config.DefaultDatabaseMaxConns, OwnerUserIDs: []uuid.UUID{}}
	idp.Configure(&cfg)
	for _, opt := range opts {
		opt(&cfg)
	}
	o := ops.New(pool)
	h := api.Handler(o, auth.New(cfg, pool, nil), cfg, api.BuildVersion("mcptest"))
	mu.Lock()
	handler = h
	mu.Unlock()
	return &Harness{T: t, DB: tdb, Pool: pool, Ops: ops.New(pool), IDP: idp, URL: srv.URL,
		Resource: cfg.MCPResourceURL, Server: h}
}

// errParallel is New's refusal of a test that runs in parallel.
const errParallel = "mcptest: a test that uses the harness may not call t.Parallel: every server shares one " +
	"pool of database connections, and each server's request limiter assumes it has the pool to itself"

// notParallel fails t at once if it, or a test above it, runs in parallel,
// and makes a later t.Parallel fail (t.Setenv refuses a parallel test).
func notParallel(t *testing.T) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("%s (%v)", errParallel, r)
		}
	}()
	t.Setenv("GRAY_MCPTEST_NOT_PARALLEL", "1")
}

var sharedDB struct {
	mu   sync.Mutex
	tdb  *testdb.DB
	pool *db.Pool
}

// shared returns the shared database, creating it on first use. Without
// Docker, testdb.Fresh skips t, or fails it when GRAY_REQUIRE_DOCKER is 1.
func shared(t *testing.T) (*testdb.DB, *db.Pool) {
	t.Helper()
	sharedDB.mu.Lock()
	defer sharedDB.mu.Unlock()
	if sharedDB.tdb != nil {
		return sharedDB.tdb, sharedDB.pool
	}
	fresh := testdb.Fresh(t)
	// testdb.Fresh closes its pools when the test that made it ends; the
	// shared database outlives it, so it gets pools of its own.
	ctx := context.Background()
	owner, err := pgxpool.New(ctx, fresh.OwnerURL)
	require.NoError(t, err)
	app, err := pgxpool.New(ctx, fresh.AppURL)
	require.NoError(t, err)
	pool, err := db.Open(ctx, fresh.AppURL)
	require.NoError(t, err)
	sharedDB.tdb = &testdb.DB{OwnerURL: fresh.OwnerURL, AppURL: fresh.AppURL, Owner: owner, App: app}
	sharedDB.pool = pool
	return sharedDB.tdb, sharedDB.pool
}

func closeShared() {
	sharedDB.mu.Lock()
	defer sharedDB.mu.Unlock()
	if sharedDB.tdb == nil {
		return
	}
	sharedDB.pool.Close()
	sharedDB.tdb.Owner.Close()
	sharedDB.tdb.App.Close()
	sharedDB.tdb = nil
}

// TestMain closes the shared database's pools once every test has run.
func TestMain(m *testing.M) {
	code := m.Run()
	closeShared()
	os.Exit(code)
}

// Person is one person signed in to Gray through an assistant: a new
// identity subject, a token for the MCP server with the scopes given, and,
// once a tool has run, a Gray user.
type Person struct {
	h     *Harness
	Sub   string
	Token string
}

// NewPerson is a new person whose token grants scope.
func (h *Harness) NewPerson(scope string) *Person {
	sub := idptest.NewSub()
	return &Person{h: h, Sub: sub, Token: h.IDP.MCPToken(h.Resource, sub, scope)}
}

// WithScope is the same person with a token that grants scope instead.
func (p *Person) WithScope(scope string) *Person {
	return &Person{h: p.h, Sub: p.Sub, Token: p.h.IDP.MCPToken(p.h.Resource, p.Sub, scope)}
}

// UserID is the person's Gray user, made by their first tool call, as the
// owner reads it; false when there is none yet.
func (p *Person) UserID() (uuid.UUID, bool) {
	p.h.T.Helper()
	var id uuid.UUID
	err := p.h.DB.Owner.QueryRow(context.Background(), `SELECT id FROM gray.users WHERE idp_user_id = $1`, p.Sub).Scan(&id)
	if err == pgx.ErrNoRows {
		return uuid.Nil, false
	}
	require.NoError(p.h.T, err)
	return id, true
}

// MustUserID is UserID, failing the test when there is none.
func (p *Person) MustUserID() uuid.UUID {
	p.h.T.Helper()
	id, ok := p.UserID()
	require.True(p.h.T, ok, "the person has no Gray user yet")
	return id
}

// bearerClient is an HTTP client that sends token on every request.
func bearerClient(token string) *http.Client {
	return &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.Header.Set("Authorization", "Bearer "+token)
		return http.DefaultTransport.RoundTrip(r)
	})}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Connect opens an SDK client session as p, speaking version.
func (p *Person) Connect(version string) *mcpsdk.ClientSession {
	p.h.T.Helper()
	client := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "mcptest", Version: "1"}, nil)
	transport := &mcpsdk.StreamableClientTransport{Endpoint: p.h.Resource, HTTPClient: bearerClient(p.Token),
		MaxRetries: -1}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	session, err := client.Connect(ctx, transport, &mcpsdk.ClientSessionOptions{ProtocolVersion: version})
	require.NoError(p.h.T, err)
	p.h.T.Cleanup(func() { _ = session.Close() })
	return session
}

// callParams is a call of the tool name with args.
func callParams(name string, args map[string]any) *mcpsdk.CallToolParams {
	return &mcpsdk.CallToolParams{Name: name, Arguments: args}
}

// Call calls the tool name with args through session.
func Call(t *testing.T, session *mcpsdk.ClientSession, name string, args map[string]any) *mcpsdk.CallToolResult {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := session.CallTool(ctx, &mcpsdk.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err, name)
	return res
}

// Text is a result's one text block.
func Text(t *testing.T, res *mcpsdk.CallToolResult) string {
	t.Helper()
	require.Len(t, res.Content, 1)
	tc, ok := res.Content[0].(*mcpsdk.TextContent)
	require.True(t, ok)
	return tc.Text
}

// Out is a successful result's structured content, decoded into T.
func Out[T any](t *testing.T, res *mcpsdk.CallToolResult) T {
	t.Helper()
	require.False(t, res.IsError, "a tool error: %s", Text(t, res))
	b, err := json.Marshal(res.StructuredContent)
	require.NoError(t, err)
	var out T
	require.NoError(t, json.Unmarshal(b, &out))
	return out
}

// Fails is a failed result's text.
func Fails(t *testing.T, res *mcpsdk.CallToolResult) string {
	t.Helper()
	require.True(t, res.IsError, "not a tool error: %s", Text(t, res))
	return Text(t, res)
}

// Post sends body to /mcp with headers, in pairs, as the request's own,
// and returns the response, its body read.
func (h *Harness) Post(body string, headers ...string) (*http.Response, string) {
	h.T.Helper()
	req, err := http.NewRequest(http.MethodPost, h.Resource, strings.NewReader(body))
	require.NoError(h.T, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	require.NoError(h.T, err)
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	require.NoError(h.T, err)
	return res, string(b)
}
