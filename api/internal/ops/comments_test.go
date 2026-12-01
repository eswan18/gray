package ops_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/wire"
)

func TestCommentRoundTrip(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	task := e.seedTask(e.a, e.personal(e.a), "T")

	created, err := e.ops.CreateComment(e.ctx, e.a, task.String(), wire.CommentCreate{Body: "\n  first  \n"})
	require.NoError(t, err)
	assert.Equal(t, "first", created.Body)
	assert.Equal(t, task, created.TaskID)
	assert.Equal(t, e.a, created.AuthorID)
	assert.Equal(t, time.UTC, created.CreatedAt.Location())

	got, err := e.ops.GetComment(e.ctx, e.a, created.ID)
	require.NoError(t, err)
	assert.Equal(t, created, got)

	list, err := e.ops.ListComments(e.ctx, e.a, task.String(), ops.ListParams{})
	require.NoError(t, err)
	assert.Equal(t, []wire.Comment{created}, list)

	updated, err := e.ops.UpdateComment(e.ctx, e.a, created.ID, wire.CommentPatch{Body: wire.Some("edited")})
	require.NoError(t, err)
	assert.Equal(t, "edited", updated.Body)
	assert.Equal(t, e.a, updated.AuthorID)
	assert.False(t, updated.UpdatedAt.Before(created.UpdatedAt))

	same, err := e.ops.UpdateComment(e.ctx, e.a, created.ID, wire.CommentPatch{})
	require.NoError(t, err)
	assert.Equal(t, updated, same)

	second, err := e.ops.CreateComment(e.ctx, e.a, task.String(), wire.CommentCreate{Body: "second"})
	require.NoError(t, err)
	list, err = e.ops.ListComments(e.ctx, e.a, task.String(), ops.ListParams{})
	require.NoError(t, err)
	assert.Equal(t, []wire.Comment{updated, second}, list)

	require.NoError(t, e.ops.DeleteComment(e.ctx, e.a, created.ID))
	_, err = e.ops.GetComment(e.ctx, e.a, created.ID)
	requireNotFound(t, err)
	_, err = e.ops.UpdateComment(e.ctx, e.a, created.ID, wire.CommentPatch{Body: wire.Some("x")})
	requireNotFound(t, err)
	requireNotFound(t, e.ops.DeleteComment(e.ctx, e.a, created.ID))
	list, err = e.ops.ListComments(e.ctx, e.a, task.String(), ops.ListParams{})
	require.NoError(t, err)
	assert.Equal(t, []wire.Comment{second}, list)
	assert.Equal(t, 1, e.ownerCount(`SELECT count(*) FROM gray.comments WHERE id = $1 AND deleted_at IS NOT NULL`, created.ID))

	// A task with no comments lists [], not null.
	empty := e.seedTask(e.a, e.personal(e.a), "U")
	list, err = e.ops.ListComments(e.ctx, e.a, empty.String(), ops.ListParams{})
	require.NoError(t, err)
	assert.NotNil(t, list)
	assert.Empty(t, list)
}

func TestCommentIsolation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	taskA := e.seedTask(e.a, e.personal(e.a), "A's")
	taskB := e.seedTask(e.b, e.personal(e.b), "B's")
	ca, err := e.ops.CreateComment(e.ctx, e.a, taskA.String(), wire.CommentCreate{Body: "A says"})
	require.NoError(t, err)

	_, err = e.ops.GetComment(e.ctx, e.b, ca.ID)
	requireNotFound(t, err)
	_, err = e.ops.UpdateComment(e.ctx, e.b, ca.ID, wire.CommentPatch{Body: wire.Some("B was here")})
	requireNotFound(t, err)
	_, err = e.ops.UpdateComment(e.ctx, e.b, ca.ID, wire.CommentPatch{})
	requireNotFound(t, err)
	requireNotFound(t, e.ops.DeleteComment(e.ctx, e.b, ca.ID))

	// A's task is not found for B: B cannot list its comments or comment on it.
	_, err = e.ops.ListComments(e.ctx, e.b, taskA.String(), ops.ListParams{})
	requireNotFound(t, err)
	_, err = e.ops.CreateComment(e.ctx, e.b, taskA.String(), wire.CommentCreate{Body: "sneaky"})
	requireNotFound(t, err)
	_, err = e.ops.CreateComment(e.ctx, e.b, uuid.NewString(), wire.CommentCreate{Body: "nowhere"})
	requireNotFound(t, err)

	// B's own list is unaffected.
	list, err := e.ops.ListComments(e.ctx, e.b, taskB.String(), ops.ListParams{})
	require.NoError(t, err)
	assert.Empty(t, list)

	got, err := e.ops.GetComment(e.ctx, e.a, ca.ID)
	require.NoError(t, err)
	assert.Equal(t, ca, got)
	assert.Zero(t, e.ownerCount(`SELECT count(*) FROM gray.comments WHERE body IN ('sneaky', 'nowhere', 'B was here')`))
}

