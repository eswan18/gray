package ops_test

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/wire"
)

func strp(s string) *string { return &s }
func intp(i int) *int       { return &i }

// errOf is the error of a call whose other result a test does not need,
// such as a delete's report of what it deleted.
func errOf[T any](_ T, err error) error { return err }

// today is user's today, as the database gives it. Every test that asserts
// dates reads today here first, so here it is kept away from midnight
// (ops.AwayFromMidnight): the server reads its own today at every action.
func (e *env) today(user uuid.UUID) wire.Date {
	e.t.Helper()
	ops.AwayFromMidnight(e.t, e.tdb, user)
	me, err := e.ops.Me(e.ctx, user)
	require.NoError(e.t, err)
	return me.Today
}

// addDays is d moved by n days.
func addDays(t *testing.T, d wire.Date, n int) wire.Date {
	t.Helper()
	moved, err := wire.NewDate(d.Time().AddDate(0, 0, n).Date())
	require.NoError(t, err)
	return moved
}

func datep(d wire.Date) *wire.Date { return &d }

// mustCreate creates a task as user and fails the test on error.
func (e *env) mustCreate(user uuid.UUID, in wire.TaskCreate) wire.Task {
	e.t.Helper()
	task, err := e.ops.CreateTask(e.ctx, user, in)
	require.NoError(e.t, err)
	return task
}

// hex is id as 32 hex digits.
func hex(id uuid.UUID) string { return strings.ReplaceAll(id.String(), "-", "") }

// newProject makes a project for user and returns its id.
func (e *env) newProject(user uuid.UUID, name string) uuid.UUID {
	e.t.Helper()
	p, err := e.ops.CreateProject(e.ctx, user, wire.ProjectCreate{Name: name})
	require.NoError(e.t, err)
	return p.ID
}

func TestCreateTaskWithTitleOnly(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "  Buy milk  "})

	assert.Equal(t, "Buy milk", task.Title)
	assert.Equal(t, e.personal(e.a), task.ProjectID)
	assert.Equal(t, "Personal", task.ProjectName)
	assert.Equal(t, e.a, task.CreatedBy)
	assert.Equal(t, 4, task.Priority)
	assert.Equal(t, "stay", task.OverdueMode)
	assert.Nil(t, task.RepeatMode)
	assert.Nil(t, task.RRule)
	assert.Nil(t, task.DueDate)
	assert.Nil(t, task.CompletedAt)
	assert.False(t, task.IsRecurring)
	assert.True(t, task.IsReady)
	assert.NotNil(t, task.Labels)
	assert.NotNil(t, task.LabelIDs)
	assert.Empty(t, task.Labels)
	assert.Equal(t, time.UTC, task.CreatedAt.Location())
	assert.Len(t, task.ShortID, 4)
	assert.True(t, strings.HasPrefix(hex(task.ID), task.ShortID))

	got, err := e.ops.GetTask(e.ctx, e.a, task.ID.String())
	require.NoError(t, err)
	assert.Equal(t, task, got)
}

func TestCreateTaskModesFromSettings(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, err := e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{
		NewTaskOverdueMode: wire.Some("bump_next"), NewTaskRepeatMode: wire.Some("after_today"),
	})
	require.NoError(t, err)

	// A one-off cannot be bump_next, so the default gives way to stay.
	oneOff := e.mustCreate(e.a, wire.TaskCreate{Title: "once"})
	assert.Equal(t, "stay", oneOff.OverdueMode)
	assert.Nil(t, oneOff.RepeatMode)

	today := e.today(e.a)
	weekly := e.mustCreate(e.a, wire.TaskCreate{Title: "weekly", RRule: strp("FREQ=WEEKLY"), DueDate: &today})
	assert.Equal(t, "bump_next", weekly.OverdueMode)
	require.NotNil(t, weekly.RepeatMode)
	assert.Equal(t, "after_today", *weekly.RepeatMode)
	assert.True(t, weekly.IsRecurring)

	// What the request gives wins over the settings.
	explicit := e.mustCreate(e.a, wire.TaskCreate{Title: "explicit", RRule: strp("FREQ=DAILY"), DueDate: &today,
		RepeatMode: strp("schedule"), OverdueMode: strp("expire")})
	assert.Equal(t, "expire", explicit.OverdueMode)
	assert.Equal(t, "schedule", *explicit.RepeatMode)
}

