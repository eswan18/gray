package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/wire"
)

func TestRetryAfter(t *testing.T) {
	rows := []struct {
		value string
		want  time.Duration
	}{
		{"1", time.Second},
		{"0", 0},
		{"10", 10 * time.Second},
		{"120", 10 * time.Second},
		{"99999999999999999999999", 10 * time.Second},
		{"-3", time.Second},
		{"abc", time.Second},
		{"1.5", time.Second},
		{"", time.Second},
		{testNow.Add(5 * time.Second).Format(http.TimeFormat), 5 * time.Second},
		{testNow.Add(time.Hour).Format(http.TimeFormat), 10 * time.Second},
		{testNow.Add(-time.Minute).Format(http.TimeFormat), 0},
		{testNow.Add(3 * time.Second).Format(time.RFC850), 3 * time.Second},
	}
	for _, r := range rows {
		assert.Equal(t, r.want, retryAfter(r.value, testNow), "%q", r.value)
	}
}

func TestBusyIsRetriedOnceForEveryRequest(t *testing.T) {
	busy := fakeapi.Err(429, "BUSY", "Too many requests at once; try again in a moment", nil)
	for _, m := range methods() {
		if m.name != "GetTask" && m.name != "UpdateTask" && m.name != "CreateTask" {
			continue
		}
		t.Run(m.name, func(t *testing.T) {
			h := newHarness(t)
			h.fake.Reply(m.verb, m.path, busy, m.ok)
			require.NoError(t, m.call(context.Background(), h.c))
			assert.Equal(t, 2, h.requests())
			assert.Equal(t, []time.Duration{time.Second}, h.sleeps.waits())

			h = newHarness(t)
			h.fake.Reply(m.verb, m.path, busy, busy)
			err := m.call(context.Background(), h.c)
			var ae *APIError
			require.ErrorAs(t, err, &ae)
			assert.Equal(t, "BUSY", ae.Code)
			assert.True(t, ae.Retried)
			assert.False(t, ae.MayHaveApplied)
			assert.Equal(t, 2, h.requests())
		})
	}
}

func TestTimeoutIsRetriedOnlyWhenRepeatable(t *testing.T) {
	timeout := fakeapi.Err(503, "TIMEOUT", "The request took too long; try again in a moment", nil)
	for _, m := range methods() {
		t.Run(m.name, func(t *testing.T) {
			h := newHarness(t)
			h.fake.Reply(m.verb, m.path, timeout, spare(timeout))
			err := m.call(context.Background(), h.c)
			var ae *APIError
			require.ErrorAs(t, err, &ae)
			assert.Equal(t, "TIMEOUT", ae.Code)
			if m.kind == once {
				assert.Equal(t, 1, h.requests(), "not repeatable: sent once")
				assert.True(t, ae.MayHaveApplied)
				assert.False(t, ae.Retried)
				assert.ErrorIs(t, err, ErrOutcomeUnknown)
				assert.Empty(t, h.sleeps.waits())
			} else {
				assert.Equal(t, 2, h.requests(), "repeatable: sent again after Retry-After")
				assert.False(t, ae.MayHaveApplied)
				assert.True(t, ae.Retried)
				assert.Equal(t, CodeTimeout, ae.RetriedAfter)
				assert.NotErrorIs(t, err, ErrOutcomeUnknown)
				assert.Equal(t, []time.Duration{time.Second}, h.sleeps.waits())
			}
		})
	}
}