// In a shared project every member reads every comment, but only a
// comment's author may edit or delete it; to anyone else it is not found.
func TestOnlyTheAuthorEditsAComment(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	shared, err := e.ops.CreateProject(e.ctx, e.a, wire.ProjectCreate{Name: "Shared"})
	require.NoError(t, err)
	e.addMember(shared.ID, e.b)
	task := e.seedTask(e.a, shared.ID, "T")

	ca, err := e.ops.CreateComment(e.ctx, e.a, task.String(), wire.CommentCreate{Body: "from A"})
	require.NoError(t, err)
	cb, err := e.ops.CreateComment(e.ctx, e.b, task.String(), wire.CommentCreate{Body: "from B"})
	require.NoError(t, err)
	assert.Equal(t, e.b, cb.AuthorID)

	for _, user := range []uuid.UUID{e.a, e.b} {
		list, err := e.ops.ListComments(e.ctx, user, task.String(), ops.ListParams{})
		require.NoError(t, err)
		assert.Equal(t, []wire.Comment{ca, cb}, list)
		got, err := e.ops.GetComment(e.ctx, user, ca.ID)
		require.NoError(t, err)
		assert.Equal(t, ca, got)
	}

	_, err = e.ops.UpdateComment(e.ctx, e.b, ca.ID, wire.CommentPatch{Body: wire.Some("B rewrote A")})
	requireNotFound(t, err)
	_, err = e.ops.UpdateComment(e.ctx, e.b, ca.ID, wire.CommentPatch{})
	requireNotFound(t, err)
	requireNotFound(t, e.ops.DeleteComment(e.ctx, e.b, ca.ID))
	_, err = e.ops.UpdateComment(e.ctx, e.a, cb.ID, wire.CommentPatch{Body: wire.Some("A rewrote B")})
	requireNotFound(t, err)
	requireNotFound(t, e.ops.DeleteComment(e.ctx, e.a, cb.ID))

	got, err := e.ops.GetComment(e.ctx, e.a, ca.ID)
	require.NoError(t, err)
	assert.Equal(t, ca, got)
	got, err = e.ops.GetComment(e.ctx, e.b, cb.ID)
	require.NoError(t, err)
	assert.Equal(t, cb, got)

	// Each author may edit and delete their own.
	edited, err := e.ops.UpdateComment(e.ctx, e.b, cb.ID, wire.CommentPatch{Body: wire.Some("B edited")})
	require.NoError(t, err)
	assert.Equal(t, "B edited", edited.Body)
	require.NoError(t, e.ops.DeleteComment(e.ctx, e.a, ca.ID))
	list, err := e.ops.ListComments(e.ctx, e.b, task.String(), ops.ListParams{})
	require.NoError(t, err)
	assert.Equal(t, []wire.Comment{edited}, list)
}

