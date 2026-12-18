package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/google/uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// minTarget is the least width and height of a control a finger presses on
// a phone.
const minTarget = 44.0

// TestPhone: on a 390 px touch phone, the round add button opens the add
// sheet with its field focused; a task added there gets a two-line row;
// tapping its title opens the task in a sheet over the home, whose Close
// returns to it; a swipe right completes a row; every control the phone
// layout names measures at least 44 × 44 px; and the home and the task's
// sheet pass axe in both themes. The sheet's own flows are sheet_test.go's.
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
	// Undated, it is in Beyond, closed until opened.
	h.OpenBeyond()
	row := Row("Call the bank")
	h.WaitVisible(row)
	lines := strings.Split(strings.TrimSpace(h.Text(row)), "\n")
	require.Len(t, lines, 2, "a phone's row is the title over the meta line: %q", lines)
	assert.Equal(t, "Call the bank", lines[0])
	assert.Equal(t, "Personal", lines[1], "the meta line: the project, then P1–P3 and repeats when they apply")

	id := h.taskID(u, "Call the bank")
	h.Click(Link("Call the bank"))
	h.WaitURL("/task/" + id.String())
	taskSheet := Dialog("Call the bank")
	h.WaitVisible(taskSheet)
	assert.Zero(t, h.Count(Section("Coming up")), "the home is in reach behind the task's sheet")
	h.Click(Button("Close").Within(taskSheet))
	h.WaitURL("/")
	h.WaitGone(taskSheet)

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
	// The row goes long before its toast, which would cover what is
	// measured next: the window is let close.
	h.WaitGone(Button("Undo"))

	sizes := []El{Button("Search"), Button("Account"), add, Checkbox("Complete “Feed the cat”")}
	for _, e := range sizes {
		b := h.Box(e)
		assert.GreaterOrEqual(t, b.Width, minTarget, "%s is %.0f px wide", e, b.Width)
		assert.GreaterOrEqual(t, b.Height, minTarget, "%s is %.0f px high", e, b.Height)
	}
	h.Axe("the phone's home")

	// A section's query: an icon on its heading's line, whose target is
	// 44 × 44 px all the same, every edge of it the icon's; opened whole.
	query := RoleMatching("button", `^Show the query for Today: `)
	q := h.queryLine(query)
	assert.GreaterOrEqual(t, q.Target.Width, minTarget, "the query's target is %.0f px wide", q.Target.Width)
	assert.GreaterOrEqual(t, q.Target.Height, minTarget, "the query's target is %.0f px high", q.Target.Height)
	assert.True(t, q.Edges, "a tap at an edge of the query's target misses it")
	h.Click(query)
	h.WaitVisible(Dialog("Today"))
	h.Axe("a section's query, on a phone")
	h.Click(Button("Close").Within(Dialog("Today")))
	h.WaitGone(Dialog("Today"))

	h.Click(Link("Feed the cat"))
	h.WaitURL("/task/" + daily.ID.String())
	taskSheet = Dialog("Feed the cat")
	h.WaitVisible(taskSheet)
	for _, e := range []El{Button("Close"), Button("Skip this one"), Button("Delete task")} {
		b := h.Box(e.Within(taskSheet))
		assert.GreaterOrEqual(t, b.Width, minTarget, "%s is %.0f px wide", e, b.Width)
		assert.GreaterOrEqual(t, b.Height, minTarget, "%s is %.0f px high", e, b.Height)
	}
	h.WaitVisible(Heading("Comments").Within(taskSheet))
	h.Axe("the phone's task sheet")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestPhoneFlickThenUndo: a row flicked away (a brisk swipe, the finger still
// moving as it lifts) is completed, and the toast's Undo, tapped at once or
// a person's 200 ms after the lift, reopens it, at a quick flick's speed and
// a fast one's; and a tap at once after a toast is flicked away acts too. A
// flick's lift leaves Chrome a fling, which the row's touch-action (pan-y)
// or the toast's (none) keeps from scrolling anything, so the page sees
// nothing of it; Chrome on Linux (and on Android and ChromeOS, which share
// its input code) swallows a tap that lands while a fling runs, as the one
// that stops it: the tap's pointer events reach the page, its click never
// comes. Before the row and the toast stopped the fling themselves (they
// prevent the default of the touch's moves: use-swipe.ts once the gesture
// is decided sideways, ui/toast.tsx always), such taps were lost on Linux.
// Chrome on macOS never swallows such a tap, so there this flow passes
// with or without the fix: CI's Web end to end job, on Linux, is what it
// guards.
func TestPhoneFlickThenUndo(t *testing.T) {
	h := New(t)
	u := h.SignIn("flicker")
	today := h.Me(u).Today
	trials := []struct {
		speed float64       // CSS px a second
		after time.Duration // from the lift to the tap: 0, at once
	}{{750, 0}, {750, 200 * time.Millisecond}, {1500, 0}, {1500, 200 * time.Millisecond}}
	ids := make([]uuid.UUID, len(trials))
	for i := range trials {
		ids[i] = h.CreateTask(u, wire.TaskCreate{Title: fmt.Sprintf("Flick %d", i+1), DueDate: &today}).ID
	}
	h.Phone()
	h.Go("/")
	for i, tr := range trials {
		title := fmt.Sprintf("Flick %d", i+1)
		// Past the threshold of any row on a phone (35% of 390 px), so that
		// a slow runner, whose flick is slower, still completes it.
		h.Flick(Row(title), 180, tr.speed)
		lifted := time.Now()
		h.WaitText("Completed “" + title + "”")
		// Found before the pause, so that the tap lands when the pause ends.
		undo := Button("Undo")
		at := h.clickable(undo)
		if wait := tr.after - time.Since(lifted); wait > 0 {
			// A person's pause before the tap, not a wait for anything.
			h.do("pause before the tap", chromedp.Sleep(wait))
		}
		h.press(undo, at)
		tapped := time.Since(lifted).Round(time.Millisecond)
		h.waitUntil(fmt.Sprintf("Undo, tapped %v after a flick at %.0f px/s, to reopen %q (a tap the browser "+
			"swallowed as the one stopping the flick's fling leaves it completed)", tapped, tr.speed, title),
			func(ctx context.Context) (bool, error) { return h.pageHas(ctx, "Reopened “"+title+"”") })
		assert.Nil(t, h.Task(u, ids[i]).CompletedAt, "undo reopened %q", title)
	}

	// A toast flicked away to dismiss it (Radix's swipe), and a tap at once
	// on another row's checkbox. The last row goes when its toast does, so
	// the tap is on the first, which stays where it is.
	h.Click(Checkbox("Complete “Flick 4”"))
	h.WaitText("Completed “Flick 4”")
	undo := Button("Undo")
	toast := El{roles: []string{"listitem"}, has: &undo, innermost: true, desc: "the toast offering Undo"}
	h.Flick(toast, 150, 1500)
	first := Checkbox("Complete “Flick 1”")
	at := h.clickable(first)
	h.press(first, at)
	h.waitUntil("a tap at once after a toast was flicked away to complete “Flick 1” (a tap the browser "+
		"swallowed as the one stopping the flick's fling leaves it open)",
		func(ctx context.Context) (bool, error) { return h.pageHas(ctx, "Completed “Flick 1”") })
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestPhoneScrollFromARow: a finger drawn up the page from a row scrolls the
// page, as it would from anywhere else, and completes nothing. The row hears
// every touch's moves, to stop the fling of a sideways one (use-swipe.ts),
// and must never prevent a vertical one's: the scroll is the browser's.
func TestPhoneScrollFromARow(t *testing.T) {
	h := New(t)
	u := h.SignIn("scroller")
	today := h.Me(u).Today
	const n = 30
	for i := 1; i <= n; i++ {
		h.CreateTask(u, wire.TaskCreate{Title: fmt.Sprintf("Errand %02d", i), DueDate: &today})
	}
	h.Phone()
	h.Go("/")
	h.WaitVisible(Row("Errand 01"))
	// A row in the screen's lower half, so that the finger has room to go up.
	var from El
	for i := 1; i <= n && from.desc == ""; i++ {
		row := Row(fmt.Sprintf("Errand %02d", i))
		if b := h.Box(row); b.Y > phoneHeight/2 && b.Y+b.Height < phoneHeight-100 {
			from = row
		}
	}
	require.NotEmpty(t, from.desc, "no row in the screen's lower half")
	h.DragVertically(from, -200)
	h.waitUntil("the page to scroll by the finger's 200 px, less the browser's slop", func(ctx context.Context) (bool, error) {
		y, err := chromedp.Run(ctx, chromedp.Evaluate[float64](`window.scrollY`))
		return y >= 150, err
	})
	var shown string
	h.Eval(`document.body.innerText`, &shown)
	assert.NotContains(t, shown, "Completed “", "the scroll completed a row")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// Pull from a swipeable row to see a task created by another client.
func TestPhonePullToRefresh(t *testing.T) {
	h := New(t)
	u := h.SignIn("pullrefresh")
	today := h.Me(u).Today
	h.CreateTask(u, wire.TaskCreate{Title: "Read mail", DueDate: &today})
	h.Phone()
	h.Go("/")
	row := Row("Read mail")
	h.WaitVisible(row)
	h.CreateTask(u, wire.TaskCreate{Title: "Call back", DueDate: &today})
	assert.Zero(t, h.Count(Row("Call back")))
	h.DragVertically(row, 120)
	h.WaitVisible(Row("Call back"))
	h.WaitVisible(row)
	h.RequireCleanConsole()
}