// A patch that gives a one-off task a rule fills its repeat_mode from the
// caller's settings when the patch gives none, as creating a repeating task
// does; one that gives one, or names it null, is taken as it is; and a task
// that already repeats keeps its own mode when its rule changes.
func TestUpdateTaskRepeatModeFromSettings(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, err := e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{NewTaskRepeatMode: wire.Some("from_completion")})
	require.NoError(t, err)
	today := e.today(e.a)

	// Created repeating without a mode: the settings' mode.
	created := e.mustCreate(e.a, wire.TaskCreate{Title: "created", RRule: strp("FREQ=DAILY"), DueDate: &today})
	require.NotNil(t, created.RepeatMode)
	assert.Equal(t, "from_completion", *created.RepeatMode)

	// Made repeating by a patch without a mode: the same.
	oneOff := e.mustCreate(e.a, wire.TaskCreate{Title: "once", DueDate: &today})
	require.Nil(t, oneOff.RepeatMode)
	patched, err := e.ops.UpdateTask(e.ctx, e.a, oneOff.ID.String(), wire.TaskPatch{RRule: wire.Some("FREQ=WEEKLY")})
	require.NoError(t, err)
	require.NotNil(t, patched.RepeatMode)
	assert.Equal(t, "from_completion", *patched.RepeatMode)
	assert.True(t, patched.IsRecurring)

	// A mode the patch gives wins.
	other := e.mustCreate(e.a, wire.TaskCreate{Title: "other", DueDate: &today})
	patched, err = e.ops.UpdateTask(e.ctx, e.a, other.ID.String(),
		wire.TaskPatch{RRule: wire.Some("FREQ=WEEKLY"), RepeatMode: wire.Some("schedule")})
	require.NoError(t, err)
	assert.Equal(t, "schedule", *patched.RepeatMode)

	// A mode the patch names null is refused, as before.
	third := e.mustCreate(e.a, wire.TaskCreate{Title: "third", DueDate: &today})
	_, err = e.ops.UpdateTask(e.ctx, e.a, third.ID.String(),
		wire.TaskPatch{RRule: wire.Some("FREQ=WEEKLY"), RepeatMode: wire.Null[string]()})
	requireField(t, err, "repeat_mode")

	// A task that repeats already keeps its mode when its rule changes.
	_, err = e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{NewTaskRepeatMode: wire.Some("after_today")})
	require.NoError(t, err)
	patched, err = e.ops.UpdateTask(e.ctx, e.a, created.ID.String(), wire.TaskPatch{RRule: wire.Some("FREQ=MONTHLY")})
	require.NoError(t, err)
	assert.Equal(t, "from_completion", *patched.RepeatMode)
}

func TestCreateTaskValidation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	past := addDays(t, today, -30)
	cases := []struct {
		name  string
		in    wire.TaskCreate
		field string
	}{
		{"a rule without a due date", wire.TaskCreate{Title: "t", RRule: strp("FREQ=DAILY")}, "due_date"},
		{"a ready date on a repeating task", wire.TaskCreate{Title: "t", RRule: strp("FREQ=DAILY"), DueDate: &today,
			ReadyDate: &today}, "ready_date"},
		{"a lead on a one-off", wire.TaskCreate{Title: "t", ReadyLeadDays: intp(2)}, "ready_lead_days"},
		{"an invalid rule", wire.TaskCreate{Title: "t", RRule: strp("FREQ=HOURLY"), DueDate: &today}, "rrule"},
		{"COUNT", wire.TaskCreate{Title: "t", RRule: strp("FREQ=DAILY;COUNT=3"), DueDate: &today}, "rrule"},
		{"no title", wire.TaskCreate{Title: "   "}, "title"},
		{"a long title", wire.TaskCreate{Title: strings.Repeat("x", 501)}, "title"},
		{"a NUL in the title", wire.TaskCreate{Title: "a\x00b"}, "title"},
		{"invalid UTF-8 in the title", wire.TaskCreate{Title: "a\xffb"}, "title"},
		{"invalid UTF-8 in the description", wire.TaskCreate{Title: "t", Description: strp("a\xffb")}, "description"},
		{"a long description", wire.TaskCreate{Title: "t", Description: strp(strings.Repeat("x", 20_001))}, "description"},
		{"priority 0", wire.TaskCreate{Title: "t", Priority: intp(0)}, "priority"},
		{"priority 5", wire.TaskCreate{Title: "t", Priority: intp(5)}, "priority"},
		{"a due time without a date", wire.TaskCreate{Title: "t", DueTime: &wire.TimeOfDay{}}, "due_time"},
		{"a repeat mode on a one-off", wire.TaskCreate{Title: "t", RepeatMode: strp("schedule")}, "repeat_mode"},
		{"an unknown repeat mode", wire.TaskCreate{Title: "t", RRule: strp("FREQ=DAILY"), DueDate: &today,
			RepeatMode: strp("whenever")}, "repeat_mode"},
		{"bump_next on a one-off", wire.TaskCreate{Title: "t", OverdueMode: strp("bump_next")}, "overdue_mode"},
		{"an unknown overdue mode", wire.TaskCreate{Title: "t", OverdueMode: strp("ignore")}, "overdue_mode"},
		{"a lead too long", wire.TaskCreate{Title: "t", RRule: strp("FREQ=DAILY"), DueDate: &today,
			ReadyLeadDays: intp(3661)}, "ready_lead_days"},
		{"a due date out of range", wire.TaskCreate{Title: "t", DueDate: datep(mustDate(t, 1899, 12, 31))}, "due_date"},
		// The rule ends before the task is first due again, so bump_next
		// could never move it.
		{"bump_next with no occurrence after the due date", wire.TaskCreate{Title: "t", DueDate: &past,
			RRule:       strp("FREQ=WEEKLY;UNTIL=" + strings.ReplaceAll(addDays(t, past, 3).String(), "-", "")),
			OverdueMode: strp("bump_next")}, "rrule"},
		{"bump_next with a rule that never occurs", wire.TaskCreate{Title: "t", DueDate: &today,
			RRule: strp("FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=30"), OverdueMode: strp("bump_next")}, "rrule"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := e.ops.CreateTask(e.ctx, e.a, tc.in)
			ve := requireField(t, err, tc.field)
			shown := ve.Message + fmt.Sprint(ve.Fields)
			assert.NotContains(t, shown, "_check")
			assert.NotContains(t, shown, "tasks_")
		})
	}
	// Several problems are reported together.
	_, err := e.ops.CreateTask(e.ctx, e.a, wire.TaskCreate{Title: "", Priority: intp(9), ReadyLeadDays: intp(1)})
	ve := requireCode(t, err, ops.CodeValidation)
	assert.Contains(t, ve.Fields, "title")
	assert.Contains(t, ve.Fields, "priority")
	assert.Contains(t, ve.Fields, "ready_lead_days")

	// A repeating bump_next task with a rule that does go on is fine.
	ok := e.mustCreate(e.a, wire.TaskCreate{Title: "ok", DueDate: &past, RRule: strp("FREQ=WEEKLY"), OverdueMode: strp("bump_next")})
	assert.Equal(t, "bump_next", ok.OverdueMode)
	assert.Equal(t, 1, e.ownerCount(`SELECT count(*) FROM gray.tasks`))
}

