// Package httpx is the HTTP plumbing every handler shares: JSON in and out,
// the error envelope, the cross-site check, and the request id, logging,
// panic recovery and no-store middleware. It knows nothing about any route.
//
// Every error response is the envelope {"error":{"code","message","fields"?}}
// (design section 7.1), with one of these codes: VALIDATION_ERROR (400),
// UNAUTHORIZED (401 with no caller, 403 with one), NOT_FOUND (404),
// CONFLICT (409: the request cannot be done in the resource's present
// state, and sending it again will not help), BUSY (429, with Retry-After:
// try again in a moment), TIMEOUT (503, with Retry-After: the request ran
// out of time), DATABASE_ERROR (500) and UNKNOWN_ERROR (500). Sign-in's
// 503s use UNKNOWN_ERROR.
package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

// The error codes.
const (
	CodeValidation   = "VALIDATION_ERROR"
	CodeUnauthorized = "UNAUTHORIZED"
	CodeNotFound     = "NOT_FOUND"
	CodeDatabase     = "DATABASE_ERROR"
	CodeUnknown      = "UNKNOWN_ERROR"
	// CodeBusy is a request the server had no room for just now, through
	// no fault of the request; it is answered 429 with Retry-After.
	CodeBusy = "BUSY"
	// CodeConflict is a request the resource's present state forbids; it
	// is answered 409.
	CodeConflict = "CONFLICT"
	// CodeTimeout is a request that ran out of time before the server
	// could answer it; it is answered 503 with Retry-After.
	CodeTimeout = "TIMEOUT"
)

// retryAfterTimeout and retryAfterBusy are the Retry-After, in seconds, of
// a TIMEOUT and of a BUSY.
const (
	retryAfterTimeout = "1"
	retryAfterBusy    = "1"
)

// contentTypeJSON is the Content-Type of every JSON response.
const contentTypeJSON = "application/json; charset=utf-8"

// Error is an error the client may see: its status, code and message are
// sent as they are, so nothing internal may go in them. Fields maps a
// request member's name to what is wrong with it.
type Error struct {
	Status  int
	Code    string
	Message string
	Fields  map[string][]string
}

func (e *Error) Error() string {
	return fmt.Sprintf("%d %s: %s", e.Status, e.Code, e.Message)
}

// Validation is a 400 VALIDATION_ERROR. fields may be nil.
func Validation(message string, fields map[string][]string) *Error {
	return &Error{Status: http.StatusBadRequest, Code: CodeValidation, Message: message, Fields: fields}
}

// NotFound is a 404 NOT_FOUND. It is also the answer for a row the caller
// may not see, so that the API does not reveal that it exists.
func NotFound() *Error {
	return &Error{Status: http.StatusNotFound, Code: CodeNotFound, Message: "Not found"}
}

// Unauthorized is UNAUTHORIZED: 401 when there is no caller, so the client
// signs in, and 403 when there is one, because signing in again would not
// help.
func Unauthorized(hasCaller bool) *Error {
	if hasCaller {
		return &Error{Status: http.StatusForbidden, Code: CodeUnauthorized, Message: "Not allowed"}
	}
	return &Error{Status: http.StatusUnauthorized, Code: CodeUnauthorized, Message: "Sign-in required"}
}

// Database is a 500 DATABASE_ERROR. Whoever returns it logs the cause.
func Database() *Error {
	return &Error{Status: http.StatusInternalServerError, Code: CodeDatabase, Message: "Database error"}
}

// Unknown is a 500 UNKNOWN_ERROR, what any error that is not an *Error
// becomes.
func Unknown() *Error {
	return &Error{Status: http.StatusInternalServerError, Code: CodeUnknown, Message: "Something went wrong"}
}

// Timeout is a 503 TIMEOUT: the request ran out of time. WriteError sends
// it, with Retry-After, in place of a server error for a request whose
// deadline has passed.
func Timeout() *Error {
	return &Error{Status: http.StatusServiceUnavailable, Code: CodeTimeout,
		Message: "The request took too long; try again in a moment"}
}

// Busy is a 429 BUSY: the server had no room for the request just now. Its
// writer sets Retry-After.
func Busy(message string) *Error {
	return &Error{Status: http.StatusTooManyRequests, Code: CodeBusy, Message: message}
}

