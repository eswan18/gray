package auth

import (
	"context"
	"log"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/config"
)

// slowEnsure replaces e's user lookup with one that counts its calls, how
// many run at once, and the most connections the pool lends at once, and
// holds each call for hold before doing the real one.
type slowEnsure struct {
	calls, inFlight, most atomic.Int32
	mostConns             atomic.Int32
}

func (s *slowEnsure) install(e *testEnv, hold time.Duration) {
	real := e.auth.ensureUser
	e.auth.ensure = func(ctx context.Context, sub uuid.UUID, username, timezone string) (uuid.UUID, error) {
		s.calls.Add(1)
		n := s.inFlight.Add(1)
		defer s.inFlight.Add(-1)
		raise(&s.most, n)
		time.Sleep(hold)
		return real(ctx, sub, username, timezone)
	}
}

// watchConns samples the pool's connections in use until stop is closed.
func (s *slowEnsure) watchConns(e *testEnv, stop <-chan struct{}) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			acquired, _, _ := e.pool.Stats()
			raise(&s.mostConns, acquired)
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()
	return done
}

func raise(v *atomic.Int32, n int32) {
	for {
		m := v.Load()
		if n <= m || v.CompareAndSwap(m, n) {
			return
		}
	}
}

// 200 requests at once from one new user, with nothing cached, make one
// lookup in the database between them, on one connection, and every one of
// them is signed in as the same user.
func TestColdCacheLookupsCollapseIntoOne(t *testing.T) {
	e := newEnv(t)
	var s slowEnsure
	s.install(e, 200*time.Millisecond)
	stop := make(chan struct{})
	watched := s.watchConns(e, stop)
	token := e.idp.BearerToken(idptest.NewSub(), "gray:read")

	var wg sync.WaitGroup
	ids := make([]uuid.UUID, 200)
	for i := range ids {
		wg.Go(func() {
			res := e.serve(bearerRequest(http.MethodGet, token))
			if assert.NotNil(t, res.caller, "%d: %d %s", i, res.rec.Code, res.rec.Body) {
				ids[i] = res.caller.UserID
			}
		})
	}
	wg.Wait()
	close(stop)
	<-watched
	assert.Equal(t, int32(1), s.calls.Load(), "one lookup for the user")
	assert.LessOrEqual(t, s.mostConns.Load(), int32(MaxUserLookups))
	for _, id := range ids {
		assert.Equal(t, ids[0], id)
	}
	assert.Equal(t, 1, e.userCount())
}

// Many new users at once look up at most MaxUserLookups at a time, holding
// no more connections than that, and all are signed in. Twenty rounds of
// lookups queue behind one another, so each may wait a minute for its turn
// and take a minute in all, rather than lookupWait's 2 s and
// lookupTimeout's 5 s, which a slow machine's twenty rounds outlast: the
// bound on lookups at once is under test here, not those
// (TestALookupWithNoTurnIsBusy tests the wait).
func TestLookupsOfManyUsersShareABound(t *testing.T) {
	e := newEnv(t)
	e.auth.lookupWait, e.auth.lookupTimeout = time.Minute, time.Minute
	var s slowEnsure
	s.install(e, 20*time.Millisecond)
	stop := make(chan struct{})
	watched := s.watchConns(e, stop)

	var wg sync.WaitGroup
	var signedIn atomic.Int32
	for range 40 {
		token := e.idp.BearerToken(idptest.NewSub(), "gray:read")
		wg.Go(func() {
			if res := e.serve(bearerRequest(http.MethodGet, token)); res.caller != nil {
				signedIn.Add(1)
			}
		})
	}
	wg.Wait()
	close(stop)
	<-watched
	assert.Equal(t, int32(40), signedIn.Load())
	assert.Equal(t, int32(40), s.calls.Load())
	assert.Equal(t, int32(MaxUserLookups), s.most.Load(), "lookups ran %d at a time", s.most.Load())
	assert.LessOrEqual(t, s.mostConns.Load(), int32(MaxUserLookups))
	assert.Equal(t, 40, e.userCount())
}

