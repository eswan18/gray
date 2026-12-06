package store

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/wire"
)

// A task's events are its history, append-only: gray_app may insert them and
// read them, never change them. occurred_at is the database's to set: the
// start of the transaction that wrote the event.
//
// "The most recent event" is the one with the latest occurred_at. Every
// writer of an event holds the task's row lock while it writes, so events
// are written one after another; but a transaction that began earlier can
// get the lock later, and its event would then sort before the one written
// first. So no writer appends an event to a task that already has one
// stamped at or after its own start: the task actions refuse
// (LastEvent's Newer), and the roll leaves the task alone. Then occurred_at
// orders a task's events as they were written.

// The kinds of event (the task_events_kind_check constraint).
const (
	EventCompleted = "completed"
	EventSkipped   = "skipped"
	EventReopened  = "reopened"
)

// rollForwardSQL moves each task $1[i] whose due date is still $2[i] to
// $3[i], and logs one skipped event for each task it moved, by the current
// user, for the occurrence it skipped: the old due date, marked
// rolled_forward, so that a task's track record counts it missed, not
// skipped by the person (migration 0015). Dates go as text, since pgx has
// no array type for wire.Date.
//
// It locks only the rows it moves, and skips a row another transaction has
// locked: that one is rolling it, or editing it, and either way this one
// leaves it alone rather than wait. A row another transaction has already
// moved and committed no longer has its old due date when it is locked,
// which Postgres checks again on the newest version, so no task is moved,
// or its skip logged, twice. A task with an event stamped at or after this
// transaction began is left alone too, so that its events stay in order.
const rollForwardSQL = `WITH moves AS (
    SELECT m.id, m.old_due, m.new_due
    FROM unnest($1::uuid[], $2::date[], $3::date[]) AS m(id, old_due, new_due)
), locked AS (
    SELECT t.id
    FROM gray.tasks t JOIN moves ON moves.id = t.id
    WHERE t.due_date = moves.old_due AND t.completed_at IS NULL
      AND t.overdue_mode = 'bump_next' AND ` + taskIsLive + `
      AND NOT EXISTS (SELECT 1 FROM gray.task_events e WHERE e.task_id = t.id AND e.occurred_at >= now())
    FOR UPDATE OF t SKIP LOCKED
), moved AS (
    UPDATE gray.tasks AS t SET due_date = moves.new_due
    FROM moves JOIN locked ON locked.id = moves.id
    WHERE t.id = moves.id AND t.due_date = moves.old_due
    RETURNING t.id, t.project_id, moves.old_due
)
INSERT INTO gray.task_events (task_id, project_id, kind, occurrence_date, actor_id, rolled_forward)
SELECT moved.id, moved.project_id, 'skipped', moved.old_due, gray.current_user_id(), true
FROM moved`

// Move is a roll-forward of one task: from its due date From to To.
type Move struct {
	TaskID   uuid.UUID
	From, To wire.Date
}

// RollForward applies moves, found with OverdueToRoll, in one statement,
// logging a skipped event for each, and returns how many it moved. A task
// whose due date is no longer From, that is no longer overdue bump_next and
// live, that another transaction holds, or that has an event stamped at or
// after this transaction's start, is left alone.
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

const (
	// Logs an event of kind $2 for occurrence $3 of live task $1, by the
	// current user, in the task's project, as the task_events_insert policy
	// requires: a person's action, never roll-forward's, so rolled_forward
	// is false. Nothing is logged for a task that is not live.
	addEventSQL = `INSERT INTO gray.task_events (task_id, project_id, kind, occurrence_date, actor_id, rolled_forward)
SELECT t.id, t.project_id, $2::text, $3::date, gray.current_user_id(), false
FROM gray.tasks t WHERE t.id = $1 AND ` + taskIsLive

	// The task's most recent event, whether it was stamped at or after the
	// start of this transaction, and whether the task's row was updated
	// after the event was written. The event's occurred_at and the row's
	// updated_at (set by gray.set_updated_at) are both now(), the start of
	// the transaction that wrote them, so a transaction that wrote both
	// leaves them equal, and any later update of the row, by a transaction
	// that began before or after, leaves them different.
	lastEventSQL = `SELECT e.kind, e.occurrence_date, e.occurred_at >= now(), t.updated_at IS DISTINCT FROM e.occurred_at
FROM gray.task_events e JOIN gray.tasks t ON t.id = e.task_id
WHERE e.task_id = $1 AND e.deleted_at IS NULL
ORDER BY e.occurred_at DESC, e.id DESC
LIMIT 1`

	eventColumns = `e.id, e.task_id, e.actor_id, e.kind, e.occurrence_date, e.occurred_at`

	// A live task's events. Row-level security shows them only to a member
	// of the task's project.
	listEventsSQL = `SELECT ` + eventColumns + `
FROM gray.task_events e
WHERE e.task_id = $1 AND e.deleted_at IS NULL AND EXISTS (SELECT 1 FROM gray.tasks_computed t WHERE t.id = e.task_id)`
)

