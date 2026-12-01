package ops

import (
	"context"
	"sync/atomic"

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
