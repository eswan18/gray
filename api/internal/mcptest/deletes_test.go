package mcptest

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/wire"
)

type deletedOut struct {
	Deleted struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Title     string `json:"title"`
		Project   string `json:"project"`
		OpenTasks int    `json:"open_tasks"`
		DoneTasks int    `json:"done_tasks"`
		Labels    int    `json:"labels"`
		Tasks     int    `json:"tasks"`
	} `json:"deleted"`
}

// The deletes against the real database: each reports what it deleted,
// and what it deleted is gone from every read; a second call finds
// nothing to delete.
func TestTheDeletes(t *testing.T) {
	h := New(t)
	s := seed(t, h, "gray:read gray:write")
	session := s.Connect(Modern)
	ctx := context.Background()

	// delete_task: gone from every list and from get_task.
	d := Out[deletedOut](t, Call(t, session, "delete_task", map[string]any{"id": s.described.ID.String()})).Deleted
	assert.Equal(t, s.described.ID.String(), d.ID)
	assert.Equal(t, "Described", d.Title)
	assert.Equal(t, "Personal", d.Project)
	assert.Equal(t, "That task was deleted", Fails(t, Call(t, session, "get_task", map[string]any{"task": s.described.ShortID})))
	assert.Equal(t, "That task was deleted",
		Fails(t, Call(t, session, "delete_task", map[string]any{"id": s.described.ID.String()})), "a second delete")
	list := Out[taskList](t, Call(t, session, "list_tasks", map[string]any{"where": "true", "limit": 100}))
	assert.NotContains(t, refsOf(list.Tasks), s.described.ShortID)

	// delete_label: off every task, the tasks stay.
	ld := Out[deletedOut](t, Call(t, session, "delete_label", map[string]any{"id": s.label.ID.String()})).Deleted
	assert.Equal(t, "errand", ld.Name)
	assert.Equal(t, s.work.Name, ld.Project)
	assert.Equal(t, 1, ld.Tasks)
	got, err := h.Ops.GetTask(ctx, s.user, s.task.ID.String())
	require.NoError(t, err)
	assert.Empty(t, got.Labels, "the task stays, without the label")
	assert.Equal(t, "No such label (or not one you can see)",
		Fails(t, Call(t, session, "delete_label", map[string]any{"id": s.label.ID.String()})))

	// delete_filter: the filter only.
	fd := Out[deletedOut](t, Call(t, session, "delete_filter", map[string]any{"id": s.filter.ID.String()})).Deleted
	assert.Equal(t, "Urgent", fd.Name)
	filters, err := h.Ops.ListFilters(ctx, s.user, ops.ListParams{})
	require.NoError(t, err)
	assert.Empty(t, filters)
	_, err = h.Ops.GetTask(ctx, s.user, s.task.ID.String())
	require.NoError(t, err, "no task changes")

	// delete_project: its counts, and its tasks gone from any clause.
	_, err = h.Ops.CreateLabel(ctx, s.user, s.work.ID, wire.LabelCreate{Name: "a"})
	require.NoError(t, err)
	doneOne, err := h.Ops.CreateTask(ctx, s.user, wire.TaskCreate{Title: "done one", ProjectID: &s.work.ID})
	require.NoError(t, err)
	_, err = h.Ops.CompleteTask(ctx, s.user, doneOne.ID.String(), wire.CompleteRequest{})
	require.NoError(t, err)
	pd := Out[deletedOut](t, Call(t, session, "delete_project", map[string]any{"id": s.work.ID.String()})).Deleted
	assert.Equal(t, s.work.Name, pd.Name)
	assert.Equal(t, 1, pd.OpenTasks)
	assert.Equal(t, 1, pd.DoneTasks)
	assert.Equal(t, 1, pd.Labels, "the label deleted before is not counted")
	list = Out[taskList](t, Call(t, session, "list_tasks", map[string]any{"where": "true", "limit": 100}))
	for _, r := range list.Tasks {
		assert.NotEqual(t, s.work.Name, r.Project)
	}

	// The personal project cannot be deleted.
	me := mustMe(t, h, s)
	assert.Equal(t, "The personal project cannot be deleted",
		Fails(t, Call(t, session, "delete_project", map[string]any{"id": me.PersonalProjectID.String()})))
}

// Another person's task, project, label and filter, given by id, are not
// found to every delete, and nothing of theirs changes.
func TestADeleteOfAnotherPersonsThingFindsNothing(t *testing.T) {
	h := New(t)
	other := seed(t, h, "gray:read gray:write")
	me := seed(t, h, "gray:read gray:write")
	session := me.Connect(Legacy)
	before := snapshot(t, h, other)
	for tool, want := range map[string]struct{ id, text string }{
		"delete_task":    {other.task.ID.String(), "No such task (or not one you can see)"},
		"delete_project": {other.work.ID.String(), "No such project (or not one you can see)"},
		"delete_label":   {other.label.ID.String(), "No such label (or not one you can see)"},
		"delete_filter":  {other.filter.ID.String(), "No such saved filter (or not one you can see)"},
	} {
		assert.Equal(t, want.text, Fails(t, Call(t, session, tool, map[string]any{"id": want.id})), tool)
	}
	assert.Equal(t, before, snapshot(t, h, other))
}

// delete_label reports the tasks it was taken off, which a person sees: a
// task deleted since, whose link is retired too, is not one of them.
func TestDeleteLabelCountsOnlyLiveTasks(t *testing.T) {
	h := New(t)
	s := seed(t, h, "gray:read gray:write")
	ctx := context.Background()
	gone, err := h.Ops.CreateTask(ctx, s.user, wire.TaskCreate{Title: "gone", ProjectID: &s.work.ID,
		LabelIDs: []uuid.UUID{s.label.ID}})
	require.NoError(t, err)
	_, err = h.Ops.DeleteTask(ctx, s.user, gone.ID.String())
	require.NoError(t, err)
	session := s.Connect(Modern)
	d := Out[deletedOut](t, Call(t, session, "delete_label", map[string]any{"id": s.label.ID.String()})).Deleted
	assert.Equal(t, 1, d.Tasks, "the one live task that had it")
}
