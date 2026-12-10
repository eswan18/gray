// Package clitest runs the command-line client against the real server: its
// handler in-process, with its real routes, sign-in and database (a test
// database, migrated), and the stub identity. It is test files only, so
// nothing can import it and no build but its tests compiles it (and the
// server's rule that only internal/db and internal/testdb open database
// pools holds for non-test code). Its tests need Docker, through testdb,
// and cgo, through the server's filter parser.
//
// # Writing an end-to-end test
//
//	h := clitest.New(t)                       // a server, a stub identity, a machine
//	h.Login(t, idptest.NewSub(), "ethan")     // gray login, through a scripted browser
//	r := h.Run("whoami")                      // gray whoami, in process
//	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
//	h.DB.Owner.QueryRow(...)                  // assert on the server's database
//
// Every test gets its own server and stub identity, and signs in as its own
// user (idptest.NewSub), so tests are isolated though every test of the
// binary shares one database: the container and its migration are paid
// once. Assert on the database through what is the test's user's
// (OwnCount, OwnTaskTitles), never by counting a whole table: other
// tests' rows are there too.
//
// Tests that use the harness may not run in parallel (t.Parallel): every
// server shares one pool of database connections, and each server's
// request limiter assumes it has the pool to itself. New fails such a
// test at once.
package clitest

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/cli"
	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/internal/cli/signin"
	"github.com/eswan18/gray/api/internal/cli/signin/signintest"
	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/internal/cli/store/storetest"
	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/report"
	"github.com/eswan18/gray/api/internal/report/reporttest"
	"github.com/eswan18/gray/api/internal/testdb"
)

// cliClientID is the command-line client's id, at the stub identity and in
// the server's configuration.
const cliClientID = "gray-cli"

// deadline bounds every wait the harness makes, and each command it runs;
// none is reached when a test passes.
const deadline = 30 * time.Second

// Harness is one machine running gray against a real server. Its fields
// may be read freely; IDP's may be changed before the commands that use
// them (AccessTTL, FailToken, SignInAs).
type Harness struct {
	T *testing.T
	// DB is the database every test of the binary shares. Its Owner
	// bypasses row-level security: use it only to seed and assert.
	DB  *testdb.DB
	IDP *idptest.IDP
	// ServerURL is the real server's address, http://127.0.0.1:<port>,
	// which every command run is pointed at (GRAY_SERVER).
	ServerURL string
	// ConfigDir and Keychain are this machine's: Machine makes another.
	ConfigDir string
	Keychain  *storetest.MemoryKeychain
	// PageDir is where this machine's gray login writes its start page.
	PageDir string
	// Ingest is the fake Sentry ingest the server's reports go to: the
	// test's own, shared only by its machines.
	Ingest *reporttest.Ingest

	w *world
}

// world is what the machines of one Harness share: the server, its
// recording, and the clock.
type world struct {
	srv *httptest.Server
	// skew is added to the real clock for gray's Env.Now (Advance).
	skew atomic.Int64
	// browserMu makes one scripted sign-in at a time: the stub identity
	// signs in as whoever SignInAs last named.
	browserMu sync.Mutex

	mu       sync.Mutex
	requests []string // "METHOD path", in the order the server received them
	bearers  []string // every bearer token the server received
	open     int      // requests in the handler now
	maxOpen  int
}

// Option changes the server's configuration before it starts.
type Option func(*config.Config)

// Owners is OWNER_USER_IDS: these identity user ids are the owners, and
// any other may use the server only once an owner approves it.
func Owners(subs ...string) Option {
	return func(c *config.Config) {
		for _, s := range subs {
			c.OwnerUserIDs = append(c.OwnerUserIDs, uuid.MustParse(s))
		}
	}
}

