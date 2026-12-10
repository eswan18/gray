package webtest

import (
	"context"
	"fmt"
	"regexp"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// A task row's menu of quick actions (web/src/features/row-menu): on desktop
// the row's ⋮, a right-click and the keyboard's ".", Shift+F10 and the menu
// key; on a phone a finger held on the row, which opens a sheet. Each action
// goes through the panel's own machinery, and lands in the database.

// More is a row's ⋮, named for its task.
func More(title string) El { return Button("More actions for “" + title + "”") }

// RowMenu is the menu of the task titled title.
func RowMenu(title string) El { return Menu("Actions for “" + title + "”") }

// Radio and Check are a submenu's choices.
func Radio(name string) El { return Role("menuitemradio", name) }
func Check(name string) El { return Role("menuitemcheckbox", name) }

// longPress is how long LongPress holds a finger: past the app's 500 ms
// (swipe.ts's LONG_PRESS_MS) by a margin for a slow runner's timers.
const longPress = time.Second

// opacity is e's computed opacity, once still.
func (tab *Tab) opacity(e El) string {
	tab.t.Helper()
	tab.WaitStill()
	return tab.Style(e, "opacity")
}

// lastContextMenu says whether the page's last contextmenu event had its
// default prevented (the app opened its own menu) or not (the browser's
// would open), as a listener on the window, after every other, saw it.
func (tab *Tab) watchContextMenus() {
	tab.t.Helper()
	tab.Eval(`window.addEventListener("contextmenu", (e) => { window.__contextMenu = e.defaultPrevented ? "the app's" : "the browser's"; }), true`, nil)
}

func (tab *Tab) lastContextMenu() string {
	tab.t.Helper()
	var s string
	tab.Eval(`window.__contextMenu || "none"`, &s)
	return s
}

// TestTheRowMenuByItsButton: a row's ⋮ is in the accessibility tree and
// the tab order all along, drawn only while its row is hovered or holds
// focus, taking its room either way, so that showing it moves nothing; a
// click opens the row's menu under it, which axe finds nothing in, in
// either theme, with each submenu open too; Escape closes it, focus back
// on the ⋮; and one menu is open at a time.
func TestTheRowMenuByItsButton(t *testing.T) {
	h := New(t)
	u := h.SignIn("dotter")
	today := h.Me(u).Today
	h.CreateTask(u, wire.TaskCreate{Title: "Pay rent", DueDate: &today})
	h.CreateTask(u, wire.TaskCreate{Title: "Water plants"})
	h.Go("/")
	h.WaitVisible(Row("Pay rent"))
	// Undated, Water plants is in Beyond, closed.
	h.OpenBeyond()
	h.WaitVisible(Row("Water plants"))
	h.WaitSettled()

	more := More("Pay rent")
	h.WaitVisible(more)
	box := h.Box(more)
	assert.GreaterOrEqual(t, box.Width, 24.0, "the ⋮'s target width")
	assert.GreaterOrEqual(t, box.Height, 24.0, "the ⋮'s target height")
	assert.Equal(t, "0", h.opacity(more), "the ⋮ is not drawn until the row is hovered")
	due := h.Box(Row("Pay rent"))
	var cells string
	h.Eval(`JSON.stringify([...document.querySelectorAll("[data-row-line] > *")].map((e) => e.getBoundingClientRect().x))`, &cells)
	h.Hover(Link("Pay rent"))
	assert.Equal(t, "1", h.opacity(more), "hovered, the row shows its ⋮")
	var after string
	h.Eval(`JSON.stringify([...document.querySelectorAll("[data-row-line] > *")].map((e) => e.getBoundingClientRect().x))`, &after)
	assert.Equal(t, cells, after, "showing the ⋮ moved something in the rows")
	assert.Equal(t, due, h.Box(Row("Pay rent")), "showing the ⋮ moved the row")

	h.Click(more)
	menu := RowMenu("Pay rent")
	h.WaitVisible(menu)
	assert.Equal(t, "true", h.State(more)["expanded"])
	m, b := h.Box(menu), h.Box(more)
	assert.GreaterOrEqual(t, m.Y, b.Y+b.Height-1, "the menu hangs under the ⋮")
	assert.InDelta(t, b.X+b.Width, m.X+m.Width, 1, "the menu's end lines up with the ⋮'s")
	for _, name := range []string{"Open", "Complete", "Delete…"} {
		h.WaitVisible(MenuItem(name).Within(menu))
	}
	h.Axe("a row's menu")
	h.Press("Escape")
	h.WaitGone(menu)
	h.WaitFocus(more)
	assert.Equal(t, "false", h.State(more)["expanded"])

	// Each submenu, opened by the pointer from a menu of its own: a pointer
	// that leaves one submenu's item for another's is taken, for a moment,
	// for one on its way into the open submenu, as a person's diagonal is.
	for _, sub := range []struct {
		item   string
		choice El
	}{
		{"Due", RoleMatching("menuitemradio", `^Today\b`)},
		{"Priority", Radio("P1")},
		{"Project", Radio("Personal")},
		{"Labels", MenuItem("This project has no labels yet.")},
	} {
		h.Click(more)
		h.WaitVisible(menu)
		h.Hover(MenuItem(sub.item).Within(menu))
		h.WaitVisible(sub.choice)
		h.Axe("a row's menu, its " + sub.item + " open")
		h.Press("Escape")
		h.WaitGone(menu)
	}

	// One menu at a time: a right-click on another row, beside the open
	// menu, closes it and opens that row's.
	h.Click(more)
	h.WaitVisible(menu)
	h.RightClick(Row("Water plants"), 0.1)
	h.WaitVisible(RowMenu("Water plants"))
	h.WaitGone(menu)
	assert.Equal(t, 1, h.Count(Role("menu", "")), "one menu at a time")
	h.Press("Escape")
	h.WaitFocus(Link("Water plants"))
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestTheRowMenuButtonOnATouchScreen: on a touch screen at a desktop's
// width (a tablet; a laptop used by a finger), which cannot hover, a row's
// ⋮ is drawn all along, and a tap on it opens the row's menu. The suite's
// desktop tabs are a mouse's on every machine (browserFlags), and a phone's
// or a touch screen's a finger's.
func TestTheRowMenuButtonOnATouchScreen(t *testing.T) {
	h := New(t)
	u := h.SignIn("tapper")
	h.CreateTask(u, wire.TaskCreate{Title: "Pay rent"})
	h.Go("/")
	h.OpenBeyond()
	h.WaitVisible(Row("Pay rent"))
	require.Equal(t, "hover fine / hover fine", h.Pointer(), "a desktop tab is a mouse's")
	h.TouchScreen()
	h.Go("/")
	h.OpenBeyond()
	h.WaitVisible(Row("Pay rent"))
	h.WaitSettled()
	require.Equal(t, "none coarse / none coarse", h.Pointer(), "a touch screen is a finger's")
	more := More("Pay rent")
	assert.Equal(t, "1", h.opacity(more), "on a touch screen the ⋮ is drawn before anything hovers")
	h.Click(more)
	h.WaitVisible(RowMenu("Pay rent"))
	h.Axe("a row's menu, on a touch screen")
	h.Press("Escape")
	h.WaitGone(RowMenu("Pay rent"))

	// A phone's tab is a finger's too.
	phone := h.NewTab()
	phone.SignIn("tapper-phone")
	phone.Phone()
	phone.Go("/")
	phone.WaitSettled()
	assert.Equal(t, "none coarse / none coarse", phone.Pointer(), "a phone's tab is a finger's")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestTheRowMenuByRightClick: a right-click anywhere on a row opens its
// menu at the pointer, in place of the browser's; with Shift held, or over
// text selected in the row, the browser's own opens, and no menu of the
// app's; Escape gives focus to the row's title.
func TestTheRowMenuByRightClick(t *testing.T) {
	h := New(t)
	u := h.SignIn("clicker")
	h.CreateTask(u, wire.TaskCreate{Title: "Pay rent"})
	h.Go("/")
	h.OpenBeyond()
	h.WaitVisible(Row("Pay rent"))
	h.WaitSettled()
	h.watchContextMenus()

	at := h.RightClick(Row("Pay rent"), 0.3)
	menu := RowMenu("Pay rent")
	h.WaitVisible(menu)
	assert.Equal(t, "the app's", h.lastContextMenu())
	m := h.Box(menu)
	assert.InDelta(t, at[0], m.X, 2, "the menu's corner is at the pointer")
	assert.InDelta(t, at[1], m.Y, 4, "the menu's top is at the pointer")
	h.Press("Escape")
	h.WaitGone(menu)
	h.WaitFocus(Link("Pay rent"))

	h.RightClick(Row("Pay rent"), 0.3, chromedp.ModifierShift)
	assert.Equal(t, "the browser's", h.lastContextMenu(), "Shift and a right-click are the browser's")
	assert.Zero(t, h.Count(Role("menu", "")), "Shift and a right-click opened the app's menu")

	h.Eval(`(() => { const r = document.createRange(); r.selectNodeContents(document.querySelector("li[id^='row-'] a"));
		getSelection().removeAllRanges(); getSelection().addRange(r); })()`, nil)
	h.RightClick(Link("Pay rent"), 0.3)
	assert.Equal(t, "the browser's", h.lastContextMenu(), "a right-click on selected text is the browser's")
	assert.Zero(t, h.Count(Role("menu", "")))
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestTheRowMenuByKeys: "." opens the selected row's menu, on its first
// item, the arrows moving through it; the row keys do nothing while it is
// open; Escape gives focus back to the row's title. Shift+F10 opens the
// focused row's, and the "Keyboard shortcuts" list names both, and Shift
// for the browser's own menu.
func TestTheRowMenuByKeys(t *testing.T) {
	h := New(t)
	u := h.SignIn("keyer")
	h.CreateTask(u, wire.TaskCreate{Title: "Alpha"})
	beta := h.CreateTask(u, wire.TaskCreate{Title: "Beta"})
	h.Go("/")
	h.OpenBeyond()
	h.WaitVisible(Row("Beta"))
	h.WaitSettled()

	h.Press("j")
	h.WaitFocus(Link("Alpha"))
	h.Press(".")
	menu := RowMenu("Alpha")
	h.WaitVisible(menu)
	h.WaitFocus(MenuItem("Open").Within(menu))
	h.Press("ArrowDown")
	h.WaitFocus(MenuItem("Complete").Within(menu))
	for _, k := range []string{"j", "x", "n"} {
		h.Press(k)
	}
	h.WaitVisible(menu)
	assert.Nil(t, h.Task(u, beta.ID).CompletedAt, "x completed nothing")
	h.Press("Escape")
	h.WaitGone(menu)
	h.WaitFocus(Link("Alpha"))

	h.Focus(Checkbox("Complete “Beta”"))
	h.Press("F10", chromedp.ModifierShift)
	h.WaitVisible(RowMenu("Beta"))
	h.WaitFocus(MenuItem("Open").Within(RowMenu("Beta")))
	h.Press("Escape")
	h.WaitFocus(Checkbox("Complete “Beta”"))

	h.Press("?")
	shortcuts := Dialog("Keyboard shortcuts")
	h.WaitVisible(shortcuts)
	h.WaitText("Show the actions of the focused or selected task")
	h.WaitText("hold Shift as you right-click for the browser’s own menu")
	h.Press("Escape")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestTheRowMenuActions: each of the menu's items, end to end, in the
// database: Complete, with Undo; Skip this one; Priority; Project, asking
// first for a task with labels; Labels, toggled with the menu open; Due,
// by a quick date and by the panel's own editor; Open; and Delete…, asked
// first.
func TestTheRowMenuActions(t *testing.T) {
	h := New(t)
	u := h.SignIn("menuist")
	me := h.Me(u)
	today := me.Today
	work := h.CreateProject(u, "Work")
	urgent := h.CreateLabel(u, me.PersonalProjectID, "urgent")
	rent := h.CreateTask(u, wire.TaskCreate{Title: "Pay rent", DueDate: &today})
	garden := h.CreateTask(u, wire.TaskCreate{Title: "Water the garden", DueDate: &today,
		RRule: ptr("FREQ=WEEKLY"), RepeatMode: ptr("schedule")})
	files := h.CreateTask(u, wire.TaskCreate{Title: "File taxes", LabelIDs: []uuid.UUID{urgent.ID}})
	h.Go("/")
	h.WaitVisible(Row("Pay rent"))
	// Undated, File taxes is in Beyond, closed.
	h.OpenBeyond()
	h.WaitVisible(Row("File taxes"))
	h.WaitSettled()

	open := func(title string) El {
		t.Helper()
		h.Hover(Link(title))
		h.Click(More(title))
		menu := RowMenu(title)
		h.WaitVisible(menu)
		return menu
	}

	// Complete, and Undo.
	h.Click(MenuItem("Complete").Within(open("Pay rent")))
	h.WaitText("Completed “Pay rent”")
	h.Click(Button("Undo"))
	h.WaitText("Reopened “Pay rent”")
	h.WaitAPIIdle()
	assert.Nil(t, h.Task(u, rent.ID).CompletedAt, "Undo reopened it")

	// Skip this one, a repeating task's only.
	h.Click(MenuItem("Skip this one").Within(open("Water the garden")))
	next := addDays(t, today, 7)
	h.WaitText(skippedToast(today, next, today))
	h.WaitAPIIdle()
	assert.Equal(t, next.String(), h.Task(u, garden.ID).DueDate.String())

	// Priority, by the pointer through the submenu.
	menu := open("Pay rent")
	h.Hover(MenuItem("Priority").Within(menu))
	h.Click(Radio("P1"))
	h.WaitGone(menu)
	h.WaitAPIIdle()
	assert.Equal(t, 1, h.Task(u, rent.ID).Priority)

	// Labels, toggled with the menu open.
	menu = open("Pay rent")
	h.Hover(MenuItem("Labels").Within(menu))
	h.Click(Check("urgent"))
	h.WaitState(Check("urgent"), "checked", "true")
	h.WaitVisible(menu)
	h.WaitAPIIdle()
	assert.Equal(t, []string{"urgent"}, h.Task(u, rent.ID).Labels)
	h.Press("Escape")
	h.WaitGone(menu)

	// Project: a task with labels is asked about first.
	menu = open("File taxes")
	h.Hover(MenuItem("Project").Within(menu))
	h.Click(Radio("Work"))
	ask := Dialog("Move to Work?")
	h.WaitVisible(ask)
	h.WaitFocus(Button("Cancel").Within(ask))
	h.Click(Button("Move").Within(ask))
	h.WaitText("Moved to Work")
	h.WaitAPIIdle()
	moved := h.Task(u, files.ID)
	assert.Equal(t, work.ID, moved.ProjectID)
	assert.Empty(t, moved.Labels, "the move took the labels off")

	// A quick date saves directly from the submenu.
	menu = open("Pay rent")
	h.Hover(MenuItem("Due").Within(menu))
	quickDates := Role("group", "Due")
	h.WaitState(RoleMatching("menuitemradio", `^Today\b`).Within(quickDates), "checked", "true")
	h.Click(RoleMatching("menuitemradio", `^Tomorrow\b`).Within(quickDates))
	h.WaitGone(menu)
	due := Dialog("Due date of “Pay rent”")
	h.WaitGone(due)
	tomorrow := addDays(t, today, 1)
	h.waitUntil("the server to hold tomorrow", func(context.Context) (bool, error) {
		d := h.Task(u, rent.ID).DueDate
		return d != nil && *d == tomorrow, nil
	})
	// More… opens the full picker on the newly selected day.
	// Due tomorrow, the task is in Coming up's day, closed.
	h.Click(RoleMatching("button", `^`+regexp.QuoteMeta(dayLabel(tomorrow))+`\b`).Within(Section("Coming up")))
	h.Hover(MenuItem("Due").Within(open("Pay rent")))
	h.Click(MenuItem("More…"))
	h.WaitVisible(due)
	h.WaitFocus(Day(tomorrow).Within(due))
	h.Axe("the full Due picker from a row's menu")
	later := addDays(t, today, 9)
	h.ChooseDay(later)
	h.waitUntil("the server to hold the day chosen", func(context.Context) (bool, error) {
		d := h.Task(u, rent.ID).DueDate
		return d != nil && *d == later, nil
	})
	h.Click(Button("Done").Within(due))
	h.WaitGone(due)
	h.WaitAPIIdle()
	assert.Equal(t, later.String(), h.Task(u, rent.ID).DueDate.String())
	// Due in nine days, it is in Beyond, which stayed open.
	h.WaitVisible(Row("Pay rent").Within(Section("Coming up")))
	assert.Equal(t, "true", h.State(Beyond)["expanded"], "Beyond stays open as the home is read again")

	// Open, as the title does.
	h.Click(MenuItem("Open").Within(open("Pay rent")))
	h.WaitURL("/task/" + rent.ID.String())
	h.WaitVisible(Panel("Pay rent"))
	h.Press("Escape")
	h.WaitURL("/")

	// Delete…, asked first.
	h.Click(MenuItem("Delete…").Within(open("Pay rent")))
	del := Dialog("Delete this task?")
	h.WaitVisible(del)
	h.Click(Button("Delete").Within(del))
	h.WaitText("Deleted “Pay rent”")
	h.WaitGone(Row("Pay rent"))
	h.WaitAPIIdle()
	_, err := h.Ops.GetTask(context.Background(), u.ID, rent.ID.String())
	require.Error(t, err, "the task was deleted")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestTheRowMenuOnAPhone: a phone's rows have no ⋮; a finger held on a row
// opens its actions in a sheet, whose every target is 44 px at least, and
// which axe finds nothing in; the lift opens nothing; a swipe is still a
// swipe, and a vertical drag still scrolls, neither opening the sheet; the
// sheet's choices are sent; Escape closes it.
func TestTheRowMenuOnAPhone(t *testing.T) {
	h := New(t)
	u := h.SignIn("holder")
	today := h.Me(u).Today
	rent := h.CreateTask(u, wire.TaskCreate{Title: "Pay rent", DueDate: &today})
	h.CreateTask(u, wire.TaskCreate{Title: "Water plants", DueDate: &today})
	h.Phone()
	h.Go("/")
	h.WaitVisible(Row("Pay rent"))
	h.WaitSettled()
	assert.Zero(t, h.Count(RoleMatching("button", `^More actions`)), "a phone's rows have no ⋮")

	h.LongPress(Row("Pay rent"), longPress)
	sheet := Dialog("Actions for “Pay rent”")
	h.WaitVisible(sheet)
	assert.Equal(t, "/", h.Location(), "the lift opened the task")
	for _, name := range []string{"Open", "Complete", "Due", "P1", "None", "Project", "Labels", "Delete…", "Close"} {
		b := h.Box(Button(name).Within(sheet))
		assert.GreaterOrEqual(t, b.Height, minTarget, "%s is %.0f px high", name, b.Height)
		assert.GreaterOrEqual(t, b.Width, minTarget, "%s is %.0f px wide", name, b.Width)
	}
	h.Axe("a row's actions, on a phone")
	h.Click(Button("P2").Within(sheet))
	h.WaitGone(sheet)
	h.WaitAPIIdle()
	assert.Equal(t, 2, h.Task(u, rent.ID).Priority)

	h.WaitFocus(Link("Pay rent"))

	// A swipe completes; it opens nothing.
	h.Swipe(Row("Water plants"), 200)
	h.WaitText("Completed “Water plants”")
	assert.Zero(t, h.Count(Role("dialog", "")), "a swipe opened a sheet")

	h.LongPress(Row("Pay rent"), longPress)
	h.WaitVisible(sheet)
	h.Click(Button("Labels").Within(sheet))
	h.WaitText("This project has no labels yet.")
	h.Click(Button("Close").Within(sheet))
	h.WaitGone(sheet)
	h.WaitFocus(Link("Pay rent"))

	h.LongPress(Row("Pay rent"), longPress)
	h.Click(Button("Due").Within(sheet))
	dates := Role("group", "Due").Within(sheet)
	h.WaitState(RoleMatching("button", `^Today\b`).Within(dates), "pressed", "true")
	h.Axe("a row's due date choices, on a phone")
	h.Click(RoleMatching("button", `^In a week\b`).Within(dates))
	h.WaitGone(sheet)
	nextWeek := addDays(t, today, 7)
	h.waitUntil("the server to hold the day a week from today", func(context.Context) (bool, error) {
		d := h.Task(u, rent.ID).DueDate
		return d != nil && *d == nextWeek, nil
	})
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestTheRowMenuIsNotAScroll: on a phone, a finger drawn up the page from
// a row, slower than a long press, scrolls the page and opens nothing:
// its first moves leave the slop, and the touch is the browser's.
func TestTheRowMenuIsNotAScroll(t *testing.T) {
	h := New(t)
	u := h.SignIn("slowscroller")
	today := h.Me(u).Today
	const n = 30
	for i := 1; i <= n; i++ {
		h.CreateTask(u, wire.TaskCreate{Title: fmt.Sprintf("Errand %02d", i), DueDate: &today})
	}
	h.Phone()
	h.Go("/")
	h.WaitVisible(Row("Errand 01"))
	var from El
	for i := 1; i <= n && from.desc == ""; i++ {
		row := Row(fmt.Sprintf("Errand %02d", i))
		if b := h.Box(row); b.Y > phoneHeight/2 && b.Y+b.Height < phoneHeight-100 {
			from = row
		}
	}
	require.NotEmpty(t, from.desc, "no row in the screen's lower half")
	// 200 px at a finger's pace takes 800 ms, longer than a long press.
	h.DragVertically(from, -200)
	h.waitUntil("the page to scroll by the finger's 200 px, less the browser's slop", func(ctx context.Context) (bool, error) {
		y, err := chromedp.Run(ctx, chromedp.Evaluate[float64](`window.scrollY`))
		return y >= 150, err
	})
	assert.Zero(t, h.Count(Role("dialog", "")), "a scroll opened a row's actions")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestTheRowMenuInTheSearch: a search's results are rows with the same
// menu, opened by a right-click, and its changes land.
func TestTheRowMenuInTheSearch(t *testing.T) {
	h := New(t)
	u := h.SignIn("searchmenu")
	rent := h.CreateTask(u, wire.TaskCreate{Title: "Pay rent"})
	h.CreateTask(u, wire.TaskCreate{Title: "Pay the gas bill"})
	h.Go("/search?q=pay")
	h.WaitVisible(Row("Pay rent"))
	h.WaitSettled()
	h.RightClick(Row("Pay rent"), 0.3)
	menu := RowMenu("Pay rent")
	h.WaitVisible(menu)
	h.Hover(MenuItem("Priority").Within(menu))
	h.Click(Radio("P3"))
	h.WaitGone(menu)
	h.WaitAPIIdle()
	assert.Equal(t, 3, h.Task(u, rent.ID).Priority)
	h.WaitFocus(Link("Pay rent"))
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}
