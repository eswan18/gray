package ops_test

import (
	"context"
	"fmt"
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

// The messages of the action refusals the tests look for.
const (
	changed       = "This occurrence was already completed or the task has changed"
	nothingToUndo = "Nothing to undo"
)

// requireRefused asserts that err is a VALIDATION_ERROR whose message
// contains msg, and that it shows nothing internal.
func requireRefused(t *testing.T, err error, msg string) *ops.Error {
	t.Helper()
	e := requireCode(t, err, ops.CodeValidation)
	assert.Contains(t, e.Message, msg)
	shown := e.Message + fmt.Sprint(e.Fields)
	assert.NotContains(t, shown, "_check")
	assert.NotContains(t, shown, "_key")
	assert.NotContains(t, shown, "gray.")
	return e
}

func (e *env) complete(user uuid.UUID, ref string, on *wire.Date) (wire.Task, error) {
	return e.ops.CompleteTask(e.ctx, user, ref, wire.CompleteRequest{OccurrenceDate: on})
}

func (e *env) skip(user uuid.UUID, ref string, on *wire.Date) (wire.Task, error) {
	return e.ops.SkipTask(e.ctx, user, ref, wire.CompleteRequest{OccurrenceDate: on})
}

// get reads a task as user and fails the test on error.
func (e *env) get(user uuid.UUID, ref string) wire.Task {
	e.t.Helper()
	task, err := e.ops.GetTask(e.ctx, user, ref)
	require.NoError(e.t, err)
	return task
}

// label makes a label in project as user.
func (e *env) label(user, project uuid.UUID, name string) wire.Label {
	e.t.Helper()
	l, err := e.ops.CreateLabel(e.ctx, user, project, wire.LabelCreate{Name: name})
	require.NoError(e.t, err)
	return l
}

// liveLinks counts a task's live task_labels rows, as the owner, which sees
// every row, including links to deleted labels that the view hides.
func (e *env) liveLinks(taskID uuid.UUID) int {
	e.t.Helper()
	return e.ownerCount(`SELECT count(*) FROM gray.task_labels WHERE task_id = $1 AND deleted_at IS NULL`, taskID)
}

// --- Complete ---

func TestCompleteOneOff(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	due := addDays(t, e.today(e.a), 2)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "once", DueDate: &due})

	before := time.Now()
	done, err := e.complete(e.a, task.ShortID, nil)
	require.NoError(t, err)
	require.NotNil(t, done.CompletedAt)
	assert.Equal(t, time.UTC, done.CompletedAt.Location())
	assert.WithinDuration(t, before, *done.CompletedAt, time.Minute)
	assert.Equal(t, due, *done.DueDate)
	assert.Equal(t, []event{{"completed", due.String(), e.a}}, e.events(task.ID))
	assert.Equal(t, done, e.get(e.a, task.ShortID))

	// Again, with or without its date: refused, and nothing changes.
	_, err = e.complete(e.a, task.ShortID, nil)
	requireRefused(t, err, changed)
	_, err = e.complete(e.a, task.ID.String(), &due)
	requireRefused(t, err, changed)
	assert.Len(t, e.events(task.ID), 1)
	assert.Equal(t, done, e.get(e.a, task.ShortID))

	// A one-off with no due date has no occurrence to name, and its event has
	// no occurrence date.
	undated := e.mustCreate(e.a, wire.TaskCreate{Title: "undated"})
	_, err = e.complete(e.a, undated.ID.String(), &due)
	requireRefused(t, err, changed)
	assert.Empty(t, e.events(undated.ID))
	_, err = e.complete(e.a, undated.ID.String(), nil)
	require.NoError(t, err)
	assert.Equal(t, []event{{"completed", "", e.a}}, e.events(undated.ID))

	// Neither is in the default list.
	assert.Empty(t, e.list(e.a, wire.TaskListParams{}))
}

// With ops.NamedOccurrence, as the MCP server calls them (MCP design 9), a
// completion or a skip of a task with a due date must name its occurrence:
// null is refused on occurrence_date, after the guard, and nothing changes.
// A named occurrence acts as it does without the option, and an undated
// one-off, which has no occurrence to name, is completed by null.
func TestNamedOccurrence(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	named := ops.NamedOccurrence()
	today := e.today(e.a)
	due := addDays(t, today, 2)
	oneOff := e.mustCreate(e.a, wire.TaskCreate{Title: "once", DueDate: &due})
	daily := e.mustCreate(e.a, wire.TaskCreate{Title: "daily", DueDate: &today, RRule: strp("FREQ=DAILY"),
		RepeatMode: strp("schedule")})
	undated := e.mustCreate(e.a, wire.TaskCreate{Title: "undated"})
	// Each as it is with all three made: a short id read as its task was
	// made can be shared by a task made after it.
	oneOff, daily, undated = e.get(e.a, oneOff.ID.String()), e.get(e.a, daily.ID.String()), e.get(e.a, undated.ID.String())
	refuse := func(t *testing.T, err error, task wire.Task) {
		t.Helper()
		f := requireField(t, err, "occurrence_date")
		assert.Equal(t, "Invalid request", f.Message)
		assert.Equal(t, map[string][]string{"occurrence_date": {"this task is due " + task.DueDate.String() +
			"; give it as occurrence_date"}}, f.Fields)
		assert.Equal(t, task, e.get(e.a, task.ShortID), "nothing changed")
		assert.Empty(t, e.events(task.ID), "nothing was logged")
	}

	for _, task := range []wire.Task{oneOff, daily} {
		_, err := e.ops.CompleteTask(e.ctx, e.a, task.ShortID, wire.CompleteRequest{}, named)
		refuse(t, err, task)
	}
	_, err := e.ops.SkipTask(e.ctx, e.a, daily.ShortID, wire.CompleteRequest{}, named)
	refuse(t, err, daily)

	// Named, each acts as without the option; the same call again is the
	// guard's refusal, not this one's.
	done, err := e.ops.CompleteTask(e.ctx, e.a, oneOff.ShortID, wire.CompleteRequest{OccurrenceDate: &due}, named)
	require.NoError(t, err)
	require.NotNil(t, done.CompletedAt)
	for _, on := range []*wire.Date{&due, nil} {
		_, err = e.ops.CompleteTask(e.ctx, e.a, oneOff.ShortID, wire.CompleteRequest{OccurrenceDate: on}, named)
		requireRefused(t, err, changed)
	}
	assert.Equal(t, []event{{"completed", due.String(), e.a}}, e.events(oneOff.ID))

	tomorrow := addDays(t, today, 1)
	skipped, err := e.ops.SkipTask(e.ctx, e.a, daily.ShortID, wire.CompleteRequest{OccurrenceDate: &today}, named)
	require.NoError(t, err)
	assert.Equal(t, tomorrow, *skipped.DueDate)
	_, err = e.ops.SkipTask(e.ctx, e.a, daily.ShortID, wire.CompleteRequest{OccurrenceDate: &today}, named)
	requireRefused(t, err, changed)
	completed, err := e.ops.CompleteTask(e.ctx, e.a, daily.ShortID, wire.CompleteRequest{OccurrenceDate: &tomorrow}, named)
	require.NoError(t, err)
	assert.Equal(t, addDays(t, today, 2), *completed.DueDate)
	assert.Equal(t, []event{{"skipped", today.String(), e.a}, {"completed", tomorrow.String(), e.a}}, e.events(daily.ID))

	// An undated one-off is completed by null, and only once; a skip of it
	// is refused as a one-off's is.
	_, err = e.ops.SkipTask(e.ctx, e.a, undated.ShortID, wire.CompleteRequest{}, named)
	requireRefused(t, err, "Only a repeating task can be skipped")
	finished, err := e.ops.CompleteTask(e.ctx, e.a, undated.ShortID, wire.CompleteRequest{}, named)
	require.NoError(t, err)
	require.NotNil(t, finished.CompletedAt)
	_, err = e.ops.CompleteTask(e.ctx, e.a, undated.ShortID, wire.CompleteRequest{}, named)
	requireRefused(t, err, changed)

	// Without the option, null is the current occurrence, as before.
	plain := e.mustCreate(e.a, wire.TaskCreate{Title: "plain", DueDate: &due})
	_, err = e.ops.CompleteTask(e.ctx, e.a, plain.ShortID, wire.CompleteRequest{})
	require.NoError(t, err)
	assert.Equal(t, []event{{"completed", due.String(), e.a}}, e.events(plain.ID))
}

