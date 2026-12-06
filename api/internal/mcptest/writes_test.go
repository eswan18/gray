package mcptest

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/wire"
)

type taskOut struct {
	Task full `json:"task"`
}

// Each task write against the real database, its effect read back through
// ops as the person.
func TestTheTaskWrites(t *testing.T) {
	h := New(t)
	s := seed(t, h, "gray:read gray:write")
	session := s.Connect(Modern)
	ctx := context.Background()

	added := Out[taskOut](t, Call(t, session, "add_task", map[string]any{"title": "Water plants", "project": s.work.Name,
		"due_date": s.today.String(), "due_time": "18:30", "labels": []any{"ERRAND"}, "priority": 2,
		"description": "the ferns"})).Task
	got, err := h.Ops.GetTask(ctx, s.user, added.ID)
	require.NoError(t, err)
	assert.Equal(t, "Water plants", got.Title)
	assert.Equal(t, s.work.ID, got.ProjectID)
	assert.Equal(t, []string{"errand"}, got.Labels)
	assert.Equal(t, "18:30", got.DueTime.String())
	assert.Equal(t, 2, got.Priority)

	// update_task: a value set, a value cleared, the rest left alone.
	changed := Out[taskOut](t, Call(t, session, "update_task", map[string]any{"task": added.Ref,
		"title": "Water the plants", "description": nil, "due_time": nil})).Task
	assert.Equal(t, "Water the plants", changed.Title)
	assert.Nil(t, changed.Description)
	got, err = h.Ops.GetTask(ctx, s.user, added.ID)
	require.NoError(t, err)
	assert.Nil(t, got.DueTime)
	assert.Equal(t, 2, got.Priority, "left alone")

	// add_comment.
	Out[map[string]any](t, Call(t, session, "add_comment", map[string]any{"task": added.Ref, "body": "done soon"}))
	comments, err := h.Ops.ListComments(ctx, s.user, added.ID, ops.ListParams{})
	require.NoError(t, err)
	require.Len(t, comments, 1)
	assert.Equal(t, "done soon", comments[0].Body)

	// move_task takes the labels off and says which.
	moved := Out[struct {
		Task          full     `json:"task"`
		RemovedLabels []string `json:"removed_labels"`
	}](t, Call(t, session, "move_task", map[string]any{"task": added.ID, "project": "personal"}))
	assert.Equal(t, []string{"errand"}, moved.RemovedLabels)
	assert.Empty(t, moved.Task.Labels)
	got, err = h.Ops.GetTask(ctx, s.user, added.ID)
	require.NoError(t, err)
	assert.Equal(t, "Personal", got.ProjectName)
	assert.Empty(t, got.Labels)

	// set_task_labels: the list, exactly, by name in the task's project.
	// The task's reference as it is now: Water plants, added above, may
	// share its first digits and lengthen it.
	ref := refNow(t, h, s, s.task.ID)
	other, err := h.Ops.CreateLabel(ctx, s.user, s.work.ID, wire.LabelCreate{Name: "phone"})
	require.NoError(t, err)
	set := Out[taskOut](t, Call(t, session, "set_task_labels", map[string]any{"task": ref,
		"labels": []any{"phone", s.label.ID.String()}})).Task
	assert.Len(t, set.Labels, 2)
	got, err = h.Ops.GetTask(ctx, s.user, s.task.ID.String())
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"errand", "phone"}, got.Labels)
	_ = other

	// A label of another project, by name or id, is refused, and the
	// task's labels stay as they were.
	personalLabel, err := h.Ops.CreateLabel(ctx, s.user, mustMe(t, h, s).PersonalProjectID, wire.LabelCreate{Name: "home"})
	require.NoError(t, err)
	for _, l := range []string{"home", personalLabel.ID.String()} {
		text := Fails(t, Call(t, session, "set_task_labels", map[string]any{"task": ref, "labels": []any{l}}))
		assert.True(t, strings.HasPrefix(text, "Invalid request\nlabels: no label of the project"), text)
	}
	got, err = h.Ops.GetTask(ctx, s.user, s.task.ID.String())
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"errand", "phone"}, got.Labels, "unchanged")

	// complete_task, then reopen_task undoes it.
	done := Out[taskOut](t, Call(t, session, "complete_task", map[string]any{"task": ref,
		"occurrence_date": s.today.String()})).Task
	assert.NotNil(t, done.CompletedAt)
	reopened := Out[taskOut](t, Call(t, session, "reopen_task", map[string]any{"task": ref})).Task
	assert.Nil(t, reopened.CompletedAt)
	events, err := h.Ops.ListTaskEvents(ctx, s.user, s.task.ID.String(), ops.ListParams{})
	require.NoError(t, err)
	require.Len(t, events, 2)
	assert.Equal(t, "reopened", events[0].Kind)
	assert.Equal(t, "completed", events[1].Kind)
}

