package dbtest

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/testdb"
)

// computedRow is a task as gray.tasks_computed shows it. Pointers hold
// columns that could be NULL.
type computedRow struct {
	ID             uuid.UUID  `db:"id"`
	DueDate        *time.Time `db:"due_date"`
	DisplayDueDate *time.Time `db:"display_due_date"`
	Today          time.Time  `db:"today"`
	Labels         []string   `db:"labels"`
	IsExpired      *bool      `db:"is_expired"`
	IsOverdue      *bool      `db:"is_overdue"`
	IsReady        *bool      `db:"is_ready"`
	IsRecurring    *bool      `db:"is_recurring"`
}

// publicRow is a task as api.tasks shows it.
type publicRow struct {
	ID          uuid.UUID  `db:"id"`
	DueDate     *time.Time `db:"due_date"`
	Labels      []string   `db:"labels"`
	IsOverdue   *bool      `db:"is_overdue"`
	IsReady     *bool      `db:"is_ready"`
	IsRecurring *bool      `db:"is_recurring"`
	CompletedAt *time.Time `db:"completed_at"`
}

// taskView is one seeded task as each view shows it, read in the
// transaction that seeded it.
type taskView struct {
	today    time.Time    // the user's date in that transaction
	stored   *time.Time   // gray.tasks.due_date
	computed *computedRow // nil when gray.tasks_computed leaves the task out
	public   *publicRow   // nil when api.tasks leaves it out
}

// day returns the user's today moved by offset days.
func (v taskView) day(offset int) time.Time { return v.today.AddDate(0, 0, offset) }

// viewCase is a task to seed and what the views must show of it.
type viewCase struct {
	name string
	// set gives gray.tasks columns as SQL expressions; see insertTaskAt.
	// Unset columns are a one-off, incomplete 'stay' task in the user's
	// personal project.
	set map[string]string
	// timed cases assert nothing in the first minute of the user's day,
	// before a due_time of 00:00 has passed.
	timed bool
	// seed, when set, adds rows for the task after it is inserted.
	seed  func(ctx context.Context, tx pgx.Tx, task uuid.UUID) error
	check func(t *testing.T, v taskView)
}