// A lookup that waits too long for its turn is BUSY, with Retry-After, not
// a server error; nothing is cached for it, so the next request tries
// again.
func TestALookupWithNoTurnIsBusy(t *testing.T) {
	e := newEnv(t)
	var s slowEnsure
	s.install(e, 400*time.Millisecond)
	e.auth.lookupWait = 50 * time.Millisecond

	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	for range 6 {
		token := e.idp.BearerToken(idptest.NewSub(), "gray:read")
		wg.Go(func() {
			res := e.serve(bearerRequest(http.MethodGet, token))
			mu.Lock()
			codes[res.rec.Code]++
			mu.Unlock()
			if res.rec.Code == http.StatusTooManyRequests {
				assert.Equal(t, "BUSY", decodeEnvelope(t, res.rec).Error.Code)
				assert.Equal(t, "1", res.rec.Header().Get("Retry-After"))
			}
		})
	}
	wg.Wait()
	assert.Equal(t, map[int]int{http.StatusNoContent: MaxUserLookups, http.StatusTooManyRequests: 6 - MaxUserLookups}, codes)
}

// The shared lookup does not belong to the request that started it: when
// that request is cancelled, the others waiting on the same lookup still
// get their user.
func TestACancelledFirstRequestDoesNotFailTheOthers(t *testing.T) {
	e := newEnv(t)
	var s slowEnsure
	s.install(e, 400*time.Millisecond)
	sub := idptest.NewSub()
	token := e.idp.BearerToken(sub, "gray:read")

	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan result, 1)
	go func() { first <- e.serve(bearerRequest(http.MethodGet, token).WithContext(ctx)) }()
	require.Eventually(t, func() bool { return s.calls.Load() == 1 }, time.Second, time.Millisecond)

	second := make(chan result, 1)
	go func() { second <- e.serve(bearerRequest(http.MethodGet, token)) }()
	time.Sleep(50 * time.Millisecond)
	cancel()

	r1 := <-first
	assert.Nil(t, r1.caller, "the cancelled request is not served")
	assert.False(t, r1.called)
	r2 := <-second
	require.NotNil(t, r2.caller, "%d %s", r2.rec.Code, r2.rec.Body)
	u, found := e.userRow(sub)
	require.True(t, found)
	assert.Equal(t, u.id, r2.caller.UserID)
	assert.Equal(t, int32(1), s.calls.Load())
}

// A free turn is taken even when the wait has run out too, as it has for a
// lookup a starved CPU delayed past its wait before it asked: with no wait
// at all, every turn of idle lookups is given. (select picks at random
// among ready cases; without taking a free turn first, half of these were
// refused.)
func TestALookupTakesAFreeTurnWhateverTheWait(t *testing.T) {
	l := newLookups()
	for i := range 200 {
		release, err := l.turn(context.Background(), 0)
		require.NoError(t, err, "turn %d", i)
		release()
	}
	assert.Empty(t, l.turns)
}

// The server's own Auth waits at most 2 s for a lookup's turn and gives a
// lookup 5 s in all; the tests built on testEnv give it more, so that a
// slow machine does not fail them for that (generousLookupTime).
func TestTheLookupLimitsAreTheProductions(t *testing.T) {
	a := New(config.Config{}, nil, nil)
	assert.Equal(t, 2*time.Second, a.lookupWait)
	assert.Equal(t, 5*time.Second, a.lookupTimeout)
	assert.Equal(t, 2, MaxUserLookups)
}

// A test that captures the logs puts back, when it ends, both slog's
// default logger and the log package's output, which slog.SetDefault had
// sent to the captured handler: otherwise every later test's log lines
// would go to a buffer nobody reads (keepLoggers).
func TestCapturingLogsPutsTheLoggersBack(t *testing.T) {
	out, flags, prefix := log.Writer(), log.Flags(), log.Prefix()
	before := slog.Default()
	t.Run("capture", func(t *testing.T) {
		buf := debugLogs(t)
		slog.Warn("captured")
		require.Contains(t, strings.Join(buf.lines(), "\n"), "captured")
	})
	assert.Same(t, before, slog.Default())
	assert.Equal(t, out, log.Writer(), "the log package still writes to the captured handler")
	assert.Equal(t, flags, log.Flags())
	assert.Equal(t, prefix, log.Prefix())
}