func mustMe(t *testing.T, h *Harness, s *seeded) wire.User {
	t.Helper()
	me, err := h.Ops.Me(context.Background(), s.user)
	require.NoError(t, err)
	return me
}

// complete_task names its occurrence: sent twice with one occurrence it
// completes one, and the history has one completion; null for a task with
// a due date is refused, and changes nothing. skip_task alike.
func TestCompletingTwiceCompletesOnce(t *testing.T) {
	h := New(t)
	s := seed(t, h, "gray:read gray:write")
	session := s.Connect(Legacy)
	ctx := context.Background()
	rule := "FREQ=DAILY"
	weekly, err := h.Ops.CreateTask(ctx, s.user, wire.TaskCreate{Title: "Stretch", DueDate: &s.today, RRule: &rule})
	require.NoError(t, err)

	text := Fails(t, Call(t, session, "complete_task", map[string]any{"task": weekly.ShortID, "occurrence_date": nil}))
	assert.Equal(t, "Invalid request\noccurrence_date: this task is due "+s.today.String()+"; give it as occurrence_date", text)
	text = Fails(t, Call(t, session, "skip_task", map[string]any{"task": weekly.ShortID, "occurrence_date": nil}))
	assert.Contains(t, text, "give it as occurrence_date")

	args := map[string]any{"task": weekly.ShortID, "occurrence_date": s.today.String()}
	first := Out[taskOut](t, Call(t, session, "complete_task", args)).Task
	require.NotNil(t, first.DueDate)
	assert.Equal(t, addDays(t, s.today, 1).String(), *first.DueDate)
	text = Fails(t, Call(t, session, "complete_task", args))
	assert.Equal(t, "This occurrence was already completed or the task has changed", text)
	events, err := h.Ops.ListTaskEvents(ctx, s.user, weekly.ID.String(), ops.ListParams{})
	require.NoError(t, err)
	assert.Len(t, events, 1, "one completion")

	next := map[string]any{"task": weekly.ShortID, "occurrence_date": *first.DueDate}
	skipped := Out[taskOut](t, Call(t, session, "skip_task", next)).Task
	assert.Equal(t, addDays(t, s.today, 2).String(), *skipped.DueDate)
	Fails(t, Call(t, session, "skip_task", next))

	// An undated one-off is completed with null.
	undated, err := h.Ops.CreateTask(ctx, s.user, wire.TaskCreate{Title: "Someday"})
	require.NoError(t, err)
	done := Out[taskOut](t, Call(t, session, "complete_task", map[string]any{"task": undated.ShortID, "occurrence_date": nil})).Task
	assert.NotNil(t, done.CompletedAt)
}

// A token with gray:read only calls no write tool: each is a tool error
// that changed nothing, the database as it was.
func TestAReadOnlyTokenChangesNothing(t *testing.T) {
	h := New(t)
	s := seed(t, h, "gray:read")
	session := s.Connect(Legacy)
	before := snapshot(t, h, s)
	list, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)
	calls, writes := writeCalls(s), 0
	for _, tool := range list.Tools {
		if tool.Annotations.ReadOnlyHint {
			continue
		}
		writes++
		args, ok := calls[tool.Name]
		require.True(t, ok, "writeCalls has no call of %s", tool.Name)
		text := Fails(t, Call(t, session, tool.Name, args))
		assert.Equal(t, "This needs the gray:write scope: reconnect Gray in your assistant and allow changes", text, tool.Name)
	}
	assert.Equal(t, 18, writes, "every write tool")
	assert.Equal(t, before, snapshot(t, h, s))
}

