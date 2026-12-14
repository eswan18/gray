package dbtest

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/testdb"
)

// SQLSTATE codes the constraint tests expect.
const (
	invalidParameterValue = "22023"
	foreignKeyViolation   = "23503"
	uniqueViolation       = "23505"
	checkViolation        = "23514"
)

// TestConstraints checks the table constraints against real
// Postgres. Everything is seeded through db.Owner, which bypasses row-level
// security. Each statement on the pool runs in its own transaction, so a
// failing one cannot abort the next.
func TestConstraints(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	user := insertUser(t, db)
	project := insertProject(t, db, user)

	// Each row inserts one task into project with insertTask: a one-off with
	// overdue_mode 'stay', overridden by the row's columns. An empty
	// constraint means the insert must succeed; otherwise it must fail with a
	// check violation on that constraint.
	taskRows := []struct {
		name       string
		cols       map[string]any
		constraint string
	}{
		{"one-off with ready date", cols{"ready_date": "2026-12-01"}, ""},
		{"one-off with lead", cols{"ready_lead_days": 3}, "tasks_ready_lead_days_repeating_only"},
		{"one-off with repeat mode", cols{"repeat_mode": "schedule"}, "tasks_repeat_mode_repeating_only"},
		{"one-off with bump_next", cols{"overdue_mode": "bump_next"}, "tasks_bump_next_repeating_only"},
		{"repeating, complete", repeating(cols{"ready_lead_days": 3}), ""},
		{"repeating without due date", repeating(cols{"due_date": nil}), "tasks_repeating_needs_due_date"},
		{"repeating without repeat mode", repeating(cols{"repeat_mode": nil}), "tasks_repeating_needs_repeat_mode"},
		{"repeating with ready date", repeating(cols{"ready_date": "2026-12-01"}), "tasks_ready_date_one_off_only"},
		{"unknown overdue mode", cols{"overdue_mode": "later"}, "tasks_overdue_mode_check"},
		// The value list of repeat_mode and the range of ready_lead_days.
		{"unknown repeat mode", repeating(cols{"repeat_mode": "weekly"}), "tasks_repeat_mode_check"},
		{"negative lead days", repeating(cols{"ready_lead_days": -1}), "tasks_ready_lead_days_check"},
	}
	for _, row := range taskRows {
		t.Run(row.name, func(t *testing.T) {
			_, err := insertTask(ctx, db, project, row.cols)
			if row.constraint == "" {
				require.NoError(t, err)
				return
			}
			requirePgError(t, err, checkViolation, row.constraint)
		})
	}

	t.Run("priority 0 and 5", func(t *testing.T) {
		for _, priority := range []int{0, 5} {
			_, err := insertTask(ctx, db, project, cols{"priority": priority})
			requirePgError(t, err, checkViolation, "tasks_priority_check")
		}
	})

	// The same value lists on the other tables.
	otherChecks := []struct {
		name, sql  string
		args       []any
		constraint string
	}{
		{"unknown new-task repeat mode",
			`INSERT INTO gray.users (idp_user_id, timezone, new_task_repeat_mode)
			 VALUES (gen_random_uuid()::text, 'UTC', 'weekly')`,
			nil, "users_new_task_repeat_mode_check"},
		{"unknown new-task overdue mode",
			`INSERT INTO gray.users (idp_user_id, timezone, new_task_overdue_mode)
			 VALUES (gen_random_uuid()::text, 'UTC', 'later')`,
			nil, "users_new_task_overdue_mode_check"},
		{"unknown member role",
			`INSERT INTO gray.project_members (project_id, user_id, role) VALUES ($1, $2, 'admin')`,
			[]any{project, user}, "project_members_role_check"},
		{"unknown event kind",
			`INSERT INTO gray.task_events (task_id, project_id, kind)
			 VALUES ($1, $2, 'deleted')`,
			[]any{mustInsertTask(t, db, project), project}, "task_events_kind_check"},
	}
	for _, row := range otherChecks {
		t.Run(row.name, func(t *testing.T) {
			_, err := db.Owner.Exec(ctx, row.sql, row.args...)
			requirePgError(t, err, checkViolation, row.constraint)
		})
	}

	// An unknown zone is refused by the check_iana_timezone trigger, which
	// fires before the table's CHECK and raises invalid_parameter_value, not a
	// check violation.
	t.Run("invalid timezone", func(t *testing.T) {
		_, err := insertUserWithTimezone(ctx, db, "Mars/Phobos")
		requirePgError(t, err, invalidParameterValue, "")
	})

	t.Run("valid timezone", func(t *testing.T) {
		_, err := insertUserWithTimezone(ctx, db, "Pacific/Kiritimati")
		require.NoError(t, err)
	})

	// A label can be attached only to a task in the label's own project: a
	// task_labels row cannot name a project that matches both its task and
	// its label. The label's side is the task_labels_label_in_project
	// trigger's, the task's its composite foreign key's.
	t.Run("label from another project", func(t *testing.T) {
		a, b := insertProject(t, db, user), insertProject(t, db, user)
		task := mustInsertTask(t, db, a)
		label := insertLabel(t, db, b, "from b")
		for _, attempt := range []struct{ project, code, constraint string }{
			{a, checkViolation, "task_labels_label_in_project"},
			{b, foreignKeyViolation, "task_labels_task_fkey"},
		} {
			err := attachLabel(ctx, db, task, label, attempt.project)
			requirePgError(t, err, attempt.code, attempt.constraint)
		}
	})

	t.Run("duplicate live label name", func(t *testing.T) {
		p := insertProject(t, db, user)
		insertLabel(t, db, p, "errands")
		_, err := db.Owner.Exec(ctx,
			`INSERT INTO gray.labels (project_id, name) VALUES ($1, 'errands')`, p)
		requirePgError(t, err, uniqueViolation, "labels_project_id_folded_name_live_key")
	})

	// Only live labels hold their name: once a label is soft-deleted, a new
	// label in the same project may take it.
	t.Run("label name reuse", func(t *testing.T) {
		p := insertProject(t, db, user)
		label := insertLabel(t, db, p, "errands")
		_, err := db.Owner.Exec(ctx,
			`UPDATE gray.labels SET deleted_at = now() WHERE id = $1`, label)
		require.NoError(t, err)
		_, err = db.Owner.Exec(ctx,
			`INSERT INTO gray.labels (project_id, name) VALUES ($1, 'errands')`, p)
		require.NoError(t, err)
	})

	// A task has at most one live link to a label: the live unique index
	// (migration 0011) refuses a second. The server's writers never try,
	// since each locks the task first and adds only the links it lacks, so
	// the index is what stands behind a writer that did not.
	t.Run("duplicate live label link", func(t *testing.T) {
		p := insertProject(t, db, user)
		task := mustInsertTask(t, db, p)
		label := insertLabel(t, db, p, "errands")
		require.NoError(t, attachLabel(ctx, db, task, label, p))
		err := attachLabel(ctx, db, task, label, p)
		requirePgError(t, err, uniqueViolation, "task_labels_task_id_project_id_label_id_live_key")
	})

	// Only live links are unique: retired links are history, any number of
	// them, and a label taken off a task can be put back.
	t.Run("label link reuse", func(t *testing.T) {
		p := insertProject(t, db, user)
		task := mustInsertTask(t, db, p)
		label := insertLabel(t, db, p, "errands")
		for range 3 {
			require.NoError(t, attachLabel(ctx, db, task, label, p))
			_, err := db.Owner.Exec(ctx, `UPDATE gray.task_labels SET deleted_at = now()
				WHERE task_id = $1 AND label_id = $2 AND deleted_at IS NULL`, task, label)
			require.NoError(t, err)
		}
		require.NoError(t, attachLabel(ctx, db, task, label, p))
		var retired, live int
		require.NoError(t, db.Owner.QueryRow(ctx, `
			SELECT count(*) FILTER (WHERE deleted_at IS NOT NULL), count(*) FILTER (WHERE deleted_at IS NULL)
			FROM gray.task_labels WHERE task_id = $1`, task).Scan(&retired, &live))
		assert.Equal(t, 3, retired)
		assert.Equal(t, 1, live)
	})

	// The composite foreign keys carry a task's move to its comments and
	// events. A task with a live label cannot move; the next test shows it.
	t.Run("task moves project", func(t *testing.T) {
		a, b := insertProject(t, db, user), insertProject(t, db, user)
		task := mustInsertTask(t, db, a)
		comment := insertID(t, db, `
			INSERT INTO gray.comments (task_id, project_id, author_id, body)
			VALUES ($1, $2, $3, 'a comment') RETURNING id`, task, a, user)
		event := insertID(t, db, `
			INSERT INTO gray.task_events (task_id, project_id, kind, actor_id)
			VALUES ($1, $2, 'completed', $3) RETURNING id`, task, a, user)

		require.NoError(t, moveTask(ctx, db, task, b))

		var commentProject, eventProject string
		require.NoError(t, db.Owner.QueryRow(ctx, `
			SELECT (SELECT project_id FROM gray.comments WHERE id = $1),
			       (SELECT project_id FROM gray.task_events WHERE id = $2)`,
			comment, event).Scan(&commentProject, &eventProject))
		assert.Equal(t, b, commentProject, "comment's project_id")
		assert.Equal(t, b, eventProject, "event's project_id")
	})

	t.Run("task with label moves project", func(t *testing.T) {
		a, b := insertProject(t, db, user), insertProject(t, db, user)
		task := mustInsertTask(t, db, a)
		label := insertLabel(t, db, a, "from a")
		require.NoError(t, attachLabel(ctx, db, task, label, a))

		err := moveTask(ctx, db, task, b)
		requirePgError(t, err, checkViolation, "task_labels_label_in_project")
	})

	t.Run("updated_at advances", func(t *testing.T) {
		task := mustInsertTask(t, db, project)
		_, err := db.Owner.Exec(ctx,
			`UPDATE gray.tasks SET title = 'renamed' WHERE id = $1`, task)
		require.NoError(t, err)

		var advanced bool
		require.NoError(t, db.Owner.QueryRow(ctx,
			`SELECT updated_at > created_at FROM gray.tasks WHERE id = $1`,
			task).Scan(&advanced))
		assert.True(t, advanced, "updated_at did not advance past created_at")
	})
}

