package ops

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/store"
)

// A filter is one SQL statement that Postgres cannot always interrupt in the
// middle of a function call, so, besides its statement timeout, the server
// bounds how many run at once: at most maxFiltersPerUser for one user and
// maxFiltersTotal in all, per process. A request that cannot get its turn
// within filterWait is refused rather than queued without bound. The default
// filter takes its turn like any other.
const (
	maxFiltersPerUser = 1
	maxFiltersTotal   = 4
	filterWait        = 2 * time.Second
)

// errFilterBusy is the limiter's answer when the wait runs out.
var errFilterBusy = errors.New("ops: no turn to run a filter")

// filterRunner runs a parsed filter inside tx; store.TaskIDsMatching is the
// real one.
type filterRunner func(ctx context.Context, tx pgx.Tx, expr filter.Expr, timezone string) ([]uuid.UUID, error)

// filterLimiter hands out turns to run a filter: one of total's slots, and
// one of the user's own perUser slots. A user's slots exist only while
// someone holds or waits for one, so the map does not grow with every user
// the process has seen.
type filterLimiter struct {
	wait    time.Duration
	perUser int
	total   chan struct{}

	mu    sync.Mutex
	users map[uuid.UUID]*userSlots
}

type userSlots struct {
	slots chan struct{}
	refs  int // holders and waiters
}

func newFilterLimiter(perUser, total int, wait time.Duration) *filterLimiter {
	return &filterLimiter{
		wait:    wait,
		perUser: perUser,
		total:   make(chan struct{}, total),
		users:   map[uuid.UUID]*userSlots{},
	}
}

// acquire waits for a turn for user, at most l.wait in all, and returns the
// function that gives it back, which may be called more than once. It
// fails with errFilterBusy when the wait runs out, or with ctx's error when
// ctx ends first.
func (l *filterLimiter) acquire(ctx context.Context, user uuid.UUID) (release func(), err error) {
	timer := time.NewTimer(l.wait)
	defer timer.Stop()

	l.mu.Lock()
	u := l.users[user]
	if u == nil {
		u = &userSlots{slots: make(chan struct{}, l.perUser)}
		l.users[user] = u
	}
	u.refs++
	l.mu.Unlock()
	leave := func() {
		l.mu.Lock()
		u.refs--
		if u.refs == 0 {
			delete(l.users, user)
		}
		l.mu.Unlock()
	}

	// The user's own slot first, so that one user's waiting requests do not
	// hold slots of the total while they wait. A free slot is taken at once,
	// before the wait is looked at: when a slot and the timer are both
	// ready, select picks either, so a request delayed past its wait before
	// it got here would otherwise be refused a slot nobody holds.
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
			return nil, errFilterBusy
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
			return nil, errFilterBusy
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

// limiter is o's filter limiter, made with the default limits if o was not
// made by New.
func (o *Ops) limiter() *filterLimiter {
	o.filtersOnce.Do(func() {
		if o.filters == nil {
			o.filters = newFilterLimiter(maxFiltersPerUser, maxFiltersTotal, filterWait)
		}
	})
	return o.filters
}

// filterRun is o's filter runner.
func (o *Ops) filterRun() filterRunner {
	if o.runFilter != nil {
		return o.runFilter
	}
	return store.TaskIDsMatching
}

// filterLogEvery is how often, at most, a filter that failed for the
// server's reasons is logged. Any user can make a filter fail, so without a
// limit the log could be flooded.
const filterLogEvery = time.Second

// logGate lets a log line through at most once every filterLogEvery, and
// counts the lines it held back since the last one let through. Its zero
// value is ready to use. The count is reported only on the next line it lets
// through, so the lines held back at the end of a burst that stops are never
// reported.
type logGate struct {
	mu         sync.Mutex
	last       time.Time
	suppressed int
}

// allow reports whether a line may be logged at now, and if so how many
// were held back before it.
func (g *logGate) allow(now time.Time) (suppressed int, ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.last.IsZero() && now.Sub(g.last) < filterLogEvery {
		g.suppressed++
		return 0, false
	}
	suppressed, g.suppressed, g.last = g.suppressed, 0, now
	return suppressed, true
}
