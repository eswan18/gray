package ops_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/wire"
)

func projectIDs(ps []wire.Project) []uuid.UUID {
	ids := make([]uuid.UUID, len(ps))
	for i, p := range ps {
		ids[i] = p.ID
	}
	return ids
}

func TestProjectRoundTrip(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	created, err := e.ops.CreateProject(e.ctx, e.a, wire.ProjectCreate{Name: "  Work \n"})
	require.NoError(t, err)
	assert.Equal(t, "Work", created.Name)
	assert.False(t, created.IsPersonal)
	assert.NotEqual(t, uuid.Nil, created.ID)
	assert.Equal(t, time.UTC, created.CreatedAt.Location())
	assert.Equal(t, time.UTC, created.UpdatedAt.Location())
	assert.WithinDuration(t, time.Now(), created.CreatedAt, time.Minute)

	got, err := e.ops.GetProject(e.ctx, e.a, created.ID)
	require.NoError(t, err)
	assert.Equal(t, created, got)

	list, err := e.ops.ListProjects(e.ctx, e.a, wire.ListParams{})
	require.NoError(t, err)
	require.Len(t, list, 2)
	// Oldest first by default: the personal project came at sign-up.
	assert.Equal(t, e.personal(e.a), list[0].ID)
	assert.True(t, list[0].IsPersonal)
	assert.Equal(t, "Personal", list[0].Name)
	assert.Equal(t, created, list[1])

	updated, err := e.ops.UpdateProject(e.ctx, e.a, created.ID, wire.ProjectPatch{Name: wire.Some(" Home ")})
	require.NoError(t, err)
	assert.Equal(t, "Home", updated.Name)
	assert.Equal(t, created.CreatedAt, updated.CreatedAt)
	assert.False(t, updated.UpdatedAt.Before(created.UpdatedAt))
	assert.Equal(t, time.UTC, updated.UpdatedAt.Location())

	// An empty patch changes nothing and returns the project.
	same, err := e.ops.UpdateProject(e.ctx, e.a, created.ID, wire.ProjectPatch{})
	require.NoError(t, err)
	assert.Equal(t, updated, same)

	deleted, err := e.ops.DeleteProject(e.ctx, e.a, created.ID)
	require.NoError(t, err)
	assert.Equal(t, ops.DeletedProject{ID: created.ID, Name: "Home"}, deleted)
	_, err = e.ops.GetProject(e.ctx, e.a, created.ID)
	requireNotFound(t, err)
	_, err = e.ops.UpdateProject(e.ctx, e.a, created.ID, wire.ProjectPatch{Name: wire.Some("x")})
	requireNotFound(t, err)
	_, err = e.ops.UpdateProject(e.ctx, e.a, created.ID, wire.ProjectPatch{})
	requireNotFound(t, err)
	requireNotFound(t, errOf(e.ops.DeleteProject(e.ctx, e.a, created.ID)))
	list, err = e.ops.ListProjects(e.ctx, e.a, wire.ListParams{})
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{e.personal(e.a)}, projectIDs(list))

	// Soft-deleted, not removed.
	assert.Equal(t, 1, e.ownerCount(`SELECT count(*) FROM gray.projects WHERE id = $1 AND deleted_at IS NOT NULL`, created.ID))

	// Projects have no unique name.
	p1, err := e.ops.CreateProject(e.ctx, e.a, wire.ProjectCreate{Name: "Same"})
	require.NoError(t, err)
	p2, err := e.ops.CreateProject(e.ctx, e.a, wire.ProjectCreate{Name: "Same"})
	require.NoError(t, err)
	assert.NotEqual(t, p1.ID, p2.ID)
}

