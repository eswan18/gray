package api_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/httpx"
	"github.com/eswan18/gray/api/internal/ops"
)

// unreachable is a pool whose database cannot be reached: nothing listens
// at its address. Its password, generated at run time, can be recognised in
// a log.
func unreachable(t *testing.T) (*db.Pool, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	password := recognisablePassword(t)
	pool, err := db.Open(context.Background(), fmt.Sprintf("postgres://gray_app:%s@%s/gray?sslmode=disable", password, addr))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool, password
}

// recognisablePassword is a password made at run time, as every test's is,
// with a fixed prefix so that a log holding it is easy to find.
func recognisablePassword(t *testing.T) string {
	t.Helper()
	b := make([]byte, 8)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return "pw-" + "recognisable-" + hex.EncodeToString(b)
}

func probeConfig() config.Config {
	return config.Config{AppBaseURL: appBase, Env: "test", DatabaseMaxConns: config.DefaultDatabaseMaxConns}
}

// GET /api/live answers 200 with no database at all: a liveness probe must
// not restart the server while the database is down, and serve refuses to
// start while it is unreachable. It uses no pooled connection either.
func TestLiveNeedsNoDatabase(t *testing.T) {
	pool, _ := unreachable(t)
	cfg := probeConfig()
	pinger := &fakePinger{}
	h := api.Handler(ops.New(pool), auth.New(cfg, pool, nil), pinger, cfg)
	closed, _ := unreachable(t)
	closed.Close()
	for _, h := range []http.Handler{h, api.Handler(ops.New(closed), auth.New(cfg, closed, nil), closed, cfg)} {
		for _, target := range []string{"/api/live", "/api/live?_=123"} {
			resp := serveWith(t, h, httptest.NewRequest(http.MethodGet, appBase+target, nil))
			require.Equal(t, http.StatusOK, resp.Code, "%s", resp.Body)
			assert.JSONEq(t, `{"status":"ok"}`, string(resp.Body))
		}
	}
	assert.Zero(t, pinger.calls.Load(), "live never pings")

	// Health, readiness, says the database is down.
	serveWith(t, api.Handler(ops.New(pool), auth.New(cfg, pool, nil), pool, cfg),
		httptest.NewRequest(http.MethodGet, appBase+"/api/health", nil)).
		requireError(t, http.StatusServiceUnavailable, "DATABASE_ERROR")
}

// A failed health check is logged at WARN, at most once a second since the
// answer is shared, and never with the connection string.
func TestHealthLogsWhyTheDatabaseDidNotAnswer(t *testing.T) {
	logs := captureLogs(t)
	pool, password := unreachable(t)
	cfg := probeConfig()
	h := api.Handler(ops.New(pool), auth.New(cfg, pool, nil), pool, cfg)
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, appBase+"/api/health", nil))
			assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
		}()
	}
	wg.Wait()
	out := logs.String()
	assert.Equal(t, 1, strings.Count(out, `"msg":"api: the database did not answer the health check"`), out)
	// At WARN: that line's level, not another's (Handler warns at start-up
	// that it serves no web app).
	assert.Contains(t, out, `"level":"WARN","msg":"api: the database did not answer the health check"`)
	assert.Contains(t, out, "dial", "the reason is logged")
	// With the pool's counts, which say whether the pool was full.
	assert.Contains(t, out, `"pool_acquired":0`)
	assert.Contains(t, out, `"pool_idle":0`)
	assert.Contains(t, out, `"pool_max":12`)
	assert.NotContains(t, out, password)
	assert.NotContains(t, out, "postgres://")
}

