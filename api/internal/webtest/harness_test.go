package webtest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/report"
	"github.com/eswan18/gray/api/internal/report/reporttest"
	"github.com/eswan18/gray/api/internal/testdb"
)

// Harness is the real server, serving the built app over the shared test
// database with a stub identity, and a browser with one tab open, which
// Harness's own Tab methods act in (h.Go, h.SignIn, h.Click and the rest).
// NewTab opens another, in a browser context of its own: another person.
//
//	h := webtest.New(t)
//	alice := h.SignIn("alice")          // through /oauth/login, the stub identity and back
//	h.Go("/")
//	h.Click(Button("Sign out"))
//	bob := h.NewTab()                   // a second person, with cookies of their own
//	bob.SignIn("bob")
//
// Every test gets its own server, stub identity and browser, and signs in
// as users of its own, so tests are isolated though they share one
// database: assert only on the rows of the test's own users (through Ops,
// as the user, or DB.Owner scoped to them). Tests that use the harness may
// not run in parallel (t.Parallel): every server shares one pool of
// database connections, and each server's request limiter assumes it has
// the pool to itself. New fails such a test at once.
type Harness struct {
	*Tab // the first tab

	T *testing.T
	// DB is the database every test of the binary shares. Its Owner
	// bypasses row-level security: use it only to seed and assert.
	DB *testdb.DB
	// Ops is the server's operations over the shared pool, for seeding and
	// reading as a user, through row-level security.
	Ops *ops.Ops
	IDP *idptest.IDP
	// Config is the server's configuration: cookie names come from it
	// (auth.CookieNames), since they differ between http and https.
	Config config.Config
	// URL is the server's origin, http://127.0.0.1:<port>, which is
	// APP_BASE_URL too, so the cross-site rule and the cookies behave as in
	// production.
	URL string
	// Dist is the built app the server serves (WEB_DIST).
	Dist string
	// Proxy stands between the server and the database once Cold has made
	// the server cold, nil before: asleep, it holds every new connection
	// until it wakes, as a database platform holds one while it wakes a
	// suspended compute (testdb.Proxy).
	Proxy *testdb.Proxy

	browser context.Context
	w       *world
	// handler is what the server serves, swapped by Cold; warm is the one
	// New made, over the shared pool.
	handler *atomic.Pointer[http.Handler]
	warm    http.Handler
	// coldPool is the pool of the server Cold made last; retiring counts
	// the pools it replaced that are still closing.
	coldPool *db.Pool
	retiring sync.WaitGroup
	// serverOpts are what every handler the harness makes is built with:
	// the reporter, when Reports gave one.
	serverOpts []api.Option
}

// world is what the server saw: every request, for the checks that no
// request carried a credential the page should not have, and how many API
// requests it was answering at once, for the app's cap.
type world struct {
	mu       sync.Mutex
	requests []served
	apiOpen  int
	apiMax   int
	// signInMu makes one sign-in at a time: the stub identity signs in as
	// whoever SignInAs last named.
	signInMu sync.Mutex
}

// served is one request the server received.
type served struct {
	Method, Path  string
	Authorization bool // it carried an Authorization header
	ContentType   string
	SecFetchSite  string
}

// Option changes the server before it starts.
type Option func(*setup)

// setup is what Options change: the server's configuration, and the fake
// ingest its reports go to, if any.
type setup struct {
	cfg    *config.Config
	ingest *reporttest.Ingest
}

// Owners is OWNER_USER_IDS: these identity user ids are the owners, and
// any other may use Gray only once an owner approves it.
func Owners(subs ...string) Option {
	return func(s *setup) {
		for _, sub := range subs {
			s.cfg.OwnerUserIDs = append(s.cfg.OwnerUserIDs, uuid.MustParse(sub))
		}
	}
}

// Reports turns the server's reports on, sent to the fake ingest in: a
// reporter of the harness's own, as gray-server makes one from SENTRY_DSN,
// with the harness's address as the app's, closed when the test ends.
// Without it reporting is off, as with no DSN.
func Reports(in *reporttest.Ingest) Option {
	return func(s *setup) { s.ingest = in }
}

