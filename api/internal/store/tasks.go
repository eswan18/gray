package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/wire"
)

// A task is read through gray.tasks_computed, which holds exactly the live
// tasks of live projects that the caller can see, with the computed columns.
// Two kinds of statement use gray.tasks itself: the writes, and the reads
// that must lock a row or see deleted ones (an edit's FOR UPDATE, the
// roll-forward's FOR UPDATE SKIP LOCKED, and the short ids and references,
// which count deleted tasks so that a deleted task's prefix is never
// reused). Each of those says which rows it means: live ones, in a live
// project, unless it is about deleted ones.

// shortIDs is a WITH item: for every task in gray.tasks that the caller can
// see, deleted or not, its id as 32 hex digits (hex) and its short id, the
// shortest prefix of hex, at least 4 digits, that no other of those tasks
// shares.
//
// In the tasks sorted by id, which sorts their hex the same way, the prefix
// a task shares with any other is longest with a neighbour, so the short id
// is one digit longer than the longest prefix it shares with either
// neighbour. That prefix is found by XOR: the position of the first 1 bit of
// a # b, less one, is the number of leading bits the two share, and every 4
// of those is a hex digit. A task with no neighbour on one side counts 0
// there, which greatest ignores as NULL.
const shortIDs = `short_ids AS (
    SELECT n.id, n.hex,
           left(n.hex, greatest(4,
               (strpos((('x' || n.hex)::bit(128) # ('x' || n.prev)::bit(128))::text, '1') - 1) / 4 + 1,
               (strpos((('x' || n.hex)::bit(128) # ('x' || n.next)::bit(128))::text, '1') - 1) / 4 + 1
           )) AS short_id
    FROM (
        SELECT a.id, a.hex,
               lag(a.hex) OVER (ORDER BY a.id) AS prev,
               lead(a.hex) OVER (ORDER BY a.id) AS next
        FROM (SELECT id, replace(id::text, '-', '') AS hex FROM gray.tasks) a
    ) n
)`

// taskColumns are wire.Task's columns, from gray.tasks_computed aliased t
// and short_ids aliased s.
const taskColumns = `t.id, s.short_id, t.project_id, t.project_name, t.title, t.description, t.priority,
    t.due_date, t.display_due_date, t.due_time, t.ready_date, t.ready_lead_days, t.rrule, t.repeat_mode,
    t.overdue_mode, t.completed_at, t.labels, t.label_ids, t.is_overdue, t.is_ready, t.is_recurring,
    t.is_expired, t.parent_task_id, t.assignee_id, t.position, t.created_by, t.created_at, t.updated_at`

// taskIsLive is true when the task aliased t and its project are live.
const taskIsLive = `t.deleted_at IS NULL
  AND EXISTS (SELECT 1 FROM gray.projects p WHERE p.id = t.project_id AND p.deleted_at IS NULL)`