// Each repeat mode moves the due date as the matching row of the rules
// package's table does (design section 8.2), with one completed event for
// the occurrence completed. The due time, the lead and the modes stay, and
// is_ready follows the new date.
func TestCompleteRepeatingModes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	at := mustTimeOfDay(t, 9, 30)
	in2 := strings.ToUpper(addDays(t, today, 2).Time().Weekday().String()[:2])
	cases := []struct {
		name, rule, mode string
		due, want        int // days from today
	}{
		{"schedule may stay in the past", "FREQ=WEEKLY;INTERVAL=2", "schedule", -30, -16},
		{"after_today moves past today", "FREQ=WEEKLY;INTERVAL=2", "after_today", -30, 12},
		{"after_today completed early still advances", "FREQ=WEEKLY", "after_today", 3, 10},
		{"from_completion re-anchors at today", "FREQ=DAILY;INTERVAL=14", "from_completion", 19, 14},
		{"from_completion with a BY part is after_today", "FREQ=WEEKLY;BYDAY=" + in2, "from_completion", 2, 9},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			due := addDays(t, today, tc.due)
			task := e.mustCreate(e.a, wire.TaskCreate{Title: tc.name, DueDate: &due, DueTime: &at, RRule: &tc.rule,
				RepeatMode: &tc.mode, ReadyLeadDays: intp(5), OverdueMode: strp("stay")})
			got, err := e.complete(e.a, task.ShortID, &due)
			require.NoError(t, err)
			assert.Equal(t, addDays(t, today, tc.want), *got.DueDate)
			assert.Nil(t, got.CompletedAt)
			assert.Equal(t, at, *got.DueTime)
			assert.Equal(t, 5, *got.ReadyLeadDays)
			assert.Equal(t, tc.mode, *got.RepeatMode)
			assert.Equal(t, tc.rule, *got.RRule)
			assert.Equal(t, "stay", got.OverdueMode)
			assert.Equal(t, tc.want-5 <= 0, got.IsReady, "ready from five days before the new due date")
			assert.Equal(t, []event{{"completed", due.String(), e.a}}, e.events(task.ID))
		})
	}
}

// A from_completion task re-anchors at today, so a second completion on the
// same day, sent without occurrence_date, would leave the due date where the
// first put it and log a second completion of nothing. It is refused, as a
// completion of an occurrence already completed is, and changes nothing.
// After a reopen, or on a task never completed, a completion that leaves the
// due date where it is is still a completion.
func TestCompleteFromCompletionTwiceInADay(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	tomorrow := addDays(t, today, 1)
	rule, mode := "FREQ=DAILY", "from_completion"
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "daily", DueDate: &today, RRule: &rule, RepeatMode: &mode})

	got, err := e.complete(e.a, task.ShortID, nil)
	require.NoError(t, err)
	assert.Equal(t, tomorrow, *got.DueDate)
	_, err = e.complete(e.a, task.ShortID, nil)
	requireRefused(t, err, changed)
	assert.Equal(t, tomorrow, *e.get(e.a, task.ShortID).DueDate)
	assert.Equal(t, []event{{"completed", today.String(), e.a}}, e.events(task.ID))

	// Reopened, it can be completed again, once.
	_, err = e.ops.ReopenTask(e.ctx, e.a, task.ShortID)
	require.NoError(t, err)
	got, err = e.complete(e.a, task.ShortID, nil)
	require.NoError(t, err)
	assert.Equal(t, tomorrow, *got.DueDate)
	_, err = e.complete(e.a, task.ShortID, nil)
	requireRefused(t, err, changed)
	assert.Len(t, e.events(task.ID), 3)

	// A task due tomorrow that was never completed: completing it today
	// leaves it due tomorrow, as the rule says, and is logged.
	early := e.mustCreate(e.a, wire.TaskCreate{Title: "early", DueDate: &tomorrow, RRule: &rule, RepeatMode: &mode})
	got, err = e.complete(e.a, early.ShortID, nil)
	require.NoError(t, err)
	assert.Equal(t, tomorrow, *got.DueDate)
	assert.Equal(t, []event{{"completed", tomorrow.String(), e.a}}, e.events(early.ID))
}

// The refusal above holds only while the task's last completion stands as
// it left it (design 8.2: "the task's last completion, with no edit
// since"). A from_completion task edited after today's completion, or whose
// latest event is a skip rather than a completion, is completed again,
// though the completion leaves its due date where it is, and the completion
// is logged.
func TestCompleteFromCompletionAgainAfterAnEditOrASkip(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	tomorrow := addDays(t, today, 1)
	rule, mode := "FREQ=DAILY", "from_completion"

	// Completed, then edited: the edit is a change since the completion.
	edited := e.mustCreate(e.a, wire.TaskCreate{Title: "edited", DueDate: &today, RRule: &rule, RepeatMode: &mode})
	got, err := e.complete(e.a, edited.ShortID, nil)
	require.NoError(t, err)
	assert.Equal(t, tomorrow, *got.DueDate)
	_, err = e.ops.UpdateTask(e.ctx, e.a, edited.ShortID, wire.TaskPatch{Title: wire.Some("renamed")})
	require.NoError(t, err)
	got, err = e.complete(e.a, edited.ShortID, nil)
	require.NoError(t, err, "the task was edited since its completion, so this completion counts")
	assert.Equal(t, tomorrow, *got.DueDate)
	assert.Equal(t, []event{{"completed", today.String(), e.a}, {"completed", tomorrow.String(), e.a}}, e.events(edited.ID))
	// With no edit since that completion, the next one is refused again.
	_, err = e.complete(e.a, edited.ShortID, nil)
	requireRefused(t, err, changed)
	assert.Len(t, e.events(edited.ID), 2)

	// Skipped, then completed: the latest event is a skip, not a completion.
	skipped := e.mustCreate(e.a, wire.TaskCreate{Title: "skipped", DueDate: &today, RRule: &rule, RepeatMode: &mode})
	got, err = e.skip(e.a, skipped.ShortID, nil)
	require.NoError(t, err)
	assert.Equal(t, tomorrow, *got.DueDate)
	got, err = e.complete(e.a, skipped.ShortID, nil)
	require.NoError(t, err, "the latest event is a skip, so this completion counts")
	assert.Equal(t, tomorrow, *got.DueDate)
	assert.Equal(t, []event{{"skipped", today.String(), e.a}, {"completed", tomorrow.String(), e.a}}, e.events(skipped.ID))
}