// RetriedAfter says what the first answer was when a request was sent
// twice: after TIMEOUT the first may have been applied, after BUSY it was
// not (gray done's "probably completed it").
func TestRetriedAfterNamesTheFirstAnswer(t *testing.T) {
	refused := fakeapi.Err(400, "VALIDATION_ERROR", "This occurrence was already completed or the task has changed", nil)
	due, err := wire.ParseDate("2026-12-01")
	require.NoError(t, err)
	rows := []struct {
		name  string
		first fakeapi.Reply
		want  string
	}{
		{"after TIMEOUT", fakeapi.Err(503, "TIMEOUT", "The request took too long; try again in a moment", nil), CodeTimeout},
		{"after BUSY", fakeapi.Err(429, "BUSY", "Too many requests at once; try again in a moment", nil), CodeBusy},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			h := newHarness(t)
			h.fake.Reply("POST", "/api/v1/tasks/a3f9/complete", r.first, refused)
			_, err := h.c.CompleteTask(context.Background(), "a3f9", wire.CompleteRequest{OccurrenceDate: &due})
			var ae *APIError
			require.ErrorAs(t, err, &ae)
			assert.Equal(t, "VALIDATION_ERROR", ae.Code)
			assert.True(t, ae.Retried)
			assert.Equal(t, r.want, ae.RetriedAfter)
		})
	}
	t.Run("sent once", func(t *testing.T) {
		h := newHarness(t)
		h.fake.Reply("POST", "/api/v1/tasks/a3f9/complete", refused)
		_, err := h.c.CompleteTask(context.Background(), "a3f9", wire.CompleteRequest{})
		var ae *APIError
		require.ErrorAs(t, err, &ae)
		assert.False(t, ae.Retried)
		assert.Empty(t, ae.RetriedAfter)
	})
}

func TestWaitHonoursCancellation(t *testing.T) {
	t.Run("an injected Sleep", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		h := newHarness(t, func(o *Options) {
			o.Sleep = func(ctx context.Context, _ time.Duration) error {
				cancel()
				return ctx.Err()
			}
		})
		h.fake.Reply("GET", "/api/v1/tasks/a3f9", fakeapi.Err(429, "BUSY", "busy", nil), spare(fakeapi.OK(fakeapi.Task())))
		_, err := h.c.GetTask(ctx, "a3f9")
		assert.Same(t, context.Canceled, err)
		assert.Equal(t, 1, h.requests())
	})

	t.Run("the default Sleep", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var mu sync.Mutex
			sent := 0
			rt := roundTrip(func(r *http.Request) (*http.Response, error) {
				mu.Lock()
				defer mu.Unlock()
				sent++
				if sent%2 == 1 {
					return memAnswer(r, 429, busyJSON, "Retry-After", "120"), nil
				}
				return memAnswer(r, 200, taskJSON), nil
			})
			c := New(memOptions(t, newTokens(t), rt))

			// Uncancelled, the wait is Retry-After held to 10 seconds.
			start := time.Now()
			_, err := c.GetTask(context.Background(), "a3f9")
			require.NoError(t, err)
			assert.Equal(t, 10*time.Second, time.Since(start))

			// Cancelled during the wait, it ends at once with the context's error.
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			start = time.Now()
			go func() {
				_, err := c.GetTask(ctx, "a3f9")
				done <- err
			}()
			synctest.Wait()
			cancel()
			assert.Same(t, context.Canceled, <-done)
			assert.Zero(t, time.Since(start))
			mu.Lock()
			assert.Equal(t, 3, sent)
			mu.Unlock()
		})
	})
}

func TestAttemptTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		sent := 0
		stall := roundTrip(func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			sent++
			mu.Unlock()
			<-r.Context().Done()
			return nil, r.Context().Err()
		})
		count := func() int {
			mu.Lock()
			defer mu.Unlock()
			n := sent
			sent = 0
			return n
		}
		o := memOptions(t, newTokens(t), stall)
		o.AttemptTimeout = 100 * time.Millisecond
		c := New(o)

		for _, create := range []bool{true, false} {
			start := time.Now()
			var err error
			if create {
				_, err = c.CreateTask(context.Background(), wire.TaskCreate{Title: "x"})
			} else {
				_, err = c.GetTask(context.Background(), "a3f9")
			}
			var te *TransportError
			require.ErrorAs(t, err, &te)
			assert.True(t, te.Timeout)
			assert.Equal(t, create, te.MayHaveApplied)
			assert.Equal(t, create, errors.Is(err, ErrOutcomeUnknown))
			assert.ErrorIs(t, err, context.DeadlineExceeded)
			assert.Equal(t, 100*time.Millisecond, time.Since(start))
			assert.Equal(t, 1, count(), "a timed-out attempt is never repeated")
			assert.Equal(t, "https://gray.test", te.Server)
			assert.Contains(t, err.Error(), "https://gray.test")
		}

		// The default is 30 seconds.
		c = New(memOptions(t, newTokens(t), stall))
		start := time.Now()
		_, err := c.GetTask(context.Background(), "a3f9")
		var te *TransportError
		require.ErrorAs(t, err, &te)
		assert.Equal(t, 30*time.Second, time.Since(start))
		count()

		// A body that stalls after the headers is bounded too.
		trickle := roundTrip(func(r *http.Request) (*http.Response, error) {
			resp := memAnswer(r, 200, "")
			resp.ContentLength = -1
			resp.Body = io.NopCloser(stalled{r.Context()})
			return resp, nil
		})
		o = memOptions(t, newTokens(t), trickle)
		o.AttemptTimeout = time.Second
		start = time.Now()
		_, err = New(o).GetTask(context.Background(), "a3f9")
		require.ErrorAs(t, err, &te)
		assert.True(t, te.Timeout)
		assert.Equal(t, time.Second, time.Since(start))
	})
}

