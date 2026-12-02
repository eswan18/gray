package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/httpx"
)

// keyHeader is how these tests name a request's user: the limiter is told
// how to find the key, and the server finds it in the signed-in caller.
const keyHeader = "Test-User"

func keyOf(r *http.Request) (string, bool) {
	k := r.Header.Get(keyHeader)
	return k, k != ""
}

func requestFor(ctx context.Context, user string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/api/v1/tasks/x", nil).WithContext(ctx)
	if user != "" {
		r.Header.Set(keyHeader, user)
	}
	return r
}

// gate is a handler that counts the requests inside it and holds each one
// until it is opened, or the request's context ends.
type gate struct {
	in, most atomic.Int32
	entered  chan struct{}
	open     chan struct{}
}

func newGate() *gate {
	return &gate{entered: make(chan struct{}, 1000), open: make(chan struct{})}
}

func (g *gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n := g.in.Add(1)
	defer g.in.Add(-1)
	for {
		m := g.most.Load()
		if n <= m || g.most.CompareAndSwap(m, n) {
			break
		}
	}
	g.entered <- struct{}{}
	select {
	case <-g.open:
	case <-r.Context().Done():
	}
	w.WriteHeader(http.StatusNoContent)
}

// waitIn waits until n requests have entered g.
func (g *gate) waitIn(t *testing.T, n int) {
	t.Helper()
	for range n {
		select {
		case <-g.entered:
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d requests entered", g.in.Load())
		}
	}
}

// serve runs requests in the background and collects their responses.
type served struct {
	wg   sync.WaitGroup
	mu   sync.Mutex
	recs []*httptest.ResponseRecorder
}

func (s *served) run(h http.Handler, r *http.Request) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		s.mu.Lock()
		s.recs = append(s.recs, rec)
		s.mu.Unlock()
	}()
}

// waitFinished waits until n of the requests have been answered, failing
// the test after 10 seconds: a busy machine can start a waiting request
// late, so a test waits for the refusals rather than sleeping past the
// limiter's wait.
func (s *served) waitFinished(t *testing.T, n int) {
	t.Helper()
	require.Eventually(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.recs) >= n
	}, 10*time.Second, time.Millisecond, "fewer than %d requests were answered", n)
}

func (s *served) statuses() map[int]int {
	s.wg.Wait()
	out := map[int]int{}
	for _, rec := range s.recs {
		out[rec.Code]++
	}
	return out
}

// One user has at most perUser requests inside the handler at once. The
// rest wait for a slot, up to the wait, and are then refused with BUSY:
// 429, Retry-After: 1, and the error envelope.
func TestRequestLimiterCapsOneUser(t *testing.T) {
	l := httpx.NewRequestLimiter(4, 10, 200*time.Millisecond)
	g := newGate()
	h := l.Limit(keyOf)(g)

	var s served
	for range 12 {
		s.run(h, requestFor(context.Background(), "alice"))
	}
	g.waitIn(t, 4)
	// The other eight are waiting, and are refused when the wait runs out.
	s.waitFinished(t, 8)
	assert.Equal(t, int32(4), g.in.Load())
	close(g.open)
	got := s.statuses()
	assert.Equal(t, map[int]int{http.StatusNoContent: 4, http.StatusTooManyRequests: 8}, got)
	assert.Equal(t, int32(4), g.most.Load())
	for _, rec := range s.recs {
		if rec.Code != http.StatusTooManyRequests {
			continue
		}
		assert.Equal(t, "1", rec.Header().Get("Retry-After"))
		var env struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env))
		assert.Equal(t, "BUSY", env.Error.Code)
		assert.NotEmpty(t, env.Error.Message)
	}
	assert.Zero(t, l.InUse(), "every slot was given back")
}

// A request waiting for a slot gets one as soon as another request of the
// same user ends, within the wait.
func TestRequestLimiterHandsOnASlot(t *testing.T) {
	l := httpx.NewRequestLimiter(1, 10, 2*time.Second)
	g := newGate()
	h := l.Limit(keyOf)(g)
	var s served
	s.run(h, requestFor(context.Background(), "alice"))
	g.waitIn(t, 1)
	s.run(h, requestFor(context.Background(), "alice"))
	time.Sleep(100 * time.Millisecond)
	assert.Equal(t, int32(1), g.in.Load(), "the second request waits")
	g.open <- struct{}{} // only the first leaves
	g.waitIn(t, 1)
	close(g.open)
	assert.Equal(t, map[int]int{http.StatusNoContent: 2}, s.statuses())
	assert.Equal(t, int32(1), g.most.Load())
}

// Other users are not held up by one user's burst, up to the total; the
// total bounds every user's requests together.
func TestRequestLimiterTotal(t *testing.T) {
	l := httpx.NewRequestLimiter(4, 6, 200*time.Millisecond)
	g := newGate()
	h := l.Limit(keyOf)(g)
	var s served
	for range 4 {
		s.run(h, requestFor(context.Background(), "alice"))
	}
	g.waitIn(t, 4)
	for range 4 {
		s.run(h, requestFor(context.Background(), "bob"))
	}
	g.waitIn(t, 2)
	s.waitFinished(t, 2)
	assert.Equal(t, int32(6), g.in.Load(), "the total is six")
	close(g.open)
	assert.Equal(t, map[int]int{http.StatusNoContent: 6, http.StatusTooManyRequests: 2}, s.statuses())
	assert.Equal(t, int32(6), g.most.Load())
	assert.Zero(t, l.InUse())
}