// A ping refused with a Postgres error is logged by the error's SQLSTATE
// and the rest of its identifiers, never by its message or detail, as
// every Postgres error the server logs is (design 5.1). A ping reads no
// stored row, so nothing of a user's could be quoted; the rule has no
// exception all the same, since one rule is the one that is kept, and the
// SQLSTATE names each way a ping fails (57P01 a shutdown, 53300 too many
// connections, 28P01 a refused password).
func TestHealthLogsAPostgresErrorByItsSQLSTATE(t *testing.T) {
	logs := captureLogs(t)
	message, detail := recognisablePassword(t), recognisablePassword(t)
	pinger := &fakePinger{err: fmt.Errorf("db: ping: %w", &pgconn.PgError{Severity: "FATAL", Code: "57P01",
		Message: "terminating connection " + message, Detail: detail, Routine: "ProcessInterrupts"})}
	pool, _ := unreachable(t)
	cfg := probeConfig()
	h := api.Handler(ops.New(pool), auth.New(cfg, pool, nil), pinger, cfg)
	serveWith(t, h, httptest.NewRequest(http.MethodGet, appBase+"/api/health", nil)).
		requireError(t, http.StatusServiceUnavailable, "DATABASE_ERROR")
	out := logs.String()
	assert.Contains(t, out, `"msg":"api: the database did not answer the health check"`)
	assert.Contains(t, out, `"sqlstate":"57P01"`)
	assert.Contains(t, out, `"routine":"ProcessInterrupts"`)
	assert.NotContains(t, out, message, "the Postgres message was logged")
	assert.NotContains(t, out, detail, "the Postgres detail was logged")
}

// While the server is draining, GET /api/health answers 503 at once,
// whatever the database says, so a load balancer stops sending requests;
// /api/live still answers 200, so nothing restarts the server.
func TestHealthWhileDraining(t *testing.T) {
	e := newEnvNoServer(t)
	var draining atomic.Bool
	up := &fakePinger{}
	h := api.Handler(ops.New(e.pool), auth.New(e.cfg, e.pool, nil), up, e.cfg, api.Draining(draining.Load))
	get := func(target string) *response {
		return serveWith(t, h, httptest.NewRequest(http.MethodGet, appBase+target, nil))
	}
	require.Equal(t, http.StatusOK, get("/api/health").Code)
	draining.Store(true)
	get("/api/health").requireError(t, http.StatusServiceUnavailable, "UNKNOWN_ERROR", "The server is shutting down")
	assert.Equal(t, http.StatusOK, get("/api/live").Code)
	assert.Equal(t, int32(1), up.calls.Load(), "a draining server does not ping")
}

// A request that runs out of time during a database call is answered 503
// TIMEOUT with Retry-After, not 500; one whose client goes away is answered
// nothing, and its request line says 499.
func TestARequestOutOfTime(t *testing.T) {
	e := newEnv(t)
	logs := captureLogs(t)
	u := e.user()
	u.do(http.MethodGet, path("me"), nil) // the user exists before the lock
	ctx := context.Background()
	lock, err := e.tdb.Owner.Begin(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = lock.Rollback(ctx) })
	_, err = lock.Exec(ctx, `LOCK TABLE gray.projects IN ACCESS EXCLUSIVE MODE`)
	require.NoError(t, err)

	// An earlier deadline than the server's own 10 s, as a client's would be.
	short := httpx.Deadline(300 * time.Millisecond)(e.h)
	resp := serveWith(t, short, u.newRequest(http.MethodGet, path("projects"), nil))
	resp.requireError(t, http.StatusServiceUnavailable, "TIMEOUT", "The request took too long; try again in a moment")
	assert.Equal(t, "1", resp.Header.Get("Retry-After"))

	cctx, cancel := context.WithCancel(ctx)
	time.AfterFunc(200*time.Millisecond, cancel)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, u.newRequest(http.MethodGet, path("projects"), nil).WithContext(cctx))
	assert.Empty(t, rec.Body.String(), "nothing is written for a client that went away")
	assert.Contains(t, logs.String(), `"status":499`)
	assert.NotContains(t, logs.String(), `"level":"ERROR"`, "neither is the server's fault")
}

