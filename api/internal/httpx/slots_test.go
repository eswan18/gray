package httpx_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/httpx"
)

// waitClosed waits for done at most d, failing the test with msg.
func waitClosed(t *testing.T, done <-chan struct{}, d time.Duration, msg string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s after %v", msg, d)
	}
}

// fullTotal fills a limiter of 2 slots a user and 3 in all: alice holds two
// requests, released when aliceGo is called, and bob one, released when g
// opens. bob has one of his own slots free and the total none.
func fullTotal(t *testing.T, l *httpx.RequestLimiter, h http.Handler, g *gate, s *served) (aliceGo func()) {
	t.Helper()
	aliceCtx, aliceGo := context.WithCancel(context.Background())
	for range 2 {
		s.run(h, requestFor(aliceCtx, "alice"))
	}
	g.waitIn(t, 2)
	s.run(h, requestFor(context.Background(), "bob"))
	g.waitIn(t, 1)
	require.Equal(t, 3, l.InUse())
	require.Equal(t, 1, l.HeldBy("bob"))
	return aliceGo
}

// bobGetsBothSlots checks that once alice's requests end, bob, still
// holding one request, can again have two in flight: his second slot was
// given back.
func bobGetsBothSlots(t *testing.T, l *httpx.RequestLimiter, h http.Handler, g *gate, s *served, aliceGo func()) {
	t.Helper()
	aliceGo()
	require.Eventually(t, func() bool { return l.InUse() == 1 }, 5*time.Second, time.Millisecond,
		"alice's requests never gave their slots back")
	s.run(h, requestFor(context.Background(), "bob"))
	g.waitIn(t, 1) // fails, after 5 s, when bob's request finds no slot of his own
	assert.Equal(t, 2, l.HeldBy("bob"))
	close(g.open)
}

// A request takes its user's own slot first and then waits for one of the
// total. Refused when the wait runs out, it gives back its user's slot: a
// slot kept would leave that user short of one, and answered BUSY, until
// every request of theirs had ended.
func TestARequestRefusedForWantOfTheTotalGivesBackItsOwnSlot(t *testing.T) {
	l := httpx.NewRequestLimiter(2, 3, 200*time.Millisecond)
	g := newGate()
	h := l.Limit(keyOf)(g)
	var s served
	aliceGo := fullTotal(t, l, h, g, &s)

	s.run(h, requestFor(context.Background(), "bob"))
	s.waitFinished(t, 1)
	assert.Equal(t, 1, l.HeldBy("bob"), "bob's refused request kept the slot it took")

	bobGetsBothSlots(t, l, h, g, &s, aliceGo)
	assert.Equal(t, map[int]int{http.StatusNoContent: 4, http.StatusTooManyRequests: 1}, s.statuses())
	assert.Zero(t, l.InUse())
	assert.Zero(t, l.Users())
}

// Likewise for a request whose client goes away while it waits for one of
// the total: it is answered nothing and gives back its user's slot.
func TestARequestThatGoesAwayWaitingForTheTotalGivesBackItsOwnSlot(t *testing.T) {
	l := httpx.NewRequestLimiter(2, 3, time.Minute)
	g := newGate()
	h := l.Limit(keyOf)(g)
	var s served
	aliceGo := fullTotal(t, l, h, g, &s)

	gone, leave := context.WithCancel(context.Background())
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		h.ServeHTTP(rec, requestFor(gone, "bob"))
		close(done)
	}()
	// It has taken bob's second slot, and the total has none: it waits.
	require.Eventually(t, func() bool { return l.HeldBy("bob") == 2 }, 5*time.Second, time.Millisecond,
		"bob's second request never took his second slot")
	leave()
	waitClosed(t, done, 5*time.Second, "the request that went away was still waiting")
	assert.Empty(t, rec.Body.String(), "nothing is written for a client that went away")
	assert.Equal(t, 1, l.HeldBy("bob"), "bob's request that went away kept the slot it took")

	bobGetsBothSlots(t, l, h, g, &s, aliceGo)
	assert.Equal(t, map[int]int{http.StatusNoContent: 4}, s.statuses())
	assert.Zero(t, l.InUse())
	assert.Zero(t, l.Users())
}

// A chunked body, with no Content-Length (ContentLength -1), is read before
// the handler runs, under the buffer's bounds, like any other: a client
// sending one slowly holds a reading place, not the handler, and so not a
// request slot behind it.
func TestBodyBufferReadsChunkedBodies(t *testing.T) {
	b := httpx.NewBodyBuffer(1, time.Minute)
	ran := make(chan struct{}, 2)
	h := b.Buffer(keyOf)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Zero(t, b.Reading(), "the body was read before the handler ran")
		ran <- struct{}{}
		httpx.NoContent(w)
	}))
	held := heldBody{release: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		h.ServeHTTP(httptest.NewRecorder(), bodyRequest("alice", held, -1))
		close(done)
	}()
	require.Eventually(t, func() bool { return b.Reading() == 1 }, 5*time.Second, time.Millisecond,
		"a chunked body was not read before the handler")
	select {
	case <-ran:
		t.Fatal("the handler ran before the chunked body arrived")
	default:
	}
	// The user's one reading place is taken: a second chunked body is BUSY.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, bodyRequest("alice", heldBody{release: make(chan struct{})}, -1))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	close(held.release)
	waitClosed(t, done, 5*time.Second, "the chunked request never finished")
	assert.Len(t, ran, 1)
}

// brokenBody sends part of a body and then fails, as a client that broke
// the connection off mid-body does.
type brokenBody struct{ sent bool }