// stalled is a body that sends nothing until its context ends.
type stalled struct{ ctx context.Context }

func (s stalled) Read([]byte) (int, error) {
	<-s.ctx.Done()
	return 0, s.ctx.Err()
}

func TestInterruptedRequests(t *testing.T) {
	// A request the user interrupts while it is in flight: one that is not
	// repeatable may have been applied, so its outcome is unknown; any
	// other is simply cancelled.
	synctest.Test(t, func(t *testing.T) {
		stall := roundTrip(func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		})
		c := New(memOptions(t, newTokens(t), stall))
		for _, m := range methods() {
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- m.call(ctx, c) }()
			synctest.Wait()
			cancel()
			err := <-done
			assert.ErrorIs(t, err, context.Canceled, m.name)
			assert.Equal(t, m.kind == once, errors.Is(err, ErrOutcomeUnknown), m.name)
			assert.EqualError(t, err, "interrupted before https://gray.test answered", m.name)
		}

		// Cancelled before it is sent, nothing is unknown.
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := c.CreateTask(ctx, wire.TaskCreate{Title: "x"})
		assert.ErrorIs(t, err, context.Canceled)
		assert.NotErrorIs(t, err, ErrOutcomeUnknown)
	})
}

func TestUnauthorizedRenewsOnce(t *testing.T) {
	ctx := context.Background()
	unauthorized := fakeapi.Err(401, "UNAUTHORIZED", "Sign-in required", nil)

	h := newHarness(t)
	h.fake.Reply("GET", "/api/v1/tasks/a3f9", unauthorized, fakeapi.OK(fakeapi.Task()))
	_, err := h.c.GetTask(ctx, "a3f9")
	require.NoError(t, err)
	assert.Equal(t, []string{h.tokens.token}, h.tokens.rejected)
	reqs := h.fake.Requests()
	require.Len(t, reqs, 2)
	assert.Equal(t, "Bearer "+h.tokens.token, reqs[0].Header.Get("Authorization"))
	assert.Equal(t, "Bearer "+h.tokens.renewed, reqs[1].Header.Get("Authorization"))

	// A 401 after the renew sends nothing more.
	h = newHarness(t)
	h.fake.Reply("GET", "/api/v1/tasks/a3f9", unauthorized, unauthorized, spare(fakeapi.OK(fakeapi.Task())))
	_, err = h.c.GetTask(ctx, "a3f9")
	var ae *APIError
	require.ErrorAs(t, err, &ae)
	assert.True(t, ae.SignInRejected())
	assert.Equal(t, 2, h.requests())
	assert.Equal(t, 1, h.tokens.renewCalls())

	// An error from Renew is returned as it is, with no second request.
	h = newHarness(t)
	sentinel := errors.New("your sign-in has ended")
	h.tokens.renewErr = sentinel
	h.fake.Reply("GET", "/api/v1/tasks/a3f9", unauthorized, spare(fakeapi.OK(fakeapi.Task())))
	_, err = h.c.GetTask(ctx, "a3f9")
	assert.Same(t, sentinel, err)
	assert.Equal(t, 1, h.requests())

	// A 401 on a request that is not repeatable is renewed too: the server
	// refused it before doing anything.
	h = newHarness(t)
	h.fake.Reply("POST", "/api/v1/tasks", unauthorized, fakeapi.OK(fakeapi.Task()))
	_, err = h.c.CreateTask(ctx, wire.TaskCreate{Title: "x"})
	require.NoError(t, err)
	assert.Equal(t, 2, h.requests())

	// PublicConfig sends no token, so a 401 there renews nothing.
	h = newHarness(t)
	h.fake.Reply("GET", "/api/v1/config", unauthorized)
	_, err = h.c.PublicConfig(ctx)
	require.ErrorAs(t, err, &ae)
	assert.False(t, ae.SignInRejected())
	assert.Zero(t, h.tokens.renewCalls())
}

