package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/filter/pgparse"
	"github.com/eswan18/gray/api/internal/httpx"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/testdb"
)

// captureLogs sends slog's default logger to a buffer until the test ends.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	keepLoggers(t)
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	return &buf
}

// secretError is an error whose text must never be logged or sent.
type secretError struct{}

func (secretError) Error() string { return "secret-error-text" }

// Every error a handler can meet is converted by one function, by its code,
// to the status and body the client sees; nothing else reaches
// httpx.WriteError.
func TestErrorsAreConvertedByCode(t *testing.T) {
	fields := map[string][]string{"title": {"title is required"}}
	for _, c := range []struct {
		name       string
		err        error
		status     int
		body       string
		retryAfter string
		logged     bool
	}{
		{"validation", ops.Validation("Invalid request", fields), 400,
			`{"error":{"code":"VALIDATION_ERROR","message":"Invalid request","fields":{"title":["title is required"]}}}`, "", false},
		{"not found", ops.NotFound(), 404, `{"error":{"code":"NOT_FOUND","message":"Not found"}}`, "", false},
		{"not found, wrapped", fmt.Errorf("x: %w", ops.NotFound()), 404, `{"error":{"code":"NOT_FOUND","message":"Not found"}}`, "", false},
		{"unauthorized", ops.Unauthorized(), 403, `{"error":{"code":"UNAUTHORIZED","message":"Not allowed"}}`, "", false},
		{"conflict", ops.Conflict("This task was edited after it was completed; reopen is no longer possible"), 409,
			`{"error":{"code":"CONFLICT","message":"This task was edited after it was completed; reopen is no longer possible"}}`, "", false},
		{"busy", ops.Busy("The server is busy running other filters; try again in a moment"), 429,
			`{"error":{"code":"BUSY","message":"The server is busy running other filters; try again in a moment"}}`, "1", false},
		{"timeout", &ops.Error{Code: ops.CodeTimeout, Message: "secret-error-text"}, 503,
			`{"error":{"code":"TIMEOUT","message":"The request took too long; try again in a moment"}}`, "1", false},
		{"database", ops.DatabaseError(), 500, `{"error":{"code":"DATABASE_ERROR","message":"Database error"}}`, "", false},
		{"database with another message", &ops.Error{Code: ops.CodeDatabase, Message: "secret-error-text"}, 500,
			`{"error":{"code":"DATABASE_ERROR","message":"Database error"}}`, "", false},
		{"unknown", ops.Unknown(), 500, `{"error":{"code":"UNKNOWN_ERROR","message":"Something went wrong"}}`, "", false},
		{"a code ops does not have", &ops.Error{Code: "TEAPOT", Message: "secret-error-text"}, 500,
			`{"error":{"code":"UNKNOWN_ERROR","message":"Something went wrong"}}`, "", true},
		{"httpx's own", httpx.Validation("Invalid request body", nil), 400,
			`{"error":{"code":"VALIDATION_ERROR","message":"Invalid request body"}}`, "", false},
		{"neither", secretError{}, 500, `{"error":{"code":"UNKNOWN_ERROR","message":"Something went wrong"}}`, "", true},
		{"neither, wrapped", fmt.Errorf("wrapped: %w", secretError{}), 500,
			`{"error":{"code":"UNKNOWN_ERROR","message":"Something went wrong"}}`, "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			logs := captureLogs(t)
			rec := httptest.NewRecorder()
			writeError(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil), c.err)
			assert.Equal(t, c.status, rec.Code)
			assert.Equal(t, c.body+"\n", rec.Body.String())
			assert.Equal(t, c.retryAfter, rec.Header().Get("Retry-After"))
			assert.NotContains(t, rec.Body.String(), "secret-error-text")
			assert.NotContains(t, logs.String(), "secret-error-text", "an error's text is never logged here")
			if c.logged {
				lines := bytes.Count(logs.Bytes(), []byte("\n"))
				assert.Equal(t, 1, lines, "one log line: %s", logs)
			} else {
				assert.Empty(t, logs.String())
			}
		})
	}
}

