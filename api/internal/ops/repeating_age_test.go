package ops_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// A bump_next task must be one roll-forward can move: its rule needs an
// occurrence on or after today, found from the due date, not only one after
// the due date. And no repeating task may be due more than 50 years before
// today. Both are checked on create and on an update that changes the rule,
// the due date or the overdue mode.
func TestRepeatingTasksRollForwardCanMove(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	past := addDays(t, today, -30)
	ended := "FREQ=WEEKLY;UNTIL=" + until(addDays(t, today, -10))
	fiftyYears, err := wire.NewDate(today.Time().AddDate(-50, 0, 0).Date())
	require.NoError(t, err)
	tooOld := addDays(t, fiftyYears, -1)

	// The rule goes on past the due date but ends before today.
	_, err = e.ops.CreateTask(e.ctx, e.a, wire.TaskCreate{Title: "t", DueDate: &past, RRule: &ended, OverdueMode: strp("bump_next")})
	requireField(t, err, "rrule", "on or after today")
	// The case the review found: a daily bump_next rule due 1950-01-01.
	long := mustDate(t, 1950, 1, 1)
	_, err = e.ops.CreateTask(e.ctx, e.a, wire.TaskCreate{Title: "t", DueDate: &long, RRule: strp("FREQ=DAILY"), OverdueMode: strp("bump_next")})
	requireField(t, err, "due_date", "50 years")
	// More than 50 years before today, whatever the overdue mode.
	_, err = e.ops.CreateTask(e.ctx, e.a, wire.TaskCreate{Title: "t", DueDate: &tooOld, RRule: strp("FREQ=YEARLY")})
	requireField(t, err, "due_date", "50 years")
	assert.Zero(t, e.ownerCount(`SELECT count(*) FROM gray.tasks`))

	// Exactly 50 years is fine, bump_next included; so is a one-off due
	// long ago, and a stay task whose rule has ended.
	ok := e.mustCreate(e.a, wire.TaskCreate{Title: "old", DueDate: &fiftyYears, RRule: strp("FREQ=DAILY"), OverdueMode: strp("bump_next")})
	e.mustCreate(e.a, wire.TaskCreate{Title: "one-off", DueDate: &tooOld})
	stay := e.mustCreate(e.a, wire.TaskCreate{Title: "stay", DueDate: &past, RRule: &ended})

	// On update.
	_, err = e.ops.UpdateTask(e.ctx, e.a, ok.ID.String(), wire.TaskPatch{DueDate: wire.Some(tooOld)})
	requireField(t, err, "due_date", "50 years")
	_, err = e.ops.UpdateTask(e.ctx, e.a, stay.ID.String(), wire.TaskPatch{OverdueMode: wire.Some("bump_next")})
	requireField(t, err, "rrule", "on or after today")
	_, err = e.ops.UpdateTask(e.ctx, e.a, ok.ID.String(), wire.TaskPatch{RRule: wire.Some(ended)})
	requireField(t, err, "rrule")

	// The old bump_next task, unchanged, rolls to today.
	n, err := e.ops.RollOverdue(e.ctx, e.a)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	got := e.get(e.a, ok.ID.String())
	assert.Equal(t, "FREQ=DAILY", *got.RRule)
	assert.Equal(t, today, *got.DueDate)
}