const (
	getTaskSQL = `WITH ` + shortIDs + `
SELECT ` + taskColumns + `
FROM gray.tasks_computed t JOIN short_ids s ON s.id = t.id
WHERE t.id = $1`

	// The tasks among $1 that are in project $2, or in any project when $2
	// is NULL, in the order $3 names, descending when $4: the ORDER BY is
	// constant, and each sort key's terms are NULL, and so change nothing,
	// unless $3 names that key. The empty key is the default order:
	// displayed due date with undated tasks last, then priority, then
	// creation. Due and completion dates sort undated tasks last in either
	// direction. The id is always the last term. The key due_date sorts by
	// the displayed due date, display_due_date, on purpose: it is the date
	// the user sees, and the one api.tasks calls due_date.
	listTasksSQL = `WITH ` + shortIDs + `
SELECT ` + taskColumns + `
FROM gray.tasks_computed t JOIN short_ids s ON s.id = t.id
WHERE t.id = ANY($1::uuid[]) AND ($2::uuid IS NULL OR t.project_id = $2::uuid)
ORDER BY
    CASE WHEN $3::text IN ('', 'due_date') THEN t.display_due_date IS NULL END,
    CASE WHEN $3::text IN ('', 'due_date') AND NOT $4::boolean THEN t.display_due_date END ASC,
    CASE WHEN $3::text IN ('', 'due_date') AND $4::boolean THEN t.display_due_date END DESC,
    CASE WHEN $3::text IN ('', 'priority') AND NOT $4::boolean THEN t.priority END ASC,
    CASE WHEN $3::text IN ('', 'priority') AND $4::boolean THEN t.priority END DESC,
    CASE WHEN $3::text IN ('', 'created_at') AND NOT $4::boolean THEN t.created_at END ASC,
    CASE WHEN $3::text IN ('', 'created_at') AND $4::boolean THEN t.created_at END DESC,
    CASE WHEN $3::text = 'updated_at' AND NOT $4::boolean THEN t.updated_at END ASC,
    CASE WHEN $3::text = 'updated_at' AND $4::boolean THEN t.updated_at END DESC,
    CASE WHEN $3::text = 'title' AND NOT $4::boolean THEN t.title END ASC,
    CASE WHEN $3::text = 'title' AND $4::boolean THEN t.title END DESC,
    CASE WHEN $3::text = 'completed_at' THEN t.completed_at IS NULL END,
    CASE WHEN $3::text = 'completed_at' AND NOT $4::boolean THEN t.completed_at END ASC,
    CASE WHEN $3::text = 'completed_at' AND $4::boolean THEN t.completed_at END DESC,
    CASE WHEN NOT $4::boolean THEN t.id END ASC,
    CASE WHEN $4::boolean THEN t.id END DESC
LIMIT $5 OFFSET $6`

	// Inserts nothing, and so returns no row, unless the project is live and
	// the caller can see it. Only columns gray_app may insert are named; the
	// author is the current user, as the tasks_insert policy also requires.
	createTaskSQL = `INSERT INTO gray.tasks (project_id, title, description, priority, due_date, due_time,
    ready_date, ready_lead_days, rrule, repeat_mode, overdue_mode, completed_at, created_by)
SELECT p.id, $2::text, $3::text, $4::smallint, $5::date, $6::time, $7::date, $8::integer,
       $9::text, $10::text, $11::text, $12::timestamptz, gray.current_user_id()
FROM gray.projects p WHERE p.id = $1 AND p.deleted_at IS NULL
RETURNING id`

	// The editable fields of a live task, locked until the transaction ends.
	lockTaskSQL = `SELECT t.title, t.description, t.priority, t.due_date, t.due_time, t.ready_date,
    t.ready_lead_days, t.rrule, t.repeat_mode, t.overdue_mode
FROM gray.tasks t
WHERE t.id = $1 AND ` + taskIsLive + `
FOR UPDATE OF t`

	// Sets every editable field, each from a parameter; the caller merges a
	// patch with the row it locked.
	updateTaskSQL = `UPDATE gray.tasks AS t SET
    title = $2::text, description = $3::text, priority = $4::smallint, due_date = $5::date,
    due_time = $6::time, ready_date = $7::date, ready_lead_days = $8::integer, rrule = $9::text,
    repeat_mode = $10::text, overdue_mode = $11::text
WHERE t.id = $1 AND ` + taskIsLive

	deleteTaskSQL = `UPDATE gray.tasks AS t SET deleted_at = now()
WHERE t.id = $1 AND ` + taskIsLive

	// The live labels of project $2 among $1, locked against a concurrent
	// delete or edit until the transaction ends. A delete that wins the race
	// makes the row fail deleted_at IS NULL when it is checked again after
	// the wait.
	lockLabelsSQL = `SELECT l.id FROM gray.labels l
WHERE l.id = ANY($1::uuid[]) AND l.project_id = $2 AND l.deleted_at IS NULL
FOR SHARE OF l`

	attachLabelsSQL = `INSERT INTO gray.task_labels (task_id, label_id, project_id)
SELECT $1, l, $2 FROM unnest($3::uuid[]) AS l`

	// The tasks whose hex id starts with $1, deleted ones included: each
	// one's short id, its title while it is live, and how many match in
	// all, up to 11 of them.
	resolveTaskSQL = `WITH ` + shortIDs + `
SELECT s.id, s.short_id, c.id IS NOT NULL AS live, c.title, count(*) OVER () AS matches
FROM short_ids s LEFT JOIN gray.tasks_computed c ON c.id = s.id
WHERE starts_with(s.hex, $1::text)
ORDER BY s.hex
LIMIT 11`

	nowSQL = `SELECT now()`
)