// New starts the real server (api.Handler, as gray-server serves it, over
// the shared database) on a loopback address, with a stub identity that
// signs gray in as a public client, and returns a machine pointed at it:
// a fresh configuration directory and an in-memory keychain. It skips the
// test without Docker, or fails it when GRAY_REQUIRE_DOCKER is 1.
func New(t *testing.T, opts ...Option) *Harness {
	t.Helper()
	notParallel(t)
	start := time.Now()
	tdb, pool := shared(t)

	w := &world{}
	var handler atomic.Pointer[http.Handler]
	w.srv = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		w.record(r)
		defer w.done()
		(*handler.Load()).ServeHTTP(rw, r)
	}))
	t.Cleanup(w.srv.Close)

	idp := idptest.New(t)
	idp.Issuer = idp.URL()
	idp.Resource = w.srv.URL + "/api"
	idp.AddPublicClient(cliClientID)
	idp.AuthorizationResponseIss = true

	cfg := config.Config{AppBaseURL: w.srv.URL, Env: "test", CLIClientID: cliClientID, LogLevel: "info",
		DatabaseMaxConns: config.DefaultDatabaseMaxConns, OwnerUserIDs: []uuid.UUID{}}
	idp.Configure(&cfg)
	for _, opt := range opts {
		opt(&cfg)
	}
	// Reports go to a fake Sentry ingest of the test's own, so that gray
	// feedback, and its examples, reach something.
	ingest := reporttest.New(t)
	dsn, err := report.ParseDSN(ingest.DSN())
	if err != nil {
		t.Fatalf("clitest: the fake ingest's DSN: %v", err)
	}
	reporter := report.New(report.Options{DSN: dsn, Version: "clitest", Environment: "test", AppBaseURL: w.srv.URL})
	t.Cleanup(func() {
		w.srv.Close() // first: a request may still be using the reporter
		ctx, cancel := context.WithTimeout(context.Background(), deadline)
		defer cancel()
		reporter.Close(ctx)
	})
	h := api.Handler(ops.New(pool), auth.New(cfg, pool, nil), cfg, api.Reports(reporter))
	handler.Store(&h)

	t.Logf("clitest: the server is ready after %s", time.Since(start).Round(time.Millisecond))
	return &Harness{
		T:         t,
		DB:        tdb,
		IDP:       idp,
		ServerURL: w.srv.URL,
		ConfigDir: filepath.Join(t.TempDir(), "config"),
		Keychain:  storetest.NewMemoryKeychain(),
		PageDir:   t.TempDir(),
		Ingest:    ingest,
		w:         w,
	}
}

// errParallel is New's refusal of a test that runs in parallel.
const errParallel = "clitest: a test that uses the harness may not call t.Parallel: every server shares one pool " +
	"of database connections, and each server's request limiter assumes it has the pool to itself"

// notParallel fails t at once if it, or a test above it, runs in parallel,
// and makes a later t.Parallel fail. It uses t.Setenv, which the testing
// package refuses in a parallel test, and which then refuses t.Parallel.
func notParallel(t *testing.T) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("%s (%v)", errParallel, r)
		}
	}()
	t.Setenv("GRAY_CLITEST_NOT_PARALLEL", "1")
}

// Machine is another machine using the same server and identity: its own
// configuration directory and keychain, so its sign-in is its own.
func (h *Harness) Machine(t *testing.T) *Harness {
	m := *h
	m.T = t
	m.ConfigDir = filepath.Join(t.TempDir(), "config")
	m.Keychain = storetest.NewMemoryKeychain()
	return &m
}

// Result is one command's exit status and output.
type Result struct {
	Code           int
	Stdout, Stderr string
}

// Run runs gray with args, as `gray args...` on this machine: no terminal,
// Env.Timezone "UTC", GRAY_SERVER the server and no other environment
// variable, so that the default server is never used.
func (h *Harness) Run(args ...string) Result {
	return h.RunEnv(nil, args...)
}

// RunEnv is Run with the Env changed by mod first (nil: unchanged): a
// terminal, another time zone, another lock, a browser of the test's own.
// Its Env's LookupEnv is a map a mod may replace.
func (h *Harness) RunEnv(mod func(*cli.Env), args ...string) Result {
	var stdout, stderr strings.Builder
	vars := map[string]string{prefs.EnvServer: h.ServerURL}
	env := cli.Env{
		Stdin:  strings.NewReader(""),
		Stdout: &stdout,
		Stderr: &stderr,
		LookupEnv: func(k string) (string, bool) {
			v, ok := vars[k]
			return v, ok
		},
		ConfigDir:   h.ConfigDir,
		Timezone:    "UTC",
		Now:         h.Now,
		Version:     "test",
		HTTP:        h.HTTP(),
		Keychain:    h.Keychain,
		Locker:      signin.FileLocker(),
		OpenBrowser: h.browse,
		PageDir:     h.PageDir,
		Listen:      net.Listen,
		LoginWait:   deadline,
		// gray login's hold (signin.StartHold) passes at once; signin's
		// tests move a clock through it.
		After: func(time.Duration) <-chan time.Time {
			c := make(chan time.Time, 1)
			c <- h.Now()
			return c
		},
	}
	if mod != nil {
		mod(&env)
	}
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()
	code := cli.Run(ctx, env, args)
	return Result{Code: code, Stdout: stdout.String(), Stderr: stderr.String()}
}