// A user's requests waiting for their own slot hold no slot of the total,
// so they cannot keep another user out.
func TestRequestLimiterWaitersHoldNoTotalSlot(t *testing.T) {
	l := httpx.NewRequestLimiter(1, 2, 2*time.Second)
	g := newGate()
	h := l.Limit(keyOf)(g)
	var s served
	for range 5 {
		s.run(h, requestFor(context.Background(), "alice"))
	}
	g.waitIn(t, 1)
	start := time.Now()
	s.run(h, requestFor(context.Background(), "bob"))
	g.waitIn(t, 1)
	assert.Less(t, time.Since(start), time.Second, "bob waited behind alice's queue")
	close(g.open)
	s.statuses()
}

// The slot is given back when the handler returns however it returns: a
// panic, and a client that went away while it ran.
func TestRequestLimiterReleasesOnPanicAndCancel(t *testing.T) {
	l := httpx.NewRequestLimiter(1, 1, 100*time.Millisecond)
	ok := l.Limit(keyOf)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	check := func(t *testing.T) {
		t.Helper()
		assert.Zero(t, l.InUse())
		rec := httptest.NewRecorder()
		ok.ServeHTTP(rec, requestFor(context.Background(), "alice"))
		assert.Equal(t, http.StatusNoContent, rec.Code, "the slot was not given back")
	}

	t.Run("panic", func(t *testing.T) {
		panics := httpx.Recover(l.Limit(keyOf)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic("boom")
		})))
		rec := httptest.NewRecorder()
		panics.ServeHTTP(rec, requestFor(context.Background(), "alice"))
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
		check(t)
	})

	t.Run("cancel", func(t *testing.T) {
		g := newGate()
		h := l.Limit(keyOf)(g)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			h.ServeHTTP(httptest.NewRecorder(), requestFor(ctx, "alice"))
			close(done)
		}()
		g.waitIn(t, 1)
		cancel()
		<-done
		check(t)
	})
}

// A request whose client goes away while it waits for a slot leaves the
// queue, is answered nothing, and takes no slot.
func TestRequestLimiterWaiterThatGoesAway(t *testing.T) {
	l := httpx.NewRequestLimiter(1, 1, 5*time.Second)
	g := newGate()
	h := l.Limit(keyOf)(g)
	var s served
	s.run(h, requestFor(context.Background(), "alice"))
	g.waitIn(t, 1)

	ctx, cancel := context.WithCancel(context.Background())
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	start := time.Now()
	go func() {
		h.ServeHTTP(rec, requestFor(ctx, "alice"))
		close(done)
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	<-done
	assert.Less(t, time.Since(start), time.Second)
	assert.Empty(t, rec.Body.String(), "nothing is written for a client that went away")
	close(g.open)
	s.statuses()
	assert.Zero(t, l.InUse())
	assert.Zero(t, l.Users(), "a user's slots go once nobody holds or waits for one")
}

// A free slot is taken even when the wait has run out too, as it has for a
// request a starved CPU delayed past its wait before it reached the
// limiter: with no wait at all, every request to an idle limiter is served.
// (select picks at random among ready cases; without taking a free slot
// first, three in four of these were refused.)
func TestRequestLimiterTakesAFreeSlotWhateverTheWait(t *testing.T) {
	l := httpx.NewRequestLimiter(1, 1, 0)
	h := l.Limit(keyOf)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for i := range 200 {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, requestFor(context.Background(), "alice"))
		require.Equal(t, http.StatusNoContent, rec.Code, "request %d", i)
	}
	assert.Zero(t, l.InUse())
}

// A request with no key is the server's bug, since the limiter stands
// behind sign-in: it is refused with 500 and never runs.
func TestRequestLimiterRefusesARequestWithoutAKey(t *testing.T) {
	l := httpx.NewRequestLimiter(4, 10, time.Second)
	ran := false
	h := l.Limit(keyOf)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { ran = true }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, requestFor(context.Background(), ""))
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.False(t, ran)
}

// A size under one counts as one, so a limiter always lets a request
// through eventually; nothing panics outside main.
func TestNewRequestLimiterCountsNonsenseAsOne(t *testing.T) {
	for _, c := range [][2]int{{0, 0}, {-1, -5}} {
		l := httpx.NewRequestLimiter(c[0], c[1], 50*time.Millisecond)
		g := newGate()
		h := l.Limit(keyOf)(g)
		var s served
		s.run(h, requestFor(context.Background(), "alice"))
		s.run(h, requestFor(context.Background(), "bob"))
		g.waitIn(t, 1)
		s.waitFinished(t, 1)
		close(g.open)
		assert.Equal(t, map[int]int{http.StatusNoContent: 1, http.StatusTooManyRequests: 1}, s.statuses(), "%v", c)
	}
}
