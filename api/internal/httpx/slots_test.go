package httpx_test

import (
	"context"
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