// Login runs `gray login` with a terminal, signing in at the stub identity
// as sub with username, and fails t unless it succeeds.
func (h *Harness) Login(t *testing.T, sub, username string) {
	t.Helper()
	h.LoginEnv(t, sub, username, nil)
}

// LoginEnv is Login with the Env changed by mod (after the terminal is
// set).
func (h *Harness) LoginEnv(t *testing.T, sub, username string, mod func(*cli.Env)) {
	t.Helper()
	h.w.browserMu.Lock()
	defer h.w.browserMu.Unlock()
	h.IDP.SignInAs(sub, username)
	r := h.RunEnv(func(e *cli.Env) {
		e.StdinTerminal, e.StderrTerminal = true, true
		if mod != nil {
			mod(e)
		}
	}, "login")
	if r.Code != cli.ExitOK {
		t.Fatalf("clitest: gray login as %s exited %d\nstdout:\n%s\nstderr:\n%s", username, r.Code, r.Stdout, r.Stderr)
	}
}

// browse is the scripted browser, every Env's OpenBrowser: it reads the
// start page at path, and in the background, as a browser gray started
// would, it loads the address the page sends it to and follows the
// redirects, to identity's authorization page, which signs in at once as
// SignInAs named, and back to gray's listener.
func (h *Harness) browse(path string) error {
	u, err := signintest.PageAddress(path)
	if err != nil {
		return err
	}
	client := fakeapi.LoopbackOnly()
	go func() {
		resp, err := client.Get(u)
		if err != nil {
			return
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()
	return nil
}

// HTTP is the client every command's Env uses: it reaches loopback
// addresses only, so nothing can reach a real host.
func (h *Harness) HTTP() *http.Client { return fakeapi.LoopbackOnly() }

// Now is the clock of every command run: the real time, moved on by
// Advance. The server's and identity's clocks are the real time.
func (h *Harness) Now() time.Time { return time.Now().Add(time.Duration(h.w.skew.Load())) }

// Advance moves gray's clock on by d, so that a stored sign-in comes
// closer to its expiry without waiting.
func (h *Harness) Advance(d time.Duration) { h.w.skew.Add(int64(d)) }

// store opens this machine's store for the server, as gray does.
func (h *Harness) store(t *testing.T) *store.Store {
	t.Helper()
	u, err := prefs.ParseServer(h.ServerURL)
	if err != nil {
		t.Fatalf("clitest: %v", err)
	}
	return store.Open(store.Options{ConfigDir: h.ConfigDir, Dir: prefs.ServerDir(h.ConfigDir, u),
		Account: prefs.ServerKey(u), Keychain: h.Keychain})
}

// Tokens is this machine's stored sign-in, and whether there is one. Its
// tokens are store.Secrets: compare them through Reveal, never with
// testify's Equal, whose failure message would print them.
func (h *Harness) Tokens(t *testing.T) (store.Tokens, bool) {
	t.Helper()
	tok, ok, err := h.store(t).Load()
	if err != nil {
		t.Fatalf("clitest: reading the stored sign-in: %v", err)
	}
	return tok, ok
}

// SetTokens replaces this machine's stored sign-in, as a refresh would.
func (h *Harness) SetTokens(t *testing.T, tok store.Tokens) {
	t.Helper()
	if err := h.store(t).Save(tok); err != nil {
		t.Fatalf("clitest: storing the sign-in: %v", err)
	}
}

// Token is this machine's stored access token, for requests a test sends
// itself.
func (h *Harness) Token(t *testing.T) string {
	t.Helper()
	tok, ok := h.Tokens(t)
	if !ok {
		t.Fatal("clitest: this machine is not signed in")
	}
	return tok.Access.Reveal()
}

// Get sends GET path to the server with this machine's access token, and
// returns the status and body.
func (h *Harness) Get(t *testing.T, path string) (int, []byte) {
	t.Helper()
	status, _, body := h.Send(t, http.MethodGet, path, "", http.Header{"Authorization": {"Bearer " + h.Token(t)}})
	return status, body
}

// Send sends a request to the server as given, and returns the status, the
// headers and the body.
func (h *Harness) Send(t *testing.T, method, target, body string, header http.Header) (int, http.Header, []byte) {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, h.ServerURL+target, r)
	if err != nil {
		t.Fatalf("clitest: %v", err)
	}
	if header != nil {
		req.Header = header
	}
	resp, err := h.HTTP().Do(req)
	if err != nil {
		t.Fatalf("clitest: %s %s: %v", method, target, err)
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("clitest: reading %s %s: %v", method, target, err)
	}
	return resp.StatusCode, resp.Header, got
}

// UserID is the server's id of the user identity knows as sub, once that
// user has made a request.
func (h *Harness) UserID(t *testing.T, sub string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := h.DB.Owner.QueryRow(context.Background(), `SELECT id FROM gray.users WHERE idp_user_id = $1`, sub).Scan(&id)
	if err != nil {
		t.Fatalf("clitest: the user %s: %v", sub, err)
	}
	return id
}

// SeedTask inserts a task with the id given, titled title, in userID's
// personal project, created by userID, with the user's overdue mode for a
// new task and every other column at its default. It writes as the
// database's owner, around the API, so that a test can choose the id (and
// so the short id).
func (h *Harness) SeedTask(t *testing.T, userID, id uuid.UUID, title string) {
	t.Helper()
	tag, err := h.DB.Owner.Exec(context.Background(), `
		INSERT INTO gray.tasks (id, project_id, title, overdue_mode, created_by)
		SELECT $1, personal_project_id, $2, new_task_overdue_mode, id FROM gray.users WHERE id = $3`,
		id, title, userID)
	if err != nil {
		t.Fatalf("clitest: seeding task %s: %v", id, err)
	}
	if tag.RowsAffected() != 1 {
		t.Fatalf("clitest: seeding task %s: no user %s", id, userID)
	}
}

// ownScopes say, for each table OwnCount knows, which of its rows are the
// user's whose identity user id is $1: theirs, or in a project they are a
// member of.
var ownScopes = map[string]string{
	"gray.users":           `idp_user_id = $1`,
	"gray.project_members": `user_id = (SELECT id FROM gray.users WHERE idp_user_id = $1)`,
	"gray.filters":         `user_id = (SELECT id FROM gray.users WHERE idp_user_id = $1)`,
	"gray.projects":        `id IN ` + ownProjects,
	"gray.tasks":           `project_id IN ` + ownProjects,
	"gray.labels":          `project_id IN ` + ownProjects,
	"gray.task_labels":     `project_id IN ` + ownProjects,
	"gray.comments":        `project_id IN ` + ownProjects,
	"gray.task_events":     `project_id IN ` + ownProjects,
}

const ownProjects = `(SELECT pm.project_id FROM gray.project_members pm JOIN gray.users u ON u.id = pm.user_id
	WHERE u.idp_user_id = $1)`

// OwnCount counts the rows of table, deleted ones included, that are the
// user's identity knows as sub: theirs, or in their projects. Every test
// of the binary shares the database, so a count of a whole table includes
// other tests' rows; count through this instead.
func (h *Harness) OwnCount(t *testing.T, sub, table string) int {
	t.Helper()
	where, ok := ownScopes[table]
	if !ok {
		t.Fatalf("clitest: OwnCount does not know the table %s", table)
	}
	var n int
	if err := h.DB.Owner.QueryRow(context.Background(), `SELECT count(*) FROM `+table+` WHERE `+where, sub).Scan(&n); err != nil {
		t.Fatalf("clitest: counting %s of %s: %v", table, sub, err)
	}
	return n
}

// OwnTaskTitles is the titles of the live tasks in sub's projects, sorted.
func (h *Harness) OwnTaskTitles(t *testing.T, sub string) []string {
	t.Helper()
	rows, err := h.DB.Owner.Query(context.Background(), `SELECT title FROM gray.tasks
		WHERE deleted_at IS NULL AND `+ownScopes["gray.tasks"]+` ORDER BY title`, sub)
	if err != nil {
		t.Fatalf("clitest: the tasks of %s: %v", sub, err)
	}
	titles, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("clitest: the tasks of %s: %v", sub, err)
	}
	return titles
}

