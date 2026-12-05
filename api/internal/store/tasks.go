package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/eswan18/gray/api/wire"
)

// A task is read through gray.tasks_computed, which holds exactly the live
// tasks of live projects that the caller can see, with the computed columns.
// Two kinds of statement use gray.tasks itself: the writes, and the reads
// that must lock a row or see deleted ones (an edit's or a task action's FOR
// UPDATE, the roll-forward's FOR UPDATE SKIP LOCKED, and the short ids and
// references, which count deleted tasks so that a deleted task's prefix is
// never reused). Each of those says which rows it means: live ones, in a live
// project, unless it is about deleted ones.

// A task's short id is the shortest prefix of its id, as 32 hex digits, at
// least 4 digits long, that no other task the caller can see shares,
// deleted tasks and tasks of deleted projects included; and a reference is
// resolved among the same tasks. They are the tasks of the projects the
// caller is a live member of: exactly the rows the tasks_select policy,
// project_id = ANY ((SELECT gray.member_project_ids())::uuid[]), lets the
// caller read (migration 0011).
//
// Both are found at a cost that depends on the caller's own tasks alone,
// never on other users': each reads gray.tasks one of the caller's
// projects at a time, through the index on (project_id, id) (migration
// 0009), and row-level security still applies to every row read. A get
// and a resolve find a task's neighbours by shortID's probes, whose row
// comparisons only that index can serve; a list finds its page's by one
// window over the caller's tasks (listTasksSQL), which reaches the index
// because every transaction turns sequential scans off. Reading gray.tasks
// whole, or along its primary key, would also read other users' tasks,
// only for the policy to drop them; and a short id taken from neighbours
// in the whole table would depend on, and so reveal something of, other
// users' task ids.

// myProjects is a WITH item: the projects whose tasks the caller can see,
// those with a live membership of the caller's. The policy on
// project_members shows the caller those rows, and the index on user_id
// finds them.
const myProjects = `my_projects AS MATERIALIZED (
    SELECT pm.project_id FROM gray.project_members pm
    WHERE pm.user_id = gray.current_user_id() AND pm.deleted_at IS NULL
)`

// shortID is a LATERAL subquery, aliased s, whose one column, short_id, is
// the short id of the task whose id is t.id, a task the caller can see. A
// statement that uses it has myProjects.
//
// In the tasks sorted by id, which sorts their hex the same way, the prefix
// a task shares with any other is longest with a neighbour, so the short id
// is one digit longer than the longest prefix it shares with either
// neighbour. A neighbour is the nearest id below (prev) or above (next)
// among the tasks of all the caller's projects: in each project, one
// descent of the index, and then the nearest of those. The shared prefix is
// found by XOR: the position of the first 1 bit of a # b, less one, is the
// number of leading bits the two share, and every 4 of those is a hex
// digit. A task with no neighbour on one side counts 0 there, which
// greatest ignores as NULL.
//
// Each bound on the id is written as a row comparison with the project, a
// condition only the (project_id, id) index can serve. Written as x.id <
// t.id, the primary key could serve it too, and Postgres, which cannot know
// how few of the table's rows are the caller's, may choose it and read
// backwards through other users' tasks until it meets one of the project's.
// Each project's ORDER BY ... LIMIT 1 keeps Postgres from flattening the
// subquery into a join, which it could plan as a scan of the table.
const shortID = `LATERAL (
    SELECT left(n.hex, greatest(4,
               (strpos((('x' || n.hex)::bit(128) # ('x' || n.prev)::bit(128))::text, '1') - 1) / 4 + 1,
               (strpos((('x' || n.hex)::bit(128) # ('x' || n.next)::bit(128))::text, '1') - 1) / 4 + 1
           )) AS short_id
    FROM (
        SELECT replace(t.id::text, '-', '') AS hex,
               replace((
                   SELECT b.id FROM my_projects m CROSS JOIN LATERAL (
                       SELECT x.id FROM gray.tasks x
                       WHERE x.project_id = m.project_id AND (x.project_id, x.id) < (m.project_id, t.id)
                       ORDER BY x.project_id DESC, x.id DESC LIMIT 1
                   ) b
                   ORDER BY b.id DESC LIMIT 1
               )::text, '-', '') AS prev,
               replace((
                   SELECT a.id FROM my_projects m CROSS JOIN LATERAL (
                       SELECT x.id FROM gray.tasks x
                       WHERE x.project_id = m.project_id AND (x.project_id, x.id) > (m.project_id, t.id)
                       ORDER BY x.project_id, x.id LIMIT 1
                   ) a
                   ORDER BY a.id LIMIT 1
               )::text, '-', '') AS next
    ) n
) s`