func TestProjectIsolation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	pa, err := e.ops.CreateProject(e.ctx, e.a, wire.ProjectCreate{Name: "A's"})
	require.NoError(t, err)

	for _, id := range []uuid.UUID{pa.ID, e.personal(e.a), uuid.New()} {
		_, err = e.ops.GetProject(e.ctx, e.b, id)
		requireNotFound(t, err)
		_, err = e.ops.UpdateProject(e.ctx, e.b, id, wire.ProjectPatch{Name: wire.Some("B was here")})
		requireNotFound(t, err)
		_, err = e.ops.UpdateProject(e.ctx, e.b, id, wire.ProjectPatch{})
		requireNotFound(t, err)
		deleted, err := e.ops.DeleteProject(e.ctx, e.b, id)
		requireNotFound(t, err)
		assert.Zero(t, deleted)
	}

	// B sees only B's own project.
	list, err := e.ops.ListProjects(e.ctx, e.b, wire.ListParams{})
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{e.personal(e.b)}, projectIDs(list))

	// A's projects are untouched.
	got, err := e.ops.GetProject(e.ctx, e.a, pa.ID)
	require.NoError(t, err)
	assert.Equal(t, pa, got)
	list, err = e.ops.ListProjects(e.ctx, e.a, wire.ListParams{})
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{e.personal(e.a), pa.ID}, projectIDs(list))
	assert.Equal(t, "Personal", list[0].Name)
}

func TestPersonalProjectCannotBeDeleted(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	personal := e.personal(e.a)

	got, err := e.ops.GetProject(e.ctx, e.a, personal)
	require.NoError(t, err)
	assert.True(t, got.IsPersonal)

	// Refused before anything is counted: it reports nothing.
	deleted, err := e.ops.DeleteProject(e.ctx, e.a, personal)
	ve := requireCode(t, err, ops.CodeValidation)
	assert.Contains(t, ve.Message, "personal project")
	assert.Zero(t, deleted)
	_, err = e.ops.GetProject(e.ctx, e.a, personal)
	require.NoError(t, err)
	assert.Equal(t, 0, e.ownerCount(`SELECT count(*) FROM gray.projects WHERE id = $1 AND deleted_at IS NOT NULL`, personal))

	// It may be renamed, and stays personal.
	renamed, err := e.ops.UpdateProject(e.ctx, e.a, personal, wire.ProjectPatch{Name: wire.Some("Mine")})
	require.NoError(t, err)
	assert.True(t, renamed.IsPersonal)
	assert.Equal(t, "Mine", renamed.Name)

	// IsPersonal is about the caller: a member of A's personal project does
	// not see it as theirs.
	e.addMember(personal, e.b)
	seen, err := e.ops.GetProject(e.ctx, e.b, personal)
	require.NoError(t, err)
	assert.False(t, seen.IsPersonal)
}

func TestProjectNames(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p, err := e.ops.CreateProject(e.ctx, e.a, wire.ProjectCreate{Name: "P"})
	require.NoError(t, err)

	for name, bad := range map[string]string{
		"empty": "", "blank": " \t\n", "long": strings.Repeat("x", 101), "long runes": strings.Repeat("é", 101),
		"NUL": "a\x00b", "invalid UTF-8": "\xff",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := e.ops.CreateProject(e.ctx, e.a, wire.ProjectCreate{Name: bad})
			requireField(t, err, "name")
			_, err = e.ops.UpdateProject(e.ctx, e.a, p.ID, wire.ProjectPatch{Name: wire.Some(bad)})
			requireField(t, err, "name")
		})
	}
	_, err = e.ops.UpdateProject(e.ctx, e.a, p.ID, wire.ProjectPatch{Name: wire.Null[string]()})
	requireField(t, err, "name", "null")

	long := strings.Repeat("é", 100)
	got, err := e.ops.CreateProject(e.ctx, e.a, wire.ProjectCreate{Name: "  " + long + "  "})
	require.NoError(t, err)
	assert.Equal(t, long, got.Name)

	// Validation comes before the lookup: a bad name for a project B
	// cannot see is still a validation error, which reveals nothing.
	_, err = e.ops.UpdateProject(e.ctx, e.b, p.ID, wire.ProjectPatch{Name: wire.Some("")})
	requireField(t, err, "name")

	after, err := e.ops.GetProject(e.ctx, e.a, p.ID)
	require.NoError(t, err)
	assert.Equal(t, "P", after.Name)
}