// TaskRow is a task's row as a test asserts on it: dates as YYYY-MM-DD and
// the time as HH:MM, and its live labels' names, sorted.
type TaskRow struct {
	Title         string
	Description   *string
	Priority      int
	DueDate       *string
	DueTime       *string
	ReadyDate     *string
	ReadyLeadDays *int
	RRule         *string
	RepeatMode    *string
	OverdueMode   string
	ProjectID     uuid.UUID
	Deleted       bool
	UpdatedAt     time.Time
	Labels        []string
}

// OwnTask is the row of the task id, which must be in one of the projects
// of the user identity knows as sub: it fails the test when the task is
// not one of theirs, so a test can never assert on another's row.
func (h *Harness) OwnTask(t *testing.T, sub string, id uuid.UUID) TaskRow {
	t.Helper()
	var r TaskRow
	err := h.DB.Owner.QueryRow(context.Background(), `
		SELECT t.title, t.description, t.priority, t.due_date::text, to_char(t.due_time, 'HH24:MI'),
		       t.ready_date::text, t.ready_lead_days, t.rrule, t.repeat_mode, t.overdue_mode, t.project_id,
		       t.deleted_at IS NOT NULL, t.updated_at,
		       ARRAY(SELECT l.name FROM gray.task_labels tl JOIN gray.labels l ON l.id = tl.label_id
		             WHERE tl.task_id = t.id AND tl.deleted_at IS NULL ORDER BY l.name)
		FROM gray.tasks t WHERE t.id = $2 AND t.`+ownScopes["gray.tasks"], sub, id).Scan(
		&r.Title, &r.Description, &r.Priority, &r.DueDate, &r.DueTime, &r.ReadyDate, &r.ReadyLeadDays, &r.RRule,
		&r.RepeatMode, &r.OverdueMode, &r.ProjectID, &r.Deleted, &r.UpdatedAt, &r.Labels)
	if err != nil {
		t.Fatalf("clitest: the task %s of %s: %v", id, sub, err)
	}
	return r
}

