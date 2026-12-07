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

// statusClientClosed is the status a request line records when the client
// went away before anything was written: nginx's 499. Nothing is sent.
const statusClientClosed = 499

// maxLoggedPath is the most of a request's path a log line holds.
const maxLoggedPath = 256

// PathForLog is r's path as log lines show it: the decoded path only, never
// the query string, cut to maxLoggedPath bytes at a rune boundary, since
// anyone can send a path of tens of kilobytes.
func PathForLog(r *http.Request) string {
	return truncate(r.URL.Path, maxLoggedPath)
}

// Logging writes one line per request when it ends: method, path (as
// PathForLog gives it), status, duration and request id; at error level
// for a 5xx but 503, which says "not now", at warn level for a 503, and at
// info level otherwise, except that a request marked Quiet that succeeded
// (a status below 400) is logged at debug level. It never logs headers, cookies, the query string
// or a body: a query string can carry a filter or an OAuth code. A request
// whose handler panicked before responding is logged as the 500 Recover
// sends, and one whose client went away before anything was written as
// 499.
func Logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		returned := false
		hint := &logHint{}
		defer func() {
			status := sw.status
			if status == 0 {
				switch {
				case !returned:
					status = http.StatusInternalServerError
				case errors.Is(r.Context().Err(), context.Canceled):
					status = statusClientClosed
				default:
					status = http.StatusOK
				}
			}
			level := slog.LevelInfo
			switch {
			case status == http.StatusServiceUnavailable:
				level = slog.LevelWarn
			case status >= 500:
				level = slog.LevelError
			case hint.quiet && status < 400:
				level = slog.LevelDebug
			}
			slog.LogAttrs(r.Context(), level, "http request",
				slog.String("method", r.Method),
				slog.String("path", PathForLog(r)),
				slog.Int("status", status),
				slog.Float64("duration_ms", float64(time.Since(start).Microseconds())/1000),
				slog.String("request_id", requestIDOf(w, r)),
			)
		}()
		ctx := withRequestInfo(context.WithValue(r.Context(), logHintKey{}, hint))
		next.ServeHTTP(sw, r.WithContext(ctx))
		returned = true
	})
}

// logHint is what a handler inside Logging tells it about its request's
// line. The handler runs on Logging's goroutine and has returned before
// Logging reads it.
type logHint struct {
	quiet bool
}

type logHintKey struct{}

// Quiet marks its requests as ones Logging logs at debug level when they
// succeed: the probes, which a platform sends every few seconds and which
// would otherwise fill the log with lines that say nothing. A failure is
// logged at its usual level. Outside Logging it does nothing.
func Quiet(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h, ok := r.Context().Value(logHintKey{}).(*logHint); ok {
			h.quiet = true
		}
		next.ServeHTTP(w, r)
	})
}

// Recover turns a panic in a handler into 500 UNKNOWN_ERROR, and logs the
// panic's type and stack with the request id; the client sees none of it.
// The panic's value can carry anything, user data included, so it is logged
// (as "panic") only when it is an error or a string, and then at most
// maxPanicBytes of it. If the response had already started, nothing more is
// sent. A panic with http.ErrAbortHandler, how a handler aborts a response
// on purpose, is passed on to net/http.
//
// The value's own methods are not trusted either: an error whose Error, Is
// or Unwrap method panics is logged without its text, and that second panic
// goes no further.
func Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w}
		// The route and account learnt inside reach the panic's line.
		r = r.WithContext(withRequestInfo(r.Context()))
		defer func() {
			rec := recover()
			if rec == nil {
				return
			}
			if isAbort(rec) {
				panic(rec)
			}
			attrs := []any{"panic_type", fmt.Sprintf("%T", rec)}
			switch v := rec.(type) {
			case error:
				if text, ok := errorText(v); ok {
					attrs = append(attrs, "panic", truncate(text, maxPanicBytes))
				}
			case string:
				attrs = append(attrs, "panic", truncate(v, maxPanicBytes))
			}
			attrs = append(attrs, "stack", string(debug.Stack()),
				"method", r.Method, "path", PathForLog(r), "request_id", requestIDOf(w, r))
			slog.ErrorContext(r.Context(), "httpx: panic in handler", attrs...)
			if sw.status == 0 {
				writeEnvelope(sw, Unknown())
			}
		}()
		next.ServeHTTP(sw, r)
	})
}