// TestViewComputedColumns seeds every case for one user in America/Chicago
// and reads both views back in the same transaction. now() is fixed for a
// transaction, so the dates the seeding statements compute and the views'
// today agree even across midnight.
func TestViewComputedColumns(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	user := db.NewUser(t, "America/Chicago")

	var archived uuid.UUID
	require.NoError(t, db.AsUser(t, user, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT gray.create_project('Archive')`).Scan(&archived); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE gray.projects SET deleted_at = now() WHERE id = $1`, archived)
		return err
	}), "seed a soft-deleted project")

	repeating := func(dueDate, leadDays string) map[string]string {
		c := map[string]string{"rrule": "'FREQ=WEEKLY'", "repeat_mode": "'schedule'", "due_date": dueDate}
		if leadDays != "" {
			c["ready_lead_days"] = leadDays
		}
		return c
	}

	cases := []viewCase{
		{name: "stay, yesterday", set: map[string]string{"due_date": "today - 1"},
			check: func(t *testing.T, v taskView) {
				assertFlag(t, v, "is_overdue", true)
				assertDate(t, v.day(-1), v.public.DueDate, "api.tasks.due_date")
			}},
		{name: "stay, today", set: map[string]string{"due_date": "today"},
			check: func(t *testing.T, v taskView) {
				assertFlag(t, v, "is_overdue", false)
			}},
		{name: "stay, completed yesterday's task",
			set: map[string]string{"due_date": "today - 1", "completed_at": "now()"},
			check: func(t *testing.T, v taskView) {
				assertFlag(t, v, "is_overdue", false)
				assert.NotNil(t, v.public.CompletedAt, "api.tasks.completed_at")
			}},
		{name: "bump_today, three days ago",
			set: map[string]string{"overdue_mode": "'bump_today'", "due_date": "today - 3"},
			check: func(t *testing.T, v taskView) {
				assertFlag(t, v, "is_overdue", false)
				assertDate(t, v.today, v.public.DueDate, "api.tasks.due_date")
				assertDate(t, v.today, v.computed.DisplayDueDate, "tasks_computed.display_due_date")
				assertDate(t, v.day(-3), v.computed.DueDate, "tasks_computed.due_date")
				assertDate(t, v.day(-3), v.stored, "gray.tasks.due_date")
			}},
		{name: "bump_today, completed",
			set: map[string]string{"overdue_mode": "'bump_today'", "due_date": "today - 3",
				"completed_at": "now()"},
			check: func(t *testing.T, v taskView) {
				assertFlag(t, v, "is_overdue", false)
				assertDate(t, v.day(-3), v.public.DueDate, "api.tasks.due_date")
			}},
		{name: "expire, yesterday",
			set: map[string]string{"overdue_mode": "'expire'", "due_date": "today - 1"},
			check: func(t *testing.T, v taskView) {
				require.NotNil(t, v.computed, "absent from gray.tasks_computed")
				assert.Nil(t, v.public, "present in api.tasks")
				assertBool(t, true, v.computed.IsExpired, "tasks_computed.is_expired")
			}},
		{name: "expire, today",
			set: map[string]string{"overdue_mode": "'expire'", "due_date": "today"},
			check: func(t *testing.T, v taskView) {
				requireShown(t, v)
				assertBool(t, false, v.computed.IsExpired, "tasks_computed.is_expired")
			}},
		{name: "expire, completed",
			set: map[string]string{"overdue_mode": "'expire'", "due_date": "today - 1",
				"completed_at": "now()"},
			check: func(t *testing.T, v taskView) {
				requireShown(t, v)
				assertBool(t, false, v.computed.IsExpired, "tasks_computed.is_expired")
			}},
		{name: "timed, earlier today", timed: true,
			set: map[string]string{"due_date": "today", "due_time": "'00:00'"},
			check: func(t *testing.T, v taskView) {
				assertFlag(t, v, "is_overdue", true)
			}},
		{name: "timed, bump_today, yesterday 00:00", timed: true,
			set: map[string]string{"overdue_mode": "'bump_today'", "due_date": "today - 1",
				"due_time": "'00:00'"},
			check: func(t *testing.T, v taskView) {
				assertFlag(t, v, "is_overdue", true)
				assertDate(t, v.today, v.public.DueDate, "api.tasks.due_date")
			}},
		{name: "ready date tomorrow", set: map[string]string{"ready_date": "today + 1"},
			check: func(t *testing.T, v taskView) {
				assertFlag(t, v, "is_ready", false)
			}},
		{name: "ready date today", set: map[string]string{"ready_date": "today"},
			check: func(t *testing.T, v taskView) {
				assertFlag(t, v, "is_ready", true)
			}},
		{name: "no ready date",
			check: func(t *testing.T, v taskView) {
				assertFlag(t, v, "is_ready", true)
			}},
		{name: "repeating, lead 3, due in 5 days", set: repeating("today + 5", "3"),
			check: func(t *testing.T, v taskView) {
				assertFlag(t, v, "is_ready", false)
				assertFlag(t, v, "is_recurring", true)
			}},
		{name: "repeating, lead 3, due in 3 days", set: repeating("today + 3", "3"),
			check: func(t *testing.T, v taskView) {
				assertFlag(t, v, "is_ready", true)
			}},
		{name: "repeating, no lead, due in 5 days", set: repeating("today + 5", ""),
			check: func(t *testing.T, v taskView) {
				assertFlag(t, v, "is_ready", true)
			}},
		{name: "soft-deleted task", seed: softDeleteTask,
			check: requireHidden},
		{name: "task in a soft-deleted project",
			set:   map[string]string{"project_id": fmt.Sprintf("'%s'", archived)},
			check: requireHidden},
		{name: "labels", seed: labelTask,
			check: func(t *testing.T, v taskView) {
				requireShown(t, v)
				assert.Equal(t, []string{"a", "b"}, v.computed.Labels, "tasks_computed.labels")
				assert.Equal(t, []string{"a", "b"}, v.public.Labels, "api.tasks.labels")
			}},
		{name: "no labels",
			check: func(t *testing.T, v taskView) {
				requireShown(t, v)
				for view, labels := range map[string][]string{
					"tasks_computed": v.computed.Labels, "api.tasks": v.public.Labels,
				} {
					assert.NotNil(t, labels, "%s.labels is NULL", view)
					assert.Empty(t, labels, "%s.labels", view)
				}
			}},
		// Undated tasks: no flag is NULL, nothing is bumped to a date.
		{name: "undated",
			check: func(t *testing.T, v taskView) {
				requireShown(t, v)
				assertBool(t, false, v.computed.IsExpired, "tasks_computed.is_expired")
				assertFlag(t, v, "is_overdue", false)
				assertFlag(t, v, "is_ready", true)
				assertFlag(t, v, "is_recurring", false)
				assert.Nil(t, v.public.DueDate, "api.tasks.due_date")
			}},
		{name: "bump_today, undated", set: map[string]string{"overdue_mode": "'bump_today'"},
			check: func(t *testing.T, v taskView) {
				requireShown(t, v)
				assert.Nil(t, v.computed.DisplayDueDate, "tasks_computed.display_due_date")
				assert.Nil(t, v.public.DueDate, "api.tasks.due_date")
				assertFlag(t, v, "is_overdue", false)
			}},
		// An undated task cannot have a due_time (TestDueTimeNeedsDueDate).
		{name: "expire, undated", set: map[string]string{"overdue_mode": "'expire'"},
			check: func(t *testing.T, v taskView) {
				requireShown(t, v)
				assertBool(t, false, v.computed.IsExpired, "tasks_computed.is_expired")
				assertFlag(t, v, "is_overdue", false)
			}},
	}

	ids := make([]uuid.UUID, len(cases))
	var (
		today       time.Time
		firstMinute bool
		stored      map[uuid.UUID]*time.Time
		computed    map[uuid.UUID]*computedRow
		public      map[uuid.UUID]*publicRow
		nulls       nullFlagCounts
	)
	err := db.AsUser(t, user, func(tx pgx.Tx) error {
		for i, c := range cases {
			id, err := insertTaskAt(ctx, tx, c.name, c.set)
			if err != nil {
				return fmt.Errorf("seed %q: %w", c.name, err)
			}
			ids[i] = id
			if c.seed != nil {
				if err := c.seed(ctx, tx, id); err != nil {
					return fmt.Errorf("seed %q: %w", c.name, err)
				}
			}
		}

		err := tx.QueryRow(ctx, `
			SELECT (now() AT TIME ZONE timezone)::date,
			       (now() AT TIME ZONE timezone)::time < '00:01'
			FROM gray.users WHERE id = gray.current_user_id()`).Scan(&today, &firstMinute)
		if err != nil {
			return err
		}
		if stored, err = readStoredDueDates(ctx, tx); err != nil {
			return err
		}
		if computed, err = readByID(ctx, tx, `
			SELECT id, due_date, display_due_date, today, labels,
			       is_expired, is_overdue, is_ready, is_recurring
			FROM gray.tasks_computed`, func(r *computedRow) uuid.UUID { return r.ID }); err != nil {
			return err
		}
		if public, err = readByID(ctx, tx, `
			SELECT id, due_date, labels, is_overdue, is_ready, is_recurring, completed_at
			FROM api.tasks`, func(r *publicRow) uuid.UUID { return r.ID }); err != nil {
			return err
		}
		nulls, err = countNullFlags(ctx, tx)
		if err != nil {
			return err
		}
		return errRollback
	})
	require.ErrorIs(t, err, errRollback)

	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.timed && firstMinute {
				t.Skip("a due_time of 00:00 has not passed in the first minute of the user's day")
			}
			c.check(t, taskView{today: today, stored: stored[ids[i]],
				computed: computed[ids[i]], public: public[ids[i]]})
		})
	}

	t.Run("today is the user's", func(t *testing.T) {
		require.NotEmpty(t, computed)
		for id, row := range computed {
			assert.Equal(t, today.Format(time.DateOnly), row.Today.Format(time.DateOnly), "task %s", id)
		}
	})

	// Across every seeded task, not only the undated ones.
	t.Run("no flag is NULL", func(t *testing.T) {
		assert.Positive(t, nulls.computedRows, "rows in gray.tasks_computed")
		assert.Positive(t, nulls.publicRows, "rows in api.tasks")
		assert.Zero(t, nulls.computedNulls, "gray.tasks_computed rows with a NULL flag")
		assert.Zero(t, nulls.publicNulls, "api.tasks rows with a NULL flag")
	})
}

