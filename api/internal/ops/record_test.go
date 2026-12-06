package ops_test

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/wire"
)

// madeDaysAgo moves a task's created_at back by days, as the owner, so
// that its count began then: no request may backdate a task.
func (e *env) madeDaysAgo(taskID uuid.UUID, days int) {
	e.t.Helper()
	_, err := e.tdb.Owner.Exec(e.ctx, `UPDATE gray.tasks SET created_at = created_at - make_interval(days => $2)
		WHERE id = $1`, taskID, days)
	require.NoError(e.t, err)
}

// rolled is each of the task's events' rolled_forward, oldest first, as
// the owner reads them: "true", "false" or "null".
func (e *env) rolled(taskID uuid.UUID) []string {
	e.t.Helper()
	rows, err := e.tdb.Owner.Query(e.ctx, `SELECT coalesce(rolled_forward::text, 'null') FROM gray.task_events
		WHERE task_id = $1 ORDER BY occurred_at, id`, taskID)
	require.NoError(e.t, err)
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		require.NoError(e.t, rows.Scan(&s))
		out = append(out, s)
	}
	require.NoError(e.t, rows.Err())
	return out
}

// record is TaskRecord of the task id as user, which must succeed.
func (e *env) record(user, id uuid.UUID) wire.TrackRecord {
	e.t.Helper()
	r, err := e.ops.TaskRecord(e.ctx, user, id.String())
	require.NoError(e.t, err)
	return r
}

// marksOf is a record's recent marks as "days from today outcome".
func marksOf(t *testing.T, today wire.Date, r wire.TrackRecord) []string {
	t.Helper()
	var out []string
	for _, m := range r.Recent {
		n := int(m.Date.Time().Sub(today.Time()).Hours() / 24)
		out = append(out, fmt.Sprintf("%+d %s", n, m.Outcome))
	}
	return out
}

// A daily task due three days ago, after today, staying overdue, made ten
// days ago: completed late today (done for its date; the dates it jumped,
// today among them, missed), its next date skipped, the one after
// completed early and then undone.
func TestTaskRecordCountsWhatWasDone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	due := addDays(t, today, -3)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "stretch", DueDate: &due, RRule: strp("FREQ=DAILY"),
		RepeatMode: strp("after_today"), OverdueMode: strp("stay")})
	e.madeDaysAgo(task.ID, 10)
	ref := task.ID.String()

	_, err := e.ops.CompleteTask(e.ctx, e.a, ref, wire.CompleteRequest{OccurrenceDate: &due})
	require.NoError(t, err)
	_, err = e.ops.SkipTask(e.ctx, e.a, ref, wire.CompleteRequest{OccurrenceDate: datep(addDays(t, today, 1))})
	require.NoError(t, err)
	_, err = e.ops.CompleteTask(e.ctx, e.a, ref, wire.CompleteRequest{OccurrenceDate: datep(addDays(t, today, 2))})
	require.NoError(t, err)
	_, err = e.ops.ReopenTask(e.ctx, e.a, ref)
	require.NoError(t, err)

	r := e.record(e.a, task.ID)
	since := addDays(t, today, -10)
	window := wire.RecordWindow{From: since, Done: 1, Skipped: 1, Missed: 3}
	assert.Equal(t, wire.TrackRecord{TaskID: task.ID, Today: today, Since: since, SinceReason: wire.SinceCreated,
		Last30: window, Last365: window, LastDone: &today, Recent: r.Recent}, r)
	assert.Equal(t, []string{"-3 done", "-2 missed", "-1 missed", "+0 missed", "+1 skipped"}, marksOf(t, today, r))
	assert.Equal(t, []string{"false", "false", "false", "false"}, e.rolled(task.ID),
		"a person's completion, skip, completion and reopen are not rolls")
}

