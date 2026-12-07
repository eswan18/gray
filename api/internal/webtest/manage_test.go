package webtest

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// Managing projects, labels and saved filters in the app (phase 2 design
// 6.8 and 7): the Manage screen, a project's ⋮ and a saved filter's Edit
// on their own screens, and "Save as filter…" on the search.

// projectLive reports whether u's project id is live.
func (h *Harness) projectLive(u *User, id uuid.UUID) bool {
	h.T.Helper()
	var live bool
	err := h.DB.Owner.QueryRow(context.Background(), `SELECT p.deleted_at IS NULL FROM gray.projects p
		JOIN gray.project_members pm ON pm.project_id = p.id
		WHERE pm.user_id = $1 AND p.id = $2`, u.ID, id).Scan(&live)
	if err != nil {
		h.T.Fatalf("webtest: %s's project %s: %v", u.Username, id, err)
	}
	return live
}

// liveFilter is u's live saved filter named name, and whether there is one.
func (h *Harness) liveFilter(u *User, name string) (wire.SavedFilter, bool) {
	h.T.Helper()
	f := wire.SavedFilter{Name: name}
	err := h.DB.Owner.QueryRow(context.Background(), `SELECT id, where_clause FROM gray.filters
		WHERE user_id = $1 AND name = $2 AND deleted_at IS NULL`, u.ID, name).Scan(&f.ID, &f.Where)
	if err != nil {
		return wire.SavedFilter{}, false
	}
	return f, true
}

// deletes is how many DELETE requests the server got under path's prefix.
func (h *Harness) deletes(prefix string) int {
	n := 0
	for _, s := range h.Served() {
		if s.Method == "DELETE" && strings.HasPrefix(s.Path, prefix) {
			n++
		}
	}
	return n
}