// isAbort reports whether a panic's value is, or wraps,
// http.ErrAbortHandler. errors.Is calls the value's own Is and Unwrap
// methods, so a panic in one of them is caught and counts as no.
func isAbort(rec any) (abort bool) {
	err, ok := rec.(error)
	if !ok {
		return false
	}
	defer func() {
		if recover() != nil {
			abort = false
		}
	}()
	return errors.Is(err, http.ErrAbortHandler)
}

// errorText is err.Error(), and false if that panics.
func errorText(err error) (text string, ok bool) {
	defer func() {
		if recover() != nil {
			text, ok = "", false
		}
	}()
	return err.Error(), true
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

// LimitBody caps every request's body at MaxBodyBytes with
// http.MaxBytesReader. A read past the cap fails, and the server closes the
// connection after answering, so a client cannot keep streaming a body
// nobody reads. It must wrap the server's own ResponseWriter, before any
// middleware wraps it, because MaxBytesReader can only tell the server to
// close the connection through that writer.
func LimitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, MaxBodyBytes)
		}
		next.ServeHTTP(w, r)
	})
}

// securityHeaders are set on every response. The API answers JSON and
// redirects, never a page, so the policy allows nothing to load, frame or
// submit; nothing this server sends can be sniffed into a script, framed, or
// read by another origin's page. They suit an API only: the web app's page,
// the one response that is a page, replaces the policy with its own
// (internal/api's appPolicy).
var securityHeaders = [][2]string{
	{"X-Content-Type-Options", "nosniff"},
	{"X-Frame-Options", "DENY"},
	{"Referrer-Policy", "no-referrer"},
	{"Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"},
	{"Cross-Origin-Resource-Policy", "same-origin"},
}

// SecurityHeaders sets securityHeaders on every response, before the
// handler runs, so that errors, refusals and recovered panics carry them
// too.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		for _, kv := range securityHeaders {
			h.Set(kv[0], kv[1])
		}
		next.ServeHTTP(w, r)
	})
}

// Deadline gives every request's context a deadline d from now, or keeps
// an earlier one, so that nothing the request does, waiting for a database
// connection included, can wait without bound.
func Deadline(d time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), d)
			defer cancel()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// requestIDKeyName is the log attribute that carries a request's id.
const requestIDKeyName = "request_id"

// RequestIDHandler wraps h so that every record logged with a request's
// context (the *Context forms of slog, which the server's packages use)
// carries that request's id as request_id, unless the record already has
// one. A record logged without one carries none. Wrap the server's handler
// in it, so that a database error's line and the request's line share the
// id.
func RequestIDHandler(h slog.Handler) slog.Handler {
	return requestIDHandler{h}
}

type requestIDHandler struct{ slog.Handler }

func (h requestIDHandler) Handle(ctx context.Context, rec slog.Record) error {
	if id := RequestIDFrom(ctx); id != "" {
		has := false
		rec.Attrs(func(a slog.Attr) bool {
			has = a.Key == requestIDKeyName
			return !has
		})
		if !has {
			rec = rec.Clone()
			rec.AddAttrs(slog.String(requestIDKeyName, id))
		}
	}
	return h.Handler.Handle(ctx, rec)
}

func (h requestIDHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return requestIDHandler{h.Handler.WithAttrs(attrs)}
}

func (h requestIDHandler) WithGroup(name string) slog.Handler {
	return requestIDHandler{h.Handler.WithGroup(name)}
}