// Roll-forward's skip is marked as a roll, and counted missed with the
// dates it passed; a person's skip of an overdue date on the same kind of
// task is a skip.
func TestTaskRecordCountsRolls(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	due := addDays(t, today, -3)
	rolling := e.mustCreate(e.a, wire.TaskCreate{Title: "rolls", DueDate: &due, RRule: strp("FREQ=DAILY"),
		RepeatMode: strp("schedule"), OverdueMode: strp("bump_next")})
	e.madeDaysAgo(rolling.ID, 10)

	r := e.record(e.a, rolling.ID) // rolls the task first, as every task read does
	assert.Equal(t, []string{"-3 missed", "-2 missed", "-1 missed"}, marksOf(t, today, r))
	assert.Equal(t, 3, r.Last30.Missed)
	assert.Nil(t, r.LastDone, "never done")
	assert.Equal(t, []string{"true"}, e.rolled(rolling.ID))
	assert.Equal(t, today.String(), e.dueDate(rolling.ID), "today's date is open")

	// A person skipping today's: a skip, not a roll.
	_, err := e.ops.SkipTask(e.ctx, e.a, rolling.ID.String(), wire.CompleteRequest{OccurrenceDate: &today})
	require.NoError(t, err)
	r = e.record(e.a, rolling.ID)
	assert.Equal(t, []string{"-3 missed", "-2 missed", "-1 missed", "+0 skipped"}, marksOf(t, today, r))
	assert.Equal(t, []string{"true", "false"}, e.rolled(rolling.ID))
}

// Changing how a task repeats, its rule other than an end date or its
// repeat mode, starts a new count; nothing else does. The day last done
// is the task's, under any repeat.
func TestTaskRecordStartsAgainWhenTheRepeatChanges(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "read", DueDate: &today, RRule: strp("FREQ=DAILY"),
		RepeatMode: strp("schedule"), OverdueMode: strp("stay")})
	e.madeDaysAgo(task.ID, 10)
	ref := task.ID.String()
	for _, on := range []wire.Date{today, addDays(t, today, 1)} {
		_, err := e.ops.CompleteTask(e.ctx, e.a, ref, wire.CompleteRequest{OccurrenceDate: &on})
		require.NoError(t, err)
	}
	made := addDays(t, today, -10)

	for name, patch := range map[string]wire.TaskPatch{
		"a title":          {Title: wire.Some("read more")},
		"a due date":       {DueDate: wire.Some(addDays(t, today, 4))},
		"a due time":       {DueTime: wire.Some(mustTimeOfDay(t, 9, 30))},
		"an end date":      {RRule: wire.Some("FREQ=DAILY;UNTIL=" + until(addDays(t, today, 400)))},
		"the end date off": {RRule: wire.Some("FREQ=DAILY")},
		"an overdue mode":  {OverdueMode: wire.Some("bump_today")},
	} {
		_, err := e.ops.UpdateTask(e.ctx, e.a, ref, patch)
		require.NoError(t, err, name)
		r := e.record(e.a, task.ID)
		assert.Equal(t, made, r.Since, "%s: the count still runs from when the task was made", name)
		assert.Equal(t, wire.SinceCreated, r.SinceReason, name)
		assert.Equal(t, 2, r.Last30.Done, name)
	}

	for name, patch := range map[string]wire.TaskPatch{
		"an interval":   {RRule: wire.Some("FREQ=DAILY;INTERVAL=2")},
		"a repeat mode": {RepeatMode: wire.Some("after_today")},
	} {
		_, err := e.ops.UpdateTask(e.ctx, e.a, ref, patch)
		require.NoError(t, err, name)
		r := e.record(e.a, task.ID)
		empty := wire.RecordWindow{From: today}
		assert.Equal(t, wire.TrackRecord{TaskID: task.ID, Today: today, Since: today,
			SinceReason: wire.SinceRepeatChanged, Last30: empty, Last365: empty, Recent: []wire.RecordMark{},
			LastDone: &today}, r, "%s starts a new count; the day last done is still the task's", name)
	}
}

