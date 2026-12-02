package dbtest

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/testdb"
	"github.com/eswan18/gray/api/wire"
)

// The field limits of migration 0008, which a filter's cost bound rests on:
// each length constraint, as gray_app under a user, refuses one character
// past its limit and accepts exactly the limit, counting characters, not
// bytes; and the label trigger keeps a task at 50 live links, also when two
// transactions add them at once. TestFieldLimitsAgree then holds the
// database's limits, the server's limits in Go and the cost model's sizes to
// one another.

// The constraint names migration 0008 adds.
const (
	titleLength       = "tasks_title_length"
	descriptionLength = "tasks_description_length"
	projectNameLength = "projects_name_length"
	labelNameLength   = "labels_name_length"
	labelsPerTask     = "task_labels_max_per_task"
)

// The database's limits, as migration 0008 sets them. TestFieldLimitsAgree
// reads them back from the schema.
const (
	titleChars       = 500
	descriptionChars = 20_000
	nameChars        = 100
	maxLabels        = 50
)

// widths are characters of 1, 2, 3 and 4 bytes in UTF-8.
var widths = []string{"a", "ж", "€", "😀"}

func TestFieldLengthLimits(t *testing.T) {
	tdb := testdb.Fresh(t)
	a := newAccount(t, tdb)

	cases := []struct {
		constraint, verb string
		limit            int
		sql              string
		args             []any // after the value, which is $1
	}{
		{titleLength, "insert", titleChars, `INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
			VALUES ($2, $1, 'stay', gray.current_user_id())`, []any{a.project}},
		{titleLength, "update", titleChars, `UPDATE gray.tasks SET title = $1 WHERE id = $2`, []any{a.task}},
		{descriptionLength, "insert", descriptionChars, `INSERT INTO gray.tasks (project_id, title, description, overdue_mode, created_by)
			VALUES ($2, 't', $1, 'stay', gray.current_user_id())`, []any{a.project}},
		{descriptionLength, "update", descriptionChars, `UPDATE gray.tasks SET description = $1 WHERE id = $2`, []any{a.task}},
		{projectNameLength, "create_project", nameChars, `SELECT gray.create_project($1)`, nil},
		{projectNameLength, "update", nameChars, `UPDATE gray.projects SET name = $1 WHERE id = $2`, []any{a.project}},
		{labelNameLength, "insert", nameChars, `INSERT INTO gray.labels (project_id, name) VALUES ($2, $1)`, []any{a.project}},
		{labelNameLength, "update", nameChars, `UPDATE gray.labels SET name = $1 WHERE id = $2`, []any{a.rows["labels"]}},
	}
	for _, c := range cases {
		for _, ch := range widths {
			t.Run(c.constraint+" "+c.verb+" "+ch, func(t *testing.T) {
				run := func(value string) (int64, error) {
					return execAs(t, tdb, a.user, c.sql, append([]any{value}, c.args...)...)
				}
				n, err := run(strings.Repeat(ch, c.limit))
				require.NoError(t, err, "exactly %d characters of %d bytes", c.limit, len(ch))
				assert.EqualValues(t, 1, n)
				_, err = run(strings.Repeat(ch, c.limit+1))
				requirePgError(t, err, checkViolation, c.constraint)
			})
		}
	}

	// A NULL description is no description, and passes.
	n, err := execAs(t, tdb, a.user, `UPDATE gray.tasks SET description = NULL WHERE id = $1`, a.task)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
}

// labelSet is a task in its own project and enough live labels of that
// project to go past the limit, all of a fresh user, committed.
type labelSet struct {
	user, project, task uuid.UUID
	labels              []uuid.UUID
}