// Deleting a project soft-deletes the project row only, and every child of
// it then answers not found (design: a row whose parent is soft-deleted is
// not found).
func TestDeletingAProjectHidesItsChildren(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	p, err := e.ops.CreateProject(e.ctx, e.a, wire.ProjectCreate{Name: "Doomed"})
	require.NoError(t, err)
	label, err := e.ops.CreateLabel(e.ctx, e.a, p.ID, wire.LabelCreate{Name: "L"})
	require.NoError(t, err)
	task := e.seedTask(e.a, p.ID, "T")
	e.attachLabel(e.a, task, label.ID, p.ID)
	comment, err := e.ops.CreateComment(e.ctx, e.a, task.String(), wire.CommentCreate{Body: "C"})
	require.NoError(t, err)

	require.NoError(t, errOf(e.ops.DeleteProject(e.ctx, e.a, p.ID)))

	_, err = e.ops.ListLabels(e.ctx, e.a, p.ID, wire.ListParams{})
	requireNotFound(t, err)
	_, err = e.ops.CreateLabel(e.ctx, e.a, p.ID, wire.LabelCreate{Name: "M"})
	requireNotFound(t, err)
	_, err = e.getLabel(e.a, label.ID)
	requireNotFound(t, err)
	_, err = e.ops.UpdateLabel(e.ctx, e.a, label.ID, wire.LabelPatch{Name: wire.Some("L2")})
	requireNotFound(t, err)
	_, err = e.ops.UpdateLabel(e.ctx, e.a, label.ID, wire.LabelPatch{})
	requireNotFound(t, err)
	requireNotFound(t, errOf(e.ops.DeleteLabel(e.ctx, e.a, label.ID)))

	_, err = e.ops.ListComments(e.ctx, e.a, task.String(), wire.ListParams{})
	requireNotFound(t, err)
	_, err = e.ops.CreateComment(e.ctx, e.a, task.String(), wire.CommentCreate{Body: "D"})
	requireNotFound(t, err)
	_, err = e.getComment(e.a, comment.ID)
	requireNotFound(t, err)
	_, err = e.ops.UpdateComment(e.ctx, e.a, comment.ID, wire.CommentPatch{Body: wire.Some("C2")})
	requireNotFound(t, err)
	_, err = e.ops.UpdateComment(e.ctx, e.a, comment.ID, wire.CommentPatch{})
	requireNotFound(t, err)
	requireNotFound(t, e.ops.DeleteComment(e.ctx, e.a, comment.ID))

	// The task is gone from gray.tasks_computed.
	var n int
	e.asUser(e.a, func(tx pgx.Tx) error {
		return tx.QueryRow(e.ctx, `SELECT count(*) FROM gray.tasks_computed WHERE id = $1`, task).Scan(&n)
	})
	assert.Zero(t, n)

	// Only the project row was soft-deleted; the children are as they were.
	assert.Equal(t, 1, e.ownerCount(`SELECT count(*) FROM gray.labels WHERE id = $1 AND deleted_at IS NULL AND name = 'L'`, label.ID))
	assert.Equal(t, 1, e.ownerCount(`SELECT count(*) FROM gray.comments WHERE id = $1 AND deleted_at IS NULL AND body = 'C'`, comment.ID))
	assert.Equal(t, 1, e.ownerCount(`SELECT count(*) FROM gray.tasks WHERE id = $1 AND deleted_at IS NULL`, task))
	assert.Equal(t, 1, e.ownerCount(`SELECT count(*) FROM gray.task_labels WHERE task_id = $1 AND deleted_at IS NULL`, task))
}

