package auth

import (
	"context"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/httpx"
	"github.com/eswan18/gray/api/internal/testdb"
)

// The first request after a quiet spell, while the database wakes from
// suspension (server design 5.3, "Waking the database"): testdb.Proxy holds
// every new connection while it sleeps, as Neon's proxy holds one while it
// wakes the compute. Every test here wakes the proxy at a step it chooses,
// or never, so none races a time limit it is not about: a limit under
// test is the test's own, and every other wait is generousTime.

// asleep is e's Auth's twin on e's database, with caches and flights of
// its own, through a proxy that is asleep: a server whose pool holds no
// connection and whose user cache is empty, as after a quiet spell.
// connect is its pool's connect_timeout.
func (e *testEnv) asleep(connect time.Duration) (*testEnv, *testdb.Proxy) {
	e.t.Helper()
	proxy := testdb.NewProxy(e.t, e.tdb.AppURL)
	u, err := url.Parse(proxy.URL(e.tdb.AppURL))
	require.NoError(e.t, err)
	q := u.Query()
	q.Set("connect_timeout", strconv.Itoa(int(connect/time.Second)))
	u.RawQuery = q.Encode()
	pool, err := db.Open(context.Background(), u.String())
	require.NoError(e.t, err)
	e.t.Cleanup(pool.Close)
	cold := *e
	cold.pool = pool
	cold.auth = testAuth(e.cfg, pool, e.clock)
	proxy.Sleep()
	return &cold, proxy
}

// answer is what a path answered: signed in, or refused with an
// envelope's status, code and message, and, over HTTP, its Retry-After.
type answer struct {
	signedIn                  bool
	status                    int
	code, message, retryAfter string
}

// path is one way a request looks its user up.
type path struct {
	name string
	// send sends a person's request to e, and returns its answer.
	send func(e *testEnv, sub string) answer
}

// paths are the three front doors: the CLI's bearer request, the web
// app's session and an MCP tool call (MCPUser).
var paths = []path{
	{"bearer", func(e *testEnv, sub string) answer {
		return httpAnswer(e, e.serve(bearerRequest(http.MethodGet, e.idp.BearerToken(sub, "gray:read"))))
	}},
	{"session", func(e *testEnv, sub string) answer {
		return httpAnswer(e, e.serve(sessionRequest(http.MethodGet, e.tokenCookie(e.idp.SessionToken(sub)))))
	}},
	{"MCP", func(e *testEnv, sub string) answer {
		ctx := context.WithValue(context.Background(), mcpClaimsKey{}, MCPClaims{Sub: uuid.MustParse(sub)})
		_, err := e.auth.MCPUser(ctx)
		if err == nil {
			return answer{signedIn: true}
		}
		var he *httpx.Error
		require.ErrorAs(e.t, err, &he)
		return answer{status: he.Status, code: he.Code, message: he.Message}
	}},
}

// httpAnswer is a response through the middleware as a path's answer.
func httpAnswer(e *testEnv, res result) answer {
	if res.caller != nil {
		return answer{signedIn: true}
	}
	env := decodeEnvelope(e.t, res.rec)
	return answer{status: res.rec.Code, code: env.Error.Code, message: env.Error.Message,
		retryAfter: res.rec.Header().Get("Retry-After")}
}

// The first request after a quiet spell, on every path, waits for the
// database to wake and is signed in, its lookup's two transactions on the
// one connection it opened.
func TestTheFirstRequestAfterAQuietSpellWaitsForTheDatabase(t *testing.T) {
	for _, p := range paths {
		t.Run(p.name, func(t *testing.T) {
			e := newEnv(t)
			cold, proxy := e.asleep(generousTime)
			done := make(chan bool, 1)
			go func() { done <- p.send(cold, idptest.NewSub()).signedIn }()
			proxy.WaitFor(t, generousTime, "the lookup's connection held", func(s testdb.ProxyStats) bool { return s.Held == 1 })
			proxy.Wake()
			select {
			case signedIn := <-done:
				assert.True(t, signedIn)
			case <-time.After(generousTime):
				t.Fatal("never answered")
			}
			assert.Equal(t, 1, proxy.Stats().Accepted, "one connection")
		})
	}
}

// A lookup the database does not answer in time, on every path, is TIMEOUT
// with Retry-After, not DATABASE_ERROR: it ran out of its own time while its
// connection was held (the shape production saw, there after 5 s), or its
// connection was not made within the connect timeout. It is a warning,
// never an error, in the log. The lookup did nothing, so the next request,
// once the database has woken, is signed in.
func TestALookupTheDatabaseDoesNotAnswerInTimeIsTimeout(t *testing.T) {
	for _, limit := range []string{"the lookup's own time", "the connect timeout"} {
		for _, p := range paths {
			t.Run(limit+"/"+p.name, func(t *testing.T) {
				buf := debugLogs(t)
				e := newEnv(t)
				connect := generousTime
				if limit == "the connect timeout" {
					connect = time.Second
				}
				cold, proxy := e.asleep(connect)
				if limit == "the lookup's own time" {
					cold.auth.lookupTimeout = 100 * time.Millisecond
				}
				sub := idptest.NewSub()
				got := p.send(cold, sub)
				require.False(t, got.signedIn)
				assert.Equal(t, http.StatusServiceUnavailable, got.status)
				assert.Equal(t, httpx.CodeTimeout, got.code)
				assert.Equal(t, msgLookupTimeout, got.message)
				if p.name != "MCP" {
					assert.Equal(t, "1", got.retryAfter)
				}
				all := strings.Join(buf.lines(), "\n")
				assert.Contains(t, all, `level=WARN msg="auth: a user lookup ran out of time before the database answered"`)
				assert.NotContains(t, all, "level=ERROR")

				proxy.Wake()
				cold.auth.lookupTimeout = generousTime
				got = p.send(cold, sub)
				assert.True(t, got.signedIn, "%+v", got)
			})
		}
	}
}

