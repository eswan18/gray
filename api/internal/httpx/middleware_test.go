package httpx_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/httpx"
	"github.com/eswan18/gray/api/internal/testlog"
)

func TestRequestID(t *testing.T) {
	var seen []string
	h := httpx.RequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, httpx.RequestIDFrom(r.Context()))
	}))

	var sent []string
	for range 2 {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("X-Request-Id", "client-chosen")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		sent = append(sent, rec.Header().Get("X-Request-Id"))
	}

	require.Len(t, seen, 2)
	assert.Equal(t, seen, sent, "the header and the context disagree")
	for _, id := range seen {
		assert.Regexp(t, regexp.MustCompile(`^[0-9a-f]{32}$`), id)
		assert.NotEqual(t, "client-chosen", id)
	}
	assert.NotEqual(t, seen[0], seen[1])
	assert.Empty(t, httpx.RequestIDFrom(httptest.NewRequest(http.MethodGet, "/", nil).Context()))
}

// logLines decodes the JSON log lines in buf.
func logLines(t *testing.T, buf string) []map[string]any {
	t.Helper()
	var lines []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &m), line)
		lines = append(lines, m)
	}
	return lines
}

func TestLoggingLogsTheRequestAndNothingPrivate(t *testing.T) {
	logs := testlog.Capture(t)
	var id string
	h := httpx.RequestID(httpx.Logging(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id = httpx.RequestIDFrom(r.Context())
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"title":"secret-response"}`))
	})))

	r := httptest.NewRequest(http.MethodPost, "/api/v1/tasks?filter=secret-filter&token=secret-query",
		strings.NewReader(`{"title":"secret-body"}`))
	r.Header.Set("Authorization", "Bearer secret-token")
	r.Header.Set("Cookie", "token=secret-cookie")
	r.Header.Set("User-Agent", "secret-agent")
	h.ServeHTTP(httptest.NewRecorder(), r)

	out := logs.String()
	for _, private := range []string{"secret", "filter=", "Bearer", "Cookie", "User-Agent"} {
		assert.NotContains(t, out, private)
	}
	lines := logLines(t, out)
	require.Len(t, lines, 1)
	line := lines[0]
	assert.Equal(t, "INFO", line["level"])
	assert.Equal(t, "POST", line["method"])
	assert.Equal(t, "/api/v1/tasks", line["path"])
	assert.Equal(t, float64(http.StatusCreated), line["status"])
	assert.Equal(t, id, line["request_id"])
	assert.Contains(t, line, "duration_ms")
}

func TestLoggingDefaultsTheStatusTo200(t *testing.T) {
	logs := testlog.Capture(t)
	h := httpx.Logging(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	lines := logLines(t, logs.String())
	require.Len(t, lines, 1)
	assert.Equal(t, float64(http.StatusOK), lines[0]["status"])
}

// A server error's line is at ERROR; a 503, which says "not now" (a
// request out of time, identity unreachable, the database down), at WARN.
func TestLoggingAServerErrorAtErrorLevel(t *testing.T) {
	for status, level := range map[int]string{500: "ERROR", 502: "ERROR", 503: "WARN"} {
		logs := testlog.Capture(t)
		h := httpx.Logging(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
		}))
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		lines := logLines(t, logs.String())
		require.Len(t, lines, 1)
		assert.Equal(t, level, lines[0]["level"], "status %d", status)
	}
}

// A request marked Quiet, a probe the platform sends every few seconds, is
// logged at DEBUG when it succeeds, and at its usual level when it does not;
// a request not marked is logged as usual.
func TestLoggingAQuietRequest(t *testing.T) {
	for _, c := range []struct {
		quiet  bool
		status int
		level  string
	}{
		{true, http.StatusOK, "DEBUG"},
		{true, http.StatusServiceUnavailable, "WARN"},
		{true, http.StatusInternalServerError, "ERROR"},
		{true, http.StatusNotFound, "INFO"},
		{false, http.StatusOK, "INFO"},
	} {
		logs := testlog.Capture(t)
		var h http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(c.status) })
		if c.quiet {
			h = httpx.Quiet(h)
		}
		httpx.Logging(h).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/live", nil))
		lines := logLines(t, logs.String())
		require.Len(t, lines, 1)
		assert.Equal(t, c.level, lines[0]["level"], "quiet %v, status %d", c.quiet, c.status)
	}
	// Quiet outside Logging changes nothing and does not fail.
	rec := httptest.NewRecorder()
	httpx.Quiet(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})).
		ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
}

// The logged path is cut to 256 bytes at a rune boundary: an anonymous
// request for a 64 KiB path is not 64 KiB of log.
func TestLoggingCutsTheLoggedPath(t *testing.T) {
	logs := testlog.Capture(t)
	long := "/api/v1/" + strings.Repeat(string(rune(0x20AC)), 20000) // three bytes a rune
	h := httpx.Logging(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteError(w, r, errors.New("a plain error"))
	}))
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.URL.Path = long
	h.ServeHTTP(httptest.NewRecorder(), r)
	lines := logLines(t, logs.String())
	require.Len(t, lines, 2, "WriteError's line and the request line")
	for _, line := range lines {
		p, _ := line["path"].(string)
		assert.LessOrEqual(t, len(p), 256)
		assert.Greater(t, len(p), 250)
		assert.True(t, utf8.ValidString(p))
		assert.True(t, strings.HasPrefix(long, p))
	}
	assert.Equal(t, "/x", httpx.PathForLog(httptest.NewRequest(http.MethodGet, "/x?q=secret", nil)))
}

// Nothing a request carries besides its method and path is logged by any
// of the middleware, on success, on a hidden error, or on a panic: not the
// query string, a header, a cookie, a token or the body.
func TestTheMiddlewareLogNothingPrivate(t *testing.T) {
	logs := testlog.Capture(t)
	for _, inner := range []http.HandlerFunc{
		func(w http.ResponseWriter, r *http.Request) { httpx.NoContent(w) },
		func(w http.ResponseWriter, r *http.Request) { httpx.WriteError(w, r, errors.New("plain")) },
		func(w http.ResponseWriter, r *http.Request) { panic("boom") },
		func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), -time.Second)
			defer cancel()
			httpx.WriteError(w, r.WithContext(ctx), httpx.Database())
		},
	} {
		h := httpx.Recover(httpx.RequestID(httpx.Logging(inner)))
		r := httptest.NewRequest(http.MethodPost, "/api/v1/tasks?where=secret-where&token=secret-query",
			strings.NewReader(`{"title":"secret-body"}`))
		r.Header.Set("Authorization", "Bearer secret-token")
		r.Header.Set("Cookie", "__Host-token=secret-cookie")
		r.Header.Set("User-Agent", "secret-agent")
		r.Header.Set("X-Forwarded-For", "secret-address")
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	out := logs.String()
	require.NotEmpty(t, out)
	for _, private := range []string{"secret", "where=", "Bearer", "Cookie", "User-Agent", "X-Forwarded-For"} {
		assert.NotContains(t, out, private)
	}
}

// A request that ran out of time, which handlers see as a database or
// unknown error, is answered 503 TIMEOUT with Retry-After, and logged at
// WARN at most once a second. A real 4xx answer is kept.
func TestWriteErrorAfterTheDeadline(t *testing.T) {
	logs := testlog.Capture(t)
	expired := func() *http.Request {
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		t.Cleanup(cancel)
		return httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil).WithContext(ctx)
	}
	for _, err := range []error{httpx.Database(), httpx.Unknown(), errors.New("plain")} {
		rec := httptest.NewRecorder()
		httpx.WriteError(rec, expired(), err)
		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
		assert.Equal(t, "1", rec.Header().Get("Retry-After"))
		assert.Equal(t, `{"error":{"code":"TIMEOUT","message":"The request took too long; try again in a moment"}}`+"\n",
			rec.Body.String())
	}
	rec := httptest.NewRecorder()
	httpx.WriteError(rec, expired(), httpx.NotFound())
	assert.Equal(t, http.StatusNotFound, rec.Code, "a real answer is kept")
	assert.Empty(t, rec.Header().Get("Retry-After"))

	var warns int
	for _, line := range logLines(t, logs.String()) {
		if line["level"] == "WARN" {
			warns++
			assert.Equal(t, "httpx: a request ran out of time", line["msg"])
		}
		assert.NotEqual(t, "ERROR", line["level"], "%v", line)
	}
	assert.LessOrEqual(t, warns, 1, "at most one line a second")
}

// A request whose client went away is answered nothing, logged at DEBUG,
// and its request line says 499.
func TestWriteErrorAfterTheClientWentAway(t *testing.T) {
	logs := testlog.Capture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, err := range []error{httpx.Database(), httpx.NotFound(), errors.New("plain")} {
		rec := httptest.NewRecorder()
		h := httpx.Logging(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			httpx.WriteError(w, r, err)
		}))
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil).WithContext(ctx))
		assert.Empty(t, rec.Body.String())
		assert.Empty(t, rec.Header().Get("Content-Type"), "nothing was written")
	}
	var statuses []float64
	for _, line := range logLines(t, logs.String()) {
		assert.Contains(t, []any{"DEBUG", "INFO"}, line["level"], "%v", line)
		if s, ok := line["status"].(float64); ok {
			statuses = append(statuses, s)
		}
	}
	assert.Equal(t, []float64{499, 499, 499}, statuses)
}

// RequestIDHandler adds the request id of the context a record is logged
// with, once, and nothing when there is none.
func TestRequestIDHandler(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(httpx.RequestIDHandler(slog.NewJSONHandler(&buf, nil)))
	var id string
	httpx.RequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id = httpx.RequestIDFrom(r.Context())
		logger.InfoContext(r.Context(), "with")
		logger.InfoContext(r.Context(), "already", "request_id", id)
		logger.With("k", "v").InfoContext(r.Context(), "derived")
		logger.WithGroup("g").InfoContext(r.Context(), "grouped", "x", 1)
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	logger.InfoContext(context.Background(), "without")
	logger.Info("no context")

	lines := logLines(t, buf.String())
	require.Len(t, lines, 6)
	for _, line := range lines[:3] {
		assert.Equal(t, id, line["request_id"], "%v", line)
	}
	assert.Equal(t, "v", lines[2]["k"])
	assert.Contains(t, buf.String(), id, "the grouped line carries it too")
	for _, line := range lines[4:] {
		assert.NotContains(t, line, "request_id")
	}
	// Never twice in one line.
	for _, raw := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		assert.LessOrEqual(t, strings.Count(raw, `"request_id"`), 1, raw)
	}
}

// The middleware order the server uses: recover outermost, then request id,
// then logging. A panic is answered with the envelope, logged with its
// stack, and the request line records a 500.
func TestRecover(t *testing.T) {
	logs := testlog.Capture(t)
	h := httpx.Recover(httpx.RequestID(httpx.Logging(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom: secret-panic-detail")
	}))))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil))

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Equal(t, `{"error":{"code":"UNKNOWN_ERROR","message":"Something went wrong"}}`+"\n", rec.Body.String())
	assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.NotContains(t, rec.Body.String(), "secret-panic-detail")

	panicLine, requestLine := splitPanicLog(t, logs.String())
	require.NotNil(t, panicLine, logs.String())
	assert.Equal(t, "boom: secret-panic-detail", panicLine["panic"])
	assert.Equal(t, "string", panicLine["panic_type"])
	assert.Contains(t, panicLine["stack"], "middleware_test.go")
	assert.Equal(t, rec.Header().Get("X-Request-Id"), panicLine["request_id"])
	require.NotNil(t, requestLine, logs.String())
	assert.Equal(t, float64(http.StatusInternalServerError), requestLine["status"])
}

// splitPanicLog finds Recover's line and Logging's line among the logs.
func splitPanicLog(t *testing.T, logs string) (panicLine, requestLine map[string]any) {
	t.Helper()
	for _, line := range logLines(t, logs) {
		if _, ok := line["panic_type"]; ok {
			panicLine = line
		} else if _, ok := line["status"]; ok {
			requestLine = line
		}
	}
	return panicLine, requestLine
}

type panicPayload struct{ Secret string }

// A panic's value can carry anything, user data included, so Recover logs
// it only when it is an error or a string, and then at most 200 bytes of it.
// Its type and the stack are always logged.
func TestRecoverLogsOnlySafePanicValues(t *testing.T) {
	long := strings.Repeat("x", 300)
	euros := strings.Repeat(string(rune(0x20AC)), 100) // 300 bytes, three per rune
	for _, c := range []struct {
		name      string
		value     any
		wantType  string
		wantValue any // nil: no "panic" member at all
	}{
		{"string", "boom", "string", "boom"},
		{"error", errors.New("bad thing"), "*errors.errorString", "bad thing"},
		{"long string", long, "string", long[:200]},
		// Cut at a rune boundary: 66 runes, 198 bytes.
		{"multi-byte string", euros, "string", euros[:198]},
		{"struct", panicPayload{Secret: "secret-in-struct"}, "httpx_test.panicPayload", nil},
		{"pointer", &panicPayload{Secret: "secret-in-pointer"}, "*httpx_test.panicPayload", nil},
		{"int", 42, "int", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			logs := testlog.Capture(t)
			h := httpx.Recover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				panic(c.value)
			}))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
			assert.Equal(t, http.StatusInternalServerError, rec.Code)

			line, _ := splitPanicLog(t, logs.String())
			require.NotNil(t, line, logs.String())
			assert.Equal(t, c.wantType, line["panic_type"])
			assert.Contains(t, line["stack"], "middleware_test.go")
			value, logged := line["panic"]
			if c.wantValue == nil {
				assert.False(t, logged, "logged %v", value)
				assert.NotContains(t, logs.String(), "secret-in")
				return
			}
			assert.Equal(t, c.wantValue, value)
		})
	}
}

// Once the response has started, nothing more can honestly be sent.
func TestRecoverAfterTheResponseStarted(t *testing.T) {
	testlog.Capture(t)
	h := httpx.Recover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("partial"))
		panic("late")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "partial", rec.Body.String())
}

// http.ErrAbortHandler is how a handler aborts a response on purpose; it is
// passed on to net/http, which handles it quietly.
func TestRecoverPassesErrAbortHandlerOn(t *testing.T) {
	testlog.Capture(t)
	h := httpx.Recover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic(http.ErrAbortHandler)
	}))
	assert.PanicsWithValue(t, http.ErrAbortHandler, func() {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	})
}

func TestNoStore(t *testing.T) {
	h := httpx.NoStore(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{})
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
}

// The wrapper the middleware put around the ResponseWriter still lets a
// handler reach the real one, to flush for example.
func TestMiddlewareKeepsTheResponseControllerWorking(t *testing.T) {
	testlog.Capture(t)
	var flushErr error
	h := httpx.Recover(httpx.Logging(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("x"))
		flushErr = http.NewResponseController(w).Flush()
	})))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.NoError(t, flushErr)
	assert.True(t, rec.Flushed)
}

// panickyError is an error whose Error method itself panics, with text
// that must never reach a log.
type panickyError struct{}

func (panickyError) Error() string { panic("secret-from-Error") }

// isPanicky is an error whose Is method panics, which errors.Is would call.
type isPanicky struct{}

func (isPanicky) Error() string { return "is-panicky" }
func (isPanicky) Is(error) bool { panic("secret-from-Is") }
func (isPanicky) Unwrap() error { panic("secret-from-Unwrap") }

// A panic whose value is an error with a misbehaving Error, Is or Unwrap
// method is still answered with the envelope and logged, and the method's
// own panic goes nowhere: not to net/http, which would log it, and not to
// the log.
func TestRecoverGuardsAPanickingErrorValue(t *testing.T) {
	for _, value := range []any{panickyError{}, isPanicky{}} {
		t.Run(fmt.Sprintf("%T", value), func(t *testing.T) {
			logs := testlog.Capture(t)
			h := httpx.Recover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				panic(value)
			}))
			rec := httptest.NewRecorder()
			assert.NotPanics(t, func() { h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil)) })
			assert.Equal(t, http.StatusInternalServerError, rec.Code)
			assert.Equal(t, `{"error":{"code":"UNKNOWN_ERROR","message":"Something went wrong"}}`+"\n", rec.Body.String())
			assert.NotContains(t, logs.String(), "secret-from")
			line, _ := splitPanicLog(t, logs.String())
			require.NotNil(t, line, logs.String())
			assert.Equal(t, fmt.Sprintf("%T", value), line["panic_type"])
		})
	}
}

// LimitBody caps every request body at MaxBodyBytes with
// http.MaxBytesReader, so a handler that reads the body itself cannot read
// more, and the server closes a connection whose client sends more.
func TestLimitBody(t *testing.T) {
	var read int
	var readErr error
	h := httpx.LimitBody(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b []byte
		b, readErr = io.ReadAll(r.Body)
		read = len(b)
	}))

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/",
		strings.NewReader(strings.Repeat("a", httpx.MaxBodyBytes))))
	require.NoError(t, readErr)
	assert.Equal(t, httpx.MaxBodyBytes, read)

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/",
		strings.NewReader(strings.Repeat("a", httpx.MaxBodyBytes+1))))
	var tooBig *http.MaxBytesError
	require.ErrorAs(t, readErr, &tooBig)
	assert.Equal(t, httpx.MaxBodyBytes, read)

	// A request with no body is left alone.
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Body = nil
	var body io.ReadCloser = http.NoBody
	httpx.LimitBody(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body = r.Body
	})).ServeHTTP(httptest.NewRecorder(), r)
	assert.Nil(t, body)
}

// Over a real connection, a body over the cap is answered and the
// connection is closed, so the client cannot keep streaming into it.
func TestLimitBodyClosesTheConnection(t *testing.T) {
	srv := httptest.NewServer(httpx.LimitBody(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			httpx.WriteError(w, r, httpx.Validation("Invalid request body", nil))
			return
		}
		httpx.NoContent(w)
	})))
	defer srv.Close()
	resp, err := http.Post(srv.URL, "application/json",
		strings.NewReader(strings.Repeat("a", 2*httpx.MaxBodyBytes)))
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.True(t, resp.Close, "the server did not close the connection")
}

// SecurityHeaders sets the same headers on every response, an error, a
// success and a panic alike.
func TestSecurityHeaders(t *testing.T) {
	testlog.Capture(t)
	want := map[string]string{
		"X-Content-Type-Options":       "nosniff",
		"X-Frame-Options":              "DENY",
		"Referrer-Policy":              "no-referrer",
		"Content-Security-Policy":      "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'",
		"Cross-Origin-Resource-Policy": "same-origin",
	}
	for name, inner := range map[string]http.HandlerFunc{
		"success": func(w http.ResponseWriter, r *http.Request) { httpx.WriteJSON(w, http.StatusOK, map[string]int{}) },
		"error":   func(w http.ResponseWriter, r *http.Request) { httpx.WriteError(w, r, httpx.NotFound()) },
		"panic":   func(w http.ResponseWriter, r *http.Request) { panic("x") },
	} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			httpx.SecurityHeaders(httpx.Recover(inner)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
			for header, value := range want {
				assert.Equal(t, value, rec.Header().Get(header), header)
			}
		})
	}
}

// Deadline gives the request's context a deadline that d bounds, and keeps
// an earlier one.
func TestDeadline(t *testing.T) {
	var deadline time.Time
	var ok bool
	h := httpx.Deadline(time.Minute)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deadline, ok = r.Context().Deadline()
	}))
	start := time.Now()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	require.True(t, ok)
	assert.WithinDuration(t, start.Add(time.Minute), deadline, 5*time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	want, _ := ctx.Deadline()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
	assert.Equal(t, want, deadline)
}