// A stored rule the rules package cannot read, as one written by other
// means could be, is the caller's to change: complete and skip refuse it
// with a VALIDATION_ERROR on rrule, never a server error, and change
// nothing.
func TestActionsRefuseAnUnreadableStoredRule(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "daily", DueDate: &today, RRule: strp("FREQ=DAILY"), OverdueMode: strp("stay")})
	// COUNT is a part the server refuses and the database does not.
	_, err := e.tdb.Owner.Exec(e.ctx, `UPDATE gray.tasks SET rrule = 'FREQ=DAILY;COUNT=3' WHERE id = $1`, task.ID)
	require.NoError(t, err)
	before := e.get(e.a, task.ShortID)

	const unusable = "this task's repeat rule cannot be used; change it first"
	_, err = e.complete(e.a, task.ShortID, nil)
	requireField(t, err, "rrule", unusable)
	_, err = e.complete(e.a, task.ShortID, &today)
	requireField(t, err, "rrule", unusable)
	_, err = e.skip(e.a, task.ShortID, nil)
	requireField(t, err, "rrule", unusable)
	assert.Empty(t, e.events(task.ID))
	assert.Equal(t, before, e.get(e.a, task.ShortID))
}

// A rule with no occurrence after the one completed ends the task: it is
// completed, its due date stays, and it can be neither completed nor
// skipped again.
func TestCompleteEndsARuleThatHasNoMoreOccurrences(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	due := addDays(t, e.today(e.a), -1)
	rule := "FREQ=DAILY;UNTIL=" + until(due)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "last", DueDate: &due, RRule: &rule})

	got, err := e.complete(e.a, task.ShortID, &due)
	require.NoError(t, err)
	require.NotNil(t, got.CompletedAt)
	assert.Equal(t, due, *got.DueDate)
	assert.True(t, got.IsRecurring)
	assert.Equal(t, []event{{"completed", due.String(), e.a}}, e.events(task.ID))

	_, err = e.complete(e.a, task.ShortID, nil)
	requireRefused(t, err, changed)
	_, err = e.skip(e.a, task.ShortID, nil)
	requireRefused(t, err, changed)
	assert.Len(t, e.events(task.ID), 1)
}

// A request naming an occurrence that is not the task's current due date
// changes nothing.
func TestCompleteWithAStaleOccurrence(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "daily", DueDate: &today, RRule: strp("FREQ=DAILY")})

	yesterday := addDays(t, today, -1)
	_, err := e.complete(e.a, task.ShortID, &yesterday)
	requireRefused(t, err, changed)
	assert.Equal(t, task, e.get(e.a, task.ShortID), "not even updated_at changes")
	assert.Empty(t, e.events(task.ID))

	got, err := e.complete(e.a, task.ShortID, &today)
	require.NoError(t, err)
	assert.Equal(t, addDays(t, today, 1), *got.DueDate)

	// The same request again is now stale.
	_, err = e.complete(e.a, task.ShortID, &today)
	requireRefused(t, err, changed)
	assert.Len(t, e.events(task.ID), 1)
	assert.Equal(t, got, e.get(e.a, task.ShortID))

	// With no occurrence date, the current one is completed.
	got, err = e.complete(e.a, task.ShortID, nil)
	require.NoError(t, err)
	assert.Equal(t, addDays(t, today, 2), *got.DueDate)
	assert.Len(t, e.events(task.ID), 2)
}

// Review Focus 1: the same task completed many times at once, as by a
// double click or by two clients, advances once. Every other request is
// refused, not applied to the next occurrence.
func TestCompleteConcurrently(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	repeating := e.mustCreate(e.a, wire.TaskCreate{Title: "daily", DueDate: &today, RRule: strp("FREQ=DAILY")})
	once := e.mustCreate(e.a, wire.TaskCreate{Title: "once"})

	const n = 12
	race := func(ref string, on *wire.Date) (succeeded, refused int) {
		errs := make(chan error, n)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, err := e.complete(e.a, ref, on)
				errs <- err
			}()
		}
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			if err == nil {
				succeeded++
				continue
			}
			requireRefused(t, err, changed)
			refused++
		}
		return succeeded, refused
	}

	succeeded, refused := race(repeating.ID.String(), &today)
	assert.Equal(t, 1, succeeded)
	assert.Equal(t, n-1, refused)
	assert.Equal(t, []event{{"completed", today.String(), e.a}}, e.events(repeating.ID))
	assert.Equal(t, addDays(t, today, 1).String(), e.dueDate(repeating.ID))

	// A one-off, completed with no occurrence date, is completed once.
	succeeded, refused = race(once.ShortID, nil)
	assert.Equal(t, 1, succeeded)
	assert.Equal(t, n-1, refused)
	assert.Equal(t, []event{{"completed", "", e.a}}, e.events(once.ID))
}

// A completion and roll-forward of the same overdue task at once advance it
// once between them: either the completion wins, and the task, no longer
// overdue, is not rolled, or the roll wins, and the completion of the
// occurrence the roll skipped is refused.
func TestCompleteRacesTheRoll(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	due := addDays(t, today, -3)
	var tasks []wire.Task
	for i := range 12 {
		tasks = append(tasks, e.mustCreate(e.a, wire.TaskCreate{Title: fmt.Sprint("t", i), DueDate: &due,
			RRule: strp("FREQ=DAILY"), RepeatMode: strp("after_today"), OverdueMode: strp("bump_next")}))
	}
	results := make([]error, len(tasks))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, task := range tasks {
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, results[i] = e.complete(e.a, task.ID.String(), &due)
		}()
		go func() {
			defer wg.Done()
			<-start
			_, err := e.ops.RollOverdue(e.ctx, e.a)
			assert.NoError(t, err)
		}()
	}
	close(start)
	wg.Wait()

	won := 0
	for i, task := range tasks {
		evs := e.events(task.ID)
		require.Len(t, evs, 1, task.Title)
		if results[i] == nil {
			won++
			assert.Equal(t, event{"completed", due.String(), e.a}, evs[0], task.Title)
			assert.Equal(t, addDays(t, today, 1).String(), e.dueDate(task.ID), task.Title)
		} else {
			requireRefused(t, results[i], changed)
			assert.Equal(t, event{"skipped", due.String(), e.a}, evs[0], task.Title)
			assert.Equal(t, today.String(), e.dueDate(task.ID), task.Title)
		}
	}
	t.Logf("the completion won %d of %d races", won, len(tasks))
}

