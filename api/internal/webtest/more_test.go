package webtest

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Quick add's More: its fields laid out as the
// task panel's are. The names are docs/web-accessible-names.md's, "The
// Overview".

// desktopControl is the height of every control of More on desktop, and
// of Add beside them.
const desktopControl = 32.0

// middle is the vertical centre of b.
func middle(b Box) float64 { return b.Y + b.Height/2 }

// TestQuickAddMore: on desktop, where quick add has its slab's width
// (Upcoming), More's date, time, project and Add are one height, the date
// and the time share a line, the project's select draws no native
// appearance (Safari's is another height and type), and each box is as
// wide as its value, not the row; Add closes the labels' line; a project
// with no labels says so on the line of "New label…". On the Overview,
// where quick add lies beside the day in the slab, More's fields wrap
// within its frame, and Add closes its last line. In the
// phone's add sheet, More and Add share a line while More is shut, and
// once open the date and time share a line and every control is a 44 px
// target. Both pass axe, More open, in either theme.
func TestQuickAddMore(t *testing.T) {
	h := New(t)
	u := h.SignIn("morefields")
	me := h.Me(u)
	h.CreateLabel(u, me.PersonalProjectID, "errands")
	h.CreateLabel(u, me.PersonalProjectID, "health")
	h.CreateProject(u, "Work")
	h.Go("/upcoming")
	h.WaitVisible(Field("Add a task"))
	h.Click(RoleMatching("button", `^More`))
	date, clock, project, add := Field("Due date"), Field("Due time"), Field("Project"), Button("Add")
	h.WaitVisible(Checkbox("errands"))
	h.waitOption(project, "Work")
	h.WaitSettled()

	title := h.Box(Field("Add a task"))
	for _, e := range []El{date, clock, project, add} {
		b := h.Box(e)
		assert.InDelta(t, desktopControl, b.Height, 0.5, "%s is %.1f px high", e, b.Height)
		assert.Less(t, b.Width, title.Width/2, "%s is %.0f px wide: as wide as its value, not the row", e, b.Width)
	}
	assert.InDelta(t, middle(h.Box(date)), middle(h.Box(clock)), 0.5, "the date and the time share a line")
	assert.Equal(t, "none", h.Style(project, "appearance"), "the project's select draws the app's control")
	assert.InDelta(t, middle(h.Box(Checkbox("errands"))), middle(h.Box(add)), 1, "Add closes the labels' line")
	h.Axe("quick add, More open")

	h.Choose(project, "Work")
	h.WaitText("This project has no labels.")
	var gap float64
	h.Eval(`(() => {
		const none = [...document.querySelectorAll("p")].find((p) => p.textContent === "This project has no labels.");
		const entry = [...document.querySelectorAll("button")].find((b) => b.textContent.includes("New label…"));
		const mid = (el) => { const r = el.getBoundingClientRect(); return r.y + r.height / 2; };
		return mid(none) - mid(entry);
	})()`, &gap)
	assert.Less(t, math.Abs(gap), 1.0, "an empty project's words and New label… share a line")

	h.Go("/")
	h.WaitVisible(Field("Add a task"))
	h.Click(RoleMatching("button", `^More`))
	h.WaitVisible(Checkbox("errands"))
	h.waitOption(project, "Work")
	h.WaitSettled()
	var frame Box
	h.measure(Field("Add a task"), `function () {
		let f = this;
		while (f && getComputedStyle(f).borderTopWidth === "0px") f = f.parentElement;
		const r = f.getBoundingClientRect();
		return { X: r.left, Y: r.top, Width: r.width, Height: r.height };
	}`, &frame)
	for _, e := range []El{date, clock, project, Button("New label…"), add} {
		b := h.Box(e)
		assert.GreaterOrEqual(t, b.X, frame.X, "%s is within quick add's frame", e)
		assert.LessOrEqual(t, b.X+b.Width, frame.X+frame.Width, "%s is within quick add's frame", e)
		assert.LessOrEqual(t, b.Y+b.Height, frame.Y+frame.Height, "%s is within quick add's frame", e)
	}
	assert.InDelta(t, middle(h.Box(Button("New label…"))), middle(h.Box(add)), 1, "Add closes the last line")

	h.Phone()
	h.Go("/")
	h.Click(Button("Add a task"))
	sheet := Dialog("Add a task")
	h.WaitVisible(sheet)
	more := RoleMatching("button", `^More`).Within(sheet)
	h.WaitVisible(more)
	assert.InDelta(t, middle(h.Box(more)), middle(h.Box(add.Within(sheet))), 0.5, "More and Add share a line while More is shut")
	h.Click(more)
	h.WaitVisible(Checkbox("errands").Within(sheet))
	h.waitOption(project.Within(sheet), "Work")
	h.WaitStill()
	for _, e := range []El{date, clock, project, more, add} {
		b := h.Box(e.Within(sheet))
		assert.GreaterOrEqual(t, b.Width, minTarget, "%s is %.0f px wide", e, b.Width)
		assert.GreaterOrEqual(t, b.Height, minTarget, "%s is %.0f px high", e, b.Height)
	}
	assert.InDelta(t, middle(h.Box(date.Within(sheet))), middle(h.Box(clock.Within(sheet))), 0.5,
		"the date and the time share a line")
	h.Axe("the phone's add sheet, More open")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}
