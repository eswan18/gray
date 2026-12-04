package ops

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/rules"
	"github.com/eswan18/gray/api/wire"
)

// Deterministic interleavings of roll-forward and edits with another
// transaction: the other transaction's change is made at a known point
// (the roll's search hook, or before the statement runs), never raced with
// a sleep, and every wait is bounded and says what did not happen.

// waitFor waits for done at most d, failing the test with msg if it does
// not come.
func waitFor[T any](t *testing.T, done <-chan T, d time.Duration, msg string) T {
	t.Helper()
	select {
	case v := <-done:
		return v
	case <-time.After(d):
		t.Fatalf("%s after %v", msg, d)
		var zero T
		return zero
	}
}

// A roll locks each task it moves and checks again, on the locked row,
// everything that made the task a candidate when it read it: incomplete,
// still overdue bump_next, still due on the date it was read with, live,
// in a live project. Here another transaction changes the task while the
// roll searches its rule, between OverdueToRoll and RollForward, and the
// roll must leave it alone: no move and no skipped event. A roll that
// moved a task completed in the meantime would jump its due date past the
// completion; one that moved a task switched to "stay" would skip an
// occurrence the user chose to keep.
func TestARollRechecksWhatChangedWhileItSearched(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]string{
		"completed":           `UPDATE gray.tasks SET completed_at = now() WHERE id = $1`,
		"no longer bump_next": `UPDATE gray.tasks SET overdue_mode = 'stay' WHERE id = $1`,
		"switched to expire":  `UPDATE gray.tasks SET overdue_mode = 'expire' WHERE id = $1`,
		"due date changed":    `UPDATE gray.tasks SET due_date = due_date - 1 WHERE id = $1`,
		"deleted":             `UPDATE gray.tasks SET deleted_at = now() WHERE id = $1`,
		"its project deleted": `UPDATE gray.projects SET deleted_at = now() WHERE id = (SELECT project_id FROM gray.tasks WHERE id = $1)`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			env := newOpsEnv(t)
			ctx := context.Background()
			task := seedOverdue(t, env.tdb, env.a, 1, 3, "FREQ=DAILY")[0]
			var due string
			require.NoError(t, env.tdb.Owner.QueryRow(ctx, `SELECT due_date::text FROM gray.tasks WHERE id = $1`, task).Scan(&due))
			searches := 0
			env.o.rollSearch = func(rule string, from, today time.Time) (time.Time, bool, error) {
				searches++
				// The other transaction commits its change while the roll
				// searches: after the roll read the task, before it locks it.
				_, err := env.tdb.Owner.Exec(ctx, change, task)
				require.NoError(t, err)
				return rules.FirstOnOrAfter(rule, from, today)
			}
			n, err := env.o.RollOverdue(ctx, env.a)
			require.NoError(t, err)
			require.Equal(t, 1, searches, "the roll did not read the task as a candidate")
			assert.Zero(t, n, "the roll moved a task that changed under it")
			assert.Zero(t, ownerCount(t, env.tdb, `SELECT count(*) FROM gray.task_events WHERE task_id = $1`, task),
				"the roll logged a skip for a task that changed under it")
			if name != "due date changed" {
				var now string
				require.NoError(t, env.tdb.Owner.QueryRow(ctx, `SELECT due_date::text FROM gray.tasks WHERE id = $1`, task).Scan(&now))
				assert.Equal(t, due, now, "the roll moved the task's due date")
			}
		})
	}
}

