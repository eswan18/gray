package webtest

import (
	"context"
	"fmt"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// The task's panel on desktop (web design 6, "Open"; web/src/features/task/
// task-panel.tsx) and history: it closes as the phone's sheet does
// (sheet_test.go), by the one close of both (task-route.tsx), going back to
// the list it was opened from, or, where the app started at the task,
// putting the home in its place.

// TestTheTaskPanelGoesBack: a task opened from the home's row closes back
// to the home, with focus on the task's row, by each way: Close, Escape in
// the panel, Escape on the page beside it, and the browser's Back. Each
// close goes back, leaving no entry behind for Back to open it again:
// Forward opens it again, and Back from the home goes on to the page before
// it. Another task opened from its row while one is open takes the open
// one's place in history: one Close returns to the home, and Forward opens
// the task last open.
func TestTheTaskPanelGoesBack(t *testing.T) {
	h := New(t)
	u := h.SignIn("paneller")
	cat := h.CreateTask(u, wire.TaskCreate{Title: "Feed the cat"})
	plants := h.CreateTask(u, wire.TaskCreate{Title: "Water the plants"})
	// The home reached from the search, in the app: Back from the home goes
	// to the search, an entry of the app's own.
	h.Go("/search")
	h.WaitVisible(Field("Search titles"))
	h.Click(Link("Gray"))
	h.WaitURL("/")
	// Undated, the tasks are in Beyond, at the end of Coming up, opened
	// (which adds nothing to the history).
	h.OpenBeyond()
	h.WaitVisible(Row("Feed the cat"))
	before := h.historyLength()

	panel := Panel("Feed the cat")
	open := func() {
		t.Helper()
		h.Click(Link("Feed the cat"))
		h.WaitURL("/task/" + cat.ID.String())
		h.WaitVisible(panel)
		h.WaitFocus(Heading("Feed the cat").Within(panel))
		assert.Equal(t, before+1, h.historyLength(), "opening the task adds its address to the history, once")
	}
	closed := func(how string, focus El) {
		t.Helper()
		h.WaitURL("/")
		h.WaitGone(panel)
		h.WaitFocus(focus)
		assert.Equal(t, before+1, h.historyLength(),
			"closed by %s, the panel went back: the task's entry is ahead, and nothing was added", how)
	}

	open()
	h.Click(Button("Close").Within(panel))
	closed("Close", Link("Feed the cat"))

	open()
	h.Press("Escape")
	closed("Escape in the panel", Link("Feed the cat"))

	// The page's Escape (the shell's key), from a row beside the panel,
	// where focus stays.
	open()
	h.Focus(Link("Water the plants"))
	h.Press("Escape")
	closed("Escape on the page", Link("Water the plants"))

	open()
	h.Back()
	closed("the browser's Back", Link("Feed the cat"))

	// Forward opens it again and Back closes it; Back again goes on to the
	// search, never to the task.
	h.Forward()
	h.WaitURL("/task/" + cat.ID.String())
	h.WaitVisible(panel)
	h.Back()
	h.WaitURL("/")
	h.WaitGone(panel)
	h.Back()
	h.WaitURL("/search")
	h.WaitVisible(Field("Search titles"))
	assert.Zero(t, h.Count(Role("complementary", "")), "Back after closing the panel opened it again")
	h.Forward()
	h.WaitURL("/")
	h.OpenBeyond()
	h.WaitVisible(Row("Feed the cat"))

	// Another task opened from its row while one is open: in its place.
	open()
	h.Click(Link("Water the plants"))
	h.WaitURL("/task/" + plants.ID.String())
	other := Panel("Water the plants")
	h.WaitVisible(other)
	assert.Equal(t, before+1, h.historyLength(), "the task opened over another took its place in history")
	h.Click(Button("Close").Within(other))
	h.WaitURL("/")
	h.WaitGone(other)
	h.WaitFocus(Link("Water the plants"))
	assert.Equal(t, before+1, h.historyLength(), "closing the task opened over another added an entry")
	h.Forward()
	h.WaitURL("/task/" + plants.ID.String())
	h.WaitVisible(other)
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestTheTaskPanelAndItsList: where the panel closes to. A task opened at
// its address (a link from outside the app) closes to the home in its place
// in history, so that Back does not bring it back; so does one opened from
// its row over such a task. One opened from the search, which the home
// replaces beside the panel, closes back to the search as it was: its words,
// focus on the task's row; after a reload too; and Back from there goes on
// to the home, never to the task. One opened from a section's "Show all",
// far down its results, closes back to that search, scrolled to where it
// was.
func TestTheTaskPanelAndItsList(t *testing.T) {
	h := New(t)
	u := h.SignIn("panellists")
	milk := h.CreateTask(u, wire.TaskCreate{Title: "Buy oat milk"})
	bread := h.CreateTask(u, wire.TaskCreate{Title: "Buy bread"})
	panel := Panel("Buy oat milk")

	// At its address: the home takes its place.
	h.Go("/task/" + milk.ID.String())
	h.WaitVisible(panel)
	n := h.historyLength()
	h.Click(Button("Close").Within(panel))
	h.WaitURL("/")
	h.WaitGone(panel)
	assert.Equal(t, n, h.historyLength(), "the close took the task's place in history rather than adding an entry")
	h.OpenBeyond()
	h.WaitVisible(Row("Buy oat milk"))

	// And with another task opened over it from its row.
	h.Go("/task/" + milk.ID.String())
	h.WaitVisible(panel)
	n = h.historyLength()
	h.OpenBeyond()
	h.Click(Link("Buy bread"))
	h.WaitURL("/task/" + bread.ID.String())
	h.WaitVisible(Panel("Buy bread"))
	h.Click(Button("Close").Within(Panel("Buy bread")))
	h.WaitURL("/")
	h.WaitGone(Panel("Buy bread"))
	assert.Equal(t, n, h.historyLength(), "the close of the task opened over the first took its place rather than adding an entry")

	// From the search: back to it, as it was.
	h.Click(Field("Search"))
	h.Type(Field("Search"), "milk")
	h.Press("Enter")
	h.WaitURL("/search?q=milk")
	field := Field("Search titles")
	h.Click(Link("Buy oat milk"))
	h.WaitURL("/task/" + milk.ID.String())
	h.WaitVisible(panel)
	n = h.historyLength()
	h.Click(Button("Close").Within(panel))
	h.WaitURL("/search?q=milk")
	h.WaitGone(panel)
	assert.Equal(t, "milk", h.Value(field))
	h.WaitFocus(Link("Buy oat milk"))
	assert.Equal(t, n, h.historyLength(), "the close added an entry")
	// Reloaded, as a deploy reloads the page: the entry keeps where it
	// stands, and the close still goes back to the search.
	h.Click(Link("Buy oat milk"))
	h.WaitVisible(panel)
	h.Reload()
	h.WaitVisible(panel)
	h.Click(Button("Close").Within(panel))
	h.WaitURL("/search?q=milk")
	h.WaitGone(panel)
	h.WaitVisible(Row("Buy oat milk"))
	assert.Equal(t, n, h.historyLength(), "the close after a reload added an entry")
	h.Back()
	h.WaitURL("/")
	h.OpenBeyond()
	h.WaitVisible(Row("Buy bread"))
	assert.Zero(t, h.Count(Role("complementary", "")), "Back after closing the panel opened it again")

	// From a section's "Show all", far down its results: back to that
	// search, scrolled to where it was.
	for i := 1; i <= 50; i++ {
		h.CreateTask(u, wire.TaskCreate{Title: fmt.Sprintf("Errand %02d", i)})
	}
	h.Go("/")
	h.OpenBeyond()
	h.Click(RoleMatching("link", `^Show all \d+$`).Within(Section("Coming up")))
	h.WaitAt("/search", map[string]string{"where": sectionRules["Ready"]})
	h.WaitText("52 tasks")
	var y float64
	h.Eval(`window.scrollTo(0, 900), window.scrollY`, &y)
	require.Greater(t, y, 800.0, "the results are not long enough to scroll")
	h.WaitStill()
	// A row well inside the window.
	var title string
	h.Eval(`(() => {
		const links = [...document.querySelectorAll('main li[id^="row-"] a[href]')];
		const l = links.find((a) => { const r = a.getBoundingClientRect(); return r.top > 200 && r.bottom < innerHeight - 200; });
		return l ? l.textContent : "";
	})()`, &title)
	require.NotEmpty(t, title, "no row in the middle of the window")
	h.Click(Link(title))
	h.WaitVisible(Panel(title))
	h.Click(Button("Close").Within(Panel(title)))
	h.WaitGone(Panel(title))
	h.WaitAt("/search", map[string]string{"where": sectionRules["Ready"]})
	h.WaitFocus(Link(title))
	h.waitUntil(fmt.Sprintf("the results scrolled to where they were, %.0f px", y), func(context.Context) (bool, error) {
		var now float64
		h.Eval(`window.scrollY`, &now)
		return math.Abs(now-y) < 1, nil
	})
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}