// "Today" is each viewer's own. Pacific/Kiritimati (UTC+14) is always one or
// two days ahead of Etc/GMT+12 (UTC-12), so a task due on Etc/GMT+12's today
// is overdue in Kiritimati and not overdue in Etc/GMT+12.
func TestViewTodayIsTheViewersOwn(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	k := db.NewUser(t, "Pacific/Kiritimati")
	g := db.NewUser(t, "Etc/GMT+12")

	type flags struct{ Computed, Public *bool }
	overdue := map[uuid.UUID]flags{}
	// One transaction, switching user, so both users' today come from one now().
	err := db.AsUser(t, k, func(tx pgx.Tx) error {
		for _, user := range []uuid.UUID{k, g} {
			_, err := tx.Exec(ctx, `SELECT set_config('app.current_user_id', $1, true)`, user.String())
			if err != nil {
				return err
			}
			id, err := insertTaskAt(ctx, tx, "due on Etc/GMT+12's today",
				map[string]string{"due_date": "(now() AT TIME ZONE 'Etc/GMT+12')::date"})
			if err != nil {
				return err
			}
			var f flags
			if err := tx.QueryRow(ctx, `
				SELECT c.is_overdue, p.is_overdue
				FROM gray.tasks_computed c JOIN api.tasks p USING (id)
				WHERE id = $1`, id).Scan(&f.Computed, &f.Public); err != nil {
				return err
			}
			overdue[user] = f
		}
		return errRollback
	})
	require.ErrorIs(t, err, errRollback)

	for _, c := range []struct {
		name string
		user uuid.UUID
		want bool
	}{{"Pacific/Kiritimati", k, true}, {"Etc/GMT+12", g, false}} {
		f := overdue[c.user]
		assertBool(t, c.want, f.Computed, c.name+": tasks_computed.is_overdue")
		assertBool(t, c.want, f.Public, c.name+": api.tasks.is_overdue")
	}
}