func newLabelSet(t *testing.T, tdb *testdb.DB, n int) labelSet {
	t.Helper()
	ctx := context.Background()
	s := labelSet{user: tdb.NewUser(t, "UTC")}
	s.project = tdb.PersonalProject(t, s.user)
	require.NoError(t, tdb.AsUser(t, s.user, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
			VALUES ($1, 't', 'stay', gray.current_user_id()) RETURNING id`, s.project).Scan(&s.task); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `INSERT INTO gray.labels (project_id, name)
			SELECT $1, 'label ' || g FROM generate_series(1, $2::int) g RETURNING id`, s.project, n)
		if err != nil {
			return err
		}
		s.labels, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	}))
	return s
}

// link links the task to labels, in one statement.
const linkSQL = `INSERT INTO gray.task_labels (task_id, label_id, project_id)
	SELECT $1, l, $2 FROM unnest($3::uuid[]) AS l`

func (s labelSet) link(ctx context.Context, tx pgx.Tx, labels []uuid.UUID) error {
	_, err := tx.Exec(ctx, linkSQL, s.task, s.project, labels)
	return err
}

func (s labelSet) liveLinks(t *testing.T, tdb *testdb.DB) int {
	t.Helper()
	var n int
	require.NoError(t, tdb.Owner.QueryRow(context.Background(),
		`SELECT count(*) FROM gray.task_labels WHERE task_id = $1 AND deleted_at IS NULL`, s.task).Scan(&n))
	return n
}

func TestTaskLabelLimit(t *testing.T) {
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	s := newLabelSet(t, tdb, maxLabels+2)

	// 51 in one statement: the 51st row sees the 50 before it.
	_, err := execAs(t, tdb, s.user, linkSQL, s.task, s.project, s.labels[:maxLabels+1])
	requirePgError(t, err, checkViolation, labelsPerTask)

	// Exactly 50, committed; then one more, alone, is refused.
	require.NoError(t, tdb.AsUser(t, s.user, func(tx pgx.Tx) error { return s.link(ctx, tx, s.labels[:maxLabels]) }))
	assert.Equal(t, maxLabels, s.liveLinks(t, tdb))
	_, err = execAs(t, tdb, s.user, linkSQL, s.task, s.project, s.labels[maxLabels:maxLabels+1])
	requirePgError(t, err, checkViolation, labelsPerTask)

	// A soft-deleted link does not count: retire one, and another fits.
	require.NoError(t, tdb.AsUser(t, s.user, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE gray.task_labels SET deleted_at = now()
			WHERE task_id = $1 AND label_id = $2 AND deleted_at IS NULL`, s.task, s.labels[0])
		return err
	}))
	require.NoError(t, tdb.AsUser(t, s.user, func(tx pgx.Tx) error {
		return s.link(ctx, tx, s.labels[maxLabels:maxLabels+1])
	}))
	assert.Equal(t, maxLabels, s.liveLinks(t, tdb))

	// Bringing the retired link back would make 51.
	_, err = execAs(t, tdb, s.user, `UPDATE gray.task_labels SET deleted_at = NULL
		WHERE task_id = $1 AND label_id = $2`, s.task, s.labels[0])
	requirePgError(t, err, checkViolation, labelsPerTask)

	// Retiring a link and editing a live one are never refused.
	n, err := execAs(t, tdb, s.user, `UPDATE gray.task_labels SET deleted_at = now()
		WHERE task_id = $1 AND deleted_at IS NULL`, s.task)
	require.NoError(t, err)
	assert.EqualValues(t, maxLabels, n)

	// Giving a live link another task is checked too. gray_app may not
	// update task_id, so the owner does, whom the trigger binds alike: a
	// live link of another task of the project, to the retired label, moved
	// to the full task.
	other := insertID(t, tdb, `INSERT INTO gray.tasks (project_id, title, overdue_mode)
		VALUES ($1, 'other', 'stay') RETURNING id`, s.project)
	_, err = tdb.Owner.Exec(ctx, insertTaskLabelSQL, other, s.labels[0], s.project)
	require.NoError(t, err)
	_, err = tdb.Owner.Exec(ctx, `UPDATE gray.task_labels SET task_id = $1
		WHERE task_id = $2 AND deleted_at IS NULL`, s.task, other)
	requirePgError(t, err, checkViolation, labelsPerTask)
}

// Two transactions add 25 and 26 links to one task at once. Without the
// trigger's lock each would count only the committed links, none of the
// other's, and both would commit: 51. With it, the second waits for the
// first to commit, then counts its 25, and is refused.
func TestTaskLabelLimitConcurrent(t *testing.T) {
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	s := newLabelSet(t, tdb, maxLabels+1)
	first, second := s.labels[:25], s.labels[25:]

	begin := func() pgx.Tx {
		tx, err := tdb.App.Begin(ctx)
		require.NoError(t, err)
		_, err = tx.Exec(ctx, `SELECT set_config('app.current_user_id', $1, true)`, s.user.String())
		require.NoError(t, err)
		return tx
	}
	t1 := begin()
	t2 := begin()
	var t2pid uint32
	require.NoError(t, t2.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&t2pid))
	require.NoError(t, s.link(ctx, t1, first))

	done := make(chan error, 1)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		done <- s.link(ctx, t2, second)
	}()
	// On any way out: end the first, so the second can finish, and only
	// then end the second, whose connection the goroutine may still use.
	defer func() {
		_ = t1.Rollback(ctx)
		wg.Wait()
		_ = t2.Rollback(ctx)
	}()

	// Wait until the second is blocked by the first, or has finished, which
	// only a missing lock allows.
	deadline := time.Now().Add(10 * time.Second)
	for {
		var blocked bool
		require.NoError(t, tdb.Owner.QueryRow(ctx,
			`SELECT cardinality(pg_blocking_pids($1)) > 0`, int64(t2pid)).Scan(&blocked))
		if blocked {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("the second transaction's links went in without waiting for the first's (err: %v)", err)
		default:
		}
		require.True(t, time.Now().Before(deadline), "the second transaction neither waited nor finished")
		time.Sleep(10 * time.Millisecond)
	}

	require.NoError(t, t1.Commit(ctx))
	requirePgError(t, <-done, checkViolation, labelsPerTask)
	require.NoError(t, t2.Rollback(ctx))
	assert.Equal(t, 25, s.liveLinks(t, tdb))
}

// lengthCheck matches a length constraint as pg_get_constraintdef prints it.
var lengthCheck = regexp.MustCompile(`^CHECK \(\(char_length\((\w+)\) <= (\d+)\)\)$`)