// The time zone rule (check_iana_timezone, migration 0004) refuses the
// posix/ and right/ copies of the zones that a zone directory may hold
// beside the real names. The images the tests run on, postgres:18-alpine
// and the Debian postgres:18, hold neither, so there is nothing to try and
// the test skips; on a database whose pg_timezone_names lists any, it tries
// each, and the real zone each copies is accepted. Postgres leaves a zone
// that counts leap seconds out of pg_timezone_names (pg_tz_acceptable, in
// its src/timezone/pgtz.c), and every right/ zone does, so that half of the
// rule is a second line behind Postgres's own.
//
// So that the rule is held to both copies where they cannot be tried, as
// in CI, the test first reads the rule's own text, as TestAPITasksIsFenced
// reads the fence's. (On postgres:18-alpine with Debian bookworm's
// zoneinfo/posix and zoneinfo/right copied in, pg_timezone_names lists 598
// posix/ zones and no right/ one; there the test runs whole, and fails
// without the posix/ clause.)
func TestZoneDirectoryCopiesAreRefused(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	var rule string
	require.NoError(t, db.Owner.QueryRow(ctx,
		`SELECT pg_get_functiondef('gray.check_iana_timezone()'::regprocedure)`).Scan(&rule))
	for _, copies := range []string{"posix", "right"} {
		assert.Contains(t, rule, "AND name NOT LIKE '"+copies+"/%'", "the time zone rule no longer refuses %s/ zones", copies)
	}
	rows, err := db.Owner.Query(ctx, `
		SELECT name FROM pg_timezone_names WHERE name LIKE 'posix/%' OR name LIKE 'right/%' ORDER BY name`)
	require.NoError(t, err)
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	if len(names) == 0 {
		t.Skip("this image's zone directory holds no posix/ or right/ zones (postgres:18-alpine holds neither), " +
			"so the time zone rule's refusal of them cannot be tried here")
	}
	for _, name := range names {
		_, err := insertUserWithTimezone(ctx, db, name)
		requirePgError(t, err, invalidParameterValue, "")
		original := name[strings.Index(name, "/")+1:]
		if strings.Contains(original, "/") || original == "UTC" {
			_, err := insertUserWithTimezone(ctx, db, original)
			assert.NoError(t, err, "%s, which %s copies", original, name)
		}
	}
}