func mustDate(t *testing.T, y int, m time.Month, d int) wire.Date {
	t.Helper()
	v, err := wire.NewDate(y, m, d)
	require.NoError(t, err)
	return v
}

func TestCreateTaskCompletedAt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	future := time.Now().Add(time.Hour)
	_, err := e.ops.CreateTask(e.ctx, e.a, wire.TaskCreate{Title: "t", CompletedAt: &future})
	requireField(t, err, "completed_at", "future")
	assert.Equal(t, 0, e.ownerCount(`SELECT count(*) FROM gray.tasks`))

	past := time.Date(2024, 3, 1, 12, 0, 0, 0, time.FixedZone("x", 3600))
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "done", CompletedAt: &past})
	require.NotNil(t, task.CompletedAt)
	assert.True(t, past.Equal(*task.CompletedAt))
	assert.Equal(t, time.UTC, task.CompletedAt.Location())

	// A completed task is not in the default list.
	list, err := e.ops.ListTasks(e.ctx, e.a, wire.TaskListParams{})
	require.NoError(t, err)
	assert.Empty(t, list)
}

func TestCreateTaskProject(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	work := e.newProject(e.a, "Work")
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "t", ProjectID: &work})
	assert.Equal(t, work, task.ProjectID)
	assert.Equal(t, "Work", task.ProjectName)

	// B's project, a random id and a deleted project are not found.
	pb := e.personal(e.b)
	gone := e.newProject(e.a, "Gone")
	require.NoError(t, errOf(e.ops.DeleteProject(e.ctx, e.a, gone)))
	random := uuid.New()
	for _, p := range []*uuid.UUID{&pb, &random, &gone} {
		_, err := e.ops.CreateTask(e.ctx, e.a, wire.TaskCreate{Title: "t", ProjectID: p})
		requireNotFound(t, err)
	}
	assert.Equal(t, 1, e.ownerCount(`SELECT count(*) FROM gray.tasks`))
	assert.Equal(t, 0, e.ownerCount(`SELECT count(*) FROM gray.tasks WHERE project_id = $1`, pb))
}