// Review Focus 3: "today" is the user's. A user in Pacific/Kiritimati
// (UTC+14) or Pacific/Pago_Pago (UTC-11) completing an after_today task
// moves it to the day after their own today. The two zones are 25 hours
// apart, so at any moment at least one of them is on another date than UTC.
func TestCompleteUsesTheUsersToday(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	utcToday := e.today(e.a)
	differs := false
	for _, zone := range []string{"Pacific/Kiritimati", "Pacific/Pago_Pago"} {
		user := e.tdb.NewUser(t, zone)
		today := e.today(user)
		differs = differs || today != utcToday
		due := addDays(t, today, -5)
		task := e.mustCreate(user, wire.TaskCreate{Title: zone, DueDate: &due, RRule: strp("FREQ=DAILY"),
			RepeatMode: strp("after_today")})
		got, err := e.complete(user, task.ShortID, &due)
		require.NoError(t, err)
		assert.Equal(t, addDays(t, today, 1), *got.DueDate, zone)
	}
	assert.True(t, differs, "one of the zones is on another date than UTC")
}

// An action that finds an event of the task stamped at or after its own
// start is refused: a request that began later took the task's lock first,
// and an event from this one would sort before that one's, so "the most
// recent event", which reopen undoes, would be the wrong one. The roll
// leaves such a task alone for the same reason.
func TestActionsRefuseATaskWithANewerEvent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "daily", DueDate: &today, RRule: strp("FREQ=DAILY")})
	_, err := e.complete(e.a, task.ShortID, &today)
	require.NoError(t, err)
	// A completed event an hour from now, which the owner may stamp.
	future := func(taskID uuid.UUID, kind string, on wire.Date) {
		_, err := e.tdb.Owner.Exec(e.ctx, `
			INSERT INTO gray.task_events (task_id, project_id, kind, occurrence_date, actor_id, occurred_at)
			SELECT id, project_id, $2, $3::date, created_by, now() + interval '1 hour' FROM gray.tasks WHERE id = $1`,
			taskID, kind, on.String())
		require.NoError(t, err)
	}
	future(task.ID, "completed", addDays(t, today, -7))

	_, err = e.complete(e.a, task.ShortID, nil)
	requireRefused(t, err, changed)
	_, err = e.skip(e.a, task.ShortID, nil)
	requireRefused(t, err, changed)
	// Without the check, reopen would restore the newer event's date.
	_, err = e.ops.ReopenTask(e.ctx, e.a, task.ShortID)
	requireRefused(t, err, "changed")
	assert.Equal(t, addDays(t, today, 1).String(), e.dueDate(task.ID))
	assert.Len(t, e.events(task.ID), 2)

	overdue := addDays(t, today, -3)
	bump := e.mustCreate(e.a, wire.TaskCreate{Title: "bump", DueDate: &overdue, RRule: strp("FREQ=DAILY"),
		OverdueMode: strp("bump_next")})
	future(bump.ID, "skipped", addDays(t, today, -9))
	n, err := e.ops.RollOverdue(e.ctx, e.a)
	require.NoError(t, err)
	assert.Zero(t, n)
	assert.Equal(t, overdue.String(), e.dueDate(bump.ID))
}

// --- Skip ---

func TestSkip(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)

	// Skipping advances as schedule does, whatever the repeat mode: after_today
	// would have gone past today.
	due := addDays(t, today, -14)
	weekly := e.mustCreate(e.a, wire.TaskCreate{Title: "weekly", DueDate: &due, RRule: strp("FREQ=WEEKLY"),
		RepeatMode: strp("after_today")})
	got, err := e.skip(e.a, weekly.ShortID, &due)
	require.NoError(t, err)
	assert.Equal(t, addDays(t, today, -7), *got.DueDate)
	assert.Nil(t, got.CompletedAt)
	assert.Equal(t, []event{{"skipped", due.String(), e.a}}, e.events(weekly.ID))

	// A stale occurrence is refused.
	_, err = e.skip(e.a, weekly.ShortID, &due)
	requireRefused(t, err, changed)
	assert.Len(t, e.events(weekly.ID), 1)

	// A one-off cannot be skipped.
	once := e.mustCreate(e.a, wire.TaskCreate{Title: "once", DueDate: &today})
	_, err = e.skip(e.a, once.ShortID, nil)
	requireRefused(t, err, "repeating")
	assert.Empty(t, e.events(once.ID))

	// Nor can a task whose rule has no later occurrence: it is to be
	// completed or deleted instead.
	last := e.mustCreate(e.a, wire.TaskCreate{Title: "last", DueDate: &today, RRule: strp("FREQ=DAILY;UNTIL=" + until(today))})
	_, err = e.skip(e.a, last.ShortID, &today)
	requireRefused(t, err, "no later occurrence")
	assert.Equal(t, last, e.get(e.a, last.ShortID))
	assert.Empty(t, e.events(last.ID))
}

// --- Reopen ---

func TestReopenOneOff(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	due := addDays(t, e.today(e.a), 1)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "once", DueDate: &due})

	// An incomplete one-off has nothing to undo.
	_, err := e.ops.ReopenTask(e.ctx, e.a, task.ShortID)
	requireRefused(t, err, nothingToUndo)

	_, err = e.complete(e.a, task.ShortID, nil)
	require.NoError(t, err)
	got, err := e.ops.ReopenTask(e.ctx, e.a, task.ShortID)
	require.NoError(t, err)
	assert.Nil(t, got.CompletedAt)
	assert.Equal(t, due, *got.DueDate)
	assert.Equal(t, []event{{"completed", due.String(), e.a}, {"reopened", due.String(), e.a}}, e.events(task.ID))
	assert.Equal(t, []uuid.UUID{task.ID}, taskIDs(e.list(e.a, wire.TaskListParams{})))

	_, err = e.ops.ReopenTask(e.ctx, e.a, task.ShortID)
	requireRefused(t, err, nothingToUndo)
	assert.Len(t, e.events(task.ID), 2)
}

// Reopening an active repeating task undoes exactly one completion: the due
// date returns to that completion's occurrence, and a second reopen, or one
// after a skip or a roll-forward, has nothing to undo.
func TestReopenRepeating(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	due := addDays(t, today, -2)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "daily", DueDate: &due, RRule: strp("FREQ=DAILY")})

	_, err := e.ops.ReopenTask(e.ctx, e.a, task.ShortID)
	requireRefused(t, err, nothingToUndo)

	_, err = e.complete(e.a, task.ShortID, &due)
	require.NoError(t, err)
	got, err := e.ops.ReopenTask(e.ctx, e.a, task.ShortID)
	require.NoError(t, err)
	assert.Equal(t, due, *got.DueDate)
	assert.Nil(t, got.CompletedAt)
	assert.Equal(t, []event{{"completed", due.String(), e.a}, {"reopened", due.String(), e.a}}, e.events(task.ID))

	_, err = e.ops.ReopenTask(e.ctx, e.a, task.ShortID)
	requireRefused(t, err, nothingToUndo)
	assert.Equal(t, due.String(), e.dueDate(task.ID))

	// Two completions, then a reopen, steps back one.
	_, err = e.complete(e.a, task.ShortID, nil)
	require.NoError(t, err)
	_, err = e.complete(e.a, task.ShortID, nil)
	require.NoError(t, err)
	assert.Equal(t, today.String(), e.dueDate(task.ID))
	got, err = e.ops.ReopenTask(e.ctx, e.a, task.ShortID)
	require.NoError(t, err)
	assert.Equal(t, addDays(t, today, -1), *got.DueDate)
	_, err = e.ops.ReopenTask(e.ctx, e.a, task.ShortID)
	requireRefused(t, err, nothingToUndo)

	// After a skip there is nothing to undo.
	_, err = e.skip(e.a, task.ShortID, nil)
	require.NoError(t, err)
	_, err = e.ops.ReopenTask(e.ctx, e.a, task.ShortID)
	requireRefused(t, err, nothingToUndo)
	assert.Equal(t, today.String(), e.dueDate(task.ID))
}

func TestReopenAfterARollIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	due := addDays(t, today, -3)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "bump", DueDate: &due, RRule: strp("FREQ=DAILY"),
		OverdueMode: strp("bump_next")})
	n, err := e.ops.RollOverdue(e.ctx, e.a)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	_, err = e.ops.ReopenTask(e.ctx, e.a, task.ShortID)
	requireRefused(t, err, nothingToUndo)
	assert.Equal(t, today.String(), e.dueDate(task.ID))
	assert.Equal(t, []event{{"skipped", due.String(), e.a}}, e.events(task.ID))
}

// A repeating task whose rule ended when it was completed is reopened by
// clearing completed_at; its due date never moved.
func TestReopenAnEndedRepeatingTask(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	due := addDays(t, e.today(e.a), -1)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "last", DueDate: &due, RRule: strp("FREQ=DAILY;UNTIL=" + until(due))})
	_, err := e.complete(e.a, task.ShortID, &due)
	require.NoError(t, err)

	got, err := e.ops.ReopenTask(e.ctx, e.a, task.ShortID)
	require.NoError(t, err)
	assert.Nil(t, got.CompletedAt)
	assert.Equal(t, due, *got.DueDate)
	assert.Equal(t, []event{{"completed", due.String(), e.a}, {"reopened", due.String(), e.a}}, e.events(task.ID))

	_, err = e.ops.ReopenTask(e.ctx, e.a, task.ShortID)
	requireRefused(t, err, nothingToUndo)
}

// --- Move ---

// A task with labels, a comment and an event moves to another of the
// caller's projects: its labels are removed, every live link included, and
// named in the result; its comments and history come with it.
func TestMoveTask(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	pa := e.personal(e.a)
	work := e.newProject(e.a, "Work")
	urgent, home, gone := e.label(e.a, pa, "urgent"), e.label(e.a, pa, "home"), e.label(e.a, pa, "gone")
	today := e.today(e.a)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "t", DueDate: &today, RRule: strp("FREQ=DAILY"),
		LabelIDs: []uuid.UUID{urgent.ID, home.ID, gone.ID}})
	// A live link to a deleted label, which the view does not show but which
	// would still hold the task in its project, as one left by deleting a
	// label before DeleteLabel removed links would.
	e.asUser(e.a, func(tx pgx.Tx) error {
		_, err := tx.Exec(e.ctx, `UPDATE gray.labels SET deleted_at = now() WHERE id = $1`, gone.ID)
		return err
	})
	require.Equal(t, 3, e.liveLinks(task.ID))
	comment, err := e.ops.CreateComment(e.ctx, e.a, task.ShortID, wire.CommentCreate{Body: "note"})
	require.NoError(t, err)
	_, err = e.complete(e.a, task.ShortID, &today)
	require.NoError(t, err)

	// B's project, a deleted one and an id that is no project are not
	// found, and nothing changes, the labels included.
	deleted := e.newProject(e.a, "Deleted")
	require.NoError(t, errOf(e.ops.DeleteProject(e.ctx, e.a, deleted)))
	for _, p := range []uuid.UUID{e.personal(e.b), deleted, uuid.New()} {
		_, err := e.ops.MoveTask(e.ctx, e.a, task.ShortID, wire.MoveRequest{ProjectID: p})
		requireNotFound(t, err)
	}
	assert.Equal(t, 3, e.liveLinks(task.ID))
	assert.Equal(t, []string{"home", "urgent"}, e.get(e.a, task.ShortID).Labels)
	// B cannot move A's task, even into B's own project.
	_, err = e.ops.MoveTask(e.ctx, e.b, task.ID.String(), wire.MoveRequest{ProjectID: e.personal(e.b)})
	requireNotFound(t, err)
	// A project is required.
	_, err = e.ops.MoveTask(e.ctx, e.a, task.ShortID, wire.MoveRequest{})
	requireField(t, err, "project_id")
	assert.Equal(t, pa, e.get(e.a, task.ShortID).ProjectID)

	res, err := e.ops.MoveTask(e.ctx, e.a, task.ShortID, wire.MoveRequest{ProjectID: work})
	require.NoError(t, err)
	assert.Equal(t, work, res.Task.ProjectID)
	assert.Equal(t, "Work", res.Task.ProjectName)
	assert.Empty(t, res.Task.Labels)
	assert.Empty(t, res.Task.LabelIDs)
	assert.Equal(t, []string{"home", "urgent"}, res.RemovedLabels)
	assert.Equal(t, res.Task, e.get(e.a, task.ShortID))
	// Every link is retired, and the retired rows went with the task.
	assert.Zero(t, e.liveLinks(task.ID))
	assert.Equal(t, 3, e.ownerCount(`SELECT count(*) FROM gray.task_labels WHERE task_id = $1 AND project_id = $2`, task.ID, work))
	// Its comment and its history are still there.
	comments, err := e.ops.ListComments(e.ctx, e.a, task.ShortID, wire.ListParams{})
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{comment.ID}, []uuid.UUID{comments[0].ID})
	evs, err := e.ops.ListTaskEvents(e.ctx, e.a, task.ShortID, wire.ListParams{})
	require.NoError(t, err)
	require.Len(t, evs, 1)
	assert.Equal(t, "completed", evs[0].Kind)
	assert.Equal(t, 1, e.ownerCount(`SELECT count(*) FROM gray.task_events WHERE task_id = $1 AND project_id = $2`, task.ID, work))

	// The old project's labels are refused now; the new one's are fine.
	_, err = e.ops.SetTaskLabels(e.ctx, e.a, task.ShortID, []uuid.UUID{urgent.ID})
	requireField(t, err, "label_ids")
	w := e.label(e.a, work, "w")
	_, err = e.ops.SetTaskLabels(e.ctx, e.a, task.ShortID, []uuid.UUID{w.ID})
	require.NoError(t, err)

	// Moving to the project it is in changes nothing and removes nothing.
	before := e.get(e.a, task.ShortID)
	res, err = e.ops.MoveTask(e.ctx, e.a, task.ShortID, wire.MoveRequest{ProjectID: work})
	require.NoError(t, err)
	assert.NotNil(t, res.RemovedLabels)
	assert.Empty(t, res.RemovedLabels)
	assert.Equal(t, before, res.Task)

	// And back: the labels it had there do not come back.
	res, err = e.ops.MoveTask(e.ctx, e.a, task.ShortID, wire.MoveRequest{ProjectID: pa})
	require.NoError(t, err)
	assert.Equal(t, []string{"w"}, res.RemovedLabels)
	assert.Empty(t, res.Task.Labels)
}