// Every table maintains updated_at with gray.set_updated_at and has row-level
// security enabled and forced.
func TestTablesHaveUpdatedAtTriggerAndForcedRLS(t *testing.T) {
	db := testdb.Fresh(t)
	rows, err := db.Owner.Query(context.Background(), `
		SELECT c.relname, c.relrowsecurity, c.relforcerowsecurity,
		       EXISTS (SELECT 1 FROM information_schema.triggers tr
		               WHERE tr.event_object_schema = 'gray'
		                 AND tr.event_object_table = c.relname
		                 AND tr.event_manipulation = 'UPDATE'
		                 AND tr.action_timing = 'BEFORE'
		                 AND tr.action_orientation = 'ROW'
		                 AND tr.action_statement = 'EXECUTE FUNCTION gray.set_updated_at()')
		FROM pg_class c
		WHERE c.relnamespace = 'gray'::regnamespace AND c.relkind = 'r'
		ORDER BY c.relname`)
	require.NoError(t, err)

	type table struct {
		Name                            string
		RLS, ForceRLS, UpdatedAtTrigger bool
	}
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[table])
	require.NoError(t, err)

	want := []string{"account_access", "comments", "filters", "images", "labels", "project_members", "projects",
		"task_events", "task_labels", "tasks", "users"}
	require.Len(t, got, len(want))
	for i, tbl := range got {
		assert.Equal(t, want[i], tbl.Name)
		assert.True(t, tbl.RLS, "%s: row-level security not enabled", tbl.Name)
		assert.True(t, tbl.ForceRLS, "%s: row-level security not forced", tbl.Name)
		assert.True(t, tbl.UpdatedAtTrigger, "%s: no updated_at trigger", tbl.Name)
	}
}