// Isolation by construction: every route that names an object in its path
// is tried by Bob with Alice's object and with a random id of the same
// shape, and the two answers must be identical in status, body and headers
// (but the request id). A route with {id} or {ref} this test does not know
// how to exercise fails it.
func TestOthersObjectsAreIndistinguishableFromMissingOnes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	alice, bob := e.user(), e.user()
	a := e.aliceWorld(t, alice)
	var bobsProject string
	{
		var projects []struct {
			ID string `json:"id"`
		}
		bob.mustDo(t, http.MethodGet, path("projects"), nil, &projects)
		require.Len(t, projects, 1)
		bobsProject = projects[0].ID
	}

	// What each {id} names, by the path segment before it.
	ids := map[string]string{"projects": a.project, "labels": a.label, "comments": a.comment, "filters": a.filter}
	// Alice's task named every way a ref can name it.
	refs := []string{a.task.ID.String(), a.task.ShortID, strings.ReplaceAll(a.task.ID.String(), "-", ""),
		strings.ToUpper(a.task.ShortID)}
	// A body for each route that takes one, valid enough to reach the
	// lookup; nil for none.
	bodies := map[string]any{
		"GET /api/v1/projects/{id}":            nil,
		"PATCH /api/v1/projects/{id}":          map[string]string{"name": "x"},
		"DELETE /api/v1/projects/{id}":         nil,
		"GET /api/internal/projects/{id}/home": nil,
		"GET /api/v1/projects/{id}/labels":     nil,
		"POST /api/v1/projects/{id}/labels":    map[string]string{"name": "x"},
		"PATCH /api/v1/labels/{id}":            map[string]string{"name": "x"},
		"DELETE /api/v1/labels/{id}":           nil,
		"GET /api/v1/tasks/{ref}":              nil,
		"PATCH /api/v1/tasks/{ref}":            map[string]string{"title": "x"},
		"DELETE /api/v1/tasks/{ref}":           nil,
		"POST /api/v1/tasks/{ref}/complete":    nil,
		"POST /api/v1/tasks/{ref}/reopen":      nil,
		"POST /api/v1/tasks/{ref}/skip":        nil,
		"POST /api/v1/tasks/{ref}/move":        map[string]string{"project_id": bobsProject},
		"PUT /api/v1/tasks/{ref}/labels":       map[string]any{"label_ids": []string{}},
		"GET /api/v1/tasks/{ref}/events":       nil,
		"GET /api/v1/tasks/{ref}/record":       nil,
		"GET /api/v1/tasks/{ref}/comments":     nil,
		"POST /api/v1/tasks/{ref}/comments":    map[string]string{"body": "x"},
		"PATCH /api/v1/comments/{id}":          map[string]string{"body": "x"},
		"DELETE /api/v1/comments/{id}":         nil,
		"GET /api/v1/filters/{id}":             nil,
		"PATCH /api/v1/filters/{id}":           map[string]string{"name": "x"},
		"DELETE /api/v1/filters/{id}":          nil,
	}

	exercised := 0
	for _, route := range api.Routes() {
		hasID, hasRef := strings.Contains(route.Path, "{id}"), strings.Contains(route.Path, "{ref}")
		if !hasID && !hasRef {
			continue
		}
		key := route.Method + " " + route.Path
		body, known := bodies[key]
		if !known {
			t.Errorf("%s names an object in its path, and this test does not exercise it", key)
			continue
		}
		var pairs [][2]string // Alice's path, a missing object's path
		if hasRef {
			for _, ref := range refs {
				pairs = append(pairs, [2]string{
					strings.Replace(route.Path, "{ref}", ref, 1),
					strings.Replace(route.Path, "{ref}", sameShape(ref), 1)})
			}
		} else {
			segment := strings.Split(route.Path, "/")[3]
			mine, ok := ids[segment]
			if !ok {
				t.Errorf("%s: no object of Alice's for /%s/{id}", key, segment)
				continue
			}
			pairs = append(pairs, [2]string{
				strings.Replace(route.Path, "{id}", mine, 1),
				strings.Replace(route.Path, "{id}", uuidShape(), 1)})
		}
		for _, p := range pairs {
			hers := bob.do(route.Method, p[0], body)
			missing := bob.do(route.Method, p[1], body)
			hers.requireError(t, http.StatusNotFound, "NOT_FOUND")
			assert.Equal(t, missing.Code, hers.Code, "%s %s", route.Method, p[0])
			assert.Equal(t, string(missing.Body), string(hers.Body), "%s %s", route.Method, p[0])
			assert.Equal(t, comparable(missing.Header), comparable(hers.Header), "%s %s", route.Method, p[0])
			exercised++
		}
	}
	assert.GreaterOrEqual(t, exercised, 50)
}

