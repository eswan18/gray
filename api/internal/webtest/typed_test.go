package webtest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Typed entry in quick add (docs/superpowers/specs/2026-12-04-typed-entry-
// design.md, sections 8 and 10). The names are docs/web-accessible-
// names.md's, "Quick add's chips".

// desktopTarget is the least a desktop control may measure each way (WCAG
// 2.2's 24 px, which the design asks of a chip's ×).
const desktopTarget = 24.0

// tasksPosted is how many times the browser has sent POST /api/v1/tasks.
func (h *Harness) tasksPosted() int {
	n := 0
	for _, r := range h.Served() {
		if r.Method == "POST" && r.Path == "/api/v1/tasks" {
			n++
		}
	}
	return n
}

// TestTypedEntry: quick add reads a typed line into chips, which pass axe;
// × keeps a marker's words in the title and moves focus to the next ×;
// Enter makes the task the chips showed, due the account's tomorrow; a
// project nobody has stays in the title with a note; a line refused sends
// nothing; and the phone's sheet shows the same chips, each × a 44 px
// target. No step depends on the clock's time of day: every date typed is
// explicit.
func TestTypedEntry(t *testing.T) {
	h := New(t)
	h.Go("/")
	u := h.SignInThroughTheApp("typist")
	home := h.CreateProject(u, "Home")
	h.CreateLabel(u, home.ID, "plumbing")
	h.Go("/") // read the projects afresh
	field := Field("Add a task")
	h.WaitVisible(field)

	h.Type(field, "Fix sink due tom 2pm p2 /Home +plumbing")
	chips := Role("list", "Read from the title")
	h.WaitVisible(chips)
	p2 := Button("Keep “p2” in the title")
	for _, e := range []El{Button("Keep “due tom 2pm” in the title"), p2, Button("Keep “/Home” in the title"),
		Button("Keep “+plumbing” in the title")} {
		h.WaitVisible(e.Within(chips))
		b := h.Box(e)
		assert.GreaterOrEqual(t, b.Width, desktopTarget, "%s is %.0f px wide", e, b.Width)
		assert.GreaterOrEqual(t, b.Height, desktopTarget, "%s is %.0f px high", e, b.Height)
	}
	h.Axe("quick add with chips")

	h.Click(p2)
	h.WaitGone(p2)
	h.WaitFocus(Button("Keep “/Home” in the title"))
	assert.Equal(t, "Fix sink due tom 2pm p2 /Home +plumbing", h.Value(field), "× leaves the field's text as it is")
	h.Focus(field)
	h.Press("Enter")
	h.WaitText("Added “Fix sink p2”")

	task := h.Task(u, h.taskID(u, "Fix sink p2"))
	assert.Equal(t, home.ID, task.ProjectID)
	require.NotNil(t, task.DueDate)
	assert.Equal(t, addDays(t, h.Me(u).Today, 1), *task.DueDate, "tomorrow is the account's")
	require.NotNil(t, task.DueTime)
	assert.Equal(t, "14:00", task.DueTime.String())
	assert.Equal(t, 4, task.Priority, "p2 was put back")
	assert.Equal(t, []string{"plumbing"}, task.Labels)
	assert.Empty(t, h.Value(field))
	assert.Zero(t, h.Count(chips), "the chips go with the text")

	// A project nobody has: its word stays in the title, and a note says why.
	h.Type(field, "Fix sink /Hoem")
	h.WaitText("No project is called “Hoem”, so “/Hoem” stays in the title.")
	assert.Zero(t, h.Count(chips))
	h.Axe("quick add with a note")
	h.SetInputValue(field, "")

	// Two priorities: refused, said in an alert, and nothing is sent.
	h.Type(field, "Fix tap p1 p2")
	h.WaitText("The title has two priorities, “p1” and “p2”. Keep one.")
	h.Press("Enter")
	h.Axe("quick add refusing a line")
	assert.Equal(t, "Fix tap p1 p2", h.Value(field), "nothing was sent")
	// Putting one back ends it: the line sent is the next request, the
	// refused one never left.
	h.Click(p2)
	h.WaitNoText("The title has two priorities, “p1” and “p2”. Keep one.")
	h.Focus(field)
	h.Press("Enter")
	h.WaitText("Added “Fix tap p2”")
	assert.Equal(t, 1, h.Task(u, h.taskID(u, "Fix tap p2")).Priority)
	assert.Equal(t, 2, h.tasksPosted(), "the refused line was never sent")

	// The phone's sheet: the same chips, each × a 44 px target.
	h.Phone()
	h.Go("/")
	h.Click(Button("Add a task"))
	sheet := Dialog("Add a task")
	h.WaitVisible(sheet)
	inSheet := Field("Add a task").Within(sheet)
	h.WaitFocus(inSheet)
	h.Type(inSheet, "Call dentist due tom 2pm p2")
	h.WaitVisible(chips.Within(sheet))
	for _, e := range []El{Button("Keep “due tom 2pm” in the title"), p2} {
		b := h.Box(e.Within(sheet))
		assert.GreaterOrEqual(t, b.Width, minTarget, "%s is %.0f px wide", e, b.Width)
		assert.GreaterOrEqual(t, b.Height, minTarget, "%s is %.0f px high", e, b.Height)
	}
	h.Axe("the phone's sheet with chips")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestQuickAddMoreShowsTheTitle: More shows the values in effect, the
// title's among them (typed entry design 8.4): a typed date and time read
// only, a typed project and label disabled, each described by its row's
// line "From the title: …"; × on the due chip gives the date back to
// More, where another is chosen, and a label checked there is added to the
// typed one; Enter makes the task More showed. A refused line shows only
// what was read; both pass axe, and the phone's sheet shows the same.
func TestQuickAddMoreShowsTheTitle(t *testing.T) {
	h := New(t)
	h.Go("/")
	u := h.SignInThroughTheApp("moretitle")
	home := h.CreateProject(u, "Home")
	h.CreateLabel(u, home.ID, "plumbing")
	h.CreateLabel(u, home.ID, "garden")
	h.Go("/") // read the projects afresh
	field := Field("Add a task")
	h.WaitVisible(field)
	today := h.Me(u).Today

	h.Type(field, "Fix sink due tom 2pm /Home +plumbing")
	keepDue := Button("Keep “due tom 2pm” in the title")
	h.WaitVisible(Button("Keep “+plumbing” in the title"))
	h.Click(RoleMatching("button", `^More`))
	date, clock, project := Field("Due date"), Field("Due time"), Field("Project")
	plumbing, garden := Checkbox("plumbing"), Checkbox("garden")
	h.WaitVisible(garden)
	assert.Equal(t, addDays(t, today, 1).String(), h.Value(date), "More shows the typed date")
	assert.Equal(t, "14:00", h.Value(clock), "and the typed time")
	// Chrome exposes no readonly on a date or a time: aria-readonly takes
	// back the value's being settable, which it reports otherwise.
	for _, e := range []El{date, clock} {
		assert.NotEqual(t, "true", h.State(e)["settable"], "%s is read only", e)
		assert.Equal(t, "From the title: “due tom 2pm”", h.Description(e))
	}
	assert.Equal(t, home.ID.String(), h.Value(project), "More shows the typed project")
	assert.Equal(t, "true", h.State(project)["disabled"])
	assert.Equal(t, "From the title: “/Home”", h.Description(project))
	assert.Equal(t, "true", h.State(plumbing)["checked"], "the typed label is checked")
	assert.Equal(t, "true", h.State(plumbing)["disabled"])
	assert.Equal(t, "From the title: “+plumbing”", h.Description(plumbing))
	assert.NotEqual(t, "true", h.State(garden)["checked"])
	assert.Equal(t, "More", h.Text(RoleMatching("button", `^More`)), "the title's values are not set in More")
	h.Axe("quick add, More showing the title's values")

	// The date is the title's: × gives it back to More, where another is chosen.
	h.Click(keepDue)
	h.WaitGone(keepDue)
	h.WaitState(date, "settable", "true")
	assert.Empty(t, h.Value(date))
	inThree := addDays(t, today, 3)
	h.SetInputValue(date, inThree.String())
	h.Click(garden)
	h.WaitState(garden, "checked", "true")
	h.Focus(field)
	h.Press("Enter")
	h.WaitText("Added “Fix sink due tom 2pm”")
	task := h.Task(u, h.taskID(u, "Fix sink due tom 2pm"))
	assert.Equal(t, home.ID, task.ProjectID)
	require.NotNil(t, task.DueDate)
	assert.Equal(t, inThree, *task.DueDate, "More's date")
	assert.Nil(t, task.DueTime, "the time went back to the title with its phrase")
	assert.ElementsMatch(t, []string{"plumbing", "garden"}, task.Labels, "the typed label and More's")

	// A refused line: More shows only what was read, and nothing is sent.
	posted := h.tasksPosted()
	h.Type(field, "Fix tap due tom +3d")
	h.WaitText("The title has two due dates, “due tom” and “+3d”. Keep one.")
	assert.Empty(t, h.Value(date), "two dates read: none shown")
	assert.NotEqual(t, "true", h.State(date)["settable"])
	assert.Equal(t, "From the title: “due tom”, “+3d”", h.Description(date))
	h.Press("Enter")
	h.Axe("quick add refusing a line, More open")
	assert.Equal(t, posted, h.tasksPosted(), "the refused line was never sent")
	h.SetInputValue(field, "")

	// The phone's sheet shows the same.
	h.Phone()
	h.Go("/")
	h.Click(Button("Add a task"))
	sheet := Dialog("Add a task")
	h.WaitVisible(sheet)
	inSheet := Field("Add a task").Within(sheet)
	h.WaitFocus(inSheet)
	h.Type(inSheet, "Call dentist due tom 2pm /Home")
	h.WaitVisible(Button("Keep “/Home” in the title").Within(sheet))
	h.Click(RoleMatching("button", `^More`).Within(sheet))
	h.WaitVisible(garden.Within(sheet))
	assert.Equal(t, addDays(t, today, 1).String(), h.Value(date.Within(sheet)))
	assert.NotEqual(t, "true", h.State(date.Within(sheet))["settable"])
	assert.Equal(t, "true", h.State(project.Within(sheet))["disabled"])
	h.Axe("the phone's add sheet, More showing the title's values")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}