func TestCreateTaskWithLabels(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	pa := e.personal(e.a)
	work := e.newProject(e.a, "Work")
	l1, err := e.ops.CreateLabel(e.ctx, e.a, pa, wire.LabelCreate{Name: "b-label"})
	require.NoError(t, err)
	l2, err := e.ops.CreateLabel(e.ctx, e.a, pa, wire.LabelCreate{Name: "a-label"})
	require.NoError(t, err)

	// Repeats count once; labels come back sorted by name.
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "t", LabelIDs: []uuid.UUID{l1.ID, l2.ID, l1.ID}})
	assert.Equal(t, []string{"a-label", "b-label"}, task.Labels)
	assert.Equal(t, []uuid.UUID{l2.ID, l1.ID}, task.LabelIDs)

	// A label of another project, a deleted label, B's label and an id that
	// is no label are each refused, and nothing is written.
	other, err := e.ops.CreateLabel(e.ctx, e.a, work, wire.LabelCreate{Name: "work"})
	require.NoError(t, err)
	deleted, err := e.ops.CreateLabel(e.ctx, e.a, pa, wire.LabelCreate{Name: "deleted"})
	require.NoError(t, err)
	require.NoError(t, errOf(e.ops.DeleteLabel(e.ctx, e.a, deleted.ID)))
	lb, err := e.ops.CreateLabel(e.ctx, e.b, e.personal(e.b), wire.LabelCreate{Name: "B's"})
	require.NoError(t, err)
	before := e.ownerCount(`SELECT count(*) FROM gray.tasks`)
	for _, id := range []uuid.UUID{other.ID, deleted.ID, lb.ID, uuid.New()} {
		_, err := e.ops.CreateTask(e.ctx, e.a, wire.TaskCreate{Title: "t", LabelIDs: []uuid.UUID{l1.ID, id}})
		ve := requireField(t, err, "label_ids")
		assert.NotContains(t, fmt.Sprint(ve.Fields), "label_in_project")
	}
	assert.Equal(t, before, e.ownerCount(`SELECT count(*) FROM gray.tasks`))
	assert.Equal(t, 2, e.ownerCount(`SELECT count(*) FROM gray.task_labels`))

	// The other project's label is fine on a task in that project.
	wt := e.mustCreate(e.a, wire.TaskCreate{Title: "w", ProjectID: &work, LabelIDs: []uuid.UUID{other.ID}})
	assert.Equal(t, []string{"work"}, wt.Labels)
}

func TestTaskIsolation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "A's", Description: strp("secret")})

	for _, ref := range []string{task.ID.String(), hex(task.ID), task.ShortID} {
		_, err := e.ops.GetTask(e.ctx, e.b, ref)
		requireNotFound(t, err)
		_, err = e.ops.UpdateTask(e.ctx, e.b, ref, wire.TaskPatch{Title: wire.Some("B's now")})
		requireNotFound(t, err)
		_, err = e.ops.UpdateTask(e.ctx, e.b, ref, wire.TaskPatch{})
		requireNotFound(t, err)
		requireNotFound(t, errOf(e.ops.DeleteTask(e.ctx, e.b, ref)))
	}
	list, err := e.ops.ListTasks(e.ctx, e.b, wire.TaskListParams{Where: strp("true")})
	require.NoError(t, err)
	assert.Empty(t, list)

	got, err := e.ops.GetTask(e.ctx, e.a, task.ShortID)
	require.NoError(t, err)
	assert.Equal(t, task, got)
}

func TestUpdateTask(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "t", Description: strp("d"), Priority: intp(2), DueDate: &today})

	// Absent leaves a field alone.
	got, err := e.ops.UpdateTask(e.ctx, e.a, task.ShortID, wire.TaskPatch{Title: wire.Some("  new  ")})
	require.NoError(t, err)
	assert.Equal(t, "new", got.Title)
	assert.Equal(t, "d", *got.Description)
	assert.Equal(t, 2, got.Priority)
	assert.Equal(t, today, *got.DueDate)

	// Null clears it; a value sets it.
	at := mustTimeOfDay(t, 9, 30)
	got, err = e.ops.UpdateTask(e.ctx, e.a, task.ID.String(), wire.TaskPatch{
		Description: wire.Null[string](), Priority: wire.Some(1), DueTime: wire.Some(at),
	})
	require.NoError(t, err)
	assert.Nil(t, got.Description)
	assert.Equal(t, 1, got.Priority)
	assert.Equal(t, at, *got.DueTime)
	assert.Equal(t, "new", got.Title)

	// An empty patch changes nothing, not even updated_at.
	same, err := e.ops.UpdateTask(e.ctx, e.a, task.ShortID, wire.TaskPatch{})
	require.NoError(t, err)
	assert.Equal(t, got, same)

	// Making it repeat, then clearing the date and time together.
	got, err = e.ops.UpdateTask(e.ctx, e.a, task.ShortID, wire.TaskPatch{
		RRule: wire.Some("FREQ=WEEKLY"), RepeatMode: wire.Some("schedule"), ReadyLeadDays: wire.Some(2),
	})
	require.NoError(t, err)
	assert.True(t, got.IsRecurring)
	assert.Equal(t, 2, *got.ReadyLeadDays)

	// Removing the rule while a lead is set names the lead (and the repeat
	// mode), not a constraint.
	_, err = e.ops.UpdateTask(e.ctx, e.a, task.ShortID, wire.TaskPatch{RRule: wire.Null[string]()})
	ve := requireField(t, err, "ready_lead_days")
	assert.Contains(t, ve.Fields, "repeat_mode")
	assert.NotContains(t, fmt.Sprint(ve.Fields), "tasks_")
	// The task is unchanged.
	after, err := e.ops.GetTask(e.ctx, e.a, task.ShortID)
	require.NoError(t, err)
	assert.Equal(t, got, after)

	// All three together is fine.
	got, err = e.ops.UpdateTask(e.ctx, e.a, task.ShortID, wire.TaskPatch{
		RRule: wire.Null[string](), RepeatMode: wire.Null[string](), ReadyLeadDays: wire.Null[int](),
	})
	require.NoError(t, err)
	assert.False(t, got.IsRecurring)

	// The due date cannot go while a due time needs it.
	_, err = e.ops.UpdateTask(e.ctx, e.a, task.ShortID, wire.TaskPatch{DueDate: wire.Null[wire.Date]()})
	requireField(t, err, "due_time")
}