func TestViewsShowNobodyNothing(t *testing.T) {
	db := testdb.Fresh(t)
	a := newAccount(t, db)
	count := func(n *[2]int) func(pgx.Tx) error {
		return func(tx pgx.Tx) error {
			return tx.QueryRow(context.Background(), `
				SELECT (SELECT count(*) FROM gray.tasks_computed),
				       (SELECT count(*) FROM api.tasks)`).Scan(&n[0], &n[1])
		}
	}
	var asUser, asNobody [2]int
	require.NoError(t, db.AsUser(t, a.user, count(&asUser)))
	require.NoError(t, db.AsNobody(t, count(&asNobody)))
	assert.Equal(t, [2]int{1, 1}, asUser, "the user's tasks in tasks_computed and api.tasks")
	assert.Equal(t, [2]int{0, 0}, asNobody, "nobody's tasks in tasks_computed and api.tasks")
}

// apiTaskColumns are api.tasks' public columns, in order, with their types.
// Renaming or removing one breaks saved filters (spec 7).
var apiTaskColumns = []struct{ name, typ string }{
	{"id", "uuid"},
	{"title", "text"},
	{"description", "text"},
	{"project", "text"},
	{"labels", "text[]"},
	{"priority", "smallint"},
	{"due_date", "date"},
	{"due_time", "time without time zone"},
	{"is_overdue", "boolean"},
	{"is_ready", "boolean"},
	{"is_recurring", "boolean"},
	{"completed_at", "timestamp with time zone"},
	{"created_at", "timestamp with time zone"},
	{"updated_at", "timestamp with time zone"},
}

