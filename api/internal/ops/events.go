package ops

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/wire"
)

// ListTaskEvents lists the history of the live task ref names: its
// completed, skipped and reopened events, each with who acted, for which
// occurrence, and when. Row-level security shows a task's events only to a
// member of its project; a task the caller cannot see is NOT_FOUND. The one
// sort key is occurred_at, and unlike the other lists the default order is
// newest first; order "asc" gives oldest first. The paging and order are
// checked before the task is looked up.
func (o *Ops) ListTaskEvents(ctx context.Context, userID uuid.UUID, ref string, lp wire.ListParams) ([]wire.TaskEvent, error) {
	if lp.Order == "" {
		lp.Order = "desc"
	}
	page, err := listPage(lp, store.CheckEventSort)
	if err != nil {
		return nil, err
	}
	var list []wire.TaskEvent
	err = o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		id, err := resolveTask(ctx, tx, ref)
		if err != nil {
			return err
		}
		list, err = store.ListTaskEvents(ctx, tx, id, page)
		return err
	})
	if err != nil {
		return nil, o.failTask(ctx, "list task events", err)
	}
	return list, nil
}