// taskColumns are wire.Task's columns, from gray.tasks_computed aliased t
// and shortID's s.
const taskColumns = `t.id, s.short_id, t.project_id, t.project_name, t.title, t.description, t.priority,
    t.due_date, t.display_due_date, t.due_time, t.ready_date, t.ready_lead_days, t.rrule, t.repeat_mode,
    t.overdue_mode, t.completed_at, t.labels, t.label_ids, t.is_overdue, t.is_ready, t.is_recurring,
    t.is_expired, t.parent_task_id, t.assignee_id, t.position, t.created_by, t.created_at, t.updated_at`

// taskIsLive is true when the task aliased t and its project are live.
const taskIsLive = `t.deleted_at IS NULL
  AND EXISTS (SELECT 1 FROM gray.projects p WHERE p.id = t.project_id AND p.deleted_at IS NULL)`

// taskListOrder orders a task list, over gray.tasks_computed's columns
// aliased t, by the key $3 names, descending when $4. It is constant, and
// each sort key's terms are NULL, and so change nothing, unless $3 names
// that key. The empty key is the default order: displayed due date with
// undated tasks last, then due time with a date's untimed tasks after its
// timed ones, then priority, then creation. Due and completion dates sort
// undated tasks last in either direction, and due times sort untimed tasks
// last in either direction. The id is always the last term. The key
// due_date sorts by the displayed due date, display_due_date, on purpose:
// it is the date the user sees, and the one api.tasks calls due_date. Both
// keys then sort by due_time, which a bumped task keeps on the date it is
// shown on, so that a task is ordered as it is shown.
const taskListOrder = `
    CASE WHEN $3::text IN ('', 'due_date') THEN t.display_due_date IS NULL END,
    CASE WHEN $3::text IN ('', 'due_date') AND NOT $4::boolean THEN t.display_due_date END ASC,
    CASE WHEN $3::text IN ('', 'due_date') AND $4::boolean THEN t.display_due_date END DESC,
    CASE WHEN $3::text IN ('', 'due_date') THEN t.due_time IS NULL END,
    CASE WHEN $3::text IN ('', 'due_date') AND NOT $4::boolean THEN t.due_time END ASC,
    CASE WHEN $3::text IN ('', 'due_date') AND $4::boolean THEN t.due_time END DESC,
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
    CASE WHEN $4::boolean THEN t.id END DESC`

// pageShortIDs is a WITH item, sid: the short id of each task whose id is
// in the WITH item page, by one window over the caller's tasks (see
// listTasksSQL's comment). A statement that uses it has myProjects and a
// page with a column id.
const pageShortIDs = `sid AS MATERIALIZED (
    SELECT n.id, left(n.hex, greatest(4,
               (strpos((('x' || n.hex)::bit(128) # ('x' || n.prev)::bit(128))::text, '1') - 1) / 4 + 1,
               (strpos((('x' || n.hex)::bit(128) # ('x' || n.next)::bit(128))::text, '1') - 1) / 4 + 1
           )) AS short_id
    FROM (
        SELECT w.id, replace(w.id::text, '-', '') AS hex,
               replace(w.prev::text, '-', '') AS prev, replace(w.next::text, '-', '') AS next
        FROM (
            SELECT x.id, lag(x.id) OVER o AS prev, lead(x.id) OVER o AS next
            FROM my_projects m CROSS JOIN LATERAL (
                SELECT x.id FROM gray.tasks x WHERE x.project_id = m.project_id OFFSET 0
            ) x
            WINDOW o AS (ORDER BY x.id)
        ) w
        WHERE w.id = ANY (ARRAY(SELECT id FROM page))
    ) n
)`

