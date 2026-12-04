package httpx_test

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/httpx"
)

// captureLogs sends the default slog logger to a buffer, as JSON, until the
// test ends. Tests that use it must not run in parallel.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	keepLoggers(t)
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	return &buf
}

func TestEnvelopeForEachCode(t *testing.T) {
	for _, c := range []struct {
		name   string
		err    *httpx.Error
		status int
		body   string
	}{
		{
			"validation with fields",
			httpx.Validation("Invalid task", map[string][]string{"title": {"is required"}, "priority": {"must be 1 to 4"}}),
			400,
			`{"error":{"code":"VALIDATION_ERROR","message":"Invalid task","fields":{"priority":["must be 1 to 4"],"title":["is required"]}}}`,
		},
		{
			"validation without fields",
			httpx.Validation("Invalid request body", nil),
			400,
			`{"error":{"code":"VALIDATION_ERROR","message":"Invalid request body"}}`,
		},
		{
			"validation with empty fields",
			httpx.Validation("Invalid request body", map[string][]string{}),
			400,
			`{"error":{"code":"VALIDATION_ERROR","message":"Invalid request body"}}`,
		},
		{"no caller", httpx.Unauthorized(false), 401, `{"error":{"code":"UNAUTHORIZED","message":"Sign-in required"}}`},
		{"caller", httpx.Unauthorized(true), 403, `{"error":{"code":"UNAUTHORIZED","message":"Not allowed"}}`},
		{"not found", httpx.NotFound(), 404, `{"error":{"code":"NOT_FOUND","message":"Not found"}}`},
		{"database", httpx.Database(), 500, `{"error":{"code":"DATABASE_ERROR","message":"Database error"}}`},
		{"unknown", httpx.Unknown(), 500, `{"error":{"code":"UNKNOWN_ERROR","message":"Something went wrong"}}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			httpx.WriteError(rec, httptest.NewRequest(http.MethodGet, "/", nil), c.err)
			assert.Equal(t, c.status, rec.Code)
			assert.Equal(t, c.body+"\n", rec.Body.String())
			assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
			assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
			assert.Equal(t, c.status, c.err.Status)
		})
	}
}

func TestErrorString(t *testing.T) {
	assert.Equal(t, "404 NOT_FOUND: Not found", httpx.NotFound().Error())
	var err error = httpx.Database()
	assert.EqualError(t, err, "500 DATABASE_ERROR: Database error")
}

func TestWriteErrorFindsAWrappedError(t *testing.T) {
	rec := httptest.NewRecorder()
	httpx.WriteError(rec, httptest.NewRequest(http.MethodGet, "/", nil),
		fmt.Errorf("loading task: %w", httpx.NotFound()))
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.JSONEq(t, `{"error":{"code":"NOT_FOUND","message":"Not found"}}`, rec.Body.String())
}

// Any other error is a 500 with a fixed message; what went wrong goes to
// the log, with the request id, and never to the client.
func TestWriteErrorHidesAndLogsOtherErrors(t *testing.T) {
	logs := captureLogs(t)
	var id string
	h := httpx.RequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id = httpx.RequestIDFrom(r.Context())
		httpx.WriteError(w, r, errors.New("connecting to db.internal failed"))
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil))

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Equal(t, `{"error":{"code":"UNKNOWN_ERROR","message":"Something went wrong"}}`+"\n", rec.Body.String())
	assert.NotContains(t, rec.Body.String(), "db.internal")

	require.NotEmpty(t, id)
	assert.Contains(t, logs.String(), "connecting to db.internal failed")
	assert.Contains(t, logs.String(), `"request_id":"`+id+`"`)
}

// An *Error with a status that is not an error status cannot be written as
// is; it becomes the generic 500.
func TestWriteErrorRefusesANonErrorStatus(t *testing.T) {
	logs := captureLogs(t)
	for _, status := range []int{0, 200, 302, 600} {
		rec := httptest.NewRecorder()
		httpx.WriteError(rec, httptest.NewRequest(http.MethodGet, "/", nil),
			&httpx.Error{Status: status, Code: "NOT_FOUND", Message: "Not found"})
		assert.Equal(t, http.StatusInternalServerError, rec.Code, "status %d", status)
		assert.JSONEq(t, `{"error":{"code":"UNKNOWN_ERROR","message":"Something went wrong"}}`, rec.Body.String())
	}
	assert.Contains(t, logs.String(), "status")
}

func TestMethodNotAllowed(t *testing.T) {
	rec := httptest.NewRecorder()
	httpx.MethodNotAllowed(rec, httptest.NewRequest(http.MethodPut, "/api/v1/tasks", nil), http.MethodGet, http.MethodPost)
	assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
	assert.Equal(t, "GET, POST", rec.Header().Get("Allow"))
	assert.Equal(t, `{"error":{"code":"VALIDATION_ERROR","message":"Method not allowed"}}`+"\n", rec.Body.String())
}

func TestWriteJSON(t *testing.T) {
	rec := httptest.NewRecorder()
	httpx.WriteJSON(rec, http.StatusCreated, map[string]any{"id": "x", "labels": []string{}})
	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.Equal(t, `{"id":"x","labels":[]}`+"\n", rec.Body.String())
}

// A value that cannot be encoded is a 500, not a 200 with half a body.
func TestWriteJSONOfAnUnencodableValue(t *testing.T) {
	logs := captureLogs(t)
	rec := httptest.NewRecorder()
	httpx.WriteJSON(rec, http.StatusOK, map[string]any{"f": func() {}})
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.JSONEq(t, `{"error":{"code":"UNKNOWN_ERROR","message":"Something went wrong"}}`, rec.Body.String())
	assert.Contains(t, logs.String(), "encode")
}

func TestWriteJSONFor(t *testing.T) {
	rec := httptest.NewRecorder()
	httpx.WriteJSONFor(rec, httptest.NewRequest(http.MethodGet, "/", nil), http.StatusOK, []int{1})
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.Equal(t, "[1]\n", rec.Body.String())
}

// WriteJSONFor's failure log carries the request's id, method and path.
func TestWriteJSONForLogsTheRequestID(t *testing.T) {
	logs := captureLogs(t)
	var id string
	h := httpx.RequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id = httpx.RequestIDFrom(r.Context())
		httpx.WriteJSONFor(w, r, http.StatusOK, map[string]any{"f": func() {}})
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil))
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	require.NotEmpty(t, id)
	assert.Contains(t, logs.String(), `"request_id":"`+id+`"`)
	assert.Contains(t, logs.String(), `"path":"/api/v1/tasks"`)
}

func TestNoContent(t *testing.T) {
	rec := httptest.NewRecorder()
	httpx.NoContent(rec)
	assert.Equal(t, http.StatusNoContent, rec.Code)
	assert.Empty(t, rec.Body.String())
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