// maxWhereBytes is the filter parser's own limit.
func TestWhereCapIsTheParsersLimit(t *testing.T) {
	assert.Equal(t, pgparse.MaxInputBytes, maxWhereBytes)
}

// Every /api/v1 request, signed in or not, has a deadline of apiTimeout
// from when it arrives, and the sign-in routes one of signInTimeout: the
// probes stand in for a handler and look at the context they get.
func TestRequestsHaveADeadline(t *testing.T) {
	saved := routeTable
	t.Cleanup(func() { routeTable = saved })
	var got = map[string]time.Duration{}
	probe := func(name string) func(*server) http.Handler {
		return func(*server) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				deadline, ok := r.Context().Deadline()
				if ok {
					got[name] = time.Until(deadline)
				}
				httpx.NoContent(w)
			})
		}
	}
	routeTable = append(append([]Route{}, saved...),
		Route{Method: "GET", Path: "/api/v1/probe-user", Access: User, Scope: ScopeRead, handle: probe("user")},
		Route{Method: "POST", Path: "/api/v1/probe-out", Access: SignOut, handle: probe("signout")},
		Route{Method: "GET", Path: "/api/probe-public", Access: Public, handle: probe("public")},
		Route{Method: "GET", Path: "/api/v1/probe-public", Access: Public, handle: probe("public v1")},
	)

	tdb := testdb.Fresh(t)
	idp := idptest.New(t)
	cfg := config.Config{AppBaseURL: "https://gray.test", Env: "test", AllowedUserIDs: []uuid.UUID{}}
	idp.Configure(&cfg)
	pool, err := db.Open(context.Background(), tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	h := Handler(ops.New(pool), auth.New(cfg, pool, nil), pool, cfg)

	req := httptest.NewRequest(http.MethodGet, "https://gray.test/api/v1/probe-user", nil)
	req.Header.Set("Authorization", "Bearer "+idp.BearerToken(idptest.NewSub(), "gray:read"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())

	req = httptest.NewRequest(http.MethodPost, "https://gray.test/api/v1/probe-out", nil)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://gray.test")
	h.ServeHTTP(httptest.NewRecorder(), req)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "https://gray.test/api/probe-public", nil))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "https://gray.test/api/v1/probe-public", nil))

	for _, name := range []string{"user", "signout", "public v1"} {
		require.Contains(t, got, name)
		assert.Greater(t, got[name], apiTimeout-2*time.Second, name)
		assert.LessOrEqual(t, got[name], apiTimeout, name)
	}
	assert.NotContains(t, got, "public", "the probes outside /api/v1 bound themselves")
	assert.Equal(t, 10*time.Second, apiTimeout)
}

// Sign-in's lookup of a Gray user, which a request waits for before it has
// a caller, ends inside the request's deadline with 2 s to spare: a lookup
// the database does not answer in time, as while it wakes from suspension,
// is answered TIMEOUT by the lookup's own bound, not cut off by the
// request's, and one that succeeds late leaves the request time for its
// own work (server design 5.3, "Waking the database").
func TestALookupEndsInsideItsRequestsDeadline(t *testing.T) {
	assert.Equal(t, 8*time.Second, auth.LookupTimeout)
	assert.LessOrEqual(t, auth.LookupTimeout+2*time.Second, apiTimeout)
}

// A route with no access fails closed: 500, and its handler never runs.
func TestARouteWithoutAccessFailsClosed(t *testing.T) {
	saved := routeTable
	t.Cleanup(func() { routeTable = saved })
	ran := false
	routeTable = []Route{{Method: "GET", Path: "/api/v1/x", handle: func(*server) http.Handler {
		return http.HandlerFunc(func(http.ResponseWriter, *http.Request) { ran = true })
	}}}
	logs := captureLogs(t)
	cfg := config.Config{AppBaseURL: "https://gray.test"}
	pool, err := db.Open(context.Background(), "postgres://u:p@127.0.0.1:1/d")
	require.NoError(t, err)
	defer pool.Close()
	h := Handler(ops.New(pool), auth.New(cfg, pool, nil), pool, cfg)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://gray.test/api/v1/x", nil))
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.False(t, ran)
	assert.Contains(t, logs.String(), "has no access")
}