// taskSortKeys are the sort keys of a task list, sorted. "due_date" is the
// displayed due date.
var taskSortKeys = []string{"completed_at", "created_at", "due_date", "priority", "title", "updated_at"}

// CheckTaskSort returns an *UnknownSortError unless page's sort key is one
// a task list has, or empty for the default order.
func CheckTaskSort(page Page) error {
	if page.Sort == "" || slices.Contains(taskSortKeys, page.Sort) {
		return nil
	}
	return &UnknownSortError{Keys: slices.Clone(taskSortKeys)}
}

func scanTask(row pgx.Row, t *wire.Task) error {
	err := row.Scan(&t.ID, &t.ShortID, &t.ProjectID, &t.ProjectName, &t.Title, &t.Description, &t.Priority,
		&t.DueDate, &t.DisplayDueDate, &t.DueTime, &t.ReadyDate, &t.ReadyLeadDays, &t.RRule, &t.RepeatMode,
		&t.OverdueMode, &t.CompletedAt, &t.Labels, &t.LabelIDs, &t.IsOverdue, &t.IsReady, &t.IsRecurring,
		&t.IsExpired, &t.ParentTaskID, &t.AssigneeID, &t.Position, &t.CreatedBy, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return err
	}
	utc(&t.CreatedAt, &t.UpdatedAt)
	if t.CompletedAt != nil {
		utc(t.CompletedAt)
	}
	if t.Labels == nil {
		t.Labels = []string{}
	}
	if t.LabelIDs == nil {
		t.LabelIDs = []uuid.UUID{}
	}
	return nil
}

// GetTask reads a live task of a live project.
func GetTask(ctx context.Context, tx pgx.Tx, id uuid.UUID) (wire.Task, error) {
	var t wire.Task
	err := noRow(scanTask(tx.QueryRow(ctx, getTaskSQL, id), &t))
	return t, wrap("read a task", err)
}

// ListTasks lists the live tasks among ids, of project projectID when it is
// not nil, ordered and paged by page. The caller has checked that the
// project is live and visible (CheckProject); a task of another project is
// simply left out. Sort keys are those of CheckTaskSort.
func ListTasks(ctx context.Context, tx pgx.Tx, ids []uuid.UUID, projectID *uuid.UUID, page Page) ([]wire.Task, error) {
	if err := CheckTaskSort(page); err != nil {
		return nil, wrap("list tasks", err)
	}
	if ids == nil {
		ids = []uuid.UUID{}
	}
	rows, err := tx.Query(ctx, listTasksSQL, ids, projectID, page.Sort, page.Desc, page.Limit, page.Offset)
	if err != nil {
		return nil, wrap("list tasks", err)
	}
	list, err := collect(rows, scanTask)
	return list, wrap("list tasks", err)
}

// CheckProject answers ErrNotFound unless the project is live and the
// caller is a member of it.
func CheckProject(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	return checkProject(ctx, tx, id)
}

// TaskFields are the fields of a task that a request sets, as they are to
// be stored: the caller has validated them and applied the defaults.
type TaskFields struct {
	Title         string
	Description   *string
	Priority      int
	DueDate       *wire.Date
	DueTime       *wire.TimeOfDay
	ReadyDate     *wire.Date
	ReadyLeadDays *int
	RRule         *string
	RepeatMode    *string
	OverdueMode   string
}

// CreateTask inserts a task with fields f, by the current user, in a live
// project the caller can see, and returns its id; any other project is
// ErrNotFound. completedAt, when not nil, marks it already completed.
func CreateTask(ctx context.Context, tx pgx.Tx, projectID uuid.UUID, f TaskFields, completedAt *time.Time) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, createTaskSQL, projectID, f.Title, f.Description, f.Priority, f.DueDate,
		f.DueTime, f.ReadyDate, f.ReadyLeadDays, f.RRule, f.RepeatMode, f.OverdueMode, completedAt).Scan(&id)
	return id, wrap("create a task", noRow(err))
}