// A project's delete reports what went with it, counted in the delete's own
// transaction: its live open tasks, an expired one and a repeating one
// among them, its live done tasks, and its live labels. Deleted ones, and
// another project's, are not counted.
func TestDeleteProjectReportsWhatWentWithIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	past := addDays(t, today, -3)
	work := e.newProject(e.a, "Work")
	in := func(project uuid.UUID, title string, f func(*wire.TaskCreate)) wire.Task {
		t.Helper()
		c := wire.TaskCreate{Title: title, ProjectID: &project}
		if f != nil {
			f(&c)
		}
		return e.mustCreate(e.a, c)
	}
	done := func(task wire.Task) {
		t.Helper()
		_, err := e.complete(e.a, task.ID.String(), task.DueDate)
		require.NoError(t, err)
	}
	deleteTask := func(task wire.Task) {
		t.Helper()
		require.NoError(t, errOf(e.ops.DeleteTask(e.ctx, e.a, task.ID.String())))
	}

	// Open: four.
	in(work, "open", nil)
	in(work, "due today", func(c *wire.TaskCreate) { c.DueDate = &today })
	in(work, "repeating", func(c *wire.TaskCreate) { c.DueDate, c.RRule = &today, strp("FREQ=DAILY") })
	expired := in(work, "expired", func(c *wire.TaskCreate) { c.DueDate, c.OverdueMode = &past, strp("expire") })
	require.True(t, e.get(e.a, expired.ID.String()).IsExpired)
	// Done: two.
	done(in(work, "done", nil))
	done(in(work, "done too", func(c *wire.TaskCreate) { c.DueDate = &past }))
	// Deleted, open and done: not counted.
	deleteTask(in(work, "deleted", nil))
	gone := in(work, "done and deleted", nil)
	done(gone)
	deleteTask(gone)
	// Labels: two live, one deleted.
	e.label(e.a, work, "a")
	e.label(e.a, work, "b")
	require.NoError(t, errOf(e.ops.DeleteLabel(e.ctx, e.a, e.label(e.a, work, "c").ID)))
	// Another project's, and another user's: not counted.
	done(in(e.personal(e.a), "elsewhere", nil))
	in(e.personal(e.a), "elsewhere too", nil)
	e.label(e.a, e.personal(e.a), "elsewhere")
	theirs := e.newProject(e.b, "Work")
	_, err := e.ops.CreateTask(e.ctx, e.b, wire.TaskCreate{Title: "B's", ProjectID: &theirs})
	require.NoError(t, err)

	deleted, err := e.ops.DeleteProject(e.ctx, e.a, work)
	require.NoError(t, err)
	assert.Equal(t, ops.DeletedProject{ID: work, Name: "Work", OpenTasks: 4, DoneTasks: 2, Labels: 2}, deleted)
	_, err = e.ops.GetProject(e.ctx, e.a, work)
	requireNotFound(t, err)

	// A second delete finds nothing to delete, and reports nothing.
	again, err := e.ops.DeleteProject(e.ctx, e.a, work)
	requireNotFound(t, err)
	assert.Zero(t, again)

	// Another user's project is not found, and stays.
	deleted, err = e.ops.DeleteProject(e.ctx, e.a, theirs)
	requireNotFound(t, err)
	assert.Zero(t, deleted)
	_, err = e.ops.GetProject(e.ctx, e.b, theirs)
	require.NoError(t, err)

	// An empty project counts nothing.
	empty := e.newProject(e.a, "Empty")
	deleted, err = e.ops.DeleteProject(e.ctx, e.a, empty)
	require.NoError(t, err)
	assert.Equal(t, ops.DeletedProject{ID: empty, Name: "Empty"}, deleted)
}

// Request bodies are decoded into ProjectCreate and ProjectPatch, which
// have only a name: members naming other columns are ignored.
func TestProjectIgnoresOtherMembers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	forged := uuid.New()
	body := `{"id":"` + forged.String() + `","created_by":"` + e.b.String() + `","is_personal":true,
		"created_at":"2000-01-01T00:00:00Z","deleted_at":"2000-01-01T00:00:00Z","name":"N"}`

	var create wire.ProjectCreate
	require.NoError(t, json.Unmarshal([]byte(body), &create))
	p, err := e.ops.CreateProject(e.ctx, e.a, create)
	require.NoError(t, err)
	assert.NotEqual(t, forged, p.ID)
	assert.False(t, p.IsPersonal)
	assert.Equal(t, 1, e.ownerCount(`
		SELECT count(*) FROM gray.projects
		WHERE id = $1 AND created_by = $2 AND deleted_at IS NULL AND created_at > now() - interval '1 hour'`, p.ID, e.a))

	var patch wire.ProjectPatch
	require.NoError(t, json.Unmarshal([]byte(strings.Replace(body, `"N"`, `"M"`, 1)), &patch))
	got, err := e.ops.UpdateProject(e.ctx, e.a, p.ID, patch)
	require.NoError(t, err)
	assert.Equal(t, p.ID, got.ID)
	assert.Equal(t, "M", got.Name)
	assert.Equal(t, p.CreatedAt, got.CreatedAt)
	assert.Equal(t, 1, e.ownerCount(`
		SELECT count(*) FROM gray.projects WHERE id = $1 AND created_by = $2 AND deleted_at IS NULL`, p.ID, e.a))
	assert.Zero(t, e.ownerCount(`SELECT count(*) FROM gray.projects WHERE id = $1`, forged))
}