// WriteError writes err as the envelope. An *Error, found with errors.As,
// is written as it is. Any other error becomes 500 UNKNOWN_ERROR with a
// fixed message: the error itself is logged, with the request id, and never
// sent to the client.
//
// The request's context decides two cases first:
//
//   - The client went away (context.Canceled): nothing is written, since
//     nobody would read it, and the reason is logged at debug level. The
//     request line then says 499.
//   - The request's deadline passed (context.DeadlineExceeded) and err is
//     a server error, which is how running out of time reaches here: the
//     answer is 503 TIMEOUT with Retry-After instead, and a warning is
//     logged at most once a second (timeoutLog). A 4xx answer found in
//     time is kept.
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	ctxErr := r.Context().Err()
	if errors.Is(ctxErr, context.Canceled) {
		slog.DebugContext(r.Context(), "httpx: the client went away; nothing written",
			"method", r.Method, "path", PathForLog(r), "request_id", requestIDOf(w, r))
		return
	}
	var e *Error
	switch {
	case !errors.As(err, &e):
		if !errors.Is(ctxErr, context.DeadlineExceeded) {
			slog.ErrorContext(r.Context(), "httpx: request failed", "error", err,
				"method", r.Method, "path", PathForLog(r), "request_id", requestIDOf(w, r))
		}
		e = Unknown()
	case e.Status < 400 || e.Status > 599:
		// Not an error status; writing it would send success, or panic.
		slog.ErrorContext(r.Context(), "httpx: error has a status that is not an error status",
			"status", e.Status, "code", e.Code, "method", r.Method, "path", PathForLog(r),
			"request_id", requestIDOf(w, r))
		e = Unknown()
	}
	if e.Status >= 500 && errors.Is(ctxErr, context.DeadlineExceeded) {
		if held, ok := timeoutLog.allow(); ok {
			slog.WarnContext(r.Context(), "httpx: a request ran out of time",
				"method", r.Method, "path", PathForLog(r), "request_id", requestIDOf(w, r),
				"held_back", held)
		}
		w.Header().Set("Retry-After", retryAfterTimeout)
		e = Timeout()
	}
	writeEnvelope(w, e)
}

// timeoutLog holds back the warnings of requests that ran out of time to
// one a second: a slow database makes every request do so at once.
var timeoutLog = &logGate{now: time.Now}

// logGate lets a log line through at most once a second, and counts the
// lines it held back since the last one it let through.
type logGate struct {
	now  func() time.Time
	mu   sync.Mutex
	last time.Time
	held int
}

// allow reports whether a line may be logged now, and how many were held
// back before it.
func (g *logGate) allow() (held int, ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	if !g.last.IsZero() && now.Sub(g.last) < time.Second {
		g.held++
		return 0, false
	}
	held, g.held, g.last = g.held, 0, now
	return held, true
}

// MethodNotAllowed answers a known path called with the wrong method: 405
// with an Allow header listing allowed, and code VALIDATION_ERROR.
func MethodNotAllowed(w http.ResponseWriter, r *http.Request, allowed ...string) {
	w.Header().Set("Allow", strings.Join(allowed, ", "))
	writeEnvelope(w, &Error{Status: http.StatusMethodNotAllowed, Code: CodeValidation, Message: "Method not allowed"})
}

type envelope struct {
	Error envelopeError `json:"error"`
}

type envelopeError struct {
	Code    string              `json:"code"`
	Message string              `json:"message"`
	Fields  map[string][]string `json:"fields,omitempty"`
}

// writeEnvelope writes e. No error response may be cached, so it says
// no-store itself, for the refusals written before any NoStore runs.
func writeEnvelope(w http.ResponseWriter, e *Error) {
	// Strings and string slices always encode.
	body, _ := json.Marshal(envelope{Error: envelopeError{Code: e.Code, Message: e.Message, Fields: e.Fields}})
	h := w.Header()
	h.Del("Content-Length")
	h.Set("Content-Type", contentTypeJSON)
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(e.Status)
	_, _ = w.Write(append(body, '\n'))
}

// WriteJSON writes v as the whole response body with status. A value that
// cannot be encoded is logged and answered 500 UNKNOWN_ERROR, rather than a
// success with half a body. Handlers should prefer WriteJSONFor, whose log
// line names the request.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	writeJSON(w, nil, status, v)
}

// WriteJSONFor is WriteJSON for a request: if v cannot be encoded, the log
// line carries the request's method, path and id.
func WriteJSONFor(w http.ResponseWriter, r *http.Request, status int, v any) {
	writeJSON(w, r, status, v)
}

func writeJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		if r == nil {
			slog.Error("httpx: encode response", "error", err)
		} else {
			slog.ErrorContext(r.Context(), "httpx: encode response", "error", err,
				"method", r.Method, "path", PathForLog(r), "request_id", requestIDOf(w, r))
		}
		writeEnvelope(w, Unknown())
		return
	}
	w.Header().Set("Content-Type", contentTypeJSON)
	w.WriteHeader(status)
	_, _ = w.Write(append(body, '\n'))
}

// NoContent answers 204 with no body.
func NoContent(w http.ResponseWriter) {
	w.WriteHeader(http.StatusNoContent)
}