func mustTimeOfDay(t *testing.T, h, m int) wire.TimeOfDay {
	t.Helper()
	v, err := wire.NewTimeOfDay(h, m)
	require.NoError(t, err)
	return v
}

func TestUpdateTaskRefusesNullForRequiredFields(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "t"})
	for field, patch := range map[string]wire.TaskPatch{
		"title":        {Title: wire.Null[string]()},
		"priority":     {Priority: wire.Null[int]()},
		"overdue_mode": {OverdueMode: wire.Null[string]()},
	} {
		_, err := e.ops.UpdateTask(e.ctx, e.a, task.ShortID, patch)
		requireField(t, err, field, "cannot be null")
	}
	_, err := e.ops.UpdateTask(e.ctx, e.a, task.ShortID, wire.TaskPatch{Title: wire.Some(" ")})
	requireField(t, err, "title")
	_, err = e.ops.UpdateTask(e.ctx, e.a, task.ShortID, wire.TaskPatch{OverdueMode: wire.Some("bump_next")})
	requireField(t, err, "overdue_mode")

	// A bump_next whose rule has no occurrence after the due date is refused
	// when the patch makes it so, but an old task left that way, as an older
	// server allowed and seeded here as the owner, can still be renamed.
	past := addDays(t, e.today(e.a), -30)
	until := strings.ReplaceAll(addDays(t, past, 10).String(), "-", "")
	r := e.seedBumpNext(e.a, "r", past, "FREQ=WEEKLY;UNTIL="+until)
	_, err = e.ops.UpdateTask(e.ctx, e.a, r.ShortID, wire.TaskPatch{DueDate: wire.Some(addDays(t, past, 9))})
	requireField(t, err, "rrule")
	_, err = e.ops.UpdateTask(e.ctx, e.a, r.ShortID, wire.TaskPatch{Title: wire.Some("renamed")})
	require.NoError(t, err)
}

func TestDeleteTask(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "t"})
	keep := e.mustCreate(e.a, wire.TaskCreate{Title: "keep"})
	// Its short id with keep made, which may share its first digits.
	task = e.get(e.a, task.ID.String())
	deleted, err := e.ops.DeleteTask(e.ctx, e.a, task.ShortID)
	require.NoError(t, err)
	assert.Equal(t, ops.DeletedTask{ID: task.ID, Title: "t", Project: "Personal"}, deleted)

	for _, ref := range []string{task.ID.String(), task.ShortID} {
		_, err := e.ops.GetTask(e.ctx, e.a, ref)
		ve := requireCode(t, err, ops.CodeNotFound)
		assert.Equal(t, "That task was deleted", ve.Message)
		_, err = e.ops.UpdateTask(e.ctx, e.a, ref, wire.TaskPatch{Title: wire.Some("x")})
		requireCode(t, err, ops.CodeNotFound)
		// A second delete finds the task deleted, and reports nothing.
		again, err := e.ops.DeleteTask(e.ctx, e.a, ref)
		ve = requireCode(t, err, ops.CodeNotFound)
		assert.Equal(t, "That task was deleted", ve.Message)
		assert.Zero(t, again)
	}
	list, err := e.ops.ListTasks(e.ctx, e.a, wire.TaskListParams{Where: strp("true")})
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, keep.ID, list[0].ID)
	assert.Equal(t, 1, e.ownerCount(`SELECT count(*) FROM gray.tasks WHERE id = $1 AND deleted_at IS NOT NULL`, task.ID))

	// A task in a deleted project is not found either.
	work := e.newProject(e.a, "Work")
	wt := e.mustCreate(e.a, wire.TaskCreate{Title: "w", ProjectID: &work})
	require.NoError(t, errOf(e.ops.DeleteProject(e.ctx, e.a, work)))
	_, err = e.ops.GetTask(e.ctx, e.a, wt.ID.String())
	requireCode(t, err, ops.CodeNotFound)
	requireCode(t, errOf(e.ops.DeleteTask(e.ctx, e.a, wt.ID.String())), ops.CodeNotFound)
}

