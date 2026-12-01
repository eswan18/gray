package httpx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"
	"unicode/utf8"
)

// RequestIDHeader is the response header that carries the request id.
const RequestIDHeader = "X-Request-Id"

type requestIDKey struct{}

// RequestIDFrom returns the id RequestID gave the request, or "".
func RequestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// requestIDOf is the request's id as a middleware outside RequestID can see
// it: from the context when RequestID ran first, and otherwise from the
// response header RequestID set.
func requestIDOf(w http.ResponseWriter, r *http.Request) string {
	if id := RequestIDFrom(r.Context()); id != "" {
		return id
	}
	return w.Header().Get(RequestIDHeader)
}

// RequestID gives every request a new random id, puts it in the context for
// RequestIDFrom and the log lines, and sends it back in X-Request-Id. An id
// the client sends is ignored: it would be a way to write into the logs.
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b [16]byte
		_, _ = rand.Read(b[:]) // never fails; see crypto/rand.Read
		id := hex.EncodeToString(b[:])
		w.Header().Set(RequestIDHeader, id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id)))
	})
}

// statusWriter records the status a handler sends.
type statusWriter struct {
	http.ResponseWriter
	status int // 0 until the response starts
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status == 0 && status >= 200 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the writer underneath, to
// flush for example.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Logging writes one line per request when it ends: method, path, status,
// duration and request id, at error level for a 5xx and info otherwise. It
// never logs headers, cookies, the query string or a body: a query string
// can carry a filter or an OAuth code. A request whose handler panicked
// before responding is logged as the 500 Recover sends.
func Logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		returned := false
		defer func() {
			status := sw.status
			if status == 0 {
				status = http.StatusOK
				if !returned {
					status = http.StatusInternalServerError
				}
			}
			level := slog.LevelInfo
			if status >= 500 {
				level = slog.LevelError
			}
			slog.LogAttrs(r.Context(), level, "http request",
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.Int("status", status),
				slog.Float64("duration_ms", float64(time.Since(start).Microseconds())/1000),
				slog.String("request_id", requestIDOf(w, r)),
			)
		}()
		next.ServeHTTP(sw, r)
		returned = true
	})
}

// Recover turns a panic in a handler into 500 UNKNOWN_ERROR, and logs the
// panic's type and stack with the request id; the client sees none of it.
// The panic's value can carry anything, user data included, so it is logged
// (as "panic") only when it is an error or a string, and then at most
// maxPanicBytes of it. If the response had already started, nothing more is
// sent. A panic with http.ErrAbortHandler, how a handler aborts a response
// on purpose, is passed on to net/http.
func Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w}
		defer func() {
			rec := recover()
			if rec == nil {
				return
			}
			if err, ok := rec.(error); ok && errors.Is(err, http.ErrAbortHandler) {
				panic(rec)
			}
			attrs := []any{"panic_type", fmt.Sprintf("%T", rec)}
			switch v := rec.(type) {
			case error:
				attrs = append(attrs, "panic", truncate(v.Error(), maxPanicBytes))
			case string:
				attrs = append(attrs, "panic", truncate(v, maxPanicBytes))
			}
			attrs = append(attrs, "stack", string(debug.Stack()),
				"method", r.Method, "path", r.URL.Path, "request_id", requestIDOf(w, r))
			slog.ErrorContext(r.Context(), "httpx: panic in handler", attrs...)
			if sw.status == 0 {
				writeEnvelope(sw, Unknown())
			}
		}()
		next.ServeHTTP(sw, r)
	})
}

// maxPanicBytes is the most of a panic's value Recover logs.
const maxPanicBytes = 200

// truncate shortens s to at most n bytes, cutting at a rune boundary.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// NoStore sets Cache-Control: no-store, which every /api/v1 response needs.
func NoStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}