// A flood of first requests from many people while the database sleeps
// keeps sign-in's bounds: one lookup a person however many of their
// requests ask, at most MaxUserLookups at once, each holding one
// connection, so the database is asked for no more connections than that;
// the people with no turn are BUSY at once. Those holding the turns are
// held until every other request has been answered, so none can find a
// turn free, and then the database wakes and they are signed in.
func TestAFloodWhileTheDatabaseSleepsKeepsTheBounds(t *testing.T) {
	e := newEnv(t)
	cold, proxy := e.asleep(generousTime)
	cold.auth.lookupWait = 50 * time.Millisecond
	var s slowEnsure
	s.install(cold, 0)

	const people, each = 6, 5
	results := make(chan result, people*each)
	for range people {
		token := e.idp.BearerToken(idptest.NewSub(), "gray:read")
		for range each {
			go func() { results <- cold.serve(bearerRequest(http.MethodGet, token)) }()
		}
	}
	codes := map[int]int{}
	answered := func(n int) {
		t.Helper()
		for range n {
			select {
			case res := <-results:
				codes[res.rec.Code]++
			case <-time.After(generousTime):
				t.Fatalf("only %v answered", codes)
			}
		}
	}
	answered((people - MaxUserLookups) * each)
	assert.Equal(t, map[int]int{http.StatusTooManyRequests: (people - MaxUserLookups) * each}, codes)
	stats := proxy.Stats()
	assert.Equal(t, MaxUserLookups, stats.Accepted, "connections asked for")
	assert.Equal(t, MaxUserLookups, stats.Held)

	proxy.Wake()
	answered(MaxUserLookups * each)
	assert.Equal(t, map[int]int{http.StatusTooManyRequests: (people - MaxUserLookups) * each,
		http.StatusNoContent: MaxUserLookups * each}, codes)
	assert.Equal(t, int32(MaxUserLookups), s.calls.Load(), "one lookup a person")
	assert.Equal(t, MaxUserLookups, proxy.Stats().Accepted, "no connection more")
}

// A database that never wakes fails each first request as TIMEOUT, at the
// connect timeout, and leaves nothing behind: every connection the pool
// set out to make is given up, none is held or open at the proxy, and the
// goroutines the lookups and the connections ran end. Each lookup that took
// a turn asked for one connection, and no more.
func TestADatabaseThatNeverWakesLeavesNothingBehind(t *testing.T) {
	e := newEnv(t)
	cold, proxy := e.asleep(time.Second)
	var s slowEnsure
	s.install(cold, 0)
	// One request first, so that what every request starts once, the key
	// fetch and its connections to identity, is in the count before.
	require.Equal(t, httpx.CodeTimeout, paths[0].send(cold, idptest.NewSub()).code)
	proxy.WaitFor(t, generousTime, "nothing open", func(st testdb.ProxyStats) bool { return st.Open == 0 })
	before := runtime.NumGoroutine()

	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[string]int{}
	for range 5 {
		sub := idptest.NewSub()
		for _, p := range paths {
			wg.Go(func() {
				got := p.send(cold, sub)
				mu.Lock()
				codes[got.code]++
				mu.Unlock()
			})
		}
	}
	wg.Wait()
	assert.Zero(t, codes[httpx.CodeDatabase], "%v", codes)
	assert.Equal(t, 15, codes[httpx.CodeTimeout]+codes[httpx.CodeBusy], "%v", codes)
	assert.Positive(t, codes[httpx.CodeTimeout], "%v", codes)

	proxy.WaitFor(t, generousTime, "nothing held or open", func(st testdb.ProxyStats) bool {
		return st.Open == 0 && st.Held == 0
	})
	assert.Equal(t, int(s.calls.Load()), proxy.Stats().Accepted, "one connection a lookup")
	acquired, idle, _ := cold.pool.Stats()
	assert.Zero(t, acquired)
	assert.Zero(t, idle)
	// Polled here, not with require.Eventually, whose check runs in a
	// goroutine of its own and so is counted.
	for deadline := time.Now().Add(generousTime); runtime.NumGoroutine() > before; {
		if time.Now().After(deadline) {
			t.Fatalf("goroutines left running: %d, %d before", runtime.NumGoroutine(), before)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A lookup whose own time runs out during a statement, as one on a compute
// just woken may, is TIMEOUT too, though the error it gets is Postgres's
// cancellation (57014) of the statement its deadline cut short, and a
// warning in the log, never an error. The statement here sleeps far longer
// than the lookup's time, which the test sets short.
func TestALookupThatRunsOutOfTimeMidStatementIsTimeout(t *testing.T) {
	buf := debugLogs(t)
	e := newEnv(t)
	e.auth.lookupTimeout = 200 * time.Millisecond
	e.auth.ensure = func(ctx context.Context, _ uuid.UUID, _, _ string) (uuid.UUID, error) {
		return uuid.Nil, e.pool.WithNobody(ctx, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `SELECT pg_sleep(60)`)
			return err
		})
	}
	got := paths[0].send(e, idptest.NewSub())
	require.False(t, got.signedIn)
	assert.Equal(t, http.StatusServiceUnavailable, got.status)
	assert.Equal(t, httpx.CodeTimeout, got.code)
	assert.Equal(t, "1", got.retryAfter)
	all := strings.Join(buf.lines(), "\n")
	assert.Contains(t, all, `level=WARN msg="auth: a user lookup ran out of time before the database answered"`)
	assert.NotContains(t, all, "level=ERROR")
}