// comparable is h without what differs between any two responses.
func comparable(h http.Header) http.Header {
	out := h.Clone()
	out.Del("X-Request-Id")
	out.Del("Date")
	return out
}

func uuidShape() string { return randomUUID() }

func randomUUID() string { return uuid.NewString() }

// sameShape is a random reference of ref's form: a UUID for a UUID, and
// otherwise as many hex digits, in the same case.
func sameShape(ref string) string {
	if len(ref) == 36 {
		return randomUUID()
	}
	hex := strings.ReplaceAll(randomUUID()+randomUUID(), "-", "")[:len(ref)]
	if strings.ToUpper(ref) == ref {
		return strings.ToUpper(hex)
	}
	return hex
}

// Every variant of a request another site's page could send, or that does
// not say it came from the app, is refused on every write route and on
// sign-out before anything runs, though the session is a good one.
func TestCrossSiteVariantsAreRefusedOnEveryWrite(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	browser := e.sessionClient()
	browser.do(http.MethodGet, path("me"), nil)
	before := e.projectCount(t)

	variants := map[string]func(*http.Request){
		"Origin null":                    func(r *http.Request) { r.Header.Set("Origin", "null") },
		"a subdomain's Origin":           func(r *http.Request) { r.Header.Set("Origin", "https://staging.gray.test") },
		"a sibling's Origin":             func(r *http.Request) { r.Header.Set("Origin", "https://other.test") },
		"a look-alike Origin":            func(r *http.Request) { r.Header.Set("Origin", "https://gray.test.evil.example") },
		"the app's host over http":       func(r *http.Request) { r.Header.Set("Origin", "http://gray.test") },
		"the app's host on another port": func(r *http.Request) { r.Header.Set("Origin", "https://gray.test:8443") },
		"Sec-Fetch-Site same-site":       func(r *http.Request) { r.Header.Del("Origin"); r.Header.Set("Sec-Fetch-Site", "same-site") },
		"Sec-Fetch-Site none":            func(r *http.Request) { r.Header.Del("Origin"); r.Header.Set("Sec-Fetch-Site", "none") },
		"Sec-Fetch-Site cross-site":      func(r *http.Request) { r.Header.Del("Origin"); r.Header.Set("Sec-Fetch-Site", "cross-site") },
		"same-origin with a foreign Origin": func(r *http.Request) {
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			r.Header.Set("Origin", "https://evil.example")
		},
		"neither Origin nor Sec-Fetch-Site": func(r *http.Request) { r.Header.Del("Origin") },
		"two Origins":                       func(r *http.Request) { r.Header.Add("Origin", appBase) },
		"text/plain":                        func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") },
		"multipart":                         func(r *http.Request) { r.Header.Set("Content-Type", "multipart/form-data; boundary=x") },
		"a form":                            func(r *http.Request) { r.Header.Set("Content-Type", "application/x-www-form-urlencoded") },
		"no Content-Type":                   func(r *http.Request) { r.Header.Del("Content-Type") },
		"two Content-Types":                 func(r *http.Request) { r.Header.Add("Content-Type", "application/json") },
	}
	routes := 0
	for _, route := range api.Routes() {
		if route.Method == http.MethodGet || (route.Access != api.User && route.Access != api.SignOut) {
			continue
		}
		routes++
		for name, edit := range variants {
			req := browser.newRequest(route.Method, concrete(route.Path), `{"name":"x","title":"x","body":"x"}`)
			edit(req)
			resp := e.serve(req)
			resp.requireError(t, http.StatusForbidden, "UNAUTHORIZED", "Cross-site request refused")
			assert.Empty(t, resp.rec.Result().Cookies(), "%s %s, %s: nothing ran", route.Method, route.Path, name)
		}
	}
	assert.Equal(t, 23, routes, "every write route and sign-out")
	assert.Equal(t, before, e.projectCount(t), "nothing was written")
}