func TestViewColumns(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	fieldNames := func(t *testing.T, sql string) []string {
		t.Helper()
		var names []string
		require.NoError(t, db.AsNobody(t, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, sql)
			if err != nil {
				return err
			}
			defer rows.Close()
			for _, f := range rows.FieldDescriptions() {
				names = append(names, f.Name)
			}
			return nil
		}))
		return names
	}

	t.Run("api.tasks", func(t *testing.T) {
		want := make([]string, len(apiTaskColumns))
		for i, c := range apiTaskColumns {
			want[i] = c.name
		}
		assert.Equal(t, want, fieldNames(t, `SELECT * FROM api.tasks LIMIT 0`))
	})

	t.Run("api.tasks types", func(t *testing.T) {
		rows, err := db.Owner.Query(ctx, `
			SELECT attname::text, format_type(atttypid, atttypmod)
			FROM pg_attribute
			WHERE attrelid = 'api.tasks'::regclass AND attnum > 0 AND NOT attisdropped
			ORDER BY attnum`)
		require.NoError(t, err)
		got, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
			var name, typ string
			err := row.Scan(&name, &typ)
			return name + " " + typ, err
		})
		require.NoError(t, err)
		want := make([]string, len(apiTaskColumns))
		for i, c := range apiTaskColumns {
			want[i] = c.name + " " + c.typ
		}
		assert.Equal(t, want, got)
	})

	// gray.tasks_computed carries every column of gray.tasks but
	// repeat_changed_at (migration 0015), which only a track record reads,
	// from gray.tasks by the task's key (internal/store, recordTaskSQL), so
	// that the migration replaced no view.
	t.Run("gray.tasks_computed", func(t *testing.T) {
		tasks := fieldNames(t, `SELECT * FROM gray.tasks LIMIT 0`)
		require.Contains(t, tasks, "repeat_changed_at")
		want := append(slices.DeleteFunc(tasks, func(c string) bool { return c == "repeat_changed_at" }),
			"project_name", "labels", "today", "display_due_date",
			"is_expired", "is_overdue", "is_ready", "is_recurring", "label_ids")
		assert.Equal(t, want, fieldNames(t, `SELECT * FROM gray.tasks_computed LIMIT 0`))
	})
}

// Both views are security barriers and neither is security_invoker: they run
// with their owner's rights (spec 5.4). They are the only views.
func TestViewOptions(t *testing.T) {
	db := testdb.Fresh(t)
	rows, err := db.Owner.Query(context.Background(), `
		SELECT n.nspname || '.' || c.relname, coalesce(c.reloptions, '{}')
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('v', 'm')
		  AND n.nspname NOT IN ('pg_catalog', 'information_schema')
		ORDER BY 1`)
	require.NoError(t, err)
	type view struct {
		Name    string
		Options []string
	}
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[view])
	require.NoError(t, err)
	assert.Equal(t, []view{
		{"api.tasks", []string{"security_barrier=true"}},
		{"gray.tasks_computed", []string{"security_barrier=true"}},
	}, got)
}

