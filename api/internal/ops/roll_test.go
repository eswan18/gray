package ops_test

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/wire"
)

// event is a task_events row, read as the owner. OccurrenceDate is "" for
// an event with none.
type event struct {
	Kind           string
	OccurrenceDate string
	ActorID        uuid.UUID
}

// events are the task's events, oldest first.
func (e *env) events(taskID uuid.UUID) []event {
	e.t.Helper()
	rows, err := e.tdb.Owner.Query(e.ctx, `
		SELECT kind, coalesce(occurrence_date::text, ''), actor_id FROM gray.task_events
		WHERE task_id = $1 ORDER BY occurred_at, id`, taskID)
	require.NoError(e.t, err)
	defer rows.Close()
	var out []event
	for rows.Next() {
		var ev event
		require.NoError(e.t, rows.Scan(&ev.Kind, &ev.OccurrenceDate, &ev.ActorID))
		out = append(out, ev)
	}
	require.NoError(e.t, rows.Err())
	return out
}

// dueDate reads a task's stored due date as the owner.
func (e *env) dueDate(taskID uuid.UUID) string {
	e.t.Helper()
	var d string
	require.NoError(e.t, e.tdb.Owner.QueryRow(e.ctx, `SELECT due_date::text FROM gray.tasks WHERE id = $1`, taskID).Scan(&d))
	return d
}

func until(d wire.Date) string { return strings.ReplaceAll(d.String(), "-", "") }

// seedBumpNext inserts a bump_next task in user's personal project as the
// owner, which may store what the server would refuse, and returns it as
// user reads it.
func (e *env) seedBumpNext(user uuid.UUID, title string, due wire.Date, rule string) wire.Task {
	e.t.Helper()
	var id uuid.UUID
	require.NoError(e.t, e.tdb.Owner.QueryRow(e.ctx, `
		INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by, due_date, rrule, repeat_mode)
		VALUES ($1, $2, 'bump_next', $3, $4::date, $5, 'schedule') RETURNING id`,
		e.personal(user), title, user, due.String(), rule).Scan(&id))
	var task wire.Task
	e.asUser(user, func(tx pgx.Tx) error {
		var err error
		task, err = store.GetTask(e.ctx, tx, id)
		return err
	})
	return task
}

func TestRollOverdue(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	threeWeeks := addDays(t, today, -21)
	twentyDays := addDays(t, today, -20)
	bump := func(title string, due wire.Date, rule string) wire.Task {
		return e.mustCreate(e.a, wire.TaskCreate{Title: title, DueDate: &due, RRule: &rule, OverdueMode: strp("bump_next")})
	}
	weekly := bump("weekly", threeWeeks, "FREQ=WEEKLY")
	offset := bump("offset", twentyDays, "FREQ=WEEKLY")

	// Left alone: a stay task, a task past its UNTIL, a completed one, a
	// deleted one, one in a deleted project, one not yet due, and B's.
	stay := e.mustCreate(e.a, wire.TaskCreate{Title: "stay", DueDate: &threeWeeks, RRule: strp("FREQ=WEEKLY"), OverdueMode: strp("stay")})
	// The server now refuses a bump_next task whose rule has ended before
	// today, so this one, as an older server allowed, is seeded as the owner.
	ended := e.seedBumpNext(e.a, "ended", threeWeeks, "FREQ=WEEKLY;UNTIL="+until(addDays(t, threeWeeks, 7)))
	done := time.Now().Add(-time.Hour)
	completed := e.mustCreate(e.a, wire.TaskCreate{Title: "completed", DueDate: &threeWeeks, RRule: strp("FREQ=WEEKLY"),
		OverdueMode: strp("bump_next"), CompletedAt: &done})
	deleted := bump("deleted", threeWeeks, "FREQ=WEEKLY")
	require.NoError(t, errOf(e.ops.DeleteTask(e.ctx, e.a, deleted.ID.String())))
	gone := e.newProject(e.a, "Gone")
	inGone := e.mustCreate(e.a, wire.TaskCreate{Title: "in gone", ProjectID: &gone, DueDate: &threeWeeks,
		RRule: strp("FREQ=WEEKLY"), OverdueMode: strp("bump_next")})
	require.NoError(t, errOf(e.ops.DeleteProject(e.ctx, e.a, gone)))
	future := bump("future", addDays(t, today, 3), "FREQ=WEEKLY")
	bTask := e.mustCreate(e.b, wire.TaskCreate{Title: "B's", DueDate: &threeWeeks, RRule: strp("FREQ=WEEKLY"), OverdueMode: strp("bump_next")})

	n, err := e.ops.RollOverdue(e.ctx, e.a)
	require.NoError(t, err)
	assert.Equal(t, 2, n)

	assert.Equal(t, today.String(), e.dueDate(weekly.ID))
	assert.Equal(t, []event{{"skipped", threeWeeks.String(), e.a}}, e.events(weekly.ID))
	assert.Equal(t, addDays(t, today, 1).String(), e.dueDate(offset.ID))
	assert.Equal(t, []event{{"skipped", twentyDays.String(), e.a}}, e.events(offset.ID))
	for _, task := range []wire.Task{stay, ended, completed, deleted, inGone, future, bTask} {
		assert.Equal(t, task.DueDate.String(), e.dueDate(task.ID), task.Title)
		assert.Empty(t, e.events(task.ID), task.Title)
	}

	// Again: nothing to do.
	n, err = e.ops.RollOverdue(e.ctx, e.a)
	require.NoError(t, err)
	assert.Zero(t, n)
	assert.Len(t, e.events(weekly.ID), 1)

	// The rolled task reads as due today and not overdue.
	got, err := e.ops.GetTask(e.ctx, e.a, weekly.ID.String())
	require.NoError(t, err)
	assert.Equal(t, today, *got.DueDate)
	assert.False(t, got.IsOverdue)
}