// New starts the real server (api.Handler, as gray-server serve builds it,
// over the shared database, with WEB_DIST the built app) on a loopback
// port, a stub identity whose sign-in page the browser reaches, and the
// pinned browser with one tab. It skips the test, or fails it as the
// package says, when the built app, the browser or Docker is missing, and
// before starting anything.
func New(t *testing.T, opts ...Option) *Harness {
	t.Helper()
	notParallel(t)
	start := time.Now()
	dist := requireDist(t)
	pinned := requireBrowser(t)
	tdb, pool := shared(t)

	w := &world{}
	var handler atomic.Pointer[http.Handler]
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		defer w.record(r)()
		(*handler.Load()).ServeHTTP(rw, r)
	}))
	t.Cleanup(srv.Close)

	idp := idptest.New(t)
	// The browser goes to the stub's own address to sign in.
	idp.Issuer = idp.URL()
	// Identity names itself in the redirect back, as it always does.
	idp.AuthorizationResponseIss = true

	cfg := config.Config{AppBaseURL: srv.URL, Env: "test", LogLevel: "info", WebDist: dist,
		DatabaseMaxConns: config.DefaultDatabaseMaxConns, OwnerUserIDs: []uuid.UUID{}}
	idp.Configure(&cfg)
	set := setup{cfg: &cfg}
	for _, opt := range opts {
		opt(&set)
	}
	var serverOpts []api.Option
	if set.ingest != nil {
		dsn, err := report.ParseDSN(set.ingest.DSN())
		if err != nil {
			t.Fatalf("webtest: the fake ingest's DSN: %v", err)
		}
		r := report.New(report.Options{DSN: dsn, Version: "webtest", Environment: "test", AppBaseURL: srv.URL})
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			r.Close(ctx)
		})
		serverOpts = append(serverOpts, api.Reports(r))
	}
	o := ops.New(pool)
	h := api.Handler(o, auth.New(cfg, pool, nil), cfg, serverOpts...)
	handler.Store(&h)

	harness := &Harness{T: t, DB: tdb, Ops: o, IDP: idp, Config: cfg, URL: srv.URL, Dist: dist, w: w,
		handler: &handler, warm: h, serverOpts: serverOpts}
	harness.browser = startBrowser(t, testContext(t), pinned)
	harness.Tab = newTab(t, harness, harness.browser)
	t.Logf("webtest: the server and the browser are ready after %s", time.Since(start).Round(time.Millisecond))
	return harness
}

// testContext ends 30 seconds before the test binary's deadline (go test
// -timeout), so that a test that hangs fails, its browser and servers
// stopped by their cleanups, before go test's timeout kills the binary
// with no cleanup at all.
func testContext(t *testing.T) context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	if deadline, ok := t.Deadline(); ok {
		ctx, cancel = context.WithDeadline(context.Background(), deadline.Add(-30*time.Second))
	}
	t.Cleanup(cancel)
	return ctx
}

// NewTab opens another tab in a browser context of its own: no cookies,
// storage or cache in common with any other tab, as another person's
// browser.
func (h *Harness) NewTab(opts ...TabOption) *Tab {
	h.T.Helper()
	return newTab(h.T, h, h.browser, opts...)
}

// generousConnect is the cold server's connect_timeout for a flow that
// wakes the database at a step of its own: far longer than any step, so
// that only the wake ends a connection's wait. A flow that needs the
// database not to answer in time gives Cold a short one instead.
const generousConnect = time.Minute