func TestAtMostFourInFlight(t *testing.T) {
	// The requests are held in an in-memory transport inside a synctest
	// bubble, so the test knows exactly when every goroutine is blocked
	// rather than waiting for a while to see.
	newGate := func() *gate { return &gate{release: make(chan struct{})} }
	// transport answers at once, but holds each answer's body until the
	// test releases it: a request is open from when it is sent until its
	// body is closed, which is how long the client must hold its slot.
	transport := func(g *gate) roundTrip {
		return func(r *http.Request) (*http.Response, error) {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.sent++
			if g.busy > 0 {
				g.busy--
				return memAnswer(r, 429, busyJSON, "Retry-After", "1"), nil
			}
			g.open++
			g.maxOpen = max(g.maxOpen, g.open)
			resp := memAnswer(r, 200, "")
			resp.ContentLength = -1
			resp.Body = &gatedBody{g: g, ctx: r.Context()}
			return resp, nil
		}
	}
	state := func(g *gate) (open, sent int) {
		g.mu.Lock()
		defer g.mu.Unlock()
		return g.open, g.sent
	}
	call := func(ctx context.Context, c *Client, done chan<- error) {
		_, err := c.GetTask(ctx, "a3f9")
		done <- err
	}

	t.Run("ten at once", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			g := newGate()
			c := New(memOptions(t, newTokens(t), transport(g)))
			done := make(chan error, 10)
			for range 10 {
				go call(context.Background(), c, done)
			}
			for left := 10; left > 0; left-- {
				synctest.Wait()
				open, _ := state(g)
				require.Equal(t, min(left, MaxInFlight), open)
				g.release <- struct{}{}
			}
			for range 10 {
				require.NoError(t, <-done)
			}
			_, sent := state(g)
			assert.Equal(t, 10, sent)
			assert.Equal(t, MaxInFlight, g.maxOpen)
		})
	})

	t.Run("a request waiting for a slot gives it up when cancelled", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			g := newGate()
			c := New(memOptions(t, newTokens(t), transport(g)))
			done := make(chan error, 5)
			for range MaxInFlight {
				go call(context.Background(), c, done)
			}
			synctest.Wait() // every slot is taken
			ctx, cancel := context.WithCancel(context.Background())
			waiting := make(chan error, 1)
			go call(ctx, c, waiting)
			synctest.Wait()
			_, sent := state(g)
			require.Equal(t, MaxInFlight, sent)
			cancel()
			assert.ErrorIs(t, <-waiting, context.Canceled)
			close(g.release)
			for range MaxInFlight {
				require.NoError(t, <-done)
			}
			_, sent = state(g)
			assert.Equal(t, MaxInFlight, sent, "the cancelled request was never sent")
		})
	})

	t.Run("a retry waits for a slot like any request", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			g := newGate()
			g.busy = 1
			wake := make(chan struct{})
			o := memOptions(t, newTokens(t), transport(g))
			o.Sleep = func(ctx context.Context, _ time.Duration) error {
				select {
				case <-wake:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			c := New(o)
			first := make(chan error, 1)
			go call(context.Background(), c, first) // answered BUSY; now waiting to retry
			synctest.Wait()
			done := make(chan error, MaxInFlight)
			for range MaxInFlight {
				go call(context.Background(), c, done)
			}
			synctest.Wait()
			open, sent := state(g)
			require.Equal(t, MaxInFlight, open)
			require.Equal(t, 1+MaxInFlight, sent)

			close(wake) // the retry is due, but every slot is taken
			synctest.Wait()
			open, sent = state(g)
			assert.Equal(t, MaxInFlight, open)
			assert.Equal(t, 1+MaxInFlight, sent, "the retry waits for a slot")

			g.release <- struct{}{}
			synctest.Wait()
			open, sent = state(g)
			assert.Equal(t, MaxInFlight, open)
			assert.Equal(t, 2+MaxInFlight, sent, "the retry took the freed slot")
			close(g.release)
			require.NoError(t, <-first)
			for range MaxInFlight {
				require.NoError(t, <-done)
			}
			assert.Equal(t, MaxInFlight, g.maxOpen)
		})
	})
}

