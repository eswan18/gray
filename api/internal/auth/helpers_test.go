package auth

import (
	"context"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/testdb"
)

const testAppBase = "https://gray.test"

// testMCPResource is the MCP server's resource in every testEnv:
// APP_BASE_URL followed by /mcp, so MCP is on (config.MCPResource).
const testMCPResource = testAppBase + "/mcp"

// testClock is a settable clock that the Auth under test and the stub
// identity share.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func newTestClock() *testClock {
	return &testClock{t: time.Now().Truncate(time.Second)}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// testEnv is an Auth wired to a stub identity and, when the test needs one,
// a real database.
type testEnv struct {
	t     *testing.T
	idp   *idptest.IDP
	tdb   *testdb.DB // nil without a database
	pool  *db.Pool
	cfg   config.Config
	auth  *Auth
	clock *testClock
}

type envOption func(*config.Config)

func withAllowed(ids ...string) envOption {
	return func(c *config.Config) {
		c.AllowedUserIDs = nil
		for _, id := range ids {
			c.AllowedUserIDs = append(c.AllowedUserIDs, uuid.MustParse(id))
		}
	}
}

func baseConfig(idp *idptest.IDP, opts []envOption) config.Config {
	cfg := config.Config{AppBaseURL: testAppBase, MCPResourceURL: testMCPResource, AllowedUserIDs: []uuid.UUID{}}
	idp.Configure(&cfg)
	for _, o := range opts {
		o(&cfg)
	}
	return cfg
}

// newEnv builds an Auth on a fresh database, connected the way the server
// connects: db.Open as gray_app, in exec mode.
func newEnv(t *testing.T, opts ...envOption) *testEnv {
	t.Helper()
	tdb := testdb.Fresh(t)
	pool, err := db.Open(context.Background(), tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	e := newEnvWithPool(t, pool, opts...)
	e.tdb = tdb
	return e
}

// newEnvNoDB builds an Auth whose database cannot be reached, for tests
// that never get as far as the database, or that test its failure.
func newEnvNoDB(t *testing.T, opts ...envOption) *testEnv {
	t.Helper()
	pool, err := db.Open(context.Background(), "postgres://gray_app:unused@127.0.0.1:1/gray?sslmode=disable&connect_timeout=1")
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return newEnvWithPool(t, pool, opts...)
}

func newEnvWithPool(t *testing.T, pool *db.Pool, opts ...envOption) *testEnv {
	t.Helper()
	idp := idptest.New(t)
	clock := newTestClock()
	idp.SetClock(clock.Now)
	cfg := baseConfig(idp, opts)
	a := New(cfg, pool, nil)
	a.nowFn = clock.Now
	// No test built on testEnv is about the user lookup's time limits
	// unless it sets them itself (lookup_test.go), so none races them.
	a.lookupWait, a.lookupTimeout = generousLookupTime, generousLookupTime
	return &testEnv{t: t, idp: idp, pool: pool, cfg: cfg, auth: a, clock: clock}
}

// generousLookupTime is the user lookup's wait for a turn, and its whole
// time, in a test built on testEnv, in place of lookupWait's 2 s and
// lookupTimeout's 5 s. Many tests sign a new user in, which looks the user
// up, in a database the test has just made: under load that first lookup,
// gray.ensure_user and the username's update, took longer than 5 s, the
// lookup's context cancelled its statement (57014), and the request was
// answered 500 with no caller, as TestTwentyConcurrentRefreshesMakeOneCall
// once failed. Those tests are about refreshes, time zones and sign-in,
// not the lookup's limits, which keep their own tests
// (TestALookupWithNoTurnIsBusy, TestTheLookupLimitsAreTheProductions).
const generousLookupTime = time.Minute

// result is what one request through the middleware produced.
type result struct {
	rec    *httptest.ResponseRecorder
	caller *Caller // nil when the request reached the handler anonymous
	called bool    // whether the request reached the handler at all
	names  func(string) string
}

// cookie is the response cookie with logical name name, under its wire
// name.
func (r result) cookie(name string) *http.Cookie {
	for _, c := range r.rec.Result().Cookies() {
		if c.Name == r.names(name) {
			return c
		}
	}
	return nil
}

// serve sends req through Middleware to a handler that records the caller.
func (e *testEnv) serve(req *http.Request) result {
	e.t.Helper()
	res := result{names: e.auth.cookieName}
	h := e.auth.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res.called = true
		if c, ok := CallerFrom(r.Context()); ok {
			res.caller = &c
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	res.rec = httptest.NewRecorder()
	h.ServeHTTP(res.rec, req)
	return res
}

func sessionRequest(method string, cookies ...*http.Cookie) *http.Request {
	req := httptest.NewRequest(method, testAppBase+"/api/v1/tasks", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	return req
}

func bearerRequest(method, token string) *http.Request {
	req := httptest.NewRequest(method, testAppBase+"/api/v1/tasks", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

// tokenCookie is the token cookie, under its wire name.
func (e *testEnv) tokenCookie(token string) *http.Cookie {
	return &http.Cookie{Name: e.auth.cookieName(cookieToken), Value: token}
}

// refreshCookie is the refresh_token cookie this server would set for
// token: sealed with its code.
func (e *testEnv) refreshCookie(token string) *http.Cookie {
	e.t.Helper()
	sealed, ok := e.auth.sealRefresh(token)
	require.True(e.t, ok, "no refresh cookie key")
	return &http.Cookie{Name: e.auth.cookieName(cookieRefreshToken), Value: sealed}
}

// unseal returns the refresh token inside a refresh_token cookie's value.
func (e *testEnv) unseal(value string) string {
	e.t.Helper()
	token, ok := e.auth.openRefresh(value)
	require.True(e.t, ok, "not a refresh cookie this server set")
	return token
}

// userRow reads the gray.users row for an identity sub, as the owner, which
// sees every row. found is false when there is none.
type userRow struct {
	id          uuid.UUID
	timezone    string
	displayName *string
	username    *string
	updatedAt   time.Time
}

func (e *testEnv) userRow(sub string) (userRow, bool) {
	e.t.Helper()
	var u userRow
	err := e.tdb.Owner.QueryRow(context.Background(),
		`SELECT id, timezone, display_name, username, updated_at FROM gray.users WHERE idp_user_id = $1`, sub).
		Scan(&u.id, &u.timezone, &u.displayName, &u.username, &u.updatedAt)
	if err == pgx.ErrNoRows {
		return userRow{}, false
	}
	require.NoError(e.t, err)
	return u, true
}

func (e *testEnv) userCount() int {
	e.t.Helper()
	var n int
	require.NoError(e.t, e.tdb.Owner.QueryRow(context.Background(), `SELECT count(*) FROM gray.users`).Scan(&n))
	return n
}

// assertNoSecrets fails if any of secrets appears in s.
func assertNoSecrets(t *testing.T, s string, secrets ...string) {
	t.Helper()
	for _, secret := range secrets {
		if secret != "" && strings.Contains(s, secret) {
			t.Errorf("%q leaks a secret", s)
		}
	}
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