func TestListAndGetRollFirst(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	due := addDays(t, today, -3)
	rule := "FREQ=DAILY"
	a := e.mustCreate(e.a, wire.TaskCreate{Title: "a", DueDate: &due, RRule: &rule, OverdueMode: strp("bump_next")})
	b := e.mustCreate(e.a, wire.TaskCreate{Title: "b", DueDate: &due, RRule: &rule, OverdueMode: strp("bump_next")})

	list := e.list(e.a, wire.TaskListParams{Where: strp("title = 'a'")})
	require.Len(t, list, 1)
	assert.Equal(t, today, *list[0].DueDate)
	// The list rolled every task, not only those its filter matches.
	assert.Equal(t, today.String(), e.dueDate(b.ID))
	assert.Len(t, e.events(a.ID), 1)
	assert.Len(t, e.events(b.ID), 1)

	c := e.mustCreate(e.a, wire.TaskCreate{Title: "c", DueDate: &due, RRule: &rule, OverdueMode: strp("bump_next")})
	got, err := e.ops.GetTask(e.ctx, e.a, c.ShortID)
	require.NoError(t, err)
	assert.Equal(t, today, *got.DueDate)
	assert.Len(t, e.events(c.ID), 1)
}

// A rule the server would refuse today, written by other means, is left
// alone and does not stop the list.
func TestRollSkipsAnUnreadableRule(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	_, err := e.tdb.Owner.Exec(e.ctx, `
		INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by, due_date, rrule, repeat_mode)
		VALUES ($1, 'bad', 'bump_next', $2, $3::date - 5, 'FREQ=HOURLY', 'schedule')`, e.personal(e.a), e.a, today.String())
	require.NoError(t, err)
	n, err := e.ops.RollOverdue(e.ctx, e.a)
	require.NoError(t, err)
	assert.Zero(t, n)
	list := e.list(e.a, wire.TaskListParams{Where: strp("true")})
	require.Len(t, list, 1)
	assert.Equal(t, addDays(t, today, -5), *list[0].DueDate)
}