// gate holds TestAtMostFourInFlight's requests open.
type gate struct {
	mu      sync.Mutex
	open    int
	maxOpen int
	sent    int
	release chan struct{}
	busy    int // answer this many first requests BUSY at once
}

// gatedBody is a body that sends nothing until its gate releases it, and
// closes its request when it is closed.
type gatedBody struct {
	g      *gate
	ctx    context.Context
	rest   io.Reader
	closed bool
}

func (b *gatedBody) Read(p []byte) (int, error) {
	if b.rest == nil {
		select {
		case <-b.g.release:
			b.rest = strings.NewReader(taskJSON)
		case <-b.ctx.Done():
			return 0, b.ctx.Err()
		}
	}
	return b.rest.Read(p)
}

func (b *gatedBody) Close() error {
	b.g.mu.Lock()
	defer b.g.mu.Unlock()
	if !b.closed {
		b.closed = true
		b.g.open--
	}
	return nil
}

func TestBusyFromAnyRouteIsRetried(t *testing.T) {
	busy := fakeapi.Err(429, "BUSY", "Too many request bodies at once; try again in a moment", nil)
	for _, m := range methods() {
		switch m.name {
		case "CreateTask", "UpdateTask", "DeleteTask", "Me":
		default:
			continue
		}
		t.Run(m.name, func(t *testing.T) {
			h := newHarness(t)
			h.fake.Reply(m.verb, m.path, busy, m.ok)
			require.NoError(t, m.call(context.Background(), h.c))
			assert.Equal(t, 2, h.requests(), "BUSY is retried even for a request that is not repeatable")
		})
	}
}

func TestAtMostThreeSends(t *testing.T) {
	ctx := context.Background()
	unauthorized := fakeapi.Err(401, "UNAUTHORIZED", "Sign-in required", nil)
	timeout := fakeapi.Err(503, "TIMEOUT", "The request took too long; try again in a moment", nil)

	h := newHarness(t)
	h.fake.Reply("GET", "/api/v1/tasks/a3f9", unauthorized, timeout, fakeapi.OK(fakeapi.Task()))
	_, err := h.c.GetTask(ctx, "a3f9")
	require.NoError(t, err)
	assert.Equal(t, 3, h.requests())

	h = newHarness(t)
	h.fake.Reply("GET", "/api/v1/tasks/a3f9", unauthorized, timeout, timeout)
	_, err = h.c.GetTask(ctx, "a3f9")
	var ae *APIError
	require.ErrorAs(t, err, &ae)
	assert.Equal(t, "TIMEOUT", ae.Code)
	assert.True(t, ae.Retried)
	assert.Equal(t, 3, h.requests())

	// The other order: TIMEOUT, then 401, then 401 stops at three as well.
	h = newHarness(t)
	h.fake.Reply("GET", "/api/v1/tasks/a3f9", timeout, unauthorized, unauthorized, spare(fakeapi.OK(fakeapi.Task())))
	_, err = h.c.GetTask(ctx, "a3f9")
	require.ErrorAs(t, err, &ae)
	assert.True(t, ae.SignInRejected())
	assert.Equal(t, 3, h.requests())
}