// writeCalls are a call of every write tool with good arguments on s's
// things.
func writeCalls(s *seeded) map[string]map[string]any {
	ref := s.task.ShortID
	return map[string]map[string]any{
		"add_task":        {"title": "x"},
		"update_task":     {"task": ref, "title": "x"},
		"complete_task":   {"task": ref, "occurrence_date": s.today.String()},
		"skip_task":       {"task": ref, "occurrence_date": s.today.String()},
		"reopen_task":     {"task": s.done.ShortID},
		"move_task":       {"task": ref, "project": "Personal"},
		"set_task_labels": {"task": ref, "labels": []any{}},
		"add_comment":     {"task": ref, "body": "x"},
		"delete_task":     {"id": s.task.ID.String()},
		"create_project":  {"name": "x"},
		"rename_project":  {"id": s.work.ID.String(), "name": "x"},
		"delete_project":  {"id": s.work.ID.String()},
		"create_label":    {"project": s.work.Name, "name": "x"},
		"rename_label":    {"id": s.label.ID.String(), "name": "x"},
		"delete_label":    {"id": s.label.ID.String()},
		"save_filter":     {"name": "x", "where": "true"},
		"update_filter":   {"id": s.filter.ID.String(), "name": "x"},
		"delete_filter":   {"id": s.filter.ID.String()},
	}
}

// snapshot is every row of the person's, of every table a write touches,
// as the owner reads it: what a refused write must leave as it was.
func snapshot(t *testing.T, h *Harness, s *seeded) string {
	t.Helper()
	var out string
	err := h.DB.Owner.QueryRow(context.Background(), `SELECT concat_ws(' | ',
		(SELECT string_agg(row(t.*)::text, ',' ORDER BY t.id) FROM gray.tasks t
			JOIN gray.project_members m ON m.project_id = t.project_id WHERE m.user_id = $1),
		(SELECT string_agg(row(p.*)::text, ',' ORDER BY p.id) FROM gray.projects p
			JOIN gray.project_members m ON m.project_id = p.id WHERE m.user_id = $1),
		(SELECT string_agg(row(l.*)::text, ',' ORDER BY l.id) FROM gray.labels l
			JOIN gray.project_members m ON m.project_id = l.project_id WHERE m.user_id = $1),
		(SELECT string_agg(row(tl.*)::text, ',' ORDER BY tl.id) FROM gray.task_labels tl
			JOIN gray.project_members m ON m.project_id = tl.project_id WHERE m.user_id = $1),
		(SELECT string_agg(row(c.*)::text, ',' ORDER BY c.id) FROM gray.comments c
			JOIN gray.project_members m ON m.project_id = c.project_id WHERE m.user_id = $1),
		(SELECT string_agg(row(e.*)::text, ',' ORDER BY e.id) FROM gray.task_events e
			JOIN gray.project_members m ON m.project_id = e.project_id WHERE m.user_id = $1),
		(SELECT string_agg(row(f.*)::text, ',' ORDER BY f.id) FROM gray.filters f WHERE f.user_id = $1))`,
		s.user).Scan(&out)
	require.NoError(t, err)
	return out
}

// An update that names nothing to change is refused, and changes nothing:
// the task's updated_at stands.
func TestAnEmptyUpdateChangesNothing(t *testing.T) {
	h := New(t)
	s := seed(t, h, "gray:read gray:write")
	session := s.Connect(Modern)
	before, err := h.Ops.GetTask(context.Background(), s.user, s.task.ID.String())
	require.NoError(t, err)
	text := Fails(t, Call(t, session, "update_task", map[string]any{"task": s.task.ShortID}))
	assert.True(t, strings.HasPrefix(text, "Nothing to change: give one or more of title"), text)
	text = Fails(t, Call(t, session, "update_filter", map[string]any{"id": s.filter.ID.String()}))
	assert.True(t, strings.HasPrefix(text, "Nothing to change"), text)
	after, err := h.Ops.GetTask(context.Background(), s.user, s.task.ID.String())
	require.NoError(t, err)
	assert.Equal(t, before.UpdatedAt, after.UpdatedAt)
}

// A name that matches several projects lists them, each name quoted, as
// the model reads it: a name is what a person wrote.
func TestCandidatesAreQuoted(t *testing.T) {
	h := New(t)
	s := seed(t, h, "gray:read gray:write")
	ctx := context.Background()
	one, err := h.Ops.CreateProject(ctx, s.user, wire.ProjectCreate{Name: `Errands`})
	require.NoError(t, err)
	two, err := h.Ops.CreateProject(ctx, s.user, wire.ProjectCreate{Name: `ERRANDS`})
	require.NoError(t, err)
	text := Fails(t, Call(t, s.Connect(Modern), "add_task", map[string]any{"title": "x", "project": "errands"}))
	assert.Contains(t, text, one.ID.String()+` "Errands"`)
	assert.Contains(t, text, two.ID.String()+` "ERRANDS"`)
}