// api.tasks reads gray.tasks_computed through a sub-query that ends in
// OFFSET 0, the fence, which Postgres never pushes a condition into, so a
// filter's expressions run only on rows the policies have passed
// (migration 0011). The sub-query names its 15 columns, so that a column
// added to gray.tasks_computed cannot reach api.tasks when the view is
// replaced. Postgres stores a star expanded, so a SELECT c.* would show
// here as every column of gray.tasks_computed, label_ids and project_id
// among them, and fail the comparison.
func TestAPITasksIsFenced(t *testing.T) {
	db := testdb.Fresh(t)
	var def string
	require.NoError(t, db.Owner.QueryRow(context.Background(),
		`SELECT pg_get_viewdef('api.tasks'::regclass)`).Scan(&def))
	def = strings.Join(strings.Fields(def), " ")
	assert.Contains(t, def, "FROM gray.tasks_computed c")
	assert.Contains(t, def, "OFFSET 0) fence")
	inner := regexp.MustCompile(`\( ?SELECT (.*?) FROM gray\.tasks_computed c`).FindStringSubmatch(def)
	require.NotNil(t, inner, def)
	assert.Equal(t, []string{"c.id", "c.title", "c.description", "c.project_name", "c.labels", "c.priority",
		"c.display_due_date", "c.due_time", "c.is_overdue", "c.is_ready", "c.is_recurring", "c.completed_at",
		"c.created_at", "c.updated_at", "c.is_expired"}, strings.Split(inner[1], ", "))
}

// insertTaskAt inserts a task titled title as the transaction's user and
// returns its id. set gives columns as SQL expressions, which may use today,
// the user's date in their own time zone, and personal, their personal
// project, both read in the inserting statement. Unset columns are a one-off,
// incomplete 'stay' task in the personal project, created by the user.
func insertTaskAt(ctx context.Context, tx pgx.Tx, title string, set map[string]string) (uuid.UUID, error) {
	values := map[string]string{"project_id": "personal", "title": "$1", "overdue_mode": "'stay'",
		"created_by": "gray.current_user_id()"}
	maps.Copy(values, set)
	names := slices.Sorted(maps.Keys(values))
	exprs := make([]string, len(names))
	for i, name := range names {
		exprs[i] = values[name]
	}
	var id uuid.UUID
	err := tx.QueryRow(ctx, fmt.Sprintf(`
		INSERT INTO gray.tasks (%s)
		SELECT %s
		FROM (SELECT (now() AT TIME ZONE timezone)::date AS today,
		             personal_project_id AS personal
		      FROM gray.users WHERE id = gray.current_user_id()) AS me
		RETURNING id`, strings.Join(names, ", "), strings.Join(exprs, ", ")), title).Scan(&id)
	return id, err
}

// labelTask gives task the labels b and a. It also gives it a soft-deleted
// label c and a label d through a soft-deleted link, neither of which the
// views may show. gray_app cannot insert a row already deleted, so c and d's
// link are deleted once inserted.
func labelTask(ctx context.Context, tx pgx.Tx, task uuid.UUID) error {
	_, err := tx.Exec(ctx, `
		WITH label AS (
			INSERT INTO gray.labels (project_id, name)
			SELECT t.project_id, l.name
			FROM gray.tasks t, unnest('{b,a,c,d}'::text[]) AS l(name)
			WHERE t.id = $1
			RETURNING id, project_id
		)
		INSERT INTO gray.task_labels (task_id, label_id, project_id)
		SELECT $1, id, project_id
		FROM label`, task)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		UPDATE gray.labels SET deleted_at = now()
		WHERE name = 'c' AND id IN (SELECT label_id FROM gray.task_labels WHERE task_id = $1)`, task)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		UPDATE gray.task_labels SET deleted_at = now()
		WHERE task_id = $1
		  AND label_id IN (SELECT id FROM gray.labels WHERE name = 'd')`, task)
	return err
}

// softDeleteTask soft-deletes task, which gray_app cannot insert already
// deleted.
func softDeleteTask(ctx context.Context, tx pgx.Tx, task uuid.UUID) error {
	_, err := tx.Exec(ctx, `UPDATE gray.tasks SET deleted_at = now() WHERE id = $1`, task)
	return err
}