func (b *brokenBody) Read(p []byte) (int, error) {
	if b.sent {
		return 0, io.ErrUnexpectedEOF
	}
	b.sent = true
	return copy(p, `{"ti`), nil
}

// A body the client broke off is refused, 400, and never reaches the
// handler, which would hold a request slot for it; the connection closes,
// since what is left of it cannot be read.
func TestBodyBufferRefusesABodyBrokenOff(t *testing.T) {
	b := httpx.NewBodyBuffer(4, time.Minute)
	ran := false
	h := b.Buffer(keyOf)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { ran = true }))
	for _, length := range []int64{10, -1} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, bodyRequest("alice", &brokenBody{}, length))
		assert.False(t, ran, "the handler ran with a broken body")
		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Equal(t, "close", rec.Header().Get("Connection"))
		assert.Contains(t, rec.Body.String(), `"code":"VALIDATION_ERROR"`)
		assert.Contains(t, rec.Body.String(), "Invalid request body")
		assert.Zero(t, b.Reading())
	}
}

// Acquire takes the very slots Limit takes: a slot held by Acquire is one a
// request through Limit cannot have, and the other way round; it waits at
// most the limiter's wait and is then BUSY, an *httpx.Error, which nothing
// else returns; a context that ends while it waits is that context's
// error; and its release, given back more than once, gives back once.
func TestAcquireSharesLimitsSlots(t *testing.T) {
	l := httpx.NewRequestLimiter(2, 3, 50*time.Millisecond)
	g := newGate()
	h := l.Limit(keyOf)(g)
	s := &served{}

	release, err := l.Acquire(context.Background(), "alice")
	require.NoError(t, err)
	assert.Equal(t, 1, l.InUse())
	s.run(h, requestFor(context.Background(), "alice"))
	g.waitIn(t, 1)
	assert.Equal(t, 2, l.HeldBy("alice"))

	// alice has no slot left: Acquire waits its 50 ms and is BUSY, and so is
	// a third request through Limit.
	start := time.Now()
	_, err = l.Acquire(context.Background(), "alice")
	var busy *httpx.Error
	require.ErrorAs(t, err, &busy)
	assert.Equal(t, httpx.CodeBusy, busy.Code)
	assert.Equal(t, http.StatusTooManyRequests, busy.Status)
	assert.GreaterOrEqual(t, time.Since(start), 50*time.Millisecond)
	s.run(h, requestFor(context.Background(), "alice"))
	s.waitFinished(t, 1)
	s.mu.Lock()
	assert.Equal(t, http.StatusTooManyRequests, s.recs[0].Code)
	s.mu.Unlock()

	// Given back, twice, it is one slot back.
	release()
	release()
	assert.Equal(t, 1, l.HeldBy("alice"))
	again, err := l.Acquire(context.Background(), "alice")
	require.NoError(t, err)
	assert.Equal(t, 2, l.HeldBy("alice"))

	// A context that ends while Acquire waits is its error, not BUSY.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = l.Acquire(ctx, "alice")
	assert.ErrorIs(t, err, context.Canceled)
	assert.False(t, errors.As(err, &busy))

	again()
	close(g.open)
	assert.Equal(t, map[int]int{http.StatusTooManyRequests: 1, http.StatusNoContent: 1}, s.statuses())
	require.Eventually(t, func() bool { return l.InUse() == 0 }, 5*time.Second, time.Millisecond)
	assert.Equal(t, 0, l.Users())
}

// JSONOnly refuses what CrossSite refuses for its content type, and lets
// through what CrossSite would refuse only for having no Origin.
func TestJSONOnly(t *testing.T) {
	h := httpx.JSONOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, c := range []struct {
		method string
		types  []string
		want   int
	}{
		{http.MethodPost, []string{"application/json"}, http.StatusNoContent},
		{http.MethodPost, []string{"Application/JSON; charset=utf-8"}, http.StatusNoContent},
		{http.MethodGet, nil, http.StatusNoContent},
		{http.MethodHead, nil, http.StatusNoContent},
		{http.MethodPost, nil, http.StatusForbidden},
		{http.MethodPost, []string{"text/plain"}, http.StatusForbidden},
		{http.MethodPost, []string{"application/x-www-form-urlencoded"}, http.StatusForbidden},
		{http.MethodPost, []string{"multipart/form-data; boundary=x"}, http.StatusForbidden},
		{http.MethodPost, []string{"application/json", "application/json"}, http.StatusForbidden},
		{http.MethodPost, []string{"application/jsonx"}, http.StatusForbidden},
		{http.MethodDelete, []string{"text/plain"}, http.StatusForbidden},
		{http.MethodOptions, nil, http.StatusForbidden},
	} {
		req := httptest.NewRequest(c.method, "/mcp", nil)
		for _, v := range c.types {
			req.Header.Add("Content-Type", v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		assert.Equal(t, c.want, rec.Code, "%s %v", c.method, c.types)
		if rec.Code == http.StatusForbidden {
			assert.JSONEq(t, `{"error":{"code":"UNAUTHORIZED","message":"Cross-site request refused"}}`, rec.Body.String())
		}
	}
}

func TestIsOrigin(t *testing.T) {
	for _, s := range []string{"https://claude.ai", "http://localhost:3000", "https://[::1]:8443", "HTTPS://Claude.AI"} {
		assert.True(t, httpx.IsOrigin(s), s)
	}
	for _, s := range []string{"", "null", "claude.ai", "https://", "https://claude.ai/", "https://claude.ai/x",
		"https://claude.ai?x", "https://claude.ai#x", "ftp://claude.ai", "https://u@claude.ai", "chrome-extension://abc",
		"https://claude.ai, https://evil.test"} {
		assert.False(t, httpx.IsOrigin(s), s)
	}
}