// LockTask reads the editable fields of a live task of a live project and
// locks its row until the transaction ends.
func LockTask(ctx context.Context, tx pgx.Tx, id uuid.UUID) (TaskFields, error) {
	var f TaskFields
	err := tx.QueryRow(ctx, lockTaskSQL, id).Scan(&f.Title, &f.Description, &f.Priority, &f.DueDate,
		&f.DueTime, &f.ReadyDate, &f.ReadyLeadDays, &f.RRule, &f.RepeatMode, &f.OverdueMode)
	return f, wrap("lock a task", noRow(err))
}

// UpdateTask sets every editable field of a live task of a live project to
// f's.
func UpdateTask(ctx context.Context, tx pgx.Tx, id uuid.UUID, f TaskFields) error {
	tag, err := tx.Exec(ctx, updateTaskSQL, id, f.Title, f.Description, f.Priority, f.DueDate, f.DueTime,
		f.ReadyDate, f.ReadyLeadDays, f.RRule, f.RepeatMode, f.OverdueMode)
	if err != nil {
		return wrap("update a task", err)
	}
	return wrap("update a task", affected(tag.RowsAffected()))
}

// DeleteTask soft-deletes a live task of a live project, and nothing else.
func DeleteTask(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	tag, err := tx.Exec(ctx, deleteTaskSQL, id)
	if err != nil {
		return wrap("delete a task", err)
	}
	return wrap("delete a task", affected(tag.RowsAffected()))
}

// ErrLabelNotInProject is AttachLabels' answer when a label is not a live
// label of the task's project that the caller can see.
var ErrLabelNotInProject = errors.New("store: a label is not a live label of the task's project")

// AttachLabels puts labelIDs, which hold no id twice, on a task just
// created in projectID. Every label must be a live label of that project;
// otherwise it is ErrLabelNotInProject and nothing is attached. The labels
// are locked first, so a label deleted at the same moment is either seen
// deleted here or deleted after this transaction, when deleting it also
// takes it off this task.
func AttachLabels(ctx context.Context, tx pgx.Tx, taskID, projectID uuid.UUID, labelIDs []uuid.UUID) error {
	if len(labelIDs) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, lockLabelsSQL, labelIDs, projectID)
	if err != nil {
		return wrap("lock a task's labels", err)
	}
	found, err := collect(rows, func(row pgx.Row, id *uuid.UUID) error { return row.Scan(id) })
	if err != nil {
		return wrap("lock a task's labels", err)
	}
	if len(found) != len(labelIDs) {
		return ErrLabelNotInProject
	}
	if _, err := tx.Exec(ctx, attachLabelsSQL, taskID, projectID, labelIDs); err != nil {
		return wrap("attach a task's labels", err)
	}
	return nil
}

// Now is the database's clock: the start of the transaction.
func Now(ctx context.Context, tx pgx.Tx) (time.Time, error) {
	var now time.Time
	if err := tx.QueryRow(ctx, nowSQL).Scan(&now); err != nil {
		return time.Time{}, wrap("read the clock", err)
	}
	return now.UTC(), nil
}

// ErrTaskDeleted is ResolveTask's answer for a reference that matches one
// task, which is deleted or in a deleted project.
var ErrTaskDeleted = errors.New("store: the task was deleted")

// TaskMatch is a task a reference matched: its short id, and its title, nil
// when the task is deleted.
type TaskMatch struct {
	ShortID string
	Title   *string
}

// AmbiguousTaskError is ResolveTask's answer for a reference that matches
// more than one task: how many, and the first ten in id order.
type AmbiguousTaskError struct {
	Matches    int
	Candidates []TaskMatch
}

func (e *AmbiguousTaskError) Error() string {
	return "store: the reference matches more than one task"
}

