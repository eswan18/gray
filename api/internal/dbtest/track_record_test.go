package dbtest

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/migrate"
	"github.com/eswan18/gray/api/internal/schemacheck"
	"github.com/eswan18/gray/api/internal/testdb"
)

// Migration 0015 keeps what a repeating task's track record needs that the
// history did not: gray.tasks.repeat_changed_at, when the task's repeat
// last changed, kept by a trigger that gray_app cannot write around; and
// gray.task_events.rolled_forward, whether roll-forward wrote a skipped
// event, null for an event the migration found or one written by a server
// that does not know the column.

// trackRecordVersion is migration 0015's version.
const trackRecordVersion = 15

// repeatChange is one update of a repeating task and whether it changes how
// the task repeats, which moves repeat_changed_at.
type repeatChange struct {
	name, set string
	changes   bool
}

// repeatChanges are TestRepeatChangedAt's updates, applied in order, each
// in a transaction of its own, to a task made with FREQ=DAILY, schedule,
// due on 2026-12-01 and staying overdue.
var repeatChanges = []repeatChange{
	{"the title", `title = 'renamed'`, false},
	{"the due date", `due_date = DATE '2026-12-03'`, false},
	{"a due time", `due_time = TIME '09:30'`, false},
	{"a ready lead", `ready_lead_days = 2`, false},
	{"the overdue mode", `overdue_mode = 'bump_next'`, false},
	{"the priority", `priority = 1`, false},
	{"an UNTIL added", `rrule = 'FREQ=DAILY;UNTIL=20271231'`, false},
	{"the UNTIL moved first", `rrule = 'UNTIL=20271231;FREQ=DAILY'`, false},
	{"the UNTIL changed, as a date-time", `rrule = 'UNTIL=20281231T235959Z;FREQ=DAILY'`, false},
	{"the UNTIL removed", `rrule = 'FREQ=DAILY'`, false},
	{"the same rule again", `rrule = 'FREQ=DAILY'`, false},
	{"an interval", `rrule = 'FREQ=DAILY;INTERVAL=2'`, true},
	{"the interval and an UNTIL", `rrule = 'FREQ=DAILY;INTERVAL=3;UNTIL=20271231'`, true},
	{"the frequency", `rrule = 'FREQ=WEEKLY;INTERVAL=3;UNTIL=20271231'`, true},
	{"weekdays", `rrule = 'FREQ=WEEKLY;INTERVAL=3;BYDAY=MO,WE;UNTIL=20271231'`, true},
	{"other weekdays", `rrule = 'FREQ=WEEKLY;INTERVAL=3;BYDAY=TU;UNTIL=20271231'`, true},
	{"the parts reordered, which compares as text", `rrule = 'BYDAY=TU;FREQ=WEEKLY;INTERVAL=3;UNTIL=20271231'`, true},
	{"the repeat mode", `repeat_mode = 'after_today'`, true},
	{"the repeat mode again", `repeat_mode = 'from_completion'`, true},
	{"the rule taken off", `rrule = NULL, repeat_mode = NULL, overdue_mode = 'stay', ready_lead_days = NULL`, true},
	{"the title of a one-off", `title = 'a one-off'`, false},
	{"a rule given to a one-off", `rrule = 'FREQ=MONTHLY', repeat_mode = 'schedule'`, true},
}

// TestRepeatChangedAt: the trigger sets repeat_changed_at, to the
// transaction's start, which is the update's own updated_at, exactly when
// an update changes the task's repeat mode or its rule other than the
// rule's UNTIL; a new task's is null. Each update runs as gray_app, as the
// server's edits do.
func TestRepeatChangedAt(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	user := db.NewUser(t, "UTC")
	project := db.PersonalProject(t, user)

	var task uuid.UUID
	require.NoError(t, db.AsUser(t, user, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			INSERT INTO gray.tasks (project_id, title, due_date, rrule, repeat_mode, overdue_mode, created_by)
			VALUES ($1, 'water the plants', DATE '2026-12-01', 'FREQ=DAILY', 'schedule', 'stay', $2)
			RETURNING id`, project, user).Scan(&task)
	}))
	read := func() (changed *time.Time, updated time.Time) {
		t.Helper()
		require.NoError(t, db.Owner.QueryRow(ctx, `SELECT repeat_changed_at, updated_at FROM gray.tasks WHERE id = $1`,
			task).Scan(&changed, &updated))
		return changed, updated
	}
	changed, _ := read()
	require.Nil(t, changed, "a new task's repeat has not changed")

	var last *time.Time
	for _, c := range repeatChanges {
		require.NoError(t, db.AsUser(t, user, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE gray.tasks SET `+c.set+` WHERE id = $1`, task)
			return err
		}), c.name)
		changed, updated := read()
		if c.changes {
			if assert.NotNil(t, changed, "%s changes how the task repeats", c.name) {
				assert.True(t, changed.Equal(updated), "%s: repeat_changed_at %s is the update's updated_at %s",
					c.name, changed, updated)
			}
			last = changed
			continue
		}
		assert.Equal(t, last, changed, "%s leaves repeat_changed_at alone", c.name)
	}
}