func TestRollIsSafeConcurrently(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	// Every task must move, whichever roll moves it: the time budget, which
	// a slow machine can run out of, is not what this tests.
	ops.UnlimitedRollTime(e.ops)
	project := e.personal(e.a)
	// B shares A's project, so A's and B's lists both roll its tasks, each
	// holding its own turn of the filter limiter.
	e.addMember(project, e.b)
	today := e.today(e.a)
	_, err := e.tdb.Owner.Exec(e.ctx, `
		INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by, due_date, rrule, repeat_mode)
		SELECT $1, 't' || g, 'bump_next', $2, $3::date - g, 'FREQ=DAILY', 'schedule'
		FROM generate_series(1, 60) g`, project, e.a, today.String())
	require.NoError(t, err)

	var wg sync.WaitGroup
	var mu sync.Mutex
	rolled := 0
	errs := make(chan error, 12)
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			switch i % 3 {
			case 0:
				n, err := e.ops.RollOverdue(e.ctx, e.a)
				mu.Lock()
				rolled += n
				mu.Unlock()
				errs <- err
			case 1:
				_, err := e.ops.ListTasks(e.ctx, e.a, wire.TaskListParams{})
				errs <- err
			default:
				_, err := e.ops.ListTasks(e.ctx, e.b, wire.TaskListParams{})
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	assert.LessOrEqual(t, rolled, 60)
	assert.Equal(t, 60, e.ownerCount(`SELECT count(*) FROM gray.task_events`))
	assert.Equal(t, 60, e.ownerCount(`SELECT count(DISTINCT task_id) FROM gray.task_events WHERE kind = 'skipped'`))
	assert.Equal(t, 60, e.ownerCount(`SELECT count(*) FROM gray.tasks WHERE due_date = $1::date`, today.String()))
}

// The caps on tasks bind, and only they: with a time budget no machine runs
// out of, which the budget's own tests (filter_logs_and_roll_internal_test)
// leave at its 100 ms. With both at once, a slow machine's budget ran out
// first and this tested neither.
func TestRollIsCapped(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ops.UnlimitedRollTime(e.ops)
	project := e.personal(e.a)
	today := e.today(e.a)
	// 1,000 tasks whose rule has ended, due earliest, which no roll can
	// move, then 205 it can. The ended ones must not keep the others from
	// rolling.
	_, err := e.tdb.Owner.Exec(e.ctx, `
		INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by, due_date, rrule, repeat_mode)
		SELECT $1, 'ended', 'bump_next', $2, $3::date - 100, 'FREQ=DAILY;UNTIL=' || to_char($3::date - 90, 'YYYYMMDD'), 'schedule'
		FROM generate_series(1, 1000)`, project, e.a, today.String())
	require.NoError(t, err)
	_, err = e.tdb.Owner.Exec(e.ctx, `
		INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by, due_date, rrule, repeat_mode)
		SELECT $1, 'live', 'bump_next', $2, $3::date - 10, 'FREQ=DAILY', 'schedule'
		FROM generate_series(1, 205)`, project, e.a, today.String())
	require.NoError(t, err)

	for _, want := range []int{200, 5, 0} {
		n, err := e.ops.RollOverdue(e.ctx, e.a)
		require.NoError(t, err)
		assert.Equal(t, want, n)
	}
	assert.Equal(t, 205, e.ownerCount(`SELECT count(*) FROM gray.task_events`))
	assert.Equal(t, 1000, e.ownerCount(`SELECT count(*) FROM gray.tasks WHERE title = 'ended' AND due_date = $1::date - 100`, today.String()))
	assert.Equal(t, 0, e.ownerCount(`SELECT count(*) FROM gray.tasks WHERE title = 'live' AND due_date <> $1::date`, today.String()))
}

// The cap holds partway through a page too. Above, every page the roll
// reads is all movable or all not, so the cap is only ever met at a page's
// end. Here 50 tasks whose stored rule cannot be read, which the roll reads
// and skips, are due most recently, so they come first: the first page
// moves 150, and the second must stop at the 50th move of its 55, not the
// 51st.
func TestRollIsCappedPartwayThroughAPage(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ops.UnlimitedRollTime(e.ops)
	project := e.personal(e.a)
	today := e.today(e.a)
	_, err := e.tdb.Owner.Exec(e.ctx, `
		INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by, due_date, rrule, repeat_mode)
		SELECT $1, 'unreadable', 'bump_next', $2, $3::date - 5, 'FREQ=DAILY;COUNT=3', 'schedule'
		FROM generate_series(1, 50)`, project, e.a, today.String())
	require.NoError(t, err)
	_, err = e.tdb.Owner.Exec(e.ctx, `
		INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by, due_date, rrule, repeat_mode)
		SELECT $1, 'live', 'bump_next', $2, $3::date - 10, 'FREQ=DAILY', 'schedule'
		FROM generate_series(1, 205)`, project, e.a, today.String())
	require.NoError(t, err)

	for _, want := range []int{200, 5, 0} {
		n, err := e.ops.RollOverdue(e.ctx, e.a)
		require.NoError(t, err)
		assert.Equal(t, want, n)
	}
	assert.Equal(t, 205, e.ownerCount(`SELECT count(*) FROM gray.task_events`))
	assert.Equal(t, 50, e.ownerCount(`SELECT count(*) FROM gray.tasks WHERE title = 'unreadable' AND due_date = $1::date - 5`, today.String()))
	assert.Equal(t, 0, e.ownerCount(`SELECT count(*) FROM gray.tasks WHERE title = 'live' AND due_date <> $1::date`, today.String()))
}

// UNTIL is inclusive (design 8.1), so a rule whose UNTIL is today still
// has today as an occurrence, and an overdue task on it rolls there. The
// roll's choice of candidates, which leaves out a rule that has ended,
// must agree with the search on that last day.
func TestRollToAnUntilOfToday(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	due := addDays(t, today, -3)
	task := e.seedBumpNext(e.a, "ends today", due, "FREQ=DAILY;UNTIL="+until(today))
	n, err := e.ops.RollOverdue(e.ctx, e.a)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Equal(t, today.String(), e.dueDate(task.ID))
	assert.Equal(t, []event{{"skipped", due.String(), e.a}}, e.events(task.ID))
}