// listPage is a WITH item, page: the ids and sort keys of the tasks among
// $1 that are in project $2, or in any project when $2 is NULL, in
// taskListOrder, paged by $5 and $6. It names no label column of
// gray.tasks_computed, so the view builds none for it.
const listPage = `page AS MATERIALIZED (
    SELECT t.id, t.display_due_date, t.due_time, t.priority, t.created_at, t.updated_at, t.title, t.completed_at
    FROM gray.tasks_computed t
    WHERE t.id = ANY($1::uuid[]) AND ($2::uuid IS NULL OR t.project_id = $2::uuid)
    ORDER BY ` + taskListOrder + `
    LIMIT $5 OFFSET $6
)`

const (
	getTaskSQL = `WITH ` + myProjects + `
SELECT ` + taskColumns + `
FROM gray.tasks_computed t CROSS JOIN ` + shortID + `
WHERE t.id = $1`

	// The tasks of listPage's page, in taskListOrder, each read by id from
	// gray.tasks_computed, so that a task's labels and label ids are built
	// for the page alone, not for every match (membership design, D7). The
	// page and the lookups run in one statement, so they share one snapshot
	// and one now(); the final ORDER BY repeats the page's, which ends in
	// the id and so is total.
	//
	// The short ids come from one pass of a window over the caller's tasks,
	// deleted ones and those of deleted projects included, read one of the
	// caller's projects at a time: lag and lead in id order are each task's
	// neighbours, the ones shortID's probes find, and the formula is
	// shortID's. The window has no PARTITION BY, so the filter to the page's
	// ids cannot be pushed below it. Both CTEs are MATERIALIZED and the
	// window is filtered by an array of the page's ids, so that no estimate
	// can put the window inside a nested loop. It costs the caller's task
	// count once a list, where the probes cost two descents per project for
	// each row of the page (D8).
	//
	// The per-project read has no bound on the id: only the setting that
	// every transaction turns sequential scans off with (internal/db's
	// firstStatement) keeps Postgres reading each project through
	// (project_id, id) rather than scanning the whole table, which it did
	// for a caller with one project beside one user with many tasks in
	// another (membership design, 5.2). TestListReadsOnlyTheCallersTasks
	// holds it in that shape, with a control that scans without the
	// setting, and TestListMatchesTheOldList holds the rows to the list's
	// earlier statement.
	listTasksSQL = `WITH ` + myProjects + `,
` + listPage + `,
` + pageShortIDs + `
SELECT ` + taskColumns + `
FROM page p CROSS JOIN LATERAL (
    SELECT c.* FROM gray.tasks_computed c WHERE c.id = p.id LIMIT 1
) t LEFT JOIN LATERAL (
    SELECT sid.short_id FROM sid WHERE sid.id = t.id
) s ON true
ORDER BY ` + taskListOrder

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

	// Retires every live link of task $1 to a label not among $2, whether
	// that label is live or not.
	retireOtherLabelsSQL = `UPDATE gray.task_labels AS tl SET deleted_at = now()
WHERE tl.task_id = $1::uuid AND tl.deleted_at IS NULL AND NOT (tl.label_id = ANY($2::uuid[]))`

	// Links task $1, in project $2, to each label among $3 it has no live
	// link to. A link that was retired is never brought back: a new one is
	// made.
	addLabelsSQL = `INSERT INTO gray.task_labels (task_id, label_id, project_id)
SELECT $1::uuid, l, $2::uuid FROM unnest($3::uuid[]) AS l
WHERE NOT EXISTS (
    SELECT 1 FROM gray.task_labels tl WHERE tl.task_id = $1::uuid AND tl.label_id = l AND tl.deleted_at IS NULL
)`

	// Retires every live link of task $1, to a live label or not, and
	// returns the names of the live labels among them, in the order
	// gray.tasks_computed lists a task's labels. Each label is looked up by
	// its id, in a LATERAL sub-query that OFFSET 0 keeps from being
	// flattened into a join, as gray.tasks_computed's are (migration 0011,
	// step 7): as a join, Postgres may read gray.labels whole along its
	// primary key, every user's labels, in a merge join.
	removeTaskLabelsSQL = `WITH retired AS (
    UPDATE gray.task_labels AS tl SET deleted_at = now()
    WHERE tl.task_id = $1 AND tl.deleted_at IS NULL
    RETURNING tl.label_id
)
SELECT l.name FROM retired CROSS JOIN LATERAL (
    SELECT l.id, l.name FROM gray.labels l
    WHERE l.id = retired.label_id AND l.deleted_at IS NULL
    OFFSET 0
) l
ORDER BY l.name, l.id`

	// What the task actions read of a live task, locked until the
	// transaction ends. FOR UPDATE waits for any transaction that holds the
	// row and then returns the row as the newest committed version has it,
	// so an action always starts from the state the one before it left.
	lockTaskStateSQL = `SELECT t.project_id, t.due_date, t.rrule, t.repeat_mode, t.completed_at
FROM gray.tasks t
WHERE t.id = $1 AND ` + taskIsLive + `
FOR UPDATE OF t`

	markCompletedSQL = `UPDATE gray.tasks AS t SET completed_at = now()
WHERE t.id = $1 AND ` + taskIsLive

	markIncompleteSQL = `UPDATE gray.tasks AS t SET completed_at = NULL
WHERE t.id = $1 AND ` + taskIsLive

	setDueDateSQL = `UPDATE gray.tasks AS t SET due_date = $2::date
WHERE t.id = $1 AND ` + taskIsLive

	// Moves a live task to live project $2, which the caller must be able to
	// see. The foreign keys' ON UPDATE CASCADE carries the move to the task's
	// comments, events and task_labels rows; a live label link would make
	// the cascade fail, so the caller removes them first.
	moveTaskSQL = `UPDATE gray.tasks AS t SET project_id = $2::uuid
WHERE t.id = $1 AND ` + taskIsLive + `
  AND EXISTS (SELECT 1 FROM gray.projects d WHERE d.id = $2::uuid AND d.deleted_at IS NULL)`

	// The tasks the caller can see, deleted ones included, whose ids lie
	// between $1 and $2, the ids a prefix's padding gives (prefixRange):
	// the first 11 in id order, each with its short id and its title while
	// it is live, and how many there are in all.
	//
	// Each of the caller's projects is scanned for the range on its own, by
	// a row comparison only the (project_id, id) index can serve, as in
	// shortID: as a range of id alone, Postgres may choose the primary key
	// and read every user's tasks in the range. OFFSET 0 keeps it from
	// flattening the scan into a join, and the LIMIT 1 keeps it from
	// joining gray.tasks_computed whole, which it may plan as a scan of the
	// table, rather than looking up each of the 11.
	resolveTaskSQL = `WITH ` + myProjects + `,
matched AS (
    SELECT f.id, count(*) OVER () AS matches
    FROM my_projects m CROSS JOIN LATERAL (
        SELECT x.id FROM gray.tasks x
        WHERE x.project_id = m.project_id
          AND (x.project_id, x.id) >= (m.project_id, $1::uuid)
          AND (x.project_id, x.id) <= (m.project_id, $2::uuid)
        OFFSET 0
    ) f
    ORDER BY f.id
    LIMIT 11
)
SELECT t.id, s.short_id, c.id IS NOT NULL AS live, c.title, t.matches
FROM matched t CROSS JOIN ` + shortID + `
LEFT JOIN LATERAL (
    SELECT c.id, c.title FROM gray.tasks_computed c WHERE c.id = t.id LIMIT 1
) c ON true
ORDER BY t.id`

	nowSQL = `SELECT now()`
)

