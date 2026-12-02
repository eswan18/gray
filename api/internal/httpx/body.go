package httpx

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"
)

// BodyBuffer reads each request's whole body into memory before the
// request goes further, under a read deadline, and only a few at a time
// per key (a signed-in user). Put it in front of a RequestLimiter: a
// request then takes its slot with its body already read, so a client that
// sends its body slowly, or never, holds no slot, and no slot of anyone
// else's waits on it. What it holds instead is one of its own user's few
// reading places, for at most the deadline, and at most MaxBodyBytes of
// memory for each.
//
// A request with no body (ContentLength 0) passes straight through. Make
// one with NewBodyBuffer and share it among every route it guards.
type BodyBuffer struct {
	perUser int
	timeout time.Duration

	mu      sync.Mutex
	reading map[string]int
}

// NewBodyBuffer reads at most perUser bodies at once per key, each within
// timeout. A perUser under one counts as one.
func NewBodyBuffer(perUser int, timeout time.Duration) *BodyBuffer {
	return &BodyBuffer{perUser: max(perUser, 1), timeout: timeout, reading: map[string]int{}}
}

// The answers of a body that cannot be read.
const (
	msgBodyBusy = "Too many request bodies at once; try again in a moment"
	msgBodySlow = "The request body arrived too slowly"
	msgBodyBad  = "Invalid request body"
)

// Buffer is the middleware. key names the request's user, as for
// RequestLimiter.Limit; a request it finds none for is refused with 500,
// logged. A user already reading perUser bodies is answered BUSY at once,
// with Retry-After. A body that has not arrived within the timeout is 400
// VALIDATION_ERROR; so is one the client broke off. Either refusal closes
// the connection after it. A body over
// MaxBodyBytes is passed on with the error the cap gave it, so that the
// handler refuses it as it would have.
//
// The deadline is set on the connection through http.ResponseController,
// which reaches it through every middleware that implements Unwrap. Where
// the writer cannot set one, as with an httptest.ResponseRecorder, the
// body is read without it.
func (b *BodyBuffer) Buffer(key func(*http.Request) (string, bool)) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.ContentLength == 0 || r.Body == nil || r.Body == http.NoBody {
				next.ServeHTTP(w, r)
				return
			}
			k, ok := key(r)
			if !ok {
				slog.ErrorContext(r.Context(), "httpx: a buffered route has no user to count the body against",
					"method", r.Method, "path", PathForLog(r), "request_id", requestIDOf(w, r))
				WriteError(w, r, Unknown())
				return
			}
			if !b.enter(k) {
				// The body is left unread, and net/http would read the rest
				// of it before answering, so as to keep the connection: for
				// a client that never sends it, never. Closing the
				// connection after the answer skips that.
				w.Header().Set("Connection", "close")
				w.Header().Set("Retry-After", retryAfterBusy)
				WriteError(w, r, Busy(msgBodyBusy))
				return
			}
			body, err := b.read(w, r)
			b.leave(k)
			var tooBig *http.MaxBytesError
			switch {
			case err == nil:
				r.Body = io.NopCloser(bytes.NewReader(body))
			case errors.As(err, &tooBig):
				r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), failingReader{err}))
			case errors.Is(err, os.ErrDeadlineExceeded):
				slog.DebugContext(r.Context(), "httpx: a request body arrived too slowly",
					"method", r.Method, "path", PathForLog(r), "request_id", requestIDOf(w, r))
				// The failed read has ended the request's context, so
				// WriteError would take the client for gone and send
				// nothing; the client is only slow, and is told so. The
				// connection cannot be read any more, so it closes.
				w.Header().Set("Connection", "close")
				writeEnvelope(w, Validation(msgBodySlow, nil))
				return
			default:
				slog.DebugContext(r.Context(), "httpx: a request body could not be read", "error", err,
					"method", r.Method, "path", PathForLog(r), "request_id", requestIDOf(w, r))
				w.Header().Set("Connection", "close")
				WriteError(w, r, Validation(msgBodyBad, nil))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// read reads r's body, at most MaxBodyBytes of it, within b.timeout.
func (b *BodyBuffer) read(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	rc := http.NewResponseController(w)
	deadline := rc.SetReadDeadline(time.Now().Add(b.timeout)) == nil
	if deadline {
		// The body is read, or given up on, by the time this runs; the
		// server's own deadlines apply again after it.
		defer func() { _ = rc.SetReadDeadline(time.Time{}) }()
	}
	// LimitBody has capped the body already; the cap here holds without it.
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxBodyBytes+1))
	if err == nil && len(body) > MaxBodyBytes {
		return body[:MaxBodyBytes], &http.MaxBytesError{Limit: MaxBodyBytes}
	}
	return body, err
}

// enter takes one of key's reading places, and reports false when it has
// none free.
func (b *BodyBuffer) enter(key string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.reading[key] >= b.perUser {
		return false
	}
	b.reading[key]++
	return true
}

// leave gives one back. A key with none taken is forgotten, so the map does
// not grow with every user the process has seen.
func (b *BodyBuffer) leave(key string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reading[key]--
	if b.reading[key] <= 0 {
		delete(b.reading, key)
	}
}

// Reading is how many bodies are being read now.
func (b *BodyBuffer) Reading() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, v := range b.reading {
		n += v
	}
	return n
}

// failingReader returns err, after the bytes before it.
type failingReader struct{ err error }

func (f failingReader) Read([]byte) (int, error) { return 0, f.err }