// TestAppRoleCannotWriteRepeatChangedAt: gray_app holds no grant on
// repeat_changed_at, so no write path of the server can set it, backdate it
// or clear it; and none on rolled_forward but INSERT, since task_events is
// append-only. TestAppRoleUpdatableColumns and
// TestAppRoleInsertableColumns hold the grants whole.
func TestAppRoleCannotWriteRepeatChangedAt(t *testing.T) {
	db := testdb.Fresh(t)
	a := newAccount(t, db)

	_, err := execAs(t, db, a.user, `UPDATE gray.tasks SET repeat_changed_at = now() - interval '1 year' WHERE id = $1`, a.task)
	requirePermissionDenied(t, err)
	_, err = execAs(t, db, a.user, `UPDATE gray.tasks SET repeat_changed_at = NULL WHERE id = $1`, a.task)
	requirePermissionDenied(t, err)
	_, err = execAs(t, db, a.user, `
		INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by, repeat_changed_at)
		VALUES ($1, 'backdated', 'stay', $2, now() - interval '1 year')`, a.project, a.user)
	requirePermissionDenied(t, err)
	_, err = execAs(t, db, a.user, `UPDATE gray.task_events SET rolled_forward = true WHERE task_id = $1`, a.task)
	requirePermissionDenied(t, err)

	n, err := execAs(t, db, a.user, `
		INSERT INTO gray.task_events (task_id, project_id, kind, occurrence_date, actor_id, rolled_forward)
		VALUES ($1, $2, 'skipped', DATE '2026-12-01', $3, true)`, a.task, a.project, a.user)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n, "gray_app may say a skipped event was a roll")
}

// The statements by which the release before migration 0015 writes events
// (internal/store's addEventSQL and rollForwardSQL at version 14), word for
// word. They name the columns they set, so they leave rolled_forward out.
const (
	addEventSQLAt14 = `INSERT INTO gray.task_events (task_id, project_id, kind, occurrence_date, actor_id)
SELECT t.id, t.project_id, $2::text, $3::date, gray.current_user_id()
FROM gray.tasks t WHERE t.id = $1 AND t.deleted_at IS NULL
  AND EXISTS (SELECT 1 FROM gray.projects p WHERE p.id = t.project_id AND p.deleted_at IS NULL)`

	rollForwardSQLAt14 = `WITH moves AS (
    SELECT m.id, m.old_due, m.new_due
    FROM unnest($1::uuid[], $2::date[], $3::date[]) AS m(id, old_due, new_due)
), locked AS (
    SELECT t.id
    FROM gray.tasks t JOIN moves ON moves.id = t.id
    WHERE t.due_date = moves.old_due AND t.completed_at IS NULL
      AND t.overdue_mode = 'bump_next' AND t.deleted_at IS NULL
  AND EXISTS (SELECT 1 FROM gray.projects p WHERE p.id = t.project_id AND p.deleted_at IS NULL)
      AND NOT EXISTS (SELECT 1 FROM gray.task_events e WHERE e.task_id = t.id AND e.occurred_at >= now())
    FOR UPDATE OF t SKIP LOCKED
), moved AS (
    UPDATE gray.tasks AS t SET due_date = moves.new_due
    FROM moves JOIN locked ON locked.id = moves.id
    WHERE t.id = moves.id AND t.due_date = moves.old_due
    RETURNING t.id, t.project_id, moves.old_due
)
INSERT INTO gray.task_events (task_id, project_id, kind, occurrence_date, actor_id)
SELECT moved.id, moved.project_id, 'skipped', moved.old_due, gray.current_user_id()
FROM moved`
)