// readStoredDueDates reads gray.tasks.due_date for every task the
// transaction's user can see, deleted ones included.
func readStoredDueDates(ctx context.Context, tx pgx.Tx) (map[uuid.UUID]*time.Time, error) {
	rows, err := tx.Query(ctx, `SELECT id, due_date FROM gray.tasks`)
	if err != nil {
		return nil, err
	}
	dates := map[uuid.UUID]*time.Time{}
	var id uuid.UUID
	var due *time.Time
	_, err = pgx.ForEachRow(rows, []any{&id, &due}, func() error {
		dates[id] = due
		return nil
	})
	return dates, err
}

// readByID reads every row sql returns into a T, keyed by id(row).
func readByID[T any](ctx context.Context, tx pgx.Tx, sql string, id func(*T) uuid.UUID) (map[uuid.UUID]*T, error) {
	rows, err := tx.Query(ctx, sql)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToAddrOfStructByName[T])
	if err != nil {
		return nil, err
	}
	byID := make(map[uuid.UUID]*T, len(all))
	for _, row := range all {
		byID[id(row)] = row
	}
	return byID, nil
}

// nullFlagCounts counts each view's rows, and those with a NULL flag.
type nullFlagCounts struct {
	computedRows, computedNulls, publicRows, publicNulls int
}

func countNullFlags(ctx context.Context, tx pgx.Tx) (nullFlagCounts, error) {
	var n nullFlagCounts
	err := tx.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM gray.tasks_computed),
		       (SELECT count(*) FROM gray.tasks_computed
		        WHERE is_expired IS NULL OR is_overdue IS NULL
		           OR is_ready IS NULL OR is_recurring IS NULL),
		       (SELECT count(*) FROM api.tasks),
		       (SELECT count(*) FROM api.tasks
		        WHERE is_overdue IS NULL OR is_ready IS NULL OR is_recurring IS NULL)`).
		Scan(&n.computedRows, &n.computedNulls, &n.publicRows, &n.publicNulls)
	return n, err
}

// requireShown requires the task in both views.
func requireShown(t *testing.T, v taskView) {
	t.Helper()
	require.NotNil(t, v.computed, "absent from gray.tasks_computed")
	require.NotNil(t, v.public, "absent from api.tasks")
}

// requireHidden requires the task in neither view.
func requireHidden(t *testing.T, v taskView) {
	t.Helper()
	require.Nil(t, v.computed, "present in gray.tasks_computed")
	require.Nil(t, v.public, "present in api.tasks")
}

// assertFlag checks the named flag in both views, which must show the task.
func assertFlag(t *testing.T, v taskView, name string, want bool) {
	t.Helper()
	requireShown(t, v)
	got, ok := map[string][2]*bool{
		"is_overdue":   {v.computed.IsOverdue, v.public.IsOverdue},
		"is_ready":     {v.computed.IsReady, v.public.IsReady},
		"is_recurring": {v.computed.IsRecurring, v.public.IsRecurring},
	}[name]
	require.True(t, ok, "no flag %s in both views", name)
	assertBool(t, want, got[0], "tasks_computed."+name)
	assertBool(t, want, got[1], "api.tasks."+name)
}

// assertBool checks a boolean column that must not be NULL.
func assertBool(t *testing.T, want bool, got *bool, column string) {
	t.Helper()
	if assert.NotNil(t, got, "%s is NULL", column) {
		assert.Equal(t, want, *got, column)
	}
}

// assertDate checks a date column that must not be NULL.
func assertDate(t *testing.T, want time.Time, got *time.Time, column string) {
	t.Helper()
	if assert.NotNil(t, got, "%s is NULL", column) {
		assert.Equal(t, want.Format(time.DateOnly), got.Format(time.DateOnly), column)
	}
}
