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