func TestTaskRecordRefuses(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	oneOff := e.mustCreate(e.a, wire.TaskCreate{Title: "once", DueDate: &today})
	_, err := e.ops.TaskRecord(e.ctx, e.a, oneOff.ID.String())
	assert.Equal(t, "Only a repeating task has a track record", requireCode(t, err, ops.CodeValidation).Message)

	gone := e.mustCreate(e.a, wire.TaskCreate{Title: "gone", DueDate: &today, RRule: strp("FREQ=DAILY")})
	require.NoError(t, errOf(e.ops.DeleteTask(e.ctx, e.a, gone.ID.String())))
	_, err = e.ops.TaskRecord(e.ctx, e.a, gone.ID.String())
	assert.Equal(t, "That task was deleted", requireCode(t, err, ops.CodeNotFound).Message)

	theirs := e.mustCreate(e.b, wire.TaskCreate{Title: "theirs", DueDate: &today, RRule: strp("FREQ=DAILY")})
	_, err = e.ops.TaskRecord(e.ctx, e.a, theirs.ID.String())
	requireNotFound(t, err)
	_, err = e.ops.TaskRecord(e.ctx, e.a, uuid.NewString())
	requireNotFound(t, err)
}

// The record is the task's: another user's events, on their own task
// beside the caller's, are never read; a member of a shared project's
// actions on the task are counted.
func TestTaskRecordReadsOnlyTheTasksEvents(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	mine := e.mustCreate(e.a, wire.TaskCreate{Title: "mine", DueDate: &today, RRule: strp("FREQ=DAILY"),
		RepeatMode: strp("schedule"), OverdueMode: strp("stay")})
	theirs := e.mustCreate(e.b, wire.TaskCreate{Title: "theirs", DueDate: &today, RRule: strp("FREQ=DAILY"),
		RepeatMode: strp("schedule"), OverdueMode: strp("stay")})
	for range 5 {
		_, err := e.ops.CompleteTask(e.ctx, e.b, theirs.ID.String(), wire.CompleteRequest{})
		require.NoError(t, err)
	}
	_, err := e.ops.CompleteTask(e.ctx, e.a, mine.ID.String(), wire.CompleteRequest{})
	require.NoError(t, err)
	assert.Equal(t, 1, e.record(e.a, mine.ID).Last30.Done)
	assert.Equal(t, 5, e.record(e.b, theirs.ID).Last30.Done)

	e.addMember(e.personal(e.a), e.b)
	_, err = e.ops.SkipTask(e.ctx, e.b, mine.ID.String(), wire.CompleteRequest{})
	require.NoError(t, err)
	r := e.record(e.a, mine.ID)
	assert.Equal(t, wire.RecordWindow{From: today, Done: 1, Skipped: 1}, r.Last30, "another member's skip is the task's")
}

// The day an event was written is read in the account's zone.
func TestTaskRecordReadsDaysInTheAccountsZone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	far := e.tdb.NewUser(t, "Pacific/Kiritimati")
	task := e.mustCreate(far, wire.TaskCreate{Title: "far", DueDate: datep(mustDate(t, 2026, 1, 5)), RRule: strp("FREQ=DAILY"),
		RepeatMode: strp("schedule"), OverdueMode: strp("stay")})
	// Done at 11:00 UTC three days ago: 01:00 the next day in Kiritimati,
	// fourteen hours ahead.
	var want wire.Date
	require.NoError(t, e.tdb.Owner.QueryRow(e.ctx, `
		WITH at AS (SELECT date_trunc('day', now() AT TIME ZONE 'UTC') - interval '3 days' + interval '11 hours' AS utc)
		INSERT INTO gray.task_events (task_id, project_id, kind, occurrence_date, actor_id, occurred_at, rolled_forward)
		SELECT t.id, t.project_id, 'completed', DATE '2026-01-05', $2, (SELECT utc FROM at) AT TIME ZONE 'UTC', false
		FROM gray.tasks t WHERE t.id = $1
		RETURNING (occurred_at AT TIME ZONE 'Pacific/Kiritimati')::date`, task.ID, far).Scan(&want))
	r := e.record(far, task.ID)
	require.NotNil(t, r.LastDone)
	assert.Equal(t, want, *r.LastDone)
	var utcDay wire.Date
	require.NoError(t, e.tdb.Owner.QueryRow(e.ctx, `SELECT (occurred_at AT TIME ZONE 'UTC')::date FROM gray.task_events
		WHERE task_id = $1`, task.ID).Scan(&utcDay))
	assert.Equal(t, addDays(t, utcDay, 1), *r.LastDone, "the next day there")
}