// Moving a task out of a shared project takes it out of the other members'
// reach.
func TestMoveTaskOutOfASharedProject(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	shared := e.newProject(e.a, "Shared")
	e.addMember(shared, e.b)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "t", ProjectID: &shared})
	e.get(e.b, task.ShortID)

	_, err := e.ops.MoveTask(e.ctx, e.a, task.ShortID, wire.MoveRequest{ProjectID: e.personal(e.a)})
	require.NoError(t, err)
	_, err = e.ops.GetTask(e.ctx, e.b, task.ID.String())
	requireNotFound(t, err)
	// And B, a member of the shared project only, cannot move it back.
	_, err = e.ops.MoveTask(e.ctx, e.b, task.ID.String(), wire.MoveRequest{ProjectID: shared})
	requireNotFound(t, err)
}

// --- Labels ---

func TestSetTaskLabels(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	pa := e.personal(e.a)
	l1, l2, l3 := e.label(e.a, pa, "one"), e.label(e.a, pa, "two"), e.label(e.a, pa, "three")
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "t"})

	// Set, with a repeat counted once.
	got, err := e.ops.SetTaskLabels(e.ctx, e.a, task.ShortID, []uuid.UUID{l2.ID, l1.ID, l2.ID})
	require.NoError(t, err)
	assert.Equal(t, []string{"one", "two"}, got.Labels)
	assert.Equal(t, []uuid.UUID{l1.ID, l2.ID}, got.LabelIDs)
	linkOf := func(label uuid.UUID) uuid.UUID {
		var id uuid.UUID
		require.NoError(t, e.tdb.Owner.QueryRow(e.ctx, `
			SELECT id FROM gray.task_labels WHERE task_id = $1 AND label_id = $2 AND deleted_at IS NULL`,
			task.ID, label).Scan(&id))
		return id
	}
	kept := linkOf(l2.ID)

	// Replace: the removed link is retired, the kept one stays as it is, and
	// the added one is new.
	got, err = e.ops.SetTaskLabels(e.ctx, e.a, task.ID.String(), []uuid.UUID{l3.ID, l2.ID})
	require.NoError(t, err)
	assert.Equal(t, []string{"three", "two"}, got.Labels)
	assert.Equal(t, kept, linkOf(l2.ID))
	assert.Equal(t, 2, e.liveLinks(task.ID))
	assert.Equal(t, 1, e.ownerCount(`SELECT count(*) FROM gray.task_labels WHERE task_id = $1 AND label_id = $2 AND deleted_at IS NOT NULL`, task.ID, l1.ID))

	// Putting back a label that was removed makes a new link; the old one
	// stays retired.
	got, err = e.ops.SetTaskLabels(e.ctx, e.a, task.ShortID, []uuid.UUID{l1.ID, l2.ID, l3.ID})
	require.NoError(t, err)
	assert.Equal(t, []string{"one", "three", "two"}, got.Labels)
	assert.Equal(t, 2, e.ownerCount(`SELECT count(*) FROM gray.task_labels WHERE task_id = $1 AND label_id = $2`, task.ID, l1.ID))

	// Clear, with an empty list or none.
	got, err = e.ops.SetTaskLabels(e.ctx, e.a, task.ShortID, []uuid.UUID{})
	require.NoError(t, err)
	assert.Empty(t, got.Labels)
	assert.NotNil(t, got.Labels)
	_, err = e.ops.SetTaskLabels(e.ctx, e.a, task.ShortID, []uuid.UUID{l1.ID})
	require.NoError(t, err)
	got, err = e.ops.SetTaskLabels(e.ctx, e.a, task.ShortID, nil)
	require.NoError(t, err)
	assert.Empty(t, got.Labels)
	assert.Zero(t, e.liveLinks(task.ID))
}

// A label of another project, a deleted label, B's label and an id that is
// no label are each refused on label_ids, and the task keeps its labels.
func TestSetTaskLabelsRefusesForeignLabels(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	pa := e.personal(e.a)
	mine := e.label(e.a, pa, "mine")
	other := e.label(e.a, e.newProject(e.a, "Work"), "work")
	deleted := e.label(e.a, pa, "deleted")
	require.NoError(t, errOf(e.ops.DeleteLabel(e.ctx, e.a, deleted.ID)))
	theirs := e.label(e.b, e.personal(e.b), "B's")
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "t", LabelIDs: []uuid.UUID{mine.ID}})

	for _, id := range []uuid.UUID{other.ID, deleted.ID, theirs.ID, uuid.New()} {
		_, err := e.ops.SetTaskLabels(e.ctx, e.a, task.ShortID, []uuid.UUID{mine.ID, id})
		ve := requireField(t, err, "label_ids")
		assert.NotContains(t, fmt.Sprint(ve.Fields), "label_in_project")
	}
	assert.Equal(t, []string{"mine"}, e.get(e.a, task.ShortID).Labels)
	assert.Equal(t, 1, e.liveLinks(task.ID))
	assert.Equal(t, 1, e.ownerCount(`SELECT count(*) FROM gray.task_labels WHERE task_id = $1`, task.ID))
}

// A task has at most ops.MaxLabelsPerTask labels; the ids a request gives
// are counted before repeats are dropped, before anything is looked up.
func TestSetTaskLabelsCap(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	rows, err := e.tdb.Owner.Query(e.ctx, `
		INSERT INTO gray.labels (project_id, name) SELECT $1, 'l' || lpad(g::text, 2, '0') FROM generate_series(1, 51) g
		RETURNING id`, e.personal(e.a))
	require.NoError(t, err)
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	require.NoError(t, err)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "t"})

	got, err := e.ops.SetTaskLabels(e.ctx, e.a, task.ShortID, ids[:ops.MaxLabelsPerTask])
	require.NoError(t, err)
	assert.Len(t, got.Labels, ops.MaxLabelsPerTask)

	_, err = e.ops.SetTaskLabels(e.ctx, e.a, task.ShortID, ids)
	requireField(t, err, "label_ids", "at most 50")
	repeats := make([]uuid.UUID, ops.MaxLabelsPerTask+1)
	for i := range repeats {
		repeats[i] = ids[0]
	}
	_, err = e.ops.SetTaskLabels(e.ctx, e.a, task.ShortID, repeats)
	requireField(t, err, "label_ids", "at most 50")
	// Refused before the task is looked up, so B learns nothing.
	_, err = e.ops.SetTaskLabels(e.ctx, e.b, task.ShortID, ids)
	requireField(t, err, "label_ids")
	assert.Equal(t, ops.MaxLabelsPerTask, e.liveLinks(task.ID))
}