// A comment whose task is soft-deleted is not found, and so is the task.
func TestCommentsOfADeletedTask(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	task := e.seedTask(e.a, e.personal(e.a), "T")
	c, err := e.ops.CreateComment(e.ctx, e.a, task.String(), wire.CommentCreate{Body: "C"})
	require.NoError(t, err)

	e.deleteTask(e.a, task)

	_, err = e.ops.ListComments(e.ctx, e.a, task.String(), ops.ListParams{})
	requireNotFound(t, err)
	_, err = e.ops.CreateComment(e.ctx, e.a, task.String(), wire.CommentCreate{Body: "D"})
	requireNotFound(t, err)
	_, err = e.ops.GetComment(e.ctx, e.a, c.ID)
	requireNotFound(t, err)
	_, err = e.ops.UpdateComment(e.ctx, e.a, c.ID, wire.CommentPatch{Body: wire.Some("C2")})
	requireNotFound(t, err)
	requireNotFound(t, e.ops.DeleteComment(e.ctx, e.a, c.ID))
	assert.Equal(t, 1, e.ownerCount(`SELECT count(*) FROM gray.comments WHERE id = $1 AND body = 'C' AND deleted_at IS NULL`, c.ID))
	assert.Equal(t, 1, e.ownerCount(`SELECT count(*) FROM gray.comments WHERE task_id = $1`, task))
}

func TestCommentBodies(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	task := e.seedTask(e.a, e.personal(e.a), "T")
	c, err := e.ops.CreateComment(e.ctx, e.a, task.String(), wire.CommentCreate{Body: "C"})
	require.NoError(t, err)

	for name, bad := range map[string]string{
		"empty": "", "blank": "\n\t ", "long": strings.Repeat("é", 20_001), "NUL": "a\x00", "invalid UTF-8": "\xfe",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := e.ops.CreateComment(e.ctx, e.a, task.String(), wire.CommentCreate{Body: bad})
			requireField(t, err, "body")
			_, err = e.ops.UpdateComment(e.ctx, e.a, c.ID, wire.CommentPatch{Body: wire.Some(bad)})
			requireField(t, err, "body")
		})
	}
	_, err = e.ops.UpdateComment(e.ctx, e.a, c.ID, wire.CommentPatch{Body: wire.Null[string]()})
	requireField(t, err, "body", "null")

	long := strings.Repeat("é", 20_000)
	got, err := e.ops.CreateComment(e.ctx, e.a, task.String(), wire.CommentCreate{Body: " " + long + " "})
	require.NoError(t, err)
	assert.Equal(t, long, got.Body)

	// Validation comes first, so an invalid body for a task B cannot see
	// reveals nothing.
	_, err = e.ops.CreateComment(e.ctx, e.b, task.String(), wire.CommentCreate{Body: ""})
	requireField(t, err, "body")
}

// A request body is decoded into CommentCreate and CommentPatch, which have
// only a body: author_id, task_id and project_id members are ignored, and
// the author is always the caller.
func TestCommentIgnoresOtherMembers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	task := e.seedTask(e.a, e.personal(e.a), "T")
	other := e.seedTask(e.a, e.personal(e.a), "U")

	body := `{"id":"` + uuid.NewString() + `","author_id":"` + e.b.String() + `","task_id":"` + other.String() +
		`","project_id":"` + e.personal(e.b).String() + `","created_at":"2000-01-01T00:00:00Z","body":"hello"}`
	var create wire.CommentCreate
	require.NoError(t, json.Unmarshal([]byte(body), &create))
	c, err := e.ops.CreateComment(e.ctx, e.a, task.String(), create)
	require.NoError(t, err)
	assert.Equal(t, e.a, c.AuthorID)
	assert.Equal(t, task, c.TaskID)

	var patch wire.CommentPatch
	require.NoError(t, json.Unmarshal([]byte(strings.Replace(body, `"hello"`, `"bye"`, 1)), &patch))
	got, err := e.ops.UpdateComment(e.ctx, e.a, c.ID, patch)
	require.NoError(t, err)
	assert.Equal(t, "bye", got.Body)
	assert.Equal(t, e.a, got.AuthorID)
	assert.Equal(t, task, got.TaskID)
	assert.Equal(t, 1, e.ownerCount(`
		SELECT count(*) FROM gray.comments
		WHERE id = $1 AND author_id = $2 AND task_id = $3 AND project_id = $4 AND deleted_at IS NULL`,
		c.ID, e.a, task, e.personal(e.a)))
}
