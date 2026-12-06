package ops_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/wire"
)

// msgEditedAfterCompletion is the refusal of a reopen after an edit.
const msgEditedAfterCompletion = "This task was edited after it was completed; reopen is no longer possible"

// requireEditedConflict asserts that err is the CONFLICT a reopen after an
// edit gets.
func requireEditedConflict(t *testing.T, err error) {
	t.Helper()
	e := requireCode(t, err, ops.CodeConflict)
	assert.Equal(t, "CONFLICT", e.Code)
	assert.Equal(t, msgEditedAfterCompletion, e.Message)
	assert.Empty(t, e.Fields)
}

// The actions read the task's latest event after taking its row lock, so a
// reopen that waited for a completion begun before it acts on the state
// that completion left: it undoes that completion, never the one before.
//
// The owner plays the earlier completion, in a transaction that began
// first and holds the task's row: it moves the due date from D1 to D2 and
// logs the completion of D1. A reopen then starts and waits for the row.
// Once the completion commits, the reopen must restore D1. Reading the
// latest event before the lock would see the first completion, of D0, and
// restore D0, losing the second completion's effect.
func TestReopenWaitsForTheRowBeforeReadingTheHistory(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	d0, d1, d2 := addDays(t, today, -5), addDays(t, today, -4), addDays(t, today, -3)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "daily", DueDate: &d0, RRule: strp("FREQ=DAILY"),
		RepeatMode: strp("schedule")})
	_, err := e.complete(e.a, task.ShortID, &d0)
	require.NoError(t, err)
	require.Equal(t, d1.String(), e.dueDate(task.ID))

	ctx := context.Background()
	completion, err := e.tdb.Owner.Begin(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = completion.Rollback(ctx) })
	_, err = completion.Exec(ctx, `UPDATE gray.tasks SET due_date = $2::date WHERE id = $1`, task.ID, d2.String())
	require.NoError(t, err)
	_, err = completion.Exec(ctx, `INSERT INTO gray.task_events (task_id, project_id, kind, occurrence_date, actor_id)
SELECT id, project_id, 'completed', $2::date, $3 FROM gray.tasks WHERE id = $1`, task.ID, d1.String(), e.a)
	require.NoError(t, err)

	type result struct {
		task wire.Task
		err  error
	}
	done := make(chan result, 1)
	go func() {
		got, err := e.ops.ReopenTask(ctx, e.a, task.ShortID)
		done <- result{got, err}
	}()
	// Wait until the reopen is waiting for the row: blocked by the
	// completion's own backend, not by any other lock wait in the cluster,
	// which a parallel test's could be.
	var holder int
	require.NoError(t, completion.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&holder))
	require.Eventually(t, func() bool {
		var waiting int
		err := e.tdb.Owner.QueryRow(ctx,
			`SELECT count(*) FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid))`, holder).Scan(&waiting)
		return err == nil && waiting > 0
	}, 10*time.Second, 10*time.Millisecond, "the reopen never waited for the row")
	select {
	case r := <-done:
		t.Fatalf("the reopen did not wait for the completion: %+v", r)
	default:
	}
	require.NoError(t, completion.Commit(ctx))

	r := <-done
	if r.err != nil {
		// Refusing because the task changed is acceptable too; restoring an
		// older date is not.
		requireRefused(t, r.err, "The task has changed")
		assert.Equal(t, d2.String(), e.dueDate(task.ID))
		return
	}
	assert.Equal(t, d1, *r.task.DueDate, "the reopen undid the completion it waited for")
	assert.Equal(t, d1.String(), e.dueDate(task.ID))
	evs := e.events(task.ID)
	require.Len(t, evs, 3)
	assert.Equal(t, event{"reopened", d1.String(), e.a}, evs[2])
}

// Completing and at once reopening always works: the completion's own
// update of the task is not an edit. Two hundred times over, for a
// repeating task and for a one-off.
func TestCompleteThenReopenAlwaysWorks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	due := addDays(t, e.today(e.a), 1)
	daily := e.mustCreate(e.a, wire.TaskCreate{Title: "daily", DueDate: &due, RRule: strp("FREQ=DAILY"),
		RepeatMode: strp("schedule")})
	once := e.mustCreate(e.a, wire.TaskCreate{Title: "once", DueDate: &due})
	for i := range 200 {
		for _, task := range []wire.Task{daily, once} {
			_, err := e.complete(e.a, task.ID.String(), &due)
			require.NoError(t, err, "round %d, %s", i, task.Title)
			got, err := e.ops.ReopenTask(e.ctx, e.a, task.ID.String())
			require.NoError(t, err, "round %d, %s", i, task.Title)
			require.Equal(t, due, *got.DueDate)
			require.Nil(t, got.CompletedAt)
		}
	}
	assert.Len(t, e.events(daily.ID), 400)
	assert.Len(t, e.events(once.ID), 400)
}