// Requests is every request the server received, as "METHOD path", in
// order.
func (h *Harness) Requests() []string {
	h.w.mu.Lock()
	defer h.w.mu.Unlock()
	return append([]string(nil), h.w.requests...)
}

// Bearers is every bearer token the server received, for tests that look
// for tokens in output.
func (h *Harness) Bearers() []string {
	h.w.mu.Lock()
	defer h.w.mu.Unlock()
	return append([]string(nil), h.w.bearers...)
}

// MaxInFlight is the most requests the server was answering at once.
func (h *Harness) MaxInFlight() int {
	h.w.mu.Lock()
	defer h.w.mu.Unlock()
	return h.w.maxOpen
}

func (w *world) record(r *http.Request) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.requests = append(w.requests, r.Method+" "+r.URL.EscapedPath())
	if b, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		w.bearers = append(w.bearers, b)
	}
	w.open++
	w.maxOpen = max(w.maxOpen, w.open)
}

func (w *world) done() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.open--
}

// sharedDB is the database, and the pools on it, that every test of the
// binary shares. Its pools are the harness's own, closed by closeShared
// after every test has run: testdb's own pools close when the test that
// created the database ends.
var sharedDB struct {
	mu   sync.Mutex
	tdb  *testdb.DB
	pool *db.Pool
}

// shared returns the shared database, creating it on first use. Without
// Docker, testdb.Fresh skips t, or fails it when GRAY_REQUIRE_DOCKER is 1;
// each later test then meets the same answer.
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
		t.Fatalf("clitest: the owner's pool: %v", err)
	}
	app, err := pgxpool.New(ctx, fresh.AppURL)
	if err != nil {
		owner.Close()
		t.Fatalf("clitest: gray_app's pool: %v", err)
	}
	pool, err := db.Open(ctx, fresh.AppURL)
	if err != nil {
		owner.Close()
		app.Close()
		t.Fatalf("clitest: the server's pool: %v", err)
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
