package ops

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/slots"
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

// filterLimiter hands out turns to run a filter: one of the process's
// maxFiltersTotal, and one of the user's own maxFiltersPerUser
// (internal/slots).
type filterLimiter struct {
	*slots.Limiter[uuid.UUID]
}

func newFilterLimiter(perUser, total int, wait time.Duration) *filterLimiter {
	return &filterLimiter{slots.New[uuid.UUID](perUser, total, wait)}
}

// acquire waits for a turn for user, at most the limiter's wait in all,
// and returns the function that gives it back, which may be called more
// than once. It fails with errFilterBusy when the wait runs out, or with
// ctx's error when ctx ends first.
func (l *filterLimiter) acquire(ctx context.Context, user uuid.UUID) (release func(), err error) {
	release, err = l.Acquire(ctx, user)
	if errors.Is(err, slots.ErrNoSlot) {
		return nil, errFilterBusy
	}
	return release, err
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