// IsTaskPrefix reports whether s can be a prefix of a task's id as
// ResolveTask takes it: 4 to 32 lower-case hex digits.
func IsTaskPrefix(s string) bool {
	if len(s) < 4 || len(s) > 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// ResolveTask finds the task whose id, as 32 lower-case hex digits, starts
// with prefix, among every task the caller can see, deleted ones included.
// No match, or a prefix that IsTaskPrefix refuses, is ErrNotFound; one live
// match is its id; one deleted match is ErrTaskDeleted; more than one is an
// *AmbiguousTaskError.
func ResolveTask(ctx context.Context, tx pgx.Tx, prefix string) (uuid.UUID, error) {
	if !IsTaskPrefix(prefix) {
		return uuid.Nil, wrap("resolve a task", ErrNotFound)
	}
	rows, err := tx.Query(ctx, resolveTaskSQL, prefix)
	if err != nil {
		return uuid.Nil, wrap("resolve a task", err)
	}
	type match struct {
		id      uuid.UUID
		short   string
		live    bool
		title   *string
		matches int
	}
	list, err := collect(rows, func(row pgx.Row, m *match) error {
		return row.Scan(&m.id, &m.short, &m.live, &m.title, &m.matches)
	})
	switch {
	case err != nil:
		return uuid.Nil, wrap("resolve a task", err)
	case len(list) == 0:
		return uuid.Nil, wrap("resolve a task", ErrNotFound)
	case len(list) == 1 && list[0].live:
		return list[0].id, nil
	case len(list) == 1:
		return uuid.Nil, wrap("resolve a task", ErrTaskDeleted)
	}
	amb := &AmbiguousTaskError{Matches: list[0].matches}
	for _, m := range list[:min(len(list), 10)] {
		c := TaskMatch{ShortID: m.short}
		if m.live {
			c.Title = m.title
		}
		amb.Candidates = append(amb.Candidates, c)
	}
	return uuid.Nil, amb
}

// overdueToRollSQL selects up to $3 of the caller's tasks that roll-forward
// may move (design section 8.4): live, in a live project, not completed,
// bump_next with a rule, and due before $1, the caller's today. They come in
// due date and id order, after the key ($2, $4) when $2 is not NULL, so a
// caller can page through them.
//
// A task whose rule has ended, its UNTIL date before today, can never move
// again, and the design leaves it as it is; so it is left out here, rather
// than read and searched again on every roll, where enough of them, due
// first, would keep every other task from rolling. A rule's UNTIL is its
// only part written UNTIL=YYYYMMDD, with an optional time after it, so the
// eight digits compare with today's as text, which cannot fail on a rule
// written by other means.
//
// Nothing is locked here: RollForward locks only the rows it moves.
const overdueToRollSQL = `SELECT t.id, t.rrule, t.due_date
FROM gray.tasks t
WHERE ` + taskIsLive + `
  AND t.completed_at IS NULL AND t.overdue_mode = 'bump_next' AND t.rrule IS NOT NULL
  AND t.due_date < $1::date
  AND coalesce(substring(t.rrule FROM 'UNTIL=([0-9]{8})') >= to_char($1::date, 'YYYYMMDD'), true)
  AND ($2::date IS NULL OR (t.due_date, t.id) > ($2::date, $4::uuid))
ORDER BY t.due_date, t.id
LIMIT $3`

// OverdueTask is a task roll-forward may move: its id, rule and due date.
type OverdueTask struct {
	ID      uuid.UUID
	RRule   string
	DueDate wire.Date
}

// OverdueToRoll returns up to limit of the caller's overdue bump_next
// tasks, due before today, whose rule has not ended, in due date and id
// order, without locking them. after, when not nil, is the last task of the
// previous page: only tasks after it come back.
func OverdueToRoll(ctx context.Context, tx pgx.Tx, today wire.Date, after *OverdueTask, limit int) ([]OverdueTask, error) {
	var afterDue *wire.Date
	afterID := uuid.Nil
	if after != nil {
		afterDue, afterID = &after.DueDate, after.ID
	}
	rows, err := tx.Query(ctx, overdueToRollSQL, today, afterDue, limit, afterID)
	if err != nil {
		return nil, wrap("find overdue tasks", err)
	}
	list, err := collect(rows, func(row pgx.Row, o *OverdueTask) error {
		return row.Scan(&o.ID, &o.RRule, &o.DueDate)
	})
	return list, wrap("find overdue tasks", err)
}
