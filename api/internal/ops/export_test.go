package ops

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/internal/filter"
)

// CountFilterRuns makes o count the filters it sends to the database, and
// returns the counter, so that a test in ops_test can show a refused filter
// never reached it. Call it before o is used.
func CountFilterRuns(o *Ops) *atomic.Int64 {
	var n atomic.Int64
	run := o.filterRun()
	o.runFilter = func(ctx context.Context, tx pgx.Tx, expr filter.Expr, timezone string) ([]uuid.UUID, error) {
		n.Add(1)
		return run(ctx, tx, expr, timezone)
	}
	return &n
}

// UnlimitedRollTime gives o's roll-forward a search budget of an hour, which
// no test runs out of, so that a test of its caps on tasks, or of rolls
// running at once, sees those and not the 100 ms budget, however slow the
// machine: under the race detector on a busy runner, a few hundred searches
// can take longer than 100 ms. The budget has its own tests, which slow the
// search. Call it before o is used.
func UnlimitedRollTime(o *Ops) {
	o.rollBudget = time.Hour
}

// FailFilterRuns makes every filter o runs fail with err without reaching
// the database, so that a test in ops_test can show how a filter's limits
// are answered without the data, and the time, it takes to reach them.
// Call it before o is used.
func FailFilterRuns(o *Ops, err error) {
	o.runFilter = func(context.Context, pgx.Tx, filter.Expr, string) ([]uuid.UUID, error) {
		return nil, err
	}
}
