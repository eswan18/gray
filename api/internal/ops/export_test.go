package ops

import (
	"context"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/store"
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

// generousFilterTime is the time a filter has in the tests that are not
// about its timeout (GenerousFilterTime): more than any machine needs.
const generousFilterTime = time.Minute

// GenerousFilterTime gives o's filters a minute, in place of the
// production 2 seconds, so that a test that is not about the filter's
// timeout never sees it on a busy machine (review M8): newEnv applies it.
// The timeout has its own tests (timeouts_internal_test.go). Call it before
// o is used.
func GenerousFilterTime(o *Ops) { o.runFilter = generousFilterRun }

// generousFilterRun runs a filter with generousFilterTime.
func generousFilterRun(ctx context.Context, tx pgx.Tx, expr filter.Expr, timezone string) ([]uuid.UUID, error) {
	return store.TaskIDsMatchingWithin(ctx, tx, expr, timezone, generousFilterTime)
}

// SetNamePageSize makes the resolvers (ResolveProject, ResolveLabels,
// ResolveFilter) read their lists n at a time, until t ends, so that a test
// reads many pages of a few rows. It changes every Ops of the package, so
// only a test that is not parallel may call it: the parallel ones wait
// until every other test has run.
func SetNamePageSize(t *testing.T, n int) {
	old := namePageSize
	namePageSize = n
	t.Cleanup(func() { namePageSize = old })
}

// FilterTimeIsGenerous reports whether GenerousFilterTime was applied to o,
// and nothing has replaced it since.
func FilterTimeIsGenerous(o *Ops) bool {
	return o.runFilter != nil && reflect.ValueOf(o.runFilter).Pointer() == reflect.ValueOf(generousFilterRun).Pointer()
}