// taskSortKeys are the sort keys of a task list, sorted. "due_date" is the
// displayed due date, then the due time.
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
	if err := lockLabels(ctx, tx, projectID, labelIDs); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, attachLabelsSQL, taskID, projectID, labelIDs); err != nil {
		return wrap("attach a task's labels", err)
	}
	return nil
}

// lockLabels locks labelIDs, which hold no id twice, FOR SHARE until the
// transaction ends, and answers ErrLabelNotInProject unless every one is a
// live label of projectID that the caller can see. A label being deleted at
// the same moment is waited for: if the delete commits, the label is seen
// deleted here; if it comes after, it waits for this transaction and then
// takes the label off the task with its other links.
func lockLabels(ctx context.Context, tx pgx.Tx, projectID uuid.UUID, labelIDs []uuid.UUID) error {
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
	return nil
}

// SetTaskLabels makes labelIDs, which hold no id twice, exactly the live
// labels of a task in projectID whose row the caller has locked. Every
// label must be a live label of that project, locked first as AttachLabels
// locks them; otherwise it is ErrLabelNotInProject and nothing changes. A
// link to a label not in the set is retired, including one to a deleted
// label, which the view does not show; a link to a label in the set that is
// already live is kept as it is; and each other label gets a new link.
func SetTaskLabels(ctx context.Context, tx pgx.Tx, taskID, projectID uuid.UUID, labelIDs []uuid.UUID) error {
	if labelIDs == nil {
		// A nil slice is sent as NULL, and label_id = ANY(NULL) is never true.
		labelIDs = []uuid.UUID{}
	}
	if len(labelIDs) > 0 {
		if err := lockLabels(ctx, tx, projectID, labelIDs); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, retireOtherLabelsSQL, taskID, labelIDs); err != nil {
		return wrap("remove a task's labels", err)
	}
	if len(labelIDs) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, addLabelsSQL, taskID, projectID, labelIDs); err != nil {
		return wrap("add a task's labels", err)
	}
	return nil
}