// TestTrackRecordMigrationKeepsWhatIsThere migrates a database at version
// 14 that holds repeating tasks and their events, written by the release
// before's own statements. Every existing task's repeat_changed_at and
// every existing event's rolled_forward is null after it: the record
// counts an existing task from when it was made, and reads an existing
// skip from its shape. The safety check passes. And the release before,
// which keeps serving until the new server is ready, still writes: its
// inserts, which leave rolled_forward out, write null, unknown, never a
// person's false; its roll still moves a task; and its edit of a task's
// rule, which knows nothing of the trigger, still moves
// repeat_changed_at.
func TestTrackRecordMigrationKeepsWhatIsThere(t *testing.T) {
	ctx := context.Background()
	db := testdb.AtVersion(t, trackRecordVersion-1)
	user := db.NewUser(t, "UTC")
	project := db.PersonalProject(t, user)

	var daily, weekly uuid.UUID
	require.NoError(t, db.AsUser(t, user, func(tx pgx.Tx) error {
		s := idScanner{tx: tx}
		daily = s.id(`INSERT INTO gray.tasks (project_id, title, due_date, rrule, repeat_mode, overdue_mode, created_by)
			VALUES ($1, 'daily', current_date - 3, 'FREQ=DAILY', 'schedule', 'bump_next', $2) RETURNING id`, project, user)
		weekly = s.id(`INSERT INTO gray.tasks (project_id, title, due_date, rrule, repeat_mode, overdue_mode, created_by)
			VALUES ($1, 'weekly', current_date, 'FREQ=WEEKLY', 'after_today', 'stay', $2) RETURNING id`, project, user)
		if s.err != nil {
			return s.err
		}
		for _, e := range []struct {
			task uuid.UUID
			kind string
		}{{daily, "completed"}, {daily, "skipped"}, {weekly, "completed"}, {weekly, "reopened"}} {
			if _, err := tx.Exec(ctx, addEventSQLAt14, e.task, e.kind, time.Now().UTC().Format(time.DateOnly)); err != nil {
				return err
			}
		}
		return nil
	}))
	// The rule was changed before the migration, which nothing recorded.
	require.NoError(t, db.AsUser(t, user, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE gray.tasks SET rrule = 'FREQ=WEEKLY;INTERVAL=2' WHERE id = $1`, weekly)
		return err
	}))

	require.NoError(t, migrate.UpTo(ctx, db.OwnerURL, trackRecordVersion))
	requireRecorded(t, db, trackRecordVersion, false)
	require.NoError(t, schemacheck.Check(ctx, db.App, trackRecordVersion))

	var changed, rolled int
	require.NoError(t, db.Owner.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM gray.tasks WHERE repeat_changed_at IS NOT NULL),
		(SELECT count(*) FROM gray.task_events WHERE rolled_forward IS NOT NULL)`).Scan(&changed, &rolled))
	assert.Zero(t, changed, "no existing task's repeat is known to have changed")
	assert.Zero(t, rolled, "no existing event is known to be a roll or not")

	// The release before keeps serving: an action's event, a roll and an
	// edit, by its own statements.
	require.NoError(t, db.AsUser(t, user, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, addEventSQLAt14, weekly, "completed", time.Now().UTC().Format(time.DateOnly)); err != nil {
			return err
		}
		var due, today string
		if err := tx.QueryRow(ctx, `SELECT due_date::text, current_date::text FROM gray.tasks WHERE id = $1`, daily).
			Scan(&due, &today); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, rollForwardSQLAt14, []uuid.UUID{daily}, []string{due}, []string{today})
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			t.Errorf("the release before's roll moved %d tasks, not 1", tag.RowsAffected())
		}
		return nil
	}))
	var nulls, events int
	require.NoError(t, db.Owner.QueryRow(ctx, `SELECT count(*) FILTER (WHERE rolled_forward IS NULL), count(*)
		FROM gray.task_events WHERE task_id = ANY($1)`, []uuid.UUID{daily, weekly}).Scan(&nulls, &events))
	assert.Equal(t, 6, events, "four events before, a completion and a roll's skip after")
	assert.Equal(t, events, nulls, "the release before writes rolled_forward as null, unknown")

	require.NoError(t, db.AsUser(t, user, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE gray.tasks SET rrule = $2, repeat_mode = $3 WHERE id = $1`,
			weekly, "FREQ=WEEKLY;INTERVAL=3", "after_today")
		return err
	}))
	var at, updated *time.Time
	require.NoError(t, db.Owner.QueryRow(ctx, `SELECT repeat_changed_at, updated_at FROM gray.tasks WHERE id = $1`,
		weekly).Scan(&at, &updated))
	if assert.NotNil(t, at, "an edit of the rule by the release before moves repeat_changed_at") {
		assert.True(t, at.Equal(*updated))
	}
}

// Migration 0015 locks gray.tasks and gray.task_events as 0011 locks its
// tables: with NOWAIT, again every 50 ms while a request holds either, for
// at most 30 seconds, never queueing. So a request that holds task_events
// for about a second delays the migration by that long; another request
// reading tasks and logging an event meanwhile is not held up behind it;
// and the migration then completes.
func TestTrackRecordMigrationWaitsOutARequest(t *testing.T) {
	ctx := context.Background()
	db := testdb.AtVersion(t, trackRecordVersion-1)
	a := newAccount(t, db)

	holder := beginRequest(t, db, a.user)
	_, err := holder.Exec(ctx, `SELECT count(*) FROM gray.task_events`)
	require.NoError(t, err)
	held := time.Now()

	done := make(chan error, 1)
	go func() { done <- migrate.UpTo(ctx, db.OwnerURL, trackRecordVersion) }()
	waitForMigration(t, db, done, `wait_event = 'PgSleep'`, "sleeping between attempts")

	probe := beginRequest(t, db, a.user)
	_, err = probe.Exec(ctx, `SELECT count(*) FROM gray.tasks`)
	require.NoError(t, err, "a request reading tasks while the migration retries")
	_, err = probe.Exec(ctx, addEventSQLAt14, a.task, "completed", nil)
	require.NoError(t, err, "a request logging an event while the migration retries")
	require.NoError(t, probe.Commit(ctx))

	time.Sleep(time.Until(held.Add(time.Second)))
	require.NoError(t, holder.Commit(ctx))
	require.NoError(t, <-done)
	requireRecorded(t, db, trackRecordVersion, false)
}

// trackRecordCheckSQL is the owner's check that migration 0015 applied
// (docs/deploy-runbook.md, "Migration 15: track record"): the trigger's
// function, the trigger, gray_app's grant on rolled_forward, and no grant
// on repeat_changed_at.
const trackRecordCheckSQL = `SELECT (to_regprocedure('gray.set_repeat_changed_at()') IS NOT NULL)
        || '|' || (SELECT count(*) FROM pg_trigger WHERE tgrelid = 'gray.tasks'::regclass AND tgname = 'set_repeat_changed_at')
        || '|' || has_column_privilege('gray_app', 'gray.task_events', 'rolled_forward', 'INSERT')
        || '|' || has_column_privilege('gray_app', 'gray.tasks', 'repeat_changed_at', 'UPDATE');`

// The runbook's check says what it says it does: "true|1|true|false" once
// migration 0015 applied, and an error before, when the columns are not
// there.
func TestTrackRecordMigrationCheck(t *testing.T) {
	ctx := context.Background()
	db := testdb.AtVersion(t, trackRecordVersion-1)
	runbook, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "deploy-runbook.md"))
	require.NoError(t, err)
	assert.Contains(t, strings.Join(strings.Fields(string(runbook)), " "), strings.Join(strings.Fields(trackRecordCheckSQL), " "),
		"docs/deploy-runbook.md gives the owner this check")

	var got string
	require.Error(t, db.Owner.QueryRow(ctx, trackRecordCheckSQL).Scan(&got), "before the migration")
	require.NoError(t, migrate.UpTo(ctx, db.OwnerURL, trackRecordVersion))
	require.NoError(t, db.Owner.QueryRow(ctx, trackRecordCheckSQL).Scan(&got))
	assert.Equal(t, "true|1|true|false", got)
}
