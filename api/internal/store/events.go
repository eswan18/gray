package store

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/wire"
)

// A task's events are its history, append-only: gray_app may insert them and
// read them, never change them. occurred_at is the database's to set.

// rollForwardSQL moves each task $1[i] whose due date is still $2[i] to
// $3[i], and logs one skipped event for each task it moved, by the current
// user, for the occurrence it skipped: the old due date. Dates go as text,
// since pgx has no array type for wire.Date.
//
// It locks only the rows it moves, and skips a row another transaction has
// locked: that one is rolling it, or editing it, and either way this one
// leaves it alone rather than wait. A row another transaction has already
// moved and committed no longer has its old due date when it is locked,
// which Postgres checks again on the newest version, so no task is moved,
// or its skip logged, twice.
const rollForwardSQL = `WITH moves AS (
    SELECT m.id, m.old_due, m.new_due
    FROM unnest($1::uuid[], $2::date[], $3::date[]) AS m(id, old_due, new_due)
), locked AS (
    SELECT t.id
    FROM gray.tasks t JOIN moves ON moves.id = t.id
    WHERE t.due_date = moves.old_due AND t.completed_at IS NULL
      AND t.overdue_mode = 'bump_next' AND ` + taskIsLive + `
    FOR UPDATE OF t SKIP LOCKED
), moved AS (
    UPDATE gray.tasks AS t SET due_date = moves.new_due
    FROM moves JOIN locked ON locked.id = moves.id
    WHERE t.id = moves.id AND t.due_date = moves.old_due
    RETURNING t.id, t.project_id, moves.old_due
)
INSERT INTO gray.task_events (task_id, project_id, kind, occurrence_date, actor_id)
SELECT moved.id, moved.project_id, 'skipped', moved.old_due, gray.current_user_id()
FROM moved`

// Move is a roll-forward of one task: from its due date From to To.
type Move struct {
	TaskID   uuid.UUID
	From, To wire.Date
}

// RollForward applies moves, found with OverdueToRoll, in one statement,
// logging a skipped event for each, and returns how many it moved. A task
// whose due date is no longer From, that is no longer overdue bump_next and
// live, or that another transaction holds, is left alone.
func RollForward(ctx context.Context, tx pgx.Tx, moves []Move) (int, error) {
	if len(moves) == 0 {
		return 0, nil
	}
	ids := make([]uuid.UUID, len(moves))
	from := make([]string, len(moves))
	to := make([]string, len(moves))
	for i, m := range moves {
		ids[i], from[i], to[i] = m.TaskID, m.From.String(), m.To.String()
	}
	tag, err := tx.Exec(ctx, rollForwardSQL, ids, from, to)
	if err != nil {
		return 0, wrap("roll tasks forward", err)
	}
	return int(tag.RowsAffected()), nil
}