// An edit after a completion makes the completion impossible to undo: the
// reopen is refused with CONFLICT and nothing changes. Any edit counts: the
// title, the due date, the rule, the project.
func TestReopenAfterAnEditIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	other := e.newProject(e.a, "elsewhere")
	for name, edit := range map[string]func(task wire.Task){
		"title": func(task wire.Task) {
			_, err := e.ops.UpdateTask(e.ctx, e.a, task.ShortID, wire.TaskPatch{Title: wire.Some("renamed")})
			require.NoError(t, err)
		},
		"due date": func(task wire.Task) {
			_, err := e.ops.UpdateTask(e.ctx, e.a, task.ShortID, wire.TaskPatch{DueDate: wire.Some(addDays(t, today, 9))})
			require.NoError(t, err)
		},
		"due date and rule, then a move": func(task wire.Task) {
			_, err := e.ops.UpdateTask(e.ctx, e.a, task.ShortID, wire.TaskPatch{
				DueDate: wire.Some(addDays(t, today, 9)), RRule: wire.Some("FREQ=WEEKLY")})
			require.NoError(t, err)
			_, err = e.ops.MoveTask(e.ctx, e.a, task.ShortID, wire.MoveRequest{ProjectID: other})
			require.NoError(t, err)
		},
		"a move alone": func(task wire.Task) {
			_, err := e.ops.MoveTask(e.ctx, e.a, task.ShortID, wire.MoveRequest{ProjectID: other})
			require.NoError(t, err)
		},
	} {
		t.Run("repeating, "+name, func(t *testing.T) {
			due := addDays(t, today, -2)
			task := e.mustCreate(e.a, wire.TaskCreate{Title: "daily " + name, DueDate: &due,
				RRule: strp("FREQ=DAILY"), RepeatMode: strp("schedule")})
			_, err := e.complete(e.a, task.ShortID, &due)
			require.NoError(t, err)
			edit(task)
			before := e.get(e.a, task.ShortID)
			_, err = e.ops.ReopenTask(e.ctx, e.a, task.ShortID)
			requireEditedConflict(t, err)
			assert.Equal(t, before, e.get(e.a, task.ShortID), "a refused reopen changes nothing")
			assert.Len(t, e.events(task.ID), 1, "and logs nothing")
		})
	}

	t.Run("one-off, title", func(t *testing.T) {
		due := addDays(t, today, 1)
		task := e.mustCreate(e.a, wire.TaskCreate{Title: "once", DueDate: &due})
		_, err := e.complete(e.a, task.ShortID, nil)
		require.NoError(t, err)
		_, err = e.ops.UpdateTask(e.ctx, e.a, task.ShortID, wire.TaskPatch{Title: wire.Some("renamed")})
		require.NoError(t, err)
		_, err = e.ops.ReopenTask(e.ctx, e.a, task.ShortID)
		requireEditedConflict(t, err)
		assert.NotNil(t, e.get(e.a, task.ShortID).CompletedAt, "still completed")
	})

	// An edit by a transaction that began before the completion and saved
	// after it stamps the row with its own, earlier, start: it is still an
	// edit after the completion, so "later than" alone would miss it.
	t.Run("an edit begun before the completion and saved after it", func(t *testing.T) {
		ctx := context.Background()
		due := addDays(t, today, -2)
		task := e.mustCreate(e.a, wire.TaskCreate{Title: "slow edit", DueDate: &due,
			RRule: strp("FREQ=DAILY"), RepeatMode: strp("schedule")})
		edit, err := e.tdb.Owner.Begin(ctx)
		require.NoError(t, err)
		t.Cleanup(func() { _ = edit.Rollback(ctx) })
		var began time.Time
		require.NoError(t, edit.QueryRow(ctx, `SELECT now()`).Scan(&began))

		_, err = e.complete(e.a, task.ShortID, &due)
		require.NoError(t, err)
		_, err = edit.Exec(ctx, `UPDATE gray.tasks SET title = 'edited slowly' WHERE id = $1`, task.ID)
		require.NoError(t, err)
		require.NoError(t, edit.Commit(ctx))
		var updated, occurred time.Time
		require.NoError(t, e.tdb.Owner.QueryRow(ctx, `SELECT t.updated_at, max(e.occurred_at)
FROM gray.tasks t JOIN gray.task_events e ON e.task_id = t.id WHERE t.id = $1 GROUP BY t.updated_at`, task.ID).
			Scan(&updated, &occurred))
		require.True(t, updated.Before(occurred), "the edit's stamp is earlier than the completion's")

		_, err = e.ops.ReopenTask(e.ctx, e.a, task.ShortID)
		requireEditedConflict(t, err)
	})

	// An empty patch writes nothing, so it is no edit.
	t.Run("an empty patch is no edit", func(t *testing.T) {
		due := addDays(t, today, -2)
		task := e.mustCreate(e.a, wire.TaskCreate{Title: "untouched", DueDate: &due,
			RRule: strp("FREQ=DAILY"), RepeatMode: strp("schedule")})
		_, err := e.complete(e.a, task.ShortID, &due)
		require.NoError(t, err)
		_, err = e.ops.UpdateTask(e.ctx, e.a, task.ShortID, wire.TaskPatch{})
		require.NoError(t, err)
		got, err := e.ops.ReopenTask(e.ctx, e.a, task.ShortID)
		require.NoError(t, err)
		assert.Equal(t, due, *got.DueDate)
	})
}

// A completed one-off that nobody has edited reopens.
func TestReopenAnUneditedCompletedOneOff(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	due := addDays(t, e.today(e.a), 3)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "once", DueDate: &due})
	_, err := e.complete(e.a, task.ShortID, nil)
	require.NoError(t, err)
	// Reading it, listing it and commenting on it are not edits.
	e.get(e.a, task.ShortID)
	_, err = e.ops.CreateComment(e.ctx, e.a, task.ShortID, wire.CommentCreate{Body: "done"})
	require.NoError(t, err)
	got, err := e.ops.ReopenTask(e.ctx, e.a, task.ShortID)
	require.NoError(t, err)
	assert.Nil(t, got.CompletedAt)
	assert.Equal(t, due, *got.DueDate)
}
