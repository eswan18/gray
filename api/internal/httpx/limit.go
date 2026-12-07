package httpx

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/eswan18/gray/api/internal/slots"
)

// RequestLimiter bounds the requests in flight behind it: at most perUser
// at once for one key (a signed-in user) and total at once for all keys
// together. A request that finds no free slot waits for one, at most wait,
// and is then refused with BUSY: 429 with Retry-After. Its zero value is
// not usable; make one with NewRequestLimiter and share it among every
// route it guards.
//
// It is what keeps one user, or a few, from taking the database pool from
// everyone: a request holds at most one pooled connection at a time, so a
// user holds at most perUser, and all users together at most total, which
// the server sets below the pool's size so that sign-in always finds a
// connection. That holds only because the slot is taken
// before the handler runs, so before it acquires any connection, and given
// back when the handler returns, however it returns. The slots are
// internal/slots'.
type RequestLimiter struct {
	limiter *slots.Limiter[string]
}

// NewRequestLimiter makes a limiter of perUser slots per key and total in
// all, each waiting at most wait. A size under one counts as one.
func NewRequestLimiter(perUser, total int, wait time.Duration) *RequestLimiter {
	return &RequestLimiter{limiter: slots.New[string](perUser, total, wait)}
}

// busyMessage is the message of the BUSY a request gets when it finds no
// slot in time.
const busyMessage = "Too many requests at once; try again in a moment"

// Limit is the middleware that takes a slot for each request before it
// calls next, and gives it back, deferred, when next returns, including by
// a panic or after the client went away. key names the request's user; a
// request it finds none for is refused with 500 UNKNOWN_ERROR, logged, and
// next never runs, since Limit belongs behind sign-in. A request whose
// context ends while it waits is answered as WriteError answers one: nothing
// for a client that went away, 503 TIMEOUT for one out of time.
func (l *RequestLimiter) Limit(key func(*http.Request) (string, bool)) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			k, ok := key(r)
			if !ok {
				slog.ErrorContext(r.Context(), "httpx: a limited route has no user to count the request against",
					"method", r.Method, "path", PathForLog(r), "request_id", requestIDOf(w, r))
				WriteError(w, r, Unknown())
				return
			}
			release, err := l.Acquire(r.Context(), k)
			var busy *Error
			if errors.As(err, &busy) {
				w.Header().Set("Retry-After", retryAfterBusy)
				WriteError(w, r, busy)
				return
			}
			if err != nil {
				// The request's context ended while it waited; WriteError
				// decides from the context what, if anything, to send.
				WriteError(w, r, Unknown())
				return
			}
			defer release()
			next.ServeHTTP(w, r)
		})
	}
}

// Acquire takes one of key's slots, and one of the total, for work that is
// one request's but not one route's: an MCP tool call, which takes its
// slot when it runs rather than when its HTTP request arrives, so that
// listing the tools takes none (internal/mcp). It is the slot Limit takes,
// from the same slots, waiting at most the limiter's wait. It returns the
// function that gives the slots back, which may be called more than once,
// or BUSY, an *Error, when the wait ran out, or ctx's error when ctx ended
// first. Take it before any database work and give it back when the work
// is done, as Limit does.
func (l *RequestLimiter) Acquire(ctx context.Context, key string) (release func(), err error) {
	release, err = l.limiter.Acquire(ctx, key)
	if errors.Is(err, slots.ErrNoSlot) {
		return nil, Busy(busyMessage)
	}
	return release, err
}

// InUse is how many slots of the total are held now.
func (l *RequestLimiter) InUse() int { return l.limiter.InUse() }

// Users is how many keys hold or wait for a slot now.
func (l *RequestLimiter) Users() int { return l.limiter.Keys() }