// RemoveTaskLabels retires every live label link of a task, those to
// deleted labels included, and returns the names of the live labels it
// took off, as gray.tasks_computed orders them.
func RemoveTaskLabels(ctx context.Context, tx pgx.Tx, taskID uuid.UUID) ([]string, error) {
	rows, err := tx.Query(ctx, removeTaskLabelsSQL, taskID)
	if err != nil {
		return nil, wrap("remove a task's labels", err)
	}
	names, err := collect(rows, func(row pgx.Row, name *string) error { return row.Scan(name) })
	return names, wrap("remove a task's labels", err)
}

// TaskState is what the task actions need of a task: its project, due
// date, rule, repeat mode and completion.
type TaskState struct {
	ProjectID   uuid.UUID
	DueDate     *wire.Date
	RRule       *string
	RepeatMode  *string
	CompletedAt *time.Time
}

// LockTaskState reads a live task of a live project and locks its row until
// the transaction ends, waiting for any transaction that holds it first.
func LockTaskState(ctx context.Context, tx pgx.Tx, id uuid.UUID) (TaskState, error) {
	var s TaskState
	err := tx.QueryRow(ctx, lockTaskStateSQL, id).Scan(&s.ProjectID, &s.DueDate, &s.RRule, &s.RepeatMode, &s.CompletedAt)
	if err == nil && s.CompletedAt != nil {
		utc(s.CompletedAt)
	}
	return s, wrap("lock a task", noRow(err))
}

// MarkCompleted sets a live task's completed_at to the transaction's start.
func MarkCompleted(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	tag, err := tx.Exec(ctx, markCompletedSQL, id)
	return changedOne("complete a task", tag, err)
}

// MarkIncomplete clears a live task's completed_at.
func MarkIncomplete(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	tag, err := tx.Exec(ctx, markIncompleteSQL, id)
	return changedOne("reopen a task", tag, err)
}

// SetDueDate sets a live task's due date.
func SetDueDate(ctx context.Context, tx pgx.Tx, id uuid.UUID, due wire.Date) error {
	tag, err := tx.Exec(ctx, setDueDateSQL, id, due)
	return changedOne("move a task's due date", tag, err)
}

// MoveTask moves a live task to projectID, a live project the caller can
// see; any other project is ErrNotFound. The task must have no live label
// link (RemoveTaskLabels), or the move fails on the label check.
func MoveTask(ctx context.Context, tx pgx.Tx, id, projectID uuid.UUID) error {
	tag, err := tx.Exec(ctx, moveTaskSQL, id, projectID)
	return changedOne("move a task", tag, err)
}