// A retired label link is history: its deleted_at records when the label
// came off the task, and no later write moves it. Each operation that
// retires links, setting a task's labels, deleting a label and moving a
// task, retires only the live ones, leaving every earlier link of the same
// label as it was.
func TestRetiredLabelLinksKeepTheirDeletedAt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	project, other := e.newProject(e.a, "p"), e.newProject(e.a, "q")
	one, two := e.label(e.a, project, "one"), e.label(e.a, project, "two")
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "t", ProjectID: &project, LabelIDs: []uuid.UUID{one.ID}})
	// links is the task's links to label, oldest first: each one's
	// deleted_at as text, "" while it is live.
	links := func(label uuid.UUID) []string {
		t.Helper()
		rows, err := e.tdb.Owner.Query(e.ctx, `SELECT coalesce(deleted_at::text, '') FROM gray.task_labels
			WHERE task_id = $1 AND label_id = $2 ORDER BY created_at, id`, task.ID, label)
		require.NoError(t, err)
		out, err := pgx.CollectRows(rows, pgx.RowTo[string])
		require.NoError(t, err)
		return out
	}
	set := func(ids ...uuid.UUID) {
		t.Helper()
		_, err := e.ops.SetTaskLabels(e.ctx, e.a, task.ShortID, ids)
		require.NoError(t, err)
	}

	// Taken off: one's first link is retired.
	set()
	first := links(one.ID)
	require.Len(t, first, 1)
	require.NotEmpty(t, first[0])

	// Setting the labels retires the links to labels not listed: one's
	// retired link is not one of them.
	set(two.ID)
	assert.Equal(t, first, links(one.ID), "setting the labels moved a retired link's deleted_at")

	// Put back on, then deleted: deleting the label retires its live link,
	// not the one retired before.
	set(one.ID, two.ID)
	require.Len(t, links(one.ID), 2)
	require.NoError(t, errOf(e.ops.DeleteLabel(e.ctx, e.a, one.ID)))
	afterDelete := links(one.ID)
	require.Len(t, afterDelete, 2)
	assert.Equal(t, first[0], afterDelete[0], "deleting the label moved a retired link's deleted_at")
	assert.NotEmpty(t, afterDelete[1], "deleting the label left its link live")

	// Moved: two's live link is retired; one's links, both retired, stay as
	// they were.
	moved, err := e.ops.MoveTask(e.ctx, e.a, task.ShortID, wire.MoveRequest{ProjectID: other})
	require.NoError(t, err)
	assert.Equal(t, []string{"two"}, moved.RemovedLabels)
	assert.Equal(t, afterDelete, links(one.ID), "moving the task moved a retired link's deleted_at")
	assert.Len(t, links(two.ID), 1)
	assert.NotEmpty(t, links(two.ID)[0])
}

// A label deleted while it is being put on a task is either deleted first,
// and refused, or deleted after, and then taken off the task: the labels
// are locked before the links are written, so no live link to a deleted
// label is left.
func TestSetTaskLabelsRacesALabelDelete(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	pa := e.personal(e.a)
	doomed := e.label(e.a, pa, "doomed")
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "t"})

	// A delete of the label, as DeleteLabel does it, holds its transaction
	// open until let go.
	deleting := make(chan struct{})
	let := make(chan struct{})
	deleted := make(chan error, 1)
	go func() {
		deleted <- e.tdb.AsUser(t, e.a, func(tx pgx.Tx) error {
			if _, err := store.DeleteLabel(e.ctx, tx, doomed.ID); err != nil {
				return err
			}
			close(deleting)
			<-let
			return nil
		})
	}()
	<-deleting

	set := make(chan error, 1)
	go func() {
		_, err := e.ops.SetTaskLabels(context.Background(), e.a, task.ShortID, []uuid.UUID{doomed.ID})
		set <- err
	}()
	select {
	case err := <-set:
		close(let)
		t.Fatalf("SetTaskLabels did not wait for the label's delete: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(let)
	require.NoError(t, <-deleted)
	requireField(t, <-set, "label_ids")
	assert.Zero(t, e.liveLinks(task.ID))
}

// --- History ---

func TestListTaskEvents(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "daily", DueDate: &today, RRule: strp("FREQ=DAILY")})
	_, err := e.complete(e.a, task.ShortID, &today)
	require.NoError(t, err)
	_, err = e.skip(e.a, task.ShortID, nil)
	require.NoError(t, err)
	_, err = e.complete(e.a, task.ShortID, nil)
	require.NoError(t, err)
	_, err = e.ops.ReopenTask(e.ctx, e.a, task.ShortID)
	require.NoError(t, err)

	type kindOn struct{ Kind, On string }
	summary := func(evs []wire.TaskEvent) []kindOn {
		out := []kindOn{}
		for _, ev := range evs {
			out = append(out, kindOn{ev.Kind, ev.OccurrenceDate.String()})
		}
		return out
	}
	d := func(n int) string { return addDays(t, today, n).String() }

	// Newest first by default.
	evs, err := e.ops.ListTaskEvents(e.ctx, e.a, task.ShortID, wire.ListParams{})
	require.NoError(t, err)
	assert.Equal(t, []kindOn{{"reopened", d(2)}, {"completed", d(2)}, {"skipped", d(1)}, {"completed", d(0)}}, summary(evs))
	for i, ev := range evs {
		assert.Equal(t, task.ID, ev.TaskID)
		assert.Equal(t, e.a, ev.ActorID)
		assert.Equal(t, time.UTC, ev.OccurredAt.Location())
		assert.WithinDuration(t, time.Now(), ev.OccurredAt, time.Minute)
		if i > 0 {
			assert.False(t, ev.OccurredAt.After(evs[i-1].OccurredAt))
		}
	}

	// Oldest first, and paged.
	evs, err = e.ops.ListTaskEvents(e.ctx, e.a, task.ID.String(), wire.ListParams{Order: "asc"})
	require.NoError(t, err)
	assert.Equal(t, []kindOn{{"completed", d(0)}, {"skipped", d(1)}, {"completed", d(2)}, {"reopened", d(2)}}, summary(evs))
	evs, err = e.ops.ListTaskEvents(e.ctx, e.a, task.ShortID, wire.ListParams{Limit: 2, Offset: 1})
	require.NoError(t, err)
	assert.Equal(t, []kindOn{{"completed", d(2)}, {"skipped", d(1)}}, summary(evs))
	evs, err = e.ops.ListTaskEvents(e.ctx, e.a, task.ShortID, wire.ListParams{Sort: "occurred_at", Order: "desc", Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, []kindOn{{"reopened", d(2)}}, summary(evs))

	// The list's rules, checked before the task is looked up.
	for field, lp := range map[string]wire.ListParams{
		"sort": {Sort: "kind"}, "order": {Order: "newest"}, "limit": {Limit: 1001}, "offset": {Offset: -1},
	} {
		_, err := e.ops.ListTaskEvents(e.ctx, e.b, task.ShortID, lp)
		requireField(t, err, field)
	}

	// B cannot see A's history.
	for _, ref := range []string{task.ID.String(), task.ShortID} {
		_, err := e.ops.ListTaskEvents(e.ctx, e.b, ref, wire.ListParams{})
		requireNotFound(t, err)
	}

	// A task with no history lists [], and a deleted task's is not found.
	other := e.mustCreate(e.a, wire.TaskCreate{Title: "other"})
	evs, err = e.ops.ListTaskEvents(e.ctx, e.a, other.ID.String(), wire.ListParams{})
	require.NoError(t, err)
	assert.NotNil(t, evs)
	assert.Empty(t, evs)
	require.NoError(t, errOf(e.ops.DeleteTask(e.ctx, e.a, task.ID.String())))
	_, err = e.ops.ListTaskEvents(e.ctx, e.a, task.ID.String(), wire.ListParams{})
	ve := requireCode(t, err, ops.CodeNotFound)
	assert.Equal(t, "That task was deleted", ve.Message)
}