// A roll skips a task another transaction holds, rather than waiting for
// it (FOR UPDATE SKIP LOCKED): the other transaction is rolling it or
// editing it, and either way the roll leaves it alone. Waiting, every task
// list of the user would stall behind any edit or completion of an
// overdue task until the 5-second lock timeout, and then fail. The roll
// still moves the task nobody holds, and the held one moves on a later
// roll once it is free.
func TestARollSkipsATaskAnotherTransactionHolds(t *testing.T) {
	t.Parallel()
	env := newOpsEnv(t)
	ctx := context.Background()
	held := seedOverdue(t, env.tdb, env.a, 1, 3, "FREQ=DAILY")[0]
	free := seedOverdue(t, env.tdb, env.a, 1, 2, "FREQ=DAILY")[0]
	holder, err := env.tdb.Owner.Begin(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = holder.Rollback(context.Background()) })
	_, err = holder.Exec(ctx, `SELECT 1 FROM gray.tasks WHERE id = $1 FOR UPDATE`, held)
	require.NoError(t, err)

	type result struct {
		n   int
		err error
	}
	done := make(chan result, 1)
	go func() {
		n, err := env.o.RollOverdue(ctx, env.a)
		done <- result{n, err}
	}()
	// A roll that waited for the held row would fail at the 5-second lock
	// timeout; the bound here only keeps a hang from hanging the test.
	r := waitFor(t, done, 30*time.Second, "the roll never returned")
	require.NoError(t, r.err, "the roll waited for a task another transaction holds")
	assert.Equal(t, 1, r.n, "the roll moved the free task only")
	events := `SELECT count(*) FROM gray.task_events WHERE task_id = $1 AND kind = 'skipped'`
	assert.Equal(t, 1, ownerCount(t, env.tdb, events, free))
	assert.Zero(t, ownerCount(t, env.tdb, events, held))

	require.NoError(t, holder.Rollback(ctx))
	n, err := env.o.RollOverdue(ctx, env.a)
	require.NoError(t, err)
	assert.Equal(t, 1, n, "the held task moves once it is free")
	assert.Equal(t, 1, ownerCount(t, env.tdb, events, held))
}

// An edit locks the task's row before it reads it (lockTaskSQL's FOR
// UPDATE), so an edit racing a task action cannot write back the due date
// the action replaced: here another transaction, playing a completion,
// holds the row and moves the due date a week; the edit, a rename, waits
// for it, and the task ends with both the new title and the moved due
// date. Without the lock the edit read the old row, waited only at its
// UPDATE, and wrote the old due date back: a lost completion, whose event
// stays in the history.
func TestAnEditWaitsForTheRowBeforeItReadsIt(t *testing.T) {
	t.Parallel()
	env := newOpsEnv(t)
	ctx := context.Background()
	me, err := env.o.Me(ctx, env.a)
	require.NoError(t, err)
	today := me.Today
	rule := "FREQ=DAILY"
	task, err := env.o.CreateTask(ctx, env.a, wire.TaskCreate{Title: "daily", DueDate: &today, RRule: &rule})
	require.NoError(t, err)

	other, err := env.tdb.Owner.Begin(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = other.Rollback(context.Background()) })
	_, err = other.Exec(ctx, `UPDATE gray.tasks SET due_date = due_date + 7 WHERE id = $1`, task.ID)
	require.NoError(t, err)

	done := make(chan error, 1)
	go func() {
		_, err := env.o.UpdateTask(ctx, env.a, task.ShortID, wire.TaskPatch{Title: wire.Some("renamed")})
		done <- err
	}()
	waitForALockWait(t, env.tdb, "the edit never waited for the row")
	select {
	case err := <-done:
		t.Fatalf("the edit finished while another transaction held the row: %v", err)
	default:
	}
	require.NoError(t, other.Commit(ctx))
	require.NoError(t, waitFor(t, done, 10*time.Second, "the edit never finished once the row was free"))

	got, err := env.o.GetTask(ctx, env.a, task.ShortID)
	require.NoError(t, err)
	assert.Equal(t, "renamed", got.Title)
	want, err := wire.NewDate(today.Time().AddDate(0, 0, 7).Date())
	require.NoError(t, err)
	require.NotNil(t, got.DueDate)
	assert.Equal(t, want, *got.DueDate, "the edit wrote back the due date it read before the other transaction's change")
}
