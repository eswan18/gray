package webtest

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// The task's sheet on a phone (web/src/features/task/task-sheet.tsx): a
// modal dialog named by the task's title, over the list it was opened from,
// leaving a strip of that page in sight above it.

// sheetGap is the strip of the page the sheet leaves above itself, in CSS
// pixels (task-sheet.tsx's SHEET_GAP; no safe area in the suite's browser).
const sheetGap = 44.0

// mainText is the text main shows now, behind a sheet too, where no role
// reaches it: the page a sheet lies over is out of the accessibility tree.
func (tab *Tab) mainText() string {
	tab.t.Helper()
	var text string
	tab.Eval(`document.getElementById("main").innerText`, &text)
	return text
}

// historyLength is the tab's history's length: what a close that goes back,
// or replaces the address, leaves as it was.
func (tab *Tab) historyLength() int {
	tab.t.Helper()
	var n int
	tab.Eval(`history.length`, &n)
	return n
}

// TestPhoneTaskSheet: on a phone a task opens, at a tap on its row, as a
// sheet over the home: named by the task's title, with focus on it, the
// screen's height less a strip of the page above it, the page behind out of
// reach and where it was, Tab kept inside the sheet. It closes, back to the
// home with focus on the task's row, by each
// way: Close, a tap on the page above it, Escape, the browser's Back, a drag
// of its header down past a quarter of its height (a shorter drag springs it
// back), and a flick down, after which a tap at once acts (no fling left).
// Each close goes back, leaving no entry behind for Back to open it again.
func TestPhoneTaskSheet(t *testing.T) {
	h := New(t)
	u := h.SignIn("sheeter")
	today := h.Me(u).Today
	cat := h.CreateTask(u, wire.TaskCreate{Title: "Feed the cat", DueDate: &today, RRule: ptr("FREQ=DAILY"),
		RepeatMode: ptr("schedule")})
	plants := h.CreateTask(u, wire.TaskCreate{Title: "Water the plants", DueDate: &today})
	h.Phone()
	h.Go("/")
	h.WaitVisible(Row("Feed the cat"))
	before := h.historyLength()
	var page Box
	pageBox := `(() => { const r = document.getElementById("main").getBoundingClientRect();
		return { X: r.x, Y: r.y, Width: r.width, Height: r.height }; })()`
	h.Eval(pageBox, &page)

	sheet := Dialog("Feed the cat")
	open := func() {
		t.Helper()
		h.Click(Link("Feed the cat"))
		h.WaitURL("/task/" + cat.ID.String())
		h.WaitVisible(sheet)
		h.WaitFocus(Heading("Feed the cat").Within(sheet))
		assert.Equal(t, before+1, h.historyLength(), "opening the task adds its address to the history, once")
	}
	closed := func(how string) {
		t.Helper()
		h.WaitURL("/")
		h.WaitGone(sheet)
		h.WaitFocus(Link("Feed the cat"))
		assert.Equal(t, before+1, h.historyLength(),
			"closed by %s, the sheet went back: the task's entry is ahead, and nothing was added", how)
	}

	open()
	b := h.Box(sheet)
	assert.InDelta(t, sheetGap, b.Y, 1, "the sheet leaves a strip of the page in sight above it")
	assert.InDelta(t, phoneHeight-sheetGap, b.Height, 1, "the sheet reaches the screen's foot")
	assert.InDelta(t, phoneWidth, b.Width, 1)
	// Not a page: the home is behind it, out of reach.
	assert.Contains(t, h.mainText(), "Water the plants", "the home behind the sheet")
	assert.Zero(t, h.Count(Row("Water the plants")), "a row behind the sheet is in reach")
	assert.Zero(t, h.Count(Role("banner", "")), "the header behind the sheet is in reach")
	var inert bool
	h.Eval(`document.getElementById("main").closest("[inert]") !== null`, &inert)
	assert.True(t, inert, "the page behind the sheet is not inert")
	var under Box
	h.Eval(pageBox, &under)
	assert.Equal(t, page, under, "the page moved as the sheet opened")
	// Tab stays in the sheet, round and round.
	for i := 0; i < 12; i++ {
		h.Press("Tab")
		var in bool
		h.Eval(`document.querySelector("[role=dialog]").contains(document.activeElement)`, &in)
		require.True(t, in, "Tab %d left the sheet for %s", i+1, h.Focused())
	}

	h.Click(Button("Close").Within(sheet))
	closed("Close")

	open()
	h.TapAbove(sheet)
	closed("a tap on the page above it")

	open()
	h.Press("Escape")
	closed("Escape")

	open()
	h.Back()
	closed("the browser's Back")

	// A drag of its header: short of a quarter of its height it springs
	// back; past it, it closes.
	open()
	h.DragSheet(sheet, 80)
	h.waitUntil("the sheet to spring back to its place", func(context.Context) (bool, error) {
		return math.Abs(h.Box(sheet).Y-sheetGap) < 1, nil
	})
	assert.Equal(t, "/task/"+cat.ID.String(), h.Location(), "a short drag closed the sheet")
	h.DragSheet(sheet, 260)
	closed("a drag down")

	// Flicked away, the finger lifting still moving, and a tap at once after
	// acts: the header stops the flick's fling (use-sheet-drag.ts), as a
	// row's swipe stops its own. Past the threshold, as TestPhoneFlickThenUndo's
	// flicks are: an injected touch reaches the page some 50 ms after the one
	// before, whatever the pace asked for, and lifts as late, which reads as
	// a finger that stopped (a flick short of the threshold is
	// sheet-drag.test.ts's).
	open()
	h.FlickSheet(sheet, 260, 3000)
	h.WaitURL("/")
	h.WaitGone(sheet)
	box := Checkbox("Complete “Water the plants”")
	h.press(box, h.clickable(box))
	h.waitUntil("a tap at once after the sheet was flicked away to complete “Water the plants” (a tap the "+
		"browser swallowed as the one stopping the flick's fling leaves it open)",
		func(ctx context.Context) (bool, error) { return h.pageHas(ctx, "Completed “Water the plants”") })
	h.waitUntil("the server to hold the completion", func(context.Context) (bool, error) {
		return h.Task(u, plants.ID).CompletedAt != nil, nil
	})
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestPhoneTaskSheetOverItsList: what is behind the sheet, and history. A
// task opened at its address lies over the home, and its Close takes the
// address's place in history, so that Back does not bring it back; a reload
// keeps it open. One opened from the search lies over the search, as it
// was, through a reload too; Back returns to the search with focus on the
// task's row, and Back again goes on to the home, never to the task. One
// opened from a section's "Show all" lies over that search likewise.
func TestPhoneTaskSheetOverItsList(t *testing.T) {
	h := New(t)
	u := h.SignIn("sheetlists")
	milk := h.CreateTask(u, wire.TaskCreate{Title: "Buy oat milk"})
	h.CreateTask(u, wire.TaskCreate{Title: "Buy bread"})
	h.Phone()
	sheet := Dialog("Buy oat milk")

	// At its address: over the home.
	h.Go("/task/" + milk.ID.String())
	h.WaitVisible(sheet)
	// Undated, both are in Beyond, at the end of Coming up, closed.
	h.waitUntil("the home behind the sheet", func(context.Context) (bool, error) {
		return strings.Contains(h.mainText(), "Beyond"), nil
	})
	n := h.historyLength()
	h.Click(Button("Close").Within(sheet))
	h.WaitURL("/")
	h.WaitGone(sheet)
	assert.Equal(t, n, h.historyLength(), "the close took the task's place in history rather than adding an entry")
	h.OpenBeyond()
	h.WaitVisible(Row("Buy oat milk"))
	h.Go("/task/" + milk.ID.String())
	h.WaitVisible(sheet)
	h.Reload()
	h.WaitVisible(sheet)

	// From the search: over the search, through a reload.
	h.Go("/")
	h.Click(Button("Search"))
	field := Field("Search titles")
	h.WaitFocus(field)
	h.Type(field, "milk")
	h.WaitURL("/search?q=milk")
	h.Click(Link("Buy oat milk"))
	h.WaitURL("/task/" + milk.ID.String())
	h.WaitVisible(sheet)
	behind := h.mainText()
	assert.True(t, strings.HasPrefix(behind, "Search"), "the search is not behind the sheet: %q", behind)
	assert.NotContains(t, behind, "Buy bread", "the search behind the sheet is not as it was")
	h.Reload()
	h.WaitVisible(sheet)
	h.waitUntil("the search behind the sheet after a reload", func(context.Context) (bool, error) {
		return strings.Contains(h.mainText(), "Buy oat milk"), nil
	})
	assert.True(t, strings.HasPrefix(h.mainText(), "Search"))
	h.Back()
	h.WaitURL("/search?q=milk")
	h.WaitGone(sheet)
	assert.Equal(t, "milk", h.Value(field))
	h.WaitFocus(Link("Buy oat milk"))
	h.Back()
	h.WaitURL("/")
	h.OpenBeyond()
	h.WaitVisible(Row("Buy bread"))
	assert.Zero(t, h.Count(Role("dialog", "")), "Back after closing the sheet opened it again")

	// From a section's "Show all": over that search.
	for i := 1; i <= 50; i++ {
		h.CreateTask(u, wire.TaskCreate{Title: fmt.Sprintf("Errand %02d", i)})
	}
	h.Go("/")
	h.OpenBeyond()
	showAll := RoleMatching("link", `^Show all \d+$`).Within(Section("Coming up"))
	h.Click(showAll)
	h.WaitAt("/search", map[string]string{"where": sectionRules["Beyond"]})
	h.Click(Link("Buy oat milk"))
	h.WaitVisible(sheet)
	assert.True(t, strings.HasPrefix(h.mainText(), "Search"), "the search is not behind the sheet")
	h.Click(Button("Close").Within(sheet))
	h.WaitGone(sheet)
	h.WaitAt("/search", map[string]string{"where": sectionRules["Beyond"]})
	h.WaitFocus(Link("Buy oat milk"))
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestPhoneTaskSheetEditing: the sheet holds the whole task and its
// actions: a field's editor saves; Escape in a field's picker closes it
// and leaves the sheet open, and a day chosen in it saves; a comment is added; and the delete's question lies
// over the sheet, where Escape closes the question alone and Delete closes
// both. The question passes axe over the sheet in both themes.
func TestPhoneTaskSheetEditing(t *testing.T) {
	h := New(t)
	u := h.SignIn("sheeteditor")
	trip := h.CreateTask(u, wire.TaskCreate{Title: "Plan the trip"})
	h.Phone()
	h.Go("/")
	h.OpenBeyond()
	h.Click(Link("Plan the trip"))
	sheet := Dialog("Plan the trip")
	h.WaitVisible(sheet)

	h.Click(ValueButton("Title").Within(sheet))
	h.SetInputValue(Field("Title"), "Plan the long trip")
	h.Press("Enter")
	sheet = Dialog("Plan the long trip")
	h.WaitVisible(sheet)
	h.waitUntil("the server to hold the new title", func(context.Context) (bool, error) {
		return h.Task(u, trip.ID).Title == "Plan the long trip", nil
	})

	// Escape in a field's picker, a sheet over the task's, closes it alone.
	addDate := Button("Add a date").Within(sheet)
	h.Click(addDate)
	picker := Dialog("Due")
	h.WaitVisible(picker)
	h.Press("Escape")
	h.WaitGone(picker)
	h.WaitVisible(sheet)
	h.WaitFocus(addDate)
	assert.Equal(t, "/task/"+trip.ID.String(), h.Location())

	due := addDays(t, h.Me(u).Today, 3)
	h.Click(addDate)
	h.WaitVisible(picker)
	h.ChooseDay(due)
	h.Click(Button("Done").Within(picker))
	h.WaitGone(picker)
	h.waitUntil("the server to hold the due date", func(context.Context) (bool, error) {
		got := h.Task(u, trip.ID).DueDate
		return got != nil && *got == due, nil
	})

	comment := Field("Add a comment").Within(sheet)
	h.Type(comment, "Book the train")
	h.Click(Button("Add comment").Within(sheet))
	h.WaitText("Book the train")
	h.WaitNoText("Add a comment…Book the train")

	// The delete's question, over the sheet.
	question := Dialog("Delete this task?")
	h.Click(Button("Delete task").Within(sheet))
	h.WaitVisible(question)
	h.WaitFocus(Button("Cancel").Within(question))
	h.Axe("the delete's question over the phone's task sheet")
	h.Press("Escape")
	h.WaitGone(question)
	h.WaitVisible(sheet)
	h.WaitFocus(Button("Delete task").Within(sheet))
	h.Click(Button("Delete task").Within(sheet))
	h.Click(Button("Delete").Within(question))
	h.WaitURL("/")
	h.WaitGone(sheet)
	h.WaitText("Deleted “Plan the long trip”")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestPhoneTaskSheetUndo: the toasts lie above the sheet and in reach.
// Completing the task from the sheet's checkbox offers Undo, at the top,
// under the sheet's header and clear of it, which reopens it and leaves the
// sheet open; and a row completed just before another task's sheet opened
// has its Undo above the sheet, in reach too (Radix
// lets presses through a toast older than a modal; the app's do not). No
// row behind the sheet can be swiped.
func TestPhoneTaskSheetUndo(t *testing.T) {
	h := New(t)
	u := h.SignIn("sheetundo")
	today := h.Me(u).Today
	// The ferns first: the toast at the top lies over the first row, and
	// the letter's is tapped while it shows.
	ferns := h.CreateTask(u, wire.TaskCreate{Title: "Water the ferns", DueDate: &today})
	letter := h.CreateTask(u, wire.TaskCreate{Title: "Post the letter", DueDate: &today})
	h.Phone()
	h.Go("/")
	h.WaitVisible(Row("Water the ferns"))
	fernsAt := h.pressPoint(Row("Water the ferns"), 0.4, -1)

	h.Click(Link("Post the letter"))
	sheet := Dialog("Post the letter")
	h.WaitVisible(sheet)
	h.Click(Checkbox("Complete “Post the letter”").Within(sheet))
	h.WaitText("Completed “Post the letter”")
	h.WaitStill()
	toast := h.Box(undoToast())
	closeAt := h.Box(Button("Close").Within(sheet))
	assert.False(t, toast.overlaps(closeAt), "the toast covers the sheet's Close")
	assert.GreaterOrEqual(t, toast.Y, closeAt.Y+closeAt.Height, "the toast lies over the sheet's header")
	assert.True(t, h.onTop(undoToast()), "the toast is drawn under the sheet")
	h.Click(Button("Undo"))
	h.WaitText("Reopened “Post the letter”")
	h.waitUntil("the server to hold the reopen", func(context.Context) (bool, error) {
		return h.Task(u, letter.ID).CompletedAt == nil, nil
	})
	h.WaitVisible(sheet)
	assert.Equal(t, "/task/"+letter.ID.String(), h.Location(), "a press on the toast closed the sheet")

	// A swipe where a row lies behind the sheet completes nothing.
	h.dragFrom(fernsAt, 200, 0, swipeStepPx, swipeRest, "swipe across where “Water the ferns” lies behind the sheet")
	h.WaitVisible(sheet)
	assert.Nil(t, h.Task(u, ferns.ID).CompletedAt, "a row behind the sheet was swiped")
	h.Click(Button("Close").Within(sheet))
	h.WaitGone(sheet)

	// A toast older than the sheet.
	h.Click(Checkbox("Complete “Water the ferns”"))
	h.WaitText("Completed “Water the ferns”")
	h.Click(Link("Post the letter"))
	h.WaitVisible(sheet)
	h.Click(Button("Undo"))
	h.WaitText("Reopened “Water the ferns”")
	h.waitUntil("the server to hold the reopen", func(context.Context) (bool, error) {
		return h.Task(u, ferns.ID).CompletedAt == nil, nil
	})
	h.WaitVisible(sheet)
	assert.Equal(t, "/task/"+letter.ID.String(), h.Location(), "a press on the toast closed the sheet")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestPhoneTaskSheetKeyboard: a drag up the task scrolls it within the
// sheet, never the page behind. With the on-screen keyboard up, imitated here
// by a visual viewport 336 px shorter than the window (the suite's browser
// has no keyboard), the sheet keeps its box, the keyboard covering its
// lower part, and the comment box being typed in, with its Add comment, is
// scrolled above the keyboard; with the keyboard gone, the box is as it
// was.
func TestPhoneTaskSheetKeyboard(t *testing.T) {
	h := New(t)
	u := h.SignIn("sheetkeys")
	task := h.CreateTask(u, wire.TaskCreate{Title: "Fix the shed door",
		Description: ptr(strings.Repeat("A long note.\n", 12))})
	h.Phone()
	h.Go("/task/" + task.ID.String())
	sheet := Dialog("Fix the shed door")
	h.WaitVisible(sheet)
	box := h.Box(sheet)
	assert.InDelta(t, sheetGap, box.Y, 1, "the sheet does not start below the strip")
	assert.InDelta(t, phoneHeight, box.Y+box.Height, 1, "the sheet does not reach the screen's foot")
	// A drag up the task scrolls the task, in the sheet, never the page.
	h.DragVertically(Heading("Fix the shed door").Within(sheet), -200)
	h.waitUntil("the task to scroll in the sheet", func(ctx context.Context) (bool, error) {
		var top float64
		h.Eval(`document.querySelector("[role=dialog] [data-sheet-body]").scrollTop`, &top)
		return top > 100, nil
	})
	var y float64
	h.Eval(`window.scrollY`, &y)
	assert.Zero(t, y, "the page behind the sheet scrolled")
	comment := Field("Add a comment").Within(sheet)
	h.Click(comment)
	h.WaitFocus(comment)
	const visible = phoneHeight - 336
	keyboard(h.Tab, visible)
	h.waitUntil("the comment box to be scrolled above the keyboard", func(context.Context) (bool, error) {
		eb := h.Box(Button("Add comment").Within(sheet))
		return eb.Y+eb.Height <= visible, nil
	})
	assert.Equal(t, box, h.Box(sheet), "the sheet's box moved with the keyboard up")
	for _, e := range []El{comment, Button("Add comment").Within(sheet)} {
		eb := h.Box(e)
		assert.LessOrEqual(t, eb.Y+eb.Height, float64(visible), "%s is under the keyboard", e)
		assert.GreaterOrEqual(t, eb.Y, box.Y, "%s is above the sheet's top", e)
	}
	keyboard(h.Tab, 0)
	h.WaitStill()
	assert.Equal(t, box, h.Box(sheet), "the sheet's box moved as the keyboard went")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// keyboard imitates the on-screen keyboard: the visual viewport visible px
// tall, as a phone's is above its keyboard, and tells the page so; 0 puts
// the browser's own back.
func keyboard(tab *Tab, visible int) {
	tab.t.Helper()
	js := `(() => {
		const vv = window.visualViewport;
		if (%d === 0) delete vv.height;
		else Object.defineProperty(vv, "height", { configurable: true, get: () => %d });
		vv.dispatchEvent(new Event("resize"));
		return true;
	})()`
	tab.Eval(fmt.Sprintf(js, visible, visible), nil)
}