// cols names task columns and their values; nil is NULL.
type cols = map[string]any

// repeating returns a complete repeating task's columns with over applied.
func repeating(over cols) cols {
	c := cols{"rrule": "FREQ=WEEKLY", "due_date": "2026-12-07", "repeat_mode": "schedule"}
	maps.Copy(c, over)
	return c
}

// insertTask inserts a one-off task with overdue_mode 'stay' into
// projectID, with c overriding those columns, and returns its id.
func insertTask(ctx context.Context, db *testdb.DB, projectID string, c cols) (string, error) {
	values := cols{"project_id": projectID, "title": "a task", "overdue_mode": "stay"}
	maps.Copy(values, c)
	names := slices.Sorted(maps.Keys(values))
	params := make([]string, len(names))
	args := make([]any, len(names))
	for i, name := range names {
		params[i] = fmt.Sprintf("$%d", i+1)
		args[i] = values[name]
	}
	var id string
	err := db.Owner.QueryRow(ctx, fmt.Sprintf(
		`INSERT INTO gray.tasks (%s) VALUES (%s) RETURNING id`,
		strings.Join(names, ", "), strings.Join(params, ", ")), args...).Scan(&id)
	return id, err
}

func mustInsertTask(t *testing.T, db *testdb.DB, projectID string) string {
	t.Helper()
	id, err := insertTask(context.Background(), db, projectID, nil)
	require.NoError(t, err)
	return id
}

func insertUser(t *testing.T, db *testdb.DB) string {
	t.Helper()
	id, err := insertUserWithTimezone(context.Background(), db, "UTC")
	require.NoError(t, err)
	return id
}

func insertUserWithTimezone(ctx context.Context, db *testdb.DB, timezone string) (string, error) {
	var id string
	err := db.Owner.QueryRow(ctx, `
		INSERT INTO gray.users (idp_user_id, timezone)
		VALUES (gen_random_uuid()::text, $1) RETURNING id`, timezone).Scan(&id)
	return id, err
}

func insertProject(t *testing.T, db *testdb.DB, createdBy string) string {
	t.Helper()
	return insertID(t, db, `
		INSERT INTO gray.projects (name, created_by) VALUES ('a project', $1)
		RETURNING id`, createdBy)
}

func insertLabel(t *testing.T, db *testdb.DB, projectID, name string) string {
	t.Helper()
	return insertID(t, db, `
		INSERT INTO gray.labels (project_id, name) VALUES ($1, $2) RETURNING id`,
		projectID, name)
}

func attachLabel(ctx context.Context, db *testdb.DB, taskID, labelID, projectID string) error {
	_, err := db.Owner.Exec(ctx, `
		INSERT INTO gray.task_labels (task_id, label_id, project_id)
		VALUES ($1, $2, $3)`, taskID, labelID, projectID)
	return err
}

func moveTask(ctx context.Context, db *testdb.DB, taskID, projectID string) error {
	_, err := db.Owner.Exec(ctx,
		`UPDATE gray.tasks SET project_id = $1 WHERE id = $2`, projectID, taskID)
	return err
}

// insertID runs an INSERT ... RETURNING id as the owner and returns the id.
func insertID(t *testing.T, db *testdb.DB, sql string, args ...any) string {
	t.Helper()
	var id string
	require.NoError(t, db.Owner.QueryRow(context.Background(), sql, args...).Scan(&id))
	return id
}

// requirePgError asserts that err is a Postgres error with SQLSTATE code,
// raised by the named constraint ("" for none).
func requirePgError(t *testing.T, err error, code, constraint string) {
	t.Helper()
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	assert.Equal(t, code, pgErr.Code, pgErr.Message)
	assert.Equal(t, constraint, pgErr.ConstraintName, pgErr.Message)
}