var eventList = listQuery{
	query: listEventsSQL,
	sorts: map[string]string{
		"occurred_at": "e.occurred_at",
	},
	defaultSort: "occurred_at",
	tiebreak:    "e.id",
	page:        "LIMIT $2 OFFSET $3",
}

// AddEvent logs an event of kind, one of the Event constants, for the
// occurrence on, which may be nil, of a live task the caller has locked, by
// the current user.
func AddEvent(ctx context.Context, tx pgx.Tx, taskID uuid.UUID, kind string, on *wire.Date) error {
	tag, err := tx.Exec(ctx, addEventSQL, taskID, kind, on)
	return changedOne("log a task's event", tag, err)
}

// LastEvent is a task's most recent event. Newer is true when it was
// stamped at or after the start of the transaction that read it: a
// transaction that began later wrote it. RowChangedSince is true when the
// task's row was updated after the transaction that wrote the event:
// every action updates the row in the transaction that logs its event, so
// this is an update with no event of its own, an edit or a move.
type LastEvent struct {
	Kind            string
	OccurrenceDate  *wire.Date
	Newer           bool
	RowChangedSince bool
}

// LatestEvent returns a task's most recent event, and false when it has
// none. Call it after locking the task, in a statement of its own, so that
// it sees every event committed before the lock was granted.
func LatestEvent(ctx context.Context, tx pgx.Tx, taskID uuid.UUID) (LastEvent, bool, error) {
	var e LastEvent
	err := noRow(tx.QueryRow(ctx, lastEventSQL, taskID).Scan(&e.Kind, &e.OccurrenceDate, &e.Newer, &e.RowChangedSince))
	switch {
	case errors.Is(err, ErrNotFound):
		return LastEvent{}, false, nil
	case err != nil:
		return LastEvent{}, false, wrap("read a task's last event", err)
	}
	return e, true, nil
}

// CheckEventSort returns an *UnknownSortError unless page's sort key is one
// a task's history has, or empty for the default.
func CheckEventSort(page Page) error {
	return eventList.checkSort(page)
}

func scanEvent(row pgx.Row, e *wire.TaskEvent) error {
	if err := row.Scan(&e.ID, &e.TaskID, &e.ActorID, &e.Kind, &e.OccurrenceDate, &e.OccurredAt); err != nil {
		return err
	}
	utc(&e.OccurredAt)
	return nil
}

// ListTaskEvents lists a live task's events. A task that is deleted, in a
// deleted project, or that the caller cannot see is ErrNotFound. The one
// sort key is occurred_at, with the id breaking ties.
func ListTaskEvents(ctx context.Context, tx pgx.Tx, taskID uuid.UUID, page Page) ([]wire.TaskEvent, error) {
	if err := eventList.checkSort(page); err != nil {
		return nil, wrap("list a task's events", err)
	}
	var ok bool
	if err := tx.QueryRow(ctx, taskIsLiveSQL, taskID).Scan(&ok); err != nil {
		return nil, wrap("look up a task", err)
	}
	if err := found(ok); err != nil {
		return nil, wrap("list a task's events", err)
	}
	rows, err := queryList(ctx, tx, eventList, page, taskID)
	if err != nil {
		return nil, wrap("list a task's events", err)
	}
	list, err := collect(rows, scanEvent)
	return list, wrap("list a task's events", err)
}