// Cold makes the server cold, as after five quiet minutes: from the next
// request on it is a new handler, over a pool of its own that holds no
// connection, reaching the database through h.Proxy (made, awake, on the
// first call), with an empty cache of users (a new auth), so that its first
// request looks its caller up in the database and opens a connection.
// connect is that pool's connect_timeout. The proxy keeps its state: a
// flow puts it to sleep (h.Proxy.Sleep) and wakes it at a step it chooses,
// and asserts its counts (Stats), never times (api/CLAUDE.md, "Tests").
//
// The sign-in's routes (/oauth/) stay on the warm server, over the shared
// pool, with the same configuration and so the same cookie keys: a sign-in
// maps its user in the database before the page loads, and a flow can then
// sign someone in while the proxy sleeps and watch what their page shows
// before the database answers it. Neither the server's own limits nor the
// client's change: a request the proxy holds is answered TIMEOUT after the
// server's (a user's lookup, 8 seconds; a request, 10), and the client
// sends it once more, so a flow's steps while the proxy sleeps take less
// than that.
//
// A pool Cold replaces closes once the requests it is answering end. When
// the test ends the server is warm again, the proxy awake, and every pool
// closed.
func (h *Harness) Cold(connect time.Duration) *testdb.Proxy {
	h.T.Helper()
	if h.Proxy == nil {
		h.Proxy = testdb.NewProxy(h.T, h.DB.AppURL)
	}
	u, err := url.Parse(h.Proxy.URL(h.DB.AppURL))
	if err != nil {
		h.T.Fatalf("webtest: the proxy's URL: %v", err)
	}
	q := u.Query()
	q.Set("connect_timeout", strconv.Itoa(max(1, int(connect/time.Second))))
	u.RawQuery = q.Encode()
	pool, err := db.Open(context.Background(), u.String())
	if err != nil {
		h.T.Fatalf("webtest: the cold server's pool: %v", err)
	}
	cold := api.Handler(ops.New(pool), auth.New(h.Config, pool, nil), h.Config, h.serverOpts...)
	warm := h.warm
	var served http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/oauth/") {
			warm.ServeHTTP(w, r)
			return
		}
		cold.ServeHTTP(w, r)
	})
	h.handler.Store(&served)
	if h.coldPool == nil {
		proxy := h.Proxy
		h.T.Cleanup(func() {
			h.handler.Store(&h.warm)
			proxy.Wake()
			h.coldPool.Close()
			h.retiring.Wait()
		})
	} else {
		// The pool replaced serves no new request: it closes once those
		// it is answering end, which a sleeping proxy may hold.
		old := h.coldPool
		h.retiring.Add(1)
		go func() {
			defer h.retiring.Done()
			old.Close()
		}()
	}
	h.coldPool = pool
	return h.Proxy
}

// Served is every request the server received, in order.
func (h *Harness) Served() []served {
	h.w.mu.Lock()
	defer h.w.mu.Unlock()
	return append([]served(nil), h.w.requests...)
}

// MaxAPIInFlight is the most requests under /api/ the server was answering
// at once.
func (h *Harness) MaxAPIInFlight() int {
	h.w.mu.Lock()
	defer h.w.mu.Unlock()
	return h.w.apiMax
}

// WaitAPIIdle waits until the server is answering no request under /api/:
// before a test opens another page, whose client starts with its own cap,
// so that the page left behind is not still being answered beside it.
func (h *Harness) WaitAPIIdle() {
	h.T.Helper()
	h.waitUntil("the server to be answering no API request", func(context.Context) (bool, error) {
		h.w.mu.Lock()
		defer h.w.mu.Unlock()
		return h.w.apiOpen == 0, nil
	})
}

// record notes r, and returns what notes that it has been answered.
func (w *world) record(r *http.Request) func() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.requests = append(w.requests, served{Method: r.Method, Path: r.URL.EscapedPath(),
		Authorization: r.Header.Get("Authorization") != "", ContentType: r.Header.Get("Content-Type"),
		SecFetchSite: r.Header.Get("Sec-Fetch-Site")})
	if !strings.HasPrefix(r.URL.Path, "/api/") {
		return func() {}
	}
	w.apiOpen++
	w.apiMax = max(w.apiMax, w.apiOpen)
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.apiOpen--
	}
}

// callbacks is how many times the server has received the sign-in's
// callback.
func (w *world) callbacks() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, s := range w.requests {
		if s.Path == "/oauth/callback" {
			n++
		}
	}
	return n
}

// User is a person who signed in through a tab.
type User struct {
	// ID is the server's id for them; Sub is identity's.
	ID       uuid.UUID
	Sub      string
	Username string
}

// SignIn signs in through this tab as a new identity user named username
// and returns them: the server's /oauth/login, as the app's Sign in button
// sends the browser there (with the page's own time zone), the stub
// identity, which signs in at once, the server's callback, and back to /.
// It is the real sign-in, driven by the browser; no cookie is planted. A new
// account takes the browser's zone, testZone, which this checks.
func (tab *Tab) SignIn(username string) *User {
	tab.t.Helper()
	h := tab.h
	h.w.signInMu.Lock()
	defer h.w.signInMu.Unlock()
	sub := idptest.NewSub()
	h.IDP.SignInAs(sub, username)

	var zone string
	tab.Eval(`Intl.DateTimeFormat().resolvedOptions().timeZone`, &zone)
	q := url.Values{"returnUrl": {"/"}, "tz": {zone}}
	tab.rec.setSigningIn(true)
	tab.do("sign in as "+username, chromedp.Navigate(h.URL+"/oauth/login?"+q.Encode()))
	tab.rec.setSigningIn(false)
	tab.WaitURL("/")

	return tab.signedIn(sub, username)
}