// Every request's body is capped at the edge of the handler, before any
// route sees it: a route that read the body itself could not read more
// than httpx.MaxBodyBytes.
func TestEveryRequestBodyIsCappedBeforeTheRoute(t *testing.T) {
	saved := routeTable
	t.Cleanup(func() { routeTable = saved })
	var read int
	var readErr error
	routeTable = []Route{{Method: "POST", Path: "/api/v1/probe", Access: SignOut, handle: func(*server) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, err := io.ReadAll(r.Body)
			read, readErr = len(b), err
			httpx.NoContent(w)
		})
	}}}
	cfg := config.Config{AppBaseURL: "https://gray.test"}
	pool, err := db.Open(context.Background(), "postgres://u:p@127.0.0.1:1/d")
	require.NoError(t, err)
	defer pool.Close()
	h := Handler(ops.New(pool), auth.New(cfg, pool, nil), pool, cfg)
	for _, size := range []int{httpx.MaxBodyBytes, httpx.MaxBodyBytes + 1} {
		req := httptest.NewRequest(http.MethodPost, "https://gray.test/api/v1/probe", strings.NewReader(strings.Repeat("a", size)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://gray.test")
		h.ServeHTTP(httptest.NewRecorder(), req)
		if size <= httpx.MaxBodyBytes {
			assert.NoError(t, readErr)
			assert.Equal(t, size, read)
			continue
		}
		var tooBig *http.MaxBytesError
		assert.ErrorAs(t, readErr, &tooBig)
		assert.Equal(t, httpx.MaxBodyBytes, read)
	}
}

// The handler adapter checks the caller itself rather than trusting that
// auth.Require ran: without one it answers 401 and the handler never runs.
func TestUserHandlersCheckTheCallerThemselves(t *testing.T) {
	ran := false
	h := (&server{}).user(func(http.ResponseWriter, *http.Request, uuid.UUID) error {
		ran = true
		return nil
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/me", nil))
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Equal(t, `{"error":{"code":"UNAUTHORIZED","message":"Sign-in required"}}`+"\n", rec.Body.String())
	assert.False(t, ran)
}

// Every User route of the table takes one of its caller's request slots
// before it runs, and no other route takes one: the slots are wired from the
// route table, so a User route added later is behind them too. With the
// caller's only slot held by a request on a probe route, each User route
// answers BUSY without running, while the other routes, another user, and
// an anonymous caller are not held up.
func TestTheRouteTableLimitsEveryUserRoute(t *testing.T) {
	saved := routeTable
	t.Cleanup(func() { routeTable = saved })
	entered, leave := make(chan struct{}), make(chan struct{})
	routeTable = append(append([]Route{}, saved...),
		Route{Method: "GET", Path: "/api/v1/probe-hold", Access: User, Scope: ScopeRead,
			handle: func(*server) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					entered <- struct{}{}
					<-leave
					httpx.NoContent(w)
				})
			}})

	tdb := testdb.Fresh(t)
	idp := idptest.New(t)
	cfg := config.Config{AppBaseURL: "https://gray.test", Env: "test", AllowedUserIDs: []uuid.UUID{}}
	idp.Configure(&cfg)
	pool, err := db.Open(context.Background(), tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	var limiter *httpx.RequestLimiter
	h := Handler(ops.New(pool), auth.New(cfg, pool, nil), pool, cfg, func(s *server) {
		require.Equal(t, maxRequestsPerUser, 4)
		assert.Equal(t, config.DefaultDatabaseMaxConns-4, userRequestSlots(cfg))
		assert.Equal(t, 4, userRequestSlots(config.Config{DatabaseMaxConns: config.MinDatabaseMaxConns}))
		s.requests = httpx.NewRequestLimiter(1, 10, 50*time.Millisecond)
		limiter = s.requests
	})

	alice := idp.BearerToken(idptest.NewSub(), "gray:read gray:write")
	bob := idp.BearerToken(idptest.NewSub(), "gray:read gray:write")
	do := func(method, target, token string) *httptest.ResponseRecorder {
		var body io.Reader
		if method != http.MethodGet {
			body = strings.NewReader(`{}`)
		}
		req := httptest.NewRequest(method, "https://gray.test"+target, body)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", "https://gray.test")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	// Each signs in once first, so that the requests below find them.
	require.Equal(t, http.StatusOK, do("GET", "/api/v1/me", alice).Code)
	require.Equal(t, http.StatusOK, do("GET", "/api/v1/me", bob).Code)

	held := make(chan int, 1)
	go func() { held <- do("GET", "/api/v1/probe-hold", alice).Code }()
	<-entered
	require.Equal(t, 1, limiter.InUse())

	users := 0
	for _, route := range saved {
		target := strings.ReplaceAll(strings.ReplaceAll(route.Path, "{id}", uuid.NewString()), "{ref}", "0123abcd")
		rec := do(route.Method, target, alice)
		if route.Access == User {
			users++
			assert.Equal(t, http.StatusTooManyRequests, rec.Code, "%s %s: %s", route.Method, route.Path, rec.Body)
			assert.Contains(t, rec.Body.String(), `"code":"BUSY"`, "%s %s", route.Method, route.Path)
			assert.Equal(t, "1", rec.Header().Get("Retry-After"), "%s %s", route.Method, route.Path)
			// Another user, and nobody, are not held up by alice's slot.
			assert.NotEqual(t, http.StatusTooManyRequests, do(route.Method, target, bob).Code, "%s %s", route.Method, route.Path)
			assert.Equal(t, http.StatusUnauthorized, do(route.Method, target, "").Code, "%s %s", route.Method, route.Path)
			continue
		}
		assert.NotEqual(t, http.StatusTooManyRequests, rec.Code, "%s %s takes a slot", route.Method, route.Path)
	}
	assert.Equal(t, 34, users, "every User route was tried")
	close(leave)
	assert.Equal(t, http.StatusNoContent, <-held)
	assert.Zero(t, limiter.InUse())
}

// The two probes, and nothing else, are quiet: a probe that succeeds is
// logged at DEBUG, since the platform calls it every few seconds, and one
// that fails at its usual level.
func TestOnlyTheProbesAreQuiet(t *testing.T) {
	var quiet []string
	for _, r := range routeTable {
		if r.quiet {
			quiet = append(quiet, r.Method+" "+r.Path)
		}
	}
	assert.Equal(t, []string{"GET /api/health", "GET /api/live"}, quiet)

	var buf bytes.Buffer
	keepLoggers(t)
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	cfg := config.Config{AppBaseURL: "https://gray.test"}
	pool, err := db.Open(context.Background(), "postgres://u:p@127.0.0.1:1/d?connect_timeout=1")
	require.NoError(t, err)
	defer pool.Close()
	var down bool
	h := Handler(ops.New(pool), auth.New(cfg, pool, nil), pingerFunc(func(context.Context) error {
		if down {
			return errors.New("down")
		}
		return nil
	}), cfg)
	level := func(target string) string {
		buf.Reset()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "https://gray.test"+target, nil))
		for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
			if strings.Contains(line, `"msg":"http request"`) {
				return regexp.MustCompile(`"level":"([A-Z]+)"`).FindStringSubmatch(line)[1]
			}
		}
		return ""
	}
	assert.Equal(t, "DEBUG", level("/api/health"))
	assert.Equal(t, "DEBUG", level("/api/live"))
	assert.Equal(t, "INFO", level("/api/v1/config"))
	down = true
	time.Sleep(healthTTL + 100*time.Millisecond)
	assert.Equal(t, "WARN", level("/api/health"), "a failing probe is not quiet")
}

type pingerFunc func(context.Context) error

func (f pingerFunc) Ping(ctx context.Context) error { return f(ctx) }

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
