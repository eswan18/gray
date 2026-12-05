package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// minTarget is the least width and height of a control a finger presses on
// a phone (web design 9).
const minTarget = 44.0

// TestPhone: on a 390 px touch phone, the round add button opens the add
// sheet with its field focused; a task added there gets a two-line row;
// tapping its title opens the task alone, full screen, with Back, which
// returns home; a swipe right completes a row; every control the phone
// layout names measures at least 44 × 44 px; and the home and the task
// screen pass axe in both themes.
func TestPhone(t *testing.T) {
	h := New(t)
	u := h.SignIn("phoner")
	today := h.Me(u).Today
	daily := h.CreateTask(u, wire.TaskCreate{Title: "Feed the cat", DueDate: &today, RRule: ptr("FREQ=DAILY"),
		RepeatMode: ptr("schedule")})
	h.Phone()
	h.Go("/")
	h.WaitVisible(Row("Feed the cat"))

	add := Button("Add a task")
	h.Click(add)
	sheet := Dialog("Add a task")
	h.WaitVisible(sheet)
	field := Field("Add a task").Within(sheet)
	h.WaitFocus(field)
	h.Type(field, "Call the bank")
	h.Click(Button("Add").Within(sheet))
	h.WaitGone(sheet)
	row := Row("Call the bank")
	h.WaitVisible(row)
	lines := strings.Split(strings.TrimSpace(h.Text(row)), "\n")
	require.Len(t, lines, 2, "a phone's row is the title over the meta line: %q", lines)
	assert.Equal(t, "Call the bank", lines[0])
	assert.Equal(t, "Personal", lines[1], "the meta line: the project, then P1–P3 and repeats when they apply")

	id := h.taskID(u, "Call the bank")
	h.Click(Link("Call the bank"))
	h.WaitURL("/task/" + id.String())
	h.WaitVisible(Button("Back"))
	assert.Zero(t, h.Count(Section("Ready")), "the task is shown alone, not over the home")
	h.Click(Button("Back"))
	h.WaitURL("/")

	// A short swipe, at a finger's pace, completes nothing: the row slides
	// back (its band goes), and then nothing has been sent.
	h.Swipe(row, 60)
	h.waitUntil("the row to slide back", func(ctx context.Context) (bool, error) {
		return chromedp.Run(ctx, chromedp.Evaluate[bool](`document.querySelector("[data-swipe-band]") === null`))
	})
	assert.Equal(t, "false", h.State(Checkbox("Complete “Call the bank”"))["checked"])
	assert.Nil(t, h.Task(u, id).CompletedAt, "a short swipe completed it")

	h.Swipe(row, 200)
	h.WaitText("Completed “Call the bank”")
	h.WaitGone(row)
	assert.NotNil(t, h.Task(u, id).CompletedAt, "the swipe completed it")

	sizes := []El{Button("Search"), Button("Account"), add, Checkbox("Complete “Feed the cat”")}
	for _, e := range sizes {
		b := h.Box(e)
		assert.GreaterOrEqual(t, b.Width, minTarget, "%s is %.0f px wide", e, b.Width)
		assert.GreaterOrEqual(t, b.Height, minTarget, "%s is %.0f px high", e, b.Height)
	}
	h.Axe("the phone's home")

	// A section's rule: one line, whose target is 44 px tall all the same,
	// over the heading's line above it and the gap below it; opened whole.
	rule := RoleMatching("button", `^Show the SQL for Today: `)
	rb := h.Box(rule)
	var target float64
	h.Eval(`(() => {
		const b = [...document.querySelectorAll("section button")].find((b) => b.textContent.startsWith("Show the SQL for Today"));
		return parseFloat(getComputedStyle(b, "::after").height);
	})()`, &target)
	assert.GreaterOrEqual(t, target, minTarget, "the rule's target is %.0f px high", target)
	for _, y := range []float64{rb.Y - 20, rb.Y + rb.Height + 4} {
		var hit bool
		h.Eval(fmt.Sprintf(`!!document.elementFromPoint(%f, %f)?.closest("button")?.textContent.startsWith("Show the SQL for Today")`,
			rb.X+rb.Width/2, y), &hit)
		assert.True(t, hit, "a tap %.0f px from the rule's line misses it", y-rb.Y)
	}
	h.Click(rule)
	h.WaitVisible(Dialog("Today"))
	h.Axe("a section's SQL, on a phone")
	h.Click(Button("Close").Within(Dialog("Today")))
	h.WaitGone(Dialog("Today"))

	h.Click(Link("Feed the cat"))
	h.WaitURL("/task/" + daily.ID.String())
	for _, e := range []El{Button("Back"), Button("Skip this one"), Button("Delete task")} {
		b := h.Box(e)
		assert.GreaterOrEqual(t, b.Width, minTarget, "%s is %.0f px wide", e, b.Width)
		assert.GreaterOrEqual(t, b.Height, minTarget, "%s is %.0f px high", e, b.Height)
	}
	h.Axe("the phone's task screen")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}