// A delete reports the task as it was, its title and its project's name,
// read in the delete's own transaction; another user's task is not found,
// and nothing of it changes.
func TestDeleteTaskReportsWhatItDeleted(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	work := e.newProject(e.a, "Work")
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "  Ship\tit ", ProjectID: &work})
	deleted, err := e.ops.DeleteTask(e.ctx, e.a, hex(task.ID))
	require.NoError(t, err)
	assert.Equal(t, ops.DeletedTask{ID: task.ID, Title: task.Title, Project: "Work"}, deleted)

	theirs := e.mustCreate(e.b, wire.TaskCreate{Title: "B's"})
	for _, ref := range []string{theirs.ID.String(), theirs.ShortID} {
		got, err := e.ops.DeleteTask(e.ctx, e.a, ref)
		requireNotFound(t, err)
		assert.Zero(t, got)
	}
	assert.Equal(t, theirs, e.get(e.b, theirs.ShortID))
	assert.Zero(t, e.ownerCount(`SELECT count(*) FROM gray.tasks WHERE id = $1 AND deleted_at IS NOT NULL`, theirs.ID))
}

// seedTaskWithID inserts a task with a chosen id as the owner, which may set
// id, unlike gray_app, and returns it.
func (e *env) seedTaskWithID(user, project uuid.UUID, id, title string) uuid.UUID {
	e.t.Helper()
	u := uuid.MustParse(id)
	_, err := e.tdb.Owner.Exec(e.ctx, `
		INSERT INTO gray.tasks (id, project_id, title, overdue_mode, created_by) VALUES ($1, $2, $3, 'stay', $4)`,
		u, project, title, user)
	require.NoError(e.t, err)
	return u
}

func TestShortIDsAreUniqueAndMinimal(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	pa := e.personal(e.a)
	ids := map[string]uuid.UUID{
		"x1":      e.seedTaskWithID(e.a, pa, "abcdef01-2345-6789-aaaa-aaaaaaaaaaaa", "x1"),
		"x2":      e.seedTaskWithID(e.a, pa, "abcdef01-2345-6789-bbbb-bbbbbbbbbbbb", "x2"),
		"x3":      e.seedTaskWithID(e.a, pa, "abcd0000-0000-0000-0000-000000000000", "x3"),
		"x4":      e.seedTaskWithID(e.a, pa, "12345678-0000-0000-0000-000000000000", "x4"),
		"deleted": e.seedTaskWithID(e.a, pa, "99990000-aaaa-0000-0000-000000000000", "deleted"),
		"x6":      e.seedTaskWithID(e.a, pa, "99990001-0000-0000-0000-000000000000", "x6"),
		// Neighbours in bit patterns: 7 and 8 differ in the first bit of
		// their fifth digit.
		"x7": e.seedTaskWithID(e.a, pa, "55557000-0000-0000-0000-000000000000", "x7"),
		"x8": e.seedTaskWithID(e.a, pa, "55558000-0000-0000-0000-000000000000", "x8"),
	}
	e.deleteTask(e.a, ids["deleted"])
	// B's task shares 20 digits with x1, but A cannot see it.
	e.seedTaskWithID(e.b, e.personal(e.b), "abcdef01-2345-6789-aaaa-abbbbbbbbbbb", "B's")

	list, err := e.ops.ListTasks(e.ctx, e.a, wire.TaskListParams{Where: strp("true")})
	require.NoError(t, err)
	short := map[string]string{}
	for _, task := range list {
		short[task.Title] = task.ShortID
	}
	assert.Equal(t, map[string]string{
		"x1": "abcdef0123456789a",
		"x2": "abcdef0123456789b",
		"x3": "abcd0",
		"x4": "1234",
		"x6": "99990001", // not 9999: the deleted task still holds 9999000
		"x7": "55557",
		"x8": "55558",
	}, short)

	// Each is unique among every task A can see, deleted ones included, and
	// minimal: one digit shorter is shared, unless it is 4 long.
	var all []string
	for _, id := range ids {
		all = append(all, hex(id))
	}
	for title, s := range short {
		n := 0
		for _, h := range all {
			if strings.HasPrefix(h, s) {
				n++
			}
		}
		assert.Equal(t, 1, n, title)
		if len(s) > 4 {
			n = 0
			for _, h := range all {
				if strings.HasPrefix(h, s[:len(s)-1]) {
					n++
				}
			}
			assert.Greater(t, n, 1, title)
		}
	}

	// GetTask's short id agrees with the list's.
	got, err := e.ops.GetTask(e.ctx, e.a, ids["x6"].String())
	require.NoError(t, err)
	assert.Equal(t, "99990001", got.ShortID)
}