// signedIn is the user identity knows as sub, whom the server must now
// have, in the browser's zone.
func (tab *Tab) signedIn(sub, username string) *User {
	tab.t.Helper()
	u := User{Sub: sub, Username: username}
	var tz string
	err := tab.h.DB.Owner.QueryRow(context.Background(),
		`SELECT id, timezone FROM gray.users WHERE idp_user_id = $1`, sub).Scan(&u.ID, &tz)
	if err != nil {
		tab.fail("signed in as %s, but the server has no user for them: %v", username, err)
	}
	if tz != testZone {
		tab.fail("the account's time zone is %q, not the browser's %q", tz, testZone)
	}
	tab.User = &u
	return &u
}

// SignInThroughTheApp signs in as a new identity user named username the
// way a person does: on the app's sign-in screen (it opens / first unless
// the tab is already on the app), it clicks "Sign in", which sends the
// browser to the server's /oauth/login with where it was and its zone, and
// waits to be back on the app, signed in.
func (tab *Tab) SignInThroughTheApp(username string) *User {
	tab.t.Helper()
	var at string
	tab.Eval(`location.origin`, &at)
	if at != tab.h.URL {
		tab.Go("/")
	}
	sub := idptest.NewSub()
	tab.ClickToSignIn(Button("Sign in"), sub, username)
	return tab.signedIn(sub, username)
}

// ClickToSignIn clicks button, which must start the server's sign-in, with
// the stub identity signing in as sub, and waits until the server has
// answered the sign-in's callback and the tab is back on the app's own
// origin with the page loaded. It does not check that the sign-in
// succeeded: the server may have refused it (not_invited).
func (tab *Tab) ClickToSignIn(button El, sub, username string) {
	tab.t.Helper()
	h := tab.h
	h.w.signInMu.Lock()
	defer h.w.signInMu.Unlock()
	h.IDP.SignInAs(sub, username)
	before := h.w.callbacks()
	tab.rec.setSigningIn(true)
	defer tab.rec.setSigningIn(false)
	tab.Click(button)
	tab.waitUntil("the sign-in to come back to the app", func(ctx context.Context) (bool, error) {
		if h.w.callbacks() == before {
			return false, nil
		}
		loc, err := chromedp.Run(ctx, chromedp.Evaluate[string](
			`document.readyState === "complete" && !location.pathname.startsWith("/oauth/") ? location.origin : ""`))
		return loc == h.URL, err
	})
}

// notParallel fails t at once if it, or a test above it, runs in parallel,
// and makes a later t.Parallel fail: t.Setenv refuses a parallel test, and
// then refuses t.Parallel. It is clitest's, which a test package cannot
// import.
func notParallel(t *testing.T) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("%s (%v)", errParallel, r)
		}
	}()
	t.Setenv("GRAY_WEBTEST_NOT_PARALLEL", "1")
}

// errParallel is New's refusal of a test that runs in parallel.
const errParallel = "webtest: a test that uses the harness may not call t.Parallel: every server shares one pool " +
	"of database connections, and each server's request limiter assumes it has the pool to itself"

// sharedDB is the database, and the pools on it, that every test of the
// binary shares, as clitest's: the container and its migration are paid
// once. TestMain closes its pools after every test has run.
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
	ctx := context.Background()
	owner, err := pgxpool.New(ctx, fresh.OwnerURL)
	if err != nil {
		t.Fatalf("webtest: the owner's pool: %v", err)
	}
	app, err := pgxpool.New(ctx, fresh.AppURL)
	if err != nil {
		owner.Close()
		t.Fatalf("webtest: gray_app's pool: %v", err)
	}
	pool, err := db.Open(ctx, fresh.AppURL)
	if err != nil {
		owner.Close()
		app.Close()
		t.Fatalf("webtest: the server's pool: %v", err)
	}
	sharedDB.tdb = &testdb.DB{OwnerURL: fresh.OwnerURL, AppURL: fresh.AppURL, Owner: owner, App: app}
	sharedDB.pool = pool
	return sharedDB.tdb, sharedDB.pool
}

// closeShared closes the shared database's pools; TestMain calls it.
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

// origin is the scheme and host of u.
func origin(u string) string {
	p, err := url.Parse(u)
	if err != nil || p.Host == "" {
		return ""
	}
	return strings.ToLower(p.Scheme) + "://" + strings.ToLower(p.Host)
}