// changedOne is the error of a write that must change a row: err, or
// ErrNotFound when it changed none.
func changedOne(what string, tag pgconn.CommandTag, err error) error {
	if err != nil {
		return wrap(what, err)
	}
	return wrap(what, affected(tag.RowsAffected()))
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

// prefixRange is the range of ids whose 32 hex digits start with prefix,
// which IsTaskPrefix accepts: from the prefix padded with zeros to the
// prefix padded with fs, both included.
func prefixRange(prefix string) (lo, hi uuid.UUID, err error) {
	const zeros, fs = "00000000000000000000000000000000", "ffffffffffffffffffffffffffffffff"
	if lo, err = uuid.Parse(prefix + zeros[len(prefix):]); err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	if hi, err = uuid.Parse(prefix + fs[len(prefix):]); err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	return lo, hi, nil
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
	lo, hi, err := prefixRange(prefix)
	if err != nil {
		return uuid.Nil, wrap("resolve a task", err)
	}
	rows, err := tx.Query(ctx, resolveTaskSQL, lo, hi)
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
// bump_next with a rule, and due before $1, the caller's today. They come
// most recently due first, then in id order, after the key ($2, $4) when $2
// is not NULL, so a caller can page through them. Most recent first, so that
// tasks overdue the longest, whose searches are the longest, come last and
// cannot use up a roll's budget before the others move.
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
  AND ($2::date IS NULL OR t.due_date < $2::date OR (t.due_date = $2::date AND t.id > $4::uuid))
ORDER BY t.due_date DESC, t.id
LIMIT $3`

// OverdueTask is a task roll-forward may move: its id, rule and due date.
type OverdueTask struct {
	ID      uuid.UUID
	RRule   string
	DueDate wire.Date
}

// OverdueToRoll returns up to limit of the caller's overdue bump_next
// tasks, due before today, whose rule has not ended, most recently due
// first and then by id, without locking them. after, when not nil, is the last task of the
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

// A title search (GET /api/v1/tasks?q=) finds tasks by a text their title
// contains. The text never becomes SQL: it is escaped into a LIKE pattern
// (likeContains) and always sent as a bound parameter.

// taskIDsWithTitleSQL is the ids of the tasks api.tasks shows (live, in a
// live project, not expired: gray.tasks_computed less the expired) whose
// title matches $1, a LIKE pattern with \ as its escape, ignoring case
// under the database's collation; at most $2 of them. A row's cost is
// bounded by the title's 500 characters and the pattern's 100.
const taskIDsWithTitleSQL = `SELECT t.id FROM gray.tasks_computed t
WHERE NOT t.is_expired AND t.title ILIKE $1::text ESCAPE '\'
LIMIT $2`

// ErrTooManyTitleMatches is a title search's answer when more tasks match
// than a list takes ids for, MaxFilterMatches, the filter's own cap.
var ErrTooManyTitleMatches = errors.New("store: more tasks match the title than a list takes")

// likeEscaper escapes LIKE's two wildcards and its escape character, in one
// pass, so an escape it adds is never escaped again.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// likeContains is a LIKE pattern, with \ as its escape, that matches any
// text containing s.
func likeContains(s string) string { return "%" + likeEscaper.Replace(s) + "%" }

// TaskIDsWithTitle returns the ids of the tasks whose title contains q,
// ignoring case (taskIDsWithTitleSQL), or ErrTooManyTitleMatches.
func TaskIDsWithTitle(ctx context.Context, tx pgx.Tx, q string) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, taskIDsWithTitleSQL, likeContains(q), MaxFilterMatches+1)
	if err != nil {
		return nil, wrap("find tasks by title", err)
	}
	ids, err := collect(rows, func(row pgx.Row, id *uuid.UUID) error { return row.Scan(id) })
	if err != nil {
		return nil, wrap("find tasks by title", err)
	}
	if len(ids) > MaxFilterMatches {
		return nil, ErrTooManyTitleMatches
	}
	return ids, nil
}