func TestTaskReferences(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	pa := e.personal(e.a)
	x1 := e.seedTaskWithID(e.a, pa, "abcdef01-2345-6789-aaaa-aaaaaaaaaaaa", "first")
	e.seedTaskWithID(e.a, pa, "abcdef01-2345-6789-bbbb-bbbbbbbbbbbb", "second")
	e.seedTaskWithID(e.a, pa, "abcd0000-0000-0000-0000-000000000000", "third")
	deleted := e.seedTaskWithID(e.a, pa, "99990000-aaaa-0000-0000-000000000000", "secret title")
	x6 := e.seedTaskWithID(e.a, pa, "99990001-0000-0000-0000-000000000000", "sixth")
	e.deleteTask(e.a, deleted)
	bTask := e.seedTaskWithID(e.b, e.personal(e.b), "abcdef01-2345-6789-aaaa-abbbbbbbbbbb", "B's")

	resolves := map[string]uuid.UUID{
		"abcdef01-2345-6789-aaaa-aaaaaaaaaaaa": x1,
		"ABCDEF0123456789AAAAAAAAAAAAAAAA":     x1,
		"abcdef0123456789a":                    x1,
		"ABCDEF01-2345-6789-A":                 x1,
		"abcdef0123456789aaaaab":               uuid.Nil, // B's, which A cannot see
		"99990001":                             x6,
		"9999-0001":                            x6,
	}
	for ref, want := range resolves {
		got, err := e.ops.GetTask(e.ctx, e.a, ref)
		if want == uuid.Nil {
			requireNotFound(t, err)
			continue
		}
		require.NoError(t, err, ref)
		assert.Equal(t, want, got.ID, ref)
	}
	got, err := e.ops.GetTask(e.ctx, e.b, "abcdef0123456789aaaaab")
	require.NoError(t, err)
	assert.Equal(t, bTask, got.ID)

	// Not hex, too short or too long: not found.
	for _, ref := range []string{"", "abc", "zzzz", "abcd ", " abcd", "abcdef0123456789aaaaaaaaaaaaaaaaa", "abcd%", "ab_d"} {
		_, err := e.ops.GetTask(e.ctx, e.a, ref)
		requireNotFound(t, err)
	}

	// One deleted match.
	_, err = e.ops.GetTask(e.ctx, e.a, "99990000")
	ve := requireCode(t, err, ops.CodeNotFound)
	assert.Equal(t, "That task was deleted", ve.Message)

	// Ambiguous: the field task lists, one to an element, how many matched
	// and then each candidate's own short id and title, in id order; a
	// deleted one's title is not shown. The message names no task.
	_, err = e.ops.GetTask(e.ctx, e.a, "abcd")
	ve = requireField(t, err, "task")
	assert.Equal(t, "That reference matches more than one task", ve.Message)
	assert.Equal(t, []string{
		"that reference matches 3 tasks; use more of the id:",
		"abcd0 third",
		"abcdef0123456789a first",
		"abcdef0123456789b second",
	}, ve.Fields["task"])
	_, err = e.ops.UpdateTask(e.ctx, e.a, "9999", wire.TaskPatch{Title: wire.Some("x")})
	ve = requireField(t, err, "task")
	assert.Equal(t, []string{
		"that reference matches 2 tasks; use more of the id:",
		"99990000 (deleted)",
		"99990001 sixth",
	}, ve.Fields["task"])
	assert.NotContains(t, strings.Join(ve.Fields["task"], "\n"), "secret")
	requireField(t, errOf(e.ops.DeleteTask(e.ctx, e.a, "9999")), "task")

	// At most ten candidates are listed, then how many more.
	for i := range 12 {
		e.seedTaskWithID(e.a, pa, fmt.Sprintf("eeee%04x-0000-0000-0000-000000000000", i), fmt.Sprintf("e%d", i))
	}
	_, err = e.ops.GetTask(e.ctx, e.a, "eeee")
	ve = requireField(t, err, "task")
	lines := ve.Fields["task"]
	require.Len(t, lines, 1+10+1)
	assert.Equal(t, "that reference matches 12 tasks; use more of the id:", lines[0])
	assert.Equal(t, "eeee0000 e0", lines[1])
	assert.Equal(t, "and 2 more", lines[11])
}

