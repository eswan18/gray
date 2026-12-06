package store

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/wire"
)

// A repeating task's track record (track record design, section 6.2) reads
// the task as it is now and every one of its events; internal/rules counts
// them. The days events were written on, and the day the count began, are
// read here, in the account's zone, as the views read today, so that Go
// and SQL never disagree about a date.

const (
	// recordTaskSQL is what the record reads of the live task $1: through
	// gray.tasks_computed, as every task read is, with repeat_changed_at
	// (migration 0015), which the view does not carry, read from gray.tasks
	// by the task's key in a sub-query that cannot be flattened into a
	// join. The count began when the repeat last changed, or else when the
	// task was made.
	recordTaskSQL = `SELECT c.rrule, c.repeat_mode, c.overdue_mode, c.due_date, c.is_expired, c.today,
       ch.at IS NOT NULL,
       coalesce(ch.at, c.created_at),
       (coalesce(ch.at, c.created_at) AT TIME ZONE
           (SELECT u.timezone FROM gray.users u WHERE u.id = gray.current_user_id()))::date
FROM gray.tasks_computed c
CROSS JOIN LATERAL (
    SELECT t.repeat_changed_at AS at FROM gray.tasks t WHERE t.id = c.id OFFSET 0
) AS ch
WHERE c.id = $1`

	// recordEventsSQL is every event of the task $1, oldest first, as every
	// reader of the history orders them: its kind, its occurrence, the day
	// it was written in the account's zone, whether it was written at or
	// after $2, the instant the count began, and whether roll-forward
	// wrote it. Row-level security shows only the events of a project the
	// caller is a member of.
	recordEventsSQL = `SELECT e.kind, e.occurrence_date,
       (e.occurred_at AT TIME ZONE
           (SELECT u.timezone FROM gray.users u WHERE u.id = gray.current_user_id()))::date,
       e.occurred_at >= $2, e.rolled_forward
FROM gray.task_events e
WHERE e.task_id = $1 AND e.deleted_at IS NULL
ORDER BY e.occurred_at, e.id`
)

// RecordTask is what a track record reads of a task.
type RecordTask struct {
	RRule       *string
	RepeatMode  *string
	OverdueMode string
	DueDate     *wire.Date
	Expired     bool
	Today       wire.Date
	// RepeatChanged is whether the count began when the repeat changed,
	// rather than when the task was made; SinceAt is that instant, and
	// Since its day in the account's zone.
	RepeatChanged bool
	SinceAt       time.Time
	Since         wire.Date
}

// GetRecordTask reads what a track record needs of the live task id. A
// task that is deleted, in a deleted project, or that the caller cannot
// see is ErrNotFound.
func GetRecordTask(ctx context.Context, tx pgx.Tx, id uuid.UUID) (RecordTask, error) {
	var t RecordTask
	err := noRow(tx.QueryRow(ctx, recordTaskSQL, id).Scan(&t.RRule, &t.RepeatMode, &t.OverdueMode, &t.DueDate,
		&t.Expired, &t.Today, &t.RepeatChanged, &t.SinceAt, &t.Since))
	return t, wrap("read a task's record", err)
}

// RecordEvent is one of a task's events as a track record reads it.
type RecordEvent struct {
	Kind           string
	OccurrenceDate *wire.Date
	// Day is the day, in the account's zone, it was written; Current
	// whether that was at or after the instant the count began.
	Day           wire.Date
	Current       bool
	RolledForward *bool
}

// ListRecordEvents is every event of the task id, oldest first, each
// marked Current when it was written at or after since.
func ListRecordEvents(ctx context.Context, tx pgx.Tx, id uuid.UUID, since time.Time) ([]RecordEvent, error) {
	rows, err := tx.Query(ctx, recordEventsSQL, id, since)
	if err != nil {
		return nil, wrap("list a task's record", err)
	}
	list, err := collect(rows, func(row pgx.Row, e *RecordEvent) error {
		return row.Scan(&e.Kind, &e.OccurrenceDate, &e.Day, &e.Current, &e.RolledForward)
	})
	return list, wrap("list a task's record", err)
}
