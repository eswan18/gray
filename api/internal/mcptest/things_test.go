package mcptest

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/rules"
)

type projectOut struct {
	Project named `json:"project"`
}

type labelOut struct {
	Label named `json:"label"`
}

type filterOut struct {
	Filter named `json:"filter"`
}

// Each write of a project, a label and a saved filter, its effect read
// back through ops as the person; ops' rules hold.
func TestTheProjectLabelAndFilterWrites(t *testing.T) {
	h := New(t)
	s := seed(t, h, "gray:read gray:write")
	session := s.Connect(Modern)
	ctx := context.Background()

	garden := Out[projectOut](t, Call(t, session, "create_project", map[string]any{"name": "Garden"})).Project
	assert.Equal(t, "Garden", garden.Name)
	assert.False(t, garden.IsPersonal)
	renamed := Out[projectOut](t, Call(t, session, "rename_project", map[string]any{"id": garden.ID, "name": "Yard"})).Project
	assert.Equal(t, "Yard", renamed.Name)
	projects, err := h.Ops.ListProjects(ctx, s.user, ops.ListParams{})
	require.NoError(t, err)
	assert.Len(t, projects, 3)
	assert.Equal(t, "Yard", projects[2].Name)

	weeds := Out[labelOut](t, Call(t, session, "create_label", map[string]any{"project": "yard", "name": "weeds"})).Label
	assert.Equal(t, "weeds", weeds.Name)
	text := Fails(t, Call(t, session, "create_label", map[string]any{"project": "Yard", "name": "weeds"}))
	assert.Equal(t, "Invalid request\nname: a label named \"weeds\" already exists in this project", text, "a second label of one name")
	text = Fails(t, Call(t, session, "create_label", map[string]any{"project": "Yard", "name": "3d"}))
	assert.Equal(t, "Invalid request\nname: "+rules.DateShortcutNameMessage, text)
	roses := Out[labelOut](t, Call(t, session, "rename_label", map[string]any{"id": weeds.ID, "name": "roses"})).Label
	assert.Equal(t, "roses", roses.Name)

	urgent := Out[filterOut](t, Call(t, session, "save_filter", map[string]any{"name": "Soon",
		"where": "due_date <= CURRENT_DATE + 3"})).Filter
	assert.Equal(t, "due_date <= CURRENT_DATE + 3", urgent.Where)
	text = Fails(t, Call(t, session, "save_filter", map[string]any{"name": "Soon", "where": "true"}))
	assert.Equal(t, "Invalid request\nname: already in use", text)
	// A refused clause, in the same words list_tasks gives it.
	saved := Fails(t, Call(t, session, "save_filter", map[string]any{"name": "Bad", "where": "pg_sleep(1) IS NULL"}))
	listed := Fails(t, Call(t, session, "list_tasks", map[string]any{"where": "pg_sleep(1) IS NULL"}))
	assert.Equal(t, listed[len("Invalid filter"):], saved[len("Invalid request"):])
	changed := Out[filterOut](t, Call(t, session, "update_filter", map[string]any{"id": urgent.ID, "where": "priority = 2"})).Filter
	assert.Equal(t, "Soon", changed.Name)
	assert.Equal(t, "priority = 2", changed.Where)
	// An empty patch is refused (TestAnEmptyUpdateChangesNothing).
	Fails(t, Call(t, session, "update_filter", map[string]any{"id": urgent.ID}))
}

// Renaming a project makes a saved filter that compares its old name match
// none of its tasks: what rename_project's description says.
func TestARenameStopsAFilterOnTheOldName(t *testing.T) {
	h := New(t)
	s := seed(t, h, "gray:read gray:write")
	session := s.Connect(Legacy)
	where := "project = '" + s.work.Name + "'"
	Out[filterOut](t, Call(t, session, "save_filter", map[string]any{"name": "Work tasks", "where": where}))
	before := Out[taskList](t, Call(t, session, "list_tasks", map[string]any{"filter": "Work tasks"}))
	assert.NotEmpty(t, before.Tasks)
	Out[projectOut](t, Call(t, session, "rename_project", map[string]any{"id": s.work.ID.String(), "name": "Job"}))
	after := Out[taskList](t, Call(t, session, "list_tasks", map[string]any{"filter": "Work tasks"}))
	assert.Empty(t, after.Tasks)
}
