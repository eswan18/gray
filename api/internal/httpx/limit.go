package httpx

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"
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
// the server sets below the pool's size so that the probes and sign-in
// always find a connection. That holds only because the slot is taken
// before the handler runs, so before it acquires any connection, and given
// back when the handler returns, however it returns.
type RequestLimiter struct {
	wait    time.Duration
	perUser int
	total   chan struct{}

	mu    sync.Mutex
	users map[string]*userSlots
}

// userSlots are one key's slots. They exist only while a request holds or
// waits for one, so the map does not grow with every user the process has
// seen.
type userSlots struct {
	slots chan struct{}
	refs  int // holders and waiters
}

// NewRequestLimiter makes a limiter of perUser slots per key and total in
// all, each waiting at most wait. A size under one counts as one.
func NewRequestLimiter(perUser, total int, wait time.Duration) *RequestLimiter {
	return &RequestLimiter{
		wait:    wait,
		perUser: max(perUser, 1),
		total:   make(chan struct{}, max(total, 1)),
		users:   map[string]*userSlots{},
	}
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

// errNoSlot is acquire's answer when the wait runs out.
var errNoSlot = errors.New("httpx: no free request slot")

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
	release, err = l.acquire(ctx, key)
	if errors.Is(err, errNoSlot) {
		return nil, Busy(busyMessage)
	}
	return release, err
}

// acquire waits for one of key's slots and then one of the total, at most
// l.wait for both, and returns the function that gives them back. It fails
// with errNoSlot when the wait runs out and with ctx's error when ctx ends
// first. The user's own slot is taken first, so that one user's waiting
// requests hold none of the total while they wait.
func (l *RequestLimiter) acquire(ctx context.Context, key string) (release func(), err error) {
	timer := time.NewTimer(l.wait)
	defer timer.Stop()

	l.mu.Lock()
	u := l.users[key]
	if u == nil {
		u = &userSlots{slots: make(chan struct{}, l.perUser)}
		l.users[key] = u
	}
	u.refs++
	l.mu.Unlock()
	leave := func() {
		l.mu.Lock()
		u.refs--
		if u.refs == 0 {
			delete(l.users, key)
		}
		l.mu.Unlock()
	}

	// A free slot is taken at once, before the wait is looked at: when a
	// slot and the timer are both ready, select picks either, so a request
	// delayed past its wait before it got here, as on a starved CPU, would
	// otherwise be refused a slot nobody holds.
	if err := ctx.Err(); err != nil {
		leave()
		return nil, err
	}
	select {
	case u.slots <- struct{}{}:
	default:
		select {
		case u.slots <- struct{}{}:
		case <-timer.C:
			leave()
			return nil, errNoSlot
		case <-ctx.Done():
			leave()
			return nil, ctx.Err()
		}
	}
	select {
	case l.total <- struct{}{}:
	default:
		select {
		case l.total <- struct{}{}:
		case <-timer.C:
			<-u.slots
			leave()
			return nil, errNoSlot
		case <-ctx.Done():
			<-u.slots
			leave()
			return nil, ctx.Err()
		}
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			<-l.total
			<-u.slots
			leave()
		})
	}, nil
}

// InUse is how many slots of the total are held now.
func (l *RequestLimiter) InUse() int { return len(l.total) }

// Users is how many keys hold or wait for a slot now.
func (l *RequestLimiter) Users() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.users)
}