// TestFieldLimitsAgree fails if the database's limits (migration 0008), the
// server's limits in Go (rules' title and description, ops' names and
// MaxLabelsPerTask) and the filter cost model's sizes disagree. It reads
// the length limits from the schema and finds the trigger's by filling a
// task; it finds the limits of ops and of rules beneath it by writing
// exactly a limit and one character more through ops, which keeps them in
// unexported constants; and it converts characters to the model's bytes by
// the model's own factor. No limit is written in this test: each side is
// compared with what the database says.
func TestFieldLimitsAgree(t *testing.T) {
	tdb := testdb.Fresh(t)
	ctx := context.Background()

	// The model's factor is UTF-8's 4 bytes a character.
	var encoding string
	require.NoError(t, tdb.Owner.QueryRow(ctx, `SHOW server_encoding`).Scan(&encoding))
	require.Equal(t, "UTF8", encoding)

	// The database's length limits, in characters.
	columns := map[string]struct{ table, column string }{
		titleLength:       {"tasks", "title"},
		descriptionLength: {"tasks", "description"},
		projectNameLength: {"projects", "name"},
		labelNameLength:   {"labels", "name"},
	}
	limit := map[string]int{}
	for name, want := range columns {
		var def, table string
		require.NoError(t, tdb.Owner.QueryRow(ctx, `
			SELECT pg_get_constraintdef(c.oid), r.relname FROM pg_constraint c
			JOIN pg_class r ON r.oid = c.conrelid JOIN pg_namespace n ON n.oid = r.relnamespace
			WHERE n.nspname = 'gray' AND c.conname = $1 AND c.contype = 'c' AND c.convalidated`, name).Scan(&def, &table), name)
		m := lengthCheck.FindStringSubmatch(def)
		require.NotNil(t, m, "%s is %s", name, def)
		assert.Equal(t, want.table, table, name)
		assert.Equal(t, want.column, m[1], name)
		limit[name], _ = strconv.Atoi(m[2])
	}

	// The trigger's limit: how many live links one task takes.
	s := newLabelSet(t, tdb, 1000)
	accepted := 0
	for _, label := range s.labels {
		err := tdb.AsUser(t, s.user, func(tx pgx.Tx) error { return s.link(ctx, tx, []uuid.UUID{label}) })
		if err != nil {
			requirePgError(t, err, checkViolation, labelsPerTask)
			break
		}
		accepted++
	}
	require.Less(t, accepted, len(s.labels), "the trigger never refused a link")

	// ops, and rules beneath it, accept exactly the database's limit and
	// refuse one character more, counting characters (ж is 2 bytes).
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	o := ops.New(pool)
	user := tdb.NewUser(t, "UTC")
	project := tdb.PersonalProject(t, user)
	writes := map[string]struct {
		field string
		write func(string) error
	}{
		titleLength: {"title", func(v string) error {
			_, err := o.CreateTask(ctx, user, wire.TaskCreate{Title: v})
			return err
		}},
		descriptionLength: {"description", func(v string) error {
			_, err := o.CreateTask(ctx, user, wire.TaskCreate{Title: "t", Description: &v})
			return err
		}},
		projectNameLength: {"name", func(v string) error {
			_, err := o.CreateProject(ctx, user, wire.ProjectCreate{Name: v})
			return err
		}},
		labelNameLength: {"name", func(v string) error {
			_, err := o.CreateLabel(ctx, user, project, wire.LabelCreate{Name: v})
			return err
		}},
	}
	for name, w := range writes {
		require.NoError(t, w.write(strings.Repeat("ж", limit[name])), "%s: the server refuses the database's limit, %d", name, limit[name])
		err := w.write(strings.Repeat("ж", limit[name]+1))
		var e *ops.Error
		require.True(t, errors.As(err, &e), "%s: the server accepts %d characters, past the database's limit: %v", name, limit[name]+1, err)
		assert.Equal(t, ops.CodeValidation, e.Code, name)
		assert.Contains(t, e.Fields, w.field, name)
	}
	assert.Equal(t, accepted, ops.MaxLabelsPerTask, "ops.MaxLabelsPerTask and the label trigger")

	// The cost model's sizes are the database's limits at BytesPerChar.
	modelBytes := func(column string) int64 {
		n, ok := filter.ColumnBytes(column)
		require.True(t, ok, column)
		return n
	}
	assert.Equal(t, int64(limit[titleLength])*filter.BytesPerChar, modelBytes("title"), "title")
	assert.Equal(t, int64(limit[descriptionLength])*filter.BytesPerChar, modelBytes("description"), "description")
	assert.Equal(t, int64(limit[projectNameLength])*filter.BytesPerChar, modelBytes("project"), "project")
	assert.EqualValues(t, limit[labelNameLength]*filter.BytesPerChar, filter.LabelBytes, "a label")
	assert.Equal(t, accepted, filter.LabelsPerTask, "labels per task")
	assert.EqualValues(t, filter.LabelsPerTask*filter.LabelBytes, modelBytes("labels"), "labels")
}