// TestManagingProjects: g m goes to Manage; a project is created there,
// renamed, and deleted, the question naming its open task, Cancel sending
// nothing; the personal project offers no delete; on a project's own
// screen its ⋮ renames it in place of the heading, and deletes it, asking
// with its open count, then the Overview, with a toast.
func TestManagingProjects(t *testing.T) {
	h := New(t)
	u := h.SignIn("manager")
	work := h.CreateProject(u, "Work")
	h.CreateTask(u, wire.TaskCreate{Title: "Draft the plan", ProjectID: &work.ID})
	h.CreateTask(u, wire.TaskCreate{Title: "Book a room", ProjectID: &work.ID})
	projects := Section("Projects")
	h.Go("/")
	h.WaitVisible(Section("Coming up"))
	h.WaitVisible(RailLink("Work"))
	h.Focus(Heading("Overview"))
	h.Press("g")
	h.Press("m")
	h.WaitURL("/manage")
	h.WaitFocus(ScreenHeading("Manage"))
	assert.Equal(t, "page", h.Attr(RailLink("Manage"), "aria-current"))

	// Created.
	h.Click(Button("New project").Within(projects))
	h.Type(Field("Name of the new project"), "Garden")
	h.Press("Enter")
	h.WaitText("Created the project “Garden”.")
	h.WaitVisible(Link("Garden").Within(projects))
	h.WaitVisible(RailLink("Garden"))
	garden := h.CreateTask(u, wire.TaskCreate{Title: "Plant bulbs", ProjectID: ptr(h.projectID(u, "Garden"))})

	// Renamed.
	h.Click(Button("Actions for the project “Garden”"))
	h.Click(MenuItem("Rename…"))
	h.WaitFocus(Field("Project name"))
	assert.Equal(t, "Garden", h.Value(Field("Project name")))
	h.Type(Field("Project name"), "Allotment")
	h.Press("Enter")
	h.WaitText("Renamed the project “Garden” to “Allotment”.")
	h.WaitFocus(Button("Actions for the project “Allotment”"))
	h.WaitVisible(RailLink("Allotment"))

	// Deleted: the question first, Cancel sending nothing.
	h.Reload()
	h.WaitVisible(Link("Allotment").Within(projects))
	h.WaitText("1 open")
	h.Click(Button("Actions for the project “Allotment”"))
	h.Click(MenuItem("Delete project…"))
	question := Dialog("Delete the project “Allotment”?")
	h.WaitVisible(question)
	assert.Equal(t, "Its open task goes with it, with any completed ones, its labels and every comment on them. "+
		"Nothing deleted can be brought back.", h.Description(question))
	h.WaitFocus(Button("Cancel").Within(question))
	h.Click(Button("Cancel").Within(question))
	h.WaitGone(question)
	assert.Zero(t, h.deletes("/api/v1/projects/"), "Cancel sent nothing")
	assert.True(t, h.projectLive(u, garden.ProjectID))
	h.Click(Button("Actions for the project “Allotment”"))
	h.Click(MenuItem("Delete project…"))
	h.Click(Button("Delete project").Within(question))
	h.WaitText("Deleted the project “Allotment”.")
	h.WaitGone(Link("Allotment").Within(projects))
	h.WaitGone(RailLink("Allotment"))
	assert.False(t, h.projectLive(u, garden.ProjectID))
	_, err := h.Ops.GetTask(context.Background(), u.ID, garden.ID.String())
	assert.Error(t, err, "its task went with it")

	// The personal project: Rename… alone.
	h.Click(Button("Actions for the project “Personal”"))
	h.WaitVisible(MenuItem("Rename…"))
	assert.Zero(t, h.Count(MenuItem("Delete project…")))
	h.Press("Escape")

	// On its own screen.
	h.Click(Link("Work").Within(projects))
	h.WaitURL("/projects/" + work.ID.String())
	h.WaitFocus(ScreenHeading("Work"))
	h.Click(Button("Actions for the project “Work”"))
	h.Click(MenuItem("Rename…"))
	h.WaitFocus(Field("Project name"))
	h.Type(Field("Project name"), "Office")
	h.Press("Enter")
	h.WaitVisible(ScreenHeading("Office"))
	h.WaitFocus(Button("Actions for the project “Office”"))
	h.Click(Button("Actions for the project “Office”"))
	h.Click(MenuItem("Delete project…"))
	question = Dialog("Delete the project “Office”?")
	h.WaitVisible(question)
	assert.Contains(t, h.Description(question), "Its 2 open tasks go with it")
	h.Click(Button("Delete project").Within(question))
	h.WaitURL("/")
	h.WaitVisible(Heading("Overview"))
	h.WaitText("Deleted the project “Office”")
	h.WaitGone(RailLink("Office"))
	assert.False(t, h.projectLive(u, work.ID))
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// projectID is the id of u's live project named name.
func (h *Harness) projectID(u *User, name string) uuid.UUID {
	h.T.Helper()
	var id uuid.UUID
	err := h.DB.Owner.QueryRow(context.Background(), `SELECT p.id FROM gray.projects p
		JOIN gray.project_members pm ON pm.project_id = p.id
		WHERE pm.user_id = $1 AND p.name = $2 AND p.deleted_at IS NULL`, u.ID, name).Scan(&id)
	if err != nil {
		h.T.Fatalf("webtest: %s's project %q: %v", u.Username, name, err)
	}
	return id
}

// TestManagingLabels: on Manage a project's labels are chips under its
// name; "New label…" makes one, and a name the project has is said, not
// made; a chip's menu renames it, and the task that has it shows the new
// name; and deletes it, asking first (Cancel sending nothing), taking it
// off the task, which stays.
func TestManagingLabels(t *testing.T) {
	h := New(t)
	u := h.SignIn("labeller")
	work := h.CreateProject(u, "Work")
	finance := h.CreateLabel(u, work.ID, "finance")
	invoice := h.CreateTask(u, wire.TaskCreate{Title: "Send the invoice", ProjectID: &work.ID,
		LabelIDs: []uuid.UUID{finance.ID}})
	group := Role("group", "Work")
	h.Go("/manage")
	h.WaitVisible(Button("finance").Within(group))

	h.Click(Button("New label…").Within(group))
	h.Type(Field("Name of the new label"), "urgent")
	h.Press("Enter")
	h.WaitText("Created the label “urgent” in Work.")
	h.WaitVisible(Button("urgent").Within(group))

	// A name the project has, in any case (label names are one name
	// ignoring case), is said beside the field, naming the label as it is
	// spelled, and nothing is made or offered.
	h.Click(Button("New label…").Within(group))
	h.Type(Field("Name of the new label"), "FINANCE")
	h.Press("Enter")
	h.WaitVisible(Role("alert", ""))
	h.WaitText("Work already has a label named “finance”.")
	assert.Zero(t, h.Count(RoleMatching("button", `^Use `)))
	h.Press("Escape")
	h.WaitGone(Field("Name of the new label"))

	// A rename to another label's name in another case is said the same
	// way; a rename that only changes its own case is made.
	h.Click(Button("urgent").Within(group))
	h.Click(MenuItem("Rename…"))
	h.WaitFocus(Field("Label name"))
	h.Type(Field("Label name"), "Finance")
	h.Press("Enter")
	h.WaitText("Work already has a label named “finance”.")
	h.Press("Escape")
	h.WaitGone(Field("Label name"))
	h.Click(Button("urgent").Within(group))
	h.Click(MenuItem("Rename…"))
	h.WaitFocus(Field("Label name"))
	h.Type(Field("Label name"), "Urgent")
	h.Press("Enter")
	h.WaitVisible(Button("Urgent").Within(group))

	h.Click(Button("finance").Within(group))
	h.WaitVisible(Menu("Actions for the label “finance”"))
	h.Click(MenuItem("Rename…"))
	h.WaitFocus(Field("Label name"))
	h.Type(Field("Label name"), "money")
	h.Press("Enter")
	h.WaitVisible(Button("money").Within(group))
	h.WaitFocus(Button("money").Within(group))
	assert.Equal(t, []string{"money"}, h.Task(u, invoice.ID).Labels)

	h.Click(Button("money").Within(group))
	h.Click(MenuItem("Delete label…"))
	question := Dialog("Delete the label “money” in Work?")
	h.WaitVisible(question)
	assert.Equal(t, "It comes off every task that has it. The tasks stay. Nothing deleted can be brought back.",
		h.Description(question))
	h.Click(Button("Cancel").Within(question))
	h.WaitGone(question)
	assert.Zero(t, h.deletes("/api/v1/labels/"), "Cancel sent nothing")
	h.Click(Button("money").Within(group))
	h.Click(MenuItem("Delete label…"))
	h.Click(Button("Delete label").Within(question))
	h.WaitText("Deleted the label “money” in Work.")
	h.WaitGone(Button("money").Within(group))
	assert.Empty(t, h.Task(u, invoice.ID).Labels, "the label came off the task, which stays")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestManagingSavedFilters: on Manage, "New filter" refuses a clause the
// server's check refuses, with a caret, and saves one it accepts; the
// filter's Edit… opens its screen with the editor open, which saves a new
// clause and runs it; and its screen deletes it, asking first (Cancel
// sending nothing), then the Overview with a toast. Manage deletes one too.
func TestManagingSavedFilters(t *testing.T) {
	h := New(t)
	u := h.SignIn("filterman")
	h.CreateTask(u, wire.TaskCreate{Title: "Urgent thing", Priority: ptr(1)})
	h.CreateTask(u, wire.TaskCreate{Title: "Fairly urgent", Priority: ptr(2)})
	_, err := h.Ops.CreateFilter(context.Background(), u.ID, wire.FilterCreate{Name: "Old", Where: "priority = 3"})
	require.NoError(t, err)
	filters := Section("Saved filters")
	h.Go("/manage")
	h.WaitVisible(Link("Old").Within(filters))

	h.Click(Button("New filter").Within(filters))
	h.Type(Field("Name of the new filter"), "Urgent")
	h.Type(Field("WHERE clause"), "priority = AND")
	h.WaitVisible(Role("alert", ""))
	h.waitUntil("the caret under the mistake", func(ctx context.Context) (bool, error) { return h.pageHas(ctx, "^") })
	assert.Equal(t, "true", h.State(Field("WHERE clause"))["invalid"])
	h.SetInputValue(Field("WHERE clause"), "priority = 1")
	h.WaitText("The clause is valid.")
	h.Click(Button("Save filter"))
	h.WaitText("Created the filter “Urgent”.")
	h.WaitVisible(Link("Urgent").Within(filters))
	h.WaitVisible(RailLink("Urgent"))
	urgent, ok := h.liveFilter(u, "Urgent")
	require.True(t, ok)
	assert.Equal(t, "priority = 1", urgent.Where)

	// Edit…: its screen, the editor open.
	h.Click(Button("Actions for the filter “Urgent”"))
	h.Click(MenuItem("Edit…"))
	h.WaitURL("/filters/" + urgent.ID.String())
	h.WaitVisible(ScreenHeading("Edit filter"))
	h.WaitFocus(Field("Name"))
	h.WaitVisible(Row("Urgent thing"))
	assert.Zero(t, h.Count(Row("Fairly urgent")), "the list is the saved one until Save")
	h.SetInputValue(Field("WHERE clause"), "priority <= 2")
	h.WaitText("The clause is valid. Save runs it; the list below is still the saved one.")
	h.Click(Button("Save"))
	h.WaitVisible(ScreenHeading("Urgent"))
	h.WaitVisible(Row("Fairly urgent"))
	h.WaitFocus(Button("Edit filter"))
	h.WaitVisible(Button("Show the query for Urgent: priority <= 2"))

	// Deleted from its screen.
	h.Click(Button("Edit filter"))
	h.Click(Button("Delete filter…"))
	question := Dialog("Delete the filter “Urgent”?")
	h.WaitVisible(question)
	assert.Equal(t, "Your tasks are not changed. Nothing deleted can be brought back.", h.Description(question))
	h.Click(Button("Cancel").Within(question))
	h.WaitGone(question)
	assert.Zero(t, h.deletes("/api/v1/filters/"), "Cancel sent nothing")
	h.Click(Button("Delete filter…"))
	h.Click(Button("Delete filter").Within(question))
	h.WaitURL("/")
	h.WaitVisible(Heading("Overview"))
	h.WaitText("Deleted the filter “Urgent”")
	h.WaitGone(RailLink("Urgent"))
	_, ok = h.liveFilter(u, "Urgent")
	assert.False(t, ok)

	// And from Manage.
	h.Go("/manage")
	h.WaitVisible(Link("Old").Within(filters))
	h.Click(Button("Actions for the filter “Old”"))
	h.Click(MenuItem("Delete filter…"))
	h.Click(Button("Delete filter").Within(Dialog("Delete the filter “Old”?")))
	h.WaitText("Deleted the filter “Old”.")
	h.WaitGone(Link("Old").Within(filters))
	h.WaitText("No saved filters yet.")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestSaveASearchAsAFilter: a WHERE search that ran offers "Save as
// filter…", which saves the clause that ran under a name, the toast's Open
// going to its screen; a search narrowed to a project offers it disabled,
// saying why.
func TestSaveASearchAsAFilter(t *testing.T) {
	h := New(t)
	u := h.SignIn("saver")
	work := h.CreateProject(u, "Work")
	h.CreateTask(u, wire.TaskCreate{Title: "Read a book"})
	h.Go("/search?where=is_ready")
	h.WaitVisible(Row("Read a book"))
	h.SetInputValue(Field("WHERE clause"), "is_ready AND priority = 1")
	h.Click(Button("Save as filter…"))
	h.WaitFocus(Field("Name of the filter"))
	h.Type(Field("Name of the filter"), "Ready now")
	h.Click(Button("Save filter"))
	h.WaitText("Saved the filter “Ready now”")
	h.WaitFocus(Button("Save as filter…"))
	h.WaitVisible(RailLink("Ready now"))
	f, ok := h.liveFilter(u, "Ready now")
	require.True(t, ok)
	assert.Equal(t, "is_ready", f.Where, "the clause that ran, not the field's newer text")
	h.Click(RoleMatching("button", `^Open`))
	h.WaitURL("/filters/" + f.ID.String())
	h.WaitVisible(ScreenHeading("Ready now"))
	h.WaitVisible(Row("Read a book"))

	h.Go("/search?where=is_ready&project=" + work.ID.String())
	h.WaitText("In Work")
	h.WaitText("No tasks match this clause.")
	assert.Equal(t, "true", h.Attr(Button("Save as filter…"), "aria-disabled"))
	assert.Equal(t, "A saved filter is a clause alone, so it can't keep “In Work”.",
		h.Description(Button("Save as filter…")))
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestManagingOnAPhone: on a phone a project's ⋮ on Manage opens a sheet
// of buttons named as the menu; its Rename… and Delete project… work as on
// desktop; and "Go to" ends in Manage, its line current there.
func TestManagingOnAPhone(t *testing.T) {
	h := New(t)
	u := h.SignIn("phonemanager")
	h.CreateProject(u, "Work")
	h.Phone()
	h.Go("/manage")
	h.WaitVisible(ScreenHeading("Manage"))
	projects := Section("Projects")
	sheet := Dialog("Actions for the project “Work”")
	h.Click(Button("Actions for the project “Work”"))
	h.WaitVisible(sheet)
	h.WaitVisible(Button("Close").Within(sheet))
	h.Click(Button("Rename…").Within(sheet))
	h.WaitGone(sheet)
	h.WaitFocus(Field("Project name"))
	h.Type(Field("Project name"), "Office")
	h.Press("Enter")
	h.WaitVisible(Link("Office").Within(projects))

	h.Click(Button("Actions for the project “Office”"))
	h.Click(Button("Delete project…").Within(Dialog("Actions for the project “Office”")))
	question := Dialog("Delete the project “Office”?")
	h.WaitVisible(question)
	h.Click(Button("Delete project").Within(question))
	h.WaitText("Deleted the project “Office”.")
	h.WaitGone(Link("Office").Within(projects))

	h.Click(Button("Go to: Manage"))
	goTo := Dialog("Go to")
	h.WaitVisible(goTo)
	assert.Equal(t, "page", h.Attr(Link("Manage").Within(goTo), "aria-current"))
	h.Click(Link("Today").Within(goTo))
	h.WaitURL("/today")
	h.Click(Button("Go to: Today"))
	h.WaitVisible(goTo)
	h.Click(Link("Manage").Within(goTo))
	h.WaitURL("/manage")
	h.WaitFocus(ScreenHeading("Manage"))
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}
