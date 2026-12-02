package store

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/internal/filter"
)

// TaskIDsMatchingWithin is TaskIDsMatching with timeout as both the
// filter's statement timeout and the server's deadline on its statements,
// in place of 2 and 3 seconds, so that a test in store_test of another of
// the filter's limits, such as the cap on matches, gives the run time
// enough on any machine and sees that limit, not the timeout.
func TaskIDsMatchingWithin(ctx context.Context, tx pgx.Tx, expr filter.Expr, timezone string,
	timeout time.Duration) ([]uuid.UUID, error) {
	return taskIDsMatching(ctx, tx, expr, timezone, timeout, timeout)
}