// In a shared project another member may act on a task, and each event
// names who acted.
func TestActionsRecordTheCaller(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	shared := e.newProject(e.a, "Shared")
	e.addMember(shared, e.b)
	today := e.today(e.a)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "t", ProjectID: &shared, DueDate: &today, RRule: strp("FREQ=DAILY")})

	_, err := e.complete(e.b, task.ShortID, &today)
	require.NoError(t, err)
	_, err = e.ops.ReopenTask(e.ctx, e.a, task.ShortID)
	require.NoError(t, err)
	assert.Equal(t, []event{{"completed", today.String(), e.b}, {"reopened", today.String(), e.a}}, e.events(task.ID))
	evs, err := e.ops.ListTaskEvents(e.ctx, e.b, task.ShortID, wire.ListParams{Order: "asc"})
	require.NoError(t, err)
	require.Len(t, evs, 2)
	assert.Equal(t, []uuid.UUID{e.b, e.a}, []uuid.UUID{evs[0].ActorID, evs[1].ActorID})
}

// --- Every action ---

// B can act on none of A's tasks, by any reference, and nothing changes; a
// task in a deleted project is not found for anyone (Review Focus 5).
func TestTaskActionsIsolation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	pa := e.personal(e.a)
	l := e.label(e.a, pa, "l")
	today := e.today(e.a)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "A's", DueDate: &today, RRule: strp("FREQ=DAILY"), LabelIDs: []uuid.UUID{l.ID}})
	_, err := e.complete(e.a, task.ShortID, &today)
	require.NoError(t, err)

	work := e.newProject(e.a, "Work")
	inDeleted := e.mustCreate(e.a, wire.TaskCreate{Title: "in deleted", ProjectID: &work, DueDate: &today, RRule: strp("FREQ=DAILY")})
	require.NoError(t, errOf(e.ops.DeleteProject(e.ctx, e.a, work)))
	// A's task as it is now, its short id with inDeleted made, which may
	// share its first digits.
	before := e.get(e.a, task.ID.String())
	task = before

	actions := map[string]func(user uuid.UUID, ref string) error{
		"complete": func(user uuid.UUID, ref string) error { _, err := e.complete(user, ref, nil); return err },
		"skip":     func(user uuid.UUID, ref string) error { _, err := e.skip(user, ref, nil); return err },
		"reopen": func(user uuid.UUID, ref string) error {
			_, err := e.ops.ReopenTask(e.ctx, user, ref)
			return err
		},
		"move": func(user uuid.UUID, ref string) error {
			_, err := e.ops.MoveTask(e.ctx, user, ref, wire.MoveRequest{ProjectID: e.personal(user)})
			return err
		},
		"labels": func(user uuid.UUID, ref string) error {
			_, err := e.ops.SetTaskLabels(e.ctx, user, ref, nil)
			return err
		},
		"events": func(user uuid.UUID, ref string) error {
			_, err := e.ops.ListTaskEvents(e.ctx, user, ref, wire.ListParams{})
			return err
		},
		"comment": func(user uuid.UUID, ref string) error {
			_, err := e.ops.CreateComment(e.ctx, user, ref, wire.CommentCreate{Body: "x"})
			return err
		},
		"comments": func(user uuid.UUID, ref string) error {
			_, err := e.ops.ListComments(e.ctx, user, ref, wire.ListParams{})
			return err
		},
	}
	for name, act := range actions {
		for _, ref := range []string{task.ID.String(), hex(task.ID), task.ShortID} {
			requireNotFound(t, act(e.b, ref))
		}
		requireCode(t, act(e.a, inDeleted.ID.String()), ops.CodeNotFound)
		requireCode(t, act(e.b, inDeleted.ID.String()), ops.CodeNotFound)
		_ = name
	}
	assert.Equal(t, before, e.get(e.a, task.ShortID))
	assert.Len(t, e.events(task.ID), 1)
	assert.Empty(t, e.events(inDeleted.ID))
	assert.Zero(t, e.ownerCount(`SELECT count(*) FROM gray.comments`))
	assert.Equal(t, 1, e.liveLinks(task.ID))
}

// Every action takes a reference as GetTask does: an ambiguous one lists the
// candidates, and a deleted task says so.
func TestTaskActionsResolveReferences(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	pa := e.personal(e.a)
	e.seedTaskWithID(e.a, pa, "abcd0000-0000-0000-0000-000000000000", "first")
	e.seedTaskWithID(e.a, pa, "abcd1000-0000-0000-0000-000000000000", "second")
	deleted := e.seedTaskWithID(e.a, pa, "dddd0000-0000-0000-0000-000000000000", "deleted")
	e.deleteTask(e.a, deleted)

	calls := map[string]func(ref string) error{
		"complete": func(ref string) error { _, err := e.complete(e.a, ref, nil); return err },
		"skip":     func(ref string) error { _, err := e.skip(e.a, ref, nil); return err },
		"reopen":   func(ref string) error { _, err := e.ops.ReopenTask(e.ctx, e.a, ref); return err },
		"move": func(ref string) error {
			_, err := e.ops.MoveTask(e.ctx, e.a, ref, wire.MoveRequest{ProjectID: pa})
			return err
		},
		"labels":   func(ref string) error { _, err := e.ops.SetTaskLabels(e.ctx, e.a, ref, nil); return err },
		"events":   func(ref string) error { _, err := e.ops.ListTaskEvents(e.ctx, e.a, ref, wire.ListParams{}); return err },
		"comments": func(ref string) error { _, err := e.ops.ListComments(e.ctx, e.a, ref, wire.ListParams{}); return err },
		"comment": func(ref string) error {
			_, err := e.ops.CreateComment(e.ctx, e.a, ref, wire.CommentCreate{Body: "x"})
			return err
		},
	}
	for name, call := range calls {
		ve := requireField(t, call("abcd"), "task", "matches 2 tasks")
		assert.Equal(t, []string{"that reference matches 2 tasks; use more of the id:", "abcd0 first", "abcd1 second"},
			ve.Fields["task"], name)
		ve = requireCode(t, call("dddd"), ops.CodeNotFound)
		assert.Equal(t, "That task was deleted", ve.Message, name)
		requireNotFound(t, call("zzzz"))
	}
	assert.Zero(t, e.ownerCount(`SELECT count(*) FROM gray.task_events`))
	assert.Zero(t, e.ownerCount(`SELECT count(*) FROM gray.comments`))

	// And the short id, the full id and its hex all work.
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "t"})
	c, err := e.ops.CreateComment(e.ctx, e.a, task.ShortID, wire.CommentCreate{Body: "hi"})
	require.NoError(t, err)
	assert.Equal(t, task.ID, c.TaskID)
	for _, ref := range []string{task.ID.String(), hex(task.ID), strings.ToUpper(task.ShortID)} {
		list, err := e.ops.ListComments(e.ctx, e.a, ref, wire.ListParams{})
		require.NoError(t, err, ref)
		assert.Len(t, list, 1, ref)
	}
}