// A candidate's title is data in the list, never text that can add to it:
// whatever a title holds, each candidate is one element of one line, and a
// long title is cut, so no title can forge another candidate, or a line of
// a client's own, in a client that prints the list a line to an element.
func TestAmbiguousReferenceTitlesStayOnTheirLine(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	pa := e.personal(e.a)
	// Each title, and the line it gives (in id order, so seeded in order).
	hostile := []struct{ title, line string }{
		{"Buy milk\nabcd9 forged candidate", "abcd0000 Buy milk abcd9 forged candidate"},
		{"Buy milk\r\nabcd9 forged", "abcd0001 Buy milk abcd9 forged"},
		{"Buy milk\u2028abcd9 forged", "abcd0002 Buy milk abcd9 forged"},
		{"Buy milk\u2029abcd9 forged", "abcd0003 Buy milk abcd9 forged"},
		{"Buy milk\u0085abcd9 forged", "abcd0004 Buy milk abcd9 forged"},
		{"Buy milk\vabcd9 forged\f", "abcd0005 Buy milk abcd9 forged"},
		{"Buy \x1b[31mmilk\x1b]0;title\x07", "abcd0006 Buy [31mmilk ]0;title"},
		{"Buy\tmilk\x7f", "abcd0007 Buy milk"},
		{"Buy \u009b31mmilk", "abcd0008 Buy 31mmilk"},
		{strings.Repeat("é", 500), "abcd0009 " + strings.Repeat("é", 80) + "…"},
		// The eleventh, past the ten listed.
		{"Eleventh", ""},
	}
	for i, h := range hostile {
		e.seedTaskWithID(e.a, pa, fmt.Sprintf("abcd%04x-0000-0000-0000-000000000000", i), h.title)
	}
	_, err := e.ops.GetTask(e.ctx, e.a, "abcd")
	ve := requireField(t, err, "task")
	lines := ve.Fields["task"]
	require.Len(t, lines, 1+10+1, "the header, ten candidates and how many more: %q", lines)
	assert.Equal(t, "that reference matches 11 tasks; use more of the id:", lines[0])
	for i, h := range hostile[:10] {
		assert.Equal(t, h.line, lines[1+i])
	}
	assert.Equal(t, "and 1 more", lines[11])
	for _, line := range lines {
		for _, r := range line {
			assert.False(t, unicode.IsControl(r) || r == '\u2028' || r == '\u2029', "%q holds %U", line, r)
		}
	}
	assert.NotContains(t, strings.Join(lines, "\n"), "\nabcd9", "no title starts a line of its own")

	// A title of exactly 80 characters is not cut.
	title := strings.Repeat("ü", 79) + "x"
	e.seedTaskWithID(e.a, pa, "ffff0000-0000-0000-0000-000000000000", title)
	e.seedTaskWithID(e.a, pa, "ffff0001-0000-0000-0000-000000000000", "other")
	_, err = e.ops.GetTask(e.ctx, e.a, "ffff")
	ve = requireField(t, err, "task")
	assert.Equal(t, "ffff0000 "+title, ve.Fields["task"][1])
	assert.Equal(t, 80, utf8.RuneCountInString(title))

	// A run of white space of any kind is one space, and there is none at
	// either end: spaces cannot push a title's text to where a terminal
	// wraps it onto a line of its own that looks like a candidate.
	e.seedTaskWithID(e.a, pa, "abce0000-0000-0000-0000-000000000000", strings.Repeat(" ", 70)+"a0a0a0a9 Pay rent")
	e.seedTaskWithID(e.a, pa, "abce0001-0000-0000-0000-000000000000", "Buy\u00a0\u00a0\u3000milk\u2003 \t\u2028now ")
	_, err = e.ops.GetTask(e.ctx, e.a, "abce")
	ve = requireField(t, err, "task")
	assert.Equal(t, []string{"that reference matches 2 tasks; use more of the id:", "abce0000 a0a0a0a9 Pay rent",
		"abce0001 Buy milk now"}, ve.Fields["task"])
}

// A label put on by CreateTask is a live link that DeleteLabel removes, so
// creating and deleting never leave a live link to a deleted label.
func TestCreateTaskLabelsAndLabelDelete(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	pa := e.personal(e.a)
	l, err := e.ops.CreateLabel(e.ctx, e.a, pa, wire.LabelCreate{Name: "l"})
	require.NoError(t, err)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "t", LabelIDs: []uuid.UUID{l.ID}})
	require.NoError(t, errOf(e.ops.DeleteLabel(e.ctx, e.a, l.ID)))
	names, _ := e.taskLabels(e.a, task.ID)
	assert.Empty(t, names)
	assert.Equal(t, 0, e.ownerCount(`SELECT count(*) FROM gray.task_labels WHERE deleted_at IS NULL`))
}
